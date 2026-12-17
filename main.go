// FerrumFix: Download-Manager als Plugin für FerrumNix. Lädt Pakete von Links in einen Ordner,
// direkt oder über Real-Debrid, setzt abgebrochene Downloads fort und entpackt ZIP, 7z und RAR mit
// einer Liste von Kennwörtern. Zeigt den Stand als Kachel in der Übersicht und meldet fertige und
// gescheiterte Pakete als Hinweis.
//
// Umgebung: FERRUMFIX_LISTEN (Vorgabe :8080), FERRUMFIX_DATA (Vorgabe /data), FERRUMFIX_DOWNLOADS
// (Vorgabe /downloads), FERRUMNIX_URL (Adresse von FerrumNix im internen Netz, Vorgabe
// http://ferrumnix:8080), FERRUMFIX_FFMPEG (Pfad zu ffmpeg, Vorgabe aus PATH).
//
// Video-Downloads: liegt yt-dlp in FERRUMFIX_DATA/tools (siehe tools.go), lädt es Seiten von
// Videoportalen und Mediatheken, die sonst als Webseite abgelehnt würden.
package main

import (
	_ "time/tzdata" // Zeitzonen auch ohne Dateien im Abbild (Ablauf bei 1fichier)

	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Bitpainter75/FerrumTix/sdk/ferrumnix"
)

// version setzt der Bau (-ldflags "-X main.version=...").
var version = "0.1.0"

//go:embed ui/plugin.js
var uiModule []byte

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func manifest() ferrumnix.Manifest {
	return ferrumnix.Manifest{
		API:     1,
		ID:      "ferrumfix",
		Version: version,
		// In FerrumNix heißt das Plugin nach dem, was es tut; FerrumFix ist nur der Name von
		// Repository und Image (Patrick, 2026-12-15).
		Name:      ferrumnix.Text{"en": "Downloads"},
		Icon:      "download",
		AdminOnly: true,
		Networks:  "home",
		Permissions: ferrumnix.Permissions{
			Secrets:  serviceSecrets(),
			Notify:   true,
			Outbound: []string{"internet", "home"},
		},
		// Mehrere Einträge: FerrumNix zeigt sie als linke Leiste der Seite (Unterseiten).
		Nav: []ferrumnix.NavEntry{
			{Path: "", Label: ferrumnix.Text{"en": "Active downloads", "de": "Laufende Downloads"}, Icon: "download"},
			{Path: "add", Label: ferrumnix.Text{"en": "Add links", "de": "Links hinzufügen"}, Icon: "plus"},
			{Path: "done", Label: ferrumnix.Text{"en": "Finished", "de": "Abgeschlossen"}, Icon: "check"},
			{Path: "hosters", Label: ferrumnix.Text{"en": "Hosters", "de": "Hoster"}, Icon: "key"},
			{Path: "settings", Label: ferrumnix.Text{"en": "Settings", "de": "Einstellungen"}, Icon: "settings"},
		},
		Tiles: []ferrumnix.Tile{{ID: "downloads", Kind: "facts", Label: ferrumnix.Text{"en": "Downloads"}}},
		Jobs:  []ferrumnix.JobSpec{{ID: "tile", Every: "1m", Live: "20s", Label: ferrumnix.Text{"en": "Update the tile", "de": "Kachel aktualisieren"}}},
		Notifications: map[string]ferrumnix.Text{
			"package_done":     {"en": "Download finished: {name}", "de": "Download fertig: {name}"},
			"package_failed":   {"en": "Download failed: {name}, files with errors: {failed}", "de": "Download fehlgeschlagen: {name}, Dateien mit Fehler: {failed}"},
			"extract_failed":   {"en": "Could not extract: {name}", "de": "Entpacken fehlgeschlagen: {name}"},
			"extract_password": {"en": "No password fits: {name}", "de": "Kein Kennwort passt: {name}"},
			"link_solve":       {"en": "A protected link waits to be solved in the browser: {name}", "de": "Ein geschützter Link wartet auf Lösung im Browser: {name}"},
		},
		NotificationKinds: map[string]ferrumnix.NotificationKind{
			"package_done":     {Level: "success", Label: ferrumnix.Text{"en": "Download finished", "de": "Download fertig"}},
			"package_failed":   {Level: "failure", Label: ferrumnix.Text{"en": "Download failed", "de": "Download fehlgeschlagen"}},
			"extract_failed":   {Level: "failure", Label: ferrumnix.Text{"en": "Extracting failed", "de": "Entpacken fehlgeschlagen"}},
			"extract_password": {Level: "warning", Label: ferrumnix.Text{"en": "Password of an archive unknown", "de": "Kennwort eines Archivs unbekannt"}},
			"link_solve":       {Level: "warning", Label: ferrumnix.Text{"en": "Protected link waits to be solved", "de": "Geschützter Link wartet auf Lösung"}},
		},
		TimeoutSec: 60,
		UI:         &ferrumnix.UI{Element: "ferrumfix-downloads"},
	}
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := runPlugin(log); err != nil {
		log.Error("plugin stopped", "error", err)
		os.Exit(1)
	}
}

