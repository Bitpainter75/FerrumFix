package main

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func (env *testEnv) files() string {
	var out []string
	filepath.WalkDir(env.dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(env.dir, p)
			out = append(out, rel)
		}
		return nil
	})
	return strings.Join(out, " ")
}

// begun stellt einen angefangenen Download her, wie ihn ein Neustart vorfindet, und lässt ihn laufen.
func (env *testEnv) begun(url string, part []byte, set func(l *Link)) {
	env.t.Helper()
	env.call("PUT", "/api/settings", Settings{Parallel: 1, Paused: true})
	env.add(url, nil)
	os.MkdirAll(filepath.Join(env.dir, "Paket"), 0o755)
	os.WriteFile(filepath.Join(env.dir, "Paket", "f.bin.part"), part, 0o644)
	env.q.change(func() {
		l := env.q.packages[0].Links[0]
		l.File, l.Done = "f.bin", int64(len(part))
		set(l)
	})
	env.call("PUT", "/api/settings", Settings{Parallel: 1})
}

// Anhalten und Entfernen dürfen die wartenden Links nicht auf die frei werdenden Plätze lassen.
func TestStopPackageStartsNothing(t *testing.T) {
	for _, action := range []string{"pause", "remove"} {
		t.Run(action, func(t *testing.T) {
			var quick atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/f0.bin" && r.URL.Path != "/f1.bin" {
					quick.Add(1)
					w.Write([]byte("inhalt"))
					return
				}
				w.Header().Set("Content-Length", "1000000")
				w.Write(make([]byte, 1000))
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer srv.Close()
			env := newTestEnv(t, nil)
			env.call("PUT", "/api/settings", Settings{Parallel: 2})
			var links []string
			for i := range 6 {
				links = append(links, srv.URL+"/f"+itoa(i)+".bin")
			}
			id := env.add(strings.Join(links, "\n"), nil)
			env.waitNamed("f0.bin", stDownloading)
			env.waitNamed("f1.bin", stDownloading)
			env.call("POST", "/api/packages/"+id+"/"+action, map[string]bool{"deleteFiles": true})
			time.Sleep(200 * time.Millisecond)
			if quick.Load() != 0 {
				t.Fatalf("%d waiting links started", quick.Load())
			}
			if action == "remove" {
				if f := env.files(); f != "" {
					t.Fatalf("files left: %s", f)
				}
				return
			}
			pk, _ := env.q.view()
			for _, l := range pk[0].Links {
				if l.State != stPaused {
					t.Fatalf("%s %s", l.Name, l.State)
				}
			}
		})
	}
}

// Ist der gescheiterte Link entfernt, wird der Rest entpackt.
func TestRemoveFailedLinkExtracts(t *testing.T) {
	b, _ := os.ReadFile("testdata/plain.rar")
	srv := httptest.NewServer(&fileServer{files: map[string][]byte{"/plain.rar": b}})
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.add(srv.URL+"/plain.rar\n"+srv.URL+"/weg.bin", nil)
	env.waitNote("package_failed:Paket")
	l := env.waitNamed("weg.bin", stFailed)
	env.call("POST", "/api/links/"+l.ID+"/remove", nil)
	env.waitNote("package_done:Paket")
	if _, err := os.Stat(filepath.Join(env.dir, "Paket", "album")); err != nil {
		t.Fatal(err)
	}
	// Ein fertiger Link, der danach geht, meldet nichts noch einmal.
	l = env.waitNamed("plain.rar", stDone)
	env.q.change(func() {
		p := env.q.packages[0]
		p.Links = append(p.Links, &Link{ID: "zweiter", State: stDone})
	})
	env.call("POST", "/api/links/"+l.ID+"/remove", nil)
	select {
	case n := <-env.notes:
		t.Fatalf("second note %s", n)
	case <-time.After(100 * time.Millisecond):
	}
}

