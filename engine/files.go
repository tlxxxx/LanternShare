package lantern

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func uri(p string) bool { return strings.HasPrefix(p, "content://") }
func (e *Engine) documentGrants() map[string]int {
	const read, write = 1, 2
	paths := map[string]int{}
	include := func(p string, flags int) {
		if uri(p) {
			paths[p] |= flags
		}
	}
	include(e.cfg.Config.Folder, read|write)
	for _, s := range e.cfg.Shares {
		include(s.Path, read)
	}
	for _, t := range e.cfg.Tasks {
		if terminal(t) {
			continue
		}
		if !t.Send {
			include(t.Root, read|write)
		} else if t.Scope == "" {
			include(t.Path, read)
		}
	}
	return paths
}
func safeName(n string) bool {
	if n == "" || len(n) > 240 || !utf8.ValidString(n) || clean(n, 240) != n || strings.TrimRight(n, ". ") != n || n == "." || n == ".." || strings.ContainsAny(n, "\\/:*?\"<>|") || !filepath.IsLocal(n) {
		return false
	}
	stem := strings.ToUpper(strings.Split(n, ".")[0])
	switch stem {
	case "NUL", "CON", "PRN", "AUX", "CLOCK$", "CONIN$", "CONOUT$":
		return false
	}
	if len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9' {
		return false
	}
	return true
}
func (e *Engine) hostOp(op string, v M) (string, error) {
	if e.host == nil {
		return "", fail("当前平台不支持此操作")
	}
	return e.host(op, v)
}
func (e *Engine) folderName(p string) (string, error) {
	if uri(p) {
		return e.hostOp("folder", M{"path": p})
	}
	f, err := os.Lstat(p)
	if err != nil || !f.IsDir() || f.Mode()&os.ModeSymlink != 0 || !filepath.IsAbs(p) || filepath.Dir(p) == p {
		return "", fail("请选择可读取的普通子文件夹")
	}
	return filepath.Base(p), nil
}
func fileVersion(file *os.File, st os.FileInfo, shared bool) (string, error) {
	stamp, err := fileStamp(file, shared)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", stamp, st.Size(), st.ModTime().UnixNano())))), nil
}
func openSharedRoot(path, expected string) (*os.Root, string, error) {
	if !filepath.IsAbs(path) || filepath.Dir(path) == path {
		return nil, "", fail("共享目录无效")
	}
	for current := filepath.Clean(path); filepath.Dir(current) != current; current = filepath.Dir(current) {
		st, err := os.Lstat(current)
		if err != nil || !st.IsDir() || specialFile(st) {
			return nil, "", fail("目录包含链接或不可读取")
		}
	}
	r, err := os.OpenRoot(path)
	if err != nil {
		return nil, "", err
	}
	d, err := r.Open(".")
	if err != nil {
		r.Close()
		return nil, "", err
	}
	stamp, err := fileStamp(d, true)
	d.Close()
	if err != nil || stamp == "" || expected != "" && stamp != expected {
		r.Close()
		return nil, "", fail("共享目录已变化，请重新授权")
	}
	return r, stamp, nil
}
func safeRelative(r *os.Root, path string) bool {
	if !filepath.IsLocal(path) {
		return false
	}
	p := ""
	for _, part := range strings.Split(filepath.Clean(path), string(os.PathSeparator)) {
		p = filepath.Join(p, part)
		st, err := r.Lstat(p)
		if err != nil || specialFile(st) {
			return false
		}
	}
	return true
}
func excludedLink(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".lnk", ".url", ".scf", ".website":
		return true
	}
	return false
}
func (e *Engine) source(p string) (item, error) {
	if uri(p) {
		var v item
		s, err := e.hostOp("source", M{"path": p})
		if err != nil {
			return v, err
		}
		if json.Unmarshal([]byte(s), &v) != nil || v.Size < 0 || !safeName(v.Name) {
			return v, fail("不支持此文件名或大小未知")
		}
		v.Path = p
		return v, nil
	}
	f, err := os.Lstat(p)
	if err != nil || !f.Mode().IsRegular() || !safeName(f.Name()) || !filepath.IsAbs(p) {
		return item{}, fail("请选择可读取的普通文件")
	}
	file, err := os.Open(p)
	if err != nil {
		return item{}, fail("文件不可读，请检查权限")
	}
	defer file.Close()
	version, err := fileVersion(file, f, false)
	if err != nil {
		return item{}, err
	}
	return item{Entry: Entry{Name: f.Name(), Size: f.Size()}, Root: filepath.Dir(p), Path: f.Name(), Version: version}, nil
}
func (e *Engine) children(root, relative, stamp string) ([]item, error) {
	if uri(root) {
		s, err := e.hostOp("children", M{"root": root, "path": relative})
		if err != nil {
			return nil, err
		}
		var a []item
		if json.Unmarshal([]byte(s), &a) != nil {
			return nil, fail("无法读取目录")
		}
		return a, nil
	}
	if stamp == "" {
		return nil, fail("请重新开放此目录")
	}
	r, _, err := openSharedRoot(root, stamp)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if !safeRelative(r, relative) {
		return nil, fail("目录位置已改变")
	}
	d, err := r.Open(relative)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	list, err := d.ReadDir(2001)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(list) > 2000 {
		return nil, fail("目录条目过多，请改为共享子目录")
	}
	var out []item
	for _, file := range list {
		if file.Type()&os.ModeSymlink != 0 || !safeName(file.Name()) || excludedLink(file.Name()) || strings.HasPrefix(file.Name(), ".lantern-stage-") {
			continue
		}
		path := filepath.Join(relative, file.Name())
		f, err := r.Lstat(path)
		if err != nil || specialFile(f) || !f.IsDir() && !f.Mode().IsRegular() {
			continue
		}
		var version string
		if !f.IsDir() {
			handle, err := r.Open(path)
			if err != nil {
				continue
			}
			version, err = fileVersion(handle, f, true)
			handle.Close()
			if err != nil {
				continue
			}
		}
		out = append(out, item{Entry: Entry{Name: file.Name(), Size: f.Size(), Dir: f.IsDir()}, Path: path, Stamp: stamp, Version: version})
	}
	return out, nil
}
func (e *Engine) openSource(t *Task) (*os.File, error) {
	if uri(t.Path) {
		raw, err := e.hostOp("open", M{"path": t.Path, "root": t.Root, "version": t.Version})
		if err != nil {
			return nil, err
		}
		fd, err := strconv.Atoi(raw)
		if err != nil || fd < 0 {
			return nil, fail("来源没有有效文件句柄")
		}
		return os.NewFile(uintptr(fd), t.Name), nil
	}
	var r *os.Root
	var err error
	if t.Scope != "" {
		if t.RootStamp == "" || excludedLink(t.Path) {
			return nil, fail("分享需要重新授权")
		}
		r, _, err = openSharedRoot(t.Root, t.RootStamp)
	} else {
		r, err = os.OpenRoot(t.Root)
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if !filepath.IsLocal(t.Path) {
		return nil, fail("无效相对路径")
	}
	// Recheck each component at use time. Root.Open also enforces containment
	// during a concurrent path change.
	if !safeRelative(r, t.Path) {
		return nil, fail("文件位置已改变")
	}
	f, err := r.Open(t.Path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, fail("文件已不可读")
	}
	version, err := fileVersion(f, st, t.Scope != "")
	if err != nil || version != t.Version {
		f.Close()
		return nil, fail("源文件已变化，请重新发送")
	}
	return f, nil
}
func (e *Engine) partPath(t *Task) string { return filepath.Join(e.dir, "partial", t.Part+".part") }

// Synchronized checkpoints on disk may be newer than the batched database
// update after a process kill. Never trust a partial tail or a different task.
// The complete file must still pass the full hash before it can be published.
func (e *Engine) recoverPartial(t *Task) {
	if t.Send || !validToken(t.Part) || (t.State != "moving" && t.State != "checking" && t.State != "saving") {
		return
	}
	st, err := os.Lstat(e.partPath(t))
	if err != nil || !st.Mode().IsRegular() || st.Size() > t.Size {
		return
	}
	n := st.Size()
	if n < t.Size {
		n -= n % (512 << 10)
	}
	if n > t.Done && t.Metered {
		e.cfg.Config.Down += n - t.Done
	}
	t.Done = n
}
func (e *Engine) partial(t *Task) (*os.File, error) {
	if !validToken(t.Part) {
		t.Part = token()
	}
	p := e.partPath(t)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, fail("临时文件不可写")
	}
	t.Done = min(t.Done, st.Size(), t.Size)
	if err = f.Truncate(t.Done); err != nil {
		f.Close()
		return nil, err
	}
	if _, err = f.Seek(t.Done, 0); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// The saved name belongs to this device. Do not overwrite the wire name
// needed for a duplicate completion acknowledgement after reconnect.
func (e *Engine) savedFilename(result, original string) string {
	if !uri(result) {
		return filepath.Base(result)
	}
	raw, err := e.hostOp("source", M{"path": result})
	var entry Entry
	if err == nil && json.Unmarshal([]byte(raw), &entry) == nil && entry.Name != "" {
		return clean(entry.Name, 255)
	}
	return original
}
func (e *Engine) commit(t *Task) (string, error) {
	src := e.partPath(t)
	if uri(t.Root) || t.Root == "downloads" {
		path, err := e.hostOp("commit", M{"path": src, "root": t.Root, "name": t.Name, "size": t.Size})
		if err == nil {
			os.Remove(src)
		}
		return path, err
	}
	if err := os.MkdirAll(t.Root, 0700); err != nil {
		return "", err
	}
	dir, err := os.OpenRoot(t.Root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	ext := filepath.Ext(t.Name)
	base := strings.TrimSuffix(t.Name, ext)
	var staged string
	defer func() {
		if staged != "" {
			dir.Remove(staged)
		}
	}()
	for i := 0; i < 10000; i++ {
		name := t.Name
		if i != 0 {
			name = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		dest := filepath.Join(t.Root, name)
		if staged == "" {
			if err := os.Link(src, dest); err == nil {
				os.Remove(src)
				return dest, nil
			} else if os.IsExist(err) {
				continue
			}
			// A cross-volume copy must never expose a half-written final file.
			tmp := ".lantern-stage-" + token() + ".part"
			f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return "", err
			}
			staged = tmp
			in, err := os.Open(src)
			if err == nil {
				var n int64
				n, err = io.Copy(f, in)
				in.Close()
				if n != t.Size {
					err = fail("保存的文件不完整")
				}
			}
			if err == nil {
				err = f.Sync()
			}
			if er := f.Close(); err == nil {
				err = er
			}
			if err != nil {
				return "", err
			}
		}
		err := publishStaged(filepath.Join(t.Root, staged), dest)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		staged = ""
		os.Remove(src)
		return dest, nil
	}
	return "", fail("同名文件过多")
}
func (e *Engine) shareOK(l *link, s *Share) bool {
	if l == nil || l.State != "ready" || s == nil || s.Peer != l.ID || s.Until != 0 && s.Until <= time.Now().UnixMilli() {
		return false
	}
	if s.Session != "" {
		return s.Session == l.Key
	}
	return e.direct(l)
}
func (e *Engine) canRead(l *link) bool {
	return l != nil && (l.allowed || e.direct(l) && e.cfg.Peers[l.ID].Read)
}
func (e *Engine) revoke(id string) {
	s := e.cfg.Shares[id]
	if s == nil {
		return
	}
	delete(e.cfg.Shares, id)
	if l := e.links[s.Peer]; l != nil {
		for key, v := range l.entries {
			if v.Scope == id {
				delete(l.entries, key)
			}
		}
		anyLeft := false
		for _, other := range e.cfg.Shares {
			if e.shareOK(l, other) {
				anyLeft = true
				break
			}
		}
		if anyLeft {
			e.send(l, msg{Op: "changed"})
		} else {
			l.allowed = false
			l.request = false
			e.send(l, msg{Op: "locked", Name: "对方已撤销授权或授权已到期"})
		}
	}
	for _, t := range e.cfg.Tasks {
		if t.Send && t.Scope == id && !terminal(t) {
			e.cancelTask(t)
		}
	}
	e.save()
}
func (e *Engine) lockAccess(l *link) {
	l.allowed = false
	l.request = false
	l.entries = map[string]item{}
	for _, t := range e.cfg.Tasks {
		if t.Send && t.Scope != "" && t.Peer == l.ID && !terminal(t) {
			e.pause(t, "共享权限已变化", true)
		}
	}
	e.send(l, msg{Op: "locked", Name: "共享权限已变化，请重新请求"})
}
