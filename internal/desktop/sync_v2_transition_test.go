package desktop

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestSync2IndexedIDsTransitionLateServer(t *testing.T) {
	for _, tc := range []struct {
		name, partition                                string
		cloud, sameIdentity, tombstone, canonicalFirst bool
	}{
		{"cloud-key-occupied-first", "oneone/999", true, false, false, false},
		{"cloud-key-occupied-after", "oneone/999", true, false, false, true},
		{"group-promote", "group/41", false, true, false, false},
		{"group-promote-after-delete", "group/41", false, true, true, false},
		{"group-server-before-phone", "group/41", false, true, false, true},
		{"group-server-delete-before-phone", "group/41", false, true, true, true},
		{"direct-promote", "oneone/201", false, true, false, false},
		{"direct-promote-after-delete", "oneone/201", false, true, true, false},
		{"document-same-note", "oneone/999", true, true, false, false},
		{"document-hidden-same-note", "oneone/999", true, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, s, _, _, _ := openTestTransferSetup(t, "100")
			from := "201"
			if tc.cloud {
				a.SetCloudThread("u999")
				from = "0"
			}
			p := indexedV2Text("0", 77, from, 200)
			v := indexedV2Text("901", 77, from, 200)
			if !tc.sameIdentity {
				v = indexedV2Text("77", 89, "202", 201)
				v.Content = "server-only"
			}
			decode := func(m syncwire.Sync2Message) []TransferMessageEntry {
				return decodeIndexedV2(t, syncwire.Sync2Partition{ID: tc.partition, Messages: []syncwire.Sync2Message{m}})
			}
			one, two := decode(p), decode(v)
			if tc.canonicalFirst {
				one, two = two, one
			}
			id := one[0].ThreadID
			imp := func(entries []TransferMessageEntry) TransferImportReport {
				r, e := s.ImportTransferBatch(t.Context(), "100", entries, nil)
				if e != nil {
					t.Fatal(e)
				}
				return r
			}
			read := func() []inbox.Message {
				p, e := a.window(t.Context(), id, inbox.Message{}, false)
				if e != nil {
					t.Fatal(e)
				}
				return p
			}
			imp(one)
			if tc.tombstone {
				m := read()[0]
				m.Recalled = true
				m.DeletedForMe = true
				if e := a.flush([]record{{id: id, msg: m, recall: true}}); e != nil {
					t.Fatal(e)
				}
			}
			r := imp(two)
			rows := read()
			canonical := false
			for _, m := range rows {
				if m.ID == v.GlobalID && m.Text == v.Content {
					canonical = true
				}
			}
			if tc.tombstone {
				if len(rows) != 0 {
					t.Fatalf("deleted row resurfaced: rows=%d inserted=%d canonical=%v", len(rows), r.Imported, canonical)
				}
				return
			}
			want := 2
			if tc.sameIdentity {
				want = 1
			}
			if len(rows) != want || !canonical {
				t.Fatalf("rows=%d want=%d canonical=%v ins=%d dup=%d", len(rows), want, canonical, r.Imported, r.Deduplicated)
			}
		})
	}
}

func TestSync2IndexedIDsTransitionZeroClientReplay(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		t.Run(map[bool]string{false: "present", true: "deleted"}[deleted], func(t *testing.T) {
			a, store, _, _, _ := openTestTransferSetup(t, "100")
			noCli := indexedV2Text("0", 0, "201", 200)
			batch := func(anchor string) {
				_, err := store.ImportTransferBatch(t.Context(), "100", decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{noCli, indexedV2Text(anchor, 99, "205", 500)}}), nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			batch("999")
			if deleted {
				if e := a.flush([]record{{id: "41", msg: inbox.Message{ID: "999_000", At: 200, Recalled: true, DeletedForMe: true}, recall: true}}); e != nil {
					t.Fatal(e)
				}
			}
			batch("1000")
			page, e := a.window(t.Context(), model.ID("41"), inbox.Message{}, false)
			if e != nil {
				t.Fatal(e)
			}
			n := 0
			for _, m := range page {
				if m.UID == "201" && m.At == 200 {
					n++
				}
			}
			if deleted && n > 0 || !deleted && n != 1 {
				t.Fatalf("same zero-client row after anchor change: count=%d deleted=%v", n, deleted)
			}
		})
	}
}

func TestSync2IndexedIDsTransitionCollidingDifferentContent(t *testing.T) {
	a, s, _, _, _ := openTestTransferSetup(t, "100")
	p := indexedV2Text("0", 77, "201", 200)
	q := p
	q.Content = "distinct"
	x := indexedV2Text("901", 95, "201", 301)
	rows := decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: []syncwire.Sync2Message{p, q, x}})
	r, e := s.ImportTransferBatch(t.Context(), "100", rows, nil)
	if e != nil {
		t.Fatal(e)
	}
	page, e := a.window(t.Context(), "41", inbox.Message{}, false)
	if e != nil || len(page) != 3 {
		t.Fatalf("different body lost: n=%d imported=%d dedup=%d err=%v", len(page), r.Imported, r.Deduplicated, e)
	}
}

