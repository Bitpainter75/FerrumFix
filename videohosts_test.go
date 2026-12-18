package main

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// asVideoHost erklärt den Testserver für die Dauer des Tests zum Videoportal.
func asVideoHost(t *testing.T) {
	old := videoHosts
	videoHosts = []string{"127.0.0.1"}
	t.Cleanup(func() { videoHosts = old })
}

func TestIsVideoPage(t *testing.T) {
	for link, want := range map[string]bool{
		"https://www.youtube.com/watch?v=abc":                   true,
		"https://m.youtube.com/watch?v=abc":                     true,
		"https://youtu.be/abc":                                  true,
		"https://www.zdf.de/filme/ein-film-100.html":            true,
		"https://www.ardmediathek.de/video/abc":                 true,
		"https://www.arte.tv/de/videos/123-000-A/x/":            true,
		"https://notyoutube.com/watch":                          false,
		"https://youtube.com.example.org/watch":                 false,
		"https://rapidgator.net/file/abc":                       false,
		"https://downloads.ndr.de/podcast/folge.mp3":            false,
		"https://media.tagesschau.de/video/2026/tagesschau.mp4": false,
	} {
		if got := isVideoPage(link); got != want {
			t.Errorf("%s: %v", link, got)
		}
	}
}

// Ein Dienst, der das Portal in seiner Liste führt, aber nicht liefert, wird nicht gefragt; auch eine
// Adresse auf .html lädt yt-dlp statt der Webseite. Ohne eigenen Namen bekommt das Paket den Titel.
func TestVideoHostSkipsServices(t *testing.T) {
	asVideoHost(t)
	srv := htmlServer(t)
	for _, p := range []string{"/watch?v=1", "/film-100.html"} {
		svc := &fakeService{sid: "a", hosts: []string{"127.0.0.1"}, err: svcError("a", svcUnavailable)}
		env := newVideoEnv(t, newHosters(memHoster(svc, credential{Token: "t"})), true)
		env.add(srv.URL+p, map[string]any{"name": ""})
		env.waitNote("package_done:Ein Video_ Test-Teil 1_")
		l := env.link()
		if l.State != stDone || l.Via != videoVia || svc.calls != 0 {
			t.Fatalf("%s: %+v, calls %d", p, l, svc.calls)
		}
		if pk, _ := env.q.view(); pk[0].Folder != "127.0.0.1" {
			t.Fatalf("folder %q", pk[0].Folder)
		}
		if m, _ := filepath.Glob(filepath.Join(env.dir, "127.0.0.1", "*.mp4")); len(m) != 1 {
			t.Fatalf("files %v", m)
		}
	}
}

// Einen selbst gewählten Namen ersetzt der Titel nie.
func TestVideoKeepsChosenName(t *testing.T) {
	asVideoHost(t)
	env := newVideoEnv(t, nil, true)
	env.add(htmlServer(t).URL+"/watch", nil)
	env.waitNote("package_done:Paket")
}

// Ohne yt-dlp sagt der Fehler, was fehlt, statt auf den Dienst zu warten.
func TestVideoHostWithoutTool(t *testing.T) {
	asVideoHost(t)
	srv := htmlServer(t)
	svc := &fakeService{sid: "a", hosts: []string{"127.0.0.1"}, err: svcError("a", svcUnavailable)}
	env := newVideoEnv(t, newHosters(memHoster(svc, credential{Token: "t"})), false)
	env.add(srv.URL+"/watch", nil)
	env.waitNote("package_failed:Paket")
	if l := env.link(); l.Error != "video_tool_missing" {
		t.Fatalf("link %+v", l)
	}
	env = newVideoEnv(t, nil, false)
	env.add(srv.URL+"/film-100.html", nil)
	env.waitNote("package_failed:Paket")
	if l := env.link(); l.Error != "web_page" {
		t.Fatalf("html link %+v", l)
	}
}

func TestCheckHostsVideo(t *testing.T) {
	asVideoHost(t)
	env := newVideoEnv(t, nil, true)
	rec := env.call(http.MethodPost, "/api/hosts/check", map[string]any{"links": []string{"https://127.0.0.1/watch"}})
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"services\":[\"video\"]}\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
}

// newVideoEnv ist newTestEnvWith mit Diensten und wahlweise dem Ersatz für yt-dlp.
func newVideoEnv(t *testing.T, h *hosters, tool bool) *testEnv {
	data := t.TempDir()
	if tool {
		putFakeYtDlp(t, data)
	}
	return newTestEnvWith(t, h, func(e *engine, dir string) {
		e.video = newVideo(newTools(data, ""), dir)
		e.video.grace = 2 * time.Second
	})
}
