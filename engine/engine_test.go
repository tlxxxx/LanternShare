package lantern

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func app(t *testing.T, name string) *Engine {
	t.Helper()
	d := t.TempDir()
	e, err := New(filepath.Join(d, "state"), name, filepath.Join(d, "files"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}
func call(t *testing.T, e *Engine, m M) {
	t.Helper()
	var r M
	v := e.Call(pack(m))
	err := json.Unmarshal([]byte(v), &r)
	if err != nil || r["error"] != nil {
		t.Fatalf("op %v: %v", m["Op"], v)
	}
}
func wait(t *testing.T, e *Engine, f func() bool) {
	t.Helper()
	until := time.Now().Add(14 * time.Second)
	for time.Now().Before(until) {
		e.Lock()
		ok := f()
		e.Unlock()
		if ok {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	e.Lock()
	defer e.Unlock()
	var states []string
	for _, v := range e.cfg.Tasks {
		states = append(states, v.State+" "+v.Reason)
	}
	t.Fatalf("timeout at %s, status %s, tasks %v", e.cfg.Config.Name, e.notice, states)
}
func pair(t *testing.T, a, b *Engine, temp bool) {
	t.Helper()
	id := b.id
	if temp {
		call(t, b, M{"Op": "code"})
		b.Lock()
		id = b.code
		b.Unlock()
	}
	b.Lock()
	port := b.listener.Addr().(*net.TCPAddr).Port
	b.Unlock()
	call(t, a, M{"Op": "connect", "ID": id, "Address": fmt.Sprintf("127.0.0.1:%d", port)})
	wait(t, a, func() bool { return a.links[b.id] != nil && a.links[b.id].State == "check" })
	wait(t, b, func() bool { return b.links[a.id] != nil && b.links[a.id].State == "check" })
	a.Lock()
	check := a.links[b.id].Check
	a.Unlock()
	b.Lock()
	same := b.links[a.id].Check == check
	b.Unlock()
	if !same || len(check) != 6 {
		t.Fatal("verification mismatch")
	}
	call(t, a, M{"Op": "accept", "ID": b.id})
	call(t, b, M{"Op": "accept", "ID": a.id})
	wait(t, a, func() bool { return a.links[b.id] != nil && a.links[b.id].State == "ready" })
	wait(t, b, func() bool { return b.links[a.id] != nil && b.links[a.id].State == "ready" })
}
func TestPairAndTransfer(t *testing.T) {
	a, b := app(t, "我的电脑"), app(t, "我的手机")
	pair(t, a, b, false)
	files := t.TempDir()
	names := []string{"空文件.txt", "雨后 资料.bin", "large.bin"}
	data := [][]byte{{}, []byte("内容 ☀"), bytes.Repeat([]byte("ABCD"), (5<<20)+23)}
	for i, name := range names {
		src := filepath.Join(files, name)
		if err := os.WriteFile(src, data[i], 0600); err != nil {
			t.Fatal(err)
		}
		call(t, a, M{"Op": "push", "ID": b.id, "Paths": []string{src}})
		var id string
		wait(t, b, func() bool {
			for k, v := range b.cfg.Tasks {
				if v.Name == name && v.State == "accept" {
					id = k
					return true
				}
			}
			return false
		})
		if i == 1 {
			os.WriteFile(filepath.Join(b.cfg.Config.Folder, name), []byte("OLD"), 0600)
		}
		call(t, b, M{"Op": "task", "ID": id, "Action": "accept"})
		if i == 2 {
			wait(t, b, func() bool { return b.cfg.Tasks[id].Done > 0 })
			call(t, b, M{"Op": "task", "ID": id, "Action": "pause"})
			wait(t, a, func() bool { return a.cfg.Tasks[id].State == "paused" })
			call(t, b, M{"Op": "task", "ID": id, "Action": "resume"})
		}
		wait(t, a, func() bool { return a.cfg.Tasks[id].State == "done" })
		b.Lock()
		dest := b.cfg.Tasks[id].Path
		saved := b.cfg.Tasks[id].SavedName
		original := b.cfg.Tasks[id].Name
		b.Unlock()
		if saved != filepath.Base(dest) || original != name {
			t.Fatal("saved name or original name not retained")
		}
		written, err := os.ReadFile(dest)
		if err != nil || !bytes.Equal(data[i], written) {
			t.Fatal("mismatch", name, err)
		}
		if i == 1 && !strings.Contains(dest, "(1)") {
			t.Fatal("overwrote existing file")
		}
	}
}
func TestAccess(t *testing.T) {
	a, b := app(t, "甲"), app(t, "乙")
	pair(t, a, b, false)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "样本.txt"), []byte("资料"), 0600)
	call(t, b, M{"Op": "browse", "ID": a.id})
	wait(t, b, func() bool {
		return !b.links[a.id].loading && len(b.links[a.id].list) == 0 && b.links[a.id].Reason != ""
	})
	call(t, a, M{"Op": "share", "ID": b.id, "Path": dir, "Minutes": 0})
	wait(t, a, func() bool { return a.links[b.id].request })
	call(t, a, M{"Op": "read", "ID": b.id, "Action": "yes"})
	wait(t, b, func() bool { return len(b.links[a.id].list) == 1 })
	b.Lock()
	entry := b.links[a.id].list[0]
	b.Unlock()
	call(t, b, M{"Op": "browse", "ID": a.id, "Entry": entry.ID, "Name": entry.Name})
	wait(t, b, func() bool { return len(b.links[a.id].list) == 1 && !b.links[a.id].list[0].Dir })
	b.Lock()
	file := b.links[a.id].list[0]
	b.Unlock()
	call(t, b, M{"Op": "fetch", "ID": a.id, "Entry": file.ID})
	wait(t, b, func() bool {
		for _, v := range b.cfg.Tasks {
			if v.State == "done" {
				return true
			}
		}
		return false
	})
	call(t, a, M{"Op": "revoke", "ID": entry.ID})
	a.Lock()
	var id string
	for k := range a.cfg.Shares {
		id = k
	}
	a.Unlock()
	if id != "" {
		call(t, a, M{"Op": "revoke", "ID": id})
	}
	wait(t, b, func() bool { return len(b.links[a.id].list) == 0 })
	raw := b.Call(pack(M{"Op": "fetch", "ID": a.id, "Entry": file.ID}))
	if !strings.Contains(raw, "error") {
		t.Fatal(raw)
	}
}
func TestTemp(t *testing.T) {
	a, b := app(t, "a"), app(t, "b")
	pair(t, a, b, true)
	if b.code != "" || a.cfg.Peers[b.id].Paired || b.cfg.Peers[a.id].Paired {
		t.Fatal("temporary code promoted")
	}
	call(t, a, M{"Op": "share", "ID": b.id, "Path": t.TempDir(), "Minutes": 0})
	call(t, a, M{"Op": "drop", "ID": b.id})
	if len(a.cfg.Shares) > 0 {
		t.Fatal("session survived disconnect")
	}
}
func TestSafety(t *testing.T) {
	for _, s := range []string{"..", "NUL.txt", "D:\\a", "/tmp/file", "../secret", "dir/abc", "abc.", "ab\u202etxt"} {
		if safeName(s) {
			t.Fatal(s)
		}
	}
	a := app(t, "a")
	sig := a.signed(newLink("destination", token(), "lan"), "a=fingerprint:sha-256 ABC", false)
	if !sig.valid() {
		t.Fatal("valid signature rejected")
	}
	sig.SDP += " changed"
	if sig.valid() {
		t.Fatal("bad signature")
	}
}
