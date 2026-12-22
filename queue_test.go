package main

import (
	"net/http"
	"net/http/httptest"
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
