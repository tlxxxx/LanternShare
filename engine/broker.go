package lantern

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/gorilla/websocket"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Brokers only see signed session descriptions. No file protocol message
// can enter this interface.
type broker struct {
	e                             *Engine
	ctx                           context.Context
	service, route, secret, index string
	cfg                           Config
	up                            bool
	send                          chan signal
}

var peerEndpoint = "wss://0.peerjs.com/peerjs"

func other(s string) string {
	if s == "public" {
		return "hosted"
	}
	return "public"
}
func (e *Engine) brokerFor(s string) *broker {
	b := e.services[s]
	if b != nil && b.up {
		return b
	}
	return nil
}
func (e *Engine) openBroker(ctx context.Context, svc, route string, c Config) {
	index := svc
	if route != e.id {
		index += "-code"
	}
	mac := hmac.New(sha256.New, e.priv.Seed())
	mac.Write([]byte("registration:" + svc + ":" + c.URL + ":" + route))
	b := &broker{e: e, ctx: ctx, service: svc, index: index, route: route, secret: hex.EncodeToString(mac.Sum(nil)), cfg: c, send: make(chan signal, 16)}
	e.services[index] = b
	e.online[index] = "连接中"
	go b.run()
}
func (b *broker) state(up bool, note string) {
	b.e.Lock()
	defer b.e.Unlock()
	if b.e.services[b.index] == b {
		b.up = up
		b.e.online[b.index] = note
	}
}
func (b *broker) run() {
	for b.ctx.Err() == nil {
		var err error
		if b.service == "public" {
			err = b.public()
		} else {
			err = b.hosted()
		}
		note := "暂不可用，稍后重试"
		if err != nil && err.Error() == "taken" {
			note = "编号已占用，请重试或切换服务"
		}
		b.state(false, note)
		select {
		case <-b.ctx.Done():
			return
		case <-time.After(12 * time.Second):
		}
	}
}
func (b *broker) sendSignal(s signal) {
	select {
	case b.send <- s:
	case <-b.ctx.Done():
	default:
	}
}
func (b *broker) handle(s signal) {
	if s.To != b.route || b.ctx.Err() != nil {
		return
	}
	b.e.Lock()
	defer b.e.Unlock()
	if b.e.services[b.index] != b {
		return
	}
	if s.Answer {
		b.e.answer(b.service, s)
	} else {
		b.e.incoming(b.service, s, b.sendSignal)
	}
}
func routeID(s string) string { return "lantern-v1-" + strings.ToLower(s) }

type peerMessage struct {
	Type, Src, Dst string
	Payload        json.RawMessage
}

func peerFrame(s signal) M {
	typ := "OFFER"
	if s.Answer {
		typ = "ANSWER"
	}
	description := s.SDP
	s.SDP = ""
	return M{"type": typ, "dst": routeID(s.To), "payload": M{
		"type": "data", "connectionId": "dc_" + s.Key, "label": protocol, "reliable": true,
		"serialization": "raw", "sdp": M{"type": strings.ToLower(typ), "sdp": description},
		"metadata": M{"lantern": s},
	}}
}
func (b *broker) public() error {
	qs := url.Values{"key": {"peerjs"}, "id": {routeID(b.route)}, "token": {b.secret[:32]}, "version": {"1.5.5"}}
	dial := websocket.Dialer{HandshakeTimeout: 10 * time.Second, Proxy: http.ProxyFromEnvironment}
	c, resp, err := dial.DialContext(b.ctx, peerEndpoint+"?"+qs.Encode(), nil)
	if resp != nil {
		resp.Body.Close()
	}
	if err != nil {
		return err
	}
	defer c.Close()
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	go func() { <-ctx.Done(); c.Close() }()
	c.SetReadLimit(128 << 10)
	c.SetReadDeadline(time.Now().Add(12 * time.Second))
	var first peerMessage
	if err = c.ReadJSON(&first); err != nil {
		return err
	}
	if first.Type == "ID-TAKEN" {
		return fail("taken")
	}
	if first.Type != "OPEN" {
		return fail("offline")
	}
	c.SetReadDeadline(time.Time{})
	b.state(true, "已连接")
	go func() {
		defer cancel()
		for {
			var m peerMessage
			if c.ReadJSON(&m) != nil {
				return
			}
			if m.Type != "OFFER" && m.Type != "ANSWER" {
				continue
			}
			var payload struct {
				Metadata struct{ Lantern signal }
				SDP      struct{ Type, SDP string }
			}
			if json.Unmarshal(m.Payload, &payload) != nil {
				continue
			}
			s := payload.Metadata.Lantern
			if s.Key == "" || s.Answer != (m.Type == "ANSWER") || strings.ToUpper(payload.SDP.Type) != m.Type {
				continue
			}
			s.SDP = payload.SDP.SDP
			if m.Src != routeID(s.From) && !(s.Temp && s.Answer && strings.HasPrefix(m.Src, "lantern-v1-tmp")) {
				continue
			}
			b.handle(s)
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		var out M
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			out = M{"type": "HEARTBEAT"}
		case s := <-b.send:
			out = peerFrame(s)
		}
		c.SetWriteDeadline(time.Now().Add(7 * time.Second))
		if err = c.WriteJSON(out); err != nil {
			return err
		}
	}
}

var cloudClient = &http.Client{Timeout: 9 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}

func (b *broker) rpc(fn string, v M, result any) error {
	req, err := http.NewRequestWithContext(b.ctx, "POST", b.cfg.URL+"/rest/v1/rpc/lantern_"+fn, bytes.NewBufferString(pack(v)))
	if err != nil {
		return err
	}
	req.Header.Set("apikey", b.cfg.Key)
	if strings.HasPrefix(b.cfg.Key, "eyJ") {
		req.Header.Set("Authorization", "Bearer "+b.cfg.Key)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := cloudClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fail("offline")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(result)
}
func (b *broker) hosted() error {
	// Supabase PostgREST private mailbox. The secret is held only by the
	// intended receiver. A very short lease makes stale routes expire.
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	poll := func() error {
		var r struct {
			Taken    bool
			Messages []signal
		}
		if err := b.rpc("poll", M{"route": routeID(b.route), "proof": b.secret}, &r); err != nil {
			return err
		}
		if r.Taken {
			return fail("taken")
		}
		b.state(true, "已连接")
		for _, s := range r.Messages {
			b.handle(s)
		}
		return nil
	}
	if err := poll(); err != nil {
		return err
	}
	for {
		select {
		case <-b.ctx.Done():
			return nil
		case <-tick.C:
			if err := poll(); err != nil {
				return err
			}
		case s := <-b.send:
			var sent bool
			if err := b.rpc("post", M{"destination": routeID(s.To), "message": s}, &sent); err != nil {
				return err
			}
			if !sent {
				b.e.Lock()
				if !b.e.cfg.Config.Auto {
					b.e.info("托管服务未找到在线设备")
				}
				b.e.Unlock()
			}
		}
	}
}
