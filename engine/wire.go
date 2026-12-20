package lantern

import (
	"encoding/json"
	"github.com/pion/webrtc/v4"
	"sort"
	"strings"
	"time"
)

type msg struct {
	Op, ID, Seq, Name, Token, Version, Hash string
	Size, Offset                            int64
	List                                    []Entry
	More                                    bool
}

func (e *Engine) send(l *link, m msg) bool {
	if l == nil || l.dc == nil || l.dc.ReadyState() != webrtc.DataChannelStateOpen {
		return false
	}
	data := pack(m)
	if len(data) > maxMessage || l.dc.BufferedAmount() > blockWindow*4 {
		return false
	}
	return l.dc.SendText(data) == nil
}
func (e *Engine) receive(l *link, p webrtc.DataChannelMessage) {
	if len(p.Data) > maxMessage {
		return
	}
	if !l.lastHeard.IsZero() {
		l.lastHeard = time.Now()
		l.probeSent = time.Time{}
	}
	if !p.IsString {
		if l.State == "ready" {
			e.writePacket(l, p.Data)
		}
		return
	}
	var m msg
	if json.Unmarshal(p.Data, &m) != nil {
		return
	}
	if m.Op == "leave" {
		delete(e.retries, l.ID)
		e.dropAs(l.ID, "对方已断开连接", pausePeer)
		return
	}
	if m.Op == "allow" {
		if l.State == "check" && !l.Remote {
			l.Remote = true
			if l.Local {
				e.finishPair(l)
			}
		}
		return
	}
	if l.State != "ready" {
		return
	}
	if m.Op == "ping" || m.Op == "pong" {
		l.lastHeard = time.Now()
		if m.Op == "ping" {
			e.send(l, msg{Op: "pong"})
		}
		return
	}
	if !e.canAccept() {
		switch m.Op {
		case "list", "get":
			e.send(l, msg{Op: "locked", Name: "对方已暂停后台共享"})
			return
		case "offer", "resume":
			if validToken(m.ID) && len(m.Seq) <= 24 {
				e.send(l, msg{Op: "busy", ID: m.ID, Seq: m.Seq})
			}
			return
		}
	}
	switch m.Op {
	case "stopList":
		l.request = false
		l.entries = map[string]item{}
	case "list":
		if e.canAccept() && validToken(m.ID) {
			e.listFiles(l, m)
		}
	case "get":
		if !e.canAccept() || !validToken(m.ID) {
			return
		}
		f, ok := l.entries[m.Token]
		if !ok || f.Dir || !e.canRead(l) || !e.shareOK(l, e.cfg.Shares[f.Scope]) {
			e.send(l, msg{Op: "locked", Name: "访问已失效，请重新授权"})
			return
		}
		if err := e.offer(l, f, m.ID); err != nil {
			e.send(l, msg{Op: "locked", Name: "来源暂不可用，请刷新"})
		}
	case "files":
		if m.ID != l.listID || !l.loading {
			return
		}
		if len(l.list)+len(m.List) > 2000 {
			l.loading = false
			l.Reason = "目录中条目过多，请对方改为共享子目录"
			l.list = nil
			return
		}
		for _, entry := range m.List {
			if !validToken(entry.ID) || entry.Size < 0 || !safeName(entry.Name) {
				continue
			}
			l.list = append(l.list, entry)
		}
		if !m.More {
			l.loading = false
			l.Reason = clean(m.Name, 120)
		}
	case "locked":
		l.loading = false
		l.list = nil
		l.nav = nil
		l.wanted = map[string]Entry{}
		l.Reason = clean(m.Name, 120)
	case "changed":
		if l.browsing {
			l.list = nil
			l.nav = nil
			l.loading = true
			l.listID = token()
			e.send(l, msg{Op: "list", ID: l.listID})
		}
	case "offer":
		if e.canAccept() {
			e.receivedOffer(l, m)
		}
	default:
		if !validToken(m.ID) {
			return
		}
		t := e.cfg.Tasks[m.ID]
		if t != nil && (t.Peer != l.ID || (l.Temporary || t.Session != "") && t.Session != l.Key) {
			return
		}
		if m.Op == "resume" {
			if t == nil || !t.Send || t.State != "paused" || (t.Pause != pausePeer && t.Pause != pauseNetwork) {
				e.send(l, msg{Op: "unavailable", ID: m.ID})
			} else if t.Scope != "" && !e.canRead(l) && e.shareOK(l, e.cfg.Shares[t.Scope]) {
				e.send(l, msg{Op: "unavailable", ID: m.ID, Name: "read"})
			} else if err := e.resume(t, false); err != nil || t.State != "waiting" {
				e.send(l, msg{Op: "unavailable", ID: t.ID})
			}
			return
		}
		if t == nil || terminal(t) {
			return
		}
		r := e.runs[m.ID]
		if m.Op == "busy" && t.State == "waiting" && r != nil && (!t.Send || r.seq == m.Seq) {
			e.pause(t, "对方已暂停后台接收，请对方打开灯传", false)
			return
		}
		if m.Op == "unavailable" && t.State == "waiting" {
			reason := "对方需要重新确认，或源文件不可用"
			if m.Name == "read" && !t.Send && t.Pull {
				reason = "请在设备页打开“对方共享”，获准读取后再继续"
			}
			e.pause(t, reason, false)
			return
		}
		if m.Op == "cancel" {
			if t.State != "saving" {
				e.end(t, "cancelled", "对方已取消")
			}
			return
		}
		if r == nil || m.Seq != r.seq {
			return
		}
		switch m.Op {
		case "ready":
			if t.Send && t.State == "waiting" && m.Offset >= 0 && m.Offset <= t.Size {
				e.startSend(l, t, r, m.Offset)
			}
		case "ack":
			if t.Send && m.Offset >= r.ack && m.Offset <= r.off {
				t.Done = m.Offset
				r.ack = m.Offset
				r.last = time.Now()
				e.dirty = true
			}
		case "finish":
			if !t.Send && t.State == "moving" && r.off == t.Size && len(m.Hash) == 64 {
				e.verify(t, l, r, m.Hash)
			}
		case "complete":
			if t.Send && (t.State == "checking" || t.State == "waiting") && t.Hash != "" && m.Hash == t.Hash {
				t.Done = t.Size
				e.end(t, "done", "校验通过")
			}
		case "pause":
			e.pauseAs(t, "对方已暂停", false, pausePeer)
		}
	}
}
func (e *Engine) listFiles(l *link, m msg) {
	var shares []*Share
	for _, s := range e.cfg.Shares {
		if e.shareOK(l, s) {
			shares = append(shares, s)
		}
	}
	deny := func(note string) { e.send(l, msg{Op: "locked", Name: note}) }
	if len(shares) == 0 {
		deny("对方尚未开放文件夹")
		return
	}
	if !e.canRead(l) {
		if !l.request {
			e.info(e.display(l.ID) + " 请求读取共享资料")
		}
		l.request = true
		deny("正在等待对方确认读取权限")
		return
	}
	var files []item
	if m.Token == "" {
		l.entries = map[string]item{}
		for _, s := range shares {
			files = append(files, item{Entry: Entry{Name: s.Name, Dir: true}, Scope: s.ID, Root: s.Path, Path: ".", Stamp: s.Stamp})
		}
	} else {
		parent, ok := l.entries[m.Token]
		if !ok || !parent.Dir || !e.shareOK(l, e.cfg.Shares[parent.Scope]) {
			deny("访问已失效，请刷新")
			return
		}
		if len(l.entries) > 8000 {
			l.entries = map[string]item{}
			deny("请返回共享目录重新进入")
			return
		}
		found, err := e.children(parent.Root, parent.Path, parent.Stamp)
		if err != nil {
			deny("无法打开该目录，请对方检查权限或改为共享子目录")
			return
		}
		for _, v := range found {
			if safeName(v.Name) && !excludedLink(v.Name) && v.Size >= 0 {
				v.Root = parent.Root
				v.Scope = parent.Scope
				files = append(files, v)
			}
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Dir != files[j].Dir {
			return files[i].Dir
		}
		return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name)
	})
	batch := msg{Op: "files", ID: m.ID}
	for _, f := range files {
		f.ID = token()
		l.entries[f.ID] = f
		batch.List = append(batch.List, f.Entry)
		if len(batch.List) == 36 {
			batch.More = true
			if !e.send(l, batch) {
				return
			}
			batch = msg{Op: "files", ID: m.ID}
		}
	}
	if len(files) == 0 {
		batch.Name = "文件夹为空"
	}
	e.send(l, batch)
}
