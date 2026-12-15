package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testEnv struct {
	t     *testing.T
	dir   string // Ordner der Downloads
	q     *queue
	eng   *engine
	api   http.Handler
	notes chan string
	stop  context.CancelFunc
	done  chan struct{}
}

func newTestEnv(t *testing.T, rd *realDebrid) *testEnv {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	q, err := openQueue(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := newClient((&net.Dialer{Timeout: 5 * time.Second}).DialContext)
	e := newEngine(q, root, &resolver{rd: rd}, client, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.retryBase = 10 * time.Millisecond
	env := &testEnv{t: t, dir: dir, q: q, eng: e, notes: make(chan string, 20), done: make(chan struct{})}
	e.notify = func(kind string, p *Package, vars map[string]string) { env.notes <- kind + ":" + p.Name }
	env.api = (&api{q: q, eng: e, rd: rd}).Handler()
	ctx, cancel := context.WithCancel(context.Background())
	env.stop = cancel
	go func() {
		e.run(ctx)
		close(env.done)
	}()
	t.Cleanup(func() {
		cancel()
		<-env.done
		root.Close()
	})
	return env
}

func (env *testEnv) call(method, path string, body any) *httptest.ResponseRecorder {
	var b io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		b = bytes.NewReader(j)
	}
	req := httptest.NewRequest(method, path, b)
	if body != nil {
		req.ContentLength = int64(b.(*bytes.Reader).Len())
	}
	rec := httptest.NewRecorder()
	env.api.ServeHTTP(rec, req)
	return rec
}

func (env *testEnv) add(text string, extra map[string]any) string {
	env.t.Helper()
	body := map[string]any{"text": text, "name": "Paket"}
	for k, v := range extra {
		body[k] = v
	}
	rec := env.call("POST", "/api/packages", body)
	if rec.Code != http.StatusCreated {
		env.t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	var out struct{ ID string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	return out.ID
}

func (env *testEnv) waitNote(want string) {
	env.t.Helper()
	select {
	case n := <-env.notes:
		if n != want {
			env.t.Fatalf("note %q, want %q", n, want)
		}
	case <-time.After(10 * time.Second):
		pk, _ := env.q.view()
		j, _ := json.Marshal(pk)
		env.t.Fatalf("no note %q; state %s", want, j)
	}
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// fileServer liefert Dateien mit Range (http.ServeContent); breakAt bricht die erste vollständige
// Anfrage nach so vielen Byte ab.
type fileServer struct {
	files    map[string][]byte
	breakAt  atomic.Int64
	noRange  bool
	mu       sync.Mutex
	ranges   []string
	requests atomic.Int32
}

func (f *fileServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	body, ok := f.files[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	f.ranges = append(f.ranges, r.Header.Get("Range"))
	f.mu.Unlock()
	if r.URL.Query().Get("cd") != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="aus disposition.bin"`)
	}
	if n := f.breakAt.Swap(0); n > 0 && r.Header.Get("Range") == "" {
		w.Header().Set("Content-Length", itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		w.Write(body[:n])
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		panic(http.ErrAbortHandler)
	}
	if f.noRange {
		r.Header.Del("Range")
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestDownloadPackage(t *testing.T) {
	a, b := randomBytes(200<<10), randomBytes(50<<10)
	fs := &fileServer{files: map[string][]byte{"/files/eins.bin": a, "/x/zwei": b}}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.add("Hier die Links:\n"+srv.URL+"/files/eins.bin, und "+srv.URL+"/x/zwei?cd=1.\nDanke", nil)
	env.waitNote("package_done:Paket")
	for name, want := range map[string][]byte{"eins.bin": a, "aus disposition.bin": b} {
		got, err := os.ReadFile(filepath.Join(env.dir, "Paket", name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(env.dir, "Paket", "*.part")); len(m) != 0 {
		t.Fatalf("parts left %v", m)
	}
}

// Ein abgebrochener Download setzt mit Range an der Stelle fort, an der er stand.
func TestResume(t *testing.T) {
	body := randomBytes(300 << 10)
	fs := &fileServer{files: map[string][]byte{"/f.bin": body}}
	fs.breakAt.Store(100 << 10)
	srv := httptest.NewServer(fs)
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.add(srv.URL+"/f.bin", nil)
	env.waitNote("package_done:Paket")
	got, _ := os.ReadFile(filepath.Join(env.dir, "Paket", "f.bin"))
	if !bytes.Equal(got, body) {
		t.Fatal("content differs")
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.ranges) != 2 || !strings.HasPrefix(fs.ranges[1], "bytes=") || fs.ranges[1] == "bytes=0-" {
		t.Fatalf("ranges %q", fs.ranges)
	}
}

// Kann der Server keine Range, beginnt der Download von vorn und wird trotzdem richtig.
func TestResumeWithoutRange(t *testing.T) {
	body := randomBytes(300 << 10)
	fs := &fileServer{files: map[string][]byte{"/f.bin": body}, noRange: true}
	fs.breakAt.Store(100 << 10)
	srv := httptest.NewServer(fs)
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.add(srv.URL+"/f.bin", nil)
	env.waitNote("package_done:Paket")
	got, _ := os.ReadFile(filepath.Join(env.dir, "Paket", "f.bin"))
	if !bytes.Equal(got, body) {
		t.Fatal("content differs")
	}
}

// Fortsetzen nach einem Neustart: Zwischendatei und Name stehen schon fest.
func TestResumeAfterRestart(t *testing.T) {
	body := randomBytes(120 << 10)
	fs := &fileServer{files: map[string][]byte{"/f.bin": body}}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.call("PUT", "/api/settings", Settings{Parallel: 1, Retries: 1, Paused: true, Extract: true})
	env.add(srv.URL+"/f.bin", nil)
	os.MkdirAll(filepath.Join(env.dir, "Paket"), 0o755)
	os.WriteFile(filepath.Join(env.dir, "Paket", "f.bin.part"), body[:70<<10], 0o644)
	env.q.change(func() { env.q.packages[0].Links[0].File = "f.bin" })
	env.call("PUT", "/api/settings", Settings{Parallel: 1, Retries: 1, Extract: true})
	env.waitNote("package_done:Paket")
	got, _ := os.ReadFile(filepath.Join(env.dir, "Paket", "f.bin"))
	if !bytes.Equal(got, body) {
		t.Fatal("content differs")
	}
	if fs.ranges[0] != "bytes=71680-" {
		t.Fatalf("range %q", fs.ranges[0])
	}
}

func TestOfflineLink(t *testing.T) {
	srv := httptest.NewServer(&fileServer{files: map[string][]byte{}})
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.add(srv.URL+"/weg.bin", nil)
	env.waitNote("package_failed:Paket")
	pk, _ := env.q.view()
	if l := pk[0].Links[0]; l.State != stFailed || l.Error != "offline" {
		t.Fatalf("%+v", l)
	}
	// Neuer Versuch von Hand, jetzt mit Datei.
	env.call("POST", "/api/packages/"+pk[0].ID+"/retry", nil)
	env.waitNote("package_failed:Paket")
}

func TestServerErrorRetries(t *testing.T) {
	var n atomic.Int32
	body := randomBytes(10 << 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.add(srv.URL+"/datei.bin", nil)
	env.waitNote("package_done:Paket")
	if n.Load() != 3 {
		t.Fatalf("requests %d", n.Load())
	}
}

// Nach dem Download wird entpackt, die Archive auf Wunsch gelöscht.
func TestDownloadAndExtract(t *testing.T) {
	files := map[string][]byte{}
	for _, f := range []string{"multi.part1.rar", "multi.part2.rar", "multi.part3.rar"} {
		b, _ := os.ReadFile(filepath.Join("testdata", f))
		files["/"+f] = b
	}
	srv := httptest.NewServer(&fileServer{files: files})
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.call("PUT", "/api/settings", Settings{Parallel: 2, Retries: 1, Extract: true, DeleteArchives: true})
	env.add(srv.URL+"/multi.part1.rar\n"+srv.URL+"/multi.part2.rar\n"+srv.URL+"/multi.part3.rar", nil)
	env.waitNote("package_done:Paket")
	for name, sum := range expected(t) {
		if _, err := os.Stat(filepath.Join(env.dir, "Paket", name)); err != nil {
			t.Fatalf("%s %s: %v", name, sum, err)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(env.dir, "Paket", "*.rar")); len(m) != 0 {
		t.Fatalf("archives left %v", m)
	}
	pk, _ := env.q.view()
	if pk[0].ExtractState != exDone {
		t.Fatalf("extract state %q", pk[0].ExtractState)
	}
}

func TestExtractPasswordUnknown(t *testing.T) {
	b, _ := os.ReadFile("testdata/rar5-files.rar")
	srv := httptest.NewServer(&fileServer{files: map[string][]byte{"/a.rar": b}})
	defer srv.Close()
	env := newTestEnv(t, nil)
	env.add(srv.URL+"/a.rar", nil)
	env.waitNote("extract_password:Paket")
	// Mit dem richtigen Kennwort in der Liste klappt der neue Versuch.
	env.call("PUT", "/api/settings", Settings{Parallel: 3, Retries: 1, Extract: true, Passwords: []string{"geheim"}})
	pk, _ := env.q.view()
	env.call("POST", "/api/packages/"+pk[0].ID+"/retry", nil)
	env.waitNote("package_done:Paket")
}

func TestPauseAndRemove(t *testing.T) {
	slow := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.Write(make([]byte, 1000))
		w.(http.Flusher).Flush()
		select {
		case <-slow:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(slow)
	env := newTestEnv(t, nil)
	id := env.add(srv.URL+"/langsam.bin", nil)
	deadline := time.Now().Add(5 * time.Second)
	for {
		pk, _ := env.q.view()
		if pk[0].Links[0].State == stDownloading || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if rec := env.call("POST", "/api/packages/"+id+"/pause", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("pause %d", rec.Code)
	}
	pk, _ := env.q.view()
	if pk[0].Links[0].State != stPaused {
		t.Fatalf("state %q", pk[0].Links[0].State)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "Paket", "langsam.bin.part")); err != nil {
		t.Fatal("part file missing after pause")
	}
	if rec := env.call("POST", "/api/packages/"+id+"/remove", map[string]bool{"deleteFiles": true}); rec.Code != http.StatusNoContent {
		t.Fatalf("remove %d", rec.Code)
	}
	if pk, _ := env.q.view(); len(pk) != 0 {
		t.Fatal("package still there")
	}
	if _, err := os.Stat(filepath.Join(env.dir, "Paket")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("folder not removed")
	}
}

func TestRealDebrid(t *testing.T) {
	body := randomBytes(40 << 10)
	files := httptest.NewServer(&fileServer{files: map[string][]byte{"/d/file.bin": body}})
	defer files.Close()
	var gotAuth, gotLink, gotPass string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hosts/domains":
			w.Write([]byte(`["hoster.example","andere.example"]`))
		case "/unrestrict/link":
			gotAuth = r.Header.Get("Authorization")
			r.ParseForm()
			gotLink, gotPass = r.PostForm.Get("link"), r.PostForm.Get("password")
			if strings.Contains(gotLink, "kaputt") {
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte(`{"error":"unavailable_file","error_code":24}`))
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"filename": "Echter Name.bin", "filesize": len(body), "download": files.URL + "/d/file.bin"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	rd := &realDebrid{base: api.URL, client: http.DefaultClient, now: time.Now,
		token: func(context.Context) (string, error) { return "tok", nil }}
	env := newTestEnv(t, rd)
	env.add("https://www.hoster.example/abc123/file", map[string]any{"password": "linkpw"})
	env.waitNote("package_done:Paket")
	got, _ := os.ReadFile(filepath.Join(env.dir, "Paket", "Echter Name.bin"))
	if !bytes.Equal(got, body) || gotAuth != "Bearer tok" || gotPass != "linkpw" || !strings.Contains(gotLink, "abc123") {
		t.Fatalf("auth %q link %q pass %q", gotAuth, gotLink, gotPass)
	}
	pk, _ := env.q.view()
	if pk[0].Links[0].Via != "realdebrid" {
		t.Fatalf("via %q", pk[0].Links[0].Via)
	}
	// Ein Rechner, den Real-Debrid nicht kennt, wird direkt geladen.
	if ok, _ := rd.supports(context.Background(), "files.example"); ok {
		t.Fatal("unknown host supported")
	}
	if ok, _ := rd.supports(context.Background(), "dl.andere.example"); !ok {
		t.Fatal("subdomain not supported")
	}
	// Ohne Token gar nicht.
	rd.token = func(context.Context) (string, error) { return "", nil }
	if ok, _ := rd.supports(context.Background(), "hoster.example"); ok {
		t.Fatal("supported without token")
	}
}

func TestGuardDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c := newClient(guardDial(2 * time.Second))
	_, err := c.Get(srv.URL)
	if !errors.Is(err, errBlockedAddress) {
		t.Fatalf("loopback reachable: %v", err)
	}
	if errorCode(err) != "blocked_address" {
		t.Fatalf("code %q", errorCode(err))
	}
}

func TestExtractLinks(t *testing.T) {
	got := extractLinks("a https://x.example/a.rar, (https://x.example/b.rar) https://x.example/a.rar ftp://no http://user:pw@x.example/c javascript:alert(1)")
	want := []string{"https://x.example/a.rar", "https://x.example/b.rar"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("%q", got)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{"../../etc/passwd": "passwd", `C:\x\y.txt`: "y.txt", ".hidden": "hidden", "a\x00b": "a_b", "  ": "", "ok name.mkv": "ok name.mkv"} {
		if got := safeName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestSettingsValidation(t *testing.T) {
	env := newTestEnv(t, nil)
	for _, s := range []Settings{{Parallel: 0}, {Parallel: 99}, {Parallel: 1, SpeedLimit: -1}, {Parallel: 1, Retries: 99}} {
		if rec := env.call("PUT", "/api/settings", s); rec.Code != http.StatusBadRequest {
			t.Fatalf("%+v: %d", s, rec.Code)
		}
	}
	if rec := env.call("PUT", "/api/settings", Settings{Parallel: 2, Passwords: []string{"a", "a", "", "b"}}); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Code)
	}
	_, s := env.q.view()
	if strings.Join(s.Passwords, ",") != "a,b" {
		t.Fatalf("%q", s.Passwords)
	}
	if rec := env.call("POST", "/api/packages", map[string]string{"text": "keine links"}); rec.Code != http.StatusBadRequest {
		t.Fatal(rec.Code)
	}
}

// Den Token nimmt die Oberfläche der Downloads an, prüft ihn bei Real-Debrid und gibt ihn dem Kern.
func TestSaveRealDebridToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gutertoken123" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"bad_token","error_code":8}`))
			return
		}
		w.Write([]byte(`{"username":"anna","type":"premium","expiration":"2027-01-01T00:00:00.000Z"}`))
	}))
	defer srv.Close()
	stored := "alt"
	rd := &realDebrid{base: srv.URL, client: http.DefaultClient, now: time.Now, token: func(context.Context) (string, error) { return stored, nil }}
	env := newTestEnv(t, rd)
	env.api = (&api{q: env.q, eng: env.eng, rd: rd, setToken: func(_ context.Context, v string) error { stored = v; return nil }}).Handler()
	if rec := env.call("PUT", "/api/realdebrid", map[string]string{"token": "falschertoken"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "rd_bad_token") || stored != "alt" {
		t.Fatalf("bad token: %d %s, stored %q", rec.Code, rec.Body, stored)
	}
	if rec := env.call("PUT", "/api/realdebrid", map[string]string{"token": "x y"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid token: %d", rec.Code)
	}
	rec := env.call("PUT", "/api/realdebrid", map[string]string{"token": " gutertoken123 "})
	if rec.Code != http.StatusOK || stored != "gutertoken123" || strings.Contains(rec.Body.String(), "gutertoken123") || !strings.Contains(rec.Body.String(), "premium") {
		t.Fatalf("save: %d %s, stored %q", rec.Code, rec.Body, stored)
	}
	if rec := env.call("DELETE", "/api/realdebrid", nil); rec.Code != http.StatusNoContent || stored != "" {
		t.Fatalf("delete: %d, stored %q", rec.Code, stored)
	}
}