func runPlugin(log *slog.Logger) error {
	dir := env("FERRUMFIX_DATA", "/data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	downloads := env("FERRUMFIX_DOWNLOADS", "/downloads")
	if err := os.MkdirAll(downloads, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(downloads)
	if err != nil {
		return err
	}
	defer root.Close()
	q, err := openQueue(dir)
	if err != nil {
		return err
	}
	var eng *engine
	var a *api
	p, err := ferrumnix.New(ferrumnix.Options{
		Manifest: manifest(),
		DataDir:  dir,
		CoreURL:  env("FERRUMNIX_URL", "http://ferrumnix:8080"),
		UI:       uiModule,
		Log:      log,
		Jobs: map[string]ferrumnix.JobFunc{
			"tile": func(ctx context.Context) (string, error) { return publishTile(ctx, q, a.core()) },
		},
		API: lazyHandler(func() http.Handler { return a.Handler() }),
	})
	if err != nil {
		return err
	}
	client := newClient(guardDial(30 * time.Second))
	svcClient := &http.Client{Timeout: 60 * time.Second, Transport: client.Transport}
	h := buildHosters(p.Core, svcClient)
	// Schritte gehen ins Log von FerrumNix (dort lesbar, auch ohne Zugang zum Container).
	report := func(action string, ok bool, code string, took time.Duration) {
		if !p.Paired() {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			p.Core.ActionDone(ctx, action, ok, logCode(code), took)
		}()
	}
	eng = newEngine(q, root, &resolver{h: h, order: func() []string { _, s := q.view(); return s.Services }, report: report}, client, log)
	eng.report = report
	// Video-Downloads: yt-dlp und Deno legt der Administrator in den Ordner tools, ffmpeg steckt im Abbild.
	tl := newTools(dir, ffmpegPath())
	eng.video = newVideo(tl, downloads)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		y, d, f := tl.ytdlp(ctx), tl.deno(ctx), tl.ffmpegInfo(ctx)
		log.Info("video tools", "ytdlp", y.usable(), "ytdlp_version", y.Version, "ytdlp_error", y.Error, "deno", d.usable(), "ffmpeg", f.usable())
	}()
	eng.notify = func(kind string, pk *Package, vars map[string]string) {
		v := map[string]string{"name": pk.Name}
		for k, x := range vars {
			v[k] = x
		}
		// Nie unter einer Sperre auf den Kern warten.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := p.Core.Notify(ctx, ferrumnix.Note{Kind: kind, Vars: v, Admins: true}); err != nil {
				log.Warn("notify failed", "kind", kind, "error", err)
			}
		}()
	}
	a = &api{q: q, eng: eng, h: h, tools: tl, audit: p.Core.Audit, coreRef: p.Core}
	// Die Kachel kommt gleich nach dem Start und dann bei jeder Änderung (höchstens alle 10 s), dazu
	// über den Job tile, den der Kern regelmäßig anstößt.
	var tileMu sync.Mutex
	var lastTile string
	eng.onTick = func() {
		sig := tileSignature(q)
		tileMu.Lock()
		same := sig == lastTile
		lastTile = sig
		tileMu.Unlock()
		if same || !p.Paired() {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := publishTile(ctx, q, p.Core); err != nil {
				tileMu.Lock()
				lastTile = "" // beim nächsten Mal noch einmal
				tileMu.Unlock()
			}
		}()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		eng.run(ctx)
		close(done)
	}()
	err = p.ListenAndServe(ctx, env("FERRUMFIX_LISTEN", ":8080"))
	stop()
	<-done
	return err
}