// Schickt ein Server nichts mehr, bricht der Download ab und setzt fort.
func TestStalledServer(t *testing.T) {
	body := randomBytes(200 << 10)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.Header().Set("Content-Length", itoa(len(body)))
			w.Write(body[:100<<10])
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(15 * time.Second):
			}
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	}))
	defer srv.Close()
	env := newTestEnvWith(t, nil, func(e *engine, _ string) { e.stall = 100 * time.Millisecond })
	env.add(srv.URL+"/f.bin", nil)
	env.waitNote("package_done:Paket")
	if got, _ := os.ReadFile(filepath.Join(env.dir, "Paket", "f.bin")); !bytes.Equal(got, body) {
		t.Fatal("content differs")
	}
}

// Hat sich die Datei auf dem Server geändert, beginnt der Download von vorn statt zwei Fassungen zu
// mischen. Unverändertes wird fortgesetzt, auch ohne gemerkte Angaben aus früheren Fassungen.
func TestResumeOnlySameVersion(t *testing.T) {
	old, body := randomBytes(300<<10), randomBytes(300<<10)
	stamp := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	cases := map[string]struct {
		part     []byte
		set      func(l *Link)
		ignoreIf bool // der Server übergeht If-Range
		requests int32
	}{
		"etag":               {old[:100<<10], func(l *Link) { l.ETag, l.Size = `"alt"`, 300<<10 }, false, 1},
		"etag ignored":       {old[:100<<10], func(l *Link) { l.ETag, l.Size = `"alt"`, 300<<10 }, true, 2},
		"modified":           {old[:100<<10], func(l *Link) { l.Modified = stamp.Add(-time.Hour).Format(http.TimeFormat) }, false, 1},
		"size, no version":   {old[:100<<10], func(l *Link) { l.Size = 250 << 10 }, false, 2},
		"part too large":     {randomBytes(400 << 10), func(l *Link) {}, false, 2},
		"part full, old one": {old, func(l *Link) { l.Size = 350 << 10 }, false, 2},
		"same":               {body[:100<<10], func(l *Link) { l.ETag, l.Size = `"neu"`, 300<<10 }, false, 1},
		"same, no version":   {body[:100<<10], func(l *Link) { l.Size = 300 << 10 }, false, 1},
		"same, nothing":      {body[:100<<10], func(l *Link) {}, false, 1},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n.Add(1)
				if c.ignoreIf {
					r.Header.Del("If-Range")
				}
				if strings.HasPrefix(name, "same") && r.Header.Get("Range") == "" {
					t.Error("not resumed")
				}
				w.Header().Set("ETag", `"neu"`)
				http.ServeContent(w, r, "", stamp, bytes.NewReader(body))
			}))
			defer srv.Close()
			env := newTestEnv(t, nil)
			env.begun(srv.URL+"/f.bin", c.part, c.set)
			env.waitNote("package_done:Paket")
			if got, _ := os.ReadFile(filepath.Join(env.dir, "Paket", "f.bin")); !bytes.Equal(got, body) {
				t.Fatal("content differs")
			}
			pk, _ := env.q.view()
			if l := pk[0].Links[0]; n.Load() != c.requests || l.ETag != `"neu"` || l.Size != 300<<10 {
				t.Fatalf("requests %d, link %+v", n.Load(), l)
			}
		})
	}
}

// Nur vergebliche Versuche in Folge zählen: eine große Datei darf öfter abbrechen als erlaubt, wenn es
// jedes Mal vorangeht. Ohne Fortsetzen bleibt es bei der Grenze.
func TestTriesCountWithoutProgress(t *testing.T) {
	body := randomBytes(1 << 20)
	for _, ranges := range []bool{true, false} {
		var n atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n.Add(1)
			if !ranges {
				r.Header.Del("Range")
			}
			http.ServeContent(&cutWriter{ResponseWriter: w, left: 200 << 10}, r, "", time.Time{}, bytes.NewReader(body))
		}))
		env := newTestEnv(t, nil)
		env.call("PUT", "/api/settings", Settings{Parallel: 1, Retries: 1})
		env.add(srv.URL+"/f.bin", nil)
		if ranges {
			env.waitNote("package_done:Paket")
			if got, _ := os.ReadFile(filepath.Join(env.dir, "Paket", "f.bin")); !bytes.Equal(got, body) {
				t.Fatal("content differs")
			}
		} else {
			env.waitNote("package_failed:Paket")
			if n.Load() != 2 {
				t.Fatalf("%d tries", n.Load())
			}
		}
		srv.Close()
	}
}

