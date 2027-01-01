package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// mockE2EETransport records every E2EE transport call completely offline.
type mockE2EETransport struct {
	mu       sync.Mutex
	calls    []string
	payloads map[string]map[string]any
	wsCmds   []uint16
	resp     map[string]json.RawMessage
	errs     map[string]error
}

func newMockE2EETransport() *mockE2EETransport {
	return &mockE2EETransport{
		payloads: make(map[string]map[string]any),
		resp:     make(map[string]json.RawMessage),
		errs:     make(map[string]error),
	}
}

func (m *mockE2EETransport) record(name string, payload map[string]any) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, name)
	if payload != nil {
		m.payloads[name] = payload
	}
	if err := m.errs[name]; err != nil {
		return nil, err
	}
	if r, ok := m.resp[name]; ok {
		return r, nil
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (m *mockE2EETransport) called(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.calls, name)
}

func (m *mockE2EETransport) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

func (m *mockE2EETransport) SendMessage(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SendMessage", p)
}
func (m *mockE2EETransport) SendSticker(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SendSticker", p)
}
func (m *mockE2EETransport) SendLink(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SendLink", p)
}
func (m *mockE2EETransport) Quote(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("Quote", p)
}
func (m *mockE2EETransport) SendPhoto(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SendPhoto", p)
}
func (m *mockE2EETransport) SendFile(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SendFile", p)
}
func (m *mockE2EETransport) SendContact(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SendContact", p)
}
func (m *mockE2EETransport) Undo(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("Undo", p)
}
func (m *mockE2EETransport) MultiUndo(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("MultiUndo", p)
}
func (m *mockE2EETransport) Delete(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("Delete", p)
}
func (m *mockE2EETransport) DeleteConversation(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("DeleteConversation", p)
}
func (m *mockE2EETransport) SendGIF(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SendGIF", p)
}
func (m *mockE2EETransport) Forward(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("Forward", p)
}
func (m *mockE2EETransport) MarkDelivered(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("MarkDelivered", p)
}
func (m *mockE2EETransport) MarkSeen(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("MarkSeen", p)
}
func (m *mockE2EETransport) GroupSendMessage(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupSendMessage", p)
}
func (m *mockE2EETransport) GroupSendSticker(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupSendSticker", p)
}
func (m *mockE2EETransport) GroupSendLink(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupSendLink", p)
}
func (m *mockE2EETransport) GroupQuote(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupQuote", p)
}
func (m *mockE2EETransport) GroupSendPhoto(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupSendPhoto", p)
}
func (m *mockE2EETransport) GroupSendFile(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupSendFile", p)
}
func (m *mockE2EETransport) GroupSendContact(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupSendContact", p)
}
func (m *mockE2EETransport) GroupUndo(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupUndo", p)
}
func (m *mockE2EETransport) GroupMultiUndo(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupMultiUndo", p)
}
func (m *mockE2EETransport) GroupDelete(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupDelete", p)
}
func (m *mockE2EETransport) GroupDeleteConversation(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupDeleteConversation", p)
}
func (m *mockE2EETransport) GroupMention(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupMention", p)
}
func (m *mockE2EETransport) GroupForward(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupForward", p)
}
func (m *mockE2EETransport) GroupSendGIF(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupSendGIF", p)
}
func (m *mockE2EETransport) GroupMarkDelivered(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupMarkDelivered", p)
}
func (m *mockE2EETransport) GroupMarkSeen(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GroupMarkSeen", p)
}
func (m *mockE2EETransport) GetKey(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GetKey", p)
}
func (m *mockE2EETransport) MGetKey(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("MGetKey", p)
}
func (m *mockE2EETransport) SubmitKey(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SubmitKey", p)
}
func (m *mockE2EETransport) SubmitPreKeys(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("SubmitPreKeys", p)
}
func (m *mockE2EETransport) GetKeyID(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("GetKeyID", p)
}
func (m *mockE2EETransport) CheckCompatible(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("CheckCompatible", p)
}
func (m *mockE2EETransport) CheckGroupCompatible(_ context.Context, p map[string]any) (json.RawMessage, error) {
	return m.record("CheckGroupCompatible", p)
}
func (m *mockE2EETransport) SendWSSignal(_ context.Context, cmd uint16, _ uint8, _ any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, "SendWSSignal")
	m.wsCmds = append(m.wsCmds, cmd)
	return m.errs["SendWSSignal"]
}
func (m *mockE2EETransport) ListE2EE(_ context.Context) (json.RawMessage, error) {
	return m.record("ListE2EE", nil)
}

// mockE2EECrypto simulates either incompatible or verified PC-compatible cipher behavior offline.
type mockE2EECrypto struct {
	compat       e2eeCipherCompatibility
	durable      bool
	encryptErr   error
	receiptErr   error
	rotateErr    error
	nextKeyID    uint32
	rotateCalled int
	lastMembers  []model.ID
}

func (c *mockE2EECrypto) Compatibility() e2eeCipherCompatibility { return c.compat }
func (c *mockE2EECrypto) DurableStore() bool                     { return c.durable }

func (c *mockE2EECrypto) EncryptOutbound(_ context.Context, req e2eeOutboundReq) (map[string]any, error) {
	if c.encryptErr != nil {
		return nil, c.encryptErr
	}
	return map[string]any{
		"threadId": req.ThreadID.String(),
		"clientId": req.ClientID,
		"action":   req.Action,
		"cipher":   "MOCK_VERIFIED_CIPHERTEXT",
	}, nil
}

func (c *mockE2EECrypto) PrepareReceipt(_ context.Context, threadID model.ID, direct bool, seen bool, items []receiptMessage) (map[string]any, error) {
	if c.receiptErr != nil {
		return nil, c.receiptErr
	}
	return map[string]any{
		"threadId": threadID.String(),
		"direct":   direct,
		"seen":     seen,
		"count":    len(items),
	}, nil
}

func (c *mockE2EECrypto) RotateGroupSenderKey(_ context.Context, _ model.ID, members []model.ID) (uint32, error) {
	if c.rotateErr != nil {
		return 0, c.rotateErr
	}
	c.rotateCalled++
	c.lastMembers = slices.Clone(members)
	c.nextKeyID++
	return c.nextKeyID, nil
}

func (c *mockE2EECrypto) BuildBundlePayload(_ context.Context) (map[string]any, error) {
	return map[string]any{"key": map[string]any{"deviceId": e2eeDevicePC}}, nil
}

func (c *mockE2EECrypto) BuildPreKeysPayload(_ context.Context, count int) (map[string]any, error) {
	return map[string]any{"deviceId": e2eeDevicePC, "count": count}, nil
}

func TestE2EECapabilityDefaultIncompatibleAndNoFakeCompat(t *testing.T) {
	r := newE2EERouter("1000", newMockE2EETransport(), nil)
	cap := r.Capability()
	if cap.Compatibility != e2eeCompatIncompatibleKDF {
		t.Fatalf("expected incompatible KDF by default, got %v", cap.Compatibility)
	}
	if cap.PersonalReady || cap.GroupReady || cap.PublishKeysAllowed {
		t.Fatalf("default router must NOT claim ready or allow key publish: %+v", cap)
	}
	if !cap.UpstreamGroupDeactivated {
		t.Fatal("expected UpstreamGroupDeactivated=true reflecting PC bundle 26.10.20")
	}
	if !strings.Contains(cap.UserStatus, "Mã hóa đầu cuối") || !strings.Contains(cap.UserStatus, "không hạ cấp") || strings.Contains(cap.UserStatus, "HKDF") {
		t.Fatalf("expected clean Vietnamese user status with no-downgrade and no HKDF dev jargon, got %q", cap.UserStatus)
	}
	if len(cap.ProtocolDeltas) < 8 {
		t.Fatalf("expected full documented protocol deltas, got %d", len(cap.ProtocolDeltas))
	}

	// Verified crypto WITHOUT durable store still blocks key publication.
	rEphemeral := newE2EERouter("1000", newMockE2EETransport(), &mockE2EECrypto{
		compat:  e2eeCompatPCVerified,
		durable: false,
	})
	rEphemeral.SetAllowKeyPublish(true)
	if capEph := rEphemeral.Capability(); capEph.PublishKeysAllowed {
		t.Fatal("ephemeral key store must NEVER be allowed to publish keys")
	}
	if _, err := rEphemeral.PublishLocalKeys(t.Context()); !errors.Is(err, errE2EEPublishBlocked) {
		t.Fatalf("expected errE2EEPublishBlocked for ephemeral store, got %v", err)
	}
	if _, err := rEphemeral.ReplenishPreKeys(t.Context(), 20); !errors.Is(err, errE2EEPublishBlocked) {
		t.Fatalf("expected errE2EEPublishBlocked for ReplenishPreKeys on ephemeral store, got %v", err)
	}
}

