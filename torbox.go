package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// TorBox: Schnittstelle unter https://api.torbox.app/v1/api, Anmeldung mit dem API-Schlüssel
// (Authorization: Bearer, beim Abholen des Links als Parameter token). Ein Link wird erst angelegt,
// TorBox lädt ihn selbst, dann gibt es die Adresse der Datei.

const torBoxBase = "https://api.torbox.app/v1/api"

type torBox struct {
	base   string
	client *http.Client
	poll   time.Duration
}

func (tb *torBox) id() string   { return "torbox" }
func (tb *torBox) name() string { return "TorBox" }
func (tb *torBox) login() bool  { return false }

var tbErrors = map[string]string{
	"NO_AUTH": svcBadToken, "BAD_TOKEN": svcBadToken, "AUTH_ERROR": svcBadToken, "PLAN_RESTRICTED_FEATURE": svcPremium,
	"UNSUPPORTED_SITE": svcUnsupported, "ITEM_NOT_ALLOWED": svcUnsupported, "INVALID_OPTION": svcUnsupported, "BAD_REQUEST": svcUnsupported,
	"RATE_LIMIT_EXCEEDED": svcUnavailable, "DOWNLOAD_LIMIT_REACHED": svcLimit, "MONTHLY_LIMIT": svcLimit, "COOLDOWN_LIMIT": svcLimit,
	"ACTIVE_LIMIT": svcLimit, "DOWNLOAD_NOT_CACHED": svcUnavailable,
}

func (tb *torBox) call(ctx context.Context, req *http.Request, token string, out any) error {
	if token != "" {
		bearer(req, token)
	}
	status, b, err := svcCall(ctx, tb.client, tb.id(), req)
	if err != nil {
		return err
	}
	var env struct {
		Success bool            `json:"success"`
		Error   string          `json:"error"`
		Data    json.RawMessage `json:"data"`
	}
	json.Unmarshal(b, &env)
	if !env.Success {
		if kind, ok := tbErrors[env.Error]; ok {
			return svcError(tb.id(), kind)
		}
		switch {
		case status == http.StatusUnauthorized:
			return svcError(tb.id(), svcBadToken)
		case status == http.StatusTooManyRequests || status >= 500 || env.Error == "":
			return svcError(tb.id(), svcUnavailable)
		}
		return svcError(tb.id(), svcFailed)
	}
	if out != nil && json.Unmarshal(env.Data, out) != nil {
		return svcError(tb.id(), svcAnswer)
	}
	return nil
}

func (tb *torBox) domains(ctx context.Context, _ credential) ([]string, error) {
	var list []struct {
		Domains []string `json:"domains"`
		Status  bool     `json:"status"`
	}
	if err := tb.call(ctx, formReq(http.MethodGet, tb.base+"/webdl/hosters", nil), "", &list); err != nil {
		return nil, err
	}
	var out []string
	for _, h := range list {
		if h.Status {
			out = append(out, h.Domains...)
		}
	}
	return out, nil
}

// tbItem ist ein Download bei TorBox.
type tbItem struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Size             int64  `json:"size"`
	DownloadState    string `json:"download_state"`
	DownloadPresent  bool   `json:"download_present"`
	DownloadFinished bool   `json:"download_finished"`
	Files            []struct {
		ID   int64  `json:"id"`
		Name string `json:"short_name"`
		Size int64  `json:"size"`
	} `json:"files"`
}

func (tb *torBox) unrestrict(ctx context.Context, c credential, link, password string) (resolved, error) {
	form := url.Values{"link": {link}}
	if password != "" {
		form.Set("password", password)
	}
	var created struct {
		ID int64 `json:"webdownload_id"`
	}
	if err := tb.call(ctx, formReq(http.MethodPost, tb.base+"/webdl/createwebdownload", form), c.Token, &created); err != nil {
		return resolved{}, err
	}
	if created.ID <= 0 {
		return resolved{}, svcError(tb.id(), svcAnswer)
	}
	id := strconv.FormatInt(created.ID, 10)
	// TorBox lädt die Datei selbst; höchstens eine Stunde warten.
	deadline := time.Now().Add(time.Hour)
	var item tbItem
	for {
		var raw json.RawMessage
		if err := tb.call(ctx, formReq(http.MethodGet, tb.base+"/webdl/mylist?bypass_cache=true&id="+id, nil), c.Token, &raw); err != nil {
			return resolved{}, err
		}
		if json.Unmarshal(raw, &item) != nil {
			var list []tbItem
			if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
				return resolved{}, svcError(tb.id(), svcAnswer)
			}
			item = list[0]
		}
		if item.DownloadPresent || item.DownloadFinished {
			break
		}
		switch item.DownloadState {
		case "error", "failed", "stalled":
			return resolved{}, svcError(tb.id(), svcFailed)
		}
		if time.Now().After(deadline) {
			return resolved{}, svcError(tb.id(), svcUnavailable)
		}
		if err := sleepCtx(ctx, tb.poll); err != nil {
			return resolved{}, err
		}
	}
	q := url.Values{"token": {c.Token}, "web_id": {id}}
	name, size := item.Name, item.Size
	if len(item.Files) > 0 {
		q.Set("file_id", strconv.FormatInt(item.Files[0].ID, 10))
		name, size = item.Files[0].Name, item.Files[0].Size
	}
	var dl string
	if err := tb.call(ctx, formReq(http.MethodGet, tb.base+"/webdl/requestdl?"+q.Encode(), nil), "", &dl); err != nil {
		return resolved{}, err
	}
	u, err := serviceURL(tb.id(), dl)
	if err != nil {
		return resolved{}, err
	}
	return resolved{URL: u, Name: name, Size: size, Via: tb.id()}, nil
}

func (tb *torBox) account(ctx context.Context, c credential) (accountInfo, error) {
	var d struct {
		Email        string `json:"email"`
		Plan         int    `json:"plan"`
		Subscribed   bool   `json:"is_subscribed"`
		PremiumUntil string `json:"premium_expires_at"`
	}
	if err := tb.call(ctx, formReq(http.MethodGet, tb.base+"/user/me", nil), c.Token, &d); err != nil {
		return accountInfo{}, err
	}
	return accountInfo{User: d.Email, Premium: d.Plan > 0 || d.Subscribed, Expires: d.PremiumUntil}, nil
}
