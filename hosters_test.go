package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// jsonServer antwortet je Pfad mit einer Funktion; fehlende Pfade 404.
func jsonServer(t *testing.T, routes map[string]func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f := routes[r.URL.Path]; f != nil {
			f(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func needAuth(t *testing.T, r *http.Request, want string) {
	t.Helper()
	if got := r.Header.Get("Authorization"); got != want {
		t.Errorf("%s: auth %q", r.URL.Path, got)
	}
}

func TestAllDebrid(t *testing.T) {
	ctx := context.Background()
	polls := 0
	srv := jsonServer(t, map[string]func(http.ResponseWriter, *http.Request){
		"/hosts/domains": func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"status": "success", "data": map[string]any{"hosts": []string{"h.example"}, "redirectors": []string{"r.example"}}})
		},
		"/link/unlock": func(w http.ResponseWriter, r *http.Request) {
			needAuth(t, r, "Bearer k")
			r.ParseForm()
			switch {
			case strings.Contains(r.PostForm.Get("link"), "down"):
				reply(w, 400, map[string]any{"status": "error", "error": map[string]any{"code": "LINK_DOWN"}})
			case strings.Contains(r.PostForm.Get("link"), "slow"):
				reply(w, 200, map[string]any{"status": "success", "data": map[string]any{"link": "", "filename": "s.bin", "delayed": 7}})
			default:
				reply(w, 200, map[string]any{"status": "success", "data": map[string]any{"link": "https://cdn.example/a", "filename": "a.bin", "filesize": 5}})
			}
		},
		"/link/delayed": func(w http.ResponseWriter, r *http.Request) {
			polls++
			st := 1
			if polls > 1 {
				st = 2
			}
			reply(w, 200, map[string]any{"status": "success", "data": map[string]any{"status": st, "link": "https://cdn.example/s"}})
		},
		"/user": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer k" {
				reply(w, 401, map[string]any{"status": "error", "error": map[string]any{"code": "AUTH_BAD_APIKEY"}})
				return
			}
			reply(w, 200, map[string]any{"status": "success", "data": map[string]any{"user": map[string]any{"username": "anna", "isPremium": true, "premiumUntil": 1893456000}}})
		},
	})
	ad := &allDebrid{base: srv.URL, client: http.DefaultClient, poll: time.Millisecond}
	c := credential{Token: "k"}
	if d, err := ad.domains(ctx, c); err != nil || len(d) != 2 {
		t.Fatalf("domains %v %v", d, err)
	}
	if r, err := ad.unrestrict(ctx, c, "https://h.example/x", "pw"); err != nil || r.URL != "https://cdn.example/a" || r.Name != "a.bin" || r.Size != 5 {
		t.Fatalf("unlock %+v %v", r, err)
	}
	if r, err := ad.unrestrict(ctx, c, "https://h.example/slow", ""); err != nil || r.URL != "https://cdn.example/s" || polls != 2 {
		t.Fatalf("delayed %+v %v %d", r, err, polls)
	}
	if _, err := ad.unrestrict(ctx, c, "https://h.example/down", ""); errorCode(err) != "offline" {
		t.Fatalf("down %v", err)
	}
	if a, err := ad.account(ctx, c); err != nil || a.User != "anna" || !a.Premium || !strings.HasPrefix(a.Expires, "2030") {
		t.Fatalf("account %+v %v", a, err)
	}
	if _, err := ad.account(ctx, credential{Token: "falsch"}); errorCode(err) != "alldebrid_bad_token" || retryable(err) {
		t.Fatalf("bad key %v", err)
	}
}

func TestPremiumize(t *testing.T) {
	ctx := context.Background()
	srv := jsonServer(t, map[string]func(http.ResponseWriter, *http.Request){
		"/services/list": func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"status": "success", "directdl": []string{"hoster.example"}, "aliases": map[string]any{"hoster.example": []string{"hs.example"}}})
		},
		"/transfer/directdl": func(w http.ResponseWriter, r *http.Request) {
			needAuth(t, r, "Bearer k")
			r.ParseForm()
			if strings.Contains(r.PostForm.Get("src"), "full") {
				reply(w, 200, map[string]any{"status": "error", "code": "account_limit_reached", "message": "limit"})
				return
			}
			reply(w, 200, map[string]any{"status": "success", "content": []any{map[string]any{"path": "Ordner/b.bin", "size": 9, "link": "https://cdn.example/b"}}})
		},
		"/account/info": func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"status": "success", "customer_id": 1234567, "premium_until": 1893456000})
		},
	})
	pm := &premiumize{base: srv.URL, client: http.DefaultClient}
	c := credential{Token: "k"}
	if d, err := pm.domains(ctx, c); err != nil || strings.Join(d, ",") != "hoster.example,hs.example" {
		t.Fatalf("domains %v %v", d, err)
	}
	if r, err := pm.unrestrict(ctx, c, "https://hs.example/x", ""); err != nil || r.Name != "b.bin" || r.Size != 9 {
		t.Fatalf("unlock %+v %v", r, err)
	}
	if _, err := pm.unrestrict(ctx, c, "https://hs.example/full", ""); errorCode(err) != "premiumize_limit" || !retryable(err) {
		t.Fatalf("limit %v", err)
	}
	if a, err := pm.account(ctx, c); err != nil || a.User != "1234567" || !a.Premium {
		t.Fatalf("account %+v %v", a, err)
	}
}

