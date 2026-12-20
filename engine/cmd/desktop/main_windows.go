// The engine is a private stdio child, not a local HTTP service.
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	lantern "lanternshare"
	"os"
	"path/filepath"
	"unsafe"
)

func protect(op string, v lantern.M) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(v["data"].(string))
	if err != nil || len(raw) == 0 {
		return "", fmt.Errorf("invalid key")
	}
	b := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	if op == "seal" {
		err = windows.CryptProtectData(&b, nil, nil, 0, nil, 1, &out)
	} else {
		err = windows.CryptUnprotectData(&b, nil, nil, 0, nil, 1, &out)
	}
	if err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(out.Data))))
	return base64.StdEncoding.EncodeToString(unsafe.Slice(out.Data, int(out.Size))), nil
}
func main() {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "LanternShare")
	dest := filepath.Join(home, "Downloads", "灯传")
	if d, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		dest = filepath.Join(d, "灯传")
	}
	if override := os.Getenv("LANTERN_PROFILE"); override != "" && filepath.IsAbs(override) {
		dir = override
		dest = filepath.Join(dir, "received")
	}
	name, _ := os.Hostname()
	e, err := lantern.New(dir, name, dest, protect)
	if err != nil {
		json.NewEncoder(os.Stdout).Encode(lantern.M{"error": "启动失败，请确认未重复运行。" + err.Error()})
		return
	}
	defer e.Close()
	s := bufio.NewScanner(os.Stdin)
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		fmt.Println(e.Call(s.Text()))
	}
}
