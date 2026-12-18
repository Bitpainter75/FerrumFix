package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Video-Downloads über yt-dlp: Links, die direkt geladen eine Webseite liefern (Videoportale,
// Mediatheken; bekannte gleich, siehe videohosts.go), lädt yt-dlp, wenn der Administrator es in den Ordner tools gelegt hat. Ohne yt-dlp
// bleibt alles wie bisher (Fehler web_page).
//
// yt-dlp läuft als Programm ohne Shell mit knapper Umgebung, ohne Konfigurationsdateien, ohne Cookies,
// ohne Zwischenspeicher und ohne nachgeladene Bestandteile. Es schreibt nur in einen eigenen
// Arbeitsordner je Link im Ordner der Downloads (gleiche Platte, deshalb nur Umbenennen am Ende);
// erst die fertige Datei kommt mit sauberem Namen in den Ordner des Pakets.

// videoVia ist die Angabe Via eines Links, den yt-dlp lädt.
const videoVia = "video"

// videoWorkDir ist der Ordner der Arbeitsordner im Ordner der Downloads.
const videoWorkDir = ".ferrumfix-video"

// video hält, was yt-dlp braucht.
type video struct {
	tools *tools
	// dir ist der absolute Pfad des Ordners der Downloads (yt-dlp bekommt absolute Pfade).
	dir string
	// timeout ist die Frist für einen ganzen Download, stall die Frist ohne jede Ausgabe.
	timeout time.Duration
	stall   time.Duration
	// grace ist die Zeit zwischen SIGINT und SIGKILL beim Abbrechen.
	grace time.Duration
}

func newVideo(t *tools, downloadsDir string) *video {
	abs, err := filepath.Abs(downloadsDir)
	if err != nil {
		abs = downloadsDir
	}
	return &video{tools: t, dir: abs, timeout: 12 * time.Hour, stall: 15 * time.Minute, grace: 10 * time.Second}
}

// videoReady sagt, ob yt-dlp benutzbar ist.
func (e *engine) videoReady(ctx context.Context) bool {
	return e.video != nil && e.video.tools.ytdlp(ctx).usable()
}

// toolError übersetzt den Stand von yt-dlp in einen Fehler (nil: benutzbar).
func toolError(info toolInfo) error {
	switch {
	case !info.Found:
		return failCode("video_tool_missing")
	case info.Error == "not_executable":
		return failCode("video_tool_not_executable")
	case !info.usable():
		return failCode("video_tool_broken")
	}
	return nil
}

// workOf ist der Arbeitsordner eines Links (relativ zum Ordner der Downloads).
func workOf(id string) string { return path.Join(videoWorkDir, id) }

// prepareWork legt den Arbeitsordner an und prüft, dass weder er noch der Ordner darüber ein Symlink
// ist: yt-dlp schreibt über einen absoluten Pfad, also ohne den Schutz von os.Root.
func (e *engine) prepareWork(id string) (string, error) {
	rel := workOf(id)
	if err := e.root.MkdirAll(rel, 0o755); err != nil {
		return "", err
	}
	for _, p := range []string{videoWorkDir, rel} {
		st, err := e.root.Lstat(p)
		if err != nil {
			return "", err
		}
		if !st.IsDir() || st.Mode()&fs.ModeSymlink != 0 {
			return "", failCode("blocked_address")
		}
	}
	return rel, nil
}

// dropWork entfernt den Arbeitsordner eines Links und den gemeinsamen Ordner, wenn er leer ist.
func (e *engine) dropWork(id string) {
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return
	}
	e.root.RemoveAll(workOf(id))
	e.root.Remove(videoWorkDir) // nur, wenn leer
}

// dropWorks entfernt die Arbeitsordner mehrerer Links (beim Entfernen aus der Liste).
func (e *engine) dropWorks(ids []string) {
	if e.video == nil {
		return
	}
	for _, id := range ids {
		e.dropWork(id)
	}
}