func TestE2EEPersonalAndGroupDetectionAndIDIsolation(t *testing.T) {
	tr := newMockE2EETransport()
	r := newE2EERouter("1000", tr, nil)

	// >2^53 IDs must survive intact and direct vs group with same numeric stem must never collide.
	const bigID = model.ID("9007199254740993")
	r.ObserveIncomingMessage(bigID, false, model.Message{MsgID: "1", IsE2EE: true, TimestampMS: 1000})
	if !r.IsE2EE("u" + bigID) {
		t.Fatal("personal E2EE thread not detected from incoming IsE2EE message")
	}
	if r.IsE2EE(bigID) || r.IsE2EE("g"+bigID) {
		t.Fatal("personal E2EE flag leaked into group thread with same numeric ID")
	}

	snap, ok := r.State(bigID, false)
	if !ok || snap.Kind != e2eeKindPersonal || snap.Status != e2eeStatusUnsupportedWire || snap.CanSendPlaintext {
		t.Fatalf("unexpected personal E2EE snapshot: %+v ok=%v", snap, ok)
	}
	if got := e2eeSignalAddressName("u"+bigID, e2eeDevicePC); got != "9007199254740993_2" {
		t.Fatalf("unexpected PC Signal address name: %q", got)
	}

	// Sync group E2EE list from GroupService.ListE2EE (CORE-0351)
	tr.resp["ListE2EE"] = json.RawMessage(`{"data":{"gridVerMap":{"9007199254740993":"1","8888":"2"}}}`)
	ids, err := r.SyncE2EEGroupsFromList(t.Context())
	if err != nil {
		t.Fatalf("SyncE2EEGroupsFromList failed: %v", err)
	}
	if len(ids) != 2 || !r.IsE2EE("g9007199254740993") || !r.IsE2EE("8888") {
		t.Fatalf("unexpected synced E2EE groups: %v", ids)
	}

	// Error on subsequent ListE2EE MUST NOT wipe previously detected E2EE groups!
	tr.errs["ListE2EE"] = errors.New("network timeout")
	if _, err := r.SyncE2EEGroupsFromList(t.Context()); err == nil {
		t.Fatal("expected ListE2EE error")
	}
	if !r.IsE2EE("g9007199254740993") || !r.IsE2EE("8888") {
		t.Fatal("ListE2EE error wiped existing E2EE group states")
	}

	// Invalid / zero IDs rejected cleanly
	if _, err := r.MarkConversationE2EE("0", false, 100); !errors.Is(err, errE2EEInvalidThread) {
		t.Fatalf("expected errE2EEInvalidThread for 0, got %v", err)
	}
	if _, err := r.MarkConversationE2EE("u42", true, 100); !errors.Is(err, errE2EEInvalidThread) {
		t.Fatalf("expected errE2EEInvalidThread for u-prefixed group, got %v", err)
	}

	// GET_LIST_USER_E2EE (563) marks peers and skips selfID
	listRaw := json.RawMessage(`{"data":{"uids":["1000","2001"],"threads":[{"uid":"2002"}],"waitUids":["2003"]}}`)
	outcome := r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdGetListUserE2EE, Raw: listRaw})
	if !outcome.Handled || r.IsE2EE("u1000") || !r.IsE2EE("u2001") || !r.IsE2EE("u2002") || !r.IsE2EE("u2003") {
		t.Fatalf("GET_LIST_USER_E2EE handling mismatch: %+v", outcome)
	}
}

func TestE2EENoDowngradeInvariant(t *testing.T) {
	tr := newMockE2EETransport()
	r := newE2EERouter("1000", tr, nil)

	// Plain thread allows plaintext
	if !r.CanSendPlaintext("u500", false) {
		t.Fatal("unknown plain thread should allow plaintext")
	}
	dec, err := r.CheckOperation(operation{action: "send", id: "u500", direct: true, text: "hello"})
	if err != nil || dec.Route != e2eeRoutePlaintext {
		t.Fatalf("expected plaintext route for normal thread, got %+v err=%v", dec, err)
	}

	// Detect E2EE on personal thread u500 and group g700
	if _, err := r.MarkConversationE2EE("u500", false, 5000); err != nil {
		t.Fatal(err)
	}
	if _, err := r.MarkConversationE2EE("g700", true, 5000); err != nil {
		t.Fatal(err)
	}

	// Strict NO-DOWNGRADE: CanSendPlaintext must be false, RouteSend/CheckOperation/DispatchOutbound must block.
	if r.CanSendPlaintext("u500", false) || r.CanSendPlaintext("700", true) {
		t.Fatal("CanSendPlaintext returned true on E2EE thread")
	}
	dec, err = r.CheckOperation(operation{action: "send", id: "u500", direct: true, text: "secret"})
	if !errors.Is(err, errE2EEDowngradeBlocked) || !errors.Is(err, errE2EEUnsupportedWire) || dec.Route != e2eeRouteBlocked {
		t.Fatalf("expected downgrade-blocked + unsupported-wire, got dec=%+v err=%v", dec, err)
	}
	if dec.UserBanner == "" {
		t.Fatal("expected clear user-visible banner when E2EE send is blocked")
	}
	if _, err := r.DispatchOutbound(t.Context(), e2eeOutboundReq{Action: "send", ThreadID: "u500", Direct: true, Text: "secret"}); !errors.Is(err, errE2EEDowngradeBlocked) {
		t.Fatalf("DispatchOutbound must block incompatible E2EE send, got %v", err)
	}
	if tr.callCount() != 0 {
		t.Fatalf("blocked E2EE send must not invoke transport, got %v", tr.calls)
	}

	// Receiving a stray plaintext message on u500 MUST NOT downgrade it.
	r.ObserveIncomingMessage("u500", false, model.Message{MsgID: "99", IsE2EE: false, TimestampMS: 6000})
	if !r.IsE2EE("u500") || r.CanSendPlaintext("u500", false) {
		t.Fatal("stray normal message downgraded E2EE thread")
	}

	// Receiving NOTIFY_DELETE_KEY with deleteType=1 (downgrade hint) MUST NOT downgrade to plaintext!
	delRaw := json.RawMessage(`{"data":{"eesession":[{"msgId":"101","cmd":548,"sessionData":{"uidFrom":"500","deviceId":0,"deleteType":1,"ts":6100}}]}}`)
	r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdNotifyDeleteKey, Raw: delRaw})
	if !r.IsE2EE("u500") || r.CanSendPlaintext("u500", false) {
		t.Fatal("NOTIFY_DELETE_KEY silently downgraded E2EE thread")
	}

	// Receiving ACK_INIT_SESSION failed (type=0) MUST NOT downgrade to plaintext!
	ackFailRaw := json.RawMessage(`{"data":{"eesession":[{"msgId":"102","cmd":544,"sessionData":{"uidFrom":"500","deviceId":0,"type":0,"ts":6200}}]}}`)
	r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdAckInitSession, Raw: ackFailRaw})
	if !r.IsE2EE("u500") || r.CanSendPlaintext("u500", false) {
		t.Fatal("ACK_INIT_SESSION failure silently downgraded E2EE thread")
	}

	// Receiving stale DISABLE_E2EE (ts < lastEnableTS) or missing ts MUST NOT downgrade!
	staleDisable := json.RawMessage(`{"data":{"eesession":[{"msgId":"103","cmd":580,"sessionData":{"uidFrom":"500","deviceId":0,"threadId":"500","ts":4999}}]}}`)
	outStale := r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdDisableE2EE, Raw: staleDisable})
	if !outStale.IgnoredStale || !r.IsE2EE("u500") {
		t.Fatalf("stale DISABLE_E2EE downgraded thread: %+v", outStale)
	}
	noTSDisable := json.RawMessage(`{"data":{"eesession":[{"msgId":"104","cmd":580,"sessionData":{"uidFrom":"500","deviceId":0,"threadId":"500"}}]}}`)
	outNoTS := r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdDisableE2EE, Raw: noTSDisable})
	if !outNoTS.IgnoredStale || !r.IsE2EE("u500") {
		t.Fatalf("timestamp-less DISABLE_E2EE downgraded thread: %+v", outNoTS)
	}

	// Offline batch (cmd 516): older DISABLE_E2EE followed by newer ENABLE_E2EE must keep E2EE ON!
	offlineBatch := json.RawMessage(`{"data":{"eesession":[
		{"msgId":"200","cmd":580,"sessionData":{"uidFrom":"500","deviceId":0,"threadId":"500","ts":7000}},
		{"msgId":"201","cmd":581,"sessionData":{"uidFrom":"500","deviceId":0,"data":"500","ts":7100}}
	]}}`)
	outOff := r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdSessionOffline, Raw: offlineBatch})
	if !outOff.IgnoredStale || !r.IsE2EE("u500") {
		t.Fatalf("offline older disable overrode newer enable: %+v", outOff)
	}

	// Explicit, newer server DISABLE_E2EE (580) & DOWNGRADE_E2EE_GROUP (582) DO disable cleanly.
	validDisable := json.RawMessage(`{"data":{"eesession":[{"msgId":"300","cmd":580,"sessionData":{"uidFrom":"500","deviceId":0,"threadId":"500","ts":8000}}]}}`)
	r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdDisableE2EE, Raw: validDisable})
	if r.IsE2EE("u500") || !r.CanSendPlaintext("u500", false) {
		t.Fatal("explicit non-stale DISABLE_E2EE did not transition to disabled")
	}

	staleGrpDown := json.RawMessage(`{"data":{"eesession":[{"msgId":"301","cmd":582,"sessionData":{"uidFrom":"200","deviceId":0,"threadId":"700","ts":4000}}]}}`)
	if o := r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdDowngradeE2EEGroup, Raw: staleGrpDown}); !o.IgnoredStale || !r.IsE2EE("700") {
		t.Fatalf("stale DOWNGRADE_E2EE_GROUP downgraded group: %+v", o)
	}
	validGrpDown := json.RawMessage(`{"data":{"eesession":[{"msgId":"302","cmd":582,"sessionData":{"uidFrom":"200","deviceId":0,"threadId":"700","ts":9000}}]}}`)
	r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdDowngradeE2EEGroup, Raw: validGrpDown})
	if r.IsE2EE("700") || !r.CanSendPlaintext("700", true) {
		t.Fatal("explicit non-stale DOWNGRADE_E2EE_GROUP did not disable group E2EE")
	}

	// Verified crypto encryption failure MUST NOT downgrade to plaintext!
	rVerified := newE2EERouter("1000", tr, &mockE2EECrypto{
		compat:     e2eeCompatPCVerified,
		durable:    true,
		encryptErr: errors.New("ratchet failed"),
	})
	if _, err := rVerified.MarkPersonalSessionEstablished("u600", e2eeDeviceMobile, 123, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := rVerified.DispatchOutbound(t.Context(), e2eeOutboundReq{Action: "send", ThreadID: "u600", Direct: true, Text: "secret"}); !errors.Is(err, errE2EEDowngradeBlocked) {
		t.Fatalf("encryption error must fail closed with downgrade-blocked, got %v", err)
	}
	if !rVerified.IsE2EE("u600") {
		t.Fatal("encryption error downgraded E2EE thread")
	}
}

