package lantern

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/wlynxg/anet"
	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

func localNets() []*net.IPNet {
	var out []*net.IPNet
	addrs, _ := anet.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && (n.IP.IsPrivate() || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast()) {
			out = append(out, n)
		}
	}
	return out
}
func lanIP(p net.IP) bool {
	return p != nil && (p.IsPrivate() || p.IsLoopback() || p.IsLinkLocalUnicast())
}

// A platform network report is scoped to one adapter. Never fall back to
// other adapters (e.g. a second active cellular interface) if it has no IPv4.
// Desktop discovery is intentionally allowed on all local IPv4 adapters.
func lanBinding(netID string) (net.IP, bool) {
	_, addrs, scoped := strings.Cut(netID, "@")
	if !scoped {
		return nil, true
	}
	for _, addr := range strings.Split(addrs, ",") {
		ip := net.ParseIP(addr).To4()
		if ip != nil && lanIP(ip) && !ip.IsLoopback() {
			return ip, true
		}
	}
	return nil, false
}
func onLAN(p net.IP) bool {
	if !lanIP(p) {
		return false
	}
	for _, n := range localNets() {
		if n.Contains(p) {
			return true
		}
	}
	return p.IsLoopback()
}
func (e *Engine) localAddress() string {
	if e.listener == nil {
		return ""
	}
	if a := e.listener.Addr().(*net.TCPAddr); !a.IP.IsUnspecified() {
		return a.String()
	}
	// Ask the OS which local address it would use. DialUDP sends no packets.
	if c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 9}); err == nil {
		ip := c.LocalAddr().(*net.UDPAddr).IP
		c.Close()
		if ip.IsPrivate() {
			return fmt.Sprintf("%s:%d", ip, e.listener.Addr().(*net.TCPAddr).Port)
		}
	}
	for _, n := range localNets() {
		if n.IP.IsPrivate() && !n.IP.IsLoopback() {
			return fmt.Sprintf("%s:%d", n.IP, e.listener.Addr().(*net.TCPAddr).Port)
		}
	}
	return ""
}
func networkSignature() string {
	var ips []string
	for _, n := range localNets() {
		if !n.IP.IsLoopback() {
			ips = append(ips, n.IP.String()+"/"+n.Mask.String())
		}
	}
	sort.Strings(ips)
	return strings.Join(ips, ",")
}

