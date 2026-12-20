package lantern

import (
	"testing"
	"time"
)

func TestIdleLinkProbe(t *testing.T) {
	a, b := app(t, "甲"), app(t, "乙")
	pair(t, a, b, false)
	wait(t, a, func() bool { return !a.links[b.id].lastHeard.IsZero() })
	wait(t, b, func() bool { return !b.links[a.id].lastHeard.IsZero() })
	a.Lock()
	l := a.links[b.id]
	now := time.Now()
	l.lastHeard = now.Add(-time.Hour)
	a.checkLink(l, now)
	sent := l.probeSent == now && a.links[b.id] == l
	a.Unlock()
	if !sent {
		t.Fatal("idle link did not get a response interval")
	}
	wait(t, a, func() bool { return a.links[b.id] == l && l.probeSent.IsZero() })
	a.Lock()
	defer a.Unlock()
	if l.allowed || l.request || len(l.entries) != 0 || len(a.cfg.Shares) != 0 {
		t.Fatal("probe changed sharing permission")
	}
}

func TestLinkTimeoutPreservesProgress(t *testing.T) {
	a, b := app(t, "发起方"), app(t, "应答方")
	pair(t, a, b, false)
	wait(t, a, func() bool { return !a.links[b.id].lastHeard.IsZero() })
	call(t, a, M{"Op": "share", "ID": b.id, "Path": t.TempDir(), "Minutes": 0})
	a.Lock()
	defer a.Unlock()
	l := a.links[b.id]
	task := &Task{ID: token(), Peer: b.id, Size: 2 << 20, Done: 1 << 20, State: "moving", Send: true}
	a.cfg.Tasks[task.ID] = task
	now := time.Now()
	// Simulate a silent application with a still-open transport.
	l.lastHeard = now.Add(-probeIdle - probeTimeout)
	l.probeSent = now.Add(-probeTimeout)
	a.checkLink(l, now.Add(-time.Millisecond))
	if a.links[b.id] == nil {
		t.Fatal("link closed before timeout")
	}
	a.checkLink(l, now)
	if a.links[b.id] != nil || !resumable(task) || task.Done != 1<<20 || a.retries[b.id] == nil {
		t.Fatal("stale connection or lost checkpoint")
	}
	if len(a.cfg.Shares) != 0 {
		t.Fatal("one-session grant survived timeout")
	}
}

func TestLegacyLinkDoesNotRequireProbes(t *testing.T) {
	e := app(t, "兼容性")
	e.Lock()
	defer e.Unlock()
	l := newLink("legacy", token(), "lan")
	l.State = "ready"
	e.links[l.ID] = l
	for i := 1; i <= 3; i++ {
		e.checkLink(l, time.Now().Add(time.Duration(i)*time.Hour))
	}
	if e.links[l.ID] != l || !l.probeSent.IsZero() {
		t.Fatal("legacy peer was required to respond")
	}
}
