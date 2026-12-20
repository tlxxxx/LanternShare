//go:build linux

package lantern

import "golang.org/x/sys/unix"

func publishStaged(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
