//go:build !windows

package lantern

import (
	"fmt"
	"os"
	"syscall"
)

func specialFile(st os.FileInfo) bool { return st.Mode()&os.ModeSymlink != 0 }
func fileStamp(f *os.File, shared bool) (string, error) {
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || specialFile(st) || shared && !st.IsDir() && s.Nlink > 1 {
		return "", fail("无法确认文件身份")
	}
	return fmt.Sprintf("%x.%x", s.Dev, s.Ino), nil
}
