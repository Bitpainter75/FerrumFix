package main

import (
	"context"
	"io/fs"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Audiodatei zum Video: Bei YouTube legt FerrumFix neben das Video immer auch den Ton als MP3 (Patrick,
// 2026-12-18, für Musikvideos). Quelle ist die beste Tonspur des Portals (bei YouTube meist Opus); im Video
// steckt der Verträglichkeit wegen AAC, das bei gleicher Bitrate etwas schlechter ist. yt-dlp lädt sie als
// kleine Datei nach; klappt das nicht, dient der Ton des Videos als Quelle.

// audioHosts sind die Portale, bei denen zum Video eine Audiodatei entsteht.
var audioHosts = []string{"youtube.com", "youtu.be", "youtube-nocookie.com"}

func wantsAudio(link string) bool { return hostIn(link, audioHosts) }

// audioTimeout ist die Frist für das Umwandeln (auch bei stundenlangen Videos).
const audioTimeout = 2 * time.Hour

// bestAudio lädt die beste Tonspur allein in den Arbeitsordner und liefert ihren Dateinamen ("" ohne).
func (e *engine) bestAudio(ctx context.Context, ytdlp, rel, abs, link, deno string, limitKB int) string {
	args := []string{"--ignore-config", "--no-cache-dir", "--no-playlist", "--playlist-items", "1", "--no-remote-components",
		"--color", "never", "--newline", "--quiet", "--progress", "--no-simulate", "--no-continue", "--force-overwrites",
		"--socket-timeout", "30", "--retries", "5", "--fragment-retries", "10",
		"-P", abs, "-P", "temp:" + abs, "-o", "sound.%(ext)s", "-f", "ba",
		"--print", "after_move:FFXFILE %(filepath)j"}
	if deno != "" {
		args = append(args, "--js-runtimes", "deno:"+deno)
	}
	if limitKB > 0 {
		args = append(args, "--limit-rate", strconv.Itoa(limitKB)+"K")
	}
	res, err := e.video.run(ctx, ytdlp, abs, append(args, "--", link), e.video.tools.workEnv, func(string) {}, func(_, _, _ int64) {})
	if err != nil || res.file == "" {
		return ""
	}
	name := filepath.Base(res.file)
	if st, err := e.root.Lstat(path.Join(rel, name)); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return ""
	}
	return name
}

// audioFile ist der Name der MP3 im Arbeitsordner.
const audioFile = "audio.mp3"

// extractAudio wandelt die Tonspur der Datei file im Arbeitsordner in eine MP3 dort um (beste variable
// Bitrate, mit Titel und, wenn das Portal ihn nennt, Interpret) und liefert deren Namen.
func (e *engine) extractAudio(ctx context.Context, ffmpeg, rel, file, title, artist string) (string, error) {
	if ffmpeg == "" {
		return "", failCode("video_audio_failed")
	}
	out := audioFile
	e.root.Remove(path.Join(rel, out))
	ctx, cancel := context.WithTimeout(ctx, audioTimeout)
	defer cancel()
	args := []string{"-nostdin", "-v", "error", "-y", "-protocol_whitelist", "file", "-i", "file:" + file,
		"-map", "0:a:0", "-map_metadata", "-1", "-c:a", "libmp3lame", "-q:a", "0", "-id3v2_version", "3"}
	for _, tag := range [][2]string{{"title", title}, {"artist", artist}} {
		if v := strings.ReplaceAll(tag[1], "\x00", ""); v != "" {
			args = append(args, "-metadata", tag[0]+"="+v)
		}
	}
	args = append(args, "file:"+out)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Env = e.video.tools.workEnv
	cmd.Dir = filepath.Join(e.video.dir, filepath.FromSlash(rel))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return "", failCode("video_audio_failed")
	}
	st, err := e.root.Lstat(path.Join(rel, out))
	if err != nil || st.Mode()&fs.ModeType != 0 || st.Size() == 0 {
		return "", failCode("video_audio_failed")
	}
	return out, nil
}
