package lantern

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
	"net"
	"strings"
	"time"
)

// The signature covers the SDP fingerprint, both routes, session nonce and
// expiration. Broker-assigned names never authorize a file operation.
type signal struct {
	Version, Key, From, To, Pub, Name, SDP, Signature string
	Answer, Temp                                      bool
	Time                                              int64
}

func (s signal) valid() bool {
	if s.Version != protocol || s.Time < clock()-90000 || s.Time > clock()+90000 || !validToken(s.Key) || s.From == s.To || len(s.SDP) > 32768 || len(s.Name) > 200 {
		return false
	}
	pk, err := b64.DecodeString(s.Pub)
	if err != nil || len(pk) != ed25519.PublicKeySize || idOf(pk) != s.From {
		return false
	}
	sig, _ := b64.DecodeString(s.Signature)
	s.Signature = ""
	if !ed25519.Verify(pk, []byte(pack(s)), sig) {
		return false
	}
	// Only negotiated UDP data channels are supported. Reject relay candidates
	// before passing any session description to ICE.
	fp := 0
	for _, line := range strings.Split(strings.ToLower(s.SDP), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "a=fingerprint:sha-256 ") {
			fp++
		}
		if strings.Contains(line, " typ relay") || strings.HasPrefix(line, "m=audio") || strings.HasPrefix(line, "m=video") {
			return false
		}
	}
	return fp == 1
}
func (e *Engine) signed(l *link, sdp string, answer bool) signal {
	to := l.ID
	if !answer && l.Temporary {
		to = codeRoute(l.ID)
	}
	s := signal{protocol, l.Key, e.id, to, e.pub, e.cfg.Config.Name, sdp, "", answer, l.Temporary, clock()}
	s.Signature = b64.EncodeToString(ed25519.Sign(e.priv, []byte(pack(s))))
	return s
}
func (e *Engine) stopSignals() {
	e.address = ""
	e.gen++
	if e.netcancel != nil {
		e.netcancel()
		e.netcancel = nil
	}
	if e.listener != nil {
		e.listener.Close()
		e.listener = nil
	}
	e.services = map[string]*broker{}
	e.online = map[string]string{}
	e.nearby = map[string]Nearby{}
}
func (e *Engine) halt() {
	e.stopSignals()
	for id := range e.links {
		e.drop(id, "连接已中断")
	}
}
func (e *Engine) idleStop() {
	e.stopSignals()
	for id, l := range e.links {
		l.leaving = e.send(l, msg{Op: "leave"})
		e.dropAs(id, "后台连接已结束", pauseNetwork)
	}
}
func (e *Engine) restart() { e.halt(); e.signalRestart() }
func (e *Engine) signalRestart() {
	e.stopSignals()
	if e.closed {
		return
	}
	if !e.canAccept() {
		c := e.cfg.Config
		key := c.Service
		if c.Mode == "lan" {
			key = "lan"
		}
		if !e.ready {
			e.online[key] = "等待网络"
		} else if e.cell && c.Mode == "lan" {
			e.online[key] = "等待本地 Wi-Fi"
		} else if e.cell && c.Mobile == "deny" {
			e.online[key] = "已禁用手机流量"
		}
		return
	}
	ctx, cancel := context.WithCancel(e.mainctx)
	e.netcancel = cancel
	c := e.cfg.Config
	if c.Mode == "lan" {
		e.startLAN(ctx, e.gen)
		return
	}
	for _, service := range []string{"public", "hosted"} {
		if c.Service != service && !c.Auto {
			continue
		}
		if service == "hosted" && c.URL == "" {
			e.online[service] = "尚未配置"
			continue
		}
		e.openBroker(ctx, service, e.id, c)
		if e.code != "" {
			e.openBroker(ctx, service, codeRoute(e.code), c)
		}
	}
}
func (e *Engine) connect(target, address string) error {
	if !e.canAccept() {
		if e.cell && e.cfg.Config.Mode == "lan" {
			return fail("请连接本地 Wi-Fi 或手动切换到互联网模式")
		}
		if e.cell && e.cfg.Config.Mobile == "deny" {
			return fail("已禁用手机流量，请连接 Wi-Fi 或更改流量设置")
		}
		return fail("当前网络不可用")
	}
	if _, ok := e.links[target]; ok {
		return fail("已连接或正在连接")
	}
	if len(e.links) >= maxPending {
		return fail("连接数量过多")
	}
	svc := "lan"
	var localIP net.IP
	if e.cfg.Config.Mode == "lan" {
		if e.cell {
			return fail("局域网模式需要连接 Wi-Fi")
		}
		var ok bool
		localIP, ok = lanBinding(e.netID)
		if !ok {
			return fail("当前本地网络没有可用的 IPv4 地址")
		}
		if address == "" {
			for id, n := range e.nearby {
				if id == target || codeOK(target) && n.Code == codeRoute(target) {
					address = n.Address
					break
				}
			}
		}
		if address == "" {
			return fail("未在附近找到设备，请保持两端处于同一局域网，或扫描对方二维码")
		}
	} else {
		svc = e.cfg.Config.Service
		if e.brokerFor(svc) == nil {
			if !e.cfg.Config.Auto {
				return fail("辅助服务尚未就绪，请检查设置")
			}
			svc = other(svc)
			if e.brokerFor(svc) == nil {
				return fail("辅助服务尚未就绪，请稍后再试")
			}
		}
	}
	l := newLink(target, token(), svc)
	l.Initiator = true
	l.Temporary = codeOK(target)
	l.Name = e.display(target)
	e.links[target] = l
	if err := e.startPC(l, true); err != nil {
		delete(e.links, target)
		return err
	}
	go e.negotiate(l, nil, func(s signal) {
		if svc == "lan" {
			go e.lanOffer(address, s, localIP)
			return
		}
		e.Lock()
		defer e.Unlock()
		if e.links[l.ID] != l {
			return
		}
		if b := e.brokerFor(svc); b != nil {
			b.sendSignal(s)
		}
		if e.cfg.Config.Auto {
			time.AfterFunc(5*time.Second, func() {
				e.Lock()
				defer e.Unlock()
				if e.links[l.ID] != l || l.State != "connecting" || l.Pub != "" || !e.cfg.Config.Auto {
					return
				}
				if b := e.brokerFor(other(svc)); b != nil {
					b.sendSignal(s)
				}
			})
		}
	})
	return nil
}
func newLink(id, key, service string) *link {
	return &link{ID: id, Key: key, Name: id, State: "connecting", Service: service, since: time.Now(), entries: map[string]item{}, wanted: map[string]Entry{}}
}
func (e *Engine) incoming(svc string, s signal, respond func(signal)) {
	if !e.canAccept() || e.closed || s.Answer || s.From == e.id {
		return
	}
	// A fallback service may carry the same signed offer after a lost answer.
	if pending := e.links[s.From]; pending != nil {
		if !pending.Initiator && pending.State == "connecting" && pending.offerSig == s.Signature && pending.Key == s.Key && s.valid() {
			if pending.answer != nil {
				go respond(*pending.answer)
			} else if pending.alternate == nil {
				pending.alternate = respond
			}
		}
		return
	}
	if len(e.links) >= maxPending {
		return
	}
	if s.Temp {
		if e.code == "" || clock() >= e.expires.UnixMilli() || s.To != codeRoute(e.code) {
			return
		}
	} else if s.To != e.id {
		return
	}
	if _, ok := e.seen[s.Key]; ok || !s.valid() {
		return
	}
	// Rate limit new invitations even when public routing services are shared.
	now := time.Now()
	a := e.attempts[s.From]
	limit := 6
	if d := e.cfg.Peers[s.From]; !s.Temp && d != nil && d.Paired && d.Pub == s.Pub {
		limit = 30
	}
	for len(a) > 0 && now.Sub(a[0]) >= time.Minute {
		a = a[1:]
	}
	if len(a) >= limit {
		return
	}
	if len(a) == 0 && len(e.attempts) >= 256 {
		return
	}
	e.attempts[s.From] = append(a, now)
	if peer := e.cfg.Peers[s.From]; peer != nil && peer.Pub != s.Pub {
		e.info("对方身份改变，已拒绝连接")
		return
	}
	e.seen[s.Key] = now
	l := newLink(s.From, s.Key, svc)
	l.offerSig, l.route = s.Signature, s.To
	l.Name = clean(s.Name, 40)
	l.Pub = s.Pub
	l.Temporary = s.Temp
	if err := e.startPC(l, false); err != nil {
		return
	}
	e.links[s.From] = l
	go e.negotiate(l, &s, respond)
}
func (e *Engine) answer(svc string, a signal) {
	if !a.Answer || a.To != e.id || !a.valid() {
		return
	}
	var l *link
	for _, p := range e.links {
		if p.Key == a.Key && p.Initiator && p.State == "connecting" && p.Pub == "" {
			l = p
			break
		}
	}
	if l == nil || l.Temporary != a.Temp || a.From == e.id {
		return
	}
	if !l.Temporary && l.ID != a.From {
		return
	}
	if d := e.cfg.Peers[a.From]; d != nil && d.Pub != a.Pub {
		e.drop(l.ID, "设备身份改变，请重新配对")
		return
	}
	if l.Temporary {
		if e.links[a.From] != nil {
			e.drop(l.ID, "与该设备的连接已存在")
			return
		}
		delete(e.links, l.ID)
		l.ID = a.From
		e.links[a.From] = l
	}
	l.Pub = a.Pub
	l.Service = svc
	l.Name = clean(a.Name, 40)
	go func() {
		if err := l.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: a.SDP}); err != nil {
			e.failSignal(a.Key, "设备应答无效")
		}
	}()
}
func (e *Engine) negotiate(l *link, remote *signal, reply func(signal)) {
	pc := l.pc
	var s webrtc.SessionDescription
	var err error
	if remote == nil {
		s, err = pc.CreateOffer(nil)
	} else {
		err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: remote.SDP})
		if err == nil {
			s, err = pc.CreateAnswer(nil)
		}
	}
	if err != nil {
		e.failSignal(l.Key, "无法交换连接参数")
		return
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err = pc.SetLocalDescription(s); err != nil {
		e.failSignal(l.Key, "建立直连失败")
		return
	}
	select {
	case <-gathered:
	case <-time.After(8 * time.Second):
	case <-e.mainctx.Done():
		return
	}
	e.Lock()
	if e.links[l.ID] != l || pc.LocalDescription() == nil {
		e.Unlock()
		return
	}
	sig := e.signed(l, pc.LocalDescription().SDP, remote != nil)
	var alt func(signal)
	if remote != nil {
		l.answer = &sig
		alt, l.alternate = l.alternate, nil
	}
	e.Unlock()
	reply(sig)
	if alt != nil {
		alt(sig)
	}
}
func wanIP(ip net.IP) bool { return ip.IsGlobalUnicast() && !ip.IsLoopback() }
func (e *Engine) startPC(l *link, init bool) error {
	var setting webrtc.SettingEngine
	setting.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	setting.SetICETimeouts(8*time.Second, 18*time.Second, 2*time.Second)
	setting.SetSCTPMaxMessageSize(maxMessage)
	cfg := webrtc.Configuration{}
	if l.Service == "lan" {
		bound, ok := lanBinding(e.netID)
		if !ok {
			return fail("当前本地网络没有可用的 IPv4 地址")
		}
		nets := localNets()
		local := func(ip net.IP) bool {
			if bound != nil {
				return ip.Equal(bound)
			}
			for _, n := range nets {
				if n.Contains(ip) {
					return true
				}
			}
			return false
		}
		setting.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		setting.SetIPFilter(local)
		setting.SetRemoteIPFilter(lanIP)
		setting.SetIncludeLoopbackCandidate(bound == nil)
	} else {
		cfg.ICEServers = []webrtc.ICEServer{{URLs: []string{"stun:stun.cloudflare.com:3478", "stun:stun.l.google.com:19302"}}}
		setting.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
		setting.SetRemoteIPFilter(wanIP)
		if _, ips, ok := strings.Cut(e.netID, "@"); ok && ips != "" {
			setting.SetIPFilter(func(ip net.IP) bool {
				for _, addr := range strings.Split(ips, ",") {
					if ip.Equal(net.ParseIP(addr)) {
						return true
					}
				}
				return false
			})
		}
	}
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(setting)).NewPeerConnection(cfg)
	if err != nil {
		return err
	}
	l.pc = pc
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed || state == webrtc.PeerConnectionStateDisconnected {
			go e.lost(l)
		}
	})
	bind := func(dc *webrtc.DataChannel) {
		if dc.Label() != protocol {
			return
		}
		dc.OnOpen(func() {
			e.Lock()
			defer e.Unlock()
			if e.links[l.ID] != l || l.Pub == "" || l.dc != nil {
				go dc.Close()
				return
			}
			l.dc = dc
			if !directPath(l) {
				e.drop(l.ID, "未确认安全直连，已阻止传输")
				return
			}
			if l.Temporary && !l.Initiator {
				if e.code == "" || e.expires.Before(time.Now()) || l.route != codeRoute(e.code) {
					e.drop(l.ID, "临时码已失效")
					return
				}
				e.clearCode()
			}
			a, b := e.pub, l.Pub
			if a > b {
				a, b = b, a
			}
			check := sha256.Sum256([]byte(protocol + a + b + l.Key))
			l.Check = fmt.Sprintf("%06d", binary.BigEndian.Uint32(check[:4])%1000000)
			l.State = "check"
			l.since = time.Now()
			if e.direct(l) && (l.Initiator || e.cfg.Peers[l.ID].Direct) {
				l.Local = true
				e.finishPair(l)
			} else {
				e.info("请核对 " + l.Name + " 的安全码")
			}
		})
		dc.OnClose(func() { go e.lost(l) })
		dc.OnMessage(func(m webrtc.DataChannelMessage) {
			e.Lock()
			defer e.Unlock()
			if e.links[l.ID] != l || e.closed {
				return
			}
			// The first remote consent can arrive just before the OnOpen callback.
			if l.dc == nil {
				if m.IsString && string(m.Data) == pack(msg{Op: "allow"}) {
					l.Remote = true
				}
				return
			}
			if l.dc != dc {
				return
			}
			e.receive(l, m)
		})
	}
	if init {
		d, er := pc.CreateDataChannel(protocol, nil)
		if er != nil {
			go pc.Close()
			return er
		}
		bind(d)
	} else {
		pc.OnDataChannel(bind)
	}
	return nil
}
func directPath(l *link) bool {
	if l.pc == nil || l.pc.SCTP() == nil || l.pc.SCTP().Transport() == nil {
		return false
	}
	t := l.pc.SCTP().Transport().ICETransport()
	pair, err := t.GetSelectedCandidatePair()
	if err != nil || pair == nil || pair.Local == nil || pair.Remote == nil {
		return false
	}
	if pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay {
		return false
	}
	if l.Service == "lan" && (!lanIP(net.ParseIP(pair.Local.Address)) || !lanIP(net.ParseIP(pair.Remote.Address))) {
		return false
	}
	l.Path = pair.Local.Typ.String() + " · " + pair.Remote.Typ.String()
	return true
}
func (e *Engine) lost(l *link) {
	e.Lock()
	defer e.Unlock()
	e.lostLocked(l)
}

