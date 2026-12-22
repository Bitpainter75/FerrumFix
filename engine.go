package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

// engine lädt die Links der Warteschlange: höchstens Settings.Parallel zugleich, in der Reihenfolge
// der Pakete. Jeder Download schreibt erst nach "<Name>.part" und setzt nach einem Abbruch (auch nach
// einem Neustart) mit Range fort, wenn der Server das kann. Ist ein Paket fertig, wird es entpackt.
type engine struct {
	q      *queue
	root   *os.Root // Ordner der Downloads; alle Pfade gehen durch ihn, nie heraus
	client *http.Client
	res    *resolver
	// video lädt Seiten von Videoportalen und Mediatheken über yt-dlp (nil: nie).
	video  *video
	log    *slog.Logger
	notify func(kind string, p *Package, vars map[string]string)
	// report meldet einen Schritt an das Log von FerrumNix (nur Art, Ergebnis, Code, Dauer).
	report func(action string, ok bool, code string, took time.Duration)
	now    func() time.Time
	// retryBase ist die Pause vor dem ersten neuen Versuch (verdoppelt je Versuch, im Test kurz).
	retryBase time.Duration
	// stall: so lange darf ein Server mitten im Download schweigen.
	stall time.Duration

	limiter *rate.Limiter
	kick    chan struct{}
	// onTick läuft höchstens alle 10 s in der Planung (Kachel).
	onTick func()

	mu       sync.Mutex
	running  map[string]*task // Link-ID
	retryAt  map[string]time.Time
	extract  map[string]context.CancelFunc // Paket-ID, wird gerade entpackt
	wg       sync.WaitGroup
	shutdown bool
	// saveNow: der nächste Durchgang speichert gleich (nach dem Entpacken).
	saveNow atomic.Bool
}

// task ist ein laufender Download.
type task struct {
	cancel context.CancelFunc
	done   atomic.Int64 // geladene Byte insgesamt
	speed  atomic.Int64
	// resumed sind neue Byte nach einem Fortsetzen: erst sie zählen als Fortschritt, ein Neubeginn nicht.
	resumed atomic.Int64
	// stop sagt, warum abgebrochen wurde: pause, remove oder hold (die ganze Warteschlange oder das
	// Plugin hält an, der Link wartet danach wieder).
	stop atomic.Value
}

// halt bricht den Download ab. hold gilt nur, wenn ihn nicht schon jemand einzeln angehalten hat.
func (t *task) halt(why string) {
	if !t.stop.CompareAndSwap(nil, why) && why != "hold" {
		t.stop.Store(why)
	}
	t.cancel()
}

const chunk = 64 << 10

func newEngine(q *queue, root *os.Root, res *resolver, client *http.Client, log *slog.Logger) *engine {
	e := &engine{q: q, root: root, res: res, client: client, log: log, now: time.Now, retryBase: 30 * time.Second, stall: time.Minute,
		limiter: rate.NewLimiter(rate.Inf, chunk*4), kick: make(chan struct{}, 1),
		running: map[string]*task{}, retryAt: map[string]time.Time{}, extract: map[string]context.CancelFunc{}}
	e.notify = func(string, *Package, map[string]string) {}
	e.report = func(string, bool, string, time.Duration) {}
	_, s := q.view()
	e.applyLimit(s.SpeedLimit)
	return e
}

// applyLimit setzt die Geschwindigkeitsgrenze (KB je Sekunde, 0 ohne).
func (e *engine) applyLimit(kb int) {
	if kb <= 0 {
		e.limiter.SetLimit(rate.Inf)
		return
	}
	e.limiter.SetLimit(rate.Limit(kb * 1024))
}

