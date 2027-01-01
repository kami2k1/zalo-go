package desktop

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func docViewPair(kind model.MsgType) (inbox.Message, inbox.Message) {
	payload := json.RawMessage(`{"checksum":"media-signature","fileSize":200,"fileName":"sample"}`)
	if kind == model.MsgTypeSticker {
		payload = json.RawMessage(`{"id":"71","catId":33}`)
	}
	m := inbox.Message{ID: "501", GlobalID: "501", ClientID: "25", UID: "101", Self: true, ThreadID: "u999", At: 1719000000000, Text: "server preview", Status: inbox.StatusDelivered, Extra: inbox.Extra{Type: kind, Payload: payload}.Encode()}
	p := m
	p.ID, p.GlobalID, p.Text, p.At, p.Status = "25", "25", "phone preview", m.At-3000, inbox.StatusSeen
	return p, m
}

func TestDocumentViewConflictingMediaKeepBoth(t *testing.T) {
	testSocialState(t)
	n := &network{c: newSyncP2Client(t, "101", "999", nil)}
	p, m := docViewPair(model.MsgTypeFile)
	p.Extra = inbox.Extra{Type: model.MsgTypeFile, Payload: json.RawMessage(`{"checksum":"different","fileSize":200,"fileName":"sample"}`)}.Encode()
	if len(n.pendingPage("u999", []inbox.Message{p, m})) != 2 {
		t.Fatal("discarded an independent document with a reused client ID")
	}
}

func TestDocumentControlEnvelopeCannotConfirmSend(t *testing.T) {
	for _, kind := range []model.MsgType{inbox.MsgTypeDelete, model.MsgTypeUndo} {
		m := inbox.Message{ID: "719", ClientID: "5", Self: true, Extra: inbox.Extra{Type: kind}.Encode()}
		if hasHistoryAck(&m) {
			t.Error("control acknowledged a send")
		}
	}
	m := inbox.Message{ID: "719", ClientID: "5", Self: true, Extra: inbox.Extra{Type: inbox.MsgTypeDeleteAll}.Encode()}
	if !hasHistoryAck(&m) {
		t.Error("typed visible message mistaken for a private control")
	}
}

func TestDocumentViewDuplicateDoesNotReappearOnScrollSDL(t *testing.T) {
	draw := albumJumpSDL(t, 0)
	online.c = newSyncP2Client(t, "101", "999", nil)
	online.current = "u999"
	groups.rows[0] = inbox.Row{ID: "u999"}
	orig, auth := docViewPair(model.MsgTypeFile)
	mid := inbox.Message{ID: "204", ThreadID: "u999", Text: "middle", Plain: true, At: auth.At - 500}
	groups.page = []inbox.Message{auth, mid, orig}
	raw := slices.Clone(groups.page)
	for _, pixels := range []int{0, 6, 12, 3, 0} {
		groups.scrollPixels = pixels
		draw()
		if _, ok := timelineFindBubble(auth.ID); !ok {
			t.Fatal("lost authoritative document")
		}
		if _, ok := timelineFindBubble(mid.ID); !ok {
			t.Fatal("lost distinct intermediate row")
		}
		if _, ok := timelineFindBubble(orig.ID); ok {
			t.Fatal("scroll restored the duplicate")
		}
		if !slices.Equal(raw, groups.page) || groups.pageOffset != 0 || groups.scrollPixels != pixels {
			t.Fatal("drawing changed the raw page or its anchor")
		}
	}
}

func TestDocumentViewOnlyPromotesUniqueMatchingMedia(t *testing.T) {
	for _, kind := range []model.MsgType{model.MsgTypePhoto, model.MsgTypeSticker, model.MsgTypeFile} {
		p, m := docViewPair(kind)
		for _, id := range []string{"25", "502_000", "503_1007"} {
			p.ID, p.GlobalID, p.UID = id, id, "0"
			for _, page := range [][]inbox.Message{{p, m}, {m, p}} {
				before := slices.Clone(page)
				var v documentView
				got := v.prepare(page, "u999", "101")
				if len(got) != 1 || got[0] != m || v.canonical(p.ID) != m.ID || !slices.Equal(page, before) {
					t.Fatal("did not retain only the genuine row and its own delivery state")
				}
				if got := testing.AllocsPerRun(100, func() { v.prepare(page, "u999", "101") }); got != 0 {
					t.Fatalf("stationary view allocated %.1f objects", got)
				}
				page[0].Pinned = true
				if len(v.prepare(page, "u999", "101")) != 2 {
					t.Fatal("stale alias after metadata change")
				}
			}
		}
	}
}