// ffmpegPath ist der Pfad zu ffmpeg: FERRUMFIX_FFMPEG, sonst aus PATH (im Abbild /usr/bin/ffmpeg).
func ffmpegPath() string {
	if v := os.Getenv("FERRUMFIX_FFMPEG"); v != "" {
		return v
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ""
	}
	return p
}

// logCode macht einen Fehlercode zu einem Wort, das FerrumNix ins Log schreibt
// ([a-z][a-z0-9._-]{0,47}).
func logCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(code) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
		if b.Len() >= 48 {
			break
		}
	}
	s := b.String()
	if s != "" && (s[0] < 'a' || s[0] > 'z') {
		s = "e" + s
		if len(s) > 48 {
			s = s[:48]
		}
	}
	return s
}

// buildHosters legt alle Dienste an. Zugänge mit Token liegen im Kern unter der Kennung des Dienstes,
// solche mit Benutzer und Kennwort unter "<id>_user" und "<id>_password".
func buildHosters(core *ferrumnix.Core, client *http.Client) *hosters {
	var list []*hoster
	for _, svc := range allServices(client) {
		h := &hoster{svc: svc}
		if svc.login() {
			user := &secretCache{core: core, name: svc.id() + "_user"}
			pw := &secretCache{core: core, name: svc.id() + "_password"}
			h.cred = func(ctx context.Context) (credential, error) {
				u, err := user.get(ctx)
				if err != nil {
					return credential{}, err
				}
				k, err := pw.get(ctx)
				return credential{User: u, Password: k}, err
			}
			h.set = func(ctx context.Context, c credential) error {
				if err := pw.set(ctx, c.Password); err != nil {
					return err
				}
				return user.set(ctx, c.User)
			}
		} else {
			tok := &secretCache{core: core, name: svc.id()}
			h.cred = func(ctx context.Context) (credential, error) {
				t, err := tok.get(ctx)
				return credential{Token: t}, err
			}
			h.set = func(ctx context.Context, c credential) error { return tok.set(ctx, c.Token) }
		}
		list = append(list, h)
	}
	return newHosters(list...)
}

// serviceSecrets sind die Zugänge aller Dienste für das Manifest.
func serviceSecrets() []ferrumnix.Secret {
	var out []ferrumnix.Secret
	for _, svc := range allServices(nil) {
		n := svc.name()
		if svc.login() {
			out = append(out,
				ferrumnix.Secret{Name: svc.id() + "_user", Type: "text", Label: ferrumnix.Text{"en": n + " user name", "de": "Benutzername bei " + n}},
				ferrumnix.Secret{Name: svc.id() + "_password", Type: "password", Label: ferrumnix.Text{"en": n + " password", "de": "Kennwort bei " + n}})
		} else {
			out = append(out, ferrumnix.Secret{Name: svc.id(), Type: "token", Label: ferrumnix.Text{"en": n + " API key", "de": "API-Schlüssel von " + n}})
		}
	}
	return out
}

// allServices sind alle Dienste in der Grundreihenfolge: erst einzelne Hoster mit eigenem Konto, dann
// die Multi-Hoster.
func allServices(client *http.Client) []service {
	return []service{
		&oneFichier{base: oneFichierBase, client: client, gap: 400 * time.Millisecond},
		&rapidgator{base: rapidgatorBase, client: client},
		&realDebrid{base: realDebridBase, client: client},
		&allDebrid{base: allDebridBase, client: client, poll: 5 * time.Second},
		&premiumize{base: premiumizeBase, client: client},
		&torBox{base: torBoxBase, client: client, poll: 5 * time.Second},
		&debridLink{base: debridLinkBase, client: client, poll: 5 * time.Second, now: time.Now},
	}
}

// secretCache liest einen Zugang aus dem Kern und hält ihn eine Minute im Speicher; fehlt er, ist
// er leer. Gespeichert wird er nur im Kern (verschlüsselt), nie im Plugin.
type secretCache struct {
	core *ferrumnix.Core
	name string
	mu   sync.Mutex
	val  string
	at   time.Time
}

