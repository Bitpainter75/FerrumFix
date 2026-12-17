package main

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Werkzeuge für Video-Downloads. yt-dlp wird nie mitgeliefert und nie von selbst geladen: der
// Administrator legt die Datei in den Ordner tools im Datenordner des Plugins (im Container
// /data/tools). Deno ist dort ebenso freiwillig. ffmpeg steckt im Abbild (Paket von Alpine).
//
// Ist eine Datei nicht ausführbar, setzt FerrumFix das Recht nicht still selbst: die Oberfläche
// meldet es und bietet einen Knopf, der es nur auf ausdrücklichen Klick für genau diese Datei setzt
// (Dateien, die über eine Freigabe des NAS kommen, haben es oft nicht, und nicht jeder hat eine
// Shell im Container).

// toolsDirName ist der Unterordner des Datenordners für die Werkzeuge.
const toolsDirName = "tools"

// ytdlpNames sind die Namen, unter denen yt-dlp gesucht wird, in dieser Reihenfolge: der kurze Name
// und die Namen der Dateien aus den offiziellen Releases (musl, weil das Abbild Alpine ist).
var ytdlpNames = []string{"yt-dlp", "yt-dlp_musllinux", "yt-dlp_musllinux_aarch64"}

// ytdlpReleaseName ist der Name der passenden Datei in den Releases für diese Architektur.
func ytdlpReleaseName() string {
	if runtime.GOARCH == "arm64" {
		return "yt-dlp_musllinux_aarch64"
	}
	return "yt-dlp_musllinux"
}

// toolInfo ist der Stand eines Werkzeugs für die Oberfläche.
type toolInfo struct {
	Found      bool `json:"found"`
	Executable bool `json:"executable"`
	// File ist der Name der gefundenen Datei im Ordner tools (bei ffmpeg der volle Pfad).
	File    string `json:"file,omitempty"`
	Version string `json:"version,omitempty"`
	// Error: not_executable, tool_broken (startet nicht, etwa falsche Fassung für dieses System),
	// tool_failed (startet, meldet aber keine Fassung).
	Error string `json:"error,omitempty"`
	path  string
}

// usable sagt, ob das Werkzeug gestartet werden kann.
func (t toolInfo) usable() bool { return t.Found && t.Executable && t.Error == "" }

// toolKey erkennt eine geänderte Datei: Pfad, Größe, Änderungszeit, Rechte.
type toolKey struct {
	path string
	size int64
	mod  time.Time
	perm fs.FileMode
}

type cachedTool struct {
	key  toolKey
	info toolInfo
}

// tools findet und prüft die Werkzeuge. Die Fassung wird einmal je Stand der Datei erfragt und
// gemerkt; ändert sich die Datei, wird neu geprüft.
type tools struct {
	dir    string // Ordner tools im Datenordner
	ffmpeg string // Pfad zu ffmpeg ("" fehlt)
	// workEnv ist die knappe Umgebung für Aufrufe (HOME, TMPDIR im Datenordner).
	workEnv []string

	mu    sync.Mutex
	cache map[string]cachedTool
	// version fragt die Fassung ab (im Test austauschbar).
	version func(ctx context.Context, path, arg string, env []string) (string, error)
}

func newTools(dataDir, ffmpeg string) *tools {
	// Absolute Pfade: yt-dlp läuft im Arbeitsordner, relative Pfade gälten sonst dort.
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	base := filepath.Join(dataDir, "video")
	home := filepath.Join(base, "home")
	tmp := filepath.Join(base, "tmp")
	t := &tools{
		dir:    filepath.Join(dataDir, toolsDirName),
		ffmpeg: ffmpeg,
		cache:  map[string]cachedTool{},
		workEnv: []string{
			"PATH=/usr/local/bin:/usr/bin:/bin",
			"HOME=" + home,
			"TMPDIR=" + tmp,
			"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
			"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
			"DENO_DIR=" + filepath.Join(home, ".deno"),
			"LANG=C.UTF-8",
			"LC_ALL=C.UTF-8",
			"PYTHONIOENCODING=utf-8",
			"NO_COLOR=1",
		},
		version: runVersion,
	}
	// Proxy wie beim übrigen Plugin (Container hinter einem Proxy).
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		if v, ok := os.LookupEnv(k); ok {
			t.workEnv = append(t.workEnv, k+"="+v)
		}
	}
	return t
}

