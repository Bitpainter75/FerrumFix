package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func (env *testEnv) states() string {
	pk, _ := env.q.view()
	out := ""
	for _, p := range pk {
		for _, l := range p.Links {
			out += l.State + " "
		}
	}
	return out
}

func (env *testEnv) waitState(want string) {
	env.t.Helper()
	for end := time.Now().Add(5 * time.Second); env.states() != want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			env.t.Fatalf("states %q, want %q", env.states(), want)
		}
	}
}

// "Alles anhalten" und das Speichern der Einstellungen lassen einzeln angehaltene Links stehen; was
// dabei lud, wartet und läuft beim Fortsetzen weiter.
func TestPauseAllKeepsPausedLinks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.Write(make([]byte, 1000))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close) // erst nach der Warteschlange: sonst wartet Close auf laufende Downloads
	env := newTestEnv(t, nil)
	s := Settings{Parallel: 2, Retries: 1}
	env.call("PUT", "/api/settings", s)
	one := env.add(srv.URL+"/a.bin", nil)
	env.waitState("downloading ")
	env.call("POST", "/api/packages/"+one+"/pause", nil)
	env.waitState("paused ")
	env.add(srv.URL+"/b.bin", nil)
	env.waitState("paused downloading ")
	s.Paused = true
	env.call("PUT", "/api/settings", s)
	env.waitState("paused queued ")
	s.SpeedLimit = 100 // Einstellungen speichern, während alles angehalten ist
	env.call("PUT", "/api/settings", s)
	env.waitState("paused queued ")
	s.Paused = false
	env.call("PUT", "/api/settings", s)
	env.waitState("paused downloading ")
}

// Ein gescheitertes Speichern bleibt vorgemerkt, auch wenn erst das Umbenennen scheitert.
func TestSaveRetriesAfterFailure(t *testing.T) {
	for _, step := range []string{"write", "rename"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			q, err := openQueue(dir)
			if err != nil {
				t.Fatal(err)
			}
			q.change(func() { q.packages = []*Package{{ID: "p", Name: "Paket"}} })
			// Ein Ordner am Platz der Zwischendatei bzw. der Zieldatei lässt genau diesen Schritt scheitern.
			block := q.path
			if step == "write" {
				block += ".tmp"
			}
			os.MkdirAll(block+"/x", 0o755)
			if q.save() == nil {
				t.Fatal("no error")
			}
			if _, err := os.Stat(q.path + ".tmp"); step == "rename" && !os.IsNotExist(err) {
				t.Error("temporary file left behind")
			}
			os.RemoveAll(block)
			if err := q.save(); err != nil {
				t.Fatal(err)
			}
			again, err := openQueue(dir)
			if err != nil || len(again.packages) != 1 {
				t.Fatalf("change lost: %v %d", err, len(again.packages))
			}
			if st, _ := os.Stat(q.path); st.Mode() != fs.FileMode(0o600) {
				t.Errorf("mode %v", st.Mode())
			}
			// Nichts geändert: nichts geschrieben.
			os.Remove(q.path)
			if q.save(); fileExists(q.path) {
				t.Error("written without a change")
			}
		})
	}
}

// Beenden zählt nicht als gescheiterter Versuch, und ein einzeln angehaltener Link bleibt angehalten.
func TestShutdownKeepsStates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.Write(make([]byte, 1000))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close) // erst nach der Warteschlange: sonst wartet Close auf laufende Downloads
	env := newTestEnv(t, nil)
	env.call("PUT", "/api/settings", Settings{Parallel: 2})
	one := env.add(srv.URL+"/a.bin", nil)
	env.call("POST", "/api/packages/"+one+"/pause", nil)
	env.add(srv.URL+"/b.bin", nil)
	env.waitState("paused downloading ")
	env.stop()
	<-env.done
	if got := env.states(); got != "paused queued " {
		t.Fatalf("states %q", got)
	}
	if pk, _ := env.q.view(); pk[1].Links[0].Tries != 0 {
		t.Fatalf("tries %d", pk[1].Links[0].Tries)
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
