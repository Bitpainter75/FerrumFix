package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// Debrid-Link: Schnittstelle unter https://debrid-link.com/api/v2, Anmeldung mit einem API-Schlüssel des
// Kontos (Authorization: Bearer), Körper als JSON.

const debridLinkBase = "https://debrid-link.com/api/v2"

type debridLink struct {
	base   string
	client *http.Client
	poll   time.Duration
	now    func() time.Time
}

func (dl *debridLink) id() string   { return "debridlink" }
func (dl *debridLink) name() string { return "Debrid-Link" }
func (dl *debridLink) login() bool  { return false }

var dlErrors = map[string]string{
	"badToken": svcBadToken, "fileNotFound": "offline", "hostNotValid": svcUnsupported, "badFileUrl": svcUnsupported,
	"maintenanceHost": svcUnavailable, "fileNotAvailable": svcUnavailable, "notDebrid": svcUnavailable, "freeServerOverload": svcUnavailable,
	"internalError": svcUnavailable, "floodDetected": svcUnavailable, "serverNotAllowed": svcUnavailable,
	"maxLink": svcLimit, "maxLinkHost": svcLimit, "maxData": svcLimit, "maxDataHost": svcLimit,
	"notFreeHost": svcPremium, "unverifiedEmail": svcPremium, "badFilePassword": svcPassword, "notAddTorrent": svcUnsupported,
}

func (dl *debridLink) call(ctx context.Context, req *http.Request, token string, out any) error {
	if token != "" {
		bearer(req, token)
	}
	status, b, err := svcCall(ctx, dl.client, dl.id(), req)
	if err != nil {
		return err
	}
	var env struct {
		Success bool            `json:"success"`
		Error   string          `json:"error"`
		Value   json.RawMessage `json:"value"`
	}
	json.Unmarshal(b, &env)
	if !env.Success {
		if kind, ok := dlErrors[env.Error]; ok {
			return svcError(dl.id(), kind)
		}
		switch {
		case status == http.StatusUnauthorized:
			return svcError(dl.id(), svcBadToken)
		case status == http.StatusTooManyRequests || status >= 500 || env.Error == "":
			return svcError(dl.id(), svcUnavailable)
		}
		return svcError(dl.id(), svcFailed)
	}
	if out != nil && json.Unmarshal(env.Value, out) != nil {
		return svcError(dl.id(), svcAnswer)
	}
	return nil
}

func (dl *debridLink) domains(ctx context.Context, _ credential) ([]string, error) {
	var list []struct {
		Domains []string `json:"domains"`
		Status  int      `json:"status"`
	}
	if err := dl.call(ctx, formReq(http.MethodGet, dl.base+"/downloader/hosts?keys=name,domains,status", nil), "", &list); err != nil {
		return nil, err
	}
	var out []string
	for _, h := range list {
		if h.Status >= 1 {
			out = append(out, h.Domains...)
		}
	}
	return out, nil
}

type dlFile struct {
	Name         string `json:"name"`
	DownloadURL  string `json:"downloadUrl"`
	Size         int64  `json:"size"`
	IsProcessing bool   `json:"isProcessing"`
}

func (dl *debridLink) unrestrict(ctx context.Context, c credential, link, password string) (resolved, error) {
	body := map[string]string{"url": link}
	if password != "" {
		body["password"] = password
	}
	// Selten bereitet der Dienst die Datei erst vor; dann nach kurzer Pause noch einmal fragen.
	for try := 0; ; try++ {
		var raw json.RawMessage
		if err := dl.call(ctx, jsonReq(http.MethodPost, dl.base+"/downloader/add", body), c.Token, &raw); err != nil {
			return resolved{}, err
		}
		var f dlFile
		if json.Unmarshal(raw, &f) != nil {
			var list []dlFile
			if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
				return resolved{}, svcError(dl.id(), svcAnswer)
			}
			f = list[0]
		}
		if f.IsProcessing && try < 60 {
			if err := sleepCtx(ctx, dl.poll); err != nil {
				return resolved{}, err
			}
			continue
		}
		u, err := serviceURL(dl.id(), f.DownloadURL)
		if err != nil {
			return resolved{}, err
		}
		return resolved{URL: u, Name: f.Name, Size: f.Size, Via: dl.id()}, nil
	}
}

func (dl *debridLink) account(ctx context.Context, c credential) (accountInfo, error) {
	var d struct {
		Username    string `json:"username"`
		AccountType int    `json:"accountType"`
		PremiumLeft int64  `json:"premiumLeft"`
	}
	if err := dl.call(ctx, formReq(http.MethodGet, dl.base+"/account/infos", nil), c.Token, &d); err != nil {
		return accountInfo{}, err
	}
	a := accountInfo{User: d.Username, Premium: d.AccountType > 0}
	if d.AccountType == 1 && d.PremiumLeft > 0 {
		a.Expires = dl.now().Add(time.Duration(d.PremiumLeft) * time.Second).UTC().Format(time.RFC3339)
	}
	return a, nil
}