func TestTorBox(t *testing.T) {
	ctx := context.Background()
	checks := 0
	srv := jsonServer(t, map[string]func(http.ResponseWriter, *http.Request){
		"/webdl/hosters": func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"success": true, "data": []any{
				map[string]any{"domains": []string{"on.example"}, "status": true},
				map[string]any{"domains": []string{"off.example"}, "status": false}}})
		},
		"/webdl/createwebdownload": func(w http.ResponseWriter, r *http.Request) {
			needAuth(t, r, "Bearer k")
			r.ParseForm()
			if strings.Contains(r.PostForm.Get("link"), "nope") {
				reply(w, 400, map[string]any{"success": false, "error": "UNSUPPORTED_SITE"})
				return
			}
			reply(w, 200, map[string]any{"success": true, "data": map[string]any{"webdownload_id": 42}})
		},
		"/webdl/mylist": func(w http.ResponseWriter, r *http.Request) {
			checks++
			reply(w, 200, map[string]any{"success": true, "data": map[string]any{"id": 42, "name": "c", "download_present": checks > 1,
				"files": []any{map[string]any{"id": 3, "short_name": "c.bin", "size": 11}}}})
		},
		"/webdl/requestdl": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("token") != "k" || q.Get("web_id") != "42" || q.Get("file_id") != "3" {
				t.Errorf("requestdl %v", q)
			}
			reply(w, 200, map[string]any{"success": true, "data": "https://cdn.example/c"})
		},
		"/user/me": func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"success": true, "data": map[string]any{"email": "a@b.example", "plan": 2, "premium_expires_at": "2030-01-01T00:00:00Z"}})
		},
	})
	tb := &torBox{base: srv.URL, client: http.DefaultClient, poll: time.Millisecond}
	c := credential{Token: "k"}
	if d, err := tb.domains(ctx, c); err != nil || strings.Join(d, ",") != "on.example" {
		t.Fatalf("domains %v %v", d, err)
	}
	if r, err := tb.unrestrict(ctx, c, "https://on.example/x", ""); err != nil || r.URL != "https://cdn.example/c" || r.Name != "c.bin" || r.Size != 11 || checks != 2 {
		t.Fatalf("unlock %+v %v %d", r, err, checks)
	}
	if _, err := tb.unrestrict(ctx, c, "https://on.example/nope", ""); errorCode(err) != "torbox_unsupported" {
		t.Fatalf("unsupported %v", err)
	}
	if a, err := tb.account(ctx, c); err != nil || a.User != "a@b.example" || !a.Premium {
		t.Fatalf("account %+v %v", a, err)
	}
}

func TestDebridLink(t *testing.T) {
	ctx := context.Background()
	srv := jsonServer(t, map[string]func(http.ResponseWriter, *http.Request){
		"/downloader/hosts": func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"success": true, "value": []any{map[string]any{"domains": []string{"d.example"}, "status": 1}}})
		},
		"/downloader/add": func(w http.ResponseWriter, r *http.Request) {
			needAuth(t, r, "Bearer k")
			var b map[string]string
			json.NewDecoder(r.Body).Decode(&b)
			if b["password"] == "falsch" {
				reply(w, 400, map[string]any{"success": false, "error": "badFilePassword"})
				return
			}
			reply(w, 200, map[string]any{"success": true, "value": []any{map[string]any{"name": "d.bin", "downloadUrl": "https://cdn.example/d", "size": 3}}})
		},
		"/account/infos": func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"success": true, "value": map[string]any{"username": "anna", "accountType": 1, "premiumLeft": 86400}})
		},
	})
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	dl := &debridLink{base: srv.URL, client: http.DefaultClient, poll: time.Millisecond, now: func() time.Time { return now }}
	c := credential{Token: "k"}
	if r, err := dl.unrestrict(ctx, c, "https://d.example/x", ""); err != nil || r.Name != "d.bin" || r.URL != "https://cdn.example/d" {
		t.Fatalf("unlock %+v %v", r, err)
	}
	if _, err := dl.unrestrict(ctx, c, "https://d.example/x", "falsch"); errorCode(err) != "debridlink_password" {
		t.Fatalf("password %v", err)
	}
	if a, err := dl.account(ctx, c); err != nil || a.Expires != "2027-01-02T00:00:00Z" {
		t.Fatalf("account %+v %v", a, err)
	}
	if d, err := dl.domains(ctx, c); err != nil || len(d) != 1 {
		t.Fatalf("domains %v %v", d, err)
	}
}

