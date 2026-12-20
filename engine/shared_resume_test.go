package lantern

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func approveRead(t *testing.T, owner, reader *Engine) Entry {
	t.Helper()
	call(t, reader, M{"Op": "browse", "ID": owner.id})
	wait(t, owner, func() bool { return owner.links[reader.id].request })
	call(t, owner, M{"Op": "read", "ID": reader.id, "Action": "yes"})
	var root Entry
	wait(t, reader, func() bool {
		list := reader.links[owner.id].list
		if len(list) != 1 || !list[0].Dir {
			return false
		}
		root = list[0]
		return true
	})
	return root
}

// Exercise the same browse / fetch path as the Android UI.
func startSharedDownload(t *testing.T, owner, reader *Engine, src string) string {
	t.Helper()
	pair(t, reader, owner, false)
	call(t, owner, M{"Op": "device", "ID": reader.id, "Direct": true})
	call(t, owner, M{"Op": "share", "ID": reader.id, "Path": filepath.Dir(src), "Minutes": 5})
	root := approveRead(t, owner, reader)
	call(t, reader, M{"Op": "browse", "ID": owner.id, "Entry": root.ID, "Name": root.Name})
	var file Entry
	wait(t, reader, func() bool {
		list := reader.links[owner.id].list
		if len(list) != 1 || list[0].Dir {
			return false
		}
		file = list[0]
		return true
	})
	call(t, reader, M{"Op": "fetch", "ID": owner.id, "Entry": file.ID})
	call(t, reader, M{"Op": "closeBrowse", "ID": owner.id})
	id := transferID(t, reader, "moving")
	wait(t, reader, func() bool { return reader.cfg.Tasks[id].Done >= 512<<10 })
	return id
}

// A paired device may reconnect without a prompt but still need fresh
// consent to read. The reader must be able to retry after that approval.
func TestSharedDownloadReapproval(t *testing.T) {
	owner, reader := app(t, "共享端"), app(t, "下载端")
	src := fixture(t, (16<<20)+17)
	id := startSharedDownload(t, owner, reader, src)
	reader.Lock()
	reader.drop(owner.id, "连接中断")
	checkpoint, size := reader.cfg.Tasks[id].Done, reader.cfg.Tasks[id].Size
	reader.Unlock()
	if checkpoint >= size {
		t.Fatal("download finished before interruption")
	}
	wait(t, owner, func() bool { return noLink(owner, reader.id) })
	dialPair(t, reader, owner)
	ready(t, reader, owner)
	taskAction(t, reader, id, "resume")
	wait(t, reader, func() bool { return reader.cfg.Tasks[id].State == "paused" })
	reader.Lock()
	progress, hint := reader.cfg.Tasks[id].Done, reader.cfg.Tasks[id].Reason
	reader.Unlock()
	if progress != checkpoint {
		t.Fatal("data received before read approval", progress, checkpoint)
	}
	if !strings.Contains(hint, "对方共享") {
		t.Fatal("missing instructions for reapproval", hint)
	}
	approveRead(t, owner, reader)
	call(t, reader, M{"Op": "closeBrowse", "ID": owner.id})
	taskAction(t, reader, id, "resume")
	wait(t, reader, func() bool { return reader.cfg.Tasks[id].State != "waiting" })
	reader.Lock()
	state, reason := reader.cfg.Tasks[id].State, reader.cfg.Tasks[id].Reason
	reader.Unlock()
	if state == "paused" {
		t.Fatal("reader cannot continue after approval:", reason)
	}
	transferID(t, reader, "done")
	transferID(t, owner, "done")
	reader.Lock()
	dest, count := reader.cfg.Tasks[id].Path, len(reader.cfg.Tasks)
	reader.Unlock()
	if count != 1 || checksum(t, src) != checksum(t, dest) {
		t.Fatal("duplicate or corrupt download")
	}
}

func TestSharedDownloadGrantEnds(t *testing.T) {
	for _, mode := range []string{"revoke", "expire"} {
		t.Run(mode, func(t *testing.T) {
			owner, reader := app(t, "共享端"), app(t, "下载端")
			id := startSharedDownload(t, owner, reader, fixture(t, 16<<20))
			taskAction(t, reader, id, "pause")
			wait(t, owner, func() bool { return owner.cfg.Tasks[id].State == "paused" })
			reader.Lock()
			task := *reader.cfg.Tasks[id]
			part := reader.partPath(&task)
			reader.Unlock()
			if _, err := os.Stat(part); err != nil {
				t.Fatal("missing checkpoint before grant ended", err)
			}
			owner.Lock()
			scope := owner.cfg.Tasks[id].Scope
			if mode == "expire" {
				owner.cfg.Shares[scope].Until = clock() - 1
			}
			owner.Unlock()
			if mode == "revoke" {
				call(t, owner, M{"Op": "revoke", "ID": scope})
			}
			wait(t, reader, func() bool { return reader.cfg.Tasks[id].State == "cancelled" })
			for _, e := range []*Engine{owner, reader} {
				if !strings.Contains(e.Call(pack(M{"Op": "task", "ID": id, "Action": "resume"})), "error") {
					t.Fatal("cancelled download resumed")
				}
			}
			for _, path := range []string{part, filepath.Join(task.Root, task.Name)} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("unexpected partial or completed download", path, err)
				}
			}
		})
	}
}
