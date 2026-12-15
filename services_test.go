package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// memHoster ist ein Dienst mit einem Zugang im Speicher statt im Kern.
func memHoster(svc service, c credential) *hoster {
	var mu sync.Mutex
	return &hoster{svc: svc, now: time.Now,
		cred: func(context.Context) (credential, error) { mu.Lock(); defer mu.Unlock(); return c, nil },
		set:  func(_ context.Context, n credential) error { mu.Lock(); defer mu.Unlock(); c = n; return nil },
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
			if strings.Contains(gotLink, "weg") {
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
	h := memHoster(&realDebrid{base: api.URL, client: http.DefaultClient}, credential{Token: "tok"})
	env := newTestEnv(t, newHosters(h))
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
	ctx := context.Background()
	if ok, _, _ := h.supports(ctx, "files.example"); ok {
		t.Fatal("unknown host supported")
	}
	if ok, _, _ := h.supports(ctx, "dl.andere.example"); !ok {
		t.Fatal("subdomain not supported")
	}
	if _, err := h.svc.unrestrict(ctx, credential{Token: "tok"}, "https://hoster.example/weg", ""); errorCode(err) != "offline" {
		t.Fatalf("offline: %v", err)
	}
	h.set(ctx, credential{})
	if ok, _, _ := h.supports(ctx, "hoster.example"); ok {
		t.Fatal("supported without token")
	}
}

// fakeService ist ein Dienst für Tests der Reihenfolge.
type fakeService struct {
	sid   string
	hosts []string
	err   error
	url   string
	calls int
	mu    sync.Mutex
}

func (f *fakeService) id() string                                            { return f.sid }
func (f *fakeService) name() string                                          { return f.sid }
func (f *fakeService) login() bool                                           { return false }
func (f *fakeService) domains(context.Context, credential) ([]string, error) { return f.hosts, nil }
func (f *fakeService) unrestrict(context.Context, credential, string, string) (resolved, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.err != nil {
		return resolved{}, f.err
	}
	return resolved{URL: f.url, Name: "x.bin", Via: f.sid}, nil
}
func (f *fakeService) account(_ context.Context, c credential) (accountInfo, error) {
	if c.Token != "gutertoken123" {
		return accountInfo{}, svcError(f.sid, svcBadToken)
	}
	return accountInfo{User: "anna", Premium: true}, nil
}

func TestServiceOrder(t *testing.T) {
	ctx := context.Background()
	a := &fakeService{sid: "a", hosts: []string{"h.example"}, err: svcError("a", svcLimit)}
	b := &fakeService{sid: "b", hosts: []string{"h.example"}, url: "https://cdn.example/x"}
	c := &fakeService{sid: "c", hosts: []string{"h.example"}, url: "https://other.example/x"}
	hs := newHosters(memHoster(a, credential{Token: "t"}), memHoster(b, credential{Token: "t"}), memHoster(c, credential{}))
	order := []string{"c", "a", "b"}
	r := &resolver{h: hs, order: func() []string { return order }}
	// c hat keinen Zugang, a scheitert vorübergehend, b liefert.
	res, err := r.resolve(ctx, "https://h.example/f", "")
	if err != nil || res.Via != "b" || a.calls != 1 {
		t.Fatalf("res %+v err %v calls %d", res, err, a.calls)
	}
	// Offline beendet die Suche.
	a.err = failCode("offline")
	if _, err := r.resolve(ctx, "https://h.example/f", ""); errorCode(err) != "offline" || b.calls != 1 {
		t.Fatalf("offline: %v, b calls %d", err, b.calls)
	}
	// Scheitern alle, gilt der erste Fehler; nie direkt laden.
	a.err, b.err = svcError("a", svcLimit), svcError("b", svcUnavailable)
	if _, err := r.resolve(ctx, "https://h.example/f", ""); errorCode(err) != "a_limit" {
		t.Fatalf("all failed: %v", err)
	}
	// Unbekannte Rechner gehen direkt.
	if res, err := r.resolve(ctx, "https://plain.example/f.zip", ""); err != nil || res.Via != "direct" {
		t.Fatalf("direct: %+v %v", res, err)
	}
	if got := hs.order([]string{"b", "x", "b"}); strings.Join(got, ",") != "b,a,c" {
		t.Fatalf("order %v", got)
	}
}

// Zugänge nimmt die Oberfläche der Downloads an, prüft sie beim Dienst und gibt sie dem Kern.
func TestSaveService(t *testing.T) {
	f := &fakeService{sid: "fake", hosts: []string{"h.example"}}
	stored := credential{Token: "alt"}
	h := memHoster(f, credential{})
	h.set = func(_ context.Context, c credential) error { stored = c; return nil }
	h.cred = func(context.Context) (credential, error) { return stored, nil }
	env := newTestEnv(t, newHosters(h))
	if rec := env.call("PUT", "/api/services/fake", map[string]string{"token": "falschertoken"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "fake_bad_token") || stored.Token != "alt" {
		t.Fatalf("bad token: %d %s, stored %q", rec.Code, rec.Body, stored.Token)
	}
	if rec := env.call("PUT", "/api/services/fake", map[string]string{"token": "x y"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid token: %d", rec.Code)
	}
	if rec := env.call("PUT", "/api/services/nichtda", map[string]string{"token": "gutertoken123"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", rec.Code)
	}
	rec := env.call("PUT", "/api/services/fake", map[string]string{"token": " gutertoken123 "})
	if rec.Code != http.StatusOK || stored.Token != "gutertoken123" || strings.Contains(rec.Body.String(), "gutertoken123") || !strings.Contains(rec.Body.String(), "anna") {
		t.Fatalf("save: %d %s, stored %q", rec.Code, rec.Body, stored.Token)
	}
	rec = env.call("GET", "/api/services", nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "gutertoken123") || !strings.Contains(rec.Body.String(), `"configured":true`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if rec := env.call("DELETE", "/api/services/fake", nil); rec.Code != http.StatusNoContent || !stored.empty() {
		t.Fatalf("delete: %d, stored %+v", rec.Code, stored)
	}
}