// cutWriter bricht die Verbindung nach so vielen Byte ab.
type cutWriter struct {
	http.ResponseWriter
	left int
}

func (c *cutWriter) Write(p []byte) (int, error) {
	if len(p) > c.left {
		c.ResponseWriter.Write(p[:c.left])
		c.ResponseWriter.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
	c.left -= len(p)
	return c.ResponseWriter.Write(p)
}

// Beim Start verschwinden nur eigene, eindeutig erkennbare Reste.
func TestCleanLeftovers(t *testing.T) {
	root, dir, _ := pkgWith(t)
	q, _ := openQueue(t.TempDir())
	q.packages = []*Package{{ID: "p", Folder: "pkg", Links: []*Link{{ID: "00000000000000aa", State: stQueued}, {ID: "00000000000000bb", State: stDone}}}}
	mk := func(p string) { os.MkdirAll(filepath.Join(dir, p, "inhalt"), 0o755) }
	gone := []string{".ferrumfix-extract-0123456789abcdef", "pkg/.ferrumfix-extract-0123456789abcdef", "alt/.ferrumfix-extract-0123456789abcdef",
		videoWorkDir + "/00000000000000bb", videoWorkDir + "/00000000000000cc"}
	keep := []string{videoWorkDir + "/00000000000000aa", videoWorkDir + "/eigenes", "pkg/.ferrumfix-extract-meins", "pkg/tief/.ferrumfix-extract-0123456789abcdef", "alt/album"}
	for _, p := range append(append([]string{}, gone...), keep...) {
		mk(p)
	}
	target := t.TempDir()
	os.WriteFile(filepath.Join(target, "wichtig"), nil, 0o644)
	os.Symlink(target, filepath.Join(dir, "pkg", ".ferrumfix-extract-fedcba9876543210"))
	e := newEngine(q, root, nil, nil, slog.New(slog.DiscardHandler))
	e.cleanLeftovers()
	for _, p := range gone {
		if _, err := os.Stat(filepath.Join(dir, p)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s still there", p)
		}
	}
	for _, p := range append(keep, "pkg/.ferrumfix-extract-fedcba9876543210/wichtig") {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Errorf("%s gone", p)
		}
	}
}

// Entfernen bricht das Entpacken ab: kein Hinweis, keine Reste.
func TestRemoveStopsExtract(t *testing.T) {
	b := make7z("inhalt", 6, true)
	srv := httptest.NewServer(&fileServer{files: map[string][]byte{"/a.7z": b}})
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.call("PUT", "/api/settings", Settings{Parallel: 1, Paused: true, Extract: true})
	id := env.add(srv.URL+"/a.7z", nil)
	os.MkdirAll(filepath.Join(env.dir, "Paket"), 0o755)
	// Eine benannte Pipe statt des Archivs: das Entpacken steht, bis jemand sie öffnet.
	pipe := filepath.Join(env.dir, "Paket", "a.7z")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip(err)
	}
	env.q.change(func() {
		l := env.q.packages[0].Links[0]
		l.State, l.File = stDone, "a.7z"
	})
	env.eng.wake()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		pk, _ := env.q.view()
		if pk[0].ExtractState == exRunning {
			break
		}
		if time.Now().After(end) {
			t.Fatal("not extracting")
		}
	}
	time.AfterFunc(300*time.Millisecond, func() {
		if f, err := os.OpenFile(pipe, os.O_WRONLY, 0); err == nil {
			f.Close()
		}
	})
	env.call("POST", "/api/packages/"+id+"/remove", map[string]bool{"deleteFiles": true})
	select {
	case n := <-env.notes:
		t.Fatalf("note %s", n)
	case <-time.After(300 * time.Millisecond):
	}
	if f := env.files(); f != "" {
		t.Fatalf("left %s", f)
	}
}
