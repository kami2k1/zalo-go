package desktop

import (
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func selectedAlbumFixture(t *testing.T) inbox.Message {
	t.Helper()
	m := syntheticCard(inbox.MsgTypePhotoGroup, `{"items":[
  {"msgId":"51","msgType":2,"message":{"fileName":"one.jpg","normalUrl":"https://photo.zadn.vn/a.jpg","hdUrl":"https://photo.zadn.vn/ha.jpg"}},
  {"msgId":"52","msgType":20,"href":"https://photo.zadn.vn/recalled.jpg"},
  {"msgId":"53","msgType":-27,"href":"https://photo.zadn.vn/deleted.jpg"},
  {"msgId":"54","msgType":18,"message":{"href":"https://photo.zadn.vn/b.mp4","thumb":"https://photo.zadn.vn/p.jpg"}},
  {"msgId":"55","msgType":"chat.photo","isExpired":1,"href":"https://photo.zadn.vn/expired.jpg"},
  {"msgId":"56","thumb":"https://photo.zadn.vn/small.jpg"}
 ]}`)
	m.ThreadID = "u400"
	return m
}

func TestAlbumDownloadMenuWithoutParentURL(t *testing.T) {
	setupPhotoActionProbe(t)
	m := selectedAlbumFixture(t)
	c := m.Card()
	if len(c.Items) != 6 {
		t.Fatalf("album lost positions: %d", len(c.Items))
	}
	if c.Items[0].HDURL != "https://photo.zadn.vn/ha.jpg" || c.Items[3].URL != "https://photo.zadn.vn/b.mp4" {
		t.Errorf("nested URLs were discarded")
	}
	if !canSaveMedia(m, false, time.Now().UnixMilli()) {
		t.Error("album with eligible children has no save action")
	}
	if canSaveMedia(m, true, time.Now().UnixMilli()) {
		t.Error("sharing restriction ignored")
	}
	for _, i := range []int{1, 2, 4} {
		if _, ok := buildPhotoEntry(m, i); ok {
			t.Errorf("unavailable album item %d can still be opened", i)
		}
	}
	s := &messageSelection{thread: "u400", items: map[string]inbox.Message{m.ID: m}}
	if !s.hasDownloadableMedia() {
		t.Error("album disabled in multi-selection")
	}
	messageMenu(m, 320, 360)
	if !menusHasLabel("Lưu 2 ảnh/video về máy") {
		t.Errorf("missing album download action, got %v", menusLabels())
	}
}

func TestAlbumDownloadThumbCannotStandInForOriginal(t *testing.T) {
	setupPhotoActionProbe(t)
	m := syntheticCard(inbox.MsgTypePhotoGroup, `{"thumb":"https://photo.zadn.vn/cover.jpg","items":[{"thumb":"https://photo.zadn.vn/t.jpg"},{"msgType":"chat.undo","href":"https://photo.zadn.vn/deleted.jpg"}]}`)
	m.ThreadID = "u400"
	if canSaveMedia(m, false, time.Now().UnixMilli()) {
		t.Fatal("cover exposed as the entire album")
	}
}

func TestAlbumDownloadTombstoneKeepsSlotAndDefaultFocus(t *testing.T) {
	setupPhotoActionProbe(t)
	m := syntheticCard(inbox.MsgTypePhotoGroup, `{"message":[null,
		{"msgType":20,"href":"https://photo.zadn.vn/recalled.jpg"},
		{"msgType":"webchat","href":"https://photo.zadn.vn/text.jpg"},
		{"msgType":11,"msgId":9007199254740993857,"content":{"params":"{\"hdUrl\":\"https://photo.zadn.vn/available.jpg\"}"}},
		{"msgType":18,"expiredTime":1650000000,"href":"https://photo.zadn.vn/expired.mp4"}
	]}`)
	m.ThreadID = "u400"
	if e, ok := buildPhotoEntry(m, -1); !ok || e.itemIndex != 3 || e.hdURL != "https://photo.zadn.vn/available.jpg" {
		t.Errorf("group failed to focus first available image, got index=%d ok=%v", e.itemIndex, ok)
	}
	for _, idx := range []int{0, 1, 2, 4, 5} {
		if _, ok := buildPhotoEntry(m, idx); ok {
			t.Errorf("explicit invalid child %d reopened a different item", idx)
		}
	}
	if files := messageDownloadFiles(m, false, time.Now().UnixMilli()); len(files) != 1 || files[0].itemIndex != 3 || files[0].itemID != "9007199254740993857" {
		t.Errorf("group has %d eligible items, expected only index 3", len(files))
	}
}