func TestE2EENoPlainArchiveInvariant(t *testing.T) {
	root := t.TempDir()
	a, err := openArchive(root, "1000")
	if err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)

	r := newE2EERouter("1000", newMockE2EETransport(), nil)
	if _, err := r.MarkConversationE2EE("u42", false, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := r.MarkConversationE2EE("g77", true, 1000); err != nil {
		t.Fatal(err)
	}

	const (
		plainSecret = "NORMAL_PLAINTEXT_MESSAGE_OK"
		e2eeSecret  = "DECRYPTED_E2EE_SECRET_MUST_NEVER_HIT_SQLITE"
		urlSecret   = "https://cdn.example/img.jpg?e2esession=SUPERSECRETKEY"
	)

	// 1. Plain conversation message IS archived.
	if err := r.SafeArchivePut(a, "u99", inbox.Message{ID: "1", At: 100, Text: plainSecret}, false); err != nil {
		t.Fatalf("expected plain thread archive to succeed, got %v", err)
	}
	// 2. Decrypted E2EE personal message (even with Transient=false, wireIsE2EE=false!) MUST be blocked.
	if err := r.SafeArchivePut(a, "u42", inbox.Message{ID: "2", At: 200, Text: e2eeSecret}, false); !errors.Is(err, errE2EEPlainArchiveBlocked) {
		t.Fatalf("expected errE2EEPlainArchiveBlocked for E2EE personal thread, got %v", err)
	}
	// 3. Decrypted E2EE group message MUST be blocked.
	if err := r.SafeArchivePut(a, "77", inbox.Message{ID: "3", At: 300, Text: e2eeSecret}, false); !errors.Is(err, errE2EEPlainArchiveBlocked) {
		t.Fatalf("expected errE2EEPlainArchiveBlocked for E2EE group thread, got %v", err)
	}
	// 4. Wire-flagged E2EE message on any thread MUST be blocked.
	if err := r.SafeArchivePut(a, "u99", inbox.Message{ID: "4", At: 400, Text: e2eeSecret}, true); !errors.Is(err, errE2EEPlainArchiveBlocked) {
		t.Fatalf("expected errE2EEPlainArchiveBlocked for wireIsE2EE message, got %v", err)
	}
	// 5. Message carrying ?e2esession= URL marker MUST be blocked even on plain thread.
	if err := r.SafeArchivePut(a, "u99", inbox.Message{ID: "5", At: 500, Thumb: urlSecret}, false); !errors.Is(err, errE2EEPlainArchiveBlocked) {
		t.Fatalf("expected errE2EEPlainArchiveBlocked for ?e2esession= marker, got %v", err)
	}

	// 6. SanitizeForInbox marks E2EE messages Transient so inbox.Store never passes them to Sink.
	sanitized := inbox.Message{ID: "6", At: 600, Text: e2eeSecret}
	r.SanitizeForInbox("u42", &sanitized, false)
	if !sanitized.Transient {
		t.Fatal("SanitizeForInbox failed to set Transient=true on E2EE thread message")
	}
	// Also verify inbox.Store skips archive for IsE2EE=true events directly.
	s.Add(event.GroupMessage{
		GroupID: "g77",
		Message: model.Message{MsgID: "7", TimestampMS: 700, MsgType: model.MsgTypeText, Content: e2eeSecret, IsE2EE: true},
	})

	s.SetSink(nil)
	if err := a.close(); err != nil {
		t.Fatal(err)
	}

	// Re-open archive and inspect both decoded rows and raw SQLite file bytes.
	rawDB, err := os.ReadFile(filepath.Join(a.dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawDB, []byte(e2eeSecret)) || bytes.Contains(rawDB, []byte(urlSecret)) {
		t.Fatal("E2EE secret bytes leaked into history.db")
	}
	a2, err := openArchive(root, "1000")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.close()
	for _, thread := range []model.ID{"u42", "77"} {
		page, err := a2.page(t.Context(), thread, inbox.Message{})
		if err != nil {
			t.Fatal(err)
		}
		if len(page) != 0 {
			t.Fatalf("E2EE thread %s unexpectedly persisted %d messages into SQLite archive", thread, len(page))
		}
	}
	plainPage, err := a2.page(t.Context(), "u99", inbox.Message{})
	if err != nil || len(plainPage) != 1 || plainPage[0].Text != plainSecret {
		t.Fatalf("plain thread archive corrupted: len=%d err=%v", len(plainPage), err)
	}
}

func TestE2EENoPlainReceiptMarkSeenInvariant(t *testing.T) {
	tr := newMockE2EETransport()
	rBlocked := newE2EERouter("1000", tr, nil)
	if _, err := rBlocked.MarkConversationE2EE("u42", false, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := rBlocked.MarkConversationE2EE("g77", true, 1000); err != nil {
		t.Fatal(err)
	}

	// Non-E2EE thread uses plaintext receipt route.
	dec, err := rBlocked.RouteReceipt("u99", false, false)
	if err != nil || dec.Route != e2eeRoutePlaintext {
		t.Fatalf("expected plaintext receipt route for plain thread, got %+v err=%v", dec, err)
	}

	// E2EE threads (personal & group) and wireIsE2EE messages NEVER use plaintext MarkSeen/MarkDelivered.
	sampleItem := []receiptMessage{{Client: "c1", Global: "100", Sender: "42", Dest: "1000", Type: model.MsgTypeText, Timestamp: 1000}}
	for _, tc := range []struct {
		name       string
		thread     model.ID
		isGroup    bool
		wireIsE2EE bool
		seen       bool
	}{
		{"personal_e2ee_seen", "u42", false, false, true},
		{"personal_e2ee_delivered", "u42", false, false, false},
		{"group_e2ee_seen", "77", true, false, true},
		{"group_e2ee_delivered", "77", true, false, false},
		{"wire_flagged_plain_thread_seen", "u99", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := rBlocked.RouteReceipt(tc.thread, tc.isGroup, tc.wireIsE2EE)
			if !errors.Is(err, errE2EEPlainReceiptBlocked) || !errors.Is(err, errE2EEUnsupportedWire) || d.Route != e2eeRouteBlocked {
				t.Fatalf("expected blocked receipt, got %+v err=%v", d, err)
			}
			if _, err := rBlocked.DispatchReceipt(t.Context(), tc.thread, tc.isGroup, tc.wireIsE2EE, tc.seen, sampleItem); !errors.Is(err, errE2EEPlainReceiptBlocked) {
				t.Fatalf("DispatchReceipt must block without verified crypto, got %v", err)
			}
		})
	}
	if tr.callCount() != 0 {
		t.Fatalf("blocked receipts must not call transport: %v", tr.calls)
	}

	// With verified PC crypto, receipts route exclusively to E2EEService.{MarkSeen,MarkDelivered,GroupMarkSeen,GroupMarkDelivered}.
	rVerified := newE2EERouter("1000", tr, &mockE2EECrypto{compat: e2eeCompatPCVerified, durable: true})
	_, _ = rVerified.MarkConversationE2EE("u42", false, 1000)
	_, _ = rVerified.MarkConversationE2EE("g77", true, 1000)

	if _, err := rVerified.DispatchReceipt(t.Context(), "u42", false, false, true, sampleItem); err != nil {
		t.Fatal(err)
	}
	if _, err := rVerified.DispatchReceipt(t.Context(), "u42", false, false, false, sampleItem); err != nil {
		t.Fatal(err)
	}
	if _, err := rVerified.DispatchReceipt(t.Context(), "g77", true, false, true, sampleItem); err != nil {
		t.Fatal(err)
	}
	if _, err := rVerified.DispatchReceipt(t.Context(), "g77", true, false, false, sampleItem); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"MarkSeen", "MarkDelivered", "GroupMarkSeen", "GroupMarkDelivered"} {
		if !tr.called(want) {
			t.Fatalf("expected E2EE receipt method %s to be called; calls=%v", want, tr.calls)
		}
	}
}