// wake stößt die Planung an.
func (e *engine) wake() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// run plant, bis ctx endet, und wartet dann auf laufende Downloads und das Entpacken.
func (e *engine) run(ctx context.Context) {
	e.cleanLeftovers()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	saveAt, unsaved := e.now(), false
	var tickAt time.Time
	for {
		select {
		case <-ctx.Done():
			e.mu.Lock()
			e.shutdown = true
			for _, t := range e.running {
				t.halt("hold")
			}
			e.mu.Unlock()
			e.wg.Wait()
			e.syncProgress()
			if err := e.q.save(); err != nil {
				e.log.Warn("queue not saved", "error", err)
			}
			return
		case <-e.kick:
		case <-tick.C:
		}
		e.syncProgress()
		e.schedule(ctx)
		if e.onTick != nil && e.now().Sub(tickAt) >= 10*time.Second {
			tickAt = e.now()
			e.onTick()
		}
		if e.saveNow.Swap(false) || e.now().Sub(saveAt) >= 5*time.Second {
			saveAt = e.now()
			err := e.q.save()
			if err != nil && !unsaved { // einmal je Folge von Fehlschlägen
				e.log.Warn("queue not saved, trying again", "error", err)
			}
			unsaved = err != nil
		}
	}
}

// syncProgress überträgt Fortschritt und Geschwindigkeit der laufenden Downloads in die
// Warteschlange (für Oberfläche und Kachel).
func (e *engine) syncProgress() {
	e.mu.Lock()
	snap := make(map[string]*task, len(e.running))
	for id, t := range e.running {
		snap[id] = t
	}
	e.mu.Unlock()
	if len(snap) == 0 {
		return
	}
	e.q.mu.Lock()
	defer e.q.mu.Unlock()
	for _, p := range e.q.packages {
		for _, l := range p.Links {
			if t, ok := snap[l.ID]; ok {
				l.Done = t.done.Load()
				l.Speed = t.speed.Load()
			}
		}
	}
}

// schedule startet wartende Links und fertige Pakete zum Entpacken.
func (e *engine) schedule(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.shutdown {
		return
	}
	e.q.mu.Lock()
	defer e.q.mu.Unlock()
	s := e.q.settings
	now := e.now()
	free := s.Parallel - len(e.running)
	for _, p := range e.q.packages {
		if p.removing {
			continue
		}
		for _, l := range p.Links {
			if free <= 0 || s.Paused {
				break
			}
			if l.State != stQueued || e.running[l.ID] != nil || now.Before(e.retryAt[l.ID]) {
				continue
			}
			e.start(ctx, p, l)
			free--
		}
		e.checkPackage(ctx, p, s)
	}
}

// start beginnt einen Download (unter beiden Sperren).
func (e *engine) start(ctx context.Context, p *Package, l *Link) {
	tctx, cancel := context.WithCancel(ctx)
	t := &task{cancel: cancel}
	t.done.Store(l.Done)
	e.running[l.ID] = t
	l.State = stResolving
	l.Error = ""
	e.q.dirty = true
	// Kopien: der Download liest nicht unter der Sperre.
	pkg := Package{ID: p.ID, Folder: p.Folder, Password: p.Password}
	link := *l
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		began := time.Now()
		err := e.download(tctx, t, pkg, link)
		cancel()
		if ctx.Err() != nil {
			t.halt("hold") // das Plugin endet: kein gescheiterter Versuch
		}
		e.finish(t, link.ID, err)
		if stop, _ := t.stop.Load().(string); stop == "" && ctx.Err() == nil {
			via := "direct"
			e.q.mu.Lock()
			if _, x := e.q.findLink(link.ID); x != nil && x.Via != "" {
				via = x.Via
			}
			e.q.mu.Unlock()
			code := ""
			if err != nil {
				code = errorCode(err)
			}
			e.report("download."+via, err == nil, code, time.Since(began))
		}
	}()
}

