package desktop

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const testSyncP2Key = "MDEyMzQ1Njc4OWFiY2RlZg=="

func newSyncP2Client(t testing.TB, selfID, sendToMeID model.ID, handler func(req *http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	return newSyncP2ConfiguredClient(t, selfID, sendToMeID, nil, handler)
}
func newSyncP2ConfiguredClient(t testing.TB, selfID, sendToMeID model.ID, policy *zalo.PhoneSyncConfig, handler func(req *http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		PhoneSync:  policy,
		SelfID:     selfID,
		Send2MeID:  sendToMeID,
		DecryptKey: testSyncP2Key,
		ZPWVersion: 694,
		ZPWType:    24,
		LoginType:  24,
		ServiceDomains: map[string]string{
			"chat":                "https://mock.invalid",
			"group":               "https://mock.invalid",
			"group_cloud_message": "https://mock.invalid",
			"profile":             "https://mock.invalid",
			"conversation":        "https://mock.invalid",
			"group_board":         "https://mock.invalid",
			"friend_board":        "https://mock.invalid",
			"file":                "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "session-p2.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile:    path,
		HandlerWorkers: 1,
		HTTPClient:     &http.Client{Transport: fakeTransport(handler)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func decryptSyncP2QueryParams(t testing.TB, req *http.Request) map[string]any {
	t.Helper()
	encoded := req.URL.Query().Get("params")
	if encoded == "" {
		if err := req.ParseForm(); err == nil {
			encoded = req.Form.Get("params")
		}
	}
	if encoded == "" {
		t.Fatalf("missing encrypted params in %s %s", req.Method, req.URL.String())
	}
	key, err := base64.StdEncoding.DecodeString(testSyncP2Key)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("base64 decode params: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		t.Fatalf("invalid ciphertext len %d", len(ct))
	}
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(plain, ct)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("bad pkcs7 padding %d", pad)
	}
	var out map[string]any
	if err := json.Unmarshal(plain[:len(plain)-pad], &out); err != nil {
		t.Fatalf("unmarshal params %q: %v", string(plain[:len(plain)-pad]), err)
	}
	return out
}

func syncP2JSONResp(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Request:    req,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func saveSyncP2UIState() func() {
	oldG, oldN, oldSel, oldLive, oldLocal, oldPeople := groups, online, selected, live, local, people
	oldW, oldH, oldOffset, oldHover := W, H, offset, hovering
	oldBanner, oldQuery, oldUnread, oldContacts := syncBannerRect, query, unread, contactsOnly
	local = nil
	live = true
	query = ""
	unread = false
	contactsOnly = false
	offset = 0
	hovering = -1
	syncBannerRect = shellRect{}
	return func() {
		dismissSheet()
		groups, online, selected, live, local, people = oldG, oldN, oldSel, oldLive, oldLocal, oldPeople
		W, H, offset, hovering = oldW, oldH, oldOffset, oldHover
		syncBannerRect, query, unread, contactsOnly = oldBanner, oldQuery, oldUnread, oldContacts
	}
}

func settleSyncP2Fetch(t *testing.T, n *network, wg *sync.WaitGroup) {
	t.Helper()
	for attempts := 0; attempts < 3 && groups.syncing; attempts++ {
		n.due = time.Now().Add(-time.Second)
		n.tick()
		wg.Wait()
		for len(n.ready) > 0 {
			n.tick()
		}
	}
	if groups.syncing {
		t.Fatal("sync fetch did not settle")
	}
}

func TestSyncP2AutomaticCloudV2OpenScrollAndRange(t *testing.T) {
	oldG, oldN, oldSel, oldLive, oldLocal, oldPeople := groups, online, selected, live, local, people
	defer func() {
		groups, online, selected, live, local, people = oldG, oldN, oldSel, oldLive, oldLocal, oldPeople
	}()
	local = nil
	live = true

	var mu sync.Mutex
	type recordedCall struct {
		path   string
		nretry string
		params map[string]any
	}
	var calls []recordedCall
	oldCallCount := 0

	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/group/history" {
			t.Errorf("retired /api/group/history must never be called")
			return syncP2JSONResp(req, 404, `{"error_code":404}`), nil
		}
		if req.URL.Path == "/api/board/list" || !strings.HasPrefix(req.URL.Path, "/api/cm/") {
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"items":[]}}`), nil
		}
		params := decryptSyncP2QueryParams(t, req)
		mu.Lock()
		calls = append(calls, recordedCall{
			path:   req.URL.Path,
			nretry: req.URL.Query().Get("nretry"),
			params: params,
		})
		recentCalls := 0
		for _, c := range calls {
			if c.path == "/api/cm/getrecentv2" {
				recentCalls++
			}
		}
		if req.URL.Path == "/api/cm/getoldv2" {
			oldCallCount++
		}
		curOldCall := oldCallCount
		mu.Unlock()

		switch req.URL.Path {
		case "/api/cm/getrecentv2":
			if recentCalls == 1 {
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"50","groupMsgs":[
					{"msgId":"5003","globalMsgId":"5003","ts":3000,"uidFrom":"20","idTo":"g50","msgType":"webchat","content":"m3","status":1},
					{"msgId":"5002","globalMsgId":"5002","ts":2000,"uidFrom":"20","idTo":"g50","msgType":"webchat","content":"m2","status":2}
				],"lastMsgId":"5002","isOld":0,"hasMore":true}}`), nil
			}
			// Second getrecentv2 (scroll-up) signals isOld=1 -> switches subsequent scroll-up to getoldv2.
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"50","groupMsgs":[
				{"msgId":"5001","globalMsgId":"5001","ts":1500,"uidFrom":"20","idTo":"g50","msgType":"webchat","content":"m1","status":1}
			],"lastMsgId":"5001","isOld":1,"hasMore":true}}`), nil
		case "/api/cm/getoldv2":
			switch curOldCall {
			case 1:
				// HTTP 404 / transient error must NOT mark noOlder = true!
				return syncP2JSONResp(req, 404, `{"error_code":404}`), nil
			case 2:
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"50","groupMsgs":[
					{"msgId":"5000","globalMsgId":"5000","ts":1000,"uidFrom":"20","idTo":"g50","msgType":"webchat","content":"m0","status":3}
				],"lastMsgId":"5000","isOld":1,"hasMore":true}}`), nil
			default:
				// Exhausted and empty -> NOW noOlder flips true.
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"50","groupMsgs":[],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
			}
		case "/api/cm/rgetv2":
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"50","groupMsgs":[
				{"msgId":"4950","globalMsgId":"4950","ts":900,"uidFrom":"20","idTo":"g50","msgType":"webchat","content":"jump target","status":1}
			]}}`), nil
		default:
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
		}
	})

	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("50", "Nhóm Cloud V2", 5)
	installGroups(s, 1)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wg := &sync.WaitGroup{}
	online = startNetwork(ctx, client, nil)
	online.wg = wg
	defer online.close()
	online.attachArchive(a)

	// 1. Open group -> unverified cloud_segments -> auto FetchRecentV2(MaxCloudMsgID, count=50).
	online.schedule("50")
	settleSyncP2Fetch(t, online, wg)
	if len(groups.page) != 2 || groups.page[0].ID != "5003" || groups.page[1].ID != "5002" {
		t.Fatalf("initial open did not load FetchRecentV2 page: %+v", groups.page)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	segs, err := a.CloudSegments("50")
	if err != nil || len(segs) != 1 || segs[0].StartMID != "5002" || segs[0].EndMID != "5003" || segs[0].IsOld {
		t.Fatalf("unexpected cloud_segments after open: %+v err=%v", segs, err)
	}

	// Verify first call wire params: MaxCloudMsgID, count=50, no isOA, nretry=0.
	mu.Lock()
	first := calls[0]
	mu.Unlock()
	if first.path != "/api/cm/getrecentv2" || first.nretry != "0" || first.params["globalMsgId"] != zalo.MaxCloudMsgID || first.params["count"] != float64(50) {
		t.Fatalf("unexpected initial FetchRecentV2 call: %+v", first)
	}
	if _, hasOA := first.params["isOA"]; hasOA {
		t.Fatalf("group FetchRecentV2 must not set isOA: %+v", first.params)
	}

	// 2. Re-open verified group -> served from cloud_segments + local archive without redundant HTTP call.
	callsBeforeReopen := len(calls)
	online.schedule("50")
	settleSyncP2Fetch(t, online, wg)
	if len(calls) != callsBeforeReopen {
		t.Fatalf("verified group re-open should skip FetchRecentV2, got %d new calls", len(calls)-callsBeforeReopen)
	}

	// 3. Scroll up -> FetchRecentV2 returns m1 + isOld=1, merges segment [5001..5003] with IsOld=true.
	groups.pageOffset = len(groups.page) - 1
	groups.scroll(1)
	settleSyncP2Fetch(t, online, wg)
	if len(groups.page) != 3 || groups.page[2].ID != "5001" || groups.noOlder {
		t.Fatalf("scroll-up 1 failed: page=%+v noOlder=%v", groups.page, groups.noOlder)
	}
	segs, _ = a.CloudSegments("50")
	if len(segs) != 1 || segs[0].StartMID != "5001" || segs[0].EndMID != "5003" || !segs[0].IsOld {
		t.Fatalf("cloud_segments not merged with IsOld=true: %+v", segs)
	}

	// 4. Scroll up -> switches to FetchOldV2 -> transient 500 must NOT set noOlder=true!
	groups.pageOffset = len(groups.page) - 1
	groups.scroll(1)
	settleSyncP2Fetch(t, online, wg)
	if groups.noOlder {
		t.Fatal("transient FetchOldV2 error must NOT set groups.noOlder = true")
	}

	// 5. Retry scroll up -> FetchOldV2 returns m0, merges segment [5000..5003].
	groups.pageOffset = len(groups.page) - 1
	groups.scroll(1)
	settleSyncP2Fetch(t, online, wg)
	if len(groups.page) != 4 || groups.page[3].ID != "5000" || groups.noOlder {
		t.Fatalf("scroll-up retry via FetchOldV2 failed: page=%+v noOlder=%v", groups.page, groups.noOlder)
	}

	// 6. Scroll up -> FetchOldV2 returns empty + hasMore=false -> NOW noOlder=true!
	groups.pageOffset = len(groups.page) - 1
	groups.scroll(1)
	settleSyncP2Fetch(t, online, wg)
	if !groups.noOlder {
		t.Fatal("expected groups.noOlder=true once cloud returned exhausted/empty")
	}

	// 7. FetchRangeV2 jump-to-message support persists target and upserts segment.
	rBatch, err := online.fetchRange(t.Context(), "50", "4950", true, groups.page)
	if err != nil || len(rBatch.messages) != 1 || rBatch.messages[0].ID != "4950" {
		t.Fatalf("fetchRange failed: batch=%+v err=%v", rBatch, err)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	segs, _ = a.CloudSegments("50")
	if len(segs) < 2 || segs[0].StartMID != "4950" {
		t.Fatalf("fetchRange did not persist jump cloud_segment: %+v", segs)
	}
}

func TestSyncP2CloudOfMeIsOA1AndUnifiedThread(t *testing.T) {
	oldG, oldN, oldSel, oldLive, oldLocal, oldPeople := groups, online, selected, live, local, people
	defer func() {
		groups, online, selected, live, local, people = oldG, oldN, oldSel, oldLive, oldLocal, oldPeople
	}()
	local = nil
	live = true

	var routes []string
	var payloads []map[string]any
	var friendBoardCalls atomic.Int32
	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/friendboard/list" {
			p := decryptSyncP2QueryParams(t, req)
			if req.Method != http.MethodGet || p["conversationId"] != "999" || p["version"] != float64(0) {
				t.Error("wrong My Documents pin request")
			}
			friendBoardCalls.Add(1)
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"data":[{"id":"25","type":2,"params":{"global_msg_id":"9000","title":"Đã ghim"}}],"version":27}}`), nil
		}
		if !strings.HasPrefix(req.URL.Path, "/api/cm/") {
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
		}
		routes = append(routes, req.URL.Path)
		payloads = append(payloads, decryptSyncP2QueryParams(t, req))
		switch req.URL.Path {
		case "/api/cm/getrecentv2":
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
				{"msgId":"9002","globalMsgId":"9002","ts":2000,"uidFrom":"0","idTo":"0","msgType":"webchat","content":"Cloud note 2","status":1},
				{"msgId":"9001","globalMsgId":"9001","ts":1000,"uidFrom":"100","idTo":"100","msgType":"webchat","content":"Cloud note 1","status":2}
			],"lastMsgId":"9001","isOld":1,"hasMore":true}}`), nil
		case "/api/cm/getoldv2":
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
				{"msgId":"9000","globalMsgId":"9000","ts":500,"uidFrom":"100","idTo":"999","msgType":"webchat","content":"Cloud note old","status":3}
			],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
		default:
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
		}
	})

	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	s := inbox.NewPrivate()
	defer s.Close()
	tid, ok := ensureCloudOfMeStore(client, s)
	if !ok || tid != "u999" {
		t.Fatalf("ensureCloudOfMeStore = %q, %v", tid, ok)
	}
	installGroups(s, 1)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wg := &sync.WaitGroup{}
	online = startNetwork(ctx, client, nil)
	online.wg = wg
	defer online.close()
	online.attachArchive(a)

	// Verify archive.SetCloudThread was called with SendToMeID.
	if !a.isCloudThread("u999") || !a.isCloudThread("999") {
		t.Fatal("archive.SetCloudThread was not set for SendToMeID")
	}
	// Verify unified directThreadID routing across idTo="0", SelfID, SendToMeID.
	if directThreadID(client, "0", true) != "u999" || directThreadID(client, "100", true) != "u999" || directThreadID(client, "100", false) != "u999" || directThreadID(client, "999", false) != "u999" {
		t.Fatalf("directThreadID did not unify Cloud of Me onto u999")
	}

	// Open Cloud của tôi -> auto FetchRecentV2 with isOA=1.
	online.schedule("u999")
	settleSyncP2Fetch(t, online, wg)
	if friendBoardCalls.Load() != 1 || len(groups.board) != 1 || groups.board[0].ID != "9000" || online.version != 27 {
		t.Fatalf("My Documents board not loaded beside OA history: calls=%d pins=%v", friendBoardCalls.Load(), groups.board)
	}
	if len(groups.page) != 2 || groups.page[0].ID != "9002" || groups.page[1].ID != "9001" {
		t.Fatalf("Cloud of Me open page mismatch: %+v", groups.page)
	}
	if len(payloads) == 0 || payloads[0]["isOA"] != float64(1) || payloads[0]["groupId"] != "999" || payloads[0]["globalMsgId"] != zalo.MaxCloudMsgID {
		t.Fatalf("Cloud of Me FetchRecentV2 missing isOA=1 or MaxCloudMsgID: %+v", payloads)
	}

	// Scroll up -> FetchOldV2 with isOA=1.
	groups.pageOffset = len(groups.page) - 1
	groups.scroll(1)
	settleSyncP2Fetch(t, online, wg)
	if len(groups.page) != 3 || groups.page[2].ID != "9000" {
		t.Fatalf("Cloud of Me FetchOldV2 page mismatch: %+v", groups.page)
	}
	if friendBoardCalls.Load() != 1 || len(groups.board) != 1 {
		t.Fatal("paging older messages replaced or reloaded the board")
	}
	if len(routes) < 2 || routes[1] != "/api/cm/getoldv2" || payloads[1]["isOA"] != float64(1) {
		t.Fatalf("Cloud of Me scroll-up did not call FetchOldV2 with isOA=1: routes=%v payloads=%+v", routes, payloads)
	}
}

func TestSyncP2ParseCloudBatchPreservesGlobalIDStatusExpires(t *testing.T) {
	nowMS := time.Now().UnixMilli()
	raw := json.RawMessage(`{
		"groupId": "23",
		"groupMsgs": [
			{
				"msgId": "1001",
				"globalMsgId": "9007199254749901",
				"cliMsgId": "cli-1",
				"uidFrom": "777",
				"idTo": "g23",
				"dName": "Tôi",
				"ts": ` + jsonInt64(nowMS) + `,
				"ttl": 60000,
				"status": 2,
				"msgType": "webchat",
				"content": "Tin tự hủy còn hạn"
			},
			{
				"msgId": "1002",
				"globalMsgId": "9007199254749902",
				"cliMsgId": "cli-2",
				"uidFrom": "777",
				"idTo": "23",
				"dName": "Tôi",
				"ts": ` + jsonInt64(nowMS-5000) + `,
				"status": 3,
				"msgType": "webchat",
				"content": "Tin đã xem"
			},
			{
				"msgId": "1003",
				"globalMsgId": "9007199254749903",
				"uidFrom": "88",
				"idTo": "23",
				"ts": 1000,
				"ttl": 500,
				"status": 1,
				"msgType": "webchat",
				"content": "Bí mật đã hết hạn"
			}
		],
		"lastMsgId": "9007199254749903",
		"isOld": 1,
		"hasMore": false
	}`)

	batch, err := parseCloudBatch(raw, "g23", "777", false)
	if err != nil {
		t.Fatalf("parseCloudBatch failed: %v", err)
	}
	if len(batch.messages) != 3 {
		t.Fatalf("expected 3 messages, got %d (%+v)", len(batch.messages), batch.messages)
	}
	m1 := batch.messages[0]
	if m1.GlobalID != "9007199254749901" || m1.Status != inbox.StatusDelivered || m1.Expires != nowMS+60000 || !m1.Transient || m1.Expired {
		t.Fatalf("active TTL message metadata lost: %+v", m1)
	}
	m2 := batch.messages[1]
	if m2.GlobalID != "9007199254749902" || m2.Status != inbox.StatusSeen || m2.Expires != 0 || m2.Transient {
		t.Fatalf("seen message metadata lost: %+v", m2)
	}
	m3 := batch.messages[2]
	if m3.GlobalID != "9007199254749903" || m3.Expires != 1500 || !m3.Expired || !m3.Transient || strings.Contains(m3.Text, "Bí mật") {
		t.Fatalf("expired TTL message did not scrub plaintext or preserve Expires: %+v", m3)
	}
}

func jsonInt64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSyncP2QueueCursorStoreOverflowAndOfflineAlertSuppression(t *testing.T) {
	oldG, oldN, oldSel, oldLive, oldLocal, oldPeople := groups, online, selected, live, local, people
	defer func() {
		groups, online, selected, live, local, people = oldG, oldN, oldSel, oldLive, oldLocal, oldPeople
	}()
	local = nil
	live = true

	root := t.TempDir()
	a, err := openArchive(root, "100")
	if err != nil {
		t.Fatal(err)
	}

	var recentCalls int
	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/cm/getrecentv2" {
			recentCalls++
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"50","groupMsgs":[
				{"msgId":"8001","globalMsgId":"8001","ts":5000,"uidFrom":"20","idTo":"g50","msgType":"webchat","content":"after overflow","status":1}
			],"hasMore":false}}`), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Describe("50", "Nhóm Overflow", 4)
	s.DescribeFriend("201", "An", "")
	installGroups(s, 2)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wg := &sync.WaitGroup{}
	online = startNetwork(ctx, client, nil)
	online.wg = wg
	defer online.close()
	online.attachArchive(a)

	// 1. Verify QueueCursorStore adapter persists and reloads cursors via archive.
	store := newArchiveQueueCursorStore(a)
	wantCur := zalo.QueueCursor{LastActionID: "1734567890123", PreIDs: []model.ID{"101", "102"}}
	if err := store.SaveQueueCursor("510_0", wantCur); err != nil {
		t.Fatal(err)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	gotCur, ok := client.QueueCursor("510_0")
	if !ok || gotCur.LastActionID != wantCur.LastActionID || !slices.Equal(gotCur.PreIDs, wantCur.PreIDs) {
		t.Fatalf("client.QueueCursor mismatch: got=%+v ok=%v want=%+v", gotCur, ok, wantCur)
	}

	// 2. Seed a verified cloud segment, then emit QueueOverflow -> must evict segment and refresh active thread!
	if err := a.UpsertCloudSegment("50", cloudSegment{StartMID: "7000", EndMID: "7500"}); err != nil {
		t.Fatal(err)
	}
	online.current = "50"
	overflowSeen := make(chan event.QueueOverflow, 1)
	online.onQueueOverflow = func(ev event.QueueOverflow) {
		overflowSeen <- ev
	}
	_ = client.Handle.Dispatch(ctx, event.QueueOverflow{
		Cmd:     511,
		SubCmd:  0,
		Queues:  []string{"511_0"},
		IsGroup: true,
	})
	deadline := time.Now().Add(2 * time.Second)
	for len(overflowSeen) == 0 && time.Now().Before(deadline) {
		online.tick()
		time.Sleep(10 * time.Millisecond)
	}
	if len(overflowSeen) == 0 {
		t.Fatal("OnQueueOverflow was not processed in drainEvents")
	}
	segs, err := a.CloudSegments("50")
	if err != nil || len(segs) != 0 {
		t.Fatalf("QueueOverflow did not evict cloud_segments: %+v err=%v", segs, err)
	}
	if !a.WSQueueCursorEvicted("511_0") {
		t.Fatal("QueueOverflow did not mark 511_0 evicted in archive")
	}
	// Active thread cloud refresh runs automatically once due.
	settleSyncP2Fetch(t, online, wg)
	if recentCalls == 0 {
		t.Fatal("QueueOverflow did not trigger automatic cloud refresh on active group thread")
	}

	// 3. Offline WS messages (510/511) must NOT push desktop alerts, while live 501 DOES!
	_ = client.Handle.Dispatch(ctx, event.RawFrame{Cmd: 510, Payload: json.RawMessage(`{"msgs":[{"msgId":"off-alert-1"}]}`)})
	_ = client.Handle.Dispatch(ctx, event.Message{
		Offline: true,
		Message: model.Message{MsgID: "off-alert-1", UIDFrom: "201", IDTo: "100", MsgType: model.MsgTypeText, Content: "old offline", TimestampMS: time.Now().UnixMilli()},
	})
	_ = client.Handle.Dispatch(ctx, event.Message{
		Message: model.Message{MsgID: "live-alert-1", UIDFrom: "201", IDTo: "100", MsgType: model.MsgTypeText, Content: "fresh live", TimestampMS: time.Now().UnixMilli()},
	})
	_ = client.Handle.Dispatch(ctx, event.RawFrame{Cmd: 501, Payload: json.RawMessage(`{"msgs":[{"msgId":"live-alert-1"}]}`)})
	// Wait for single-worker dispatcher to process both frames.
	time.Sleep(80 * time.Millisecond)
	var alerted []model.ID
	for len(online.alerts.incoming) > 0 {
		alerted = append(alerted, <-online.alerts.incoming)
	}
	if len(alerted) != 1 || alerted[0] != "u201" {
		t.Fatalf("expected exactly 1 live alert (suppressing 510 offline history), got %v", alerted)
	}

	// 4. Verify cursor persists across archive close + reopen.
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a2, err := openArchive(root, "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.close()
	reloaded, ok := newArchiveQueueCursorStore(a2).LoadQueueCursor("510_0")
	if !ok || reloaded.LastActionID != wantCur.LastActionID {
		t.Fatalf("WS queue cursor did not persist across reopen: got=%+v ok=%v", reloaded, ok)
	}
}

func TestSyncP2GetLastMsgsUsesStoredCursorsAndReconcilesUndo(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	a.Put("50", inbox.Message{ID: "5001", GlobalID: "5001", At: 1000, Text: "grp cached"})
	a.Put("u77", inbox.Message{ID: "7701", GlobalID: "7701", At: 2000, Text: "dm cached"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}

	s := inbox.NewPrivate()
	defer s.Close()
	s.Add(event.GroupMessage{
		GroupID: "50",
		Message: model.Message{MsgID: "5001", UIDFrom: "20", IDTo: "g50", MsgType: model.MsgTypeText, Content: "to be recalled", TimestampMS: 1000},
	})

	var sentCursorMap map[string]string
	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		params := decryptSyncP2QueryParams(t, req)
		if rawMap, ok := params["threadIdLocalMsgId"].(string); ok {
			_ = json.Unmarshal([]byte(rawMap), &sentCursorMap)
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{
			"groupMsgs":[
				{"msgId":"5002","uidFrom":"20","idTo":"g50","ts":1500,"msgType":"chat.undo","content":{"globalMsgId":"5001"}}
			],
			"msgs":[
				{"msgId":"9991","uidFrom":"0","idTo":"0","ts":3000,"msgType":"webchat","content":"Cloud preview"}
			]
		}}`), nil
	})

	if !preloadWithArchive(t.Context(), client, s, a) {
		t.Fatal("preloadWithArchive returned false")
	}
	if sentCursorMap["50_1"] != "5001" || sentCursorMap["77_0"] != "7701" {
		t.Fatalf("GetLastMsgs did not send real stored cursor map: %+v", sentCursorMap)
	}
	// Verify MsgTypeUndo recalled 5001 on group 50 and Cloud preview unified into u999.
	rows, _, _ := s.Snapshot(nil, nil)
	foundCloud := false
	for idx, r := range rows {
		if r.ID == "50" {
			page, _, _ := s.Page(idx, -1, 5)
			if len(page) == 0 || !page[0].Recalled {
				t.Fatalf("GetLastMsgs MsgTypeUndo did not recall 5001: %+v", page)
			}
		}
		if r.ID == "u999" {
			foundCloud = true
		}
		if r.ID == "u100" {
			t.Fatalf("GetLastMsgs created phantom u100 instead of unified u999: %+v", rows)
		}
	}
	if !foundCloud {
		t.Fatalf("GetLastMsgs Cloud of Me preview did not route to u999: %+v", rows)
	}
}

func TestSyncP2UXCopyBannerDividersAndPhoneTransferTrigger(t *testing.T) {
	oldG, oldN, oldSel, oldLive, oldLocal, oldPeople, oldSheet := groups, online, selected, live, local, people, sheet
	oldW, oldH, oldInfo := W, H, infoOpen
	defer func() {
		dismissSheet()
		groups, online, selected, live, local, people, sheet = oldG, oldN, oldSel, oldLive, oldLocal, oldPeople, oldSheet
		W, H, infoOpen = oldW, oldH, oldInfo
	}()
	local = nil
	live = true
	infoOpen = false

	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("201", "Bình", "")
	installGroups(s, 1)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wg := &sync.WaitGroup{}
	online = startNetwork(ctx, client, nil)
	online.wg = wg
	defer online.close()
	online.attachArchive(a)

	// 1. Verify fake copy "Chưa có tin mới trong phiên" is removed; empty friend preview stays blank.
	groups.rev = 0
	groups.refresh()
	if people[0].preview != "" {
		t.Fatalf("expected blank preview for friend with 0 messages, got %q", people[0].preview)
	}

	// 2. Verify sync-v2-banner height is 0px when idle, 28px when preloading/background/transfer active.
	if h := syncV2BannerHeight(); h != 0 {
		t.Fatalf("expected 0px banner height when idle, got %d", h)
	}
	online.preloading = true
	if h := syncV2BannerHeight(); h != 28 {
		t.Fatalf("expected 28px banner height while preloading, got %d", h)
	}
	online.preloading = false
	if h := syncV2BannerHeight(); h != 0 {
		t.Fatalf("expected 0px banner height after preload ends, got %d", h)
	}

	// 3. Verify syncMenu exposes PhoneTransferManager AND keeps Cloud of Me first.
	syncMenu()
	if sheet == nil || len(sheet.rows) < 3 {
		t.Fatalf("syncMenu sheet incomplete: %+v", sheet)
	}
	if sheet.rows[0].title != cloudOfMeTitle {
		t.Fatalf("syncMenu row 0 = %q, want %q", sheet.rows[0].title, cloudOfMeTitle)
	}
	foundTransfer := false
	for _, r := range sheet.rows {
		if r.title == "Đồng bộ từ điện thoại" && r.pick != nil {
			foundTransfer = true
			r.pick()
			break
		}
	}
	if !foundTransfer {
		t.Fatalf("syncMenu missing clickable PhoneTransfer entry: %+v", sheet.rows)
	}
	if sheet == nil || sheet.title != "Đồng bộ tin nhắn" {
		t.Fatalf("clicking syncMenu PhoneTransfer did not open authentic sync menu: %+v", sheet)
	}
	// Opening the menu can first show the saved-session check. Exercise
	// the actual UI refresh when it finishes on the background worker.
	deadline := time.Now().Add(3 * time.Second)
	for sheet != nil && len(sheet.rows) > 0 && sheet.rows[0].title == "Đang kiểm tra lần đồng bộ trước" && time.Now().Before(deadline) {
		refreshPhoneTransferUI(online)
		if sheet != nil && len(sheet.rows) > 0 && sheet.rows[0].title == "Đang kiểm tra lần đồng bộ trước" {
			time.Sleep(time.Millisecond)
		}
	}
	if sheet == nil {
		t.Fatal("recovery closed the transfer menu")
	}
	if len(sheet.rows) != 3 || sheet.rows[0].title != "Tự động" || sheet.rows[1].title != "Đồng bộ V2" || sheet.rows[2].title != "Đồng bộ V1" {
		t.Fatalf("manual entry must open one protocol picker, got %+v", sheet.rows)
	}
	for _, r := range sheet.rows {
		if r.pick == nil {
			t.Fatal("disabled protocol choice")
		}
	}
	dismissSheet()

	// 4. SDL rendering of the loading indicator, date dividers and 28px banner.
	if os.Getenv("TEST_GPU") == "" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	W, H = 1120, 900

	// 4a. Compact 28px banner in scene.go list() when active vs 0px when idle.
	online.preloading = true
	list()
	if syncBannerRect.H != 28 || syncBannerRect.Y != listY {
		t.Fatalf("active sync-v2-banner rect mismatch: %+v (listY=%d)", syncBannerRect, listY)
	}
	online.preloading = false
	list()
	if syncBannerRect.H != 0 {
		t.Fatalf("idle sync-v2-banner must be 0px, got %+v", syncBannerRect)
	}

	// 4b. Timeline top loading indicator pill when g.syncing && len(page) > 0.
	groups.page = []inbox.Message{
		{ID: "dm-2", UID: "201", Sender: "Bình", Plain: true, Text: "Chào bạn", At: time.Now().UnixMilli()},
		{ID: "dm-1", UID: "201", Sender: "Bình", Plain: true, Text: "Tin đầu tiên", At: time.Now().Add(-24 * time.Hour).UnixMilli()},
	}
	groups.older = -1
	groups.syncing = true
	groups.noOlder = false
	groups.drawChat(split(), H-composerH)
	foundLoading := false
	for _, dv := range timelineDividers {
		if dv.kind == "loading" && dv.label == "Đang tải tin nhắn cũ..." {
			foundLoading = true
			break
		}
	}
	if !foundLoading {
		t.Fatalf("expected top loading indicator pill when syncing, got dividers=%+v", timelineDividers)
	}

	// 4c. An exhausted local page is not a full-history signal.
	groups.syncing = false
	groups.noOlder = true
	groups.drawChat(split(), H-composerH)
	foundDate := false
	for _, dv := range timelineDividers {
		if dv.kind == "date" {
			foundDate = true
		}
		if dv.kind == "oldest" || dv.kind == "phone_transfer" || strings.Contains(dv.label, "Đã tải hết lịch sử") {
			t.Fatalf("unverified history claim %+v", dv)
		}
	}
	if !foundDate {
		t.Fatal("lost date divider with short local history")
	}
}

func TestSyncP2CloudFilteredFinalPageMarksExhausted(t *testing.T) {
	restore := saveSyncP2UIState()
	defer restore()

	var oldCalls atomic.Int32
	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/cm/getrecentv2":
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[
				{"msgId":"6001","globalMsgId":"6001","ts":2000,"uidFrom":"20","idTo":"g51","msgType":"webchat","content":"first visible","status":1}
			],"lastMsgId":"6001","isOld":1,"hasMore":true}}`), nil
		case "/api/cm/getoldv2":
			oldCalls.Add(1)
			// Final page (hasMore=false) containing ONLY filtered E2EE + chat.undo items.
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[
				{"msgId":"6000","globalMsgId":"6000","ts":1500,"uidFrom":"20","idTo":"g51","msgType":"webchat","content":"cipher","isE2EE":true},
				{"msgId":"5999","globalMsgId":"5999","ts":1400,"uidFrom":"20","idTo":"g51","msgType":"chat.undo","content":{"globalMsgId":"5998"}}
			],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
		default:
			return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"items":[]}}`), nil
		}
	})

	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("51", "Nhóm Filtered Final", 3)
	installGroups(s, 1)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wg := &sync.WaitGroup{}
	online = startNetwork(ctx, client, nil)
	online.wg = wg
	defer online.close()
	online.attachArchive(a)

	// Open group -> loads 1 message and notes isOld=1.
	online.schedule("51")
	settleSyncP2Fetch(t, online, wg)
	if len(groups.page) != 1 || groups.noOlder {
		t.Fatalf("unexpected open state: page=%+v noOlder=%v", groups.page, groups.noOlder)
	}

	// Scroll up -> FetchOldV2 returns hasMore=false with only E2EE + chat.undo items -> must mark noOlder=true!
	groups.pageOffset = len(groups.page) - 1
	groups.scroll(1)
	settleSyncP2Fetch(t, online, wg)
	if !groups.noOlder {
		t.Fatal("final cloud page containing only filtered E2EE/undo items must set groups.noOlder=true")
	}
	if oldCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 FetchOldV2 call, got %d", oldCalls.Load())
	}

	// Scrolling again must NOT trigger an infinite retry loop.
	groups.scroll(1)
	settleSyncP2Fetch(t, online, wg)
	if oldCalls.Load() != 1 {
		t.Fatalf("scroll after filtered-empty exhaustion looped: calls=%d", oldCalls.Load())
	}
}

func TestSyncP2BannerOffsetRowAtAndOfflineCmd514(t *testing.T) {
	restore := saveSyncP2UIState()
	defer restore()

	if !isOfflineMessageWSCmd(514) {
		t.Fatal("isOfflineMessageWSCmd(514) must be true for CmdOfflineE2EEGroupMsg")
	}

	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("201", "An", "")
	s.DescribeFriend("202", "Bình", "")
	installGroups(s, 1)
	groups.rev = 0
	groups.refresh()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	online = startNetwork(ctx, client, nil)
	defer online.close()
	online.hidden = knownHiddenState()
	groups.filter()

	W, H = 1120, 900
	offset = 0
	visible := visibleRows()
	if len(visible) < 2 {
		t.Fatalf("expected at least 2 visible rows, got %v", visible)
	}
	row0, row1 := visible[0], visible[1]

	// Active 28px sync-v2-banner: banner strip must NOT hit row 0, and rows shift down by 28px.
	online.preloading = true
	if h := syncV2BannerHeight(); h != 28 {
		t.Fatalf("expected 28px banner height, got %d", h)
	}
	if got := rowAt(navW+40, listY+10); got != -1 {
		t.Fatalf("rowAt inside 28px banner = %d, want -1", got)
	}
	if hv := resolveUIHover(navW+40, listY+10); hv.zone == hoverConvRow {
		t.Fatalf("resolveUIHover inside 28px banner highlighted conv row: %+v", hv)
	}
	closeMenu()
	openContext(navW+40, listY+10)
	if len(menuItems) != 0 {
		t.Fatalf("right-click inside 28px banner opened thread context menu: %+v", menuItems)
	}
	openContext(navW+40, listY+28+10)
	if len(menuItems) == 0 {
		t.Fatal("right-click on shifted row0 below 28px banner did not open thread context menu")
	}
	closeMenu()
	if got := rowAt(navW+40, listY+28+10); got != row0 {
		t.Fatalf("rowAt below banner top = %d, want row0=%d", got, row0)
	}
	// Coordinate listY+rowH+10 would be row 1 when idle, but with 28px banner it is still row 0!
	if got := rowAt(navW+40, listY+rowH+10); got != row0 {
		t.Fatalf("rowAt at shifted row0 bottom = %d, want row0=%d", got, row0)
	}
	if got := rowAt(navW+40, listY+28+rowH+10); got != row1 {
		t.Fatalf("rowAt at shifted row1 = %d, want row1=%d", got, row1)
	}

	// Idle (0px banner): normal listY coordinates restored.
	online.preloading = false
	if got := rowAt(navW+40, listY+10); got != row0 {
		t.Fatalf("idle rowAt(listY+10) = %d, want row0=%d", got, row0)
	}
	if got := rowAt(navW+40, listY+rowH+10); got != row1 {
		t.Fatalf("idle rowAt(listY+rowH+10) = %d, want row1=%d", got, row1)
	}
}