func TestE2EEGroupMemberChangeAndKeyRotation(t *testing.T) {
	tr := newMockE2EETransport()
	crypto := &mockE2EECrypto{compat: e2eeCompatPCVerified, durable: true, nextKeyID: 10}
	r := newE2EERouter("1000", tr, crypto)

	snap, err := r.MarkGroupSenderKeyEstablished("g9007199254740993", 10, []model.ID{"1000", "200", "300"}, 1000)
	if err != nil || snap.Status != e2eeStatusReady || !snap.CanSendE2EE || snap.SelfSenderKeyEpoch != 1 {
		t.Fatalf("unexpected initial group state: %+v err=%v", snap, err)
	}

	// Record peer sender keys for member 200 across mobile & PC via cmd 561
	validPacket := base64.StdEncoding.EncodeToString([]byte{e2eeFramePreKey, e2eeWireVersion, 0x08, 0x01})
	initGrp := json.RawMessage(`{"data":{"eesession":[
		{"msgId":"1","cmd":561,"sessionData":{"uidFrom":"200","tId":"9007199254740993","deviceId":0,"type":2,"data":"` + validPacket + `","ts":1100}},
		{"msgId":"2","cmd":561,"sessionData":{"uidFrom":"200","tId":"9007199254740993","deviceId":2,"type":2,"data":"` + validPacket + `","ts":1101}}
	]}}`)
	r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdInitSessionGroup, Raw: initGrp})

	// Sending succeeds before member removal, and ready state allows masked notifications.
	if r.ShouldSuppressNotification("g9007199254740993", true) {
		t.Fatal("ready E2EE group should not be in wait-state notification suppression")
	}
	if _, err := r.DispatchOutbound(t.Context(), e2eeOutboundReq{Action: "send", ThreadID: "g9007199254740993", Direct: false, Text: "hi"}); err != nil {
		t.Fatalf("expected ready group send to succeed: %v", err)
	}

	// Member 200 is kicked -> must purge 200's sender keys and REQUIRE rotation before next send!
	mc := r.HandleGroupControl(event.GroupControl{
		Type:          event.GroupMemberKicked,
		GroupID:       "g9007199254740993",
		UpdateMembers: []event.EventMember{{UID: "200"}},
		Timestamp:     time.UnixMilli(2000),
	})
	if !mc.TrackedE2EE || !mc.RotationTriggered || mc.ClearedMemberDevices != 2 {
		t.Fatalf("expected rotation + 2 cleared member device keys, got %+v", mc)
	}
	snap, _ = r.State("g9007199254740993", true)
	if snap.Status != e2eeStatusNeedsKeyRotation || !snap.RotationRequired || snap.RotationReason != "member_kicked" || snap.CanSendE2EE {
		t.Fatalf("unexpected post-kick snapshot: %+v", snap)
	}
	if !r.ShouldSuppressNotification("g9007199254740993", true) {
		t.Fatal("needs_key_rotation state must suppress E2EE notifications")
	}
	if _, err := r.DispatchOutbound(t.Context(), e2eeOutboundReq{Action: "send", ThreadID: "g9007199254740993", Direct: false, Text: "blocked"}); !errors.Is(err, errE2EEKeyRotationRequired) {
		t.Fatalf("send must be blocked until sender key rotates, got %v", err)
	}

	// Rotate sender key -> epoch increments, remaining members are [1000, 300], sending resumes!
	snap, err = r.RotateGroupSenderKey(t.Context(), "g9007199254740993")
	if err != nil {
		t.Fatalf("RotateGroupSenderKey failed: %v", err)
	}
	if snap.Status != e2eeStatusReady || snap.RotationRequired || snap.SelfSenderKeyEpoch != 2 || snap.SelfSenderKeyID != 11 {
		t.Fatalf("unexpected post-rotation snapshot: %+v", snap)
	}
	if slices.Contains(crypto.lastMembers, "200") || !slices.Contains(crypto.lastMembers, "300") {
		t.Fatalf("kicked member 200 must be excluded from rotated member list: %v", crypto.lastMembers)
	}
	if _, err := r.DispatchOutbound(t.Context(), e2eeOutboundReq{Action: "send", ThreadID: "g9007199254740993", Direct: false, Text: "after rotation"}); err != nil {
		t.Fatalf("expected send after rotation to succeed: %v", err)
	}

	// New member 400 added -> queues sender-key distribution for devices 0,1,2 and pauses ready state.
	mcAdd := r.HandleGroupControl(event.GroupControl{
		Type:          event.GroupMemberAdded,
		GroupID:       "g9007199254740993",
		UpdateMembers: []event.EventMember{{UID: "400"}},
		Timestamp:     time.UnixMilli(3000),
	})
	if !mcAdd.TrackedE2EE || mcAdd.DistributionQueued != 3 {
		t.Fatalf("expected 3 queued device distributions on member add, got %+v", mcAdd)
	}
	snap, _ = r.State("g9007199254740993", true)
	if snap.Status != e2eeStatusNeedsSessionReinit || snap.PendingDistribCnt != 3 {
		t.Fatalf("unexpected post-add snapshot: %+v", snap)
	}

	// Self removed/left -> SelfLeft=true, keys wiped, sends blocked with errE2EEGroupLeft.
	mcLeft := r.HandleGroupControl(event.GroupControl{
		Type:      event.GroupMemberLeft,
		GroupID:   "g9007199254740993",
		SourceID:  "1000",
		Timestamp: time.UnixMilli(4000),
	})
	if !mcLeft.SelfLeft {
		t.Fatalf("expected SelfLeft=true, got %+v", mcLeft)
	}
	if _, err := r.DispatchOutbound(t.Context(), e2eeOutboundReq{Action: "send", ThreadID: "g9007199254740993", Direct: false, Text: "after leave"}); !errors.Is(err, errE2EEGroupLeft) {
		t.Fatalf("expected errE2EEGroupLeft, got %v", err)
	}

	// Self rejoined -> clears SelfLeft and triggers rotation!
	mcRejoin := r.HandleGroupControl(event.GroupControl{
		Type:          event.GroupMemberJoined,
		GroupID:       "g9007199254740993",
		UpdateMembers: []event.EventMember{{UID: "1000"}},
		Timestamp:     time.UnixMilli(5000),
	})
	if !mcRejoin.RotationTriggered || mcRejoin.SelfLeft {
		t.Fatalf("expected self rejoin rotation trigger, got %+v", mcRejoin)
	}
	snap, _ = r.State("g9007199254740993", true)
	if snap.SelfLeft || !snap.RotationRequired || snap.RotationReason != "self_rejoined" {
		t.Fatalf("unexpected post-rejoin snapshot: %+v", snap)
	}
}