func (c *secretCache) get(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < time.Minute {
		return c.val, nil
	}
	v, err := c.core.Secret(ctx, c.name)
	if errors.Is(err, ferrumnix.ErrNotFound) {
		v, err = "", nil
	}
	if err != nil {
		return "", retryCode("core_unreachable")
	}
	c.val, c.at = v, time.Now()
	return c.val, nil
}

// set speichert den Zugang im Kern (leer: löschen).
func (c *secretCache) set(ctx context.Context, v string) error {
	var err error
	if v == "" {
		err = c.core.DeleteSecret(ctx, c.name)
	} else {
		err = c.core.SetSecret(ctx, c.name, v)
	}
	if err != nil {
		return retryCode("core_unreachable")
	}
	c.mu.Lock()
	c.val, c.at = v, time.Now()
	c.mu.Unlock()
	return nil
}

// publishTile meldet die Kachel der Übersicht.
func publishTile(ctx context.Context, q *queue, core *ferrumnix.Core) (string, error) {
	pk, s := q.view()
	active, queued, failed := 0, 0, 0
	var speed int64
	for _, p := range pk {
		for _, l := range p.Links {
			switch l.State {
			case stDownloading, stResolving:
				active++
				speed += l.Speed
			case stQueued:
				queued++
			case stFailed:
				failed++
			}
		}
	}
	state := "ok"
	switch {
	case failed > 0:
		state = "warning"
	case active > 0:
		state = "running"
	}
	sub := ferrumnix.Text{"en": "Idle", "de": "Ruht"}
	switch {
	case s.Paused:
		sub = ferrumnix.Text{"en": "Paused", "de": "Angehalten"}
	case active > 0:
		sub = ferrumnix.Text{"en": humanRate(speed), "de": humanRate(speed)}
	}
	n := func(i int) ferrumnix.Text { return ferrumnix.Text{"en": strconv.Itoa(i)} }
	rows := []ferrumnix.FactRow{
		{Label: ferrumnix.Text{"en": "Loading", "de": "Lädt"}, Value: n(active)},
		{Label: ferrumnix.Text{"en": "Waiting", "de": "Wartet"}, Value: n(queued)},
	}
	if failed > 0 {
		rows = append(rows, ferrumnix.FactRow{Label: ferrumnix.Text{"en": "Failed", "de": "Fehlgeschlagen"}, Value: n(failed), State: "warning"})
	}
	err := core.SetTile(ctx, "downloads", ferrumnix.Facts{Title: "Downloads", State: state, Sub: sub, Rows: rows})
	return fmt.Sprintf("%d loading, %d waiting", active, queued), err
}

// tileSignature fasst zusammen, was die Kachel zeigt; nur wenn es sich ändert, wird sie neu gemeldet.
func tileSignature(q *queue) string {
	pk, s := q.view()
	active, queued, failed := 0, 0, 0
	var speed int64
	for _, p := range pk {
		for _, l := range p.Links {
			switch l.State {
			case stDownloading, stResolving:
				active++
				speed += l.Speed
			case stQueued:
				queued++
			case stFailed:
				failed++
			}
		}
	}
	return fmt.Sprint(active, queued, failed, s.Paused, humanRate(speed/(256<<10)*(256<<10)))
}

// humanRate schreibt eine Geschwindigkeit wie "4.2 MB/s".
func humanRate(b int64) string {
	f := float64(b)
	for _, u := range []string{"B/s", "KB/s", "MB/s", "GB/s"} {
		if f < 1024 || u == "GB/s" {
			if u == "B/s" {
				return fmt.Sprintf("%.0f %s", f, u)
			}
			return fmt.Sprintf("%.1f %s", f, u)
		}
		f /= 1024
	}
	return ""
}

// lazyHandler baut den Handler beim ersten Aufruf: die API braucht das Plugin (Rückkanal), das
// Plugin die API.
func lazyHandler(get func() http.Handler) http.Handler {
	var once sync.Once
	var h http.Handler
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { h = get() })
		h.ServeHTTP(w, r)
	})
}
