package lantern

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
)

type request struct {
	LocalNet                                                      string
	Picking                                                       bool
	Op, ID, Name, Note, Peer, Path, Entry, Action, Address, NetID string
	Paths                                                         []string
	Direct, Read, Auto, Cell, Foreground, Ready                   bool
	Minutes                                                       int64
	Config                                                        Config
}

// Android may keep a Wi-Fi network without Internet while routing Internet
// traffic over cellular. Select the transport before starting any sockets.
type networkReport struct {
	defaultNet, localNet string
	cell, ready          bool
}

func (n networkReport) selected(mode string) (string, bool, bool) {
	if mode == "lan" && n.localNet != "" {
		return n.localNet, false, true
	}
	return n.defaultNet, n.cell, n.ready
}

func (e *Engine) Call(raw string) (out string) {
	defer func() {
		if recover() != nil {
			out = pack(M{"error": "操作无法完成，请重试"})
		}
	}()
	var q request
	if len(raw) > 1<<20 || json.Unmarshal([]byte(raw), &q) != nil {
		return pack(M{"error": "本机指令格式不正确"})
	}
	e.Lock()
	defer e.Unlock()
	if e.closed {
		return pack(M{"error": "应用已停止"})
	}
	if q.Op == "state" {
		return pack(M{"data": e.status()})
	}
	if q.Op == "summary" {
		active, waiting := e.counts()
		working, largeCell := false, false
		c := e.cfg.Config
		for _, t := range e.cfg.Tasks {
			if t.State == "moving" || t.State == "saving" || t.State == "checking" {
				working = true
				largeCell = largeCell || e.chargeable() && c.AlertMB > 0 && t.Size >= c.AlertMB*1000000
			}
		}
		return pack(M{"data": M{"Config": M{"Mode": c.Mode, "Background": c.Background}, "Active": active, "Waiting": waiting, "Connected": len(e.links), "Working": working, "LargeCell": largeCell, "Discovering": e.listener != nil}})
	}
	if q.Op == "inspect" {
		if len(q.Paths) < 1 || len(q.Paths) > 64 {
			return pack(M{"error": "一次可发送 1 至 64 个文件"})
		}
		files := []Entry{}
		for _, p := range q.Paths {
			f, err := e.source(p)
			if err != nil {
				return pack(M{"error": err.Error()})
			}
			files = append(files, f.Entry)
		}
		return pack(M{"data": files})
	}
	err := e.command(q)
	if err != nil {
		return pack(M{"error": err.Error()})
	}
	return pack(M{"ok": true})
}
func (e *Engine) command(q request) error {
	c := &e.cfg.Config
	l := e.links[q.ID]
	d := e.cfg.Peers[q.ID]
	switch q.Op {
	case "net":
		e.network = &networkReport{q.NetID, q.LocalNet, q.Cell, q.Ready}
		q.NetID, q.Cell, q.Ready = e.network.selected(c.Mode)
		if e.foreground == q.Foreground && e.picking == q.Picking && e.cell == q.Cell && e.netID == q.NetID && e.ready == q.Ready {
			return nil
		}
		was := e.foreground
		wasPicking := e.picking
		e.picking = q.Picking
		changed := e.netID != q.NetID || e.cell != q.Cell || e.ready != q.Ready
		e.cell = q.Cell
		e.foreground = q.Foreground
		e.netID = q.NetID
		e.ready = q.Ready
		if changed {
			e.networkChange()
		} else if was != e.foreground || wasPicking != e.picking {
			e.backgroundChanged()
		}
	case "config":
		n := q.Config
		n.Name = clean(n.Name, 40)
		n.URL = strings.TrimRight(strings.TrimSpace(n.URL), "/")
		n.Key = strings.TrimSpace(n.Key)
		if n.Name == "" || n.Mode != "lan" && n.Mode != "wan" || n.Service != "public" && n.Service != "hosted" || n.Mobile != "allow" && n.Mobile != "ask" && n.Mobile != "deny" || n.Background != "front" && n.Background != "transfer" && n.Background != "standby" || n.LimitMB < 0 || n.LimitMB > 1000000000 || n.AlertMB < 0 || n.AlertMB > 1000000000 {
			return fail("请检查设置内容")
		}
		if n.URL != "" || n.Key != "" {
			u, err := url.Parse(n.URL)
			if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Host, ".supabase.co") || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(n.Key) < 15 || strings.HasPrefix(n.Key, "sb_secret") || len(n.Key) > 2000 {
				return fail("请使用 HTTPS 项目地址和可发布密钥，不能使用管理密钥")
			}
			if !strings.HasPrefix(n.Key, "sb_publishable_") {
				p := strings.Split(n.Key, ".")
				if len(p) != 3 {
					return fail("请输入 Supabase 的公开密钥")
				}
				b, _ := b64.DecodeString(p[1])
				var claim struct{ Role string }
				if json.Unmarshal(b, &claim) != nil || claim.Role != "anon" {
					return fail("仅支持 publishable 或 anon 公开密钥")
				}
			}
		}
		if n.Mode == "wan" && !n.Auto && n.Service == "hosted" && n.URL == "" {
			return fail("请先配置托管服务，或选择免费公共服务")
		}
		if n.Folder == "" {
			return fail("请选择接收目录")
		}
		old := *c
		n.Up = old.Up
		n.Down = old.Down
		*c = n
		if old.Mobile != n.Mobile {
			for _, t := range e.cfg.Tasks {
				t.approved = false
			}
		}
		e.save()
		if n.Mode != old.Mode {
			clear(e.retries)
			e.code = ""
			e.expires = time.Time{}
			if e.network != nil {
				e.netID, e.cell, e.ready = e.network.selected(n.Mode)
			}
			e.restart()
		} else if e.cell && old.Mobile != n.Mobile && (old.Mobile == "deny" || n.Mobile == "deny") {
			e.networkChange()
		} else if n.Service != old.Service || n.Auto != old.Auto || n.URL != old.URL || n.Key != old.Key || n.Name != old.Name {
			e.signalRestart()
		}
		if n.Background != old.Background {
			e.backgroundChanged()
		}
		if e.cell {
			for id, t := range e.cfg.Tasks {
				if r := e.runs[id]; r != nil {
					if old.Mobile != n.Mobile {
						r.approved = false
					}
					if reason := e.blocked(t, r); reason != "" {
						e.meterPause(t, reason)
					}
				}
			}
		}
	case "clearMeter":
		c.Up = 0
		c.Down = 0
		e.save()
	case "code":
		if !e.foreground {
			return fail("请先打开应用")
		}
		num, err := rand.Int(rand.Reader, big.NewInt(100000000))
		if err != nil {
			return err
		}
		e.code = fmt.Sprintf("%08d", num.Int64())
		e.expires = time.Now().Add(5 * time.Minute)
		e.signalRestart()
	case "clearCode":
		e.clearCode()
	case "connect":
		target := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(q.ID))
		if !validID(target) && !codeOK(target) {
			return fail("请输入 16 位设备 ID 或 8 位临时码")
		}
		if target == e.id || target == e.code {
			return fail("不能连接本机")
		}
		if err := e.connect(target, q.Address); err != nil {
			return err
		}
		delete(e.retries, target)
	case "accept":
		if l == nil || l.State != "check" {
			return fail("连接请求已结束")
		}
		l.Local = true
		e.finishPair(l)
	case "drop":
		e.disconnect(q.ID, "连接已断开")
	case "device":
		if d == nil {
			return fail("设备不存在")
		}
		d.Note = clean(q.Note, 40)
		if d.Paired {
			wasRead := d.Read
			d.Direct = q.Direct
			d.Auto = q.Auto
			d.Read = q.Read
			if l != nil && !l.Temporary && wasRead && !d.Read {
				e.lockAccess(l)
			}
		}
		e.save()
	case "hide":
		if d != nil {
			d.Hidden = true
			e.save()
		}
	case "forget":
		e.disconnect(q.ID, "已解除配对")
		for id, s := range e.cfg.Shares {
			if s.Peer == q.ID {
				e.revoke(id)
			}
		}
		for _, t := range e.cfg.Tasks {
			if t.Peer == q.ID && !terminal(t) {
				e.cancelTask(t)
			}
		}
		delete(e.cfg.Peers, q.ID)
		e.save()
	case "share":
		if d == nil {
			return fail("请先连接并确认设备")
		}
		if q.Minutes < -1 || q.Minutes > 525600 {
			return fail("请输入有效的授权时长")
		}
		if !d.Paired || l != nil && l.Temporary {
			if q.Minutes != 0 {
				return fail("临时设备只允许本次授权")
			}
		}
		if q.Minutes == 0 && (l == nil || l.State != "ready") {
			return fail("仅本次授权需要设备保持连接")
		}
		name, err := e.folderName(q.Path)
		if err != nil {
			return err
		}
		s := &Share{ID: token(), Peer: q.ID, Path: q.Path, Name: name}
		if !uri(q.Path) {
			root, stamp, err := openSharedRoot(q.Path, "")
			if err != nil {
				return fail("无法确认共享目录，请选择不含链接的本地子文件夹")
			}
			root.Close()
			s.Stamp = stamp
		}
		if q.Minutes == 0 {
			s.Session = l.Key
		} else if q.Minutes > 0 {
			s.Until = clock() + q.Minutes*60000
		}
		for id, old := range e.cfg.Shares {
			if old.Peer == q.ID && old.Path == q.Path {
				e.revoke(id)
			}
		}
		e.cfg.Shares[s.ID] = s
		e.save()
		if l != nil {
			e.send(l, msg{Op: "changed"})
		}
	case "revoke":
		e.revoke(q.ID)
	case "browse":
		if l == nil || l.State != "ready" {
			return fail("请先连接设备")
		}
		l.browsing = true
		l.loading = true
		l.list = nil
		l.listID = token()
		l.Reason = ""
		if q.Entry == "" {
			l.nav = nil
		} else if q.Action == "back" {
			if len(l.nav) > 0 {
				l.nav = l.nav[:len(l.nav)-1]
			}
		} else {
			l.nav = append(l.nav, Entry{ID: q.Entry, Name: clean(q.Name, 100), Dir: true})
		}
		e.send(l, msg{Op: "list", ID: l.listID, Token: q.Entry})
	case "closeBrowse":
		if l != nil && l.browsing {
			l.browsing = false
			l.loading = false
			l.nav = nil
			l.list = nil
			l.listID = ""
			e.send(l, msg{Op: "stopList"})
		}
	case "read":
		if l == nil || !l.request {
			return fail("请求已结束")
		}
		l.request = false
		if q.Action == "yes" {
			l.allowed = true
			e.send(l, msg{Op: "changed"})
		} else {
			e.send(l, msg{Op: "locked", Name: "对方已拒绝本次访问"})
		}
	case "fetch":
		if l == nil || l.State != "ready" {
			return fail("请先连接设备")
		}
		for _, v := range l.list {
			if v.ID == q.Entry && !v.Dir {
				if len(l.wanted) >= 64 {
					return fail("请等待当前请求完成")
				}
				ticket := token()
				l.wanted[ticket] = v
				e.send(l, msg{Op: "get", ID: ticket, Token: v.ID})
				return nil
			}
		}
		return fail("条目已失效，请刷新文件夹")
	case "push":
		if l == nil || l.State != "ready" {
			return fail("请先连接设备")
		}
		if len(q.Paths) == 0 || len(q.Paths) > 64 {
			return fail("一次可发送 1 至 64 个文件")
		}
		for _, p := range q.Paths {
			f, err := e.source(p)
			if err != nil {
				return err
			}
			if err = e.offer(l, f, ""); err != nil {
				return err
			}
		}
	case "task":
		t := e.cfg.Tasks[q.ID]
		if t == nil {
			return fail("未找到任务")
		}
		switch q.Action {
		case "cancel":
			e.cancelTask(t)
		case "pause":
			if !terminal(t) {
				e.pauseAs(t, "手动暂停", true, pauseLocal)
			}
		case "accept", "resume", "cell":
			return e.resume(t, q.Action == "cell")
		case "remove":
			if terminal(t) {
				delete(e.cfg.Tasks, t.ID)
				e.save()
			}
		default:
			return fail("未知任务操作")
		}
	default:
		return fail("未知操作")
	}
	return nil
}
func (e *Engine) clearCode() {
	if e.code != "" {
		e.code = ""
		e.expires = time.Time{}
		e.signalRestart()
	}
}
func codeRoute(s string) string {
	h := sha256.Sum256([]byte("lantern-code/" + s))
	return "tmp" + fmt.Sprintf("%x", h[:12])
}
func (e *Engine) direct(l *link) bool {
	d := e.cfg.Peers[l.ID]
	return d != nil && d.Paired && !l.Temporary && d.Pub == l.Pub
}
func (e *Engine) finishPair(l *link) {
	if !l.Local {
		return
	}
	e.send(l, msg{Op: "allow"})
	if !l.Remote || l.State == "ready" {
		return
	}
	l.State = "ready"
	delete(e.retries, l.ID)
	l.Reason = ""
	d := e.cfg.Peers[l.ID]
	if d == nil {
		d = &Device{ID: l.ID}
		e.cfg.Peers[l.ID] = d
	}
	d.Pub = l.Pub
	d.Name = l.Name
	d.Last = clock()
	d.Hidden = false
	if !l.Temporary {
		d.Paired = true
	}
	e.save()
	e.info("已连接 " + e.display(l.ID))
	// Older peers ignore this message. Only peers that respond or send
	// their own probe will be subject to the data channel timeout.
	e.send(l, msg{Op: "ping"})
	e.recoverTasks(l)
}
func activeTask(t *Task) bool {
	return t.State == "moving" || t.State == "waiting" || t.State == "checking" || t.State == "saving"
}
func (e *Engine) active() bool {
	for _, t := range e.cfg.Tasks {
		if activeTask(t) {
			return true
		}
	}
	return false
}
func (e *Engine) canAccept() bool {
	return e.ready && !(e.cell && (e.cfg.Config.Mode == "lan" || e.cfg.Config.Mobile == "deny")) && (e.foreground || e.cfg.Config.Background == "standby")
}
func (e *Engine) backgroundChanged() {
	if !e.canAccept() {
		if !e.picking && (e.cfg.Config.Background == "front" || !e.active()) {
			if e.active() {
				e.halt()
			} else {
				e.idleStop()
			}
		} else {
			e.stopSignals()
		}
	} else if e.netcancel == nil {
		e.signalRestart()
	}
}
func (e *Engine) networkChange() {
	for _, t := range e.cfg.Tasks {
		t.approved = false
	}
	var reconnect []string
	for id, l := range e.links {
		if l.State == "ready" && l.Initiator && e.direct(l) {
			reconnect = append(reconnect, id)
		}
	}
	e.restart()
	for _, id := range reconnect {
		e.retry(id)
	}
}