func TestE2EESignalEventsAndKeyRequestHandling(t *testing.T) {
	tr := newMockE2EETransport()
	crypto := &mockE2EECrypto{compat: e2eeCompatPCVerified, durable: true, nextKeyID: 50}
	r := newE2EERouter("1000", tr, crypto)
	r.SetLastInitTS(1000)

	var (
		cbMu    sync.Mutex
		updates []e2eeThreadSnapshot
	)
	r.SetOnStateChange(func(s e2eeThreadSnapshot) {
		cbMu.Lock()
		updates = append(updates, s)
		cbMu.Unlock()
	})

	// Bind to real zalo.Dispatcher (CORE-0188 OnE2EESignal) completely offline.
	d := zalo.NewDispatcher(1)
	unsub := r.BindDispatcher(d)

	// 1. Dispatch cmd 549 REQUEST_PREKEYS type=1 (OP_KEYS) & type=2 (BUNDLE_KEY)
	reqPreKeys := json.RawMessage(`{"data":{"eesession":[
		{"msgId":"10","cmd":549,"sessionData":{"uidFrom":"1000","deviceId":2,"type":1}},
		{"msgId":"11","cmd":549,"sessionData":{"uidFrom":"1000","deviceId":2,"type":2}}
	]}}`)
	if err := d.Dispatch(t.Context(), event.E2EESignal{Cmd: e2eeCmdRequestPreKeys, Raw: reqPreKeys}); err != nil {
		t.Fatal(err)
	}
	// 2. Dispatch cmd 543 INIT_SESSION with valid pairwise frame
	validPreKey := base64.StdEncoding.EncodeToString([]byte{e2eeFramePreKey, e2eeWireVersion, 0x08, 0x01, 0x10})
	initSess := json.RawMessage(`{"data":{"eesession":[{"msgId":"12","cmd":543,"sessionData":{"uidFrom":"333","uidTo":"1000","deviceId":0,"data":"` + validPreKey + `","ts":2000}}]}}`)
	if err := d.Dispatch(t.Context(), event.E2EESignal{Cmd: e2eeCmdInitSession, Raw: initSess}); err != nil {
		t.Fatal(err)
	}
	// 3. Dispatch cmd 550 SUBDEVICE_UNSUPPORT
	if err := d.Dispatch(t.Context(), event.E2EESignal{Cmd: e2eeCmdSubDeviceUnsupport, Raw: json.RawMessage(`{"data":{}}`)}); err != nil {
		t.Fatal(err)
	}
	// 4. Dispatch cmd 554 DELIVER_SEEN_GROUP with err=-6 (DECRYPT_FAILED_OVER_2000_MESSAGES)
	over2000 := json.RawMessage(`{"data":{"delivereds":[{"groupId":"888","deliveredUids":["333"],"deviceId":0,"err":-6,"ts":2500}]}}`)
	if err := d.Dispatch(t.Context(), event.E2EESignal{Cmd: e2eeCmdDeliverSeenGroup, Raw: over2000}); err != nil {
		t.Fatal(err)
	}
	// 5. Dispatch cmd 559 ACK_PROCESS_INIT_GROUP_FAILED
	initFailGrp := json.RawMessage(`{"data":{"eesession":[{"msgId":"13","cmd":559,"sessionData":{"uidFrom":"333","groupId":"889","deviceId":0,"err":-7,"ts":2600}}]}}`)
	if err := d.Dispatch(t.Context(), event.E2EESignal{Cmd: e2eeCmdAckProcessInitGroupFailed, Raw: initFailGrp}); err != nil {
		t.Fatal(err)
	}
	// 6. Dispatch cmd 546 ACK_GROUP_SESSIONS_STALE (both stale ts<lastInitTS and fresh ts>lastInitTS)
	staleAck := json.RawMessage(`{"data":{"eesession":[
		{"msgId":"14","cmd":546,"sessionData":{"uidFrom":"333","deviceId":0,"groupIds":["890"],"ts":500}},
		{"msgId":"15","cmd":546,"sessionData":{"uidFrom":"333","deviceId":0,"groupIds":["891"],"ts":2700}}
	]}}`)
	if err := d.Dispatch(t.Context(), event.E2EESignal{Cmd: e2eeCmdAckGroupSessionsStale, Raw: staleAck}); err != nil {
		t.Fatal(err)
	}

	// Wait for the single worker to finish processing all 6 FIFO-dispatched signals
	// before calling d.Close() (Dispatcher.Close cancels worker ctx immediately).
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		op, bdl := r.PendingKeyRequests()
		s891, ok891 := r.State("891", true)
		if op && bdl && r.SubdeviceUnsupported() && ok891 && s891.PendingDistribCnt == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.Close()
	d.Wait()
	unsub()

	opReq, bdlReq := r.PendingKeyRequests()
	if !opReq || !bdlReq {
		t.Fatalf("expected both opKeys and bundleKey replenishment flags set, got op=%v bdl=%v", opReq, bdlReq)
	}
	if !r.SubdeviceUnsupported() {
		t.Fatal("expected SubdeviceUnsupported=true after cmd 550")
	}

	// PublishLocalKeys & ReplenishPreKeys MUST stay blocked until explicit opt-in!
	if _, err := r.PublishLocalKeys(t.Context()); !errors.Is(err, errE2EEPublishBlocked) {
		t.Fatalf("PublishLocalKeys must block without opt-in, got %v", err)
	}
	if _, err := r.ReplenishPreKeys(t.Context(), 20); !errors.Is(err, errE2EEPublishBlocked) {
		t.Fatalf("ReplenishPreKeys must block without opt-in, got %v", err)
	}

	// With explicit opt-in in offline mock test: SubmitKey (540) and SubmitPreKeys (542) execute and clear pending flags.
	r.SetAllowKeyPublish(true)
	if _, err := r.PublishLocalKeys(t.Context()); err != nil {
		t.Fatalf("PublishLocalKeys with verified+durable+optin failed: %v", err)
	}
	if delSS, ok := tr.payloads["SubmitKey"]["delSS"]; !ok || delSS != 0 {
		t.Fatalf("SubmitKey must default delSS=0 to avoid wiping sessions, got %+v", tr.payloads["SubmitKey"])
	}
	if _, err := r.ReplenishPreKeys(t.Context(), 20); err != nil {
		t.Fatalf("ReplenishPreKeys with verified+durable+optin failed: %v", err)
	}
	opReq, bdlReq = r.PendingKeyRequests()
	if opReq || bdlReq {
		t.Fatalf("expected pending key flags cleared after publish/replenish, got op=%v bdl=%v", opReq, bdlReq)
	}

	// Verify state transitions from dispatched signals
	snap333, ok := r.State("u333", false)
	if !ok || snap333.Status != e2eeStatusReady {
		t.Fatalf("expected u333 ready after valid cmd 543 init, got %+v ok=%v", snap333, ok)
	}
	snap888, ok := r.State("888", true)
	if !ok || !snap888.RotationRequired || snap888.RotationReason != "over_2000_msgs" {
		t.Fatalf("expected group 888 over_2000_msgs rotation trigger, got %+v ok=%v", snap888, ok)
	}
	snap889, ok := r.State("889", true)
	if !ok || snap889.LastErrorCode != -7 || snap889.PendingDistribCnt != 1 {
		t.Fatalf("expected group 889 init-failed error -7 and queued reinit, got %+v ok=%v", snap889, ok)
	}
	if r.IsE2EE("890") {
		t.Fatal("stale cmd 546 (ts < lastInitTS) should have been ignored for group 890")
	}
	snap891, ok := r.State("891", true)
	if !ok || snap891.PendingDistribCnt != 1 {
		t.Fatalf("expected group 891 queued for stale re-distribution, got %+v ok=%v", snap891, ok)
	}

	// Verify cmd 548 NOTIFY_DELETE_KEY marks peer 333 stale in BOTH 1-1 AND group 888
	_, _ = r.MarkGroupSenderKeyEstablished("888", 55, []model.ID{"1000", "333"}, 2800)
	del333 := json.RawMessage(`{"data":{"eesession":[{"msgId":"16","cmd":548,"sessionData":{"uidFrom":"333","deviceId":0,"deleteType":0,"ts":3000}}]}}`)
	delOut := r.HandleSignal(t.Context(), event.E2EESignal{Cmd: e2eeCmdNotifyDeleteKey, Raw: del333})
	if len(delOut.NeedsSessionAck) != 1 || delOut.NeedsSessionAck[0].Cmd != e2eeCmdDeleteKey {
		t.Fatalf("expected ACK cmd 547 for NOTIFY_DELETE_KEY, got %+v", delOut.NeedsSessionAck)
	}
	snap333, _ = r.State("u333", false)
	if snap333.StaleDeviceCount != 1 || snap333.Status != e2eeStatusNeedsSessionReinit {
		t.Fatalf("expected u333 marked stale after NOTIFY_DELETE_KEY, got %+v", snap333)
	}
	snap888, _ = r.State("888", true)
	if snap888.PendingDistribCnt != 1 {
		t.Fatalf("expected group 888 peer 333 queued for re-distribution after NOTIFY_DELETE_KEY, got %+v", snap888)
	}

	cbMu.Lock()
	gotUpdates := len(updates)
	cbMu.Unlock()
	if gotUpdates == 0 {
		t.Fatal("expected state-change callback notifications")
	}
}

