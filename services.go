package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Dienste, die Links von Hostern in direkte Downloads verwandeln: Multi-Hoster (ein Konto für viele
// Hoster) und einzelne Hoster mit eigenem Premium-Konto. Die Zugänge hält nur der Kern, verschlüsselt;
// das Plugin liest sie bei Bedarf und behält sie höchstens eine Minute im Speicher.

// credential ist der Zugang zu einem Dienst: ein Token oder Benutzer und Kennwort.
type credential struct {
	Token    string
	User     string
	Password string
}

func (c credential) empty() bool { return c.Token == "" && (c.User == "" || c.Password == "") }

// accountInfo ist der Stand eines Kontos für die Oberfläche.
type accountInfo struct {
	User    string `json:"user,omitempty"`
	Premium bool   `json:"premium"`
	Type    string `json:"type,omitempty"`
	// Expires im Format RFC 3339, leer wenn unbekannt oder ohne Ablauf.
	Expires string `json:"expires,omitempty"`
}

// service ist ein Dienst. Fehler sind codeError mit Codes "<id>_<art>" (siehe svcError) oder
// "offline", wenn die Datei sicher nicht mehr da ist.
type service interface {
	id() string
	name() string
	// login: Benutzer und Kennwort statt eines Tokens.
	login() bool
	// domains liefert die Rechner, deren Links der Dienst laden kann.
	domains(ctx context.Context, c credential) ([]string, error)
	unrestrict(ctx context.Context, c credential, link, password string) (resolved, error)
	account(ctx context.Context, c credential) (accountInfo, error)
}

// Arten von Fehlern der Dienste; die Oberfläche setzt den Namen des Dienstes davor.
const (
	svcBadToken    = "bad_token"   // Zugang ungültig
	svcUnsupported = "unsupported" // Hoster oder Link nicht unterstützt
	svcUnavailable = "unavailable" // vorübergehend nicht verfügbar (Wartung, Hoster gestört)
	svcLimit       = "limit"       // Volumen oder Grenze erreicht
	svcPremium     = "premium"     // nur mit Premium-Konto
	svcPassword    = "password"    // Kennwort des Links falsch oder nötig
	svcConnect     = "connect"     // keine Verbindung
	svcAnswer      = "answer"      // unerwartete Antwort
	svcFailed      = "failed"      // sonstiger Fehler
)

// svcError baut den Fehler eines Dienstes; retry sagt, ob ein späterer Versuch helfen kann.
func svcError(id, kind string) error {
	if kind == "offline" {
		return failCode("offline")
	}
	code := id + "_" + kind
	switch kind {
	case svcUnavailable, svcLimit, svcConnect, svcAnswer:
		return retryCode(code)
	}
	return failCode(code)
}

// readJSON liest eine Antwort (höchstens 4 MB) und entschlüsselt sie, wenn out nicht nil ist.
func readJSON(res *http.Response, out any) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			return b, err
		}
	}
	return b, nil
}

// safeCode lässt in einem Fehlercode eines Dienstes nur Kleinbuchstaben, Ziffern und _ stehen.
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

// hoster ist ein Dienst samt Zugang und zwischengespeicherter Liste der Rechner.
type hoster struct {
	svc service
	// cred liest den Zugang aus dem Kern (leer: nicht eingerichtet).
	cred func(ctx context.Context) (credential, error)
	// set speichert den Zugang im Kern (leer: löschen).
	set func(ctx context.Context, c credential) error
	now func() time.Time

	mu        sync.Mutex
	domainSet map[string]bool
	domainsAt time.Time
	domainsOf string // für welchen Zugang die Liste gilt
}

// listError: der Dienst konnte seine Liste der Rechner nicht nennen, und es gibt keine ältere.
type listError struct{ error }

func (e listError) Unwrap() error { return e.error }

