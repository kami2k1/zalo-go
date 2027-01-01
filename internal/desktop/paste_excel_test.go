package desktop

import (
	"image"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"

	zalo "github.com/kami2k1/zalo-api"
)

func excelPasteFixture(t *testing.T) {
	t.Helper()
	resetSettingsProfP5TestState(t)
	mentionSample(t)
	beforeGet, beforeFree, beforeOffice := api.GetClipboardText, api.Free, readOfficeClipboard
	t.Cleanup(func() {
		dismissSheet()
		clearComposerTray()
		api.GetClipboardText, api.Free, readOfficeClipboard = beforeGet, beforeFree, beforeOffice
	})
	raw := []byte("A\tB\r\n10\t20\x00")
	api.GetClipboardText = func() *byte { return &raw[0] }
	api.Free = func(*byte) {}
	readOfficeClipboard = func(text string) *image.NRGBA {
		if text != "A\tB\r\n10\t20" {
			t.Fatal("wrong clipboard snapshot")
		}
		im := image.NewNRGBA(image.Rect(0, 0, 994, 187))
		for i := range im.Pix {
			im.Pix[i] = 0xff
		}
		return im
	}
	settingsUI.prefs.ExcelPasteMode = "ask"
}

func TestExcelPasteChoiceSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	excelPasteFixture(t)
	defer clearComposerTray()
	defer dismissSheet()
	appendInput("draft")
	keyWithMods('v', true, false)
	d := sheet
	if d == nil || d.preview == nil || len(d.rows) != 3 || d.title != "Chọn định dạng gửi" || d.ok != "Chọn" || !d.rows[0].checked || d.rows[2].checked || draft != "draft" {
		t.Fatal("mixed spreadsheet paste skipped format selection or changed the draft")
	}
	d.draw()
	if d.preview.w != 444 || d.preview.h != 83 {
		t.Fatalf("unexpected aspect ratio %dx%d", d.preview.w, d.preview.h)
	}
	b := d.bounds()
	click := func(i int) { d.click(b.x+60, b.y+b.start+sheetRowH*i+sheetRowH/2) }
	click(1)
	if d.ok != "Gửi" || !d.rows[1].checked || d.rows[0].checked {
		t.Fatal("text choice did not switch to send")
	}
	click(2)
	d.key(27, false)
	if sheet != nil || draft != "draft" || composerTrayCount() != 0 || settingsUI.prefs.ExcelPasteMode != "ask" {
		t.Fatal("cancel changed settings or composer")
	}
	keyWithMods('v', true, false)
	d = sheet
	b = d.bounds()
	click(2)
	fm := d.footerMetrics(b)
	d.click(b.x+int(fm.primary.X+fm.primary.W/2), b.y+int(fm.primary.Y+fm.primary.H/2))
	if sheet != nil || draft != "draft" || composerTrayCount() != 1 || settingsUI.prefs.ExcelPasteMode != "image" {
		t.Fatal("select did not stage an image and remember the choice")
	}
	if it := composerTray.items[0]; it.pngW != 994 || it.pngH != 187 || len(it.pngBytes) == 0 {
		t.Fatal("staged a reduced preview")
	}
}

func TestExcelPasteExplicitTextKeepsDraftSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	excelPasteFixture(t)
	defer clearComposerTray()
	defer dismissSheet()
	appendInput("unsent")
	slot := selected
	count := func() int {
		var c int
		if err := local.QueryRow("SELECT count(*) FROM messages WHERE cid=? AND body=? AND self=1", slot, "A\tB\n10\t20").Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	before := count()
	pasteDraft()
	d := sheet
	if d == nil {
		t.Fatal("no chooser")
	}
	d.selectAt(1)
	d.selectAt(2)
	if count() != before {
		t.Fatal("sent without confirmation")
	}
	d.commit()
	if count() != before+1 || draft != "unsent" || sheet != nil {
		t.Fatal("send must leave the other draft intact")
	}
	loadSettingsModalPrefs()
	if settingsUI.prefs.ExcelPasteMode != "text" {
		t.Fatal("failed to persist text mode")
	}
	pasteDraft()
	if count() != before+1 || draft != "unsentA\tB\n10\t20" || sheet != nil {
		t.Fatal("saved text choice should only paste")
	}
	settingsUI.prefs.ExcelPasteMode = "ask"
	pasteDraft()
	if sheet == nil {
		t.Fatal("no second chooser")
	}
	d = sheet
	d.selectAt(1)
	d.selectAt(2)
	selected = -1
	d.commit()
	selected = slot
	if sheet != nil || count() != before+1 || settingsUI.prefs.ExcelPasteMode != "ask" {
		t.Fatal("stale chooser action affected thread")
	}
}

func TestExcelPasteSettingsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	excelPasteFixture(t)
	defer clearComposerTray()
	defer dismissSheet()
	settingsUI.open = true
	settingsUI.tab = settingsTabMessages
	defer closeSettingsModal()
	for _, choice := range []string{"text", "ask", "image"} {
		settingsUI.hits = nil
		settingsUI.drawTabMessages(10, 10, 660, 0, 1900)
		found := false
		for _, h := range settingsUI.hits {
			if h.id == "msg:excel:"+choice {
				h.act()
				found = true
				break
			}
		}
		loadSettingsModalPrefs()
		if !found || settingsUI.prefs.ExcelPasteMode != choice {
			t.Fatal("missing or stale radio button", choice)
		}
	}
	closeSettingsModal()
	pasteDraft()
	if sheet != nil || composerTrayCount() != 1 || draft != "" {
		t.Fatal("image mode lost or sent clipboard media")
	}
	clearComposerTray()
	n := &network{hidden: knownHiddenState(), c: newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{DisableExcelPastePrompt: true}, func(*http.Request) (*http.Response, error) { t.Error("unexpected network"); return nil, nil })}
	online = n
	readOfficeClipboard = func(string) *image.NRGBA { t.Error("read image even though disabled"); return nil }
	pasteDraft()
	if draft != "A\tB\n10\t20" || sheet != nil || composerTrayCount() != 0 {
		t.Fatal("disabled mode should keep plain text")
	}
}

func TestExcelPasteOrdinaryAndGuardedInput(t *testing.T) {
	excelPasteFixture(t)
	calls := 0
	readOfficeClipboard = func(string) *image.NRGBA { calls++; return nil }
	pasteDraft()
	if calls != 1 || draft != "A\tB\n10\t20" || sheet != nil {
		t.Fatal("ordinary paste lost plain text")
	}
	focus = "find"
	if pasteExcel("do not read") || calls != 1 {
		t.Fatal("paste touched image while searching")
	}
	focus = "draft"
	newSheet("other", nil)
	if pasteExcel("do not read") || calls != 1 {
		t.Fatal("paste replaced another modal")
	}
	dismissSheet()
	if sendExcelText(strings.Repeat("A", draftLimit+1)) {
		t.Fatal("sent oversize cells without checking")
	}
}

func TestExcelPasteConfirmsOnlySelectedBodySDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	excelPasteFixture(t)
	defer clearComposerTray()
	defer dismissSheet()
	saved := local
	defer func() { local = saved }()
	n := &network{hidden: knownHiddenState(), ctx: t.Context(), requests: make(chan operation, 1), current: activeComposerThreadID()}
	online, local, live = n, nil, true
	appendInput("draft")
	pasteDraft()
	d := sheet
	if d == nil {
		t.Fatal("missing sheet")
	}
	d.selectAt(1)
	if len(n.requests) != 0 {
		t.Fatal("send queued before confirmation")
	}
	d.commit()
	if sheet != nil || draft != "draft" || len(n.requests) != 1 {
		t.Fatal("wrong send state")
	}
	op := <-n.requests
	if op.action != "send" || op.id != n.current || op.text != "A\tB\n10\t20" || len(op.mentions) > 0 || len(op.styles) > 0 || op.m.ID != "" {
		t.Fatal("wrong destination, text or unrelated marks")
	}
	pasteDraft()
	d = sheet
	if d == nil {
		t.Fatal("missing second sheet")
	}
	d.selectAt(1)
	n.c = newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{}, func(*http.Request) (*http.Response, error) { t.Error("unexpected request"); return nil, nil })
	d.commit()
	if sheet != nil || len(n.requests) > 0 || draft != "draft" {
		t.Fatal("stale sheet affected a replacement client")
	}
}
