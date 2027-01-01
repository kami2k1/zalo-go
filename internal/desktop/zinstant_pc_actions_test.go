package desktop

import (
	"encoding/json"
	"strings"
	"testing"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestSync2ZinstantPreservesReadableFields(t *testing.T) {
	meta := `{"layoutPC":0,"layoutType":2,"customMsg":{"msg":{"vi":"Cập nhật đơn"}}}`
	data := `{"rows":[{"label":"Mã","value":"ABC"}],"actions":[{"title":"Chép","actionType":"action.copy.clipboard","data":{"content":"ABC"}}]}`
	wire := syncwire.Sync2MessageChunk{Partitions: []syncwire.Sync2Partition{{ID: "oneone/42", Messages: []syncwire.Sync2Message{{
		SenderID: "42", ClientID: 72, GlobalID: "700", Timestamp: 1234, MsgType: syncwire.Sync2MsgTypeWebcontentV2,
		Meta: &syncwire.Sync2MetaData{Attachs: []syncwire.Sync2Attach{{ZInstantMsg: &meta, ZInstantData: &data}}},
	}}}}}
	chunk, err := syncwire.UnmarshalSync2MessageChunk(syncwire.MarshalSync2MessageChunk(wire))
	if err != nil {
		t.Fatal(err)
	}
	entries := Sync2MessageChunkToTransferEntries(chunk, "17", "", nil)
	if len(entries) != 1 {
		t.Fatalf("entries=%d", len(entries))
	}
	got := entries[0].Message
	var pay struct {
		Meta string `json:"zinstant_msg"`
		Data string `json:"zinstant_data"`
	}
	if err := json.Unmarshal(got.Details().Payload, &pay); err != nil || pay.Meta != meta || pay.Data != data || got.Text != "Cập nhật đơn" {
		t.Fatalf("missing metadata or preview: %v, %q, %+v", err, got.Text, pay)
	}
	c := got.Card()
	if c.Template == nil || c.Template.LayoutType == nil || *c.Template.LayoutType != 0 || len(c.Template.Actions) != 1 || !strings.Contains(string(c.Template.Data), "ABC") {
		t.Fatalf("after transfer: %+v", c.Template)
	}
}

func TestZinstantPCActionsByClickOnly(t *testing.T) {
	oldClip, oldBrowser, oldToast, oldUntil, oldSheet, oldLang := api.SetClipboardText, browserOpen, toast, toastUntil, sheet, settingsUI.prefs.Language
	t.Cleanup(func() {
		api.SetClipboardText, browserOpen, toast, toastUntil, sheet, settingsUI.prefs.Language = oldClip, oldBrowser, oldToast, oldUntil, oldSheet, oldLang
	})
	var copied, opened []string
	api.SetClipboardText = func(s string) int32 { copied = append(copied, s); return 0 }
	browserOpen = func(s string) int32 { opened = append(opened, s); return 0 }
	sheet = nil
	settingsUI.prefs.Language = "VI"
	m := syntheticCard(inbox.MsgTypeZinstantV2, `{"title":"Thẻ","actions":[
 {"title":"Chép","actionType":"action.copy.clipboard","data":{"content":"Mã 07"}},
 {"title":"Chép 2","actionType":"action.click.zinstant.clipboard.write","data":"{\"data\":\"Vé 09\",\"toast_vi\":\"Đã chép mã\",\"toast_en\":\"Copied code\"}"},
 {"title":"Hiện","actionType":"action.zinstant.show.toast","data":{"vi":"Xin chào","en":"Hi"}},
 {"title":"Mở","actionType":"action.open.outapp","data":"https://example.org/demo"},
 {"title":"Lạ","actionType":"action.unsupported","url":"https://example.org/unknown"}
 ]}`)
	c := m.Card()
	if c.Template == nil || len(c.Template.Actions) != 5 {
		t.Fatalf("template: %+v", c.Template)
	}
	if len(copied) != 0 || len(opened) != 0 {
		t.Fatal("rendering invoked an action")
	}
	click := func(i int) bool {
		handled, ok := executeRichCardSubHit(cardSubHit{action: "oa_cta", msg: m, index: i}, 0, 0)
		return handled && ok
	}
	if !click(0) || len(copied) != 1 || copied[0] != "Mã 07" {
		t.Errorf("first clipboard action: %v", copied)
	}
	settingsUI.prefs.Language = "EN"
	if !click(1) || len(copied) != 2 || copied[1] != "Vé 09" || toast != "Copied code" {
		t.Errorf("write action: %v %q", copied, toast)
	}
	if !click(2) || toast != "Hi" {
		t.Errorf("toast=%q", toast)
	}
	if !click(3) || len(opened) != 1 || opened[0] != "https://example.org/demo" {
		t.Errorf("link action: %v", opened)
	}
	if click(4) || len(opened) != 1 || sheet != nil {
		t.Errorf("unsupported CTA opened a link or sheet: %v", opened)
	}
}

func TestZinstantPCGroupActionScope(t *testing.T) {
	oldGroups, oldSelected, oldRight, oldInfo, oldNet, oldLocal, oldSheet, oldToast, oldUntil := groups, selected, rightPanel, infoOpen, online, local, sheet, toast, toastUntil
	t.Cleanup(func() {
		groups, selected, rightPanel, infoOpen, online, local, sheet, toast, toastUntil = oldGroups, oldSelected, oldRight, oldInfo, oldNet, oldLocal, oldSheet, oldToast, oldUntil
	})
	groups = &groupView{rows: []inbox.Row{{ID: "42"}, {ID: "77"}, {ID: "u17", Direct: true}}}
	selected = 0
	online, local, sheet = nil, nil, nil
	rightPanel = newRightPanelState()
	infoOpen = false
	c := inbox.Card{Type: inbox.MsgTypeZinstantV2, Template: &inbox.TemplateCard{Format: "zinstant_v2"}}
	a := inbox.TemplateAction{ActionType: "action.group.open.list.member"}
	for _, id := range []string{"", "77", "u17"} {
		if dispatchOAAction(inbox.Message{ThreadID: id}, c, a) || infoOpen || sheet != nil {
			t.Errorf("opened panel for wrong thread %q", id)
		}
	}
	if !dispatchOAAction(inbox.Message{ThreadID: "42"}, c, a) || !infoOpen || rightPanel.current() != rpMembers || rightPanel.threadID != "42" {
		t.Error("failed to open current group's member list")
	}
	selected = 2
	infoOpen = false
	if dispatchOAAction(inbox.Message{ThreadID: "u17"}, c, a) || infoOpen {
		t.Error("direct chat exposed group action")
	}
	direct := inbox.Message{ThreadID: "u17"}
	if dispatchOAAction(direct, c, inbox.TemplateAction{ActionType: "action.group.create.poll"}) || sheet != nil || toast == "" {
		t.Error("direct poll did not show a warning")
	}
	for action, dest := range map[string]rightPanelScreen{"action.group.open.rightmenu": rpGeneral, "action.mediastore.open.album": rpMedia} {
		infoOpen = false
		if !dispatchOAAction(direct, c, inbox.TemplateAction{ActionType: action}) || !infoOpen || rightPanel.current() != dest || rightPanel.threadID != "u17" {
			t.Errorf("missing direct route %s", action)
		}
	}
	selected = 0
	for action, dest := range map[string]rightPanelScreen{
		"action.group.open.rightmenu":   rpGeneral,
		"action.group.open.admintool":   rpGroupSetting,
		"action.group.open.sharedmedia": rpMedia,
		"action.mediastore.open.album":  rpMedia,
	} {
		infoOpen = false
		if !dispatchOAAction(inbox.Message{ThreadID: "42"}, c, inbox.TemplateAction{ActionType: action}) || !infoOpen || rightPanel.current() != dest || (dest == rpMedia && rightPanel.media.tab != libraryTabMedia) {
			t.Errorf("wrong destination for %s", action)
		}
	}
	groups.rows[0].Left = true
	infoOpen = false
	if dispatchOAAction(inbox.Message{ThreadID: "42"}, c, a) || infoOpen {
		t.Error("left group opened a panel")
	}
}

func TestZinstantPCNoSyntheticFooterOrRawMetadata(t *testing.T) {
	m := syntheticCard(inbox.MsgTypeZinstantV2, `{"zinstant_msg":{"customMsg":{"msg":{"vi":"Đã xử lý"}}},"zinstant_data":{"tracking":"hidden","version":6}}`)
	v := cardPresentation(m, m.Details(), 420)
	if v == nil || v.templateUnsupported || v.title != "Đã xử lý" || v.cta != "" || len(v.templateRows) != 0 || v.h != 72 {
		t.Fatalf("metadata-only card: %+v", v)
	}
	opaque := syntheticCard(inbox.MsgTypeZinstantV2, `{"zinstant_data":{"data":"opaque","version":2}}`)
	fallback := cardPresentation(opaque, opaque.Details(), 420)
	if fallback == nil || !fallback.templateUnsupported || fallback.h != zinstantErrH {
		t.Fatalf("non-display wrapper rendered: %+v", fallback)
	}
}

func TestZinstantPCNoUnknownLinkFallback(t *testing.T) {
	oldClip, oldBrowser, oldToast, oldUntil, oldSheet := api.SetClipboardText, browserOpen, toast, toastUntil, sheet
	t.Cleanup(func() {
		api.SetClipboardText, browserOpen, toast, toastUntil, sheet = oldClip, oldBrowser, oldToast, oldUntil, oldSheet
	})
	sheet = nil
	var copied, opened []string
	api.SetClipboardText = func(s string) int32 { copied = append(copied, s); return 0 }
	browserOpen = func(s string) int32 { opened = append(opened, s); return 0 }
	m := syntheticCard(inbox.MsgTypeZinstantV2, `{"title":"Tiêu đề","actions":[{"title":"Không hỗ trợ","actionType":"unknown","url":"https://example.org/fallback"}]}`)
	c := m.Card()
	templateCardSheet(m, c)
	if sheet == nil || len(sheet.rows) != 1 || sheet.rows[0].pick == nil {
		t.Fatal("expected explicit action")
	}
	sheet.rows[0].pick()
	for _, stale := range []inbox.Message{{Recalled: true}, {DeletedForMe: true}, {Expired: true}, {Expires: 1}} {
		if dispatchOAAction(stale, c, inbox.TemplateAction{ActionType: "action.copy.clipboard", ActionData: `{"content":"ignored"}`}) {
			t.Error("stale card allowed clipboard action")
		}
	}
	for _, a := range []inbox.TemplateAction{
		{ActionType: "action.open.outapp", ActionData: "file:///bad", URL: "https://example.org/fallback"},
		{ActionType: "action.open.inapp", ActionData: "javascript:bad()"},
		{ActionType: "action.open.outapp", ActionData: "https://bad@example.org/"},
		{ActionType: "action.click.zinstant.clipboard.write", ActionData: `{"data":2}`},
		{ActionType: "action.copy.clipboard", ActionData: `{"content":"a\u0000b"}`},
		{ActionType: "action.request.multiaction", ActionData: `{"actionLists":[{"action":"action.copy.clipboard"}]}`, URL: "https://example.org/fallback"},
	} {
		if dispatchOAAction(m, c, a) {
			t.Errorf("accepted %s %q", a.ActionType, a.ActionData)
		}
	}
	if len(copied) != 0 || len(opened) != 0 {
		t.Fatalf("unexpected side effects: %v %v", copied, opened)
	}
	oa := syntheticCard(inbox.MsgTypeOA, `[{"type":"l.a.header.full","title":"Mẫu"},{"type":"l.a.child.full","title":"Mục 1","href":"https://example.org/one"},{"type":"l.a.child.full","action":"oa.open.url","href":"https://example.org/two"}]`)
	for i := range 2 {
		if handled, ok := executeRichCardSubHit(cardSubHit{msg: oa, action: "oa_child", index: i}, 0, 0); !handled || !ok {
			t.Errorf("lost ordinary OA child %d", i)
		}
	}
	if len(opened) != 2 || opened[0] != "https://example.org/one" || opened[1] != "https://example.org/two" {
		t.Fatalf("OA links: %v", opened)
	}
}
