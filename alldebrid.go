package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// AllDebrid: Schnittstelle unter https://api.alldebrid.com/v4, Anmeldung mit dem API-Schlüssel
// (Authorization: Bearer). Manche Links liefert der Dienst verzögert; dann wird alle 5 s nachgefragt.

const allDebridBase = "https://api.alldebrid.com/v4"

type allDebrid struct {
	base   string
	client *http.Client
	poll   time.Duration
}

func (ad *allDebrid) id() string   { return "alldebrid" }
func (ad *allDebrid) name() string { return "AllDebrid" }
func (ad *allDebrid) login() bool  { return false }

var adErrors = map[string]string{
	"AUTH_MISSING_APIKEY": svcBadToken, "AUTH_BAD_APIKEY": svcBadToken, "AUTH_BLOCKED": svcBadToken, "AUTH_USER_BANNED": svcBadToken,
	"LINK_DOWN": "offline", "LINK_HOST_NOT_SUPPORTED": svcUnsupported, "LINK_NOT_SUPPORTED": svcUnsupported, "LINK_IS_MISSING": svcUnsupported,
	"LINK_HOST_UNAVAILABLE": svcUnavailable, "LINK_TEMPORARY_UNAVAILABLE": svcUnavailable, "NO_SERVER": svcUnavailable, "LINK_HOST_FULL": svcUnavailable,
	"LINK_HOST_LIMIT_REACHED": svcLimit, "LINK_TOO_MANY_DOWNLOADS": svcLimit, "FREE_TRIAL_LIMIT_REACHED": svcLimit, "MUST_BE_PREMIUM": svcPremium,
	"LINK_PASS_PROTECTED": svcPassword,
}

func (ad *allDebrid) call(ctx context.Context, req *http.Request, token string, out any) error {
	if token != "" {
		bearer(req, token)
	}
	status, b, err := svcCall(ctx, ad.client, ad.id(), req)
	if err != nil {
		return err
	}
	var env struct {
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
		Error  struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.Unmarshal(b, &env)
	if env.Status != "success" {
		if kind, ok := adErrors[env.Error.Code]; ok {
			return svcError(ad.id(), kind)
		}
		switch {
		case status == http.StatusUnauthorized:
			return svcError(ad.id(), svcBadToken)
		case status == http.StatusTooManyRequests || status >= 500 || env.Status == "":
			return svcError(ad.id(), svcUnavailable)
		}
		return svcError(ad.id(), svcFailed)
	}
	if out != nil && json.Unmarshal(env.Data, out) != nil {
		return svcError(ad.id(), svcAnswer)
	}
	return nil
}

func (ad *allDebrid) domains(ctx context.Context, _ credential) ([]string, error) {
	var d struct {
		Hosts []string `json:"hosts"`
	}
	if err := ad.call(ctx, formReq(http.MethodGet, ad.base+"/hosts/domains", nil), "", &d); err != nil {
		return nil, err
	}
	// Weiterleitungen (Linkschutz-Dienste, Ordner) gibt AllDebrid über einen eigenen Weg als Liste
	// von Links zurück; das kann FerrumFix noch nicht, deshalb nur die Hoster.
	return d.Hosts, nil
}

func (ad *allDebrid) unrestrict(ctx context.Context, c credential, link, password string) (resolved, error) {
	form := url.Values{"link": {link}}
	if password != "" {
		form.Set("password", password)
	}
	var out struct {
		Link     string `json:"link"`
		Filename string `json:"filename"`
		Filesize int64  `json:"filesize"`
		Delayed  int64  `json:"delayed"`
	}
	if err := ad.call(ctx, formReq(http.MethodPost, ad.base+"/link/unlock", form), c.Token, &out); err != nil {
		return resolved{}, err
	}
	if out.Delayed > 0 {
		// Der Dienst bereitet die Datei erst vor: höchstens 10 Minuten nachfragen.
		deadline := time.Now().Add(10 * time.Minute)
		for {
			if err := sleepCtx(ctx, ad.poll); err != nil {
				return resolved{}, err
			}
			var d struct {
				Status int    `json:"status"`
				Link   string `json:"link"`
			}
			form := url.Values{"id": {strconv.FormatInt(out.Delayed, 10)}}
			if err := ad.call(ctx, formReq(http.MethodPost, ad.base+"/link/delayed", form), c.Token, &d); err != nil {
				return resolved{}, err
			}
			if d.Status == 2 {
				out.Link = d.Link
				break
			}
			if d.Status == 3 {
				return resolved{}, svcError(ad.id(), svcFailed)
			}
			if time.Now().After(deadline) {
				return resolved{}, svcError(ad.id(), svcUnavailable)
			}
		}
	}
	u, err := serviceURL(ad.id(), out.Link)
	if err != nil {
		return resolved{}, err
	}
	return resolved{URL: u, Name: out.Filename, Size: out.Filesize, Via: ad.id()}, nil
}

func (ad *allDebrid) account(ctx context.Context, c credential) (accountInfo, error) {
	var d struct {
		User struct {
			Username     string `json:"username"`
			IsPremium    bool   `json:"isPremium"`
			PremiumUntil any    `json:"premiumUntil"`
		} `json:"user"`
	}
	if err := ad.call(ctx, formReq(http.MethodGet, ad.base+"/user", nil), c.Token, &d); err != nil {
		return accountInfo{}, err
	}
	return accountInfo{User: d.User.Username, Premium: d.User.IsPremium, Expires: unixTime(d.User.PremiumUntil)}, nil
}