// videoArgs baut die Argumente für yt-dlp.
// Je Link genau ein Video: bei Video mit Liste nur das Video, bei einer reinen Liste nur das erste.
func videoArgs(work, link, ffmpeg, deno string, limitKB int) []string {
	a := []string{
		"--ignore-config", "--no-cache-dir", "--no-playlist", "--playlist-items", "1", "--no-remote-components",
		"--color", "never", "--newline", "--quiet", "--progress", "--no-simulate",
		"--socket-timeout", "30", "--retries", "5", "--fragment-retries", "10",
		"-P", work, "-P", "temp:" + work, "-o", "video.%(ext)s",
		"--progress-template", "download:FFXP %(progress.downloaded_bytes)s %(progress.total_bytes)s %(progress.total_bytes_estimate)s %(progress.speed)s",
		"--print", "before_dl:FFXINFO %(title)j",
		"--print", "before_dl:FFXARTIST %(artist)j",
		"--print", "after_move:FFXFILE %(filepath)j",
		"--print", "after_move:FFXCODEC %(vcodec)s %(acodec)s",
	}
	if ffmpeg != "" {
		// Immer Bild UND Ton (Patrick, 2026-12-17): beste Bildspur plus beste Tonspur, sonst das beste
		// Format, das beides enthält ("b" nimmt nie reine Bild- oder Tonformate). Bei gleicher Auflösung
		// lieber MP4; zusammengefügt als MP4, wenn die Codecs passen, sonst MKV. Einzelne Dateien in
		// anderen Behältern werden MKV. Endet es trotzdem ohne Ton oder Bild, meldet run einen Fehler.
		a = append(a, "--ffmpeg-location", ffmpeg, "-f", "bv*+ba/b", "-S", "res,ext:mp4:m4a",
			"--merge-output-format", "mp4/mkv", "--remux-video", "mp4>mp4/mkv")
	} else {
		// Ohne ffmpeg nichts zusammenführen: nur Formate mit Bild und Ton.
		a = append(a, "-f", "b")
	}
	if deno != "" {
		a = append(a, "--js-runtimes", "deno:"+deno)
	}
	if limitKB > 0 {
		a = append(a, "--limit-rate", strconv.Itoa(limitKB)+"K")
	}
	return append(a, "--", link)
}

// videoProgress rechnet die Fortschrittszeilen zusammen: Bild und Ton lädt yt-dlp nacheinander als
// eigene Dateien, deren Zahlen jeweils bei 0 beginnen.
type videoProgress struct {
	base, last, total int64
}

// line liest "FFXP geladen gesamt geschätzt tempo" (fehlende Werte "NA") und liefert geladen,
// gesamt (-1 unbekannt) und Tempo.
func (v *videoProgress) line(s string) (done, total, speed int64, ok bool) {
	f := strings.Fields(s)
	if len(f) != 5 || f[0] != "FFXP" {
		return 0, 0, 0, false
	}
	num := func(x string) int64 {
		n, err := strconv.ParseFloat(x, 64)
		if err != nil || n < 0 || n > 1<<50 {
			return -1
		}
		return int64(n)
	}
	d, tot, est, sp := num(f[1]), num(f[2]), num(f[3]), num(f[4])
	if d < 0 {
		return 0, 0, 0, false
	}
	if tot < 0 {
		tot = est
	}
	if d < v.last/2 && v.last > 0 {
		// Neue Datei (etwa der Ton nach dem Bild).
		if v.total > v.last {
			v.base += v.total
		} else {
			v.base += v.last
		}
		v.total = 0
	}
	v.last = d
	if tot > 0 {
		v.total = tot
	}
	total = -1
	if v.total > 0 {
		total = v.base + v.total
	}
	if sp < 0 {
		sp = 0
	}
	return v.base + d, total, sp, true
}