// finish trägt das Ergebnis eines Downloads ein.
func (e *engine) finish(t *task, id string, err error) {
	// Erst eintragen, dann aus running nehmen: wer auf das Ende wartet (wait), sieht danach den
	// endgültigen Zustand.
	defer func() {
		e.mu.Lock()
		delete(e.running, id)
		e.mu.Unlock()
		e.wake()
	}()
	stop, _ := t.stop.Load().(string)
	if err != nil && stop == "" && retryable(err) {
		// Pause vor dem nächsten Versuch vorher setzen, damit schedule ihn nicht gleich wieder startet.
		// Sperren nie verschachtelt in der Reihenfolge q.mu, e.mu (schedule nimmt erst e.mu).
		tries := 0
		e.q.mu.Lock()
		if _, l := e.q.findLink(id); l != nil && t.resumed.Load() < chunk {
			tries = l.Tries
		}
		e.q.mu.Unlock()
		e.mu.Lock()
		e.retryAt[id] = e.now().Add(e.retryBase << min(tries, 6))
		e.mu.Unlock()
	}
	e.q.change(func() {
		_, l := e.q.findLink(id)
		if l == nil {
			return // inzwischen entfernt
		}
		stop, _ := t.stop.Load().(string) // unter der Sperre, siehe stopLinks
		l.Done = t.done.Load()
		l.Speed = 0
		switch {
		case err == nil:
			l.State = stDone
			l.Error = ""
		case stop == "pause":
			l.State = stPaused
		case stop == "hold":
			l.State = stQueued
		case stop == "remove":
		case errorCode(err) == "protected_link":
			l.State, l.Error = stSolve, "protected_link"
			if pk, _ := e.q.findLink(id); pk != nil {
				e.notify("link_solve", pk, nil)
			}
		default:
			if t.resumed.Load() >= chunk {
				l.Tries = 0 // es ging voran: nur vergebliche Versuche in Folge zählen
			}
			l.Tries++
			l.Error = errorCode(err)
			if retryable(err) && l.Tries <= e.q.settings.Retries {
				l.State = stQueued
			} else {
				l.State = stFailed
			}
			e.log.Info("download failed", "error", l.Error, "try", l.Tries, "state", l.State)
		}
	})
}

// checkPackage meldet ein fertiges oder gescheitertes Paket und startet das Entpacken (unter beiden
// Sperren).
func (e *engine) checkPackage(ctx context.Context, p *Package, s Settings) {
	if len(p.Links) == 0 || p.Notified || e.extract[p.ID] != nil {
		return
	}
	done, failed := 0, 0
	for _, l := range p.Links {
		switch l.State {
		case stDone:
			done++
		case stFailed:
			failed++
		default:
			return // noch nicht alle fertig
		}
	}
	if failed > 0 {
		p.Notified = true
		e.q.dirty = true
		e.notify("package_failed", p, map[string]string{"failed": strconv.Itoa(failed)})
		return
	}
	if p.Extract && p.ExtractState != exDone && p.ExtractState != exFailed && p.ExtractState != exPassword {
		if len(findArchives(p.Links)) > 0 {
			p.ExtractState = exRunning
			e.q.dirty = true
			xctx, cancel := context.WithCancel(ctx)
			e.extract[p.ID] = cancel
			pkg := *p
			pkg.Links = append([]*Link(nil), p.Links...)
			pw := append([]string(nil), s.Passwords...)
			del := s.DeleteArchives
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				defer cancel()
				e.unpack(xctx, &pkg, pw, del)
			}()
			return
		}
	}
	p.Notified = true
	p.Finished = e.now()
	e.q.dirty = true
	e.notify("package_done", p, nil)
}

// unpack entpackt ein Paket und meldet das Ergebnis.
func (e *engine) unpack(ctx context.Context, p *Package, passwords []string, deleteArchives bool) {
	began := time.Now()
	err := extractPackage(ctx, e.root, p, passwords, deleteArchives)
	if ctx.Err() == nil {
		code := ""
		if err != nil {
			code = errorCode(err)
			if errors.Is(err, errWrongPassword) {
				code = "password"
			}
		}
		e.report("extract", err == nil, code, time.Since(began))
	}
	e.mu.Lock()
	delete(e.extract, p.ID)
	e.mu.Unlock()
	kind := "package_done"
	e.q.change(func() {
		cur, _ := e.q.find(p.ID)
		if cur == nil || cur.removing {
			kind = "" // inzwischen entfernt
			return
		}
		switch {
		case err == nil:
			cur.ExtractState, cur.ExtractError = exDone, ""
		case errors.Is(err, errWrongPassword):
			cur.ExtractState, cur.ExtractError = exPassword, "password"
			kind = "extract_password"
		case ctx.Err() != nil:
			cur.ExtractState = exWaiting // beim Beenden, beginnt beim nächsten Start neu
			kind = ""
		default:
			cur.ExtractState, cur.ExtractError = exFailed, errorCode(err)
			kind = "extract_failed"
		}
		if kind != "" {
			cur.Notified = true
			cur.Finished = e.now()
		}
	})
	if err != nil && ctx.Err() == nil {
		e.log.Info("extract failed", "error", errorCode(err))
	}
	if kind != "" {
		e.notify(kind, p, nil)
	}
	// Gleich speichern: nach einem harten Ende würde sonst noch einmal entpackt.
	e.saveNow.Store(true)
	e.wake()
}

