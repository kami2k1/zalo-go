package desktop

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func pcClipboardFragment(fragment string) []byte {
	const header = "Version:1.0\r\nStartFragment:%010d\r\nEndFragment:%010d\r\nSourceURL:https://example.invalid/page\r\n"
	const prefix = "<div>Ngoài vùng chọn 👍🏽<!--StartFragment-->"
	const suffix = "<!--EndFragment-->Bỏ qua</div>"
	a := len(fmt.Sprintf(header, 0, 0)) + len(prefix)
	return []byte(fmt.Sprintf(header, a, a+len(fragment)) + prefix + fragment + suffix + "\x00")
}

func TestComposerPasteFragmentMatchingAndLimits(t *testing.T) {
	plain := "Đã 💡 & đủ\nXong"
	marks := composerHTMLMarks(pcClipboardFragment(`<b>Đã 💡</b> &amp; <span style="font-style:italic;text-decoration:underline line-through;font-size:20px;">đủ</span><br>Xong`), plain)
	spans := encodeStyleMarks(marks)
	want := []model.StyleSpan{
		{Start: 0, Len: units("Đã 💡"), Style: "b"},
		{Start: units("Đã 💡 & "), Len: 2, Style: "i,u,s,f_18"},
	}
	if !slices.Equal(spans, want) || len(marks) != units(plain) {
		t.Fatalf("wrong marks %+v", spans)
	}
	for _, bad := range [][]byte{
		[]byte("StartFragment:200\nEndFragment:2\n<b>a</b>"),
		pcClipboardFragment("<b>a</b><img src='x'>"),
		pcClipboardFragment("<b>a</b><script>ignored()</script>"),
		pcClipboardFragment("<b>unrelated</b>"),
		pcClipboardFragment("<b>a</i>"),
		pcClipboardFragment(strings.Repeat("<b>", 80) + "a" + strings.Repeat("</b>", 80)),
		pcClipboardFragment(strings.Repeat(" ", maxComposerHTML) + "<b>a</b>"),
	} {
		if got := composerHTMLMarks(bad, "a"); got != nil {
			t.Fatalf("accepted invalid markup of size %d", len(bad))
		}
	}
}

func TestComposerPasteRichSelectionOneUndoAndFallback(t *testing.T) {
	mentionSample(t)
	oldGet, oldFree, oldHTML := api.GetClipboardText, api.Free, composerHTMLClipboard
	t.Cleanup(func() { api.GetClipboardText, api.Free, composerHTMLClipboard = oldGet, oldFree, oldHTML })
	buf := []byte("Một\r\nHai\x00")
	api.GetClipboardText = func() *byte { return &buf[0] }
	api.Free = func(*byte) {}
	reads := 0
	composerHTMLClipboard = func() []byte {
		reads++
		return pcClipboardFragment("<p><b>Một</b></p><p><i>Hai</i></p>")
	}
	appendInput("🎁 abc")
	editor.anchor, editor.head = 2, 5
	editor.rtfMode = true
	keyWithMods('v', true, false)
	if draft != "🎁 Một\nHai" || reads != 1 || !slices.Equal(editor.styles, []model.StyleSpan{
		{Start: units("🎁 "), Len: 3, Style: "b"},
		{Start: units("🎁 Một\n"), Len: 3, Style: "i"},
	}) {
		t.Fatalf("rich paste %q %+v reads=%d", draft, editor.styles, reads)
	}
	keyWithMods('z', true, false)
	if draft != "🎁 abc" || len(editor.styles) != 0 || editor.part(editor.span()) != "abc" {
		t.Fatal("one undo should restore the original selection")
	}
	buf = []byte("safe\x00")
	keyWithMods('v', true, false)
	if draft != "🎁 safe" || len(editor.styles) != 0 || reads != 2 {
		t.Fatalf("HTML mismatch changed text: %q", draft)
	}
	editor.rtfMode = false
	keyWithMods('v', true, false)
	if draft != "🎁 safesafe" || reads != 2 {
		t.Fatal("plain mode should not inspect the HTML channel")
	}
}