// downloadVideo lädt einen Link mit yt-dlp.
func (e *engine) downloadVideo(ctx context.Context, t *task, p Package, l Link) error {
	info := e.video.tools.ytdlp(ctx)
	if err := toolError(info); err != nil {
		return err
	}
	folder := folderOf(&p)
	if err := e.root.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	rel, err := e.prepareWork(l.ID)
	if err != nil {
		return err
	}
	abs := filepath.Join(e.video.dir, filepath.FromSlash(rel))
	ffmpeg := ""
	if fi := e.video.tools.ffmpegInfo(ctx); fi.usable() {
		ffmpeg = fi.path
	}
	deno := ""
	if di := e.video.tools.deno(ctx); di.usable() {
		deno = di.path
	}
	e.q.mu.Lock()
	limit := e.q.settings.SpeedLimit
	e.q.mu.Unlock()
	e.q.change(func() {
		if _, cur := e.q.findLink(l.ID); cur != nil {
			cur.Via = videoVia
			cur.State = stDownloading
			cur.Audio, cur.Note = "", ""
		}
	})
	t.done.Store(0)
	e.video.tools.prepare()
	res, err := e.video.run(ctx, info.path, abs, videoArgs(abs, l.URL, ffmpeg, deno, limit), e.video.tools.workEnv, func(title string) {
		if n := strings.TrimSuffix(videoName(title, ".x", l.ID), ".x"); title != "" && n != "" {
			e.q.change(func() {
				if pk, cur := e.q.findLink(l.ID); cur != nil {
					cur.Name = n
					if pk.AutoName {
						pk.Name, pk.AutoName = n, false
					}
				}
			})
		}
	}, func(done, total, speed int64) {
		t.done.Store(done)
		t.speed.Store(speed)
		if total > 0 {
			e.q.change(func() {
				if _, cur := e.q.findLink(l.ID); cur != nil && cur.Size != total {
					cur.Size = total
				}
			})
		}
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err() // Anhalten oder Entfernen: der Arbeitsordner bleibt bzw. geht mit dem Link
		}
		if !retryable(err) {
			e.dropWork(l.ID)
		}
		return err
	}
	file, err := e.videoResult(rel, res.file)
	if err != nil {
		e.dropWork(l.ID)
		return err
	}
	st, err := e.root.Stat(path.Join(rel, file))
	if err != nil {
		return err
	}
	// Erst die MP3 erzeugen, dann beides ablegen. Scheitert der Ton, bleibt das Video fertig und der
	// Link trägt einen Hinweis.
	audio, note := "", ""
	if wantsAudio(l.URL) {
		src := ""
		if ffmpeg != "" {
			src = e.bestAudio(ctx, info.path, rel, abs, l.URL, deno, limit)
		}
		if src != "" {
			audio, err = e.extractAudio(ctx, ffmpeg, rel, src, res.title, res.artist)
		}
		if audio == "" && ctx.Err() == nil {
			audio, err = e.extractAudio(ctx, ffmpeg, rel, file, res.title, res.artist)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			note = errorCode(err)
			e.log.Info("audio file failed", "error", note)
		}
	}
	name := videoName(res.title, file, l.ID)
	final := e.freeName(folder, name)
	if err := e.root.Rename(path.Join(rel, file), path.Join(folder, final)); err != nil {
		return err
	}
	audioFinal := ""
	if audio != "" {
		audioFinal = e.freeName(folder, strings.TrimSuffix(final, path.Ext(final))+path.Ext(audio))
		if err := e.root.Rename(path.Join(rel, audio), path.Join(folder, audioFinal)); err != nil {
			audioFinal, note = "", "video_audio_failed"
		}
	}
	t.done.Store(st.Size())
	e.q.change(func() {
		if _, cur := e.q.findLink(l.ID); cur != nil {
			cur.File, cur.Size = final, st.Size()
			cur.Audio, cur.Note = audioFinal, note
			if res.title != "" {
				cur.Name = strings.TrimSuffix(final, path.Ext(final))
			}
		}
	})
	e.dropWork(l.ID)
	return nil
}

