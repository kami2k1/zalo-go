package desktop

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Use a real SDL event queue and renderer with local-only messages. The
// timeline and media store intentionally cover different history ranges.
func TestRightPanelMediaNavigationSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	testSocialState(t)
	prevCollapsed := infoCollapsed
	infoCollapsed = map[string]bool{}
	defer func() { infoCollapsed = prevCollapsed }()
	prevLoader, prevVideo, previousPreviews := viewerLoadMoreFn, viewerVideoLauncher, previews
	defer func() { viewerLoadMoreFn, viewerVideoLauncher, previews = prevLoader, prevVideo, previousPreviews }()
	var played string
	loadedTimeline := 0
	viewerLoadMoreFn = func(inbox.Message) bool { loadedTimeline++; return false }
	viewerVideoLauncher = func(_ *photoViewer, m inbox.Message, _ string) { played = m.ID }
	W, H = 1352, 824
	initSDL(true)
	defer shutdown()
	focusMainSDLFixture(t)
	defer closePhoto()
	previews = nil
	live = true
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("700", "Kiểm thử kho ảnh", 5)
	installGroups(s, 1)
	selected = 0
	date := time.Date(2026, 1, 5, 15, 30, 0, 0, time.Local).UnixMilli()
	photo := func(id int) inbox.Message {
		link := fmt.Sprintf("https://photo.zadn.vn/sample-%d.jpg", id)
		return makeP6CTestPhotoMsg(fmt.Sprint(id), "700", "An", link, link, "", "", date+int64(id)*1000)
	}
	video := func(id int) inbox.Message {
		return makeP6CTestVideoMsg(fmt.Sprint(id), "700", "Hà", fmt.Sprintf("https://photo.zadn.vn/poster-%d.jpg", id), fmt.Sprintf("https://video.zadn.vn/movie-%d.mp4", id), "", 5300, date+int64(id)*1000)
	}
	albumData, _ := json.Marshal(map[string]any{"albumId": "album-104", "items": []map[string]string{
		{"thumb": "https://photo.zadn.vn/a.jpg", "href": "https://photo.zadn.vn/aa.jpg"},
		{"thumb": "https://photo.zadn.vn/b.jpg", "href": "https://photo.zadn.vn/bb.jpg"},
	}})
	album := photo(104)
	album.Thumb = ""
	album.Extra = inbox.Metadata(model.Message{MsgID: "104", MsgType: inbox.MsgTypePhotoGroup, RawContent: albumData})
	groups.page = []inbox.Message{photo(111), video(110), photo(109), photo(108), video(107), photo(106), photo(105), album}
	render := func() { scene(); api.RenderPresent(renderer) }
	var mx, my int
	send := func(e [64]byte) {
		t.Helper()
		var v [64]byte
		for api.PollEvent(&v) != 0 {
		}
		if api.PushEvent(&e) != 1 {
			t.Fatalf("SDL_PushEvent: %s", api.GetError())
		}
		for api.PollEvent(&v) != 0 {
			if binary.LittleEndian.Uint32(v[:]) != binary.LittleEndian.Uint32(e[:]) {
				continue
			}
			dirty := false
			if keep, _ := handleLoopEvent(&v, &mx, &my, &dirty); !keep {
				t.Fatal("unexpected quit")
			}
			render()
			return
		}
		t.Fatal("SDL event not delivered")
	}
	clickAt := func(x, y int) { send(makeSDLMouseDownEvent(1, logicalToWindowPx(x), logicalToWindowPx(y))) }
	tap := func(h rightHit) { clickAt(h.x+h.w/2, h.y+h.h/2) }
	key := func(code int) { send(makeSDLKeyDownEvent(code, false)) }
	wheel := func(delta int) {
		mx, my = W-rightW/2, H/2
		var e [64]byte
		binary.LittleEndian.PutUint32(e[:], 0x403)
		binary.LittleEndian.PutUint32(e[20:], uint32(delta))
		send(e)
	}
	findHits := func(w, h int) []rightHit {
		var out []rightHit
		for _, r := range rightPanel.hits {
			if (r.w == w || w < 0) && (r.h == h || h < 0) {
				out = append(out, r)
			}
		}
		return out
	}
	shot := func(name string) {
		if dir := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); dir != "" {
			scene()
			r4SavePNG(t, filepath.Join(dir, name+".png"), r4CaptureRect(t, rr(0, 0, W, H)))
			api.RenderPresent(renderer)
		}
	}
	menu := func(label string) {
		t.Helper()
		lv := rootMenuLevel()
		rows, _, _, _ := layoutLevelRows(lv)
		for _, r := range rows {
			if menuItems[r.idx].label == label {
				clickAt(lv.x+18, r.y+r.h/2)
				return
			}
		}
		t.Fatalf("missing menu item %s", label)
	}
	chooseType := func(label string) {
		t.Helper()
		pills := findHits(-1, 26)
		if len(pills) < 3 {
			t.Fatalf("only %d media filters", len(pills))
		}
		tap(pills[2])
		menu(label)
	}
	assertID := func(id string, index int) {
		t.Helper()
		if viewer == nil {
			t.Fatalf("no viewer, expected %s[%d]", id, index)
		}
		if viewer.message.ID != id || viewer.entry.itemIndex != index || viewer.threadID() != "700" {
			t.Errorf("opened %s[%d] from %q, expected %s[%d] in 700", viewer.message.ID, viewer.entry.itemIndex, viewer.threadID(), id, index)
		}
	}
	render()
	for _, action := range hdrActionRects {
		if action.kind == hdrActInfo {
			r := action.rect
			clickAt(int(r.X+r.W/2), int(r.Y+r.H/2))
			break
		}
	}
	if !infoOpen || rightPanel.current() != rpGeneral {
		t.Fatal("did not open group info")
	}
	var all rightHit
	for n := 0; n < 30; n++ {
		sm := findHits(pcMediaThumbSm, pcMediaThumbSm)
		if len(sm) == 8 {
			for _, b := range findHits(rightW-2*rpPadX, pcBtnMdH) {
				if b.y >= sm[7].y+sm[7].h && b.y-sm[7].y < pcMediaThumbSm+48 {
					all = b
					break
				}
			}
		}
		if all.onClick != nil {
			break
		}
		wheel(-1)
	}
	shot("media-info")
	if all.onClick == nil {
		t.Fatalf("media Xem tất cả not found: previews=%d offset=%d", len(rightPanel.mediaPrev), rightPanel.scrollOffset())
	}
	tap(findHits(pcMediaThumbSm, pcMediaThumbSm)[2])
	assertID("109", -1)
	key(27)
	tap(all)
	if rightPanel.current() != rpMedia || rightPanel.media.tab != libraryTabMedia {
		t.Fatal("did not enter media store")
	}
	// This represents the complete tab including rows no longer on the timeline.
	storePhoto := photo(103)
	storePhoto.ThreadID = "" // server media rows carry the thread in the request
	rightPanel.media.items = append(rightPanel.media.items, storePhoto, video(102), photo(101))
	for i := 100; i >= 72; i-- {
		m := photo(i)
		m.At -= int64(48 * time.Hour / time.Millisecond)
		rightPanel.media.items = append(rightPanel.media.items, m)
	}
	render()
	chooseType("Chỉ ảnh & GIF")
	if rightPanel.media.typeFilter != 1 {
		t.Fatal("wrong type filter")
	}
	shot("media-filter-photos")
	tiles := findHits(pcMediaThumbLg, pcMediaThumbLg)
	if len(tiles) < 8 {
		t.Fatalf("too few visible tiles: %d", len(tiles))
	}
	tap(tiles[1])
	assertID("109", -1)
	key(keyRight)
	assertID("111", -1)
	if played != "" {
		t.Errorf("photo-only navigation launched video %s", played)
	}
	key(27)
	tap(tiles[5])
	assertID("104", 0)
	key(keyRight)
	assertID("104", 1)
	entries, _ := viewer.neighborEntries()
	rail, _ := viewer.layoutRail(entries, len(entries))
	clicked := false
	for _, r := range rail {
		if !r.isHeader && r.entry.message.ID == "104" && r.entry.itemIndex == 0 {
			y := viewerHeaderH + r.y - viewer.railScroll + r.h/2
			if y >= viewerHeaderH && y < H-viewerFooterH {
				clickAt(W-viewerSliderW/2, y)
				clicked = true
			}
			break
		}
	}
	if !clicked {
		t.Fatal("album thumbnail was not visible next to the selected item")
	}
	assertID("104", 0)
	key(keyRight)
	assertID("104", 1)
	key(keyLeft)
	assertID("104", 0)
	key(keyLeft)
	assertID("103", -1)
	key(27)
	tap(tiles[6])
	assertID("103", -1)
	key(keyLeft)
	assertID("101", -1)
	if loadedTimeline != 0 {
		t.Errorf("media-store navigation requested %d unrelated timeline page(s)", loadedTimeline)
	}
	key(27)
	wheel(-120)
	if got := rightPanel.scrollOffset(); got <= 0 || got > 144 {
		t.Errorf("wheel packet moved %d pixels", got)
	}
	tiles = findHits(pcMediaThumbLg, pcMediaThumbLg)
	if len(tiles) < 6 {
		t.Fatal("missing second date group after wheel")
	}
	tap(tiles[0])
	assertID("106", -1)
	key(27)
	// Three cells on the top row are clipped. The remaining first day
	// has five fully visible cells before the next date header.
	tap(tiles[5])
	assertID("100", -1)
	key(keyRight)
	assertID("101", -1)
	key(27)
	wheel(120)
	chooseType("Chỉ video")
	shot("media-filter-video")
	tiles = findHits(pcMediaThumbLg, pcMediaThumbLg)
	if len(tiles) != 3 {
		t.Fatalf("video filter returned %d tiles", len(tiles))
	}
	played = ""
	tap(tiles[1])
	if viewer == nil || played != "107" {
		t.Errorf("second video did not open in viewer, played=%q", played)
	} else {
		assertID("107", -1)
		key(keyLeft)
		assertID("102", -1)
		key(27)
	}
	clickAt(detailsLeft()+8+rpHeaderBtnSz/2, titleH+headerH/2)
	if rightPanel.current() != rpGeneral {
		t.Fatal("back did not return to group info")
	}
	tap(all)
	if rightPanel.media.typeFilter != 0 {
		t.Errorf("Xem tất cả reopened a stale type filter %d", rightPanel.media.typeFilter)
	}
	// Merging local and server results can produce differing global IDs
	// that share a local message ID.
	a, b := photo(51), photo(52)
	a.GlobalID, b.GlobalID, b.ID = "901", "902", a.ID
	rightPanel.media.items = []inbox.Message{a, b}
	render()
	clickAt(W-30, titleH+headerH/2)
	if !rightPanel.media.multiSelect {
		t.Fatal("Chọn did not enter multi-select")
	}
	tiles = findHits(pcMediaThumbLg, pcMediaThumbLg)
	tap(tiles[1])
	picked := rightPanel.pickedMediaItems()
	if len(picked) != 1 || picked[0].GlobalMsgID() != "902" {
		t.Error("selecting the second tile targeted a different media record")
	}
	tap(tiles[0])
	if len(rightPanel.pickedMediaItems()) != 2 {
		t.Error("distinct global IDs toggled each other off")
	}
	clickAt(W-30, titleH+headerH/2)
	// The PC viewer opens at most 20 messages on either side of a tile
	// when the store has more than 50 rows. Exercise a tile in the middle.
	rightPanel.media.items = nil
	for i := 220; i >= 145; i-- {
		rightPanel.media.items = append(rightPanel.media.items, photo(i))
	}
	render()
	for i := 0; i < 7; i++ {
		wheel(-3)
	}
	tiles = findHits(pcMediaThumbLg, pcMediaThumbLg)
	if len(tiles) < 4 {
		t.Fatal("no media tile after scrolling the long store")
	}
	tap(tiles[3])
	// Locate the clicked cell from the actual scroll offset and grid origin.
	index := ((tiles[3].y + rightPanel.scrollOffset() - (titleH + headerH + rpSubTabH + 10 + 34 + 28)) / (pcMediaThumbLg + 8)) * 3
	index += (tiles[3].x - detailsLeft() - rpPadX) / (pcMediaThumbLg + 8)
	if index < 20 || index+20 > len(rightPanel.media.items) {
		t.Fatalf("expected an interior tile, index=%d", index)
	}
	assertID(fmt.Sprint(220-index), -1)
	window, pos := viewer.neighborEntries()
	if len(window) != 40 || pos != 19 || window[0].message.ID != fmt.Sprint(220-index-19) || window[39].message.ID != fmt.Sprint(220-index+20) {
		t.Errorf("media-store window len=%d position=%d for tile %d, expected 40 messages at position 19", len(window), pos, index)
	}
	s.DeleteForMe("700", model.ID(fmt.Sprint(220-index-1)))
	key(keyLeft)
	assertID(fmt.Sprint(220-index-2), -1)
	key(27)
}