// Keep LAN discovery on the active Windows adapters after roaming or wake.
// A working direct transfer stays up even when only discovery needs refreshing.
func (e *Engine) watchDesktopNetwork() {
	previous, last := networkSignature(), clock()
	ticker := time.NewTicker(6 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-e.mainctx.Done():
			return
		case <-ticker.C:
			current, now := networkSignature(), clock()
			if previous != current || now-last > 30000 {
				e.Lock()
				if !e.closed {
					e.signalRestart()
				}
				e.Unlock()
			}
			previous, last = current, now
		}
	}
}
func (e *Engine) startLAN(ctx context.Context, gen uint64) {
	bound, ok := lanBinding(e.netID)
	if !ok {
		e.online["lan"] = "等待本地 IPv4 地址"
		return
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: bound})
	if err != nil {
		e.online["lan"] = "本地监听失败"
		return
	}
	e.listener = ln
	e.address = e.localAddress()
	e.online["lan"] = "等待同网设备"
	port := ln.Addr().(*net.TCPAddr).Port
	go func() {
		sem := make(chan struct{}, 12)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case sem <- struct{}{}:
			default:
				c.Close()
				continue
			}
			go func(c net.Conn) {
				defer func() { <-sem; c.Close() }()
				if !lanIP(c.RemoteAddr().(*net.TCPAddr).IP) || !lanIP(c.LocalAddr().(*net.TCPAddr).IP) {
					return
				}
				c.SetDeadline(time.Now().Add(18 * time.Second))
				var s signal
				if readSignal(c, &s) != nil {
					return
				}
				wait := make(chan signal, 1)
				e.Lock()
				if gen == e.gen && ctx.Err() == nil {
					e.incoming("lan", s, func(answer signal) {
						select {
						case wait <- answer:
						default:
						}
					})
				}
				e.Unlock()
				select {
				case a := <-wait:
					json.NewEncoder(c).Encode(a)
				case <-ctx.Done():
				case <-time.After(12 * time.Second):
				}
			}(c)
		}
	}()
	id, name, code := e.id, e.cfg.Config.Name, e.code
	go e.discover(ctx, gen, id, name, code, port, bound)
}
func readSignal(c net.Conn, s *signal) error {
	b, err := bufio.NewReaderSize(c, maxMessage).ReadSlice('\n')
	if err != nil {
		return err
	}
	return json.Unmarshal(b, s)
}
func (e *Engine) lanOffer(address string, s signal, localIP net.IP) {
	h, port, err := net.SplitHostPort(address)
	p, _ := strconv.Atoi(port)
	// A peer can be on a routed private subnet, e.g. a hotspot or guest Wi-Fi.
	ip := net.ParseIP(h)
	if err != nil || ip.To4() == nil || !lanIP(ip) || p < 1024 || p > 65535 {
		e.failSignal(s.Key, "本地地址无效，请检查是否连接同一局域网")
		return
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	if localIP != nil {
		dialer.LocalAddr = &net.TCPAddr{IP: localIP}
	}
	c, err := dialer.Dial("tcp4", address)
	if err != nil {
		e.failSignal(s.Key, "找不到设备，请检查局域网和防火墙")
		return
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(18 * time.Second))
	var a signal
	if json.NewEncoder(c).Encode(s) != nil || readSignal(c, &a) != nil {
		e.failSignal(s.Key, "设备没有应答，请核对连接信息")
		return
	}
	e.Lock()
	defer e.Unlock()
	if a.Key == s.Key {
		e.answer("lan", a)
	}
}

var serviceName = dnsmessage.MustNewName("_lanternshare._tcp.local.")

func advert(id, name, code string, port int, ip net.IP) []byte {
	inst := dnsmessage.MustNewName(id + "." + serviceName.String())
	host := dnsmessage.MustNewName(id + ".local.")
	hdr := func(n dnsmessage.Name) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: n, Class: dnsmessage.ClassINET, TTL: 15}
	}
	txt := []string{"v=1", "id=" + id, "name=" + name}
	if code != "" {
		txt = append(txt, "ticket="+codeRoute(code))
	}
	m := dnsmessage.Message{Header: dnsmessage.Header{Response: true, Authoritative: true}, Answers: []dnsmessage.Resource{
		{Header: hdr(serviceName), Body: &dnsmessage.PTRResource{PTR: inst}},
		{Header: hdr(inst), Body: &dnsmessage.SRVResource{Port: uint16(port), Target: host}},
		{Header: hdr(inst), Body: &dnsmessage.TXTResource{TXT: txt}},
		{Header: hdr(host), Body: &dnsmessage.AResource{A: [4]byte(ip.To4())}},
	}}
	b, _ := m.Pack()
	return b
}
func parseAdvert(packet []byte, from *net.UDPAddr) (Nearby, bool) {
	n := Nearby{}
	var m dnsmessage.Message
	if len(packet) > 1450 || m.Unpack(packet) != nil || !m.Response {
		return n, false
	}
	var port uint16
	for _, a := range m.Answers {
		if !strings.HasSuffix(a.Header.Name.String(), "."+serviceName.String()) {
			continue
		}
		switch r := a.Body.(type) {
		case *dnsmessage.TXTResource:
			for _, kv := range r.TXT {
				k, v, _ := strings.Cut(kv, "=")
				switch k {
				case "name":
					n.Name = clean(v, 40)
				case "id":
					n.ID = v
				case "ticket":
					n.Code = v
				}
			}
		case *dnsmessage.SRVResource:
			port = r.Port
		}
	}
	if port < 1024 || !validID(n.ID) || !onLAN(from.IP) {
		return n, false
	}
	n.Address = net.JoinHostPort(from.IP.String(), strconv.Itoa(int(port)))
	n.seen = time.Now()
	return n, true
}
func (e *Engine) discover(ctx context.Context, gen uint64, id, name, code string, port int, bound net.IP) {
	type group struct {
		c    *net.UDPConn
		addr *net.UDPAddr
		buf  []byte
	}
	var groups []group
	ifaces, _ := anet.Interfaces()
	for i := range ifaces {
		inf := &ifaces[i]
		if inf.Flags&net.FlagUp == 0 || inf.Flags&net.FlagLoopback != 0 || inf.Flags&net.FlagMulticast == 0 {
			continue
		}
		addr, _ := anet.InterfaceAddrsByInterface(inf)
		for _, a := range addr {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.To4() == nil || !lanIP(n.IP) || bound != nil && !n.IP.Equal(bound) {
				continue
			}
			for _, dest := range []string{"224.0.0.251:5353", "239.255.76.81:47681"} {
				g, _ := net.ResolveUDPAddr("udp4", dest)
				c, err := net.ListenMulticastUDP("udp4", inf, g)
				if err != nil {
					continue
				}
				p := ipv4.NewPacketConn(c)
				if p.SetMulticastInterface(inf) != nil || p.SetMulticastTTL(1) != nil {
					c.Close()
					continue
				}
				p.SetMulticastLoopback(true)
				groups = append(groups, group{c, g, advert(id, name, code, port, n.IP)})
				go func(c *net.UDPConn) {
					b := make([]byte, 1500)
					for {
						num, from, err := c.ReadFromUDP(b)
						if err != nil {
							return
						}
						if rec, ok := parseAdvert(b[:num], from); ok && rec.ID != id {
							e.Lock()
							if gen == e.gen && ctx.Err() == nil && len(e.nearby) < 100 {
								e.nearby[rec.ID] = rec
							}
							e.Unlock()
						}
					}
				}(c)
			}
			break
		}
	}
	e.Lock()
	if e.gen == gen && ctx.Err() == nil {
		if len(groups) > 0 {
			e.online["lan"] = "正在发现设备"
		} else {
			e.online["lan"] = "请连接同一 Wi-Fi，或使用带地址的二维码"
		}
	}
	e.Unlock()
	defer func() {
		for _, g := range groups {
			g.c.Close()
		}
	}()
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for {
		for _, g := range groups {
			g.c.WriteToUDP(g.buf, g.addr)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
