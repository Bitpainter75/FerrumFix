package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// Premiumize.me: Schnittstelle unter https://www.premiumize.me/api, Anmeldung mit dem API-Schlüssel
// (Authorization: Bearer). Fehler kommen meist mit Status 200 und "status":"error". Ein Kennwort für
// Links kennt der direkte Weg nicht.

const premiumizeBase = "https://www.premiumize.me/api"

type premiumize struct {
	base   string
	client *http.Client
}

func (pm *premiumize) id() string   { return "premiumize" }
func (pm *premiumize) name() string { return "Premiumize.me" }
func (pm *premiumize) login() bool  { return false }

var pmErrors = map[string]string{
	"authentication_failed": svcBadToken, "permission_denied": svcPremium, "not_found": "offline",
	"service_unsupported": svcUnsupported, "invalid_request": svcUnsupported,
	"link_generation_failed": svcUnavailable, "transient_error": svcUnavailable, "service_down": svcUnavailable,
	"semi_permanent_error": svcUnavailable, "rate_limit_reached": svcUnavailable,
	"service_limit_reached": svcLimit, "account_limit_reached": svcLimit,
}

func (pm *premiumize) call(ctx context.Context, req *http.Request, token string, out any) error {
	if token != "" {
		bearer(req, token)
	}
	status, b, err := svcCall(ctx, pm.client, pm.id(), req)
	if err != nil {
		return err
	}
	var env struct {
		Status  string `json:"status"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	json.Unmarshal(b, &env)
	if env.Status != "success" {
		if kind, ok := pmErrors[env.Code]; ok {
			return svcError(pm.id(), kind)
		}
		if strings.Contains(strings.ToLower(env.Message), "not logged in") || status == http.StatusUnauthorized {
			return svcError(pm.id(), svcBadToken)
		}
		if status == http.StatusTooManyRequests || status >= 500 || env.Status == "" {
			return svcError(pm.id(), svcUnavailable)
		}
		return svcError(pm.id(), svcFailed)
	}
	if out != nil && json.Unmarshal(b, out) != nil {
		return svcError(pm.id(), svcAnswer)
	}
	return nil
}

func (pm *premiumize) domains(ctx context.Context, c credential) ([]string, error) {
	var d struct {
		DirectDL []string            `json:"directdl"`
		Aliases  map[string][]string `json:"aliases"`
	}
	if err := pm.call(ctx, formReq(http.MethodGet, pm.base+"/services/list", nil), c.Token, &d); err != nil {
		return nil, err
	}
	var out []string
	for _, n := range d.DirectDL {
		out = append(out, n)
		out = append(out, d.Aliases[n]...)
	}
	return out, nil
}

func (pm *premiumize) unrestrict(ctx context.Context, c credential, link, _ string) (resolved, error) {
	var d struct {
		Content []struct {
			Path string `json:"path"`
			Size int64  `json:"size"`
			Link string `json:"link"`
		} `json:"content"`
	}
	if err := pm.call(ctx, formReq(http.MethodPost, pm.base+"/transfer/directdl", url.Values{"src": {link}}), c.Token, &d); err != nil {
		return resolved{}, err
	}
	if len(d.Content) == 0 {
		return resolved{}, svcError(pm.id(), svcAnswer)
	}
	f := d.Content[0]
	u, err := serviceURL(pm.id(), f.Link)
	if err != nil {
		return resolved{}, err
	}
	return resolved{URL: u, Name: path.Base(f.Path), Size: f.Size, Via: pm.id()}, nil
}

func (pm *premiumize) account(ctx context.Context, c credential) (accountInfo, error) {
	var d struct {
		CustomerID   any `json:"customer_id"`
		PremiumUntil any `json:"premium_until"`
	}
	if err := pm.call(ctx, formReq(http.MethodGet, pm.base+"/account/info", nil), c.Token, &d); err != nil {
		return accountInfo{}, err
	}
	exp := unixTime(d.PremiumUntil)
	user := ""
	if d.CustomerID != nil {
		user = strings.TrimSuffix(fmt.Sprint(d.CustomerID), ".0")
		if f, ok := d.CustomerID.(float64); ok {
			user = fmt.Sprintf("%.0f", f)
		}
	}
	return accountInfo{User: user, Premium: exp != "", Expires: exp}, nil
}
