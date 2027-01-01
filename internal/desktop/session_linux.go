package desktop

import zalo "github.com/kami2k1/zalo-api"

// Use the core's atomic 0600 file in the per-user 0700 configuration directory.
func sessionProtection() zalo.SessionCodec { return nil }
