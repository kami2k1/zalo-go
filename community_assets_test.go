package main

import (
	"strings"
	"testing"
)

func requireLocalAsset(t *testing.T, path string) {
	t.Helper()
	f, err := files.Open("assets/" + path)
	if err != nil {
		t.Skipf("optional local asset %s is required, see docs/LOCAL-ASSETS.md", path)
	}
	f.Close()
}

func TestCommunityBuildWithoutLocalResources(t *testing.T) {
	for _, name := range fontFiles {
		if ft, err := parseFont(name); err != nil || ft == nil {
			t.Fatalf("font %s: %v", name, err)
		}
	}
	if wordmark().Bounds().Empty() || notifBuiltinAvatar(notifAvatarZaloLogo, 52) == nil {
		t.Fatal("missing offline branding")
	}
	if len(libzprotoWasmBytes) == 0 {
		if _, err := NewZProtoSyncEngine(t.Context()); err == nil || !strings.Contains(err.Error(), "LOCAL-ASSETS.md") {
			t.Fatalf("missing dependency should identify setup guide: %v", err)
		}
	}
}