func TestSync2IndexedIDsUndoBeforeMessageAndRenumber(t *testing.T) {
	for _, first := range []bool{true, false} {
		t.Run(map[bool]string{true: "undo-first", false: "body-first"}[first], func(t *testing.T) {
			a, s, _, _, _ := openTestTransferSetup(t, "100")
			body := indexedV2Text("0", 77, "201", 4001)
			recall := body
			recall.MsgType = syncwire.Sync2MsgTypeUndo
			recall.Content = ""
			peer := indexedV2Text("0", 77, "202", 4001)
			send := func(rows ...syncwire.Sync2Message) {
				t.Helper()
				_, err := s.ImportTransferBatch(t.Context(), "100", decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: rows}), nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			if !first {
				send(body, indexedV2Text("902", 83, "203", 4003))
			}
			send(recall, indexedV2Text("903", 84, "203", 4004))
			send(peer, body, indexedV2Text("904", 85, "203", 4005))
			body.GlobalID = "923"
			send(body)
			page, err := a.window(t.Context(), "41", inbox.Message{}, false)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, m := range page {
				if m.UID == "201" {
					t.Fatalf("recalled row visible after reanchoring: %s", m.ID)
				}
				if m.UID == "202" {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("another sender's row affected by recall: %d", n)
			}
		})
	}
}

func TestSync2IndexedIDsRollbackDuringCanonicalPromotion(t *testing.T) {
	a, s, _, _, _ := openTestTransferSetup(t, "100")
	a.SetCloudThread("u999")
	phone := indexedV2Text("0", 77, "0", 4001)
	official := phone
	official.GlobalID = "901"
	clash := indexedV2Text("77", 89, "201", 4002)
	write := func(rows ...syncwire.Sync2Message) error {
		_, err := s.ImportTransferBatch(t.Context(), "100", decodeIndexedV2(t, syncwire.Sync2Partition{ID: "oneone/999", Messages: rows}), &TransferCheckpoint{Mode: ModePhoneTransferV2})
		return err
	}
	if err := write(phone); err != nil {
		t.Fatal(err)
	}
	s.beforeCommitHook = func(*sql.Tx) error { return errors.New("fixture rollback") }
	if err := write(clash, official); err == nil {
		t.Fatal("rollback was skipped")
	}
	s.beforeCommitHook = nil
	page, err := a.window(t.Context(), "u999", inbox.Message{}, false)
	if err != nil || len(page) != 1 || page[0].ID != "77" || page[0].UID != "100" {
		t.Fatalf("partial promotion rows=%d err=%v", len(page), err)
	}
	for range 2 {
		if err := write(clash, official, phone); err != nil {
			t.Fatal(err)
		}
	}
	page, err = a.window(t.Context(), "u999", inbox.Message{}, false)
	if err != nil || len(page) != 2 || page[0].ID != "77" || page[0].UID != "201" || page[1].ID != "901" || page[1].UID != "100" {
		t.Fatalf("promoted cloud rows=%d err=%v", len(page), err)
	}
}

func TestSync2IndexedIDsKeepUnrelatedGlobalIDsWithSameSource(t *testing.T) {
	a, s, _, _, _ := openTestTransferSetup(t, "100")
	pending := indexedV2Text("0", 77, "201", 4001)
	x, y := pending, pending
	x.GlobalID = "901"
	y.GlobalID = "902"
	for _, messages := range [][]syncwire.Sync2Message{{pending}, {x, y}, {y, x, pending}} {
		_, err := s.ImportTransferBatch(t.Context(), "100", decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: messages}), nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	page, err := a.window(t.Context(), "41", inbox.Message{}, false)
	if err != nil || len(page) != 2 || page[0].ID == page[1].ID || page[0].HasProvisionalID() || page[1].HasProvisionalID() {
		t.Fatalf("collapsed two server IDs rows=%d err=%v", len(page), err)
	}
}

func TestSync2IndexedIDsEarlierCanonicalRecallBlocksOnlyUnconfirmedReplay(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(map[bool]string{true: "empty-first", false: "body-first"}[early], func(t *testing.T) {
			a, s, _, _, _ := openTestTransferSetup(t, "100")
			send := func(rows ...syncwire.Sync2Message) {
				_, err := s.ImportTransferBatch(t.Context(), "100", decodeIndexedV2(t, syncwire.Sync2Partition{ID: "group/41", Messages: rows}), nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			body := indexedV2Text("901", 77, "201", 200)
			other := body
			other.GlobalID = "902"
			undo := body
			undo.MsgType = syncwire.Sync2MsgTypeUndo
			undo.Content = ""
			if !early {
				send(body)
			}
			send(undo)
			pending := body
			pending.GlobalID = "0"
			peer := indexedV2Text("0", 77, "202", 200)
			send(pending, peer)
			send(other)
			page, err := a.window(t.Context(), "41", inbox.Message{}, false)
			if err != nil {
				t.Fatal(err)
			}
			var visible, distinct int
			for _, m := range page {
				if m.ID == "902" {
					visible++
				}
				if m.UID == "202" {
					distinct++
				}
			}
			if len(page) != 2 || visible != 1 || distinct != 1 {
				t.Fatalf("rows=%d, unrelated server key=%d, peer=%d", len(page), visible, distinct)
			}
		})
	}
}