// ICE can remain connected while the peer's application has stopped
// responding. Probe only idle data channels, giving a newly woken device
// a full response interval before treating silence as a network loss.
const (
	probeIdle    = 10 * time.Second
	probeTimeout = 20 * time.Second
)

func (e *Engine) checkLink(l *link, now time.Time) {
	if l.lastHeard.IsZero() || now.Sub(l.lastHeard) < probeIdle {
		return
	}
	if l.probeSent.IsZero() {
		l.probeSent = now
		e.send(l, msg{Op: "ping"})
	} else if now.Sub(l.probeSent) >= probeTimeout {
		e.lostLocked(l)
	}
}

func (e *Engine) lostLocked(l *link) {
	if e.links[l.ID] != l {
		return
	}
	auto := l.State == "ready" && l.Initiator && e.direct(l)
	message := "设备已断开"
	for _, t := range e.cfg.Tasks {
		if t.Peer == l.ID && activeTask(t) && !l.Temporary {
			message = "直连已中断，进度已保留"
			break
		}
	}
	e.drop(l.ID, message)
	if auto {
		e.retry(l.ID)
	}
}

type retryPlan struct {
	next     time.Time
	attempts int
}

func (e *Engine) retry(id string) {
	if d := e.cfg.Peers[id]; d == nil || !d.Paired {
		return
	}
	for _, t := range e.cfg.Tasks {
		if t.Peer == id && t.Session == "" && resumable(t) {
			e.retries[id] = &retryPlan{next: time.Now().Add(4 * time.Second)}
			return
		}
	}
}
func (e *Engine) tryReconnect(now time.Time) {
	if !e.canAccept() {
		return
	}
	for id, p := range e.retries {
		if e.links[id] != nil || now.Before(p.next) {
			continue
		}
		d := e.cfg.Peers[id]
		needed := false
		for _, t := range e.cfg.Tasks {
			if t.Peer == id && t.Session == "" && resumable(t) {
				needed = true
				break
			}
		}
		if d == nil || !d.Paired || !needed || p.attempts >= 3 {
			delete(e.retries, id)
			continue
		}
		if e.cfg.Config.Mode == "wan" && e.brokerFor("public") == nil && e.brokerFor("hosted") == nil {
			continue
		}
		p.next = now.Add([]time.Duration{10 * time.Second, 30 * time.Second, time.Minute}[p.attempts])
		p.attempts++
		if err := e.connect(id, ""); err != nil && p.attempts == 3 {
			e.info("无法自动重连，请检查双方网络或扫描二维码")
		}
	}
}
func (e *Engine) disconnect(id, note string) {
	delete(e.retries, id)
	if l := e.links[id]; l != nil {
		l.leaving = e.send(l, msg{Op: "leave"})
	}
	e.dropAs(id, note, pauseLocal)
}
func (e *Engine) failSignal(key, why string) {
	e.Lock()
	defer e.Unlock()
	for id, l := range e.links {
		if l.Key == key {
			e.drop(id, why)
			return
		}
	}
}
func (e *Engine) drop(id, reason string) {
	e.dropAs(id, reason, pauseNetwork)
}
func (e *Engine) dropAs(id, reason string, kind pauseKind) {
	l := e.links[id]
	if kind == pauseLocal {
		for _, t := range e.cfg.Tasks {
			if t.Peer == id && t.State == "paused" && (resumable(t) || t.Pause == pausePeer) {
				e.pauseAs(t, reason, false, pauseLocal)
			}
		}
	}
	if l == nil {
		return
	}
	delete(e.links, id)
	if l.pc != nil {
		if l.leaving {
			// Revoke access synchronously. Give only the final control packet
			// a moment to reach the peer before disposing the transport.
			time.AfterFunc(150*time.Millisecond, func() { l.pc.Close() })
		} else {
			go l.pc.Close()
		}
	}
	for _, t := range e.cfg.Tasks {
		if t.Peer != id || terminal(t) || t.State == "saving" {
			continue
		}
		if t.Session != "" && t.Session == l.Key {
			e.end(t, "cancelled", "临时连接已结束，请重新发送")
		} else if t.State != "paused" && (t.Session == l.Key || !l.Temporary && t.Session == "") {
			e.pauseAs(t, reason, false, kind)
		}
	}
	for i, s := range e.cfg.Shares {
		if s.Session == l.Key {
			e.revoke(i)
		}
	}
	e.info(reason)
}
