// Package lantern owns all transfer decisions. The UI is a local client.
package lantern

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/pion/webrtc/v4"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const protocol = "lantern/1"
const chunk = 32768
const maxPending = 20
const maxMessage = 65536
const blockWindow = 2 << 20

type M = map[string]any
type Host func(string, M) (string, error)
type Config struct {
	Name, Mode, Service, URL, Key, Folder, Background, Mobile string
	Auto, Tray                                                bool
	AlertMB, LimitMB, Up, Down                                int64
}
type Device struct {
	ID, Name, Note, Pub                string
	Last                               int64
	Paired, Direct, Read, Auto, Hidden bool
}
type Share struct {
	Stamp                         string
	ID, Peer, Name, Path, Session string
	Until                         int64
}
type Task struct {
	Pause                                                                                            pauseKind
	RootStamp                                                                                        string
	Metered                                                                                          bool
	approved                                                                                         bool // Per task, current network only. Never persisted.
	ID, Peer, Name, State, Reason, Path, Root, SavedName, Part, Hash, Token, Scope, Version, Session string
	Send, Pull, Consent                                                                              bool
	Size, Done, At                                                                                   int64
}
type memory struct {
	Config Config
	Peers  map[string]*Device
	Shares map[string]*Share
	Tasks  map[string]*Task
}
type Entry struct {
	ID, Name string
	Dir      bool
	Size     int64
}
type item struct {
	Entry
	Stamp                      string
	Root, Path, Scope, Version string
}
type link struct {
	leaving                                                 bool
	route, offerSig                                         string
	answer                                                  *signal
	alternate                                               func(signal)
	ID, Key, Name, Pub, Service, Check, State, Reason, Path string
	Temporary, Local, Remote, Initiator                     bool
	pc                                                      *webrtc.PeerConnection
	dc                                                      *webrtc.DataChannel
	since                                                   time.Time
	lastHeard, probeSent                                    time.Time
	allowed, request                                        bool
	entries                                                 map[string]item
	wanted                                                  map[string]Entry
	list                                                    []Entry
	nav                                                     []Entry
	browsing, loading                                       bool
	listID                                                  string
}
type Nearby struct {
	ID, Name, Address, Code string
	seen                    time.Time
}
type runtimeTask struct {
	f           *os.File
	off, ack    int64
	seq         string
	approved    bool
	cancel      context.CancelFunc
	speed, prev int64
	last        time.Time
}
type Engine struct {
	sync.Mutex
	retries                         map[string]*retryPlan
	address                         string
	picking                         bool
	db                              *storage
	cfg                             memory
	dir                             string
	host                            Host
	priv                            ed25519.PrivateKey
	pub, id, code                   string
	expires                         time.Time
	links                           map[string]*link
	runs                            map[string]*runtimeTask
	nearby                          map[string]Nearby
	online                          map[string]string
	seen                            map[string]time.Time
	attempts                        map[string][]time.Time
	services                        map[string]*broker
	listener                        net.Listener
	netcancel                       context.CancelFunc
	mainctx                         context.Context
	stop                            context.CancelFunc
	notice                          string
	netID                           string
	network                         *networkReport
	seq                             int64
	cell, foreground, closed, ready bool
	gen                             uint64
	lastSave                        time.Time
	dirty                           bool
}

func uid(n int) string { p := make([]byte, n); rand.Read(p); return hex.EncodeToString(p) }
func token() string    { return uid(12) }

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)
var b64 = base64.RawURLEncoding

func idOf(pk []byte) string { sum := sha256.Sum256(pk); return b32.EncodeToString(sum[:10]) }
func validID(s string) bool {
	p, err := b32.DecodeString(s)
	return err == nil && len(p) == 10 && idOfLen(p) == s
}
func idOfLen(p []byte) string { return b32.EncodeToString(p) }
func validToken(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 24 && err == nil && s == strings.ToLower(s)
}
func codeOK(s string) bool {
	if len(s) != 8 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
func clock() int64        { return time.Now().UnixMilli() }
func fail(s string) error { return errors.New(s) }
func clean(s string, n int) string {
	r := []rune(strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.In(c, unicode.Cf) {
			return -1
		}
		return c
	}, s)))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}
