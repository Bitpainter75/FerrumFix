package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeYtDlp ist ein Ersatz für yt-dlp ohne Netz: es schreibt seine Argumente nach $HOME/args.txt und
// verhält sich nach dem Ende der Adresse (ok, drm, nopage, slow, fail, mute, old).
const fakeYtDlp = `#!/bin/sh
if [ "$1" = "--version" ]; then echo 2026.12.12; exit 0; fi
printf '%s\n' "$@" > "$HOME/args.txt"
dir=""; url=""; prev=""
for a in "$@"; do
  if [ "$prev" = "-P" ]; then case "$a" in temp:*) ;; *) dir="$a";; esac; fi
  prev="$a"; url="$a"
done
case " $* " in
*" sound."*)
  case "$url" in */nosound) exit 1;; esac
  printf 'opus' > "$dir/sound.webm"; printf 'FFXFILE "%s"\n' "$dir/sound.webm"; exit 0;;
esac
case "$url" in
*/drm) echo "ERROR: [generic] This video is DRM protected" >&2; exit 1;;
*/nopage) echo "ERROR: Unsupported URL: $url" >&2; exit 1;;
*/old) echo "yt-dlp: error: no such option: --no-remote-components" >&2; exit 2;;
*/fail) echo "ERROR: something odd" >&2; exit 1;;
*/slow)
  echo 'FFXINFO "Langsam"'
  : > "$dir/video.mp4.part"
  trap 'exit 1' INT
  i=0; while true; do i=$((i+1)); echo "FFXP $((i*1000)) NA 1000000 1000"; sleep 0.05; done;;
esac
echo 'FFXINFO "Ein Video: Test/Teil 1?"'
echo "FFXP 500 1000 NA 100"
echo "FFXP 1000 1000 NA 100"
echo "FFXP 100 200 NA 100"
echo "FFXP 200 200 NA 100"
printf 'videodata' > "$dir/video.mp4"
printf 'FFXFILE "%s"\n' "$dir/video.mp4"
case "$url" in
*/mute) echo "FFXCODEC avc1.64001f none";;
*) echo "FFXCODEC avc1.64001f mp4a.40.2";;
esac
exit 0
`

