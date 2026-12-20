package lantern

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func specialFile(st os.FileInfo) bool {
	if st.Mode()&os.ModeSymlink != 0 {
		return true
	}
	info, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return !ok || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// A replaced directory must not inherit a grant. For shared files, reject
// multiple hard links even if one of their names lies within the tree.
func fileStamp(f *os.File, shared bool) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return "", err
	}
	if shared && (info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 && info.NumberOfLinks > 1)) {
		return "", fail("不共享链接文件")
	}
	return fmt.Sprintf("%08x.%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

func publishStaged(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_WRITE_THROUGH)
}
