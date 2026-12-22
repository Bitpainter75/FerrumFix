package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Zustände eines Links.
const (
	stQueued      = "queued"
	stResolving   = "resolving"
	stDownloading = "downloading"
	stPaused      = "paused"
	stDone        = "done"
	stFailed      = "failed"
	// stSolve: ein geschützter Link (Linkschutz-Dienst mit Captcha) wartet darauf, dass jemand ihn im
	// Browser löst und die Links dahinter einträgt.
	stSolve = "solve"
)

// Zustände des Entpackens eines Pakets.
const (
	exNone     = ""
	exWaiting  = "waiting"
	exRunning  = "running"
	exDone     = "done"
	exFailed   = "failed"
	exPassword = "password" // kein Kennwort aus der Liste passte
)

// Link ist eine Datei in einem Paket.
type Link struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Name  string `json:"name,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Done  int64  `json:"done"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// Via sagt, wer den Link aufgelöst hat: direct oder realdebrid.
	Via string `json:"via,omitempty"`
	// File ist der Name der fertigen Datei im Ordner des Pakets.
	File string `json:"file,omitempty"`
	// Audio ist die Audiodatei neben dem Video (nur YouTube), Note der Code eines Hinweises an einem
	// trotzdem fertigen Link.
	Audio string `json:"audio,omitempty"`
	Note  string `json:"note,omitempty"`
	Tries int    `json:"tries,omitempty"`
	// ETag und Modified (Last-Modified) gehören zum Anfang der Zwischendatei: fortgesetzt wird nur
	// dieselbe Fassung. Bei früher begonnenen Downloads fehlen sie.
	ETag     string `json:"etag,omitempty"`
	Modified string `json:"modified,omitempty"`
	// Speed in Byte je Sekunde, nur solange der Link lädt (nicht gespeichert).
	Speed int64 `json:"speed,omitempty"`
}

// Package ist eine Gruppe von Links, die zusammen in einen Ordner geladen und entpackt werden.
type Package struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Folder  string    `json:"folder"`
	Created time.Time `json:"created"`
	// Password gilt für die Links (Kennwort beim Hoster) und wird beim Entpacken zuerst probiert.
	Password string  `json:"password,omitempty"`
	Extract  bool    `json:"extract"`
	Links    []*Link `json:"links"`
	// ExtractState und ExtractError beschreiben das Entpacken.
	ExtractState string    `json:"extractState,omitempty"`
	ExtractError string    `json:"extractError,omitempty"`
	Finished     time.Time `json:"finished,omitempty"`
	Notified     bool      `json:"notified,omitempty"`
	// AutoName: der Name ist nur ein Platzhalter (Rechner eines Videoportals); der Titel ersetzt ihn.
	AutoName bool `json:"autoName,omitempty"`
	// removing: wird gerade entfernt, es beginnt nichts mehr.
	removing bool
}

// Settings sind die Einstellungen des Plugins.
type Settings struct {
	Parallel int `json:"parallel"`
	// SpeedLimit in KB je Sekunde, 0 heißt ohne Grenze.
	SpeedLimit     int      `json:"speedLimit"`
	Extract        bool     `json:"extract"`
	DeleteArchives bool     `json:"deleteArchives"`
	Retries        int      `json:"retries"`
	Passwords      []string `json:"passwords"`
	// Paused hält die ganze Warteschlange an.
	Paused bool `json:"paused"`
	// Services ist die Reihenfolge, in der die Dienste gefragt werden (Kennungen).
	Services []string `json:"services"`
}

func defaultSettings() Settings {
	return Settings{Parallel: 3, Extract: true, Retries: 3, Passwords: []string{}}
}

// Grenzen gegen versehentlich riesige Eingaben.
const (
	maxPackages     = 500
	maxLinksPerAdd  = 1000
	maxLinks        = 10000
	maxPasswords    = 200
	maxPasswordLen  = 200
	maxParallel     = 10
	maxSpeedLimitKB = 10 << 20 // 10 GB/s, also praktisch ohne Grenze
	maxRetries      = 20
)

type queueFile struct {
	Packages []*Package `json:"packages"`
	Settings Settings   `json:"settings"`
}

// queue hält Pakete und Einstellungen im Speicher und schreibt sie nach queue.json.
type queue struct {
	mu       sync.Mutex
	path     string
	packages []*Package
	settings Settings
	dirty    bool
}

func openQueue(dir string) (*queue, error) {
	q := &queue{path: filepath.Join(dir, "queue.json"), settings: defaultSettings()}
	b, err := os.ReadFile(q.path)
	if errors.Is(err, os.ErrNotExist) {
		return q, nil
	}
	if err != nil {
		return nil, err
	}
	var f queueFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	q.packages = f.Packages
	if f.Settings.Parallel > 0 {
		q.settings = f.Settings
	}
	if q.settings.Passwords == nil {
		q.settings.Passwords = []string{}
	}
	// Was beim Beenden lud, wartet wieder; das Entpacken beginnt neu.
	for _, p := range q.packages {
		for _, l := range p.Links {
			if l.State == stDownloading || l.State == stResolving {
				l.State = stQueued
			}
		}
		if p.ExtractState == exRunning {
			p.ExtractState = exWaiting
		}
	}
	return q, nil
}

// save schreibt den Stand, wenn sich etwas geändert hat (atomar über eine Zwischendatei). Scheitert
// es, bleibt er vorgemerkt und der nächste Aufruf versucht es wieder.
func (q *queue) save() (err error) {
	q.mu.Lock()
	if !q.dirty {
		q.mu.Unlock()
		return nil
	}
	b, err := json.MarshalIndent(queueFile{Packages: q.packages, Settings: q.settings}, "", " ")
	q.dirty = false
	q.mu.Unlock()
	tmp := q.path + ".tmp"
	defer func() {
		if err != nil {
			os.Remove(tmp)
			q.change(func() {})
		}
	}()
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, q.path)
}

// change ändert den Stand unter der Sperre und merkt ihn zum Speichern vor.
func (q *queue) change(fn func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	fn()
	q.dirty = true
}

// view liefert eine Kopie für die Oberfläche (ohne die Sperre zu halten).
func (q *queue) view() ([]Package, Settings) {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Package, 0, len(q.packages))
	for _, p := range q.packages {
		c := *p
		c.Links = make([]*Link, len(p.Links))
		for i, l := range p.Links {
			lc := *l
			c.Links[i] = &lc
		}
		out = append(out, c)
	}
	s := q.settings
	s.Passwords = append([]string{}, q.settings.Passwords...)
	return out, s
}

func (q *queue) find(id string) (*Package, int) {
	for i, p := range q.packages {
		if p.ID == id {
			return p, i
		}
	}
	return nil, -1
}

func (q *queue) findLink(id string) (*Package, *Link) {
	for _, p := range q.packages {
		for _, l := range p.Links {
			if l.ID == id {
				return p, l
			}
		}
	}
	return nil, nil
}

func (q *queue) linkCount() int {
	n := 0
	for _, p := range q.packages {
		n += len(p.Links)
	}
	return n
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// isFinished sagt, ob ein Paket abgeschlossen ist: alle Dateien geladen und nichts mehr zu entpacken
// (auch nicht gescheitert). Gescheiterte bleiben bei den laufenden, damit sie auffallen.
func isFinished(p *Package) bool {
	if len(p.Links) == 0 {
		return false
	}
	for _, l := range p.Links {
		if l.State != stDone {
			return false
		}
	}
	switch p.ExtractState {
	case exWaiting, exRunning, exFailed, exPassword:
		return false
	}
	return true
}
