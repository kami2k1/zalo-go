package desktop

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func broadcastFixture(t *testing.T, enabled, maxRecipients int) {
	t.Helper()
	forwardFixture(t)
	online.c = newBizTestClient(t, "777", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/login/getServerInfo" {
			t.Fatalf("unexpected HTTP path %s", r.URL.Path)
		}
		return bizJSONResponse(r, fmt.Sprintf(`{"error_code":0,"data":{"setttings":{"features":{
			"broadcast":{"isEnable":1,"broadcastAllLabels":false,"broadcastTag":["banthan"],"maxTimesADay":2,"delayTime":25},
			"ba_config":{"ba_pkg_config":{"broadcast_msg":{"enable":{"0":%d},"config":{
				"limit_conversations":{"0":%d},"enable_broadcast_msg_file_photo":{"0":1}
			}}}}
		}}}}`, enabled, maxRecipients)), nil
	})
	if _, err := online.c.Auth.GetServerInfo(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func takeBroadcast(t *testing.T) operation {
	t.Helper()
	select {
	case op := <-online.requests:
		if !op.direct || op.forwardDone == nil {
			t.Fatal("missing direct destination or delivery callback")
		}
		return op
	default:
		t.Fatal("missing outbound item")
		return operation{}
	}
}

func TestBroadcastPickerVisibilityFiltersLimitsAndDismissal(t *testing.T) {
	broadcastFixture(t, 0, 1)
	openBroadcastModal()
	if sheet != nil {
		t.Fatal("disabled account gained broadcast access")
	}
	broadcastFixture(t, 1, 1)
	groups.rows = append(groups.rows,
		inbox.Row{ID: "u777", Name: "Tôi", Direct: true, Friend: true},
		inbox.Row{ID: "u778", Name: "Ẩn", Direct: true, Friend: true},
		inbox.Row{ID: "u779", Name: "OA", Direct: true, Friend: true, IsOA: true},
		inbox.Row{ID: "u780", Name: "Mã hóa", Direct: true, Friend: true, LastE2EE: true})
	online.hidden.snapshot.Threads = map[model.ID]bool{"u778": true}
	groups.rows[7].Friend = true
	if broadcastLabelAllowed(currentBroadcastConfig(), "Nhãn khác") ||
		broadcastLabelAllowed(zalo.BroadcastConfig{Enabled: true, AllLabels: true}, "Bạn thân") {
		t.Fatal("ignored label policy")
	}
	openBroadcastForLabel(8)
	p := requireForwardDialog(t)
	if len(p.order) != 2 || !slices.Equal(p.matches, []model.ID{"u102"}) || p.layout().tabs[1].W != 0 ||
		p.noteFocus || sheet.ok != "Gửi" || p.recipientLimit() != 1 || !p.broadcast.config.Attachments {
		t.Fatalf("wrong broadcast picker order=%v visible=%v", p.order, p.matches)
	}
	sheet.typeText("anh")
	if !slices.Equal(p.matches, []model.ID{"u102"}) {
		t.Fatalf("accent folding lost: %v", p.matches)
	}
	p.key(sheet, 13, false)
	p.toggle("u106")
	if !slices.Equal(p.picked, []model.ID{"u102"}) || sheet.status == "" {
		t.Fatal("recipient limit ignored")
	}
	p.confirm()
	if !p.noteFocus || len(online.requests) != 0 {
		t.Fatal("blank broadcast sent or editor did not focus")
	}
	sheet.typeText("Thử")
	p.cancel()
	if sheet != nil || len(online.requests) != 0 || online.broadcastUsage != nil {
		t.Fatal("dismissal sent or counted a message")
	}
}

func TestBroadcastDeliveryStopsAtChangedFriendAndNeverReplays(t *testing.T) {
	for _, kind := range []string{"success", "unfriend", "e2ee", "hidden", "cancel", "failure", "account", "no-ack"} {
		t.Run(kind, func(t *testing.T) {
			forwardFixture(t)
			openBroadcastModal()
			p := requireForwardDialog(t)
			p.toggle("u102")
			p.toggle("u106")
			p.note = "  Lịch học  "
			p.confirm()
			p.confirm()
			op := takeBroadcast(t)
			if op.id != "u102" || op.action != "send" || op.text != "Lịch học" || online.broadcastUsage.Day != 1 {
				t.Fatal("wrong first recipient, payload or quota")
			}
			switch kind {
			case "unfriend":
				groups.rows[5].Friend = false
			case "e2ee":
				groups.rows[5].IsE2EE = true
			case "hidden":
				online.hidden.snapshot.Threads = map[model.ID]bool{"u106": true}
			case "cancel":
				p.cancel()
			case "account":
				online = &network{ctx: t.Context(), requests: make(chan operation, 1)}
			}
			if kind == "failure" {
				op.forwardDone <- errors.New("denied")
			} else if kind == "no-ack" {
				online.handleFinished(result{op: op}, false, inbox.Row{})
			} else {
				op.forwardDone <- nil
			}
			sheet.poll()
			if len(online.requests) != 0 {
				t.Fatal("next recipient sent before delay")
			}
			if sheet == p.owner {
				if p.send.resumeAt.IsZero() {
					t.Fatal("missing delay between recipients")
				}
				p.send.resumeAt = time.Now().Add(-time.Second)
				sheet.poll()
			}
			if kind == "success" {
				op = takeBroadcast(t)
				if op.id != "u106" || online.broadcastUsage.Day != 1 {
					t.Fatal("repeated recipient or counted twice")
				}
				op.forwardDone <- nil
				sheet.poll()
				if sheet != nil {
					t.Fatal("completed broadcast stayed open")
				}
			} else {
				if sheet == nil || len(sheet.rows) == 0 || len(online.requests) != 0 {
					t.Fatal("continued after a changed recipient or missing receipt")
				}
				before := "1/2"
				if kind == "account" || kind == "failure" || kind == "no-ack" {
					before = "0/2"
				}
				if !strings.Contains(sheet.rows[0].title, before) {
					t.Fatalf("report %q", sheet.rows[0].title)
				}
			}
		})
	}
}

func TestBroadcastQuotaUsesLocalCalendarAndAccountArchive(t *testing.T) {
	now := time.Date(2026, time.December, 31, 23, 30, 0, 0, time.FixedZone("ICT", 7*3600))
	u := broadcastUsage{now.UnixMilli(), 3, 9, 22}
	cfg := currentBroadcastConfig()
	cfg.PerDay, cfg.PerWeek, cfg.PerMonth = 3, 10, 25
	if v := u.at(now.Add(time.Hour)); v.Day != 0 || v.Month != 0 || v.Week != 9 {
		t.Fatalf("week crossing year: %+v", v)
	}
	if u.limit(cfg, now) == "" || u.limit(cfg, now.Add(time.Hour)) != "" || u.at(now.AddDate(0, 0, 4)).Week != 0 {
		t.Fatal("wrong account calendar limit")
	}
	root := t.TempDir()
	for i, account := range []model.ID{"100", "100", "101"} {
		a, err := openArchive(root, account)
		if err != nil {
			t.Fatal(err)
		}
		n := &network{archive: a}
		value, err := n.loadBroadcastUsage()
		if err != nil {
			t.Fatal(err)
		}
		if account == "101" && value.Day != 0 {
			t.Fatal("quota leaked across accounts")
		}
		if i == 1 && (value.Day != 1 || value.Week != 1 || value.Month != 1) {
			t.Fatalf("counter did not survive reopening: %+v", value)
		}
		if i == 0 {
			n.countBroadcast(now)
			n.broadcastUsage = nil
			if v, err := n.loadBroadcastUsage(); err != nil || v.Day != 1 {
				t.Fatal("missing queued account counter")
			}
		}
		if err := a.close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBroadcastAttachmentsPrecedeTextAndCannotLeakAcrossPeers(t *testing.T) {
	broadcastFixture(t, 1, 3)
	openBroadcastModal()
	p := requireForwardDialog(t)
	p.toggle("u102")
	p.toggle("u106")
	file := filepath.Join(t.TempDir(), "mẫu.txt")
	if err := os.WriteFile(file, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	p.addBroadcastFiles([]string{file}, true)
	if len(p.broadcast.files.items) != 0 {
		t.Fatal("non-image in photo picker")
	}
	l := p.layout()
	dropFilesAt([]string{file, file}, l.x+50, l.y+80)
	if len(online.requests) != 0 || len(p.broadcast.files.items) != 1 {
		t.Fatal("drop must stage files once and wait for confirmation")
	}
	p.note = "Đã đính kèm"
	p.confirm()
	for i, id := range []model.ID{"u102", "u106"} {
		op := takeBroadcast(t)
		if op.id != id || op.action != "upload" || op.file == p.broadcast.files.items[0] || op.file.sharedFileID != "" {
			t.Fatalf("incorrect file dispatch to %s", id)
		}
		op.file.sharedFileID = "first-only"
		op.forwardDone <- nil
		sheet.poll()
		op = takeBroadcast(t)
		if op.id != id || op.action != "send" || op.text != p.note {
			t.Fatalf("wrong text order for %s", id)
		}
		op.forwardDone <- nil
		sheet.poll()
		if i == 0 {
			p.send.resumeAt = time.Now().Add(-time.Second)
			sheet.poll()
		}
	}
	if sheet != nil || online.broadcastUsage.Day != 1 {
		t.Fatal("bad completion or quota")
	}
}

func TestBroadcastLongTextUTF8(t *testing.T) {
	text := strings.Repeat("🎨đi", 1200)
	var b strings.Builder
	for _, m := range broadcastTextParts(text) {
		if len(m.Text) > 3000 || !utf8.ValidString(m.Text) || !m.Plain {
			t.Fatal("invalid text boundary")
		}
		b.WriteString(m.Text)
	}
	if b.String() != text {
		t.Fatal("lost text")
	}
}

func TestBroadcastSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	broadcastFixture(t, 1, 10)
	old := theme
	defer func() { theme = old }()
	W, H, live = 1024, 740, false
	initSDL(true)
	defer shutdown()
	people = slices.Clone(sampleThreads)
	for i, r := range groups.rows {
		if i < len(people) {
			people[i].name = r.Name
		}
	}
	openBroadcastModal()
	p := requireForwardDialog(t)
	p.toggle("u102")
	tapForwardRect(p.layout().note)
	sheet.typeText("Cả nhóm hẹn nhau lúc 19 giờ nhé!")
	for _, tc := range []struct {
		name string
		w, h int
		pal  palette
	}{{"light", 1024, 740, day}, {"dark", 440, 358, night}} {
		W, H, theme = tc.w, tc.h, tc.pal
		l := p.layout()
		fill(0, 0, W, H, theme.field)
		sheet.draw()
		if l.file.W == 0 || l.photo.X+l.photo.W > l.file.X || l.list.Y+l.list.H > l.preview.Y || l.preview.Y+l.preview.H > l.note.Y || !p.noteFocus {
			t.Fatalf("broken picker layout %+v", l)
		}
		if dir := os.Getenv("FORWARD_SNAP_DIR"); dir != "" {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, l.x-8, l.y-8, l.w+16, l.h+16), filepath.Join(dir, "broadcast-"+tc.name+".png"))
		}
	}
	p.cancel()
}
