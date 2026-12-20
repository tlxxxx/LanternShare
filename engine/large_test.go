package lantern

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func checksum(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// The opt-in integration test needs at least 14 GiB of free temporary space.
func TestLargeBidirectional(t *testing.T) {
	if os.Getenv("LANTERN_BIG_TEST") != "1" {
		t.Skip("set LANTERN_BIG_TEST=1, use -timeout 35m")
	}
	a, b := app(t, "大文件电脑甲"), app(t, "大文件电脑乙")
	pair(t, a, b, false)
	const size = int64(4<<30) + 72113
	src := filepath.Join(t.TempDir(), "跨越 4GiB.bin")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(size); err != nil {
		f.Close()
		t.Fatal(err)
	}
	for off := int64(0); off < size-64; off += 1 << 20 {
		if _, err = f.WriteAt([]byte(fmt.Sprintf("block %d", off)), off); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if _, err = f.WriteAt([]byte("end!"), size-4); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	want := checksum(t, src)
	t.Log("bytes", size, "SHA256", want)
	for i, p := range [][2]*Engine{{a, b}, {b, a}} {
		x, y := p[0], p[1]
		push(t, x, y, src)
		id := transferID(t, y, "accept")
		taskAction(t, y, id, "accept")
		start := time.Now()
		var maxAlloc uint64
		last := int64(-1)
		for {
			y.Lock()
			task := *y.cfg.Tasks[id]
			y.Unlock()
			if task.State == "done" {
				src = task.Path
				break
			}
			if task.State == "paused" || task.State == "cancelled" {
				t.Fatal(task.State, task.Reason)
			}
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			maxAlloc = max(maxAlloc, m.HeapAlloc)
			if task.Done/(512<<20) > last {
				last = task.Done / (512 << 20)
				t.Log("leg", i+1, "MiB", task.Done>>20, "heap MiB", m.HeapAlloc>>20)
			}
			time.Sleep(300 * time.Millisecond)
		}
		wait(t, x, func() bool { return x.cfg.Tasks[id].State == "done" })
		elapsed := time.Since(start)
		got := checksum(t, src)
		if want != got {
			t.Fatal("wrong checksum", got)
		}
		t.Logf("leg %d verified, elapsed=%s  %.2f MiB/s  sampled Go heap peak %d MiB", i+1, elapsed, float64(size)/elapsed.Seconds()/1048576, maxAlloc>>20)
	}
}
