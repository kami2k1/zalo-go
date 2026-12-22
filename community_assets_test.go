package main

import (
	"golang.org/x/image/font/sfnt"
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

func TestBundledVietnameseAndMaterialIcons(t *testing.T) {
	var buf sfnt.Buffer
	for _, weight := range []string{"Light", "Regular", "SemiBold", "Bold"} {
		name := "fonts/BeVietnamPro-" + weight + ".ttf"
		if _, err := files.ReadFile("assets/" + name); err != nil {
			t.Fatal(err)
		}
		ft, err := parseFont(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range "Đồng bộ tin nhắn Tiếng Việt ĂÂÊÔƠƯđễựẳằỹỵỡề" {
			g, err := ft.GlyphIndex(&buf, r)
			if err != nil || g == 0 {
				t.Fatalf("%s missing %q: %v", name, r, err)
			}
		}
	}
	ft, err := parseFont("fonts/MaterialIcons-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range materialAliases {
		if id, err := ft.GlyphIndex(&buf, row.glyph); err != nil || id == 0 {
			t.Fatalf("missing icon %s: %v", row.aliases, err)
		}
	}
	for _, name := range []string{"Namecard_24_Line", "TextFormat_24_Line", "icon-outline-bank-card", "Photo_24_Line", "Close_24_Line", "Mic-off_24_Filled", "videocall_btn_end", "icon-outline-sync", "outline-search", "tab-msg", "tab-contact", "videocall_video_off"} {
		if materialIcon(name) == materialIcon("unknown") {
			t.Fatalf("generic fallback for %s", name)
		}
	}
	if materialIcon("icon-outline-bank-card") == materialIcon("Block_24_Line") {
		t.Fatal("bank card action looks like block")
	}
	if materialIcon("videocall_video_off") == materialIcon("videocall_video_on") || materialIcon("Mic_24_Filled") == materialIcon("Mic-off_24_Filled") {
		t.Fatal("mute controls must be distinguishable")
	}
}
