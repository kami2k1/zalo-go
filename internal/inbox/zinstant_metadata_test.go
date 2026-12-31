package inbox

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestZinstantV2ReadableMetadata(t *testing.T) {
	for _, tc := range []struct {
		pc   string
		want int
	}{
		{"0", 0}, {"2", 2}, {"8", 1}, {"null", 1}, {`"0"`, 1},
	} {
		for _, quoted := range []bool{false, true} {
			meta := `{"layoutPC":` + tc.pc + `,"layoutType":1,"customMsg":{"msg":{"vi":"Đơn mới","en":"New order"}}}`
			var obj any = json.RawMessage(meta)
			if quoted {
				obj = meta
			}
			raw, _ := json.Marshal(map[string]any{"zinstant_msg": obj, "zinstant_data": map[string]any{"version": 2, "data": "opaque", "tracking": "private"}})
			wire := model.Message{RawContent: raw, MsgType: MsgTypeZinstantV2}
			m := Message{Extra: Metadata(wire)}
			c := m.Card()
			preview, _ := Content(wire)
			if c.Template == nil || c.Template.LayoutType == nil || *c.Template.LayoutType != tc.want || c.Title != "Đơn mới" || preview != "Đơn mới" {
				t.Fatalf("layout=%s quoted=%t preview=%q card=%+v", tc.pc, quoted, preview, c.Template)
			}
			if len(c.Template.Data) != 0 || !strings.Contains(string(m.Details().Payload), "private") {
				t.Fatal("opaque input must stay intact in storage only")
			}
		}
	}
}

func TestZinstantV2MetadataFallback(t *testing.T) {
	for _, invalid := range []string{`"not JSON"`, `{"customMsg":{"msg":{"vi":"{\"opaque\":1}"}}}`, `{"customMsg":{"msg":{"vi":55}}}`} {
		raw := json.RawMessage(`{"zinstant_msg":` + invalid + `,"zinstant_data":{"version":2,"data":"hidden"}}`)
		wire := model.Message{MsgType: MsgTypeZinstantV2, RawContent: raw}
		c := (Message{Extra: Metadata(wire)}).Card()
		preview, _ := Content(wire)
		if c.Template == nil || c.Title != "" || len(c.Template.Data) > 0 || preview != "[Tin nhắn Media]" {
			t.Fatalf("unexpected fallback %q, %+v", preview, c.Template)
		}
	}
}

func TestZinstantV2StaticRowsAndActionObject(t *testing.T) {
	raw := json.RawMessage(`{"title":"Chi tiết","zinstant_msg":{"customMsg":{"msg":{"vi":"Xem trước"}}},"zinstant_data":{"version":2,"rows":[{"label":"Ngày","value":"02"}],"actions":[{"title":"Chép","actionType":"action.copy.clipboard","data":{"content":"Vé"}}]}}`)
	wire := model.Message{MsgType: MsgTypeZinstantV2, RawContent: raw}
	c := (Message{Extra: Metadata(wire)}).Card()
	preview, _ := Content(wire)
	if c.Title != "Chi tiết" || preview != "Xem trước" || c.Template == nil || !strings.Contains(string(c.Template.Data), "Ngày") || strings.Contains(string(c.Template.Data), "version") || len(c.Template.Actions) != 1 || c.Template.Actions[0].ActionData != `{"content":"Vé"}` {
		t.Fatalf("preview=%q card=%+v", preview, c.Template)
	}
}
