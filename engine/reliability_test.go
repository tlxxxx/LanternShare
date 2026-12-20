package lantern

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShareBoundaries(t *testing.T) {
	e := app(t, "资料提供方")
	parent := t.TempDir()
	tree := filepath.Join(parent, "shared")
	if err := os.Mkdir(tree, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(tree, "inside.txt")
	outside := filepath.Join(parent, "outside.txt")
	for _, v := range []string{file, outside, filepath.Join(tree, "pointer.lnk"), filepath.Join(tree, "other.url")} {
		if err := os.WriteFile(v, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(outside, filepath.Join(tree, "hardlink.txt")); err != nil {
		t.Fatal(err)
	}
	root, stamp, err := openSharedRoot(tree, "")
	if err != nil {
		t.Fatal(err)
	}
	root.Close()
	entries, err := e.children(tree, ".", stamp)
	if err != nil || len(entries) != 1 || entries[0].Name != "inside.txt" {
		t.Fatalf("unsafe listing: %+v %v", entries, err)
	}
	if _, err = e.children(tree, "..", stamp); err == nil {
		t.Fatal("parent can be listed")
	}
	original := entries[0]
	task := &Task{Root: tree, Path: original.Path, RootStamp: stamp, Scope: token(), Version: original.Version}
	source, err := e.openSource(task)
	if err != nil {
		t.Fatal(err)
	}
	source.Close()
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("newdata"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(file, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if handle, err := e.openSource(task); err == nil {
		handle.Close()
		t.Fatal("replacement with same length and timestamp opened")
	}
	if err = os.Rename(tree, tree+"-old"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(tree, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = e.children(tree, ".", stamp); err == nil {
		t.Fatal("replacement tree inherited grant")
	}
}
func TestWindowsJunction(t *testing.T) {
	path := os.Getenv("LANTERN_JUNCTION_TEST")
	if path == "" {
		t.Skip("provide test fixture with shared/junction, shared/public.txt")
	}
	e := app(t, "目录隔离")
	root, stamp, err := openSharedRoot(path, "")
	if err != nil {
		t.Fatal(err)
	}
	root.Close()
	entries, err := e.children(path, ".", stamp)
	if err != nil || len(entries) != 1 || entries[0].Name != "public.txt" {
		t.Fatal(entries, err)
	}
	if _, err = e.children(path, "junction", stamp); err == nil {
		t.Fatal("junction followed")
	}
	if r, _, err := openSharedRoot(filepath.Join(path, "junction"), ""); err == nil {
		r.Close()
		t.Fatal("junction can be granted as root")
	}
}
func TestThirdDeviceCannotInheritShare(t *testing.T) {
	a, b, c := app(t, "授权设备"), app(t, "同名手机"), app(t, "同名手机")
	pair(t, a, b, false)
	pair(t, a, c, false)
	call(t, a, M{"Op": "device", "ID": b.id, "Read": true, "Auto": true, "Direct": true})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "指定资料.txt"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	call(t, a, M{"Op": "share", "ID": b.id, "Path": dir, "Minutes": -1})
	call(t, b, M{"Op": "browse", "ID": a.id})
	wait(t, b, func() bool { return len(b.links[a.id].list) == 1 })
	b.Lock()
	entry := b.links[a.id].list[0]
	b.Unlock()
	call(t, c, M{"Op": "browse", "ID": a.id, "Entry": entry.ID})
	wait(t, c, func() bool { return !c.links[a.id].loading })
	c.Lock()
	leak := len(c.links[a.id].list) != 0
	c.Unlock()
	if leak {
		t.Fatal("other device can list folder")
	}
	a.Lock()
	d := *a.cfg.Peers[c.id]
	a.Unlock()
	if d.Auto || d.Direct || d.Read {
		t.Fatal("same name inherited flags")
	}
	call(t, b, M{"Op": "browse", "ID": a.id, "Entry": entry.ID, "Name": entry.Name})
	wait(t, b, func() bool { return len(b.links[a.id].list) == 1 && !b.links[a.id].list[0].Dir })
	b.Lock()
	file := b.links[a.id].list[0]
	b.Unlock()
	if !strings.Contains(c.Call(pack(M{"Op": "fetch", "ID": a.id, "Entry": file.ID})), "error") {
		t.Fatal("unlisted entry accepted")
	}
}
func TestCommittedProgressAfterRestart(t *testing.T) {
	e := app(t, "设备名")
	configure(t, e, func(c *Config) { c.Name = "固定名称" })
	dir := t.TempDir()
	b := app(t, "另一台设备")
	pair(t, e, b, false)
	call(t, e, M{"Op": "device", "ID": b.id, "Note": "仅本地备注", "Read": true, "Direct": true})
	call(t, e, M{"Op": "share", "ID": b.id, "Path": dir, "Minutes": -1})
	call(t, e, M{"Op": "share", "ID": b.id, "Path": t.TempDir(), "Minutes": 0})
	call(t, e, M{"Op": "drop", "ID": b.id})
	e.Lock()
	task := &Task{Peer: b.id, ID: token(), Name: "sample.bin", Part: token(), Size: 5 << 20, State: "moving", Metered: true, Done: 512 << 10}
	e.cfg.Tasks[task.ID] = task
	e.cfg.Config.Down = task.Done
	e.save()
	e.Unlock()
	path := e.partPath(task)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, (3<<20)+205), 0600); err != nil {
		t.Fatal(err)
	}
	e.Close()
	reopened, err := New(e.dir, "不同的系统名称", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reopened.Lock()
	defer reopened.Unlock()
	d := reopened.cfg.Peers[b.id]
	if e.id != reopened.id || reopened.cfg.Config.Name != "固定名称" || d == nil || d.Note != "仅本地备注" || !d.Read || !d.Direct || len(reopened.cfg.Shares) != 1 {
		t.Fatal("identity, alias or grant changed")
	}
	got := reopened.cfg.Tasks[task.ID]
	if !resumable(got) || got.Done != 3<<20 || reopened.cfg.Config.Down != 3<<20 {
		t.Fatal("lost committed checkpoint", got)
	}
}
func TestIntegrityFailure(t *testing.T) {
	e := app(t, "接收")
	e.Lock()
	tsk := &Task{Peer: "fixture", ID: token(), Part: token(), Name: "test.bin", Size: 5, Root: e.cfg.Config.Folder, State: "moving"}
	e.cfg.Tasks[tsk.ID] = tsk
	f, err := e.partial(tsk)
	if err != nil {
		e.Unlock()
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("12345")); err != nil {
		e.Unlock()
		t.Fatal(err)
	}
	r := e.newRun(tsk, token())
	r.f = f
	r.off = 5
	e.verify(tsk, newLink("fixture", token(), "lan"), r, strings.Repeat("0", 64))
	e.Unlock()
	wait(t, e, func() bool { return tsk.State == "paused" })
	if _, err = os.Stat(filepath.Join(tsk.Root, tsk.Name)); !os.IsNotExist(err) {
		t.Fatal("bad file was published")
	}
	if _, err = os.Stat(e.partPath(tsk)); !os.IsNotExist(err) {
		t.Fatal("bad partial was retained")
	}
}
func TestCrossVolumeNoReplace(t *testing.T) {
	volume := os.Getenv("LANTERN_TEST_VOLUME")
	if volume == "" {
		t.Skip("set LANTERN_TEST_VOLUME to a disposable directory on a second volume")
	}
	temp, err := os.MkdirTemp(volume, "lantern-vol-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(temp) })
	e := app(t, "跨盘测试")
	if filepath.VolumeName(e.dir) == filepath.VolumeName(temp) {
		t.Fatal("need different volumes")
	}
	input := []byte("example data")
	task := &Task{Name: "示例.txt", Size: int64(len(input)), Part: token(), Root: temp}
	occupied := filepath.Join(temp, task.Name)
	if err = os.WriteFile(occupied, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(occupied) })
	for _, size := range []int64{100, int64(len(input))} {
		f, err := e.partial(task)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(input); err != nil {
			t.Fatal(err)
		}
		f.Close()
		task.Size = size
		name, err := e.commit(task)
		if size == 100 {
			if err == nil {
				t.Fatal("published a short file")
			}
			list, _ := os.ReadDir(temp)
			if len(list) != 1 {
				t.Fatal("copy failure leaked file")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(name)
		a, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(a, input) {
			t.Fatal("content mismatch")
		}
		old, err := os.ReadFile(occupied)
		if err != nil || string(old) != "old" {
			t.Fatal("overwritten")
		}
	}
}
func TestInterruptedTransferReconnect(t *testing.T) {
	a, b := app(t, "甲"), app(t, "乙")
	pair(t, a, b, false)
	call(t, b, M{"Op": "device", "ID": a.id, "Direct": true, "Auto": true})
	src := fixture(t, 24<<20)
	push(t, a, b, src)
	id := transferID(t, b, "moving")
	wait(t, b, func() bool { return b.cfg.Tasks[id].Done > 512<<10 })
	a.Lock()
	a.drop(b.id, "网络变化，进度已保留")
	a.Unlock()
	wait(t, b, func() bool { return noLink(b, a.id) })
	b.Lock()
	checkpoint := b.cfg.Tasks[id].Done
	b.Unlock()
	if checkpoint < 512<<10 {
		t.Fatal("checkpoint lost")
	}
	dialPair(t, a, b)
	ready(t, a, b)
	transferID(t, b, "done")
	transferID(t, a, "done")
	b.Lock()
	name := b.cfg.Tasks[id].Path
	n := len(b.cfg.Tasks)
	b.Unlock()
	if n != 1 || checksum(t, src) != checksum(t, name) {
		t.Fatal("duplicate or corrupt after reconnect")
	}
}
func TestDeclinedAndCancelled(t *testing.T) {
	a, b := app(t, "甲"), app(t, "乙")
	pair(t, a, b, false)
	src := fixture(t, 16<<20)
	push(t, a, b, src)
	first := transferID(t, b, "accept")
	taskAction(t, b, first, "cancel")
	wait(t, a, func() bool { return a.cfg.Tasks[first].State == "cancelled" })
	push(t, a, b, src)
	id := transferID(t, b, "accept")
	taskAction(t, b, id, "accept")
	wait(t, b, func() bool { return b.cfg.Tasks[id].Done > 0 })
	b.Lock()
	partial := b.partPath(b.cfg.Tasks[id])
	b.Unlock()
	taskAction(t, b, id, "cancel")
	wait(t, a, func() bool { return a.cfg.Tasks[id].State == "cancelled" })
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatal("cancelled partial was not cleaned")
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal("source removed")
	}
}
func TestManualPauseRestored(t *testing.T) {
	a, b := app(t, "电脑"), app(t, "手机")
	pair(t, a, b, false)
	src := fixture(t, 8<<20)
	push(t, a, b, src)
	id := transferID(t, b, "accept")
	taskAction(t, b, id, "accept")
	taskAction(t, b, id, "pause")
	wait(t, a, func() bool { return a.cfg.Tasks[id].State == "paused" })
	taskAction(t, a, id, "resume")
	wait(t, a, func() bool { return a.cfg.Tasks[id].State == "paused" })
	b.Lock()
	ts := *b.cfg.Tasks[id]
	b.Unlock()
	if ts.State != "paused" || ts.Reason != "手动暂停" {
		t.Fatal("local pause bypassed")
	}
	taskAction(t, b, id, "resume")
	transferID(t, b, "done")
}
func TestExpiredCode(t *testing.T) {
	a, b := app(t, "a"), app(t, "b")
	call(t, b, M{"Op": "code"})
	b.Lock()
	old := b.code
	b.expires = time.Now().Add(-time.Second)
	// Deliver a signed invitation directly while the expired route still
	// exists, and then once more after the timer has removed it.
	out := newLink(old, token(), "lan")
	out.Temporary = true
	s := a.signed(out, "a=fingerprint:sha-256 00\r\n", false)
	b.incoming("lan", s, func(signal) {})
	_, seen := b.seen[s.Key]
	b.Unlock()
	if !s.valid() || seen {
		t.Fatal("expired invitation reached negotiation")
	}
	wait(t, b, func() bool { return b.code == "" })
	b.Lock()
	defer b.Unlock()
	b.incoming("lan", s, func(signal) {})
	if _, ok := b.seen[s.Key]; ok || b.links[a.id] != nil {
		t.Fatal("cleared code accepted")
	}
}

func TestDisconnectRequiresLocalResume(t *testing.T) {
	a, b := app(t, "发送端"), app(t, "接收端")
	pair(t, a, b, false)
	call(t, b, M{"Op": "device", "ID": a.id, "Direct": true})
	src := fixture(t, 700000)
	push(t, a, b, src)
	id := transferID(t, b, "accept")
	call(t, a, M{"Op": "drop", "ID": b.id})
	wait(t, b, func() bool { return b.links[a.id] == nil })
	dir, oldID := a.dir, a.id
	a.Close()
	reopened, err := New(dir, "设备重启", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.id != oldID {
		t.Fatal("identity not retained")
	}
	dialPair(t, reopened, b)
	ready(t, reopened, b)
	taskAction(t, b, id, "resume")
	wait(t, b, func() bool { return b.cfg.Tasks[id].State == "paused" })
	reopened.Lock()
	ts := *reopened.cfg.Tasks[id]
	reopened.Unlock()
	if ts.Pause != pauseLocal || ts.State != "paused" || ts.Done != 0 {
		t.Fatal("manual disconnect bypassed")
	}
	taskAction(t, reopened, id, "resume")
	transferID(t, b, "accept")
	taskAction(t, b, id, "accept")
	transferID(t, b, "done")
	transferID(t, reopened, "done")
}

func TestCancelScheduledReconnect(t *testing.T) {
	a, b := app(t, "电脑"), app(t, "手机")
	pair(t, a, b, false)
	push(t, a, b, fixture(t, 1000))
	id := transferID(t, b, "accept")
	a.Lock()
	a.drop(b.id, "连接中断")
	a.retry(b.id)
	pending := a.retries[b.id] != nil
	a.Unlock()
	if !pending {
		t.Fatal("interruption did not schedule reconnect")
	}
	call(t, a, M{"Op": "drop", "ID": b.id})
	a.Lock()
	defer a.Unlock()
	a.tryReconnect(time.Now().Add(time.Minute))
	if a.links[b.id] != nil || a.retries[b.id] != nil || resumable(a.cfg.Tasks[id]) {
		t.Fatal("manual stop did not cancel retry")
	}
}

func TestSignedDirectOnly(t *testing.T) {
	a, b := app(t, "甲"), app(t, "乙")
	l := newLink(b.id, token(), "public")
	fp := "a=fingerprint:sha-256 00\r\n"
	if !a.signed(l, fp, false).valid() {
		t.Fatal("fixture invalid")
	}
	for _, extra := range []string{"a=candidate:1 1 UDP 2 192.0.2.1 10101 typ relay\r\n", "m=audio 9 UDP/DTLS/SCTP\r\n", "m=video 9 UDP/DTLS/SCTP\r\n", fp} {
		if a.signed(l, fp+extra, false).valid() {
			t.Fatal("non-direct or ambiguous description admitted")
		}
	}
	s := a.signed(l, fp, false)
	s.Name = "不同名称"
	if s.valid() {
		t.Fatal("modified invitation admitted")
	}
	if wanIP(net.ParseIP("127.0.0.1")) || wanIP(net.ParseIP("::1")) || wanIP(net.ParseIP("ff02::1")) || lanIP(net.ParseIP("192.0.2.1")) {
		t.Fatal("unexpected remote address admitted")
	}
}
