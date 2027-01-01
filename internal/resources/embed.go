// Package resources embeds the desktop assets with their runtime paths.
package resources

import "embed"

//go:embed assets
var Files embed.FS

//go:embed assets/wasm/libzproto_wasm_bg.wasm
var ZProtoWASM []byte
