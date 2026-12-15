package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumTix/sdk/ferrumnix"
)

// api sind die Wege der Oberfläche (vom Kern unter /api/x/ferrumfix/... durchgereicht).
type api struct {
	q     *queue
	eng   *engine
	rd    *realDebrid
	audit func(ctx context.Context, user ferrumnix.Claims, detail string) error
	// coreRef ist der Rückkanal (für die Kachel).
	coreRef *ferrumnix.Core
	// setToken speichert den Token von Real-Debrid verschlüsselt im Kern (leer: löschen).
	setToken func(ctx context.Context, token string) error
}

func (a *api) core() *ferrumnix.Core { return a.coreRef }

func writeError(w http.ResponseWriter, status int, code string) {
	ferrumnix.WriteError(w, status, code)
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, limit)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

func (a *api) note(r *http.Request, detail string) {
	if a.audit == nil {
		return
	}
	u, _ := ferrumnix.UserFrom(r.Context())
	go a.audit(context.WithoutCancel(r.Context()), u, detail)
}

func (a *api) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", a.state)
	mux.HandleFunc("POST /api/packages", a.add)
	mux.HandleFunc("POST /api/packages/{id}/{action}", a.packageAction)
	mux.HandleFunc("POST /api/links/{id}/{action}", a.linkAction)
	mux.HandleFunc("PUT /api/settings", a.saveSettings)
	mux.HandleFunc("GET /api/realdebrid", a.realDebrid)
	mux.HandleFunc("PUT /api/realdebrid", a.saveRealDebrid)
	mux.HandleFunc("DELETE /api/realdebrid", a.removeRealDebrid)
	return mux
}

// stateView ist der Stand für die Oberfläche.
type stateView struct {
	Packages []Package `json:"packages"`
	Settings Settings  `json:"settings"`
	Speed    int64     `json:"speed"`
	Active   int       `json:"active"`
	Queued   int       `json:"queued"`
}

func (a *api) state(w http.ResponseWriter, r *http.Request) {
	pk, s := a.q.view()
	v := stateView{Packages: pk, Settings: s}
	for _, p := range pk {
		for _, l := range p.Links {
			switch l.State {
			case stDownloading, stResolving:
				v.Active++
				v.Speed += l.Speed
			case stQueued:
				v.Queued++
			}
		}
	}
	ferrumnix.WriteJSON(w, http.StatusOK, v)
}

var reLink = regexp.MustCompile(`https?://[^\s<>"'\x60]+`)

