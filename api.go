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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumTix/sdk/ferrumnix"
)

// api sind die Wege der Oberfläche (vom Kern unter /api/x/ferrumfix/... durchgereicht).
type api struct {
	q     *queue
	eng   *engine
	h     *hosters
	tools *tools
	audit func(ctx context.Context, user ferrumnix.Claims, detail string) error
	// coreRef ist der Rückkanal (für die Kachel).
	coreRef *ferrumnix.Core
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
	mux.HandleFunc("POST /api/packages/clear-done", a.clearDone)
	mux.HandleFunc("POST /api/packages/{id}/{action}", a.packageAction)
	mux.HandleFunc("POST /api/links/{id}/solve", a.solveLink)
	mux.HandleFunc("POST /api/links/{id}/{action}", a.linkAction)
	mux.HandleFunc("POST /api/hosts/check", a.checkHosts)
	mux.HandleFunc("PUT /api/settings", a.saveSettings)
	mux.HandleFunc("GET /api/services", a.services)
	mux.HandleFunc("PUT /api/services/{id}", a.saveService)
	mux.HandleFunc("DELETE /api/services/{id}", a.removeService)
	mux.HandleFunc("GET /api/tools", a.toolState)
	mux.HandleFunc("POST /api/tools/{name}/executable", a.toolExecutable)
	return mux
}

// stateView ist der Stand für die Oberfläche.
type stateView struct {
	Packages []Package `json:"packages"`
	Settings Settings  `json:"settings"`
	Speed    int64     `json:"speed"`
	// HasServices: mindestens ein Zugang zu einem Hoster ist eingerichtet.
	HasServices bool `json:"hasServices"`
	Active      int  `json:"active"`
	Queued      int  `json:"queued"`
}