func TestDocumentViewRejectsAmbiguousOrIneligibleRows(t *testing.T) {
	for _, reason := range []string{"author", "owner", "self", "id", "client", "thread", "scope", "time", "zero time", "ttl", "transient", "expired", "recall", "hidden", "pending", "failed", "outbox", "quote", "quote body", "album", "index", "size", "checksum", "file name", "caption", "text", "kind", "sticker", "pack", "blank", "multi", "twin", "id collision", "explicit global"} {
		t.Run(reason, func(t *testing.T) {
			p, m := docViewPair(model.MsgTypeFile)
			owner, scope := model.ID("101"), model.ID("u999")
			change := func(row *inbox.Message, raw string) {
				x := row.Details()
				x.Payload = json.RawMessage(raw)
				row.Extra = x.Encode()
			}
			var extra []inbox.Message
			switch reason {
			case "author":
				p.UID = "202"
			case "owner":
				owner = "404"
			case "self":
				p.Self = false
			case "id":
				p.ID, p.GlobalID = "99", "99"
			case "client":
				m.ClientID = "301"
			case "thread":
				m.ThreadID = "u123"
			case "scope":
				scope = "u202"
			case "time":
				p.At = m.At - 60_001
			case "zero time":
				p.At = 0
			case "ttl":
				m.Expires = m.At + 1000
			case "transient":
				p.Transient = true
			case "expired":
				p.Expired = true
			case "recall":
				m.Recalled = true
			case "hidden":
				p.DeletedForMe = true
			case "pending":
				p.Status = inbox.StatusPending
			case "failed":
				m.Status = inbox.StatusFailed
			case "outbox":
				p.LocalID = "temp"
			case "quote":
				p.Quote = "changed"
			case "quote body":
				x := m.Details()
				x.Quote = &model.QuoteData{Msg: "original"}
				m.Extra = x.Encode()
			case "album":
				change(&m, `{"checksum":"media-signature","fileSize":200,"albumId":"x","idInGroup":2}`)
			case "index":
				change(&m, `{"checksum":"media-signature","fileSize":200,"albumId":"x","idInGroup":2}`)
				change(&p, `{"checksum":"media-signature","fileSize":200,"albumId":"x","idInGroup":1}`)
			case "size":
				change(&p, `{"checksum":"media-signature","fileSize":21}`)
			case "checksum":
				change(&p, `{"checksum":"other","fileSize":200}`)
			case "file name":
				change(&p, `{"checksum":"media-signature","fileSize":200,"fileName":"different"}`)
			case "caption":
				change(&p, `{"checksum":"media-signature","fileSize":200,"caption":"different"}`)
			case "text":
				p, m = docViewPair(model.MsgTypeText)
			case "kind":
				_, m = docViewPair(model.MsgTypePhoto)
			case "sticker":
				p, m = docViewPair(model.MsgTypeSticker)
				change(&p, `{"id":72,"catId":33}`)
			case "pack":
				p, m = docViewPair(model.MsgTypeSticker)
				change(&p, `{"id":71,"catId":44}`)
			case "blank":
				p, m = docViewPair(model.MsgTypeSticker)
				change(&m, `{"id":71}`)
			case "multi":
				other := m
				other.ID, other.GlobalID = "702", "702"
				extra = append(extra, other)
			case "twin":
				other := p
				other.ID, other.GlobalID = "502_000", "502_000"
				extra = append(extra, other)
			case "id collision":
				other := p
				other.ClientID = "43"
				extra = append(extra, other)
			case "explicit global":
				p.ID, p.GlobalID = "502_001", "612"
			}
			page := append([]inbox.Message{p, m}, extra...)
			if len(documentViewAliases(page, scope, owner)) != 0 {
				t.Fatal("ambiguous or ineligible attachment suppressed")
			}
		})
	}
}

func TestDocumentViewScrollAtRawDuplicateEdgesSDL(t *testing.T) {
	draw := albumJumpSDL(t, 0)
	online.c = newSyncP2Client(t, "101", "999", nil)
	online.current = "u999"
	groups.rows[0] = inbox.Row{ID: "u999"}
	p, m := docViewPair(model.MsgTypeFile)
	distinct := inbox.Message{ID: "204", ThreadID: "u999", Text: "middle", Plain: true, At: m.At - 500}
	groups.page = []inbox.Message{m, distinct, p}
	groups.pageOffset = 1
	groups.scrollPixels = 5
	groups.captureScrollAnchor()
	draw()
	if first, after := groups.timelineRow(1); first != 1 || after != 3 {
		t.Fatal("tail placeholder created a wheel stop")
	}
	groups.extendPage(syncResult{historyOK: true, history: []inbox.Message{{ID: "110", ThreadID: "u999", At: p.At - 45, Text: "older", Plain: true}}}, p, true)
	if len(groups.page) != 4 || groups.pageOffset != 3 || groups.page[3].ID != "110" {
		t.Fatal("raw last edge was rejected when the alias was hidden")
	}
	draw()
	groups.pageOffset = 2
	groups.highlight(p.ID)
	draw()
	if groups.highlightID != m.ID || groups.pageOffset != 0 {
		t.Fatal("explicit search jump selected hidden duplicate")
	}
	p.At = m.At + 1500
	groups.page = []inbox.Message{p, m, distinct}
	groups.pageOffset = 0
	groups.scrollPixels = 4
	groups.captureScrollAnchor()
	draw()
	if first, after := groups.timelineRow(0); first != 0 || after != 2 {
		t.Fatal("first placeholder created a wheel stop")
	}
	if _, ok := timelineFindBubble(m.ID); !ok {
		t.Fatal("first visible media lost after prepending alias")
	}
	if groups.page[0].ID != p.ID || groups.pageOffset != 0 || timelineState.anchorID != p.ID {
		t.Fatal("raw anchor moved while drawing")
	}
}