// htmlServer liefert für jede Adresse eine Webseite (wie ein Videoportal).
func htmlServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<html><body>Video</body></html>"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// putFakeYtDlp legt das Ersatzprogramm in den Ordner tools und liefert diesen.
func putFakeYtDlp(t *testing.T, data string) string {
	t.Helper()
	dir := filepath.Join(data, toolsDirName)
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(fakeYtDlp), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// videoEnv richtet das Ersatzprogramm (und auf Wunsch Deno) im Ordner tools ein.
func videoEnv(t *testing.T, withDeno bool) (*testEnv, string) {
	t.Helper()
	data := t.TempDir()
	tools := putFakeYtDlp(t, data)
	if withDeno {
		os.WriteFile(filepath.Join(tools, "deno"), []byte("#!/bin/sh\necho 'deno 2.6.0 (stable)'\n"), 0o755)
	}
	env := newTestEnvWith(t, nil, func(e *engine, dir string) {
		v := newVideo(newTools(data, ""), dir)
		v.grace = 2 * time.Second
		e.video = v
	})
	return env, data
}

func (env *testEnv) link() Link {
	env.t.Helper()
	pk, _ := env.q.view()
	if len(pk) != 1 || len(pk[0].Links) != 1 {
		env.t.Fatalf("packages %d", len(pk))
	}
	return *pk[0].Links[0]
}

func (env *testEnv) waitLink(ok func(Link) bool) Link {
	env.t.Helper()
	end := time.Now().Add(10 * time.Second)
	for time.Now().Before(end) {
		if l := env.link(); ok(l) {
			return l
		}
		time.Sleep(20 * time.Millisecond)
	}
	j, _ := json.Marshal(env.link())
	env.t.Fatalf("link not reached: %s", j)
	return Link{}
}

func readArgs(t *testing.T, data string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(data, "video", "home", "args.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func hasArgs(args []string, want ...string) bool {
	for i := 0; i+len(want) <= len(args); i++ {
		match := true
		for j, w := range want {
			if args[i+j] != w {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// Ohne yt-dlp bleibt es bei der bisherigen Meldung.
func TestVideoWithoutTool(t *testing.T) {
	srv := htmlServer(t)
	env := newTestEnvWith(t, nil, func(e *engine, dir string) {
		e.video = newVideo(newTools(t.TempDir(), ""), dir)
	})
	env.add(srv.URL+"/watch", nil)
	env.waitNote("package_failed:Paket")
	if l := env.link(); l.Error != "web_page" || l.Via == videoVia {
		t.Fatalf("link %+v", l)
	}
}

// Eine Webseite mit Video lädt yt-dlp; die Datei kommt mit dem Titel als Namen ins Paket.
func TestVideoDownload(t *testing.T) {
	srv := htmlServer(t)
	env, data := videoEnv(t, true)
	env.add(srv.URL+"/ok", nil)
	env.waitNote("package_done:Paket")
	l := env.link()
	want := "Ein Video_ Test-Teil 1_.mp4"
	if l.State != stDone || l.Via != videoVia || l.File != want || l.Size != 9 {
		t.Fatalf("link %+v", l)
	}
	if b, err := os.ReadFile(filepath.Join(env.dir, "Paket", want)); err != nil || string(b) != "videodata" {
		t.Fatalf("file %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(env.dir, videoWorkDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("work dir left: %v", err)
	}
	args := readArgs(t, data)
	for _, w := range [][]string{{"--ignore-config"}, {"--no-cache-dir"}, {"--no-remote-components"}, {"--no-playlist"},
		{"--js-runtimes", "deno:" + filepath.Join(data, toolsDirName, "deno")}, {"--", srv.URL + "/ok"}} {
		if !hasArgs(args, w...) {
			t.Fatalf("missing %q in %q", w, args)
		}
	}
	if hasArgs(args, "--ffmpeg-location") || hasArgs(args, "--cookies") {
		t.Fatalf("unexpected args %q", args)
	}
}

// Bild und Ton werden immer zusammen geladen und zusammengeführt (Patrick, 2026-12-17).
func TestVideoArgsVideoAndAudio(t *testing.T) {
	a := videoArgs("/w", "https://example.org/v", "/usr/bin/ffmpeg", "", 0)
	for _, w := range [][]string{{"-f", "bv*+ba/b"}, {"--merge-output-format", "mp4/mkv"}, {"--ffmpeg-location", "/usr/bin/ffmpeg"}} {
		if !hasArgs(a, w...) {
			t.Fatalf("missing %q in %q", w, a)
		}
	}
	if hasArgs(a, "--js-runtimes") || hasArgs(a, "--limit-rate") {
		t.Fatalf("unexpected %q", a)
	}
	// Ohne ffmpeg nur Formate, die Bild und Ton schon enthalten.
	a = videoArgs("/w", "https://example.org/v", "", "", 500)
	if !hasArgs(a, "-f", "b") || !hasArgs(a, "--limit-rate", "500K") || a[len(a)-2] != "--" {
		t.Fatalf("args %q", a)
	}
}

// Endet die Auswahl ohne Tonspur, ist das ein Fehler statt einer stummen Datei.
func TestVideoWithoutAudioFails(t *testing.T) {
	srv := htmlServer(t)
	env, _ := videoEnv(t, false)
	env.add(srv.URL+"/mute", nil)
	env.waitNote("package_failed:Paket")
	l := env.link()
	if l.Error != "video_no_audio" || l.Tries != 1 || l.File != "" {
		t.Fatalf("link %+v", l)
	}
	if m, _ := filepath.Glob(filepath.Join(env.dir, "Paket", "*")); len(m) != 0 {
		t.Fatalf("files left %v", m)
	}
	if _, err := os.Stat(filepath.Join(env.dir, videoWorkDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("work dir left")
	}
}

func TestVideoErrors(t *testing.T) {
	srv := htmlServer(t)
	for path, code := range map[string]string{"/drm": "video_drm", "/nopage": "web_page", "/old": "video_tool_old"} {
		t.Run(path, func(t *testing.T) {
			env, _ := videoEnv(t, false)
			env.add(srv.URL+path, nil)
			env.waitNote("package_failed:Paket")
			if l := env.link(); l.Error != code || l.Tries != 1 {
				t.Fatalf("link %+v", l)
			}
		})
	}
}

// Anhalten behält den Arbeitsordner (yt-dlp setzt fort), Entfernen räumt ihn weg.
func TestVideoPauseAndRemove(t *testing.T) {
	srv := htmlServer(t)
	env, _ := videoEnv(t, false)
	id := env.add(srv.URL+"/slow", nil)
	l := env.waitLink(func(l Link) bool { return l.State == stDownloading && l.Done > 0 })
	if l.Name != "Langsam" {
		t.Fatalf("name %q", l.Name)
	}
	if rec := env.call("POST", "/api/packages/"+id+"/pause", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("pause %d", rec.Code)
	}
	env.waitLink(func(l Link) bool { return l.State == stPaused })
	part := filepath.Join(env.dir, videoWorkDir, l.ID, "video.mp4.part")
	if _, err := os.Stat(part); err != nil {
		t.Fatalf("part gone after pause: %v", err)
	}
	env.call("POST", "/api/packages/"+id+"/resume", nil)
	env.waitLink(func(l Link) bool { return l.State == stDownloading && l.Via == videoVia })
	if rec := env.call("POST", "/api/links/"+l.ID+"/remove", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(env.dir, videoWorkDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("work dir left: %v", err)
	}
}

func TestToolsDetection(t *testing.T) {
	data := t.TempDir()
	tl := newTools(data, "")
	var calls atomic.Int32
	tl.version = func(ctx context.Context, path, arg string, env []string) (string, error) {
		calls.Add(1)
		return "2026.12.12", nil
	}
	ctx := context.Background()
	if i := tl.ytdlp(ctx); i.Found {
		t.Fatalf("found %+v", i)
	}
	bin := filepath.Join(data, toolsDirName, "yt-dlp_musllinux")
	os.MkdirAll(filepath.Dir(bin), 0o755)
	os.WriteFile(bin, []byte("x"), 0o644)
	i := tl.ytdlp(ctx)
	if !i.Found || i.Executable || i.Error != "not_executable" || i.File != "yt-dlp_musllinux" || calls.Load() != 0 {
		t.Fatalf("info %+v", i)
	}
	if err := tl.allowExec(ctx, "ytdlp"); err != nil {
		t.Fatal(err)
	}
	i = tl.ytdlp(ctx)
	if !i.usable() || i.Version != "2026.12.12" || calls.Load() != 1 {
		t.Fatalf("info %+v calls %d", i, calls.Load())
	}
	tl.ytdlp(ctx)
	if calls.Load() != 1 {
		t.Fatal("version not cached")
	}
	// Neue Datei: neu prüfen.
	os.WriteFile(bin, []byte("xyz"), 0o755)
	os.Chtimes(bin, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	tl.ytdlp(ctx)
	if calls.Load() != 2 {
		t.Fatal("changed file not checked again")
	}
	if err := tl.allowExec(ctx, "other"); err == nil {
		t.Fatal("unknown tool allowed")
	}
	if i := tl.deno(ctx); i.Found {
		t.Fatal("deno found")
	}
}

func TestToolsRealVersion(t *testing.T) {
	data := t.TempDir()
	bin := filepath.Join(data, toolsDirName, "yt-dlp")
	os.MkdirAll(filepath.Dir(bin), 0o755)
	os.WriteFile(bin, []byte(fakeYtDlp), 0o755)
	if i := newTools(data, "").ytdlp(context.Background()); !i.usable() || i.Version != "2026.12.12" {
		t.Fatalf("info %+v", i)
	}
	// Eine Datei, die nicht startet (etwa die Fassung für glibc oder eine andere Architektur).
	os.WriteFile(bin, []byte("\x7fELFkaputt"), 0o755)
	if i := newTools(data, "").ytdlp(context.Background()); i.usable() || i.Error != "tool_broken" {
		t.Fatalf("info %+v", i)
	}
}

func TestParseVersion(t *testing.T) {
	for in, want := range map[string]string{"2026.12.12\n": "2026.12.12", "deno 2.6.0 (stable, release, x86_64)\nv8": "2.6.0",
		"ffmpeg version 8.0.1 Copyright": "8.0.1", "": ""} {
		if got := parseVersion(in); got != want {
			t.Fatalf("%q: %q", in, got)
		}
	}
}

func TestVideoProgress(t *testing.T) {
	var p videoProgress
	steps := []struct {
		line        string
		done, total int64
	}{
		{"FFXP 100 1000 NA 5", 100, 1000},
		{"FFXP 1000 1000 NA 5", 1000, 1000},
		{"FFXP 10 NA 200 5", 1010, 1200},
		{"FFXP 200 200 NA NA", 1200, 1200},
	}
	for _, s := range steps {
		d, tot, _, ok := p.line(s.line)
		if !ok || d != s.done || tot != s.total {
			t.Fatalf("%s: %d %d", s.line, d, tot)
		}
	}
	if _, _, _, ok := p.line("FFXP NA NA NA NA"); ok {
		t.Fatal("NA accepted")
	}
}

func TestClassifyVideo(t *testing.T) {
	for line, want := range map[string]string{
		"ERROR: [ARD] x: This video is DRM protected":                              "video_drm",
		"ERROR: Unsupported URL: https://example.org/":                             "web_page",
		"ERROR: [youtube] x: Sign in to confirm you're not a bot":                  "video_bot",
		"ERROR: [youtube] x: Private video. Sign in if you've been granted":        "video_login",
		"ERROR: x: The uploader has not made this video available in your country": "video_geo",
		"ERROR: [youtube] x: Video unavailable":                                    "offline",
		"ERROR: Requested format is not available":                                 "video_format",
		"ERROR: unable to download video data: HTTP Error 429: Too Many Requests":  "http_429",
		"ERROR: something else":                                                    "video_failed",
		"ERROR: Postprocessing: [Errno 28] No space left on device":                "disk_full",
	} {
		if got := errorCode(classifyVideo([]string{line})); got != want {
			t.Fatalf("%q: %s", line, got)
		}
	}
}

func TestVideoName(t *testing.T) {
	if n := videoName("a/b: c", "/x/video.MKV", "id"); n != "a-b_ c.mkv" {
		t.Fatalf("%q", n)
	}
	if n := videoName("", "video.mp4", "abc"); n != "video-abc.mp4" {
		t.Fatalf("%q", n)
	}
	if n := videoName(strings.Repeat("ä", 300), "video.mp4", "x"); len(n) > 200 || !strings.HasSuffix(n, ".mp4") {
		t.Fatalf("len %d", len(n))
	}
}

// TestRealYtDlp lädt ein kurzes, frei verfügbares Video mit einem echten yt-dlp, nur wenn
// FNX_REAL_YTDLP (Pfad zu yt-dlp) und FNX_REAL_VIDEO_URL gesetzt sind; dazu wahlweise
// FNX_REAL_DENO und FNX_REAL_FFMPEG. Ohne diese Angaben übersprungen (kein Netz in Tests).
func TestRealYtDlp(t *testing.T) {
	bin, link := os.Getenv("FNX_REAL_YTDLP"), os.Getenv("FNX_REAL_VIDEO_URL")
	if bin == "" || link == "" {
		t.Skip("FNX_REAL_YTDLP and FNX_REAL_VIDEO_URL not set")
	}
	data := t.TempDir()
	tools := filepath.Join(data, toolsDirName)
	os.MkdirAll(tools, 0o755)
	os.Symlink(bin, filepath.Join(tools, "yt-dlp"))
	if d := os.Getenv("FNX_REAL_DENO"); d != "" {
		os.Symlink(d, filepath.Join(tools, "deno"))
	}
	env := newTestEnvWith(t, nil, func(e *engine, dir string) {
		e.video = newVideo(newTools(data, os.Getenv("FNX_REAL_FFMPEG")), dir)
	})
	env.add(link, nil)
	select {
	case n := <-env.notes:
		l := env.link()
		t.Logf("note %s, link %+v", n, l)
		if l.Audio != "" {
			out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,codec_name,duration,bit_rate:format_tags", "-of", "csv", filepath.Join(env.dir, "Paket", l.Audio)).CombinedOutput()
			t.Logf("audio %s %v", out, err)
		}
		if n != "package_done:Paket" || l.Via != videoVia {
			t.Fatal("not loaded")
		}
	case <-time.After(5 * time.Minute):
		t.Fatalf("timeout, link %+v", env.link())
	}
}
