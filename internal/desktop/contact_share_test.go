package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func contactShareFixture(t *testing.T) {
	t.Helper()
	forwardFixture(t)
	old := social
	social = nil
	t.Cleanup(func() {
		if social != nil {
			social.close()
		}
		social = old
	})
	store := inbox.NewPrivate()
	t.Cleanup(func() { store.Close() })
	groups.store = store
	for _, uid := range []model.ID{"102", "106"} {
		store.DescribeFriend(uid, "Tên riêng", "")
		store.SetFriendCard(uid, "Bạn "+string(uid), "+84 912 345 678")
	}
	online.wg = &sync.WaitGroup{}
	online.sharing.lastActivePingSent = time.Now()
	t.Cleanup(online.wg.Wait)
}

func pollUntilCard(t *testing.T) operation {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for len(online.requests) == 0 && time.Now().Before(until) {
		if social != nil {
			social.poll()
		}
		if sheet != nil {
			sheet.poll()
		}
		time.Sleep(time.Millisecond)
	}
	if len(online.requests) != 1 {
		if social != nil {
			t.Fatalf("missing contact: %s", social.msg)
		}
		t.Fatal("missing forwarded card")
	}
	return <-online.requests
}

func TestContactShareFromComposerAndProfile(t *testing.T) {
	for _, mode := range []string{"profile", "with-phone", "without-phone"} {
		t.Run(mode, func(t *testing.T) {
			contactShareFixture(t)
			var paths []string
			online.c = newBizTestClient(t, "999", func(r *http.Request) (*http.Response, error) {
				paths = append(paths, r.URL.Path)
				if r.URL.Path == "/api/friend/mget-qr" {
					return bizJSONResponse(r, `{"error_code":0,"data":{"qrs":{"102":"https://qr.zalo.me/102","106":{"qrUrl":"https://qr.zalo.me/106"}}}}`), nil
				}
				params := bizRequestParams(t, r)
				if params["msgType"] != float64(6) {
					t.Errorf("wrong type: %+v", params)
				}
				var info map[string]string
				if json.Unmarshal([]byte(fmt.Sprint(params["msgInfo"])), &info) != nil || info["contactUid"] != "102" || info["qrCodeUrl"] != "https://qr.zalo.me/102" {
					t.Errorf("wrong contact body: %v", info)
				}
				if _, ok := info["phone"]; ok != (mode == "with-phone") || ok && info["phone"] != "0912345678" {
					t.Errorf("incorrect phone option: %v", info)
				}
				if _, ok := info["name"]; ok {
					t.Error("local alias leaked into request")
				}
				if mode == "profile" {
					if r.URL.Path != "/api/message/forward" || params["toId"] != "106" {
						t.Errorf("bad direct target: %s %v", r.URL.Path, params)
					}
				} else if r.URL.Path != "/api/group/forward" || params["grid"] != "100" {
					t.Errorf("bad group target: %s %v", r.URL.Path, params)
				}
				return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"987654321","clientId":"601"}}`), nil
			})
			if mode == "profile" {
				openShareContactPicker(&profileRecord{UID: "102", IsFriend: true, DisplayName: "Bạn 102", Alias: "Bí mật", PhoneNumber: "0988888888"}, 1)
				p := requireForwardDialog(t)
				if p.items[0].Card().Title != "Bạn 102" || contactCardPhone(p.items[0]) != "" {
					t.Fatal("leaked profile details")
				}
				p.toggle("u106")
				p.confirm()
			} else {
				openSocial("contact", 0)
				if social == nil || len(social.choices) != 2 {
					t.Fatal("expected only two available friends")
				}
				social.input("anh nguyen", false)
				social.selectAt(0)
				if mode == "without-phone" {
					social.toggleContactPhone()
				}
				if len(paths) != 0 || len(online.requests) != 0 {
					t.Fatal("sent before confirm")
				}
				social.commit()
				selected = 2
			}
			op := pollUntilCard(t)
			if op.forwardDone == nil || op.forwardEcho == nil || op.forwardEcho.MsgType != model.MsgTypeContact || !strings.Contains(string(op.forwardEcho.RawContent), "qr.zalo.me") {
				t.Fatalf("missing contact echo: %+v", op.forwardEcho)
			}
			id, err := perform(t.Context(), online.c, &op)
			if err != nil || id != "987654321" || len(paths) != 2 {
				t.Fatalf("perform: %s, %v, %v", id, err, paths)
			}
			online.handleFinished(result{op: op, id: id}, false, inbox.Row{})
			rows, _, _ := groups.store.Snapshot(nil, nil)
			found := false
			for i, row := range rows {
				if row.ID != op.id {
					continue
				}
				page, _, err := groups.store.Page(i, -1, 5)
				if err != nil || len(page) != 1 {
					t.Fatalf("unexpected contact echo count %d, %v", len(page), err)
				}
				card := page[0].Card().Contact
				if card == nil || card.UID != "102" || card.QRCodeURL != "https://qr.zalo.me/102" || (card.Phone != "") != (mode == "with-phone") {
					t.Error("contact lost QR, ID or phone preference during inbox ingestion")
				}
				found = true
			}
			if !found {
				t.Fatal("receipt did not register the target thread")
			}
			if social != nil {
				social.poll()
			} else {
				sheet.poll()
			}
			if social != nil || sheet != nil || len(online.requests) != 0 {
				t.Fatal("picker remained open or sent an extra copy")
			}
		})
	}
}

func TestContactPickerSelectionLimitAndPartialSend(t *testing.T) {
	contactShareFixture(t)
	for i := range 11 {
		groups.rows = append(groups.rows, inbox.Row{ID: model.ID(fmt.Sprintf("u3%02d", i)), Direct: true, Friend: true, Name: fmt.Sprintf("Liên hệ %02d", i)})
	}
	online.c = newBizTestClient(t, "999", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/friend/mget-qr" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		return bizJSONResponse(r, `{"error_code":0,"data":{}}`), nil
	})
	openSocial("contact", 0)
	d := social
	for i := range 10 {
		d.selectAt(i)
	}
	if len(d.contacts.selected) != 9 || len(d.picked) != 9 || !strings.Contains(d.msg, "9") {
		t.Fatal("incorrect nine-contact limit")
	}
	first := d.contacts.selected[0]
	d.commit()
	op := pollUntilCard(t)
	if len(online.requests) != 0 {
		t.Fatal("did not wait for receipt")
	}
	op.forwardDone <- nil
	op = pollUntilCard(t)
	op.forwardDone <- errors.New("fixture rejection")
	d.poll()
	if d.picked[first.id] || len(d.picked) != 8 || len(d.contacts.selected) != 8 || !strings.Contains(d.msg, "1/9") || d.contactBusy() {
		t.Fatalf("partial send %s: %v", d.msg, d.picked)
	}
	d.commit()
	op = pollUntilCard(t)
	d.close()
	op.forwardDone <- nil
	if d.poll() || len(online.requests) != 0 {
		t.Fatal("closed picker continued sending")
	}
}

func TestContactPickerRechecksIdentityAndPhone(t *testing.T) {
	for _, change := range []string{"phone", "block", "left", "account"} {
		t.Run(change, func(t *testing.T) {
			contactShareFixture(t)
			n := online
			n.c = newBizTestClient(t, "999", func(r *http.Request) (*http.Response, error) {
				return bizJSONResponse(r, `{"error_code":0,"data":{}}`), nil
			})
			openSocial("contact", 0)
			d := social
			d.input("anh nguyen", false)
			d.selectAt(0)
			d.commit()
			n.wg.Wait()
			switch change {
			case "phone":
				groups.store.SetFriendCard("102", "Bạn 102", "")
			case "block":
				groups.rows[1].Blocked = true
			case "left":
				groups.rows[0].Left = true
			case "account":
				online = &network{ctx: t.Context(), requests: make(chan operation, 1)}
			}
			d.poll()
			if len(n.requests) != 0 || len(online.requests) != 0 || social != nil && social.msg == "" {
				t.Fatal("sent after a stale change")
			}
		})
	}
}

func TestContactPickerSDLAndAccountPreference(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	contactShareFixture(t)
	a, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	online.archive = a
	old := theme
	defer func() { theme = old }()
	W, H, live = 940, 720, false
	initSDL(true)
	defer shutdown()
	live = true
	openSocial("contact", 0)
	d := social
	b := d.bounds()
	d.click(b.x+32, b.y+b.list+24)
	d.click(b.x+32, b.y+b.list+74)
	if !d.contacts.withPhone || len(d.contacts.selected) != 2 {
		t.Fatal("selection or initial consent control")
	}
	for i, v := range []struct {
		w, h  int
		style palette
	}{{940, 720, day}, {440, 388, night}} {
		W, H, theme = v.w, v.h, v.style
		b = d.bounds()
		l := d.contactLayout()
		if l.list.y+l.list.h > l.phone.y || l.phone.y+l.phone.h > l.send.y || l.selected.x < l.list.x+l.list.w {
			t.Fatalf("bad layout: %+v", l)
		}
		fill(0, 0, W, H, theme.field)
		d.draw()
		if dir := os.Getenv("FORWARD_SNAP_DIR"); dir != "" {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, b.x-6, b.y-6, b.w+12, b.h+12), filepath.Join(dir, fmt.Sprintf("share-contacts-%d.png", i)))
		}
	}
	l := d.contactLayout()
	d.click(b.x+l.phone.x+8, b.y+l.phone.y+10)
	d.click(b.x+l.selected.x+15, b.y+l.selected.y+15)
	if d.contacts.withPhone || len(d.picked) != 1 {
		t.Fatal("phone switch or removal failed")
	}
	d.close()
	openSocial("contact", 0)
	if social.contacts.withPhone {
		t.Fatal("forgot account preference")
	}
	social.close()
	online.archive = nil
	openSocial("contact", 0)
	if !social.contacts.withPhone {
		t.Fatal("preference leaked into another account")
	}
}