// stopLinks bricht laufende Downloads ab (why: pause, remove oder hold). Bei pause und remove werden
// wartende Links im selben Schritt angehalten, sonst rückten sie auf die frei werdenden Plätze nach.
func (e *engine) stopLinks(ids []string, why string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.q.mu.Lock()
	defer e.q.mu.Unlock()
	for _, id := range ids {
		if _, l := e.q.findLink(id); l != nil && why != "hold" && l.State == stQueued {
			l.State = stPaused
			e.q.dirty = true
		}
		if t := e.running[id]; t != nil {
			t.halt(why)
		}
		delete(e.retryAt, id)
	}
}

// stopExtract bricht das Entpacken eines Pakets ab und wartet auf das Ende (höchstens d).
func (e *engine) stopExtract(id string, d time.Duration) {
	for end := time.Now().Add(d); ; time.Sleep(20 * time.Millisecond) {
		e.mu.Lock()
		cancel := e.extract[id]
		e.mu.Unlock()
		if cancel == nil {
			return
		}
		cancel()
		if time.Now().After(end) {
			return
		}
	}
}

// clearRetry hebt die Pause vor dem nächsten Versuch auf (neuer Versuch von Hand).
func (e *engine) clearRetry(ids []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range ids {
		delete(e.retryAt, id)
	}
}