func TestE2EEAll39ActiveTransportRoutesAndCompatibilityAndBundles(t *testing.T) {
	tr := newMockE2EETransport()
	crypto := &mockE2EECrypto{compat: e2eeCompatPCVerified, durable: true}
	r := newE2EERouter("1000", tr, crypto)
	r.SetAllowKeyPublish(true)

	_, _ = r.MarkPersonalSessionEstablished("u42", e2eeDeviceMobile, 1, 1000)
	_, _ = r.MarkGroupSenderKeyEstablished("g77", 1, []model.ID{"1000", "42"}, 1000)

	// 1. All 13 personal outbound REST actions
	personalActions := []struct {
		action string
		method string
	}{
		{"send", "SendMessage"},
		{"sticker", "SendSticker"},
		{"link", "SendLink"},
		{"quote", "Quote"},
		{"photo", "SendPhoto"},
		{"file", "SendFile"},
		{"contact", "SendContact"},
		{"undo", "Undo"},
		{"multi_undo", "MultiUndo"},
		{"delete", "Delete"},
		{"delete_conv", "DeleteConversation"},
		{"gif", "SendGIF"},
		{"forward", "Forward"},
	}
	for _, tc := range personalActions {
		if _, err := r.DispatchOutbound(t.Context(), e2eeOutboundReq{
			Action: tc.action, ThreadID: "u42", Direct: true, ClientID: "c1", Text: "x",
		}); err != nil {
			t.Fatalf("personal action %s failed: %v", tc.action, err)
		}
		if !tr.called(tc.method) {
			t.Fatalf("personal action %s did not invoke %s", tc.action, tc.method)
		}
	}

	// 2. All 14 group outbound REST actions
	groupActions := []struct {
		action string
		method string
	}{
		{"send", "GroupSendMessage"},
		{"sticker", "GroupSendSticker"},
		{"link", "GroupSendLink"},
		{"quote", "GroupQuote"},
		{"photo", "GroupSendPhoto"},
		{"file", "GroupSendFile"},
		{"contact", "GroupSendContact"},
		{"undo", "GroupUndo"},
		{"multi_undo", "GroupMultiUndo"},
		{"delete", "GroupDelete"},
		{"delete_conv", "GroupDeleteConversation"},
		{"mention", "GroupMention"},
		{"forward", "GroupForward"},
		{"gif", "GroupSendGIF"},
	}
	for _, tc := range groupActions {
		if _, err := r.DispatchOutbound(t.Context(), e2eeOutboundReq{
			Action: tc.action, ThreadID: "g77", Direct: false, ClientID: "c2", Text: "y",
		}); err != nil {
			t.Fatalf("group action %s failed: %v", tc.action, err)
		}
		if !tr.called(tc.method) {
			t.Fatalf("group action %s did not invoke %s", tc.action, tc.method)
		}
	}

	// Unsupported action fails cleanly without fallback
	if _, err := r.DispatchOutbound(t.Context(), e2eeOutboundReq{Action: "unknown_op", ThreadID: "u42", Direct: true}); !errors.Is(err, errE2EEUnsupportedAction) {
		t.Fatalf("expected errE2EEUnsupportedAction, got %v", err)
	}

	// 3. All 4 E2EE receipt endpoints
	item := []receiptMessage{{Client: "c1", Global: "1", Sender: "42", Dest: "1000", Type: model.MsgTypeText, Timestamp: 1000}}
	for _, tc := range []struct {
		id      model.ID
		isGroup bool
		seen    bool
		method  string
	}{
		{"u42", false, false, "MarkDelivered"},
		{"u42", false, true, "MarkSeen"},
		{"g77", true, false, "GroupMarkDelivered"},
		{"g77", true, true, "GroupMarkSeen"},
	} {
		if _, err := r.DispatchReceipt(t.Context(), tc.id, tc.isGroup, false, tc.seen, item); err != nil {
			t.Fatalf("receipt %s failed: %v", tc.method, err)
		}
		if !tr.called(tc.method) {
			t.Fatalf("receipt did not call %s", tc.method)
		}
	}

	// 4. All 8 Signal/WS methods + ListE2EE
	// GetKeyID: unregistered (null) & registered
	tr.resp["GetKeyID"] = json.RawMessage(`{"keyId":null,"submitTs":null}`)
	reg, err := r.CheckServerKeyRegistration(t.Context())
	if err != nil || reg.Registered {
		t.Fatalf("expected unregistered GetKeyID, got %+v err=%v", reg, err)
	}
	tr.resp["GetKeyID"] = json.RawMessage(`{"keyId":12345,"submitTs":1700000000000}`)
	reg, err = r.CheckServerKeyRegistration(t.Context())
	if err != nil || !reg.Registered || reg.KeyID == nil || *reg.KeyID != 12345 {
		t.Fatalf("expected registered GetKeyID 12345, got %+v err=%v", reg, err)
	}

	// CheckCompatible (560) & CheckGroupCompatible (562)
	tr.resp["CheckCompatible"] = json.RawMessage(`{"err":0,"compatible":[{"uid":"42","deviceId":0},{"uid":"42","deviceId":6}]}`)
	compat1, err := r.CheckCompatibility(t.Context(), "u42", false, nil, false)
	if err != nil || len(compat1.Compatible) != 1 || compat1.Compatible[0].DeviceID != e2eeDeviceMobile {
		t.Fatalf("unexpected 1-1 compat result (unknown device 6 must be filtered): %+v err=%v", compat1, err)
	}
	tr.resp["CheckGroupCompatible"] = json.RawMessage(`{"err":-6,"compatible":[],"incompatible":[{"uid":"42","deviceId":0,"err":-3}]}`)
	compatG, err := r.CheckCompatibility(t.Context(), "g77", true, []model.ID{"42"}, true)
	if err != nil || compatG.ErrorCode != -6 || compatG.ErrorKey != "STR_ONLY_OWNER_ADMIN" || len(compatG.Incompatible) != 1 {
		t.Fatalf("unexpected group compat result: %+v err=%v", compatG, err)
	}

	// GetKey (single UID -> CORE-0209) & MGetKey (multi-UID -> CORE-0243)
	pub33 := base64.StdEncoding.EncodeToString(append([]byte{0x05}, bytes.Repeat([]byte{7}, 32)...))
	sig64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 64))
	bundleJSON := fmt.Sprintf(`{"keys":[{"uid":"42","keys":[{"deviceId":0,"preKey":{"iKey":{"id":10,"key":"%s"},"spKey":{"id":11,"key":"%s"},"signature":"%s"},"opKeys":[{"id":1,"key":"%s"}]}]}]}`, pub33, pub33, sig64, pub33)
	tr.resp["GetKey"] = json.RawMessage(bundleJSON)
	tr.resp["MGetKey"] = json.RawMessage(bundleJSON)
	bundles, err := r.FetchPeerKeyBundles(t.Context(), []model.ID{"u42"}, -1, e2eeBundleFetchOpts{IsReInit: true})
	if err != nil || len(bundles) != 1 || bundles[0].RegID != 10 || len(bundles[0].OneTime) != 1 {
		t.Fatalf("GetKey bundle decode failed: %+v err=%v", bundles, err)
	}
	if _, err := r.FetchPeerKeyBundles(t.Context(), []model.ID{"42", "43"}, -1, e2eeBundleFetchOpts{}); err != nil {
		t.Fatalf("MGetKey failed: %v", err)
	}
	// Reject malformed bundle (opKey id=0)
	badBundleJSON := fmt.Sprintf(`{"keys":[{"uid":"42","keys":[{"deviceId":0,"preKey":{"iKey":{"id":10,"key":"%s"},"spKey":{"id":11,"key":"%s"},"signature":"%s"},"opKeys":[{"id":0,"key":"%s"}]}]}]}`, pub33, pub33, sig64, pub33)
	tr.resp["GetKey"] = json.RawMessage(badBundleJSON)
	if _, err := r.FetchPeerKeyBundles(t.Context(), []model.ID{"42"}, 0, e2eeBundleFetchOpts{}); err == nil {
		t.Fatal("expected malformed opKey id=0 to be rejected")
	}

	// SubmitKey (540), SubmitPreKeys (542), SendWSSignal, ListE2EE
	if _, err := r.PublishLocalKeys(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReplenishPreKeys(t.Context(), 10); err != nil {
		t.Fatal(err)
	}
	if err := r.SendWSSignalRaw(t.Context(), e2eeCmdInitSessionMobile, 0, map[string]any{"queueName": ""}); err != nil {
		t.Fatal(err)
	}
	tr.resp["ListE2EE"] = json.RawMessage(`["77"]`)
	if _, err := r.SyncE2EEGroupsFromList(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Verify SendWSSignalRaw blocks cmd 540/542 when publish is disabled!
	r.SetAllowKeyPublish(false)
	for _, blockedCmd := range []uint16{e2eeCmdSubmitBundle, e2eeCmdSubmitPreKeys} {
		if err := r.SendWSSignalRaw(t.Context(), blockedCmd, 0, map[string]any{}); !errors.Is(err, errE2EEPublishBlocked) {
			t.Fatalf("SendWSSignalRaw must block key publish cmd %d without opt-in, got %v", blockedCmd, err)
		}
	}

	// Verify all 39 active E2EEService transport methods + ListE2EE were exercised!
	all40 := []string{
		"SendMessage", "SendSticker", "SendLink", "Quote", "SendPhoto", "SendFile", "SendContact",
		"Undo", "MultiUndo", "Delete", "DeleteConversation", "SendGIF", "Forward", "MarkDelivered", "MarkSeen",
		"GroupSendMessage", "GroupSendSticker", "GroupSendLink", "GroupQuote", "GroupSendPhoto", "GroupSendFile",
		"GroupSendContact", "GroupUndo", "GroupMultiUndo", "GroupDelete", "GroupDeleteConversation",
		"GroupMention", "GroupForward", "GroupSendGIF", "GroupMarkDelivered", "GroupMarkSeen",
		"GetKey", "MGetKey", "SubmitKey", "SubmitPreKeys", "GetKeyID", "CheckCompatible", "CheckGroupCompatible",
		"SendWSSignal", "ListE2EE",
	}
	for _, method := range all40 {
		if !tr.called(method) {
			t.Fatalf("active transport method %s was never exercised", method)
		}
	}

	// Verify PC framing validators (pairwise 0x01/0x03 + 0x33, group 0x04 + 0x33 + >=82 bytes)
	goodGroup := base64.StdEncoding.EncodeToString(append([]byte{e2eeFrameSenderKey, e2eeWireVersion}, bytes.Repeat([]byte{1}, 80)...))
	if !validE2EEGroupFrame(goodGroup) {
		t.Fatal("rejected valid group frame")
	}
	for _, bad := range []string{"", "not-b64!", base64.StdEncoding.EncodeToString([]byte{3, 0x33, 1, 2}), base64.StdEncoding.EncodeToString(append([]byte{4, 0x32}, bytes.Repeat([]byte{1}, 80)...))} {
		if validE2EEGroupFrame(bad) {
			t.Fatalf("accepted malformed group frame %q", bad)
		}
	}
}

func TestE2EECoreAPICatalogCompleteAndLegacyVerification(t *testing.T) {
	seen := make(map[string]bool)
	activeCount := 0
	deprecatedCount := 0
	companionCount := 0
	for _, spec := range e2eeServiceAPICatalog {
		if seen[spec.CoreID] {
			t.Fatalf("duplicate CORE ID in catalog: %s", spec.CoreID)
		}
		seen[spec.CoreID] = true
		if spec.API == "" || spec.CoreSource == "" || spec.Evidence == "" || spec.AppCaller == "" {
			t.Fatalf("incomplete catalog spec for %s: %+v", spec.CoreID, spec)
		}
		if strings.HasPrefix(spec.API, "E2EEService.") {
			if spec.Disposition == e2eeAPIDeprecatedNoPCEndpnt {
				deprecatedCount++
			} else {
				activeCount++
			}
		} else {
			companionCount++
		}
	}
	// Verify every single CORE-0202 .. CORE-0266 (all 65 E2EEService APIs) is present!
	for id := 202; id <= 266; id++ {
		key := fmt.Sprintf("CORE-%04d", id)
		if !seen[key] {
			t.Fatalf("missing E2EEService API %s from e2eeServiceAPICatalog", key)
		}
	}
	if !seen["CORE-0188"] || !seen["CORE-0351"] {
		t.Fatal("missing companion API CORE-0188 or CORE-0351")
	}
	if activeCount != 39 || deprecatedCount != 26 || activeCount+deprecatedCount != 65 || companionCount != 2 {
		t.Fatalf("unexpected catalog counts: active=%d deprecated=%d companion=%d", activeCount, deprecatedCount, companionCount)
	}

	// Verify against an offline *zalo.Client that ALL 26 deprecated E2EEService methods return ErrUnsupportedOperation
	// (no network requests are made).
	cfg := zalo.Config{SessionFile: filepath.Join(t.TempDir(), "session.json")}
	client, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatalf("offline NewClient failed: %v", err)
	}
	defer client.Close()

	legacy26 := []struct {
		name string
		fn   func(context.Context, map[string]any) (json.RawMessage, error)
	}{
		{"RequestMessage", client.E2EE.RequestMessage},
		{"UpgradeStatus", client.E2EE.UpgradeStatus},
		{"SendMessageV2", client.E2EE.SendMessageV2},
		{"MGetPreKeyIDs", client.E2EE.MGetPreKeyIDs},
		{"UpdateChainInfo", client.E2EE.UpdateChainInfo},
		{"UpdateKeyStore", client.E2EE.UpdateKeyStore},
		{"DeleteChatFlow", client.E2EE.DeleteChatFlow},
		{"VerifySession", client.E2EE.VerifySession},
		{"AckVerifySession", client.E2EE.AckVerifySession},
		{"GetMediaRecent", client.E2EE.GetMediaRecent},
		{"UpdateMediaInfo", client.E2EE.UpdateMediaInfo},
		{"GroupSendMessageV2", client.E2EE.GroupSendMessageV2},
		{"GroupUpdateConfig", client.E2EE.GroupUpdateConfig},
		{"GroupGetConfig", client.E2EE.GroupGetConfig},
		{"GroupCheckMember", client.E2EE.GroupCheckMember},
		{"GroupGetSenderKey", client.E2EE.GroupGetSenderKey},
		{"GroupSubmitSenderKey", client.E2EE.GroupSubmitSenderKey},
		{"GroupRequestSenderKey", client.E2EE.GroupRequestSenderKey},
		{"GroupUpdateChainInfo", client.E2EE.GroupUpdateChainInfo},
		{"GroupDeleteFlow", client.E2EE.GroupDeleteFlow},
		{"GroupInvite", client.E2EE.GroupInvite},
		{"GroupJoinLink", client.E2EE.GroupJoinLink},
		{"GroupJoinInvBox", client.E2EE.GroupJoinInvBox},
		{"GroupApprovePending", client.E2EE.GroupApprovePending},
		{"GroupGetMediaRecent", client.E2EE.GroupGetMediaRecent},
		{"GroupUpdateMediaInfo", client.E2EE.GroupUpdateMediaInfo},
	}
	if len(legacy26) != 26 {
		t.Fatalf("expected 26 legacy methods, got %d", len(legacy26))
	}
	for _, m := range legacy26 {
		if _, err := m.fn(t.Context(), map[string]any{"x": 1}); !errors.Is(err, zalo.ErrUnsupportedOperation) {
			t.Fatalf("E2EEService.%s did not return ErrUnsupportedOperation: %v", m.name, err)
		}
	}

	// Verify real zaloE2EEClientTransport wraps offline client safely and fails closed on closed socket.
	realTr := newZaloE2EETransport(client)
	r := newE2EERouter("1000", realTr, nil)
	if _, err := r.CheckServerKeyRegistration(t.Context()); !errors.Is(err, zalo.ErrSocketClosed) {
		t.Fatalf("expected ErrSocketClosed on offline GetKeyID, got %v", err)
	}
	if _, err := r.FetchPeerKeyBundles(t.Context(), []model.ID{"42"}, -1, e2eeBundleFetchOpts{}); !errors.Is(err, zalo.ErrSocketClosed) {
		t.Fatalf("expected ErrSocketClosed on offline GetKey, got %v", err)
	}
	// Verify e2eeMsgIDGreater handles arbitrary >2^53 numeric strings accurately.
	if !e2eeMsgIDGreater("9007199254740993", "9007199254740992") || e2eeMsgIDGreater("99", "100") {
		t.Fatal("e2eeMsgIDGreater comparison error")
	}
	if s := e2eeStatusNeedsKeyRotation.String(); s != "needs_key_rotation" {
		t.Fatalf("unexpected status string: %s", s)
	}
	if strconv.Itoa(len(e2eeKnownProtocolDeltas)) == "0" {
		t.Fatal("expected non-empty protocol deltas")
	}
}

