package lantern

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func configure(t *testing.T, e *Engine, edit func(*Config)) {
	t.Helper()
	e.Lock()
	c := e.cfg.Config
	e.Unlock()
	edit(&c)
	call(t, e, M{"Op": "config", "Config": c})
}
func fixture(t *testing.T, n int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "手机 照片.bin")
	if err := os.WriteFile(path, bytes.Repeat([]byte{63}, n), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func transferID(t *testing.T, e *Engine, state string) string {
	t.Helper()
	var id string
	wait(t, e, func() bool {
		for _, task := range e.cfg.Tasks {
			if task.State == state {
				id = task.ID
				return true
			}
		}
		return false
	})
	return id
}
func taskAction(t *testing.T, e *Engine, id, action string) {
	t.Helper()
	call(t, e, M{"Op": "task", "ID": id, "Action": action})
}
func push(t *testing.T, from, to *Engine, src string) {
	t.Helper()
	call(t, from, M{"Op": "push", "ID": to.id, "Paths": []string{src}})
}
func noLink(e *Engine, id string) bool { return e.links[id] == nil }
func dialPair(t *testing.T, a, b *Engine) {
	t.Helper()
	b.Lock()
	port := b.listener.Addr().(*net.TCPAddr).Port
	b.Unlock()
	call(t, a, M{"Op": "connect", "ID": b.id, "Address": fmt.Sprintf("127.0.0.1:%d", port)})
}
func ready(t *testing.T, a, b *Engine) {
	t.Helper()
	wait(t, a, func() bool { l := a.links[b.id]; return l != nil && l.State == "ready" })
	wait(t, b, func() bool { l := b.links[a.id]; return l != nil && l.State == "ready" })
}

// Simulate the platform's active transport without sending test data off the LAN.
func attachMeter(e *Engine, policy string, limit int64) {
	e.Lock()
	defer e.Unlock()
	c := &e.cfg.Config
	c.Mode = "wan"
	c.Mobile = policy
	c.AlertMB = 1
	c.LimitMB = limit
	e.cell = true
}
func TestBothAskBeforeMobile(t *testing.T) {
	a, b := app(t, "a"), app(t, "b")
	pair(t, a, b, false)
	attachMeter(a, "ask", 0)
	attachMeter(b, "ask", 0)
	src := fixture(t, 2<<20)
	push(t, a, b, src)
	id := transferID(t, a, "mobile")
	b.Lock()
	if len(b.cfg.Tasks) != 0 {
		b.Unlock()
		t.Fatal("sent before local approval")
	}
	b.Unlock()
	taskAction(t, a, id, "cell")
	transferID(t, b, "accept")
	taskAction(t, b, id, "accept")
	transferID(t, b, "mobile")
	transferID(t, a, "paused")
	taskAction(t, b, id, "cell")
	transferID(t, a, "done")
	transferID(t, b, "done")
	a.Lock()
	up := a.cfg.Config.Up
	down := a.cfg.Config.Down
	a.Unlock()
	b.Lock()
	rUp, rDown := b.cfg.Config.Up, b.cfg.Config.Down
	b.Unlock()
	if up != 2<<20 || rDown != up || down != 0 || rUp != 0 {
		t.Fatalf("counter mismatch %d %d %d %d", up, down, rUp, rDown)
	}
	call(t, b, M{"Op": "clearMeter"})
	b.Lock()
	down = b.cfg.Config.Down
	b.Unlock()
	if down != 0 {
		t.Fatal("meter not cleared")
	}
}
func TestQuotaBothDirections(t *testing.T) {
	for _, receiving := range []bool{false, true} {
		t.Run(fmt.Sprint(receiving), func(t *testing.T) {
			a, b := app(t, "a"), app(t, "b")
			pair(t, a, b, false)
			limited := a
			if receiving {
				limited = b
			}
			attachMeter(limited, "allow", 1)
			src := fixture(t, (3<<20)+11)
			push(t, a, b, src)
			id := transferID(t, b, "accept")
			taskAction(t, b, id, "accept")
			transferID(t, limited, "paused")
			limited.Lock()
			c := limited.cfg.Config
			reason := limited.cfg.Tasks[id].Reason
			limited.Unlock()
			if c.Up+c.Down > 1000000 || c.Up+c.Down <= 0 || !strings.Contains(reason, "上限") {
				t.Fatal(c, reason)
			}
			wait(t, a, func() bool { return a.cfg.Tasks[id].State == "paused" })
			wait(t, b, func() bool { return b.cfg.Tasks[id].State == "paused" })
			configure(t, limited, func(c *Config) { c.LimitMB = 10 })
			taskAction(t, limited, id, "resume")
			transferID(t, b, "done")
			transferID(t, a, "done")
			b.Lock()
			dest := b.cfg.Tasks[id].Path
			b.Unlock()
			p, _ := os.ReadFile(src)
			q, _ := os.ReadFile(dest)
			if !bytes.Equal(p, q) {
				t.Fatal("bad resumed file")
			}
		})
	}
}

func TestNetworkModes(t *testing.T) {
	e := app(t, "手机")
	call(t, e, M{"Op": "net", "NetID": "cell@10.0.0.2", "Ready": true, "Cell": true, "Foreground": true})
	e.Lock()
	bad := e.listener != nil || len(e.services) != 0 || e.canAccept()
	e.Unlock()
	if bad {
		t.Fatal("LAN slipped onto cellular")
	}
	configure(t, e, func(c *Config) { c.Mode = "wan"; c.Mobile = "deny" })
	e.Lock()
	bad = len(e.services) != 0 || e.canAccept()
	e.Unlock()
	if bad {
		t.Fatal("forbidden mobile service")
	}
	configure(t, e, func(c *Config) { c.Mode = "lan"; c.Mobile = "allow" })
	call(t, e, M{"Op": "net", "Ready": true, "NetID": "wifi", "Foreground": true})
	e.Lock()
	bad = e.listener == nil || !e.canAccept()
	e.Unlock()
	if bad {
		t.Fatal("Wi-Fi recovery")
	}
}

func TestLocalNetworkSelection(t *testing.T) {
	for _, v := range []struct {
		netID, want string
		ok          bool
	}{
		{"wifi@fe80::47,192.168.0.6", "192.168.0.6", true},
		{"ethernet@10.6.0.4,192.168.10.10", "10.6.0.4", true},
		{"wifi@169.254.7.14", "169.254.7.14", true},
		{"wifi@127.0.0.1", "", false},
		{"wifi@fe80::1", "", false},
		{"wifi@192.0.2.1", "", false},
		{"wifi@", "", false},
		{"", "", true},
	} {
		ip, ok := lanBinding(v.netID)
		if ok != v.ok || v.want == "" && ip != nil || v.want != "" && ip.String() != v.want {
			t.Errorf("%q selected %v %v", v.netID, ip, ok)
		}
	}
	e := app(t, "双网络手机")
	def := "cell@10.0.2.15"
	// An IPv6-only local network must stay scoped and never fall back to
	// the cellular default, even if its IPv4 address looks private.
	local := "wifi@fe80::9"
	call(t, e, M{"Op": "net", "Ready": true, "Cell": true, "Foreground": true, "NetID": def, "LocalNet": local})
	e.Lock()
	bad := e.cell || e.netID != local || e.listener != nil || len(e.services) != 0
	e.Unlock()
	if bad {
		t.Fatal("LAN used the wrong adapter")
	}
	configure(t, e, func(c *Config) { c.Mode = "wan"; c.Mobile = "deny" })
	e.Lock()
	bad = !e.cell || e.netID != def || e.canAccept() || len(e.services) != 0
	e.Unlock()
	if bad {
		t.Fatal("WAN bypassed mobile policy")
	}
	configure(t, e, func(c *Config) { c.Mode = "lan" })
	e.Lock()
	bad = e.cell || e.netID != local || len(e.services) != 0
	e.Unlock()
	if bad {
		t.Fatal("failed to restore LAN scope")
	}
}
func TestLeastPrivilegeDocumentGrants(t *testing.T) {
	e := app(t, "授权测试")
	e.Lock()
	defer e.Unlock()
	const folder = "content://provider/tree/selected"
	const source = "content://provider/file/sent"
	const dest = "content://provider/tree/receiving"
	e.cfg.Shares["1"] = &Share{Path: folder}
	e.cfg.Shares["2"] = &Share{Path: folder}
	e.cfg.Config.Folder = folder
	e.cfg.Tasks["send"] = &Task{Send: true, Path: source, State: "paused"}
	e.cfg.Tasks["recv"] = &Task{Root: dest, State: "moving"}
	e.cfg.Tasks["pull"] = &Task{Send: true, Scope: "1", Path: "content://provider/tree/selected/doc/1", State: "moving"}
	g := e.documentGrants()
	if len(g) != 3 || g[folder] != 3 || g[source] != 1 || g[dest] != 3 {
		t.Fatal(g)
	}
	e.cfg.Config.Folder = "downloads"
	e.cfg.Tasks["send"].State = "done"
	e.cfg.Tasks["recv"].State = "cancelled"
	delete(e.cfg.Shares, "1")
	if g = e.documentGrants(); len(g) != 1 || g[folder] != 1 {
		t.Fatal(g)
	}
	delete(e.cfg.Shares, "2")
	if g = e.documentGrants(); len(g) != 0 {
		t.Fatal(g)
	}
}
func TestPerDevicePolicies(t *testing.T) {
	a, b := app(t, "a"), app(t, "b")
	pair(t, a, b, false)
	dir := t.TempDir()
	call(t, b, M{"Op": "share", "ID": a.id, "Path": dir, "Minutes": -1})
	src := fixture(t, 333)
	for comb := 0; comb < 8; comb++ {
		direct, read, auto := comb&1 != 0, comb&2 != 0, comb&4 != 0
		call(t, b, M{"Op": "device", "ID": a.id, "Direct": direct, "Read": read, "Auto": auto, "Note": "家里的电脑"})
		call(t, a, M{"Op": "drop", "ID": b.id})
		wait(t, b, func() bool { return noLink(b, a.id) })
		dialPair(t, a, b)
		if !direct {
			wait(t, b, func() bool { l := b.links[a.id]; return l != nil && l.State == "check" && !l.Local })
			call(t, b, M{"Op": "accept", "ID": a.id})
		}
		ready(t, a, b)
		call(t, a, M{"Op": "browse", "ID": b.id})
		wait(t, a, func() bool { return !a.links[b.id].loading })
		a.Lock()
		seen := len(a.links[b.id].list) > 0
		a.Unlock()
		if seen != read {
			t.Fatal("read", comb)
		}
		push(t, a, b, src)
		if !auto {
			id := transferID(t, b, "accept")
			taskAction(t, b, id, "accept")
		}
		want := comb + 1
		wait(t, b, func() bool {
			n := 0
			for _, v := range b.cfg.Tasks {
				if v.State == "done" {
					n++
				}
			}
			return n == want
		})
		wait(t, a, func() bool {
			n := 0
			for _, v := range a.cfg.Tasks {
				if v.State == "done" {
					n++
				}
			}
			return n == want
		})
	}
	call(t, b, M{"Op": "hide", "ID": a.id})
	b.Lock()
	d := *b.cfg.Peers[a.id]
	b.Unlock()
	if !d.Hidden || !d.Paired || !d.Direct || !d.Auto || !d.Read {
		t.Fatal("hide altered permissions")
	}
	call(t, b, M{"Op": "forget", "ID": a.id})
	b.Lock()
	forgot := b.cfg.Peers[a.id] == nil && b.links[a.id] == nil && len(b.cfg.Shares) == 0
	b.Unlock()
	if !forgot {
		t.Fatal("permissions were not revoked")
	}
}
func TestBackgroundAdmission(t *testing.T) {
	a, b := app(t, "a"), app(t, "b")
	pair(t, a, b, false)
	src := fixture(t, 8<<20)
	push(t, a, b, src)
	id := transferID(t, b, "accept")
	taskAction(t, b, id, "accept")
	call(t, b, M{"Op": "net", "Ready": true, "Foreground": false})
	transferID(t, b, "done")
	transferID(t, a, "done")
	wait(t, a, func() bool { return a.links[b.id] == nil })
	configure(t, b, func(c *Config) { c.Background = "standby" })
	b.Lock()
	active := b.canAccept() && b.listener != nil
	b.Unlock()
	if !active {
		t.Fatal("standby not listening")
	}
	configure(t, b, func(c *Config) { c.Background = "front" })
	b.Lock()
	active = b.canAccept() || b.listener != nil
	b.Unlock()
	if active {
		t.Fatal("still active after foreground-only")
	}
}
func TestShareExpires(t *testing.T) {
	a, b := app(t, "a"), app(t, "b")
	pair(t, a, b, false)
	call(t, a, M{"Op": "share", "ID": b.id, "Path": t.TempDir(), "Minutes": 1})
	a.Lock()
	for _, v := range a.cfg.Shares {
		v.Until = time.Now().Add(40 * time.Millisecond).UnixMilli()
	}
	a.Unlock()
	wait(t, a, func() bool { return len(a.cfg.Shares) == 0 })
}
