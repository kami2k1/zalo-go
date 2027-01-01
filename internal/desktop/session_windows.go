package desktop

import (
	"encoding/json"
	"errors"
	"unsafe"

	zalo "github.com/kami2k1/zalo-api"
	"golang.org/x/sys/windows"
)

type windowsProtection struct{}
type protectedDocument struct {
	Version int
	DPAPI   []byte
}

func sessionProtection() zalo.SessionCodec { return windowsProtection{} }
func dpapi(in []byte, seal bool) ([]byte, error) {
	if len(in) == 0 || len(in) > 8<<20 {
		return nil, errors.New("invalid session size")
	}
	src := windows.DataBlob{Size: uint32(len(in)), Data: &in[0]}
	var dst windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	} else {
		err = windows.CryptUnprotectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.Data)))
	mem := unsafe.Slice(dst.Data, dst.Size)
	defer clear(mem)
	return append([]byte(nil), mem...), nil
}
func (windowsProtection) Seal(raw []byte) ([]byte, error) {
	encrypted, err := dpapi(raw, true)
	if err != nil {
		return nil, err
	}
	return json.Marshal(protectedDocument{Version: 1, DPAPI: encrypted})
}
func (windowsProtection) Open(raw []byte) ([]byte, error) {
	var doc protectedDocument
	if json.Unmarshal(raw, &doc) != nil || doc.Version != 1 || len(doc.DPAPI) == 0 {
		return nil, errors.New("invalid protected session")
	}
	return dpapi(doc.DPAPI, false)
}