// prepare legt die Ordner der Umgebung an (HOME, TMPDIR).
func (t *tools) prepare() {
	for _, kv := range t.workEnv {
		if v, ok := strings.CutPrefix(kv, "HOME="); ok {
			os.MkdirAll(v, 0o700)
		}
		if v, ok := strings.CutPrefix(kv, "TMPDIR="); ok {
			os.MkdirAll(v, 0o700)
		}
	}
}

// ytdlp liefert den Stand von yt-dlp.
func (t *tools) ytdlp(ctx context.Context) toolInfo {
	for _, n := range ytdlpNames {
		if info := t.check(ctx, filepath.Join(t.dir, n), "--version"); info.Found {
			info.File = n
			return info
		}
	}
	return toolInfo{}
}

// deno liefert den Stand von Deno (freiwillig).
func (t *tools) deno(ctx context.Context) toolInfo {
	info := t.check(ctx, filepath.Join(t.dir, "deno"), "--version")
	if info.Found {
		info.File = "deno"
	}
	return info
}

// ffmpegInfo liefert den Stand von ffmpeg im Abbild.
func (t *tools) ffmpegInfo(ctx context.Context) toolInfo {
	if t.ffmpeg == "" {
		return toolInfo{}
	}
	info := t.check(ctx, t.ffmpeg, "-version")
	if info.Found {
		info.File = t.ffmpeg
	}
	return info
}

// check prüft eine Datei: vorhanden, gewöhnliche Datei, ausführbar, Fassung.
func (t *tools) check(ctx context.Context, path, arg string) toolInfo {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return toolInfo{}
	}
	info := toolInfo{Found: true, path: path}
	key := toolKey{path: path, size: st.Size(), mod: st.ModTime(), perm: st.Mode().Perm()}
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.cache[path]; ok && c.key == key {
		return c.info
	}
	if st.Mode().Perm()&0o111 == 0 {
		info.Error = "not_executable"
	} else {
		info.Executable = true
		vctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		v, err := t.version(vctx, path, arg, t.workEnv)
		cancel()
		switch {
		case err != nil && errors.Is(err, context.Canceled):
			return info // abgebrochene Anfrage nicht merken
		case err != nil && isExecError(err):
			info.Error = "tool_broken"
		case err != nil || v == "":
			info.Error = "tool_failed"
		default:
			info.Version = v
		}
	}
	t.cache[path] = cachedTool{key: key, info: info}
	return info
}

// isExecError sagt, ob ein Programm gar nicht starten konnte (falsches Format, fehlender Lader einer
// Fassung für glibc, Ordner ohne exec).
func isExecError(err error) bool {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return true
	}
	return errors.Is(err, syscall.ENOEXEC) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENOENT)
}

// runVersion startet "<pfad> <arg>" und liefert die Fassung aus der ersten Zeile: bei yt-dlp die
// ganze Zeile, bei "deno 2.1.4 (...)" und "ffmpeg version 8.0 ..." das Wort nach dem Namen.
func runVersion(ctx context.Context, path, arg string, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, path, arg)
	cmd.Env = env
	cmd.Dir = filepath.Dir(path)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return parseVersion(string(out)), nil
}

func parseVersion(out string) string {
	sc := bufio.NewScanner(strings.NewReader(out))
	if !sc.Scan() {
		return ""
	}
	f := strings.Fields(sc.Text())
	switch {
	case len(f) == 0:
		return ""
	case len(f) >= 3 && f[1] == "version":
		return clip(f[2], 40)
	case len(f) >= 2 && (f[0] == "deno" || f[0] == "ffmpeg"):
		return clip(f[1], 40)
	}
	return clip(f[0], 40)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// allowExec setzt das Recht zum Ausführen für eine gefundene Datei im Ordner tools (nur auf
// ausdrücklichen Wunsch aus der Oberfläche). name ist ytdlp oder deno.
func (t *tools) allowExec(ctx context.Context, name string) error {
	var info toolInfo
	switch name {
	case "ytdlp":
		info = t.ytdlp(ctx)
	case "deno":
		info = t.deno(ctx)
	default:
		return failCode("not_found")
	}
	if !info.Found {
		return failCode("tool_missing")
	}
	st, err := os.Lstat(info.path)
	if err != nil || !st.Mode().IsRegular() {
		return failCode("tool_missing")
	}
	if err := os.Chmod(info.path, st.Mode().Perm()|0o100); err != nil {
		return failCode("tool_chmod_failed")
	}
	return nil
}
