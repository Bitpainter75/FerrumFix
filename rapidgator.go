package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Rapidgator: Schnittstelle unter https://rapidgator.net/api/v2, Anmeldung mit E-Mail und Kennwort des
// Kontos; die Sitzung (token) hält nur der Speicher und wird bei Ablauf neu geholt. Falsche Kennwörter
// sperren die Adresse, deshalb wird eine abgelehnte Anmeldung nie wiederholt.

const rapidgatorBase = "https://rapidgator.net/api/v2"

var rapidgatorFile = regexp.MustCompile(`^/file/([0-9a-zA-Z]+)(?:/|$)`)

type rapidgator struct {
	base   string
	client *http.Client

	mu      sync.Mutex
	session string
	sessFor [32]byte
}

func (rg *rapidgator) id() string   { return "rapidgator" }
func (rg *rapidgator) name() string { return "Rapidgator" }
func (rg *rapidgator) login() bool  { return true }

func (rg *rapidgator) domains(context.Context, credential) ([]string, error) {
	return []string{"rapidgator.net", "rg.to", "rapidgator.asia"}, nil
}

// rgUser ist der Stand des Kontos in Antworten.
type rgUser struct {
	Email          string `json:"email"`
	IsPremium      bool   `json:"is_premium"`
	PremiumEndTime any    `json:"premium_end_time"`
}

func (rg *rapidgator) call(ctx context.Context, p string, q url.Values, out any) (int, error) {
	status, b, err := svcCall(ctx, rg.client, rg.id(), formReq(http.MethodPost, rg.base+p, q))
	if err != nil {
		return 0, err
	}
	var env struct {
		Response json.RawMessage `json:"response"`
		Status   int             `json:"status"`
		Details  string          `json:"details"`
	}
	json.Unmarshal(b, &env)
	if env.Status == 0 {
		env.Status = status
	}
	if env.Status != 200 {
		d := strings.ToLower(env.Details)
		switch {
		case env.Status == http.StatusUnauthorized:
			return env.Status, svcError(rg.id(), svcBadToken)
		case env.Status == http.StatusNotFound && strings.Contains(d, "file"):
			return env.Status, svcError(rg.id(), "offline")
		case strings.Contains(d, "traffic") || strings.Contains(d, "limit"):
			return env.Status, svcError(rg.id(), svcLimit)
		case strings.Contains(d, "premium"):
			return env.Status, svcError(rg.id(), svcPremium)
		case env.Status == http.StatusTooManyRequests || env.Status >= 500:
			return env.Status, svcError(rg.id(), svcUnavailable)
		}
		return env.Status, svcError(rg.id(), svcFailed)
	}
	if out != nil && json.Unmarshal(env.Response, out) != nil {
		return env.Status, svcError(rg.id(), svcAnswer)
	}
	return env.Status, nil
}

// signIn meldet sich an und merkt die Sitzung für diesen Zugang.
func (rg *rapidgator) signIn(ctx context.Context, c credential) (string, rgUser, error) {
	var out struct {
		Token string `json:"token"`
		User  rgUser `json:"user"`
	}
	if _, err := rg.call(ctx, "/user/login", url.Values{"login": {c.User}, "password": {c.Password}}, &out); err != nil {
		return "", rgUser{}, err
	}
	if out.Token == "" {
		return "", rgUser{}, svcError(rg.id(), svcAnswer)
	}
	rg.mu.Lock()
	rg.session, rg.sessFor = out.Token, credKey(c)
	rg.mu.Unlock()
	return out.Token, out.User, nil
}

func credKey(c credential) [32]byte { return sha256.Sum256([]byte(c.User + "\x00" + c.Password)) }

// withSession ruft f mit einer gültigen Sitzung auf; ist sie abgelaufen, einmal neu anmelden.
func (rg *rapidgator) withSession(ctx context.Context, c credential, f func(token string) (int, error)) error {
	rg.mu.Lock()
	tok := ""
	if rg.sessFor == credKey(c) {
		tok = rg.session
	}
	rg.mu.Unlock()
	fresh := false
	if tok == "" {
		var err error
		if tok, _, err = rg.signIn(ctx, c); err != nil {
			return err
		}
		fresh = true
	}
	status, err := f(tok)
	if status == http.StatusUnauthorized && !fresh {
		if tok, _, err = rg.signIn(ctx, c); err != nil {
			return err
		}
		_, err = f(tok)
	}
	return err
}

func (rg *rapidgator) unrestrict(ctx context.Context, c credential, link, _ string) (resolved, error) {
	u, err := url.Parse(link)
	if err != nil {
		return resolved{}, svcError(rg.id(), svcUnsupported)
	}
	m := rapidgatorFile.FindStringSubmatch(u.Path)
	if m == nil {
		return resolved{}, svcError(rg.id(), svcUnsupported)
	}
	var info struct {
		File struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"file"`
	}
	var dl struct {
		URL   string `json:"download_url"`
		Delay int    `json:"delay"`
	}
	err = rg.withSession(ctx, c, func(tok string) (int, error) {
		if s, err := rg.call(ctx, "/file/info", url.Values{"file_id": {m[1]}, "token": {tok}}, &info); err != nil {
			return s, err
		}
		return rg.call(ctx, "/file/download", url.Values{"file_id": {m[1]}, "token": {tok}}, &dl)
	})
	if err != nil {
		return resolved{}, err
	}
	if dl.Delay > 0 && dl.Delay <= 600 {
		if err := sleepCtx(ctx, time.Duration(dl.Delay)*time.Second); err != nil {
			return resolved{}, err
		}
	}
	d, err := serviceURL(rg.id(), dl.URL)
	if err != nil {
		return resolved{}, err
	}
	return resolved{URL: d, Name: info.File.Name, Size: info.File.Size, Via: rg.id()}, nil
}

func (rg *rapidgator) account(ctx context.Context, c credential) (accountInfo, error) {
	_, u, err := rg.signIn(ctx, c)
	if err != nil {
		return accountInfo{}, err
	}
	return accountInfo{User: u.Email, Premium: u.IsPremium, Expires: unixTime(u.PremiumEndTime)}, nil
}