func (a *api) state(w http.ResponseWriter, r *http.Request) {
	pk, s := a.q.view()
	v := stateView{Packages: pk, Settings: s}
	if a.h != nil {
		v.Settings.Services = a.h.order(s.Services)
		for _, h := range a.h.list {
			if c, err := h.cred(r.Context()); err == nil && !c.empty() {
				v.HasServices = true
				break
			}
		}
	}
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
	autoName := false
	if name == "" {
		name = defaultName(links)
		// Der Titel eines einzelnen Videos wird der Name des Pakets, sobald er bekannt ist. Der Ordner
		// heißt nach dem Portal und bleibt.
		autoName = len(links) == 1 && isVideoPage(links[0])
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
		p = &Package{ID: newID(), Name: name, Folder: folder, Created: time.Now(), Password: req.Password, Extract: extract, AutoName: autoName}
		for _, l := range links {
			p.Links = append(p.Links, &Link{ID: newID(), URL: l, Name: linkName(l), State: stQueued})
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

// linkName ist der vorläufige Name eines Links, bis die Datei oder der Titel des Videos bekannt ist.
func linkName(link string) string {
	if isVideoPage(link) {
		return hostOf(link)
	}
	return safeName(nameFromURL(link))
}

// defaultName benennt ein Paket nach dem ersten Dateinamen ohne Endung und Teilnummer, sonst nach
// dem Rechner.
func defaultName(links []string) string {
	if isVideoPage(links[0]) {
		return hostOf(links[0]) // "watch" oder eine Nummer sagt niemandem etwas
	}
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
	found := false
	a.q.mu.Lock()
	if p, _ := a.q.find(id); p != nil {
		found = true
		for _, l := range p.Links {
			ids = append(ids, l.ID)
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
		a.q.change(func() {
			if p, _ := a.q.find(id); p != nil {
				p.removing = true
			}
		})
		a.eng.stopLinks(ids, "remove")
		a.eng.wait(ids, 5*time.Second)
		a.eng.stopExtract(id, 5*time.Second)
		// Die Namen der Dateien erst jetzt: ein laufender Download kann seinen eben erst bekommen haben.
		folder := "."
		var files []string
		a.q.change(func() {
			if p, i := a.q.find(id); p != nil {
				folder = folderOf(p)
				for _, l := range p.Links {
					if l.File != "" {
						files = append(files, l.File)
					}
					if l.Audio != "" {
						files = append(files, l.Audio)
					}
				}
				a.q.packages = append(a.q.packages[:i], a.q.packages[i+1:]...)
			}
		})
		if body.DeleteFiles {
			a.eng.removeFiles(folder, files)
		} else {
			a.eng.removeParts(folder, files)
		}
		a.eng.dropWorks(ids)
		a.note(r, "removed package")
	default:
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	a.eng.wake()
	w.WriteHeader(http.StatusNoContent)
}

// clearDone nimmt alle abgeschlossenen Pakete aus der Liste; die Dateien bleiben.
func (a *api) clearDone(w http.ResponseWriter, r *http.Request) {
	n := 0
	a.q.change(func() {
		keep := a.q.packages[:0]
		for _, p := range a.q.packages {
			if isFinished(p) {
				n++
				continue
			}
			keep = append(keep, p)
		}
		a.q.packages = keep
	})
	if n > 0 {
		a.note(r, fmt.Sprintf("removed %d finished packages from the list", n))
	}
	ferrumnix.WriteJSON(w, http.StatusOK, map[string]int{"removed": n})
}

// solveLink ersetzt einen geschützten Link durch die Links, die die Seite des Linkschutz-Dienstes nach
// dem Captcha zeigt; sie kommen an seine Stelle im selben Paket.
func (a *api) solveLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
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
	id := r.PathValue("id")
	status, code := 0, ""
	a.q.change(func() {
		p, l := a.q.findLink(id)
		switch {
		case l == nil:
			status, code = http.StatusNotFound, "not_found"
			return
		case l.State != stSolve:
			status, code = http.StatusConflict, "not_waiting"
			return
		case a.q.linkCount()-1+len(links) > maxLinks:
			status, code = http.StatusConflict, "too_many_links"
			return
		}
		var repl []*Link
		for _, u := range links {
			if u == l.URL {
				continue // der geschützte Link selbst
			}
			repl = append(repl, &Link{ID: newID(), URL: u, Name: linkName(u), State: stQueued})
		}
		if len(repl) == 0 {
			status, code = http.StatusBadRequest, "no_links"
			return
		}
		for i, x := range p.Links {
			if x == l {
				p.Links = append(p.Links[:i], append(repl, p.Links[i+1:]...)...)
				break
			}
		}
		p.Notified = false
		status = len(repl)
	})
	if code != "" {
		writeError(w, status, code)
		return
	}
	a.note(r, fmt.Sprintf("solved a protected link into %d links", status))
	a.eng.wake()
	ferrumnix.WriteJSON(w, http.StatusOK, map[string]int{"links": status})
}

// checkHosts sagt für Links, welcher eingerichtete Dienst sie laden würde ("" direkt, "protector" ein
// Linkschutz-Dienst). Die Oberfläche wählt damit vor, welche Links einer Seite gemeint sind.
func (a *api) checkHosts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Links []string `json:"links"`
	}
	if !decode(w, r, 2<<20, &req) {
		return
	}
	if len(req.Links) > maxLinksPerAdd {
		writeError(w, http.StatusBadRequest, "too_many_links")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	_, s := a.q.view()
	order := a.h.order(s.Services)
	out := make([]string, len(req.Links))
	known := map[string]string{}
	for i, link := range req.Links {
		host := hostOf(link)
		if v, ok := known[host]; ok {
			out[i] = v
			continue
		}
		v := ""
		if isProtector(host) {
			v = "protector"
		} else if isVideoHost(link) && a.eng.videoReady(ctx) {
			v = videoVia
		} else {
			for _, id := range order {
				if ok, _, _ := a.h.byID[id].supports(ctx, host); ok {
					v = id
					break
				}
			}
		}
		known[host], out[i] = v, v
	}
	ferrumnix.WriteJSON(w, http.StatusOK, map[string]any{"services": out})
}

func (a *api) linkAction(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("id"), r.PathValue("action")
	a.q.mu.Lock()
	_, known := a.q.findLink(id)
	a.q.mu.Unlock()
	if known == nil {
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
		var folder, file string
		a.q.change(func() {
			if p, l := a.q.findLink(id); l != nil {
				folder, file = folderOf(p), l.File
				// War er der letzte gescheiterte, geht es mit dem Rest des Pakets weiter.
				if l.State == stFailed && !slices.ContainsFunc(p.Links, func(x *Link) bool { return x != l && x.State == stFailed }) {
					p.Notified = false
				}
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
		a.eng.dropWorks([]string{id})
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
	if len(s.Services) > 50 {
		writeError(w, http.StatusBadRequest, "bad_settings")
		return
	}
	if a.h != nil {
		s.Services = a.h.order(s.Services)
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
		// Was gerade lädt, wartet danach und läuft beim Fortsetzen von selbst weiter. Einzeln
		// angehaltene Links bleiben angehalten.
		a.eng.stopLinks(ids, "hold")
		a.eng.wait(ids, 5*time.Second)
	}
	a.eng.wake()
	w.WriteHeader(http.StatusNoContent)
}

var (
	reToken = regexp.MustCompile(`^[A-Za-z0-9_.:-]{8,300}$`)
	reUser  = regexp.MustCompile(`^[^\x00-\x1f]{1,200}$`)
)

// serviceView ist ein Dienst für die Oberfläche; Zugänge erscheinen nie darin.
type serviceView struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Login      bool         `json:"login"`
	Configured bool         `json:"configured"`
	Account    *accountInfo `json:"account,omitempty"`
	Error      string       `json:"error,omitempty"`
}

// services nennt alle Dienste in der gewählten Reihenfolge und prüft eingerichtete Konten.
func (a *api) services(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	_, s := a.q.view()
	order := a.h.order(s.Services)
	out := make([]serviceView, len(order))
	var wg sync.WaitGroup
	for i, id := range order {
		h := a.h.byID[id]
		out[i] = serviceView{ID: id, Name: h.svc.name(), Login: h.svc.login()}
		wg.Add(1)
		go func(v *serviceView) {
			defer wg.Done()
			c, err := h.cred(ctx)
			if err != nil {
				v.Error = errorCode(err)
				return
			}
			if c.empty() {
				return
			}
			v.Configured = true
			acc, err := h.svc.account(ctx, c)
			if err != nil {
				v.Error = errorCode(err)
				return
			}
			v.Account = &acc
		}(&out[i])
	}
	wg.Wait()
	ferrumnix.WriteJSON(w, http.StatusOK, map[string]any{"services": out})
}

// saveService prüft einen neuen Zugang beim Dienst und speichert ihn erst dann im Kern. Der Zugang
// geht nie zurück an den Browser.
func (a *api) saveService(w http.ResponseWriter, r *http.Request) {
	h := a.h.byID[r.PathValue("id")]
	if h == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var body struct {
		Token    string `json:"token"`
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if !decode(w, r, 8<<10, &body) {
		return
	}
	var c credential
	if h.svc.login() {
		c.User, c.Password = strings.TrimSpace(body.User), body.Password
		if !reUser.MatchString(c.User) || c.Password == "" || len(c.Password) > 500 {
			writeError(w, http.StatusBadRequest, h.svc.id()+"_"+svcBadToken)
			return
		}
	} else {
		c.Token = strings.TrimSpace(body.Token)
		if !reToken.MatchString(c.Token) {
			writeError(w, http.StatusBadRequest, h.svc.id()+"_"+svcBadToken)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	acc, err := h.svc.account(ctx, c)
	if err != nil {
		writeError(w, http.StatusBadRequest, errorCode(err))
		return
	}
	if err := h.set(ctx, c); err != nil {
		writeError(w, http.StatusBadGateway, errorCode(err))
		return
	}
	h.forget()
	a.note(r, "set access of "+h.svc.id())
	a.eng.wake()
	ferrumnix.WriteJSON(w, http.StatusOK, serviceView{ID: h.svc.id(), Name: h.svc.name(), Login: h.svc.login(), Configured: true, Account: &acc})
}

func (a *api) removeService(w http.ResponseWriter, r *http.Request) {
	h := a.h.byID[r.PathValue("id")]
	if h == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := h.set(r.Context(), credential{}); err != nil {
		writeError(w, http.StatusBadGateway, errorCode(err))
		return
	}
	h.forget()
	a.note(r, "removed access of "+h.svc.id())
	w.WriteHeader(http.StatusNoContent)
}

// toolsView ist der Stand der Werkzeuge für Video-Downloads.
type toolsView struct {
	// Dir ist der Ordner, in den yt-dlp und Deno gehören (Pfad im Container).
	Dir string `json:"dir"`
	// Expected ist der Name der passenden Datei aus den Releases von yt-dlp.
	Expected string   `json:"expected"`
	Names    []string `json:"names"`
	YtDlp    toolInfo `json:"ytdlp"`
	Deno     toolInfo `json:"deno"`
	FFmpeg   toolInfo `json:"ffmpeg"`
}

func (a *api) toolState(w http.ResponseWriter, r *http.Request) {
	if a.tools == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 100*time.Second)
	defer cancel()
	v := toolsView{Dir: a.tools.dir, Expected: ytdlpReleaseName(), Names: ytdlpNames,
		YtDlp: a.tools.ytdlp(ctx), Deno: a.tools.deno(ctx), FFmpeg: a.tools.ffmpegInfo(ctx)}
	ferrumnix.WriteJSON(w, http.StatusOK, v)
}

// toolExecutable setzt das Recht zum Ausführen für yt-dlp oder Deno, nur auf ausdrücklichen Klick.
func (a *api) toolExecutable(w http.ResponseWriter, r *http.Request) {
	if a.tools == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	name := r.PathValue("name")
	if err := a.tools.allowExec(r.Context(), name); err != nil {
		code := errorCode(err)
		status := http.StatusBadRequest
		if code == "not_found" {
			status = http.StatusNotFound
		}
		writeError(w, status, code)
		return
	}
	a.note(r, "made "+name+" executable")
	a.toolState(w, r)
}