// wait wartet, bis die genannten Downloads beendet sind (höchstens d).
func (e *engine) wait(ids []string, d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		busy := false
		e.mu.Lock()
		for _, id := range ids {
			if e.running[id] != nil {
				busy = true
			}
		}
		e.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// folderOf ist der Ordner eines Pakets im Ordner der Downloads ("." für den Ordner selbst).
func folderOf(p *Package) string {
	if p.Folder == "" {
		return "."
	}
	return p.Folder
}

// partName ist der Name der Zwischendatei.
func partName(name string) string { return name + ".part" }

// download lädt einen Link. Er löst ihn bei jedem Versuch neu auf: Links von Diensten wie
// Real-Debrid gelten nur eine Weile.
func (e *engine) download(ctx context.Context, t *task, p Package, l Link) error {
	// Ein Link, der sich schon als Video erwiesen hat, geht gleich wieder an yt-dlp (setzt fort).
	if l.Via == videoVia && e.video != nil {
		return e.downloadVideo(ctx, t, p, l)
	}
	// Bekannte Videoportale und Mediatheken gehen an den Diensten vorbei gleich an yt-dlp.
	videoPage := e.video != nil && isVideoPage(l.URL)
	if videoPage && l.File == "" && e.videoReady(ctx) {
		return e.downloadVideo(ctx, t, p, l)
	}
	r, err := e.res.resolve(ctx, l.URL, p.Password)
	if err != nil {
		if videoPage && ctx.Err() == nil {
			// Kein Dienst liefert das Video: sagen, was mit yt-dlp ist, statt auf den Dienst zu warten.
			if terr := toolError(e.video.tools.ytdlp(ctx)); terr != nil {
				return terr
			}
		}
		return err
	}
	folder := folderOf(&p)
	if err := e.root.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	// Den Namen der Datei behält ein begonnener Download; sonst kommt er vom Auflöser oder vom
	// Server (Content-Disposition), notfalls aus der Adresse.
	name := l.File
	var offset int64
	if name != "" {
		if st, err := e.root.Stat(path.Join(folder, partName(name))); err == nil {
			offset = st.Size()
		}
	}
	rctx, stopReq := context.WithCancel(ctx)
	defer stopReq()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, r.URL, nil)
	if err != nil {
		return failCode("bad_url")
	}
	req.Header.Set("User-Agent", "FerrumFix/"+version)
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
		// Nur dieselbe Fassung fortsetzen, sonst schickt der Server die ganze Datei. Bei Diensten nicht:
		// dort kommt derselbe Inhalt oft von einem anderen Rechner mit eigenen Angaben.
		if v := cmp.Or(l.ETag, l.Modified); v != "" && r.Via == "direct" {
			req.Header.Set("If-Range", v)
		}
	}
	res, err := e.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ce *codeError
		if errors.As(err, &ce) {
			return err
		}
		if errors.Is(err, errBlockedAddress) {
			return err
		}
		return retryCode(errorCode(err))
	}
	defer res.Body.Close()
	var size int64 = -1
	switch {
	case res.StatusCode == http.StatusPartialContent && offset > 0:
		start, total, ok := contentRange(res.Header.Get("Content-Range"))
		if !ok || start != offset {
			return retryCode("bad_range")
		}
		if l.Size > 0 && total > 0 && total != l.Size || r.Via == "direct" && otherVersion(l, res) {
			res.Body.Close()
			return e.startOver(ctx, t, p, l, folder, name)
		}
		size = total
	case res.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0:
		// Die Zwischendatei ist schon vollständig (Abbruch genau beim Umbenennen).
		_, total, ok := contentRange(res.Header.Get("Content-Range"))
		if ok && total == offset && (l.Size <= 0 || l.Size == total) {
			return e.complete(folder, name, offset, t)
		}
		// Sie ist größer als die Datei oder gehört zu einer anderen Fassung.
		res.Body.Close()
		return e.startOver(ctx, t, p, l, folder, name)
	case res.StatusCode == http.StatusOK:
		offset = 0
		size = res.ContentLength
	case res.StatusCode == http.StatusForbidden && r.Via == "direct" && isWebPage(res) && !retryableListErr(r) && e.videoReady(ctx):
		// Manche Videoportale weisen einfache Abrufe mit einer Seite ab; yt-dlp kommt dort durch.
		res.Body.Close()
		return e.downloadVideo(ctx, t, p, l)
	default:
		return httpError(res.StatusCode)
	}
	// Eine Webseite statt einer Datei (etwa ein Linkschutz-Dienst oder die Seite eines Hosters ohne
	// Konto) wird nicht als Download gespeichert. Ist yt-dlp eingerichtet, lädt es Seiten mit Videos
	// (Videoportale, Mediatheken); was die Dienste der Hoster auflösen, kommt nie hierher.
	if offset == 0 && (isWebPage(res) || videoPage && r.Via == "direct" && isHTML(res)) {
		if isProtector(hostOf(res.Request.URL.String())) || isProtector(hostOf(l.URL)) {
			return failCode("protected_link")
		}
		// Kennt ein Dienst den Hoster vielleicht doch, erst seine Liste abwarten.
		if retryableListErr(r) {
			return r.ListErr
		}
		if r.Via == "direct" && e.videoReady(ctx) {
			res.Body.Close()
			return e.downloadVideo(ctx, t, p, l)
		}
		if r.ListErr != nil {
			return r.ListErr
		}
		return failCode("web_page")
	}
	if name == "" {
		name = safeName(nameFromDisposition(res.Header.Get("Content-Disposition")))
		if name == "" {
			name = safeName(r.Name)
		}
		if name == "" {
			name = safeName(nameFromURL(res.Request.URL.String()))
		}
		if name == "" {
			name = "download-" + l.ID
		}
		name = e.freeName(folder, name)
		e.q.change(func() {
			if _, cur := e.q.findLink(l.ID); cur != nil {
				cur.File = name
				if cur.Name == "" || r.Name != "" {
					cur.Name = name
				}
				cur.Via = r.Via
			}
		})
	}
	etag, modified := versionOf(res)
	e.q.change(func() {
		if _, cur := e.q.findLink(l.ID); cur != nil {
			cur.State = stDownloading
			if size > 0 || offset == 0 {
				cur.Size = max(size, 0)
			}
			if offset == 0 || cur.ETag == "" && cur.Modified == "" {
				cur.ETag, cur.Modified = etag, modified
			}
		}
	})
	flags := os.O_WRONLY | os.O_CREATE
	if offset > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := e.root.OpenFile(path.Join(folder, partName(name)), flags, 0o644)
	if err != nil {
		return err
	}
	t.done.Store(offset)
	body := &idleReader{r: res.Body, max: e.stall, cancel: stopReq}
	err = e.copy(ctx, t, f, body)
	if offset > 0 {
		t.resumed.Store(t.done.Load() - offset)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errReadBody) {
			if body.late.Load() {
				return retryCode("timeout")
			}
			return retryCode("interrupted")
		}
		return err
	}
	got := t.done.Load()
	if size > 0 && got != size {
		return retryCode("incomplete")
	}
	return e.complete(folder, name, got, t)
}