func TestOneFichier(t *testing.T) {
	ctx := context.Background()
	srv := jsonServer(t, map[string]func(http.ResponseWriter, *http.Request){
		"/file/info.cgi": func(w http.ResponseWriter, r *http.Request) {
			needAuth(t, r, "Bearer k")
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			if strings.Contains(b["url"].(string), "gone1") {
				reply(w, 404, map[string]any{"status": "KO", "message": "not found"})
				return
			}
			reply(w, 200, map[string]any{"filename": "e.bin", "size": 4, "pass": 0})
		},
		"/download/get_token.cgi": func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"status": "OK", "url": "https://a-1.1fichier.com/e"})
		},
		"/user/info.cgi": func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			reply(w, 200, map[string]any{"email": "a@b.example", "offer": 1, "subscription_end": "2030-06-01 12:00:00"})
		},
	})
	of := &oneFichier{base: srv.URL, client: http.DefaultClient}
	c := credential{Token: "k"}
	if r, err := of.unrestrict(ctx, c, "https://1fichier.com/?abc12345", ""); err != nil || r.Name != "e.bin" || r.Size != 4 {
		t.Fatalf("unlock %+v %v", r, err)
	}
	if _, err := of.unrestrict(ctx, c, "https://1fichier.com/?gone12345", ""); errorCode(err) != "offline" {
		t.Fatalf("gone %v", err)
	}
	if _, err := of.unrestrict(ctx, c, "https://1fichier.com/dir/abc", ""); errorCode(err) != "onefichier_unsupported" {
		t.Fatalf("folder link %v", err)
	}
	if a, err := of.account(ctx, c); err != nil || !a.Premium || a.Expires != "2030-06-01T10:00:00Z" {
		t.Fatalf("account %+v %v", a, err)
	}
}

func TestRapidgator(t *testing.T) {
	ctx := context.Background()
	logins, valid := 0, "s1"
	srv := jsonServer(t, map[string]func(http.ResponseWriter, *http.Request){
		"/user/login": func(w http.ResponseWriter, r *http.Request) {
			r.ParseForm()
			if r.PostForm.Get("password") != "geheim" {
				reply(w, 200, map[string]any{"response": nil, "status": 401, "details": "Error: Login or password is wrong"})
				return
			}
			logins++
			valid = "s" + itoa(logins)
			reply(w, 200, map[string]any{"status": 200, "response": map[string]any{"token": valid, "user": map[string]any{"email": "a@b.example", "is_premium": true, "premium_end_time": 1893456000}}})
		},
		"/file/info": func(w http.ResponseWriter, r *http.Request) {
			r.ParseForm()
			if r.PostForm.Get("token") != valid {
				reply(w, 200, map[string]any{"response": nil, "status": 401, "details": "Error: session expired"})
				return
			}
			reply(w, 200, map[string]any{"status": 200, "response": map[string]any{"file": map[string]any{"name": "f.bin", "size": 6}}})
		},
		"/file/download": func(w http.ResponseWriter, r *http.Request) {
			r.ParseForm()
			if r.PostForm.Get("file_id") != "abc123" {
				t.Errorf("file id %q", r.PostForm.Get("file_id"))
			}
			reply(w, 200, map[string]any{"status": 200, "response": map[string]any{"download_url": "https://pr1.rapidgator.net/f", "delay": 0}})
		},
	})
	rg := &rapidgator{base: srv.URL, client: http.DefaultClient}
	c := credential{User: "a@b.example", Password: "geheim"}
	if r, err := rg.unrestrict(ctx, c, "https://rapidgator.net/file/abc123/f.bin.html", ""); err != nil || r.Name != "f.bin" || logins != 1 {
		t.Fatalf("unlock %+v %v", r, err)
	}
	// Abgelaufene Sitzung: einmal neu anmelden.
	valid = "neu"
	rg.session = "alt"
	if _, err := rg.unrestrict(ctx, c, "https://rg.to/file/abc123", ""); err != nil || logins != 2 {
		t.Fatalf("relogin %v %d", err, logins)
	}
	if _, err := rg.account(ctx, credential{User: "a@b.example", Password: "falsch"}); errorCode(err) != "rapidgator_bad_token" || retryable(err) {
		t.Fatalf("bad login %v", err)
	}
	if a, err := rg.account(ctx, c); err != nil || !a.Premium || a.User != "a@b.example" {
		t.Fatalf("account %+v %v", a, err)
	}
}
