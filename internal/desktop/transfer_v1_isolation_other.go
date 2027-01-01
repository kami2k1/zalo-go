//go:build !windows || !amd64

package desktop

import "os/exec"

// The installed native V1 reader is restricted to Windows x64. Other
// platforms still use the private directory mode for local test fixtures.
func protectV1Directory(string) error { return nil }

func bindV1Child(*exec.Cmd) (func(), error) { return nil, errV1ReaderUnavailable }
