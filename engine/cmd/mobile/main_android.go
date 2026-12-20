package main

/*
#include <jni.h>
#include <stdlib.h>
extern char* lantern_host(const char *body);
*/
import "C"

import (
	"encoding/json"
	"fmt"
	lantern "lanternshare"
	"sync"
	"unsafe"
)

var engine *lantern.Engine
var lock sync.Mutex

func host(op string, v lantern.M) (string, error) {
	v["op"] = op
	b, _ := json.Marshal(v)
	s := C.CString(string(b))
	defer C.free(unsafe.Pointer(s))
	data := C.lantern_host(s)
	if data == nil {
		return "", fmt.Errorf("系统文件服务不可用")
	}
	defer C.free(unsafe.Pointer(data))
	var res struct{ Data, Error string }
	if json.Unmarshal([]byte(C.GoString(data)), &res) != nil {
		return "", fmt.Errorf("系统响应无效")
	}
	if res.Error != "" {
		return "", fmt.Errorf("%s", res.Error)
	}
	return res.Data, nil
}

//export lantern_run
func lantern_run(j *C.char) (answer *C.char) {
	lock.Lock()
	defer lock.Unlock()
	defer func() {
		if recover() != nil {
			answer = C.CString("{\"error\":\"本机服务异常\"}")
		}
	}()
	raw := C.GoString(j)
	if engine == nil {
		var init struct{ Dir, Name, Folder string }
		if json.Unmarshal([]byte(raw), &init) != nil || init.Dir == "" {
			return C.CString("{\"error\":\"引擎未初始化\"}")
		}
		var err error
		engine, err = lantern.New(init.Dir, init.Name, init.Folder, host)
		if err != nil {
			b, _ := json.Marshal(lantern.M{"error": err.Error()})
			return C.CString(string(b))
		}
		return C.CString("{\"ok\":true}")
	}
	return C.CString(engine.Call(raw))
}
func main() {}
