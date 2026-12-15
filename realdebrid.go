package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Real-Debrid: ein Dienst, der Links vieler Hoster in direkte Downloads verwandelt (mit dem Konto
// des Nutzers, ohne Wartezeit und Captcha). Schnittstelle unter https://api.real-debrid.com/rest/1.0,
// Anmeldung mit dem API-Token des Kontos, den der Kern verschlüsselt als Zugang "realdebrid" hält.

const realDebridBase = "https://api.real-debrid.com/rest/1.0"

var errNoToken = errors.New("rd_no_token")

type realDebrid struct {
	base   string
	client *http.Client
	token  func(ctx context.Context) (string, error)
	now    func() time.Time

	mu        sync.Mutex
	domains   map[string]bool
	domainsAt time.Time
}

// rdError ist eine Fehlerantwort der Schnittstelle.
type rdError struct {
	Error string `json:"error"`
	Code  int    `json:"error_code"`
}

// rdRetry sind Fehler, nach denen ein späterer Versuch helfen kann.
var rdRetry = map[string]bool{"hoster_unavailable": true, "service_unavailable": true, "too_many_requests": true,
	"fair_usage_limit": true, "traffic_exhausted": true, "hoster_in_maintenance": true}

func (rd *realDebrid) call(ctx context.Context, method, p string, form url.Values, auth bool, out any) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, rd.base+p, body)
	if err != nil {
		return err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if auth {
		tok, err := rd.token(ctx)
		if err != nil {
			return err
		}
		if tok == "" {
			return errNoToken
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := rd.client.Do(req)
	if err != nil {
		return retryCode("rd_connect")
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return retryCode("rd_connect")
	}
	if res.StatusCode >= 300 {
		var e rdError
		json.Unmarshal(b, &e)
		code := "rd_" + safeCode(e.Error)
		if e.Error == "" {
			code = "rd_http"
		}
		if e.Error == "bad_token" || res.StatusCode == http.StatusUnauthorized {
			return failCode("rd_bad_token")
		}
		if rdRetry[e.Error] || res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
			return retryCode(code)
		}
		return failCode(code)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			return retryCode("rd_answer")
		}
	}
	return nil
}

// safeCode lässt in einem Fehlercode des Dienstes nur Kleinbuchstaben, Ziffern und _ stehen.
func safeCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
		}
		if b.Len() >= 40 {
			break
		}
	}
	return b.String()
}

// supports sagt, ob Real-Debrid den Rechner kennt. Ohne Token immer nein. Die Liste wird einmal am Tag
// geholt; scheitert das, gilt die alte Liste weiter.
func (rd *realDebrid) supports(ctx context.Context, host string) (bool, error) {
	tok, err := rd.token(ctx)
	if err != nil {
		return false, err
	}
	if tok == "" || host == "" {
		return false, nil
	}
	rd.mu.Lock()
	fresh := rd.domains != nil && rd.now().Sub(rd.domainsAt) < 24*time.Hour
	rd.mu.Unlock()
	if !fresh {
		var list []string
		if err := rd.call(ctx, http.MethodGet, "/hosts/domains", nil, false, &list); err == nil {
			m := make(map[string]bool, len(list))
			for _, d := range list {
				m[strings.ToLower(strings.TrimPrefix(d, "www."))] = true
			}
			rd.mu.Lock()
			rd.domains, rd.domainsAt = m, rd.now()
			rd.mu.Unlock()
		}
	}
	rd.mu.Lock()
	defer rd.mu.Unlock()
	for h := host; h != ""; {
		if rd.domains[h] {
			return true, nil
		}
		i := strings.IndexByte(h, '.')
		if i < 0 {
			break
		}
		h = h[i+1:]
		if !strings.Contains(h, ".") {
			break
		}
	}
	return false, nil
}

// unrestrict verwandelt einen Hoster-Link in den direkten Download.
func (rd *realDebrid) unrestrict(ctx context.Context, link, password string) (resolved, error) {
	form := url.Values{"link": {link}}
	if password != "" {
		form.Set("password", password)
	}
	var out struct {
		Filename string `json:"filename"`
		Filesize int64  `json:"filesize"`
		Download string `json:"download"`
	}
	if err := rd.call(ctx, http.MethodPost, "/unrestrict/link", form, true, &out); err != nil {
		return resolved{}, err
	}
	if _, err := parseLink(out.Download); err != nil {
		return resolved{}, retryCode("rd_answer")
	}
	return resolved{URL: out.Download, Name: out.Filename, Size: out.Filesize, Via: "realdebrid"}, nil
}

// rdUser ist der Stand des Kontos für die Oberfläche.
type rdUser struct {
	Username   string `json:"username"`
	Type       string `json:"type"`
	Expiration string `json:"expiration"`
}

func (rd *realDebrid) user(ctx context.Context) (rdUser, error) {
	var u rdUser
	err := rd.call(ctx, http.MethodGet, "/user", nil, true, &u)
	return u, err
}
