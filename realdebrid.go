package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Real-Debrid: Schnittstelle unter https://api.real-debrid.com/rest/1.0, Anmeldung mit dem API-Token
// des Kontos (Kopfzeile Authorization: Bearer).

const realDebridBase = "https://api.real-debrid.com/rest/1.0"

type realDebrid struct {
	base   string
	client *http.Client
}

func (rd *realDebrid) id() string   { return "realdebrid" }
func (rd *realDebrid) name() string { return "Real-Debrid" }
func (rd *realDebrid) login() bool  { return false }

// rdErrors ordnet Fehler der Schnittstelle den Arten zu.
var rdErrors = map[string]string{
	"bad_token": svcBadToken, "permission_denied": svcPremium, "unavailable_file": "offline", "file_unavailable": "offline",
	"hoster_unsupported": svcUnsupported, "hoster_not_free": svcPremium, "hoster_unavailable": svcUnavailable,
	"hoster_in_maintenance": svcUnavailable, "service_unavailable": svcUnavailable, "too_many_requests": svcUnavailable,
	"fair_usage_limit": svcLimit, "traffic_exhausted": svcLimit, "hoster_limit_reached": svcLimit,
	"wrong_password": svcPassword, "password_protected": svcPassword, "unsupported_link": svcUnsupported,
}

func (rd *realDebrid) call(ctx context.Context, method, p string, form url.Values, token string, out any) error {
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
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := rd.client.Do(req)
	if err != nil {
		return svcError(rd.id(), svcConnect)
	}
	defer res.Body.Close()
	b, err := readJSON(res, nil)
	if err != nil {
		return svcError(rd.id(), svcConnect)
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		json.Unmarshal(b, &e)
		if kind, ok := rdErrors[e.Error]; ok {
			return svcError(rd.id(), kind)
		}
		switch {
		case res.StatusCode == http.StatusUnauthorized:
			return svcError(rd.id(), svcBadToken)
		case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
			return svcError(rd.id(), svcUnavailable)
		}
		return svcError(rd.id(), svcFailed)
	}
	if out != nil && json.Unmarshal(b, out) != nil {
		return svcError(rd.id(), svcAnswer)
	}
	return nil
}

func (rd *realDebrid) domains(ctx context.Context, _ credential) ([]string, error) {
	var list []string
	err := rd.call(ctx, http.MethodGet, "/hosts/domains", nil, "", &list)
	return list, err
}

func (rd *realDebrid) unrestrict(ctx context.Context, c credential, link, password string) (resolved, error) {
	form := url.Values{"link": {link}}
	if password != "" {
		form.Set("password", password)
	}
	var out struct {
		Filename string `json:"filename"`
		Filesize int64  `json:"filesize"`
		Download string `json:"download"`
	}
	if err := rd.call(ctx, http.MethodPost, "/unrestrict/link", form, c.Token, &out); err != nil {
		return resolved{}, err
	}
	if _, err := parseLink(out.Download); err != nil {
		return resolved{}, svcError(rd.id(), svcAnswer)
	}
	return resolved{URL: out.Download, Name: out.Filename, Size: out.Filesize, Via: rd.id()}, nil
}

func (rd *realDebrid) account(ctx context.Context, c credential) (accountInfo, error) {
	var u struct {
		Username   string `json:"username"`
		Type       string `json:"type"`
		Expiration string `json:"expiration"`
	}
	if err := rd.call(ctx, http.MethodGet, "/user", nil, c.Token, &u); err != nil {
		return accountInfo{}, err
	}
	return accountInfo{User: u.Username, Premium: u.Type == "premium", Type: u.Type, Expires: u.Expiration}, nil
}
