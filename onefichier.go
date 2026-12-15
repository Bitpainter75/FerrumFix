package main

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"sync"
	"time"
)

// 1fichier: Schnittstelle unter https://api.1fichier.com/v1, Anmeldung mit dem API-Schlüssel
// (Authorization: Bearer), alle Aufrufe POST mit JSON. Download-Adressen gibt es nur für Kunden.
// Höchstens drei Anfragen je Sekunde; wiederholte Fehler sperren Adresse und Konto eine Weile, deshalb
// werden Fehler bei Zugang und Datei nie automatisch wiederholt.

const oneFichierBase = "https://api.1fichier.com/v1"

// Links von 1fichier: Rechner der Liste, Kennung nach "?".
var oneFichierLink = regexp.MustCompile(`^https?://(?:www\.)?[a-z0-9.-]+/\?[0-9a-z]{5,20}(?:&|$)`)

type oneFichier struct {
	base   string
	client *http.Client
	gap    time.Duration

	mu   sync.Mutex
	last time.Time
}

func (of *oneFichier) id() string   { return "onefichier" }
func (of *oneFichier) name() string { return "1fichier" }
func (of *oneFichier) login() bool  { return false }

func (of *oneFichier) domains(context.Context, credential) ([]string, error) {
	return []string{"1fichier.com", "alterupload.com", "cjoint.net", "desfichiers.com", "dfichiers.com", "megadl.fr",
		"mesfichiers.org", "piecejointe.net", "pjointe.com", "tenvoi.com", "dl4free.com"}, nil
}

func (of *oneFichier) call(ctx context.Context, p string, body any, token string, out any) error {
	// Abstand zwischen zwei Anfragen einhalten.
	of.mu.Lock()
	wait := of.gap - time.Since(of.last)
	if wait > 0 {
		of.mu.Unlock()
		if err := sleepCtx(ctx, wait); err != nil {
			return err
		}
		of.mu.Lock()
	}
	of.last = time.Now()
	of.mu.Unlock()
	status, b, err := svcCall(ctx, of.client, of.id(), bearer(jsonReq(http.MethodPost, of.base+p, body), token))
	if err != nil {
		return err
	}
	var env struct {
		Status string `json:"status"`
	}
	json.Unmarshal(b, &env)
	if status >= 300 || env.Status == "KO" {
		switch {
		case status == http.StatusUnauthorized:
			return svcError(of.id(), svcBadToken)
		case status == http.StatusForbidden:
			return svcError(of.id(), svcPremium)
		case status == http.StatusNotFound || status == http.StatusGone:
			return svcError(of.id(), "offline")
		case status == http.StatusTooManyRequests || status >= 500:
			return svcError(of.id(), svcUnavailable)
		}
		return svcError(of.id(), svcFailed)
	}
	if out != nil && json.Unmarshal(b, out) != nil {
		return svcError(of.id(), svcAnswer)
	}
	return nil
}

func (of *oneFichier) unrestrict(ctx context.Context, c credential, link, password string) (resolved, error) {
	if !oneFichierLink.MatchString(link) {
		return resolved{}, svcError(of.id(), svcUnsupported)
	}
	body := map[string]any{"url": link}
	if password != "" {
		body["pass"] = password
	}
	var info struct {
		Filename string `json:"filename"`
		Size     int64  `json:"size"`
		Pass     int    `json:"pass"`
	}
	if err := of.call(ctx, "/file/info.cgi", body, c.Token, &info); err != nil {
		return resolved{}, err
	}
	if info.Pass == 1 && password == "" {
		return resolved{}, svcError(of.id(), svcPassword)
	}
	var tok struct {
		URL string `json:"url"`
	}
	if err := of.call(ctx, "/download/get_token.cgi", body, c.Token, &tok); err != nil {
		return resolved{}, err
	}
	u, err := serviceURL(of.id(), tok.URL)
	if err != nil {
		return resolved{}, err
	}
	return resolved{URL: u, Name: info.Filename, Size: info.Size, Via: of.id()}, nil
}

func (of *oneFichier) account(ctx context.Context, c credential) (accountInfo, error) {
	var d struct {
		Email string `json:"email"`
		Offer int    `json:"offer"`
		End   string `json:"subscription_end"`
	}
	if err := of.call(ctx, "/user/info.cgi", map[string]any{}, c.Token, &d); err != nil {
		return accountInfo{}, err
	}
	a := accountInfo{User: d.Email, Premium: d.Offer > 0}
	// Zeit in der Zeitzone von Paris.
	if loc, err := time.LoadLocation("Europe/Paris"); err == nil && d.End != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", d.End, loc); err == nil {
			a.Expires = t.UTC().Format(time.RFC3339)
		}
	}
	return a, nil
}