// startOver verwirft die Zwischendatei und lädt noch im selben Versuch von vorn.
func (e *engine) startOver(ctx context.Context, t *task, p Package, l Link, folder, name string) error {
	if err := e.root.Remove(path.Join(folder, partName(name))); err != nil {
		return err
	}
	return e.download(ctx, t, p, l)
}

// versionOf liefert, woran sich die Fassung einer Datei erkennen lässt: ein starkes ETag und
// Last-Modified. Das ETag einer unterwegs gepackten Antwort gilt nicht für die Datei selbst.
func versionOf(res *http.Response) (etag, modified string) {
	if e := res.Header.Get("ETag"); strings.HasPrefix(e, `"`) && !res.Uncompressed {
		etag = e
	}
	return etag, res.Header.Get("Last-Modified")
}

// otherVersion sagt, ob eine Teilantwort zu einer anderen Fassung gehört als der Anfang (für Server,
// die If-Range übergehen).
func otherVersion(l Link, res *http.Response) bool {
	etag, modified := versionOf(res)
	if l.ETag != "" && etag != "" {
		return l.ETag != etag
	}
	return l.Modified != "" && modified != "" && l.Modified != modified
}

// idleReader bricht ab, wenn der Server so lange kein Byte schickt. Gemessen wird nur beim Lesen, eine
// Geschwindigkeitsgrenze zählt also nicht.
type idleReader struct {
	r      io.Reader
	max    time.Duration
	cancel context.CancelFunc
	late   atomic.Bool
}

func (i *idleReader) Read(p []byte) (int, error) {
	timer := time.AfterFunc(i.max, func() {
		i.late.Store(true)
		i.cancel()
	})
	defer timer.Stop()
	return i.r.Read(p)
}

// complete benennt die Zwischendatei um.
func (e *engine) complete(folder, name string, size int64, t *task) error {
	t.done.Store(size)
	final := name
	if _, err := e.root.Stat(path.Join(folder, name)); err == nil {
		final = e.freeName(folder, name)
	}
	if err := e.root.Rename(path.Join(folder, partName(name)), path.Join(folder, final)); err != nil {
		return err
	}
	if final != name {
		e.q.change(func() {
			for _, p := range e.q.packages {
				for _, l := range p.Links {
					if l.File == name && folderOf(p) == folder {
						l.File = final
					}
				}
			}
		})
	}
	return nil
}

var errReadBody = errors.New("read body")

// copy schreibt die Antwort in die Datei, mit Geschwindigkeitsgrenze und Messung.
func (e *engine) copy(ctx context.Context, t *task, w io.Writer, r io.Reader) error {
	buf := make([]byte, chunk)
	last := e.now()
	var window int64
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			if err := e.limiter.WaitN(ctx, n); err != nil {
				return err
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			t.done.Add(int64(n))
			window += int64(n)
			if d := e.now().Sub(last); d >= time.Second {
				t.speed.Store(int64(float64(window) / d.Seconds()))
				window, last = 0, e.now()
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errReadBody
		}
	}
}