func pack(v any) string         { b, _ := json.Marshal(v); return string(b) }
func (e *Engine) info(s string) { e.seq++; e.notice = s }
func (e *Engine) startConfig(name string) {
	e.cfg = memory{Config: Config{Name: clean(name, 40), Mode: "lan", Service: "public", Background: "transfer", Mobile: "allow", AlertMB: 100, Tray: true},
		Peers: map[string]*Device{}, Shares: map[string]*Share{}, Tasks: map[string]*Task{}}
}
func New(dir, name, folder string, host Host) (*Engine, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	e := &Engine{dir: dir, host: host, foreground: true, ready: true, links: map[string]*link{}, runs: map[string]*runtimeTask{}, nearby: map[string]Nearby{}, seen: map[string]time.Time{}, attempts: map[string][]time.Time{}}
	e.startConfig(name)
	e.retries = map[string]*retryPlan{}
	// Let Android report its active transport before contacting any service.
	if runtime.GOOS == "android" {
		e.ready = false
	}
	e.cfg.Config.Folder = folder
	if err := e.load(); err != nil {
		return nil, err
	}
	e.pub = b64.EncodeToString(e.priv.Public().(ed25519.PublicKey))
	e.id = idOf(e.priv.Public().(ed25519.PublicKey))
	if e.cfg.Config.Name == "" {
		e.cfg.Config.Name = "灯传 " + e.id[:4]
	}
	for id, s := range e.cfg.Shares {
		if s.Session != "" || s.Until > 0 && s.Until <= clock() {
			delete(e.cfg.Shares, id)
		}
	}
	for _, t := range e.cfg.Tasks {
		if !terminal(t) {
			e.recoverPartial(t)
			if t.Session != "" {
				if !t.Send && validToken(t.Part) {
					os.Remove(e.partPath(t))
				}
				t.State = "cancelled"
				t.Reason = "临时连接已结束，请重新发送"
				continue
			}
			if t.State == "paused" {
				// Preserve manual stops across upgrades, including older databases
				// that only stored a localized reason.
				if t.Pause == "" {
					switch t.Reason {
					case "手动暂停", "连接已断开":
						t.Pause = pauseLocal
					case "对方已暂停", "对方已断开连接":
						t.Pause = pausePeer
					case "连接已中断", "直连已中断", "直连已中断，进度已保留", "应用中断，进度已保留，连接后继续":
						t.Pause = pauseNetwork
					default:
						t.Pause = pauseError
					}
				}
				continue
			}
			t.State = "paused"
			t.Pause = pauseNetwork
			t.Reason = "应用中断，进度已保留，连接后继续"
		}
	}
	e.mainctx, e.stop = context.WithCancel(context.Background())
	e.Lock()
	e.save()
	e.restart()
	e.Unlock()
	go e.tick()
	if runtime.GOOS == "windows" {
		go e.watchDesktopNetwork()
	}
	return e, nil
}
func (e *Engine) Close() {
	e.Lock()
	defer e.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	e.stop()
	e.halt()
	e.save()
	e.db.Close()
}
func (e *Engine) tick() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-e.mainctx.Done():
			return
		case now := <-t.C:
			e.Lock()
			if e.closed {
				e.Unlock()
				return
			}
			if e.code != "" && now.After(e.expires) {
				e.clearCode()
			}
			e.tryReconnect(now)
			if !e.canAccept() && !e.picking && len(e.links) > 0 && !e.active() {
				e.idleStop()
			}
			for id, s := range e.cfg.Shares {
				if s.Until > 0 && s.Until <= clock() {
					e.revoke(id)
				}
			}
			for id, n := range e.nearby {
				if now.Sub(n.seen) > 15*time.Second {
					delete(e.nearby, id)
				}
			}
			for id, at := range e.seen {
				if now.Sub(at) > 3*time.Minute {
					delete(e.seen, id)
				}
			}
			for id, a := range e.attempts {
				if len(a) == 0 || now.Sub(a[len(a)-1]) > time.Minute {
					delete(e.attempts, id)
				}
			}
			for id, l := range e.links {
				if l.State == "ready" {
					e.checkLink(l, now)
					continue
				}
				if l.State == "connecting" && now.Sub(l.since) > 35*time.Second || l.State == "check" && now.Sub(l.since) > 2*time.Minute {
					e.drop(id, "连接超时，请检查两端网络与辅助服务")
				}
			}
			for id, r := range e.runs {
				if task := e.cfg.Tasks[id]; task != nil {
					r.speed = max(0, task.Done-r.prev)
					r.prev = task.Done
					if now.Sub(r.last) > 90*time.Second && task.State == "moving" {
						e.pause(task, "连接长时间没有进度", true)
					}
					if now.Sub(r.last) > 3*time.Minute && task.State == "waiting" {
						e.pause(task, "等待对方超时，请尝试恢复", true)
					}
					if now.Sub(r.last) > 30*time.Minute && task.State == "checking" {
						e.pause(task, "校验应答超时，请尝试恢复", true)
					}
				}
			}
			if e.dirty && now.Sub(e.lastSave) > 3*time.Second {
				e.save()
			}
			e.Unlock()
		}
	}
}
func (e *Engine) status() M {
	peers := []Device{}
	for _, d := range e.cfg.Peers {
		if !d.Hidden || d.Paired {
			cp := *d
			cp.Pub = ""
			peers = append(peers, cp)
		}
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].Last > peers[j].Last })
	shares := []Share{}
	for _, s := range e.cfg.Shares {
		shares = append(shares, *s)
	}
	sort.Slice(shares, func(i, j int) bool { return shares[i].ID < shares[j].ID })
	nearby := []Nearby{}
	for _, n := range e.nearby {
		n.Code = ""
		nearby = append(nearby, n)
	}
	sort.Slice(nearby, func(i, j int) bool { return nearby[i].ID < nearby[j].ID })
	links := []M{}
	for _, l := range e.links {
		links = append(links, M{"ID": l.ID, "Name": l.Name, "Service": l.Service, "Check": l.Check, "State": l.State, "Reason": l.Reason, "Path": l.Path, "Temporary": l.Temporary, "Local": l.Local, "Remote": l.Remote, "Initiator": l.Initiator, "Request": l.request, "List": l.list, "Nav": l.nav, "Browsing": l.browsing, "Loading": l.loading})
	}
	sort.Slice(links, func(i, j int) bool { return links[i]["ID"].(string) < links[j]["ID"].(string) })
	tasks := []M{}
	for _, t := range e.cfg.Tasks {
		var speed int64
		if r := e.runs[t.ID]; r != nil {
			speed = r.speed
		}
		tasks = append(tasks, M{"ID": t.ID, "Name": t.Name, "Peer": t.Peer, "State": t.State, "Reason": t.Reason, "Done": t.Done, "Size": t.Size, "At": t.At, "Send": t.Send, "Pull": t.Pull, "Speed": speed, "Saved": t.Path, "SavedName": t.SavedName})
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i]["At"].(int64) > tasks[j]["At"].(int64) })
	active, waiting := e.counts()
	return M{"ID": e.id, "Config": e.cfg.Config, "Devices": peers, "Links": links, "Nearby": nearby, "Shares": shares, "Tasks": tasks, "Online": e.online, "Code": e.code, "Expires": e.expires.UnixMilli(), "Notice": e.notice, "Seq": e.seq, "Cell": e.cell, "Active": active, "Waiting": waiting, "Foreground": e.foreground, "Address": e.address}
}
func (e *Engine) counts() (active, waiting int) {
	for _, t := range e.cfg.Tasks {
		if activeTask(t) {
			active++
		}
		if t.State == "accept" || t.State == "mobile" {
			waiting++
		}
	}
	for _, l := range e.links {
		if l.request || l.State == "check" && !l.Local {
			waiting++
		}
	}
	return
}
func (e *Engine) display(id string) string {
	if d := e.cfg.Peers[id]; d != nil {
		if d.Note != "" {
			return d.Note
		}
		return d.Name
	}
	return id
}
func (e *Engine) protect(data []byte, open bool) ([]byte, error) {
	if e.host == nil {
		return data, nil
	}
	op := "seal"
	if open {
		op = "unseal"
	}
	v, err := e.host(op, M{"data": base64.StdEncoding.EncodeToString(data)})
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(v)
}
func (e *Engine) String() string { return fmt.Sprintf("%s (%s)", e.cfg.Config.Name, e.id) }
func (e *Engine) dbPath() string { return filepath.Join(e.dir, "lantern.db") }
