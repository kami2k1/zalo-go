package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestInitialPreloadUsesArchiveCursorsBeforeDirectoryRestore(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.Put("23", inbox.Message{ID: "2300", GlobalID: "9300", At: 1000, Text: "Nhóm đã lưu"})
	a.Put("u77", inbox.Message{ID: "7700", GlobalID: "9700", At: 2000, Text: "Tin riêng đã lưu"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	var requests int
	var cursors map[string]string
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/preloadconvers/get-last-msgs" {
			t.Fatalf("unexpected request %s", req.URL.Path)
		}
		requests++
		params := decryptSyncP2QueryParams(t, req)
		raw, ok := params["threadIdLocalMsgId"].(string)
		if !ok || json.Unmarshal([]byte(raw), &cursors) != nil {
			t.Fatalf("missing archive cursor payload: %+v", params)
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupMsgs":[{"msgId":"9301","uidFrom":"12","idTo":"g23","ts":3000,"msgType":"webchat","content":"Tin mới từ máy chủ"}]}}`), nil
	})
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 0 {
		t.Fatal("fixture must begin with empty RAM store")
	}
	if !preloadWithArchive(t.Context(), c, s, a) {
		t.Fatal("initial server preload failed")
	}
	if requests != 1 || cursors["23_1"] != "9300" || cursors["77_0"] != "9700" {
		t.Fatalf("empty Store lost persisted global cursors: requests=%d cursors=%v", requests, cursors)
	}
	rows, _, _ = s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].ID != "23" || rows[0].LastID != "9301" || rows[0].Preview != "Tin mới từ máy chủ" {
		t.Fatalf("initial HTTP response did not populate latest group preview: %+v", rows)
	}
}

func TestOlderDirectoryRestoreDoesNotOverwriteNewServerPreview(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.writeSetting(directoryKey, []storedThread{{ID: "23", Name: "Nhóm đã lưu"}}); err != nil {
		t.Fatal(err)
	}
	a.Put("23", inbox.Message{ID: "2300", At: 1000, Text: "Tin cũ trên máy"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Backfill(event.GroupMessage{GroupID: "23", Message: model.Message{MsgID: "2301", IDTo: "g23", UIDFrom: "12", MsgType: model.MsgTypeText, Content: "Tin mới từ máy chủ", TimestampMS: 3000}})
	before := s.Stats()
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].LastID != "2301" || rows[0].At != 3000 || rows[0].Preview != "Tin mới từ máy chủ" {
		t.Fatalf("late local restore overwrote latest message: %+v", rows)
	}
	if rows[0].Name != "Nhóm đã lưu" {
		t.Fatalf("late local restore lost the missing cached name: %+v", rows[0])
	}
	if after := s.Stats(); after.Accepted != before.Accepted || after.Unread != before.Unread {
		t.Fatalf("local restore generated duplicate message or unread: before=%+v after=%+v", before, after)
	}
	page, _, err := s.Page(0, -1, 10)
	if err != nil || len(page) != 1 || page[0].ID != "2301" {
		t.Fatalf("local restore changed live history: page=%+v err=%v", page, err)
	}
}

func TestDirectoryRestoreFailureDoesNotBlockIndependentInitialPreload(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.writeSetting(directoryKey, "wrong directory type"); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	n := &network{archive: a, ctx: ctx, wg: &wg}
	n.openDirectory(s)
	var requests int
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/preloadconvers/get-last-msgs" {
			t.Fatalf("unexpected request %s", req.URL.Path)
		}
		requests++
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupMsgs":[{"msgId":"2301","uidFrom":"12","idTo":"g23","ts":3000,"msgType":"webchat","content":"Tin mới dù thư mục lỗi"}]}}`), nil
	})
	// Mirrors login's independent eager request. A local directory failure
	// must not suppress this real mock-HTTP request or its response.
	if !preloadWithArchive(ctx, c, s, a) {
		t.Fatal("directory failure blocked server preload")
	}
	wg.Wait()
	select {
	case err := <-n.directory.loading:
		if err == nil {
			t.Fatal("fixture did not reproduce directory error")
		}
	default:
		t.Fatal("directory restore did not finish")
	}
	rows, _, _ := s.Snapshot(nil, nil)
	if requests != 1 || len(rows) != 1 || rows[0].LastID != "2301" || rows[0].Preview != "Tin mới dù thư mục lỗi" {
		t.Fatalf("initial request/preview missing after directory failure: requests=%d rows=%+v", requests, rows)
	}
}