// freeName liefert einen Namen, den im Ordner noch keine Datei und keine Zwischendatei trägt
// ("Name (2).ext").
func (e *engine) freeName(folder, name string) string {
	taken := func(n string) bool {
		if _, err := e.root.Stat(path.Join(folder, n)); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if _, err := e.root.Stat(path.Join(folder, partName(n))); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		// Auch ein anderer Link desselben Ordners, der den Namen schon für sich hat.
		e.q.mu.Lock()
		defer e.q.mu.Unlock()
		for _, p := range e.q.packages {
			if folderOf(p) != folder {
				continue
			}
			for _, l := range p.Links {
				if l.File == n || l.Audio == n {
					return true
				}
			}
		}
		return false
	}
	if !taken(name) {
		return name
	}
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 2; i < 10000; i++ {
		n := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if !taken(n) {
			return n
		}
	}
	return name + "-" + newID()
}

// contentRange liest "bytes start-end/total".
func contentRange(h string) (start, total int64, ok bool) {
	h = strings.TrimSpace(h)
	if !strings.HasPrefix(h, "bytes ") {
		return 0, 0, false
	}
	h = h[6:]
	slash := strings.IndexByte(h, '/')
	if slash < 0 {
		return 0, 0, false
	}
	total, err := strconv.ParseInt(h[slash+1:], 10, 64)
	if err != nil {
		total = -1
	}
	rng := h[:slash]
	if rng == "*" {
		return 0, total, err == nil
	}
	dash := strings.IndexByte(rng, '-')
	if dash < 0 {
		return 0, 0, false
	}
	start, err = strconv.ParseInt(rng[:dash], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return start, total, true
}

// reLeftover sind die Zwischenordner des Entpackens (siehe extractArchive), reID eine Kennung (newID).
var (
	reLeftover = regexp.MustCompile(`^\.ferrumfix-extract-[0-9a-f]{16}$`)
	reID       = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

// cleanLeftovers entfernt beim Start, was ein hartes Ende liegen ließ: Zwischenordner des Entpackens
// in den Ordnern der Pakete und Arbeitsordner von Videos, deren Link nicht mehr wartet. Gelöscht werden
// nur echte Ordner mit genau diesen Namen.
func (e *engine) cleanLeftovers() {
	dirs := func(dir string) []string {
		entries, _ := fs.ReadDir(e.root.FS(), dir)
		var out []string
		for _, en := range entries {
			if en.IsDir() {
				out = append(out, en.Name())
			}
		}
		return out
	}
	open := map[string]bool{}
	e.q.mu.Lock()
	for _, p := range e.q.packages {
		for _, l := range p.Links {
			open[l.ID] = l.State != stDone
		}
	}
	e.q.mu.Unlock()
	n := 0
	drop := func(p string) {
		if err := e.root.RemoveAll(p); err == nil {
			n++
		}
	}
	for _, d := range dirs(".") {
		switch {
		case reLeftover.MatchString(d):
			drop(d)
		case d == videoWorkDir:
			for _, id := range dirs(d) {
				if reID.MatchString(id) && !open[id] {
					drop(path.Join(d, id))
				}
			}
			e.root.Remove(d) // nur, wenn leer
		default:
			for _, x := range dirs(d) {
				if reLeftover.MatchString(x) {
					drop(path.Join(d, x))
				}
			}
		}
	}
	if n > 0 {
		e.log.Info("leftover work folders removed", "count", n)
	}
}

// removeParts löscht die Zwischendateien entfernter Links.
func (e *engine) removeParts(folder string, files []string) {
	for _, f := range files {
		e.root.Remove(path.Join(folder, partName(f)))
	}
}

// removeFiles löscht Dateien und Zwischendateien eines entfernten Pakets und den Ordner, wenn er
// danach leer ist. Entpacktes bleibt.
func (e *engine) removeFiles(folder string, files []string) {
	e.removeParts(folder, files)
	for _, f := range files {
		e.root.Remove(path.Join(folder, f))
	}
	if folder != "." {
		e.root.Remove(folder) // nur, wenn leer
	}
}