// extractLinks sucht Adressen in eingefügtem Text (auch aus Mails oder Webseiten), ohne
// Doppelte und ohne Satzzeichen am Ende.
func extractLinks(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range reLink.FindAllString(text, -1) {
		m = strings.TrimRight(m, ".,;:!?)]}")
		if _, err := parseLink(m); err != nil || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

type addRequest struct {
	Text     string `json:"text"`
	Name     string `json:"name"`
	Folder   string `json:"folder"`
	Password string `json:"password"`
	Extract  *bool  `json:"extract"`
}

func (a *api) add(w http.ResponseWriter, r *http.Request) {
	var req addRequest
	if !decode(w, r, 2<<20, &req) {
		return
	}
	links := extractLinks(req.Text)
	if len(links) == 0 {
		writeError(w, http.StatusBadRequest, "no_links")
		return
	}
	if len(links) > maxLinksPerAdd {
		writeError(w, http.StatusBadRequest, "too_many_links")
		return
	}
	if len(req.Password) > maxPasswordLen {
		writeError(w, http.StatusBadRequest, "bad_password")
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) > 200 {
		name = name[:200]
	}
	if name == "" {
		name = defaultName(links)
	}
	folder := safeName(req.Folder)
	if folder == "" {
		folder = safeName(name)
	}
	if folder == "" {
		folder = "Downloads"
	}
	var p *Package
	var err error
	a.q.change(func() {
		if len(a.q.packages) >= maxPackages {
			err = errors.New("too_many_packages")
			return
		}
		if a.q.linkCount()+len(links) > maxLinks {
			err = errors.New("too_many_links")
			return
		}
		extract := a.q.settings.Extract
		if req.Extract != nil {
			extract = *req.Extract
		}
		p = &Package{ID: newID(), Name: name, Folder: folder, Created: time.Now(), Password: req.Password, Extract: extract}
		for _, l := range links {
			p.Links = append(p.Links, &Link{ID: newID(), URL: l, Name: safeName(nameFromURL(l)), State: stQueued})
		}
		a.q.packages = append(a.q.packages, p)
	})
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	a.note(r, fmt.Sprintf("added package with %d links", len(links)))
	a.eng.wake()
	ferrumnix.WriteJSON(w, http.StatusCreated, map[string]any{"id": p.ID, "links": len(links)})
}

// defaultName benennt ein Paket nach dem ersten Dateinamen ohne Endung und Teilnummer, sonst nach
// dem Rechner.
func defaultName(links []string) string {
	n := nameFromURL(links[0])
	for _, re := range []*regexp.Regexp{rePartRar, re7zVolume} {
		if m := re.FindStringIndex(n); m != nil {
			n = n[:m[0]]
		}
	}
	n = strings.TrimSuffix(n, path.Ext(n))
	if n = safeName(n); n != "" {
		return n
	}
	if h := hostOf(links[0]); h != "" {
		return h + " " + time.Now().Format("2006-01-02 15.04")
	}
	return "Downloads"
}

func (a *api) packageAction(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("id"), r.PathValue("action")
	var body struct {
		DeleteFiles bool `json:"deleteFiles"`
	}
	if r.ContentLength > 0 && !decode(w, r, 4<<10, &body) {
		return
	}
	var ids []string
	var folder string
	var files []string
	found := false
	a.q.mu.Lock()
	if p, _ := a.q.find(id); p != nil {
		found = true
		folder = folderOf(p)
		for _, l := range p.Links {
			ids = append(ids, l.ID)
			if l.File != "" {
				files = append(files, l.File)
			}
		}
	}
	a.q.mu.Unlock()
	if !found {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	switch action {
	case "pause":
		a.eng.stopLinks(ids, "pause")
		a.eng.wait(ids, 5*time.Second)
		a.q.change(func() {
			if p, _ := a.q.find(id); p != nil {
				for _, l := range p.Links {
					if l.State == stQueued {
						l.State = stPaused
					}
				}
			}
		})
	case "resume", "retry":
		a.eng.clearRetry(ids)
		a.q.change(func() {
			if p, _ := a.q.find(id); p != nil {
				p.Notified = false
				for _, l := range p.Links {
					if l.State == stPaused || (action == "retry" && l.State == stFailed) {
						l.State, l.Error, l.Tries = stQueued, "", 0
					}
				}
				if action == "retry" && (p.ExtractState == exFailed || p.ExtractState == exPassword) {
					p.ExtractState, p.ExtractError = exNone, ""
				}
			}
		})
	case "extract":
		a.q.change(func() {
			if p, _ := a.q.find(id); p != nil {
				p.Extract, p.Notified, p.ExtractState, p.ExtractError = true, false, exNone, ""
			}
		})
	case "remove":
		a.eng.stopLinks(ids, "remove")
		a.eng.wait(ids, 5*time.Second)
		a.q.change(func() {
			if _, i := a.q.find(id); i >= 0 {
				a.q.packages = append(a.q.packages[:i], a.q.packages[i+1:]...)
			}
		})
		if body.DeleteFiles {
			a.eng.removeFiles(folder, files)
		} else {
			a.eng.removeParts(folder, files)
		}
		a.note(r, "removed package")
	default:
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	a.eng.wake()
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) linkAction(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("id"), r.PathValue("action")
	var folder, file string
	found := false
	a.q.mu.Lock()
	if p, l := a.q.findLink(id); l != nil {
		found, folder, file = true, folderOf(p), l.File
	}
	a.q.mu.Unlock()
	if !found {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	switch action {
	case "retry":
		a.eng.clearRetry([]string{id})
		a.q.change(func() {
			if p, l := a.q.findLink(id); l != nil && (l.State == stFailed || l.State == stPaused) {
				l.State, l.Error, l.Tries = stQueued, "", 0
				p.Notified = false
			}
		})
	case "remove":
		a.eng.stopLinks([]string{id}, "remove")
		a.eng.wait([]string{id}, 5*time.Second)
		a.q.change(func() {
			if p, l := a.q.findLink(id); l != nil {
				for i, x := range p.Links {
					if x == l {
						p.Links = append(p.Links[:i], p.Links[i+1:]...)
						break
					}
				}
			}
		})
		if file != "" {
			a.eng.removeParts(folder, []string{file})
		}
	default:
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	a.eng.wake()
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) saveSettings(w http.ResponseWriter, r *http.Request) {
	var s Settings
	if !decode(w, r, 64<<10, &s) {
		return
	}
	if s.Parallel < 1 || s.Parallel > maxParallel || s.SpeedLimit < 0 || s.SpeedLimit > maxSpeedLimitKB || s.Retries < 0 || s.Retries > maxRetries {
		writeError(w, http.StatusBadRequest, "bad_settings")
		return
	}
	var pw []string
	seen := map[string]bool{}
	for _, p := range s.Passwords {
		p = strings.TrimRight(p, "\r")
		if p == "" || seen[p] {
			continue
		}
		if len(p) > maxPasswordLen {
			writeError(w, http.StatusBadRequest, "bad_password")
			return
		}
		seen[p] = true
		pw = append(pw, p)
	}
	if len(pw) > maxPasswords {
		writeError(w, http.StatusBadRequest, "too_many_passwords")
		return
	}
	s.Passwords = pw
	if s.Passwords == nil {
		s.Passwords = []string{}
	}
	a.q.change(func() { a.q.settings = s })
	a.eng.applyLimit(s.SpeedLimit)
	if s.Paused {
		var ids []string
		a.q.mu.Lock()
		for _, p := range a.q.packages {
			for _, l := range p.Links {
				ids = append(ids, l.ID)
			}
		}
		a.q.mu.Unlock()
		a.eng.stopLinks(ids, "pause")
		a.eng.wait(ids, 5*time.Second)
		// Angehaltene Downloads laufen beim Fortsetzen der Warteschlange von selbst weiter.
		a.q.change(func() {
			for _, p := range a.q.packages {
				for _, l := range p.Links {
					if l.State == stPaused {
						l.State = stQueued
					}
				}
			}
		})
	}
	a.eng.wake()
	w.WriteHeader(http.StatusNoContent)
}

var reToken = regexp.MustCompile(`^[A-Za-z0-9_-]{8,200}$`)

// saveRealDebrid prüft einen neuen Token bei Real-Debrid und speichert ihn erst dann im Kern. Der
// Token geht nie zurück an den Browser.
func (a *api) saveRealDebrid(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if !decode(w, r, 4<<10, &body) {
		return
	}
	tok := strings.TrimSpace(body.Token)
	if !reToken.MatchString(tok) {
		writeError(w, http.StatusBadRequest, "rd_bad_token")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	check := &realDebrid{base: a.rd.base, client: a.rd.client, now: a.rd.now, token: func(context.Context) (string, error) { return tok, nil }}
	u, err := check.user(ctx)
	if err != nil {
		writeError(w, http.StatusBadRequest, errorCode(err))
		return
	}
	if err := a.setToken(ctx, tok); err != nil {
		writeError(w, http.StatusBadGateway, errorCode(err))
		return
	}
	a.note(r, "set Real-Debrid token")
	a.eng.wake()
	ferrumnix.WriteJSON(w, http.StatusOK, map[string]any{"configured": true, "user": u})
}

func (a *api) removeRealDebrid(w http.ResponseWriter, r *http.Request) {
	if err := a.setToken(r.Context(), ""); err != nil {
		writeError(w, http.StatusBadGateway, errorCode(err))
		return
	}
	a.note(r, "removed Real-Debrid token")
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) realDebrid(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	u, err := a.rd.user(ctx)
	switch {
	case errors.Is(err, errNoToken):
		ferrumnix.WriteJSON(w, http.StatusOK, map[string]any{"configured": false})
	case err != nil:
		ferrumnix.WriteJSON(w, http.StatusOK, map[string]any{"configured": true, "error": errorCode(err)})
	default:
		ferrumnix.WriteJSON(w, http.StatusOK, map[string]any{"configured": true, "user": u})
	}
}