// supports sagt, ob der Dienst den Rechner kennt. Ohne Zugang immer nein. Die Liste wird einmal am Tag
// geholt; scheitert das, gilt die alte Liste weiter, ohne eine alte kommt listError.
func (h *hoster) supports(ctx context.Context, host string) (bool, credential, error) {
	c, err := h.cred(ctx)
	if err != nil || c.empty() || host == "" {
		return false, c, err
	}
	key := c.Token + "\x00" + c.User
	h.mu.Lock()
	fresh := h.domainSet != nil && h.domainsOf == key && h.now().Sub(h.domainsAt) < 24*time.Hour
	h.mu.Unlock()
	if !fresh {
		list, err := h.svc.domains(ctx, c)
		if err == nil {
			m := make(map[string]bool, len(list))
			for _, d := range list {
				if d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "www."); d != "" {
					m[d] = true
				}
			}
			h.mu.Lock()
			h.domainSet, h.domainsAt, h.domainsOf = m, h.now(), key
			h.mu.Unlock()
		} else {
			h.mu.Lock()
			none := h.domainSet == nil
			h.mu.Unlock()
			if none {
				return false, c, listError{err}
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for d := host; d != ""; {
		if h.domainSet[d] {
			return true, c, nil
		}
		i := strings.IndexByte(d, '.')
		if i < 0 {
			break
		}
		d = d[i+1:]
		if !strings.Contains(d, ".") {
			break
		}
	}
	return false, c, nil
}

// forget verwirft die Liste der Rechner (nach einem neuen Zugang).
func (h *hoster) forget() {
	h.mu.Lock()
	h.domainSet = nil
	h.mu.Unlock()
}

// hosters sind alle bekannten Dienste in fester Grundreihenfolge.
type hosters struct {
	list []*hoster
	byID map[string]*hoster
}

func newHosters(list ...*hoster) *hosters {
	h := &hosters{list: list, byID: map[string]*hoster{}}
	for _, x := range list {
		if x.now == nil {
			x.now = time.Now
		}
		h.byID[x.svc.id()] = x
	}
	return h
}

func (h *hosters) ids() []string {
	ids := make([]string, len(h.list))
	for i, x := range h.list {
		ids[i] = x.svc.id()
	}
	return ids
}

// order bringt eine gespeicherte Reihenfolge in Form: nur bekannte Dienste, jeder einmal, fehlende
// (etwa neue einer späteren Fassung) hinten in der Grundreihenfolge.
func (h *hosters) order(saved []string) []string {
	out := make([]string, 0, len(h.list))
	for _, id := range saved {
		if h.byID[id] != nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, id := range h.ids() {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// svcCall führt eine Anfrage aus und liefert Status und Körper (höchstens 4 MB).
func svcCall(ctx context.Context, client *http.Client, id string, req *http.Request) (int, []byte, error) {
	res, err := client.Do(req.WithContext(ctx))
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, svcError(id, svcConnect)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return 0, nil, svcError(id, svcConnect)
	}
	return res.StatusCode, b, nil
}

// formReq baut eine Anfrage mit Formular (form nil: ohne Körper).
func formReq(method, u string, form url.Values) *http.Request {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, u, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req
}

// jsonReq baut eine Anfrage mit JSON-Körper.
func jsonReq(method, u string, v any) *http.Request {
	b, _ := json.Marshal(v)
	req, _ := http.NewRequest(method, u, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func bearer(req *http.Request, token string) *http.Request {
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// sleepCtx wartet d oder bis ctx endet.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// unixTime macht aus Sekunden seit 1970 (Zahl oder Text) eine Zeit nach RFC 3339; 0 heißt leer.
func unixTime(v any) string {
	var n int64
	switch x := v.(type) {
	case float64:
		n = int64(x)
	case string:
		n, _ = strconv.ParseInt(x, 10, 64)
	}
	if n <= 0 {
		return ""
	}
	return time.Unix(n, 0).UTC().Format(time.RFC3339)
}

// serviceURL prüft eine Download-Adresse aus der Antwort eines Dienstes.
func serviceURL(id, raw string) (string, error) {
	if _, err := parseLink(raw); err != nil {
		return "", svcError(id, svcAnswer)
	}
	return raw, nil
}
