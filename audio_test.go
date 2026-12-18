package main

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeFfmpeg schreibt "mp3:" und den Inhalt der Eingabe in die letzte genannte Datei; mit FAIL im Namen des Programms scheitert es.
const fakeFfmpeg = `#!/bin/sh
if [ "$1" = "-version" ]; then echo "ffmpeg version 9.1 Copyright"; exit 0; fi
case "$0" in *FAIL*) exit 1;; esac
prev=""; in=""
for a in "$@"; do [ "$prev" = "-i" ] && in="$a"; prev="$a"; last="$a"; done
{ printf 'mp3:'; cat "${in#file:}"; } > "${last#file:}"
`

func audioEnv(t *testing.T, ffmpeg string) *testEnv {
	asVideoHost(t)
	old := audioHosts
	audioHosts = []string{"127.0.0.1"}
	t.Cleanup(func() { audioHosts = old })
	data := t.TempDir()
	putFakeYtDlp(t, data)
	bin := ""
	if ffmpeg != "" {
		bin = filepath.Join(t.TempDir(), ffmpeg)
		if err := os.WriteFile(bin, []byte(fakeFfmpeg), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return newTestEnvWith(t, nil, func(e *engine, dir string) { e.video = newVideo(newTools(data, bin), dir) })
}

// Bei YouTube liegt neben dem Video eine MP3 gleichen Namens; Entfernen nimmt beide mit.
func TestVideoWithAudioFile(t *testing.T) {
	env := audioEnv(t, "ffmpeg")
	id := env.add(htmlServer(t).URL+"/watch", nil)
	env.waitNote("package_done:Paket")
	l := env.link()
	if l.File != "Ein Video_ Test-Teil 1_.mp4" || l.Audio != "Ein Video_ Test-Teil 1_.mp3" || l.Note != "" {
		t.Fatalf("link %+v", l)
	}
	for f, want := range map[string]string{l.File: "videodata", l.Audio: "mp3:opus"} {
		if b, err := os.ReadFile(filepath.Join(env.dir, "Paket", f)); err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", f, b, err)
		}
	}
	env.call("POST", "/api/packages/"+id+"/remove", map[string]any{"deleteFiles": true})
	if _, err := os.Stat(filepath.Join(env.dir, "Paket")); !os.IsNotExist(err) {
		t.Fatalf("folder left: %v", err)
	}
}

// Lässt sich die Tonspur nicht einzeln laden, entsteht die MP3 aus dem Video.
func TestVideoAudioFromVideo(t *testing.T) {
	env := audioEnv(t, "ffmpeg")
	env.add(htmlServer(t).URL+"/nosound", nil)
	env.waitNote("package_done:Paket")
	if b, _ := os.ReadFile(filepath.Join(env.dir, "Paket", env.link().Audio)); string(b) != "mp3:videodata" {
		t.Fatalf("audio %q, link %+v", b, env.link())
	}
}

// Scheitert der Ton, bleibt das Video fertig, mit Hinweis.
func TestVideoAudioFails(t *testing.T) {
	for _, bin := range []string{"", "ffmpegFAIL"} {
		env := audioEnv(t, bin)
		env.add(htmlServer(t).URL+"/watch", nil)
		env.waitNote("package_done:Paket")
		if l := env.link(); l.State != stDone || l.File == "" || l.Audio != "" || l.Note != "video_audio_failed" {
			t.Fatalf("%q: %+v", bin, l)
		}
	}
}

func TestWantsAudio(t *testing.T) {
	for link, want := range map[string]bool{"https://www.youtube.com/watch?v=a": true, "https://youtu.be/a": true,
		"https://music.youtube.com/watch?v=a": true, "https://www.zdf.de/filme/x": false} {
		if wantsAudio(link) != want {
			t.Error(link)
		}
	}
}