// videoResult findet die fertige Datei im Arbeitsordner: die von yt-dlp genannte, sonst
// video.mp4 bzw. video.mkv. Nur gewöhnliche Dateien direkt im Arbeitsordner zählen.
func (e *engine) videoResult(rel, reported string) (string, error) {
	cands := []string{}
	if reported != "" {
		cands = append(cands, filepath.Base(reported))
	}
	cands = append(cands, "video.mp4", "video.mkv", "video.webm")
	for _, c := range cands {
		if c == "" || c == "." || c == "/" || strings.HasSuffix(c, ".part") || strings.HasSuffix(c, ".ytdl") {
			continue
		}
		st, err := e.root.Lstat(path.Join(rel, c))
		if err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			return c, nil
		}
	}
	return "", failCode("video_no_file")
}

// videoName baut den Dateinamen aus dem Titel und der Endung der fertigen Datei.
func videoName(title, file, id string) string {
	ext := strings.ToLower(path.Ext(file))
	if ext == "" || len(ext) > 6 {
		ext = ".mp4"
	}
	// Schrägstriche im Titel sind Teil des Namens, kein Pfad.
	n := safeName(strings.NewReplacer("/", "-", `\`, "-").Replace(title))
	for len(n)+len(ext) > 200 {
		r := []rune(n)
		n = strings.TrimRight(string(r[:len(r)-1]), ". ")
	}
	if n == "" {
		n = "video-" + id
	}
	return n + ext
}

// videoRun ist das Ergebnis eines Laufs.
type videoRun struct {
	title string
	// artist ist der Interpret, wenn das Portal einen nennt.
	artist string
	file   string
	// vcodec und acodec der fertigen Datei ("none": Spur fehlt, "" unbekannt).
	vcodec, acodec string
}

// run startet yt-dlp in einer eigenen Prozessgruppe (damit auch ffmpeg und die Teile der Fassung
// aus einer Datei mit beendet werden), liest die Ausgabe Zeile für Zeile und bricht ab bei Ende des
// Kontexts (Anhalten, Entfernen, Beenden), nach der Frist oder wenn zu lange nichts kommt. Fehler
// sind immer Codes; die Ausgabe von yt-dlp (Adressen, Titel) geht nie ins Log.
func (v *video) run(ctx context.Context, bin, dir string, args, env []string, onTitle func(string), onProgress func(done, total, speed int64)) (videoRun, error) {
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return videoRun{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return videoRun{}, err
	}
	if err := cmd.Start(); err != nil {
		if isExecError(err) {
			return videoRun{}, failCode("video_tool_broken")
		}
		return videoRun{}, err
	}
	lines := make(chan string, 64)
	var readers sync.WaitGroup
	read := func(r io.Reader, prefix string) {
		defer readers.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			lines <- prefix + sc.Text()
		}
		io.Copy(io.Discard, r)
	}
	readers.Add(2)
	go read(stdout, "1")
	go read(stderr, "2")
	go func() {
		readers.Wait()
		close(lines)
	}()

	signal := func(sig syscall.Signal) {
		if cmd.Process != nil {
			syscall.Kill(-cmd.Process.Pid, sig)
		}
	}
	var res videoRun
	var errs []string
	var prog videoProgress
	deadline := time.NewTimer(v.timeout)
	defer deadline.Stop()
	stall := time.NewTimer(v.stall)
	defer stall.Stop()
	var kill <-chan time.Time
	var why error
	stop := func(reason error) {
		if why != nil {
			return
		}
		why = reason
		signal(syscall.SIGINT)
		kill = time.After(v.grace)
	}
	done := ctx.Done()
loop:
	for {
		select {
		case s, ok := <-lines:
			if !ok {
				break loop
			}
			stall.Reset(v.stall)
			fromErr, s := s[0] == '2', s[1:]
			switch {
			case strings.HasPrefix(s, "FFXINFO "):
				var title string
				if json.Unmarshal([]byte(s[8:]), &title) == nil {
					res.title = title
					onTitle(title)
				}
			case strings.HasPrefix(s, "FFXARTIST "):
				var a string
				if json.Unmarshal([]byte(s[10:]), &a) == nil && a != "NA" {
					res.artist = a
				}
			case strings.HasPrefix(s, "FFXFILE "):
				var f string
				if json.Unmarshal([]byte(s[8:]), &f) == nil {
					res.file = f
				}
			case strings.HasPrefix(s, "FFXCODEC "):
				if f := strings.Fields(s[9:]); len(f) == 2 {
					res.vcodec, res.acodec = strings.ToLower(f[0]), strings.ToLower(f[1])
				}
			case strings.HasPrefix(s, "FFXP "):
				if d, tot, sp, ok := prog.line(s); ok {
					onProgress(d, tot, sp)
				}
			case fromErr:
				if len(errs) < 40 {
					errs = append(errs, s)
				}
			}
		case <-done:
			done = nil
			stop(ctx.Err())
		case <-deadline.C:
			stop(retryCode("timeout"))
		case <-stall.C:
			stop(retryCode("timeout"))
		case <-kill:
			kill = nil
			signal(syscall.SIGKILL)
		}
	}
	// Die Ausgabe ist zu Ende; auf das Ende des Prozesses warten (notfalls hart beenden).
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-waited:
	case <-time.After(v.grace):
		signal(syscall.SIGKILL)
		werr = <-waited
	}
	// Reste der Gruppe (ffmpeg) nie weiterlaufen lassen.
	signal(syscall.SIGKILL)
	if why != nil {
		return res, why
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if werr != nil {
		return res, classifyVideo(errs)
	}
	// Nie still eine stumme Datei oder nur Ton ablegen.
	if res.acodec == "none" {
		return res, failCode("video_no_audio")
	}
	if res.vcodec == "none" {
		return res, failCode("video_no_video")
	}
	return res, nil
}

// classifyVideo macht aus den Fehlerzeilen von yt-dlp einen Code. Die Zeilen selbst (mit Adressen
// und Titeln) verlassen die Funktion nie.
func classifyVideo(lines []string) error {
	all := strings.ToLower(strings.Join(lines, "\n"))
	has := func(xs ...string) bool {
		for _, x := range xs {
			if strings.Contains(all, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("no space left"):
		return failCode("disk_full")
	case has("no such option", "unrecognized arguments"):
		return failCode("video_tool_old")
	case has("drm protect", "drm-protect", "use drm"):
		return failCode("video_drm")
	case has("unsupported url"):
		return failCode("web_page")
	case has("available in your country", "geo restrict", "geo-restrict", "geoblock", "not available from your location"):
		return failCode("video_geo")
	case has("confirm you're not a bot", "confirm you’re not a bot", "not a bot"):
		return failCode("video_bot")
	case has("private video", "sign in", "login required", "log in", "members-only", "requires authentication"):
		return failCode("video_login")
	case has("javascript runtime", "js runtime", "challenge solving failed", "n challenge"):
		return failCode("video_js")
	case has("requested format is not available", "no video formats found"):
		return failCode("video_format")
	case has("http error 404", "video unavailable", "has been removed", "does not exist", "is not available", "no longer available"):
		return failCode("offline")
	case has("http error 429", "too many requests"):
		return retryCode("http_429")
	case has("timed out", "connection reset", "temporary failure", "unable to download", "network is unreachable", "connection refused", "name resolution", "http error 5"):
		return retryCode("connect")
	case has("ffmpeg"):
		return failCode("video_ffmpeg")
	}
	return retryCode("video_failed")
}