func TestDocumentViewAlbumPaintedOnceSDL(t *testing.T) {
	draw := albumJumpSDL(t, 0)
	online.c = newSyncP2Client(t, "101", "999", nil)
	online.current = "u999"
	groups.rows[0] = inbox.Row{ID: "u999"}
	p, m := docViewPair(model.MsgTypePhoto)
	m.Extra = inbox.Extra{Type: model.MsgTypePhoto, Payload: json.RawMessage(`{"checksum":"abc","fileSize":12,"albumId":"333","idInGroup":1,"totalItemInGroup":2}`)}.Encode()
	p.Extra = m.Extra
	other := m
	other.ID, other.GlobalID, other.ClientID = "502", "502", "26"
	other.Extra = inbox.Extra{Type: model.MsgTypePhoto, Payload: json.RawMessage(`{"checksum":"xyz","fileSize":20,"albumId":"333","idInGroup":2,"totalItemInGroup":2}`)}.Encode()
	groups.page = []inbox.Message{other, p, m}
	groups.scrollPixels = 2
	draw()
	for idx := range groups.page {
		if lo, hi := groups.timelineRow(idx); lo != 0 || hi != 3 {
			t.Fatal("wheel row disagrees with the two painted album members")
		}
	}
	if len(timelineState.albums.page) != 2 || len(timelineState.albums.heads) != 1 {
		t.Fatal("alias created a second album or extra tile")
	}
}

func TestDocumentViewCrossArchiveBoundarySDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("hidden SDL")
	}
	const thread model.ID = "u999"
	a, err := openArchive(t.TempDir(), "101")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.SetCloudThread(thread)
	const base = 1719000000000
	rows := make([]inbox.Message, historyWindow+2*inbox.MaxPage+1)
	for i := range rows {
		rows[i] = inbox.Message{ID: strconv.Itoa(10000 + i), ThreadID: thread.String(), UID: "101", Self: true, Plain: true, At: base - int64(i*1000), Text: strings.Repeat("view ", 8+i%5)}
	}
	for seq, pos := range []int{inbox.MaxPage - 1, 2*inbox.MaxPage - 1, historyWindow - 1} {
		p, m := docViewPair(model.MsgTypeFile)
		p.ID = strconv.Itoa(500 + seq)
		p.GlobalID, p.ClientID, m.ClientID = p.ID, p.ID, p.ID
		m.ID = strconv.Itoa(2500 + seq)
		m.GlobalID = m.ID
		if seq != 1 {
			m, p = p, m
		}
		m.At, p.At = rows[pos].At, rows[pos+1].At
		rows[pos], rows[pos+1] = m, p
	}
	for _, m := range rows {
		a.Put(thread, m)
	}
	if a.Flush() != nil {
		t.Fatal("cannot load fixture")
	}
	checkDocumentWheelSDL(t, a, thread, false)
}

func TestDocumentViewWindowKeepsAdjacentAmbiguity(t *testing.T) {
	const thread model.ID = "u999"
	a, err := openArchive(t.TempDir(), "101")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.SetCloudThread(thread)
	p, m := docViewPair(model.MsgTypeSticker)
	p.At = m.At + 5
	token := inbox.Message{ID: "801", At: m.At - 100}
	other := m
	other.ID, other.GlobalID, other.At = "502", "502", m.At-1
	for _, x := range []inbox.Message{p, m, other} {
		a.Put(thread, x)
	}
	for i := 1; i < inbox.MaxPage; i++ {
		a.Put(thread, inbox.Message{ID: strconv.Itoa(900 + i), At: p.At + int64(i), Self: true, ThreadID: thread.String(), Plain: true, Text: "page"})
	}
	if a.Flush() != nil {
		t.Fatal("fixture flush failed")
	}
	plain, err := a.page(t.Context(), thread, inbox.Message{})
	if err != nil || len(plain) != inbox.MaxPage || plain[len(plain)-1].ID != p.ID {
		t.Fatal("unexpected raw edge")
	}
	view, err := documentViewWindow(t.Context(), a, thread, inbox.Message{}, false)
	if err != nil || len(view) != inbox.MaxPage+2 || len(documentViewAliases(view, thread, a.owner)) != 0 {
		t.Fatal("missed conflicting ID beyond the edge")
	}
	a.SetCloudThread("u888")
	plain2, err := documentViewWindow(t.Context(), a, thread, inbox.Message{}, false)
	if err != nil || !slices.Equal(plain, plain2) {
		t.Fatal("neighbor scan escaped the active documents thread")
	}
	back, e := documentViewWindow(t.Context(), a, thread, token, true)
	if e != nil || len(back) != inbox.MaxPage || back[len(back)-1].ID != other.ID {
		t.Fatal("wrong reverse raw edge")
	}
}