func TestE2EERuntimeSyncHooksNoDowngrade(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	cfg := zalo.Config{SessionFile: filepath.Join(t.TempDir(), "session.json")}
	client, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatalf("offline NewClient failed: %v", err)
	}
	defer client.Close()

	oldOnline, oldToast, oldToastUntil := online, toast, toastUntil
	defer func() { online, toast, toastUntil = oldOnline, oldToast, oldToastUntil }()
	n := &network{
		ctx:      ctx,
		c:        client,
		hidden:   knownHiddenState(),
		requests: make(chan operation, 4),
	}
	online = n
	defer detachNetworkE2EERouter(n)

	// 1. Before any E2EE signal, plain thread is not E2EE.
	if n.isE2EE("u777") {
		t.Fatal("plain thread unexpectedly flagged E2EE")
	}

	// 2. Deliver ENABLE_E2EE via sync.go's registered e2eeHook -> n.isE2EE MUST immediately turn true.
	hookMu.RLock()
	eHook := e2eeHook
	tHook := e2eeThreadHook
	hookMu.RUnlock()
	if eHook == nil || tHook == nil {
		t.Fatal("e2ee_router.go init() did not register sync.go E2EE hooks")
	}
	enableRaw := json.RawMessage(`{"data":{"eesession":[{"msgId":"901","cmd":581,"sessionData":{"uidFrom":"777","deviceId":0,"data":"777","ts":5000}}]}}`)
	eHook(n, event.E2EESignal{Cmd: e2eeCmdEnableE2EE, Raw: enableRaw})

	if !n.isE2EE("u777") {
		t.Fatal("network.isE2EE did not reflect ENABLE_E2EE signal via registered hook")
	}

	// 3. Attempting to submit a normal plaintext send on u777 via network.submit MUST be rejected by E2EE guard!
	toast = ""
	if n.submit(operation{action: "send", id: "u777", direct: true, text: "must not downgrade"}) {
		t.Fatal("network.submit allowed plaintext send on E2EE thread")
	}
	if !strings.Contains(toast, "mã hóa đầu cuối") {
		t.Fatalf("expected E2EE rejection notice toast, got %q", toast)
	}
	select {
	case op := <-n.requests:
		t.Fatalf("blocked E2EE send leaked into network.requests: %+v", op)
	default:
	}

	// 4. Incoming IsE2EE=true group message dispatched on client.Handle auto-locks group as E2EE.
	if err := client.Handle.Dispatch(ctx, event.GroupMessage{
		GroupID: "g8888",
		Message: model.Message{MsgID: "55", TimestampMS: 6000, MsgType: model.MsgTypeText, IsE2EE: true},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !n.isE2EE("8888") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !n.isE2EE("8888") {
		t.Fatal("incoming IsE2EE group message did not mark group E2EE via runtime hook")
	}
	toast = ""
	if n.submit(operation{action: "send", id: "8888", direct: false, text: "must not downgrade group"}) {
		t.Fatal("network.submit allowed plaintext send on E2EE group")
	}
	if !strings.Contains(toast, "mã hóa đầu cuối") {
		t.Fatalf("expected E2EE group rejection notice toast, got %q", toast)
	}

	// 5. Explicit cleanup removes router entry cleanly.
	detachNetworkE2EERouter(n)
	e2eeRoutersMu.Lock()
	_, stillPresent := e2eeRouters[n]
	e2eeRoutersMu.Unlock()
	if stillPresent {
		t.Fatal("detachNetworkE2EERouter did not clean up network router")
	}
}
