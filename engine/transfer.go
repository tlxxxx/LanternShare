package lantern

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"time"
)

// Resume permissions are persisted independently of translated status text.
// The other device can only request a continuation after its own pause or
// transport loss. Local stops require an action on this device.
type pauseKind string

const (
	pauseNetwork pauseKind = "network"
	pauseLocal   pauseKind = "local"
	pausePeer    pauseKind = "peer"
	pauseError   pauseKind = "error"
)

func terminal(t *Task) bool { return t.State == "done" || t.State == "cancelled" }
func resumable(t *Task) bool {
	return t.State == "paused" && t.Pause == pauseNetwork
}
func (e *Engine) recoverTasks(l *link) {
	if !e.direct(l) {
		return
	}
	for _, t := range e.cfg.Tasks {
		if t.Peer == l.ID && t.Send && resumable(t) && t.Session == "" {
			// A new link loses one-time read consent. Keep the network
			// checkpoint retryable until the reader obtains fresh approval.
			// resume still checks both the grant and consent on every retry.
			if t.Scope != "" && !e.canRead(l) && e.shareOK(l, e.cfg.Shares[t.Scope]) {
				continue
			}
			if err := e.resume(t, false); err != nil {
				t.Reason = err.Error()
				t.Pause = pauseError
				e.dirty = true
			}
		}
	}
}
func (e *Engine) newRun(t *Task, seq string) *runtimeTask {
	t.Pause = ""
	if old := e.runs[t.ID]; old != nil {
		e.dispose(t)
	}
	r := &runtimeTask{seq: seq, last: time.Now(), prev: t.Done, approved: t.approved}
	e.runs[t.ID] = r
	return r
}
func (e *Engine) dispose(t *Task) {
	if r := e.runs[t.ID]; r != nil {
		if r.cancel != nil {
			r.cancel()
		}
		if r.f != nil {
			r.f.Close()
		}
		delete(e.runs, t.ID)
	}
}
func (e *Engine) end(t *Task, state, reason string) {
	e.dispose(t)
	t.State = state
	t.Reason = reason
	if state == "cancelled" && !t.Send && validToken(t.Part) {
		os.Remove(e.partPath(t))
	}
	if state == "done" {
		name := t.Name
		if !t.Send && t.SavedName != "" {
			name = t.SavedName
		}
		e.info(name + " · 传输完成")
	}
	e.save()
}
func (e *Engine) pause(t *Task, note string, tell bool) {
	e.pauseAs(t, note, tell, pauseError)
}
func (e *Engine) pauseAs(t *Task, note string, tell bool, kind pauseKind) {
	if terminal(t) || t.State == "saving" {
		return
	}
	t.Pause = kind
	if tell {
		if r := e.runs[t.ID]; r != nil {
			e.send(e.links[t.Peer], msg{Op: "pause", ID: t.ID, Seq: r.seq})
		}
	}
	e.end(t, "paused", note)
}
func (e *Engine) cancelTask(t *Task) {
	if terminal(t) || t.State == "saving" {
		return
	}
	e.send(e.links[t.Peer], msg{Op: "cancel", ID: t.ID})
	e.end(t, "cancelled", "已取消")
}
func (e *Engine) chargeable() bool { return e.cell && e.cfg.Config.Mode == "wan" }
func (e *Engine) blocked(t *Task, r *runtimeTask) string {
	if !e.ready || e.cell && e.cfg.Config.Mode == "lan" {
		return "本地网络不可用"
	}
	if !e.chargeable() {
		return ""
	}
	c := e.cfg.Config
	if c.Mobile == "deny" {
		return "已禁用手机流量"
	}
	if c.LimitMB > 0 && (c.Up+c.Down >= c.LimitMB*1000000) {
		return "已达流量上限"
	}
	if c.Mobile == "ask" && !r.approved {
		return "需确认手机流量"
	}
	return ""
}
func (e *Engine) checkBytes(t *Task, r *runtimeTask, n int64) bool {
	if reason := e.blocked(t, r); reason != "" {
		e.meterPause(t, reason)
		return false
	}
	if e.chargeable() {
		c := &e.cfg.Config
		if c.LimitMB > 0 && c.Up+c.Down+n > c.LimitMB*1000000 {
			e.meterPause(t, "已达流量上限")
			return false
		}
	}
	return true
}
func (e *Engine) meterPause(t *Task, reason string) {
	e.pause(t, reason, true)
	if reason == "需确认手机流量" {
		t.State = "mobile"
		e.save()
	}
	e.info(reason)
}
func (e *Engine) remind(t *Task) {
	if c := e.cfg.Config; e.chargeable() && c.AlertMB > 0 && t.Size-t.Done >= c.AlertMB*1000000 {
		e.info("大文件正在使用手机流量 · " + t.Name)
	}
}
func (e *Engine) room() bool {
	n := 0
	for _, t := range e.cfg.Tasks {
		if !terminal(t) {
			n++
		}
	}
	if n >= 100 {
		return false
	}
	for len(e.cfg.Tasks) >= 500 {
		var oldest *Task
		for _, t := range e.cfg.Tasks {
			if terminal(t) && (oldest == nil || t.At < oldest.At) {
				oldest = t
			}
		}
		if oldest == nil {
			break
		}
		delete(e.cfg.Tasks, oldest.ID)
	}
	return true
}
func (e *Engine) offer(l *link, f item, ticket string) error {
	if !e.room() {
		return fail("未完成的任务过多，请先清理")
	}
	if !safeName(f.Name) || f.Dir || f.Size < 0 {
		return fail("无效文件")
	}
	t := &Task{ID: token(), Peer: l.ID, Name: f.Name, Size: f.Size, Root: f.Root, Path: f.Path, Scope: f.Scope, Send: true, Pull: ticket != "", Token: ticket, Version: f.Version, At: clock(), State: "paused"}
	t.RootStamp = f.Stamp
	if l.Temporary {
		t.Session = l.Key
	}
	e.cfg.Tasks[t.ID] = t
	err := e.resume(t, false)
	if err != nil {
		t.Reason = err.Error()
		e.save()
	}
	return err
}
func (e *Engine) receivedOffer(l *link, m msg) {
	if !validToken(m.ID) || !validToken(m.Seq) || !safeName(m.Name) || len(m.Version) > 160 || m.Size < 0 || m.Size > 1<<53 {
		return
	}
	t := e.cfg.Tasks[m.ID]
	if t != nil {
		if t.Send || t.Peer != l.ID || t.Name != m.Name || t.Size != m.Size || t.Version != m.Version || (l.Temporary || t.Session != "") && t.Session != l.Key {
			e.send(l, msg{Op: "unavailable", ID: m.ID})
			return
		}
		if t.State == "done" {
			e.send(l, msg{Op: "complete", ID: m.ID, Seq: m.Seq, Hash: t.Hash})
			return
		}
		if t.State == "cancelled" {
			e.send(l, msg{Op: "cancel", ID: t.ID})
			return
		}
		if t.State == "saving" || t.State == "moving" || t.State == "checking" {
			return
		}
		if t.State == "paused" && t.Pause == pauseLocal {
			e.send(l, msg{Op: "pause", ID: m.ID, Seq: m.Seq})
			return
		}
	} else {
		if !e.room() {
			e.send(l, msg{Op: "cancel", ID: m.ID})
			return
		}
		v, ok := l.wanted[m.Token]
		pull := ok && v.Name == m.Name && v.Size == m.Size
		if m.Token != "" && !pull {
			e.send(l, msg{Op: "cancel", ID: m.ID})
			return
		}
		if pull {
			delete(l.wanted, m.Token)
		}
		t = &Task{ID: m.ID, Name: m.Name, Peer: l.ID, Root: e.cfg.Config.Folder, Size: m.Size, Version: m.Version, Pull: pull, At: clock()}
		if l.Temporary {
			t.Session = l.Key
		}
		e.cfg.Tasks[t.ID] = t
	}
	r := e.newRun(t, m.Seq)
	if !t.Consent && !t.Pull && !(e.direct(l) && e.cfg.Peers[l.ID].Auto) {
		t.State = "accept"
		t.Reason = "等待你确认收件"
		e.info(e.display(l.ID) + " 发来文件，等待确认")
		e.save()
		return
	}
	t.Consent = true
	e.startReceive(t, l, r)
}
func (e *Engine) resume(t *Task, approve bool) error {
	if terminal(t) || activeTask(t) {
		return fail("当前任务不能恢复")
	}
	l := e.links[t.Peer]
	if l == nil || l.State != "ready" {
		return fail("请先重新连接对方设备")
	}
	if (l.Temporary || t.Session != "") && t.Session != l.Key {
		return fail("临时连接已过期，请重新发送")
	}
	if t.Send && t.Scope != "" && (!e.canRead(l) || !e.shareOK(l, e.cfg.Shares[t.Scope])) {
		return fail("文件夹授权已失效，需重新授权")
	}
	if approve && e.chargeable() && t.State == "mobile" {
		t.approved = true
	}
	if !t.Send {
		if r := e.runs[t.ID]; r != nil && t.State == "accept" {
			t.Consent = true
			t.Root = e.cfg.Config.Folder
			e.startReceive(t, l, r)
			return nil
		}
		r := e.newRun(t, token())
		if !e.checkBytes(t, r, 0) {
			return nil
		}
		t.State = "waiting"
		t.Reason = "等待对方恢复"
		if !e.send(l, msg{Op: "resume", ID: t.ID}) {
			e.pauseAs(t, "连接已中断", false, pauseNetwork)
		}
		return nil
	}
	r := e.newRun(t, token())
	if !e.checkBytes(t, r, 0) {
		return nil
	}
	e.remind(t)
	t.State = "waiting"
	t.Reason = "等待接收"
	e.save()
	if !e.send(l, msg{Op: "offer", ID: t.ID, Seq: r.seq, Name: t.Name, Size: t.Size, Version: t.Version, Token: t.Token}) {
		e.pauseAs(t, "连接已中断", false, pauseNetwork)
	}
	return nil
}
func (e *Engine) startReceive(t *Task, l *link, r *runtimeTask) {
	if !e.checkBytes(t, r, 0) {
		return
	}
	if !directPath(l) {
		e.pause(t, "无法确认直连路径", true)
		return
	}
	f, err := e.partial(t)
	if err != nil {
		e.pause(t, "无法写入临时文件，请检查磁盘空间", true)
		return
	}
	r.f = f
	t.Metered = e.chargeable()
	r.off = t.Done
	r.ack = t.Done
	r.last = time.Now()
	t.State = "moving"
	t.Reason = ""
	e.remind(t)
	e.save()
	if !e.send(l, msg{Op: "ready", ID: t.ID, Seq: r.seq, Offset: t.Done}) {
		e.pauseAs(t, "连接已中断", false, pauseNetwork)
	}
}
func (e *Engine) startSend(l *link, t *Task, r *runtimeTask, off int64) {
	if !directPath(l) {
		e.pause(t, "无法确认直连路径", true)
		return
	}
	ctx, cancel := context.WithCancel(e.mainctx)
	r.cancel = cancel
	r.ack = off
	r.off = off
	r.prev = off
	r.last = time.Now()
	t.Done = off
	t.State = "moving"
	t.Reason = ""
	value := *t
	go func() {
		f, err := e.openSource(&value)
		if err != nil {
			e.transferError(t, r, "文件不可读或内容已变化，请重新发送")
			return
		}
		defer f.Close()
		hash := sha256.New()
		if off > 0 {
			// Re-hash the local prefix even for sequential Android document streams.
			// Only the missing suffix will be transmitted.
			if !e.hashN(ctx, t, r, hash, f, off) {
				return
			}
		}
		b := make([]byte, chunk+56)
		copy(b, r.seq)
		copy(b[24:], value.ID)
		for pos := off; pos < value.Size; {
			count := min(int64(chunk), value.Size-pos)
			packet := b[:56+count]
			binary.BigEndian.PutUint64(packet[48:56], uint64(pos))
			if _, err := io.ReadFull(f, packet[56:]); err != nil {
				e.transferError(t, r, "读取失败，请检查源文件")
				return
			}
			hash.Write(packet[56:])
			for {
				if ctx.Err() != nil {
					return
				}
				e.Lock()
				if e.runs[t.ID] != r || e.links[t.Peer] != l {
					e.Unlock()
					return
				}
				if r.off-r.ack >= blockWindow || l.dc.BufferedAmount() >= blockWindow {
					e.Unlock()
					time.Sleep(4 * time.Millisecond)
					continue
				}
				if t.Scope != "" && (!e.canRead(l) || !e.shareOK(l, e.cfg.Shares[t.Scope])) {
					e.pause(t, "授权已失效", true)
					e.Unlock()
					return
				}
				if !e.checkBytes(t, r, count) {
					e.Unlock()
					return
				}
				if err := l.dc.Send(packet); err != nil {
					e.pauseAs(t, "直连已中断", false, pauseNetwork)
					e.Unlock()
					return
				}
				r.off += count
				r.last = time.Now()
				if e.chargeable() {
					e.cfg.Config.Up += count
					e.dirty = true
				}
				e.Unlock()
				break
			}
			pos += count
		}
		e.Lock()
		defer e.Unlock()
		if e.runs[t.ID] != r {
			return
		}
		t.Hash = hex.EncodeToString(hash.Sum(nil))
		t.State = "checking"
		t.Reason = "等待对方校验"
		if !e.send(l, msg{Op: "finish", ID: t.ID, Seq: r.seq, Hash: t.Hash}) {
			e.pauseAs(t, "直连已中断", false, pauseNetwork)
		}
	}()
}
func (e *Engine) transferError(t *Task, r *runtimeTask, why string) {
	e.Lock()
	defer e.Unlock()
	if e.runs[t.ID] == r {
		e.pause(t, why, true)
	}
}
func (e *Engine) hashN(ctx context.Context, t *Task, r *runtimeTask, w io.Writer, f *os.File, n int64) bool {
	buf := make([]byte, 256<<10)
	for n > 0 {
		if ctx.Err() != nil {
			return false
		}
		size := min(int64(len(buf)), n)
		if _, err := io.ReadFull(f, buf[:size]); err != nil {
			e.transferError(t, r, "文件读取失败，无法校验")
			return false
		}
		w.Write(buf[:size])
		n -= size
		if n%(8<<20) < int64(len(buf)) {
			e.Lock()
			r.last = time.Now()
			e.Unlock()
		}
	}
	return true
}
func (e *Engine) writePacket(l *link, b []byte) {
	if len(b) <= 56 || len(b) > chunk+56 {
		return
	}
	id := string(b[24:48])
	t := e.cfg.Tasks[id]
	r := e.runs[id]
	if t == nil || t.Send || t.Peer != l.ID || t.State != "moving" || r == nil || r.f == nil || r.seq != string(b[:24]) {
		return
	}
	size := int64(len(b) - 56)
	if int64(binary.BigEndian.Uint64(b[48:56])) != r.off || r.off+size > t.Size {
		e.pause(t, "分块顺序不一致，请重试", true)
		return
	}
	if !e.checkBytes(t, r, size) {
		return
	}
	if e.chargeable() {
		e.cfg.Config.Down += size
	}
	if _, err := r.f.Write(b[56:]); err != nil {
		e.pause(t, "无法保存，请检查存储空间", true)
		return
	}
	r.off += size
	r.last = time.Now()
	if r.off-r.ack >= 512<<10 || r.off == t.Size {
		if r.f.Sync() != nil {
			e.pause(t, "无法写入磁盘", true)
			return
		}
		t.Done = r.off
		r.ack = r.off
		e.dirty = true
		e.send(l, msg{Op: "ack", ID: id, Seq: r.seq, Offset: r.off})
	}
}
func (e *Engine) verify(t *Task, l *link, r *runtimeTask, want string) {
	if r.f == nil {
		return
	}
	if err := r.f.Sync(); err != nil {
		e.pause(t, "文件写入失败", true)
		return
	}
	r.f.Close()
	r.f = nil
	path := e.partPath(t)
	ctx, cancel := context.WithCancel(e.mainctx)
	r.cancel = cancel
	t.State = "checking"
	t.Reason = "正在校验完整性"
	copyTask := *t
	go func() {
		f, err := os.Open(path)
		if err != nil {
			e.transferError(t, r, "临时文件无法打开")
			return
		}
		h := sha256.New()
		ok := e.hashN(ctx, t, r, h, f, copyTask.Size)
		f.Close()
		if !ok {
			return
		}
		sum := hex.EncodeToString(h.Sum(nil))
		e.Lock()
		if e.runs[t.ID] != r {
			e.Unlock()
			return
		}
		if sum != want {
			t.Done = 0
			os.Remove(path)
			e.pause(t, "完整性校验失败，需要重新传输", true)
			e.Unlock()
			return
		}
		t.State = "saving"
		t.Reason = "正在保存"
		e.Unlock()
		result, err := e.commit(&copyTask)
		var savedName string
		if err == nil {
			savedName = e.savedFilename(result, copyTask.Name)
		}
		e.Lock()
		defer e.Unlock()
		if e.closed || e.runs[t.ID] != r {
			return
		}
		if err != nil {
			t.State = "checking"
			e.pause(t, "保存失败，请检查目标目录和空间", true)
			return
		}
		t.Path = result
		t.SavedName = savedName
		t.Hash = sum
		t.Done = t.Size
		e.send(l, msg{Op: "complete", ID: t.ID, Seq: r.seq, Hash: sum})
		e.end(t, "done", "校验通过")
	}()
}
