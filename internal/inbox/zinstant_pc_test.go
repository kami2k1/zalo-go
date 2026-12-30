package inbox

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func zinstantFixture(t *testing.T, kind model.MsgType, params string, quoted bool) Card {
	t.Helper()
	var p any = json.RawMessage(params)
	if quoted {
		p = params
	}
	raw, err := json.Marshal(map[string]any{"params": p})
	if err != nil {
		t.Fatal(err)
	}
	m := Message{Extra: Metadata(model.Message{MsgType: kind, RawContent: raw})}
	before := string(m.Details().Payload)
	c := m.Card()
	if before == "" || string(m.Details().Payload) != before {
		t.Fatal("card reader discarded or modified the stored payload")
	}
	return c
}

func TestZinstantV1PCItemOnly(t *testing.T) {
	const params = `{"type":27,"pcItem":{"template_id":"pc-only","title":"Thông báo trên PC","bundle_data":"{\"subtitle\":\"Đã nhận\"}"}}`
	for _, quoted := range []bool{false, true} {
		c := zinstantFixture(t, MsgTypeZinstant, params, quoted)
		if c.Template == nil || c.Template.Format != "zinstant" || c.Template.TemplateID != "pc-only" ||
			c.Title != "Thông báo trên PC" || c.Description != "Đã nhận" {
			t.Fatalf("quoted=%t, desktop-only card missing: %+v", quoted, c.Template)
		}
	}
}

func TestZinstantV1PCOverridesAreShallow(t *testing.T) {
	const params = `{
		"item":{"title":"Mobile","template_id":"shared","bundle_data":"{\"subtitle\":\"shared subtitle\",\"rows\":[{\"label\":\"first\",\"value\":\"old\"},{\"label\":\"second\",\"value\":\"old\"}]}"},
		"pcItem":{"title":"Desktop","bundle_data":"{\"rows\":[{\"label\":\"first\",\"value\":\"new\"}],\"tracking\":\"internal\",\"actionLists\":[{}]}"}
	}`
	c := zinstantFixture(t, MsgTypeZinstant, params, true)
	tc := c.Template
	if tc == nil || tc.TemplateID != "shared" || tc.Title != "Desktop" || tc.Subtitle != "shared subtitle" {
		t.Fatalf("failed to merge both levels independently: %+v", tc)
	}
	var got struct {
		Rows []struct{ Label, Value string }
	}
	if json.Unmarshal(tc.Data, &got) != nil || len(got.Rows) != 1 || got.Rows[0].Value != "new" {
		t.Fatalf("PC rows must replace mobile rows, got %s", tc.Data)
	}
	if len(tc.Actions) != 0 || strings.Contains(string(tc.Data), "actionLists") || strings.Contains(string(tc.Data), "tracking") {
		t.Fatalf("non-display fields reached the static template: %+v", tc)
	}
}

func TestZinstantV1BadPCBundleAndOtherKinds(t *testing.T) {
	const params = `{"item":{"bundle_data":"{\"title\":\"shared\"}"},"pcItem":{"bundle_data":"invalid json"}}`
	if got := zinstantFixture(t, MsgTypeZinstant, params, false); got.Title != "shared" {
		t.Fatalf("failed to keep valid common data: %+v", got.Template)
	}
	for _, kind := range []model.MsgType{MsgTypeZinstantV2, MsgTypeOA, MsgTypeECard} {
		c := zinstantFixture(t, kind, `{"pcItem":{"title":"V1 only"}}`, false)
		if c.Title != "" || c.Template == nil || c.Template.Title != "" {
			t.Fatalf("applied V1 semantics to %s: %+v", kind, c.Template)
		}
	}
}

func TestZinstantV1PCLayoutMetadata(t *testing.T) {
	for _, tt := range []struct {
		params string
		want   int
	}{
		{`{"layoutType":1,"pcItem":{"layoutPC":0}}`, 0},
		{`{"layoutType":0,"pcItem":{"layoutPC":2}}`, 2},
		{`{"layoutType":2,"item":{"layoutPC":0}}`, 2},
	} {
		c := zinstantFixture(t, MsgTypeZinstant, tt.params, true)
		if c.Template == nil || c.Template.LayoutType == nil || *c.Template.LayoutType != tt.want {
			t.Fatalf("layout for %s = %+v, want %d", tt.params, c.Template, tt.want)
		}
		if c.Title != "" || len(c.Template.Data) != 0 {
			t.Fatalf("metadata-only item exposed as content: %+v", c.Template)
		}
	}
}

func TestZinstantV1DoesNotExposeOrRunTemplateMetadata(t *testing.T) {
	const params = `{"item":{"zinstantdata_id":"sample","version":3},"pcItem":{"bundle_data":"{\"tracking\":\"hidden\",\"actions\":[{}],\"actionLists\":[{}]}","actionLists":[{}],"actions":[{}]}}`
	c := zinstantFixture(t, MsgTypeZinstant, params, false)
	if c.Template == nil || c.Title != "" || c.Description != "" || len(c.Template.Actions) != 0 || len(c.Template.Data) != 0 {
		t.Fatalf("metadata should not be rendered as rows or actions: %+v", c.Template)
	}
}
