package lantern

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"time"
)

type storage struct{ grants string }

func (s *storage) Close() {}
func (e *Engine) load() error {
	e.db = &storage{}
	val, err := e.hostOp("dbRead", M{"id": 1})
	if err != nil {
		return err
	}
	if val == "" {
		_, key, er := ed25519.GenerateKey(rand.Reader)
		if er != nil {
			return er
		}
		raw, er := e.protect(key.Seed(), false)
		if er != nil {
			return er
		}
		if _, er = e.hostOp("dbWrite", M{"id": 1, "value": b64.EncodeToString(raw)}); er != nil {
			return er
		}
		e.priv = key
	} else {
		seed, er := b64.DecodeString(val)
		if er != nil {
			return er
		}
		plain, er := e.protect(seed, true)
		if er != nil || len(plain) != 32 {
			return fail("无法读取设备凭据")
		}
		e.priv = ed25519.NewKeyFromSeed(plain)
	}
	state, err := e.hostOp("dbRead", M{"id": 2})
	if err != nil {
		return err
	}
	if state != "" {
		if json.Unmarshal([]byte(state), &e.cfg) != nil || e.cfg.Peers == nil || e.cfg.Tasks == nil || e.cfg.Shares == nil {
			return fail("本地数据异常")
		}
	}
	return nil
}
func (e *Engine) save() {
	_, err := e.hostOp("dbWrite", M{"id": 2, "value": pack(e.cfg)})
	if err != nil {
		e.info("保存失败，请检查空间")
		e.dirty = true
		return
	}
	e.dirty = false
	e.lastSave = time.Now()
	// A picker result alone is never a permanent read permission. Keep only
	// grants still required for a destination, approved share or pending task.
	paths := e.documentGrants()
	key := pack(paths)
	if e.db.grants != key {
		result, err := e.hostOp("grants", M{"paths": paths})
		if err == nil && result == "OK" {
			e.db.grants = key
		}
	}
}
