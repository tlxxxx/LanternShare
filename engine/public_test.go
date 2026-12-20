package lantern

import (
	"bytes"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Only opt in with two fresh synthetic devices and a text fixture.
func TestPublicWAN(t *testing.T) {
	if os.Getenv("LANTERN_PUBLIC_TEST") != "1" {
		t.Skip("external PeerServer and STUN, opt-in only")
	}
	testWAN(t, "public", "", false)
}

// Invoked by tool/sql-test.mjs with a local PostgreSQL RPC adapter. Never
// accept user-provided cloud keys in integration tests.
func TestHostedWAN(t *testing.T) {
	url := os.Getenv("LANTERN_POSTGREST_TEST")
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Skip("run tool/sql-test.mjs")
	}
	for _, auto := range []bool{false, true} {
		name := "manual"
		if auto {
			name = "auto"
		}
		t.Run(name, func(t *testing.T) {
			var hits, offers atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				up := websocket.Upgrader{}
				ws, err := up.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer ws.Close()
				hits.Add(1)
				ws.WriteJSON(M{"type": "OPEN"})
				for {
					var frame peerMessage
					if ws.ReadJSON(&frame) != nil {
						return
					}
					if frame.Type == "OFFER" {
						offers.Add(1)
					}
				}
			}))
			old := peerEndpoint
			peerEndpoint = "ws" + strings.TrimPrefix(srv.URL, "http")
			t.Cleanup(func() { srv.Close(); peerEndpoint = old })
			testWAN(t, "hosted", url, auto)
			if !auto && hits.Load() != 0 {
				t.Fatal("manual selection touched public service")
			}
			if auto && offers.Load() != 1 {
				t.Fatal("expected exactly one lost offer before fallback", offers.Load())
			}
		})
	}
}

func testWAN(t *testing.T, service, url string, auto bool) {
	a, b := app(t, "desktop-test-a"), app(t, "desktop-test-b")
	for _, e := range []*Engine{a, b} {
		e.Lock()
		e.cfg.Config.Mode = "wan"
		e.cfg.Config.Service = service
		if url != "" {
			e.cfg.Config.URL = url
			e.cfg.Config.Key = "sb_publishable_only_for_local_sql_tests"
		}
		if auto {
			e.cfg.Config.Auto = true
			e.cfg.Config.Service = "public"
		}
		e.restart()
		e.Unlock()
	}
	for _, e := range []*Engine{a, b} {
		wait(t, e, func() bool { return e.brokerFor(service) != nil && (!auto || e.brokerFor("public") != nil) })
	}
	call(t, a, M{"Op": "connect", "ID": b.id})
	start := time.Now()
	notice := ""
	for time.Since(start) < 38*time.Second {
		state := ""
		connected := true
		for _, p := range [][2]*Engine{{a, b}, {b, a}} {
			e := p[0]
			e.Lock()
			l := e.links[p[1].id]
			state += e.online[service] + " " + e.notice + " "
			if l != nil {
				state += l.State + " " + l.pc.ICEConnectionState().String() + " " + l.Path + " "
			}
			if l == nil || l.State != "check" {
				connected = false
			}
			e.Unlock()
		}
		if state != notice {
			notice = state
			t.Log(time.Since(start), state)
		}
		if connected {
			break
		}
		time.Sleep(120 * time.Millisecond)
	}
	a.Lock()
	l := a.links[b.id]
	ok := l != nil && l.State == "check" && l.Service == service
	code := ""
	if ok {
		code = l.Check
	}
	a.Unlock()
	b.Lock()
	r := b.links[a.id]
	ok = ok && r != nil && r.State == "check" && r.Check == code
	b.Unlock()
	if !ok {
		t.Fatal("no verified direct path")
	}
	call(t, a, M{"Op": "accept", "ID": b.id})
	call(t, b, M{"Op": "accept", "ID": a.id})
	ready(t, a, b)
	for _, e := range []*Engine{a, b} {
		e.Lock()
		e.stopSignals()
		e.Unlock()
	}
	for _, p := range [][2]*Engine{{a, b}, {b, a}} {
		x, y := p[0], p[1]
		wait(t, x, func() bool { return x.links[y.id] != nil && x.links[y.id].State == "ready" })
		payload := bytes.Repeat([]byte("Lantern Share fixture\n"), 65536)
		src := filepath.Join(t.TempDir(), "公网样本.bin")
		if err := os.WriteFile(src, payload, 0600); err != nil {
			t.Fatal(err)
		}
		call(t, x, M{"Op": "push", "ID": y.id, "Paths": []string{src}})
		var id string
		wait(t, y, func() bool {
			for k, v := range y.cfg.Tasks {
				if !v.Send && v.State == "accept" {
					id = k
					return true
				}
			}
			return false
		})
		call(t, y, M{"Op": "task", "ID": id, "Action": "accept"})
		wait(t, x, func() bool { return x.cfg.Tasks[id].State == "done" })
		y.Lock()
		path := y.cfg.Tasks[id].Path
		y.Unlock()
		out, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(out, payload) {
			t.Fatal("mismatch", err)
		}
		y.Lock()
		n := len(y.cfg.Tasks)
		y.Unlock()
		if n > 2 {
			t.Fatal("duplicate transfer")
		}
	}
}
