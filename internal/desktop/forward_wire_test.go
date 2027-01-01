package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestForwardOfficialAccountAndLink(t *testing.T) {
	for _, target := range []inbox.Row{{ID: "u102", Direct: true}, {ID: "103"}} {
		prefix, key, dest, linkPath := "/api/group/", "grid", "103", "/api/group/sendlink"
		if target.Direct {
			prefix, key, dest, linkPath = "/api/message/", "toId", "102", "/api/message/link"
		}
		t.Run(dest, func(t *testing.T) {
			client := newBizTestClient(t, "999", func(r *http.Request) (*http.Response, error) {
				body := bizRequestParams(t, r)
				if body[key] != dest {
					t.Fatal("wrong target")
				}
				switch r.URL.Path {
				case prefix + "contact":
					if body["contactId"] != "987" || body["qrCodeUrl"] != "https://qr.zalo.me/987" || body["oaShortLink"] != "https://zalo.me/oa" || body["phone"] != nil || body["vCard"] != nil || (!target.Direct && body["visibility"] != float64(0)) {
						t.Fatal("wrong OA body or private data included")
					}
				case linkPath:
					if body["href"] != "https://example.org/page" || body["src"] != "Bản tin" || body["title"] != "Tiêu đề xem trước" || body["msg"] != "Nội dung" || body["type"] != float64(7) || strings.Contains(fmt.Sprint(body["media"]), "private") {
						t.Errorf("incorrect link card: %v", body)
					}
				default:
					t.Fatalf("unexpected path %s", r.URL.Path)
				}
				return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"90071992547409930","clientId":"981"}}`), nil
			})
			for _, m := range []inbox.Message{
				makeTypedInboxMsg("57", "c", "9", false, 1, model.MsgTypeContact, "[Danh thiếp]", map[string]any{
					"action": "recommened.vip", "params": "987", "title": "OA",
					"description": `{"phone":"private","oaShortLink":"https://zalo.me/oa","qrCodeUrl":"https://qr.zalo.me/987"}`,
				}),
				makeTypedInboxMsg("58", "d", "9", false, 2, model.MsgTypeContact, "[Liên kết]", map[string]any{
					"action": "recommened.link", "href": "https://example.org/page", "title": "Nội dung",
					"params": `{"src":"Bản tin","mediaTitle":"Tiêu đề xem trước","type":7,"sender":"private"}`,
				}),
			} {
				op, echo, err := buildForwardOperation(target, m)
				if err != nil || strings.Contains(op.forwardMsgInfo, "private") || strings.Contains(string(echo.RawContent), "private") {
					t.Fatalf("bad metadata %v", err)
				}
				if id, err := perform(t.Context(), client, &op); id != "90071992547409930" || err != nil || op.clientID != "981" {
					t.Fatalf("receipt=%s, %v", id, err)
				}
			}
		})
	}
}

func TestForwardMultipleRecipientsWire(t *testing.T) {
	for _, tc := range []struct {
		code string
		msg  inbox.Message
	}{
		{"1", inbox.Message{Plain: true, Text: "Nội dung"}},
		{"2", makeTypedInboxMsg("1", "x", "9", false, 1, model.MsgTypeSticker, "[Sticker]", map[string]any{"emoId": 88, "cateId": 11, "type": 2, "extInfo": "extra"})},
		{"3", makeTypedInboxMsg("2", "y", "9", false, 1, model.MsgTypeLink, "[Link]", map[string]any{"href": "https://example.org", "title": "Nội dung", "type": 5, "params": `{"mediaTitle":"Tiêu đề"}`})},
	} {
		for _, direct := range []bool{true, false} {
			t.Run(fmt.Sprintf("code%s/direct%t", tc.code, direct), func(t *testing.T) {
				path, list, key, prefix := "/api/group/mforward", "grids", "grid", ""
				if direct {
					path, list, key, prefix = "/api/message/mforward", "toIds", "toUid", "u"
				}
				targets := []inbox.Row{{ID: model.ID(prefix + "21"), Direct: direct}, {ID: model.ID(prefix + "22"), Direct: direct}}
				client := newBizTestClient(t, "99", func(r *http.Request) (*http.Response, error) {
					params := bizRequestParams(t, r)
					ids, _ := params[list].([]any)
					if r.URL.Path != path || params["msgType"] != tc.code || len(ids) != 2 || params["totalIds"] != float64(2) {
						t.Fatalf("wrong envelope: %s %v", r.URL.Path, params)
					}
					for i, v := range ids {
						m, _ := v.(map[string]any)
						if m[key] != fmt.Sprint(21+i) || m["clientId"] == nil {
							t.Fatal("lost recipient")
						}
					}
					var info map[string]any
					if json.Unmarshal([]byte(fmt.Sprint(params["msgInfo"])), &info) != nil {
						t.Fatal("invalid info")
					}
					switch tc.code {
					case "1":
						if info["message"] != "Nội dung" {
							t.Fatal("text")
						}
					case "2":
						if info["emoId"] != float64(88) || info["catId"] != float64(11) || info["cateId"] != nil || info["extInfo"] != "extra" {
							t.Fatalf("sticker %v", info)
						}
					case "3":
						if info["link"] != "https://example.org" || info["linkTitle"] != info["link"] || info["message"] != "Nội dung" || info["linkType"] != float64(5) {
							t.Fatalf("link %v", info)
						}
					}
					return bizJSONResponse(r, fmt.Sprintf(`{"error_code":0,"data":{"success":[{"%s":"22","msgId":"102","clientId":"82"},{"%s":"21","msgId":"101","clientId":"81"}],"failed":[]}}`, key, key)), nil
				})
				op, err := buildMultiTargetForwardOp(targets, tc.msg)
				if err != nil {
					t.Fatal(err)
				}
				id, err := perform(t.Context(), client, &op)
				if err != nil || id != "101" || op.clientID != "81" {
					t.Fatalf("receipt %s %v", id, err)
				}
			})
		}
	}
}

func TestForwardReceiptFailuresStopDispatch(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"msgId":0}`, `{"msgId":"3"}`, `{"success":[]}`,
		`{"success":[{"msgId":"3"}],"failed":[{"clientId":"80"}]}`, `{"success":[{"msgId":"3"}]}`,
		`{"success":[{"msgId":"3"},{"msgId":"4"}]}`,
		`{"success":[{"msgId":"3","grid":"1"},{"msgId":"4","grid":"1"}]}`,
		`{"success":[{"msgId":"3","grid":"1"},{"msgId":"4","grid":"3"}]}`,
		`{"success":[{"msgId":"3","grid":"1"},{"msgId":"4","toUid":"2"}]}`} {
		op := operation{id: "1", forwardTargets: []model.ID{"1", "2"}, clientID: "keep"}
		if _, err := applyForwardReceipt(json.RawMessage(raw), &op); err == nil || op.clientID != "keep" {
			t.Fatalf("invalid receipt accepted %s", raw)
		}
	}
	op := operation{id: "u21", direct: true, clientID: "keep"}
	id, err := applyForwardReceipt(json.RawMessage(`{"data":{"success":[{"toUid":"21","msgId":90071992547409930}]}}`), &op)
	if err != nil || id != "90071992547409930" || op.clientID != "keep" {
		t.Fatalf("receipt %s %v", id, err)
	}
	for _, payload := range []string{`{"msgId":"6","toId":"22"}`, `{"msgId":"6","grid":"21"}`, `{"msgId":"6","toUid":"21","toId":"23"}`} {
		if _, err := applyForwardReceipt(json.RawMessage(payload), &op); err == nil {
			t.Fatalf("accepted wrong recipient: %s", payload)
		}
	}
}

func TestForwardRechecksSecondaryRecipientsBeforeEnqueue(t *testing.T) {
	for _, reason := range []string{"friend-blocked", "encrypted", "hidden", "removed", "wrong-type", "duplicate", "valid"} {
		t.Run(reason, func(t *testing.T) {
			forwardFixture(t)
			op, err := buildMultiTargetForwardOp([]inbox.Row{groups.rows[1], groups.rows[5]}, inbox.Message{Plain: true, Text: "x"})
			if err != nil {
				t.Fatal(err)
			}
			switch reason {
			case "friend-blocked":
				groups.rows[5].Blocked = true
			case "encrypted":
				online.isE2EEThread = func(id model.ID) bool { return id == "u106" }
			case "hidden":
				online.hidden.snapshot.Threads = map[model.ID]bool{"u106": true}
			case "removed":
				groups.rows[5].ID = "u107"
			case "wrong-type":
				groups.rows[5].Direct = false
			case "duplicate":
				op.forwardTargets[1] = op.forwardTargets[0]
			}
			if ok := online.submit(op); ok != (reason == "valid") || len(online.requests) > 0 != ok || len(online.outbox) != 0 {
				t.Fatalf("wrong dispatch or unsafe aggregate retry for %s", reason)
			}
		})
	}
}

func TestForwardAttachmentFields(t *testing.T) {
	for _, tc := range []struct {
		kind       model.MsgType
		body, want map[string]any
	}{
		{model.MsgTypeLocation, map[string]any{"lat": "10.12", "lo": "106.81", "placeId": "42", "title": "Điểm hẹn", "address": "Hẻm nhỏ"}, map[string]any{"lat": 10.12, "lon": 106.81, "placeId": "42", "title": "Điểm hẹn", "desc": "Hẻm nhỏ", "appId": ""}},
		{model.MsgTypeVideo, map[string]any{"oriUrl": "https://video.zadn.vn/a.mp4", "params": `{"video_width":600,"video_height":400,"file_size":999,"video_rotation":90}`}, map[string]any{"width": float64(600), "height": float64(400), "fileSize": float64(999), "duration": float64(1), "videoRotation": float64(90)}},
		{model.MsgTypeFile, map[string]any{"title": "bai.txt", "href": "https://file.zadn.vn/bai.txt", "fileSize": 21}, map[string]any{"fileName": "bai.txt", "extension": "txt", "size": float64(21)}},
		{model.MsgTypePhoto, map[string]any{"oriUrl": "https://photo.zadn.vn/o.jpg", "params": `{"hd":"https://photo.zadn.vn/h.jpg"}`}, map[string]any{"photoId": "84", "oriUrl": "https://photo.zadn.vn/o.jpg", "hdUrl": "https://photo.zadn.vn/h.jpg"}},
		{model.MsgTypeVoice, map[string]any{"href": "https://audio.zadn.vn/1.amr", "params": `{"m4a":"https://audio.zadn.vn/1.m4a"}`}, map[string]any{"voiceUrl": "https://audio.zadn.vn/1.amr", "m4aUrl": "https://audio.zadn.vn/1.m4a"}},
		{model.MsgTypeGIF, map[string]any{"normalUrl": "https://photo.zadn.vn/s.gif", "oriUrl": "https://photo.zadn.vn/o.gif", "title": "Vui"}, map[string]any{"href": "https://photo.zadn.vn/s.gif", "hdUrl": "https://photo.zadn.vn/o.gif", "msg": "Vui"}},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			m := makeTypedInboxMsg("84", "c", "9", false, 1, tc.kind, "", tc.body)
			_, info, echo, err := buildForwardPayload(m)
			var got map[string]any
			if err != nil || json.Unmarshal([]byte(info), &got) != nil {
				t.Fatal(err)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s: %v want %v", k, got[k], v)
				}
			}
			if tc.kind == model.MsgTypeLocation && !inbox.FromModel(echo, "12", true).Card().HasLocation {
				t.Fatal("location echo has no coordinates")
			}
		})
	}
}
