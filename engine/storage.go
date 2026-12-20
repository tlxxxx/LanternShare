//go:build !android

package lantern

import (
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	_ "modernc.org/sqlite"
	"time"
)

type storage struct{ *sql.DB }

func (e *Engine) load() error {
	db, err := sql.Open("sqlite", e.dbPath())
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA busy_timeout=3000; PRAGMA locking_mode=EXCLUSIVE; CREATE TABLE IF NOT EXISTS local(id INTEGER PRIMARY KEY, state BLOB NOT NULL)"); err != nil {
		db.Close()
		return err
	}
	e.db = &storage{db}
	ok := false
	defer func() {
		if !ok {
			db.Close()
		}
	}()
	var seed []byte
	err = db.QueryRow("SELECT state FROM local WHERE id=1").Scan(&seed)
	if errors.Is(err, sql.ErrNoRows) {
		_, key, er := ed25519.GenerateKey(rand.Reader)
		if er != nil {
			return er
		}
		sealed, er := e.protect(key.Seed(), false)
		if er != nil {
			return er
		}
		if _, er = db.Exec("INSERT INTO local VALUES (1,?)", sealed); er != nil {
			return er
		}
		e.priv = key
	} else {
		if err != nil {
			return err
		}
		plain, er := e.protect(seed, true)
		if er != nil || len(plain) != 32 {
			return fail("无法读取设备凭据，未覆盖原身份")
		}
		e.priv = ed25519.NewKeyFromSeed(plain)
	}
	var state []byte
	err = db.QueryRow("SELECT state FROM local WHERE id=2").Scan(&state)
	if err == nil {
		if json.Unmarshal(state, &e.cfg) != nil || e.cfg.Peers == nil || e.cfg.Tasks == nil || e.cfg.Shares == nil {
			return fail("本地记录损坏，未覆盖原数据")
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ok = true
	return nil
}
func (e *Engine) save() {
	raw, err := json.Marshal(e.cfg)
	if err == nil {
		_, err = e.db.Exec("INSERT OR REPLACE INTO local VALUES (2,?)", raw)
	}
	if err != nil {
		e.dirty = true
		e.info("保存设置失败，请检查本机磁盘空间")
		return
	}
	e.dirty = false
	e.lastSave = time.Now()
}
