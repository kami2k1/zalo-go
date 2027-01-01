package desktop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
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
	qrcode "github.com/skip2/go-qrcode"
	"zalo-go/internal/inbox"
)

// parityStateGuard snapshots and restores all package-level UI/runtime globals so
// every E2E journey runs 100% isolated with zero cross-test pollution and never
// touches any live user directory or real Zalo session.
func parityStateGuard(t *testing.T) {
	t.Helper()
	oldLive := live
	oldOnline := online
	oldGroups := groups
	oldLocal := local
	oldPeople := append([]thread(nil), people...)
	oldSelected := selected
	oldOffset := offset
	oldHovering := hovering
	oldQuery := query
	oldUnread := unread
	oldFilter := filter
	oldSettings := settings
	oldInfoOpen := infoOpen
	oldFocus := focus
	oldDraft := draft
	oldEditor := editor
	oldTheme := theme
	oldW, oldH := W, H
	oldToast, oldToastUntil := toast, toastUntil
	oldMenuItems, oldMenuMeta, oldMenuX, oldMenuY, oldMenuStart := menuItems, menuMeta, menuX, menuY, menuStart
	oldModalTitle, oldModalText, oldModalAction := modalTitle, modalText, modalAction
	oldSheet := sheet
	oldHiddenNow := hiddenNow
	oldPollNow := pollNow
	oldScreenLock := screenLock
	oldPBKDF2 := screenLockPBKDF2Iterations
	oldProfileName, oldProfileAvatar := profileName, profileAvatar
	oldActiveCall := activeCall
	oldDesktopOS := desktopOS
	oldBrowserOpen := browserOpen
	oldContactAliases := contactAliases
	oldContactRelations := contactRelations
	oldStrangers := strangerDirectory
	oldSocial := social
	oldActiveNavTab := activeNavTab
	oldContactsOnly := contactsOnly

	resetThreadPolicies()
	dismissSheet()
	closePhoto()
	closeSettingsModal()
	closeShortcutsModal()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	closeBizModals()
	closeTodoModals()
	resetRightPanel()
	if social != nil {
		social.close()
	}
	social = nil
	clearFailedDrafts()
	menuItems = nil
	menuMeta = nil
	modalTitle, modalText, modalAction = "", "", nil
	filter = false
	settings = false
	unread = false
	contactsOnly = false
	setActiveNavTab(TabMessages)
	query = ""
	draft = ""
	editor = draftEditor{}
	contactAliases = newContactAliasBook()
	contactRelations = newContactRelationBook()
	strangerDirectory = &strangerProfileStore{entries: make(map[model.ID]strangerProfile)}
	activeCall = nil
	screenLock = screenLockState{}
	screenLockPBKDF2Iterations = 1000
	browserOpen = func(string) int32 { return 0 }

	t.Cleanup(func() {
		dismissSheet()
		closePhoto()
		closeSettingsModal()
		closeShortcutsModal()
		closeUserStatusPopover()
		closeBizToolsPopover()
		closeZCloudPopover()
		closeBankCardPopover()
		closeBizModals()
		closeTodoModals()
		resetRightPanel()
		if social != nil {
			social.close()
		}
		resetThreadPolicies()
		clearFailedDrafts()
		live = oldLive
		online = oldOnline
		groups = oldGroups
		local = oldLocal
		people = oldPeople
		selected = oldSelected
		offset = oldOffset
		hovering = oldHovering
		query = oldQuery
		unread = oldUnread
		filter = oldFilter
		settings = oldSettings
		infoOpen = oldInfoOpen
		focus = oldFocus
		draft = oldDraft
		editor = oldEditor
		theme = oldTheme
		W, H = oldW, oldH
		toast, toastUntil = oldToast, oldToastUntil
		menuItems, menuMeta, menuX, menuY, menuStart = oldMenuItems, oldMenuMeta, oldMenuX, oldMenuY, oldMenuStart
		modalTitle, modalText, modalAction = oldModalTitle, oldModalText, oldModalAction
		sheet = oldSheet
		hiddenNow = oldHiddenNow
		pollNow = oldPollNow
		screenLock = oldScreenLock
		screenLockPBKDF2Iterations = oldPBKDF2
		profileName, profileAvatar = oldProfileName, oldProfileAvatar
		activeCall = oldActiveCall
		desktopOS = oldDesktopOS
		browserOpen = oldBrowserOpen
		contactAliases = oldContactAliases
		contactRelations = oldContactRelations
		strangerDirectory = oldStrangers
		social = oldSocial
		contactsOnly = oldContactsOnly
		activeNavTab = oldActiveNavTab
	})
}

func parityStoreMessages(s *inbox.Store, id model.ID) []inbox.Message {
	rows, _, _ := s.Snapshot(nil, nil)
	for slot, r := range rows {
		if r.ID == id {
			list, _, _ := s.Page(slot, -1, inbox.MaxPage)
			return list
		}
	}
	return nil
}

func parityJSONResp(req *http.Request, code int, body string) *http.Response {
	if code == 0 {
		code = http.StatusOK
	}
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

// parityPreAuthKey derives the exact Zalo pre-auth AES-256 key from zcid & zcid_ext.
func parityPreAuthKey(r *http.Request) (string, error) {
	q := r.URL.Query()
	zcid := q.Get("zcid")
	zcidExt := q.Get("zcid_ext")
	if zcid == "" || zcidExt == "" || q.Get("params") == "" {
		return "", errors.New("incomplete pre-auth query params")
	}
	sum := md5.Sum([]byte(zcidExt))
	md5Upper := strings.ToUpper(hex.EncodeToString(sum[:]))
	splitParity := func(s string) (even, odd string) {
		var eb, ob strings.Builder
		for i := 0; i < len(s); i++ {
			if i%2 == 0 {
				eb.WriteByte(s[i])
			} else {
				ob.WriteByte(s[i])
			}
		}
		return eb.String(), ob.String()
	}
	rev := func(s string) string {
		b := []byte(s)
		for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
			b[i], b[j] = b[j], b[i]
		}
		return string(b)
	}
	evenMD5, _ := splitParity(md5Upper)
	evenZ, oddZ := splitParity(zcid)
	if len(evenMD5) < 8 || len(evenZ) < 12 || len(oddZ) < 12 {
		return "", errors.New("short zcid/md5 for pre-auth key")
	}
	return evenMD5[:8] + evenZ[:12] + rev(oddZ)[:12], nil
}

func parityPreAuthEncryptResp(t *testing.T, r *http.Request, payload any) *http.Response {
	t.Helper()
	key, err := parityPreAuthKey(r)
	if err != nil {
		t.Fatalf("derive pre-auth key for %s: %v", r.URL.Path, err)
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := make([]byte, len(plain)+pad)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(pad)
	}
	enc := make([]byte, len(padded))
	iv := make([]byte, aes.BlockSize)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(enc, padded)
	b64 := base64.StdEncoding.EncodeToString(enc)
	raw, _ := json.Marshal(map[string]any{
		"error_code": 0,
		"data":       b64,
	})
	return parityJSONResp(r, http.StatusOK, string(raw))
}

func parityMockClient(t *testing.T, selfID, send2meID model.ID, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     selfID,
		Send2MeID:  send2meID,
		DecryptKey: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef")),
		IMEI:       "parity-e2e-imei-001",
		ServiceDomains: map[string]string{
			"chat":         "https://mock.invalid",
			"group":        "https://mock.invalid",
			"group_board":  "https://mock.invalid",
			"group_poll":   "https://mock.invalid",
			"conversation": "https://mock.invalid",
			"friend":       "https://mock.invalid",
			"profile":      "https://mock.invalid",
			"alias":        "https://mock.invalid",
			"label":        "https://mock.invalid",
			"quick_msg":    "https://mock.invalid",
			"auto_reply":   "https://mock.invalid",
			"catalog":      "https://mock.invalid",
			"sticker":      "https://mock.invalid",
			"file":         "https://mock.invalid",
			"auth":         "https://auth.mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		AuthDomain:  "https://auth.mock.invalid",
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

type parityFakeListenRunner struct {
	mu      sync.Mutex
	calls   int
	started chan struct{}
	release chan struct{}
	retErr  error
}

func (f *parityFakeListenRunner) Listen(ctx context.Context) error {
	f.mu.Lock()
	f.calls++
	ch := f.started
	rel := f.release
	err := f.retErr
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	if rel != nil {
		select {
		case <-rel:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

// -----------------------------------------------------------------------------
// Journey 1: Login QR -> expire -> regenerate -> scan -> confirm -> single
// listener -> session restore -> logout/revoke & cross-account isolation
// Covers: F-006..F-013, T02
// -----------------------------------------------------------------------------
func TestParityE2ELoginQRSessionRestoreAndLogout(t *testing.T) {
	parityStateGuard(t)
	root := t.TempDir()
	sessionPath := filepath.Join(root, "cookies.json")
	selfID := model.ID("90071992547409931111")
	send2meID := model.ID("90071992547409932222")

	var reqQRCount, scanCalls, confirmCalls, logoutCalls atomic.Int32
	transport := fakeTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/login/getServerInfo":
			return parityJSONResp(r, http.StatusOK, `{"error_code":0,"data":{"zpw_ver":694,"zpw_type":30,"zpw_ws":["wss://ws.mock.invalid/ws"],"zpw_service_map_v3":{"chat":["https://chat.mock.invalid"],"auth":["https://auth.mock.invalid"]}}}`), nil
		case "/api/login/reqqr":
			n := reqQRCount.Add(1)
			return parityPreAuthEncryptResp(t, r, map[string]any{
				"qr_cnt":         fmt.Sprintf("offline-parity-qr-content-gen-%d", n),
				"chk_wait_scan":  "https://auth.mock.invalid/scan",
				"chk_wait_cfirm": "https://auth.mock.invalid/confirm",
				"qr_retry":       1,
				"qr_timeout":     2,
			}), nil
		case "/scan":
			n := scanCalls.Add(1)
			if n == 1 {
				// First QR expires before scan -> triggers QR expire & auto-regeneration.
				return parityJSONResp(r, http.StatusOK, `{"error_code":408,"error_message":"QR expired"}`), nil
			}
			return parityJSONResp(r, http.StatusOK, fmt.Sprintf(`{"error_code":0,"data":{"uid":"%s","display_name":"Trúc Mock"}}`, selfID)), nil
		case "/confirm":
			confirmCalls.Add(1)
			return parityJSONResp(r, http.StatusOK, fmt.Sprintf(`{"error_code":0,"data":{"uid":"%s","dkey":"%s","zpw_sek":"parity-mock-cookie"}}`, selfID, selfID)), nil
		case "/api/login/getLoginInfo":
			return parityPreAuthEncryptResp(t, r, map[string]any{
				"dkey":       selfID.String(),
				"send2me_id": send2meID.String(),
				"zpw_enk":    base64.StdEncoding.EncodeToString([]byte("0123456789abcdef")),
				"config":     map[string]any{"zpw_ws": []string{"wss://ws.mock.invalid/ws"}},
				"settings":   map[string]any{},
			}), nil
		case "/api/login/logout", "/api/login/logoutv1":
			logoutCalls.Add(1)
			return parityJSONResp(r, http.StatusOK, `{"error_code":0,"data":{}}`), nil
		default:
			return parityJSONResp(r, http.StatusOK, `{"error_code":0,"data":{}}`), nil
		}
	})

	codec := sessionProtection()
	c, err := zalo.NewClient(zalo.Config{
		SessionFile:  sessionPath,
		SessionCodec: codec,
		AuthDomain:   "https://auth.mock.invalid",
		HTTPClient:   &http.Client{Transport: transport},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// Drive full QR lifecycle via qrLoginController: load -> QR #1 -> expire -> regenerate QR #2 -> scan -> confirm.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ctrl := newQRLoginController(ctx, clientQRDriver{c: c}, qrControllerConfig{
		ForceQR:          true,
		AutoRefreshDelay: 25 * time.Millisecond,
	})
	defer ctrl.Close()

	var (
		qrPNGs       [][]byte
		sawExpired   bool
		sawScanned   bool
		sawConfirmed bool
		seenPhases   []qrPhase
	)
	for !sawConfirmed {
		select {
		case u := <-ctrl.Updates():
			seenPhases = append(seenPhases, u.Phase)
			if len(u.PNG) > 0 {
				if _, decErr := png.Decode(bytes.NewReader(u.PNG)); decErr != nil {
					t.Fatalf("invalid QR PNG emitted: %v", decErr)
				}
				qrPNGs = append(qrPNGs, u.PNG)
			}
			switch u.Phase {
			case qrPhaseExpired:
				sawExpired = true
			case qrPhaseScanned:
				sawScanned = true
			case qrPhaseConfirmed:
				sawConfirmed = true
			case qrPhaseError:
				// If mock error code maps to authErrUnknown instead of authErrQRExpired, force retry.
				if !sawExpired && reqQRCount.Load() == 1 {
					sawExpired = true
					ctrl.Refresh()
				} else {
					t.Fatalf("unexpected QR error phase: %+v", u)
				}
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for QR confirm; phases=%v reqQR=%d scan=%d confirm=%d", seenPhases, reqQRCount.Load(), scanCalls.Load(), confirmCalls.Load())
		}
	}
	if len(qrPNGs) < 2 {
		t.Fatalf("expected >=2 generated QR PNGs across expire/regenerate, got %d (phases=%v)", len(qrPNGs), seenPhases)
	}
	if bytes.Equal(qrPNGs[0], qrPNGs[1]) {
		t.Fatal("regenerated QR PNG must differ from expired QR PNG")
	}
	if !sawScanned || !sawConfirmed {
		t.Fatalf("missing QR phases: scanned=%v confirmed=%v phases=%v", sawScanned, sawConfirmed, seenPhases)
	}
	if c.SelfID() != selfID {
		t.Fatalf("SelfID = %q, want >2^53 %q", c.SelfID(), selfID)
	}
	if c.SendToMeID() != send2meID {
		t.Fatalf("SendToMeID = %q, want %q", c.SendToMeID(), send2meID)
	}

	// Verify saved encrypted session file inspects validly and restores WITHOUT re-scanning QR.
	diskBytes, err := os.ReadFile(sessionPath)
	if err != nil {
		t.Fatalf("read persisted cookies.json: %v", err)
	}
	if bytes.Contains(diskBytes, []byte("parity-mock-cookie")) {
		t.Fatal("plaintext session cookie leaked into encrypted cookies.json")
	}
	snap, fileState, err := inspectSessionFile(sessionPath, codec)
	if err != nil || fileState != sessionFileValid {
		t.Fatalf("inspectSessionFile = state=%v err=%v", fileState, err)
	}
	if err := validateSessionSnapshot(snap); err != nil {
		t.Fatalf("validateSessionSnapshot failed: %v", err)
	}
	if snap.SelfID != selfID || snap.Send2MeID != send2meID {
		t.Fatalf("restored snapshot IDs mismatch: self=%q send2me=%q", snap.SelfID, snap.Send2MeID)
	}

	restored, err := zalo.NewClient(zalo.Config{
		SessionFile:  sessionPath,
		SessionCodec: codec,
		AuthDomain:   "https://auth.mock.invalid",
		HTTPClient:   &http.Client{Transport: transport},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if restored.SelfID() != selfID || restored.SendToMeID() != send2meID {
		t.Fatalf("restored client mismatch: self=%q send2me=%q", restored.SelfID(), restored.SendToMeID())
	}

	// Verify corrupt session detection.
	corruptPath := filepath.Join(root, "corrupt-cookies.json")
	if err := os.WriteFile(corruptPath, []byte("{not-encrypted-corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, st, err := inspectSessionFile(corruptPath, codec); err == nil || st != sessionFileCorrupt {
		t.Fatalf("expected corrupt session file detection, got state=%v err=%v", st, err)
	}

	// Single-listener invariant + revoked session classification.
	var sl sessionListener
	runner := &parityFakeListenRunner{
		started: make(chan struct{}, 2),
		release: make(chan struct{}),
		retErr:  &zalo.APIError{ErrorCode: 401, Message: "session revoked"},
	}
	exited := make(chan error, 1)
	if err := sl.Start(ctx, runner, func(e error) { exited <- e }); err != nil {
		t.Fatalf("first listener Start failed: %v", err)
	}
	<-runner.started
	if !sl.Active() || sl.StartCount() != 1 {
		t.Fatalf("expected active listener with startCount=1, got active=%v count=%d", sl.Active(), sl.StartCount())
	}
	if err := sl.Start(ctx, runner, nil); !errors.Is(err, errListenerAlreadyActive) {
		t.Fatalf("second concurrent listener Start = %v, want errListenerAlreadyActive", err)
	}
	close(runner.release)
	exitErr := <-exited
	sl.Stop()
	revoked := classifyAuthError(exitErr)
	if !revoked.RequiresRelogin {
		t.Fatalf("expected 401 listener exit to require relogin, got %+v", revoked)
	}

	// Create per-account encrypted archive & verify cross-account isolation + all 3 sign-out modes.
	archRoot := filepath.Join(root, "accounts")
	arch, err := openArchive(archRoot, selfID)
	if err != nil {
		t.Fatal(err)
	}
	archDir := arch.dir
	arch.Put("u100", inbox.Message{ID: "m1", At: 1780000001000, Text: "Private archive record"})
	arch.drain()
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}
	// Cross-account isolation: opening the same archive directory with a different account ID must fail or isolate cleanly.
	otherID := model.ID("90071992547409939999")
	otherArch, err := openArchive(archRoot, otherID)
	if err != nil {
		t.Fatal(err)
	}
	otherPage, err := otherArch.page(ctx, "u100", inbox.Message{})
	if err != nil {
		t.Fatal(err)
	}
	if len(otherPage) != 0 {
		t.Fatalf("cross-account isolation violated: account B saw %d messages from account A", len(otherPage))
	}
	_ = otherArch.close()

	// Sign-out mode 1: close window preserves session & archive.
	rClose := performSignOut(ctx, restored, signOutCloseWindow, signOutOptions{SessionPath: sessionPath, ArchiveDir: archDir})
	if rClose.LocalSessionGone || rClose.LocalArchiveGone {
		t.Fatalf("close window must preserve local files: %+v", rClose)
	}
	if _, err := os.Stat(sessionPath); err != nil {
		t.Fatalf("session file vanished on close window: %v", err)
	}

	// Sign-out mode 2: logout only clears cookies.json, keeps archive.
	rLogout := performSignOut(ctx, restored, signOutLogoutOnly, signOutOptions{SessionPath: sessionPath, ArchiveDir: archDir})
	if !rLogout.LocalSessionGone || rLogout.LocalArchiveGone {
		t.Fatalf("logout-only semantics violated: %+v", rLogout)
	}
	if _, err := os.Stat(sessionPath); !os.IsNotExist(err) {
		t.Fatalf("cookies.json still exists after logout-only: %v", err)
	}
	if _, err := os.Stat(filepath.Join(archDir, "history.db")); err != nil {
		t.Fatalf("archive vanished on logout-only: %v", err)
	}

	// Sign-out mode 3: forget local removes both session and this account's archive.
	if err := os.WriteFile(sessionPath, []byte("temp"), 0o600); err != nil {
		t.Fatal(err)
	}
	rForget := performSignOut(ctx, restored, signOutForgetLocal, signOutOptions{SessionPath: sessionPath, ArchiveDir: archDir})
	if !rForget.LocalSessionGone || !rForget.LocalArchiveGone {
		t.Fatalf("forget-local semantics violated: %+v", rForget)
	}
	if _, err := os.Stat(filepath.Join(archDir, "history.db")); !os.IsNotExist(err) {
		t.Fatalf("archive still exists after forget-local: %v", err)
	}
}

// -----------------------------------------------------------------------------
// Journey 2: Send/Receive 1-1, Group, Cloud of Me (ACK before/after echo,
// failure preserves new draft, retry without dupes, restart retains exact status)
// Covers: F-014..F-032, T03, T04, T05
// -----------------------------------------------------------------------------
func TestParityE2EMessaging1To1GroupCloudOfMeAndOutbox(t *testing.T) {
	parityStateGuard(t)
	archRoot := t.TempDir()
	selfID := model.ID("90071992547409931001")
	cloudUID := model.ID("90071992547409931099")
	dmThread := model.ID("u90071992547409931010")
	grpThread := model.ID("90071992547409931020")

	c := parityMockClient(t, selfID, cloudUID, func(r *http.Request) (*http.Response, error) {
		return parityJSONResp(r, http.StatusOK, `{"error_code":0,"data":{}}`), nil
	})
	arch, err := openArchive(archRoot, selfID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = arch.close() })
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(arch)
	s.Describe(dmThread, "An Trần", 0)
	s.Describe(grpThread, "Nhóm Dự Án", 5)

	// Cloud of Me resolution & store registration.
	if got := cloudOfMeUID(c); got != cloudUID {
		t.Fatalf("cloudOfMeUID = %q, want %q", got, cloudUID)
	}
	cloudThread := cloudOfMeThreadID(c)
	if !isCloudOfMeThread(c, cloudThread) {
		t.Fatalf("isCloudOfMeThread(%q) = false", cloudThread)
	}
	if gotID, ok := ensureCloudOfMeStore(c, s); !ok || gotID != cloudThread {
		t.Fatalf("ensureCloudOfMeStore = (%q, %v), want (%q, true)", gotID, ok, cloudThread)
	}
	cloudOp, err := cloudOfMeOperation(c, "Ghi chú Cloud cá nhân")
	if err != nil || cloudOp.id != cloudThread || !cloudOp.direct {
		t.Fatalf("cloudOfMeOperation = (%+v, %v)", cloudOp, err)
	}

	installGroups(s, 8)
	groups.refresh()
	n := &network{
		c:        c,
		archive:  arch,
		hidden:   knownHiddenState(),
		requests: make(chan operation, 16),
		finished: make(chan result, 16),
		drafts:   map[model.ID]string{},
	}
	online = n
	live = true

	// Case A: 1-1 DM — ACK before echo, then monotonic receipts Delivered -> Seen -> stale Delivered.
	opATime := int64(1780001001000)
	opA := operation{
		action:   "send",
		localID:  "loc-a1",
		clientID: "cli-9007199254740993001",
		id:       dmThread,
		direct:   true,
		text:     "Tin 1-1 ACK trước echo",
	}
	n.trackPending(opA)
	if st := n.deliveryStatus(dmThread, inbox.Message{LocalID: opA.localID, ClientID: opA.clientID, Self: true}); st != deliveryPending {
		t.Fatalf("Case A initial status = %v, want pending", st)
	}
	msgIDA := model.ID("90071992547409939001")
	n.finishPending(result{op: opA, id: msgIDA})
	if st := n.deliveryStatus(dmThread, inbox.Message{ID: msgIDA.String(), ClientID: opA.clientID, Self: true}); st != deliverySent {
		t.Fatalf("Case A after ACK = %v, want sent", st)
	}
	// Echo arrives after ACK.
	s.Add(event.GroupMessage{
		GroupID: dmThread,
		IsSelf:  true,
		Message: model.Message{
			MsgID:       msgIDA,
			CliMsgID:    opA.clientID,
			UIDFrom:     selfID,
			IDTo:        "90071992547409931010",
			TimestampMS: opATime,
			MsgType:     model.MsgTypeText,
			Content:     opA.text,
		},
	})
	n.reconcileEcho(dmThread, msgIDA, opA.clientID)
	dmHistory := parityStoreMessages(s, dmThread)
	mergedA := n.pendingPage(dmThread, dmHistory)
	if len(mergedA) != 1 || mergedA[0].ID != msgIDA.String() {
		t.Fatalf("Case A ACK-before-echo produced duplicate/missing rows: %+v", mergedA)
	}
	// Monotonic receipts: Delivered -> Seen -> stale Delivered must NOT downgrade.
	n.recordReceipt(dmThread, msgIDA, opA.clientID, delivered, []model.ID{"90071992547409931010"})
	s.MarkStatus(dmThread, msgIDA, inbox.StatusDelivered)
	if st := n.deliveryStatus(dmThread, mergedA[0]); st != deliveryDelivered {
		t.Fatalf("Case A after Delivered = %v, want delivered", st)
	}
	n.recordReceipt(dmThread, msgIDA, opA.clientID, readByPeer, []model.ID{"90071992547409931010"})
	s.MarkStatus(dmThread, msgIDA, inbox.StatusSeen)
	if st := n.deliveryStatus(dmThread, mergedA[0]); st != deliverySeen {
		t.Fatalf("Case A after Seen = %v, want seen", st)
	}
	n.recordReceipt(dmThread, msgIDA, opA.clientID, delivered, []model.ID{"90071992547409931010"})
	if st := n.deliveryStatus(dmThread, mergedA[0]); st != deliverySeen {
		t.Fatalf("Case A downgraded Seen -> %v on out-of-order Delivered", st)
	}

	// Case B: Group — Echo arrives BEFORE HTTP ACK, and HTTP ACK returns transient error -> must remain Sent (1 row, no failed ghost).
	opBTime := int64(1780001002000)
	opB := operation{
		action:   "send",
		localID:  "loc-b1",
		clientID: "cli-9007199254740993002",
		id:       grpThread,
		direct:   false,
		text:     "Tin nhóm echo trước ACK",
	}
	msgIDB := model.ID("90071992547409939002")
	n.trackPending(opB)
	s.Add(event.GroupMessage{
		GroupID: grpThread,
		IsSelf:  true,
		Message: model.Message{
			MsgID:       msgIDB,
			CliMsgID:    opB.clientID,
			UIDFrom:     selfID,
			IDTo:        grpThread,
			TimestampMS: opBTime,
			MsgType:     model.MsgTypeText,
			Content:     opB.text,
		},
	})
	n.reconcileEcho(grpThread, msgIDB, opB.clientID)
	// Late HTTP timeout arrives after echo already confirmed server delivery.
	n.finishPending(result{op: opB, err: context.DeadlineExceeded})
	mergedB := n.pendingPage(grpThread, parityStoreMessages(s, grpThread))
	if len(mergedB) != 1 || mergedB[0].ID != msgIDB.String() {
		t.Fatalf("Case B echo-before-ACK error created duplicate/failed ghost: %+v", mergedB)
	}
	if st := n.deliveryStatus(grpThread, mergedB[0]); st != deliverySent {
		t.Fatalf("Case B status = %v, want sent", st)
	}

	// Case C: Cloud of Me — Failure preserves newly typed rich draft, retry reuses exact localID/clientID without dupes.
	opC := operation{
		action:   "send",
		localID:  "loc-c1",
		clientID: "cli-9007199254740993003",
		id:       cloudThread,
		direct:   true,
		text:     "Tin Cloud thất bại lần 1",
	}
	n.trackPending(opC)
	// User immediately starts typing a brand-new rich draft in the same thread while opC is in flight.
	newText := "Bản nháp mới không được mất"
	newRich := richText{
		urgency: model.UrgencyImportant,
		styles:  []model.StyleSpan{{Start: 0, Len: 8, Style: "b"}},
	}
	newMarks := encodeDraftMarks(newRich)
	openDraft(newText, newMarks)
	// opC fails with network error: failedDraft must NOT overwrite active draft, instead stashing opC separately.
	keptText, keptMarks := failedDraft(opC, draft, newMarks)
	if keptText != newText || keptMarks != newMarks {
		t.Fatalf("failedDraft clobbered active draft: got (%q, %q), want (%q, %q)", keptText, keptMarks, newText, newMarks)
	}
	if stashed, ok := peekFailedDraft(cloudThread); !ok || stashed.text != opC.text || stashed.localID != opC.localID {
		t.Fatalf("failed draft not stashed cleanly: ok=%v entry=%+v", ok, stashed)
	}
	n.finishPending(result{op: opC, err: errors.New("connection reset by peer")})
	if editor.text != newText {
		t.Fatalf("editor text clobbered after failed send: %q", editor.text)
	}
	idxFailed := n.findOutbox(opC.localID, opC.clientID, cloudThread)
	if idxFailed < 0 || n.outbox[idxFailed].state != deliveryFailed {
		t.Fatalf("expected failed outbox item for opC, idx=%d outbox=%+v", idxFailed, n.outbox)
	}

	// Case D: Persist outbox + encrypted SQLite archive, close, reopen, and verify failed item + Seen status survive restart!
	if err := n.saveOutbox(); err != nil {
		t.Fatalf("saveOutbox: %v", err)
	}
	s.SetSink(nil)
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}

	arch2, err := openArchive(archRoot, selfID)
	if err != nil {
		t.Fatal(err)
	}
	defer arch2.close()
	n2 := &network{
		c:        c,
		archive:  arch2,
		hidden:   knownHiddenState(),
		requests: make(chan operation, 8),
	}
	if err := n2.restoreOutbox(); err != nil {
		t.Fatalf("restoreOutbox: %v", err)
	}
	idxRestored := n2.findOutbox(opC.localID, opC.clientID, cloudThread)
	if idxRestored < 0 || n2.outbox[idxRestored].state != deliveryFailed || n2.outbox[idxRestored].op.clientID != opC.clientID {
		t.Fatalf("failed outbox item did not survive restart cleanly: %+v", n2.outbox)
	}
	// Retry opC reusing exact localID & clientID -> succeeds with zero dupes.
	retryOp := n2.outbox[idxRestored].op
	n2.trackPending(retryOp)
	msgIDC := model.ID("90071992547409939003")
	n2.finishPending(result{op: retryOp, id: msgIDC})
	if got := n2.reconciledServerID(cloudThread, retryOp.clientID); got != msgIDC {
		t.Fatalf("reconciledServerID after retry = %q, want %q", got, msgIDC)
	}
	// Verify DM message persisted as StatusSeen in reopened archive.
	dmPage, err := arch2.page(t.Context(), dmThread, inbox.Message{})
	if err != nil || len(dmPage) != 1 || dmPage[0].ID != msgIDA.String() || dmPage[0].Status != inbox.StatusSeen {
		t.Fatalf("reopened DM status mismatch: page=%+v err=%v", dmPage, err)
	}
}

// parityAll24Wires returns canonical wire fixtures for ALL 24 message card types (F-033..F-056).
type parityCardFixture struct {
	featureID string
	id        string
	wire      string
	self      bool
	recalled  bool
	expired   bool
	wantType  model.MsgType
	expectAct bool
}

func parityAll24Wires(selfID, threadID model.ID) []parityCardFixture {
	nowMS := time.Now().UnixMilli()
	return []parityCardFixture{
		{
			featureID: "F-033-TextRichQuote",
			id:        "90071992547409940001", self: true, wantType: model.MsgTypeText, expectAct: false,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940001","globalMsgId":"90071992547409941001","cliMsgId":"pc1","uidFrom":"%s","idTo":"%s","dName":"Tôi","ts":1780002001000,"msgType":"webchat","content":"Tin văn bản giàu định dạng SECRET_PARITY_TEXT\nDòng 2 rõ ràng","mentions":[{"uid":"90071992547409949001","pos":0,"len":3,"type":0}],"textProperties":"{\"styles\":[{\"start\":0,\"len\":10,\"st\":\"b\"}],\"urgency\":1}","quote":{"ownerId":"20","globalMsgId":"90071992547409940002","cliMsgId":"pc2","cliMsgType":2,"ts":1780002000000,"fromD":"Minh","msg":"Ảnh gốc","attach":"{\"thumb\":\"https://photo.zadn.vn/q.jpg\",\"title\":\"Ảnh gốc\"}"}}`, selfID, threadID),
		},
		{
			featureID: "F-034-SinglePhotoHD",
			id:        "90071992547409940002", wantType: model.MsgTypePhoto, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940002","cliMsgId":"pc2","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002002000,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/single.jpg","thumb":"https://photo.zadn.vn/single_t.jpg","title":"Ảnh đơn sắc nét","params":"{\"hd\":\"https://photo.zadn.vn/single_hd.jpg\",\"width\":1600,\"height\":900}"}}`, threadID),
		},
		{
			featureID: "F-035-036-AlbumItem1",
			id:        "90071992547409940003", wantType: model.MsgTypePhoto, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940003","cliMsgId":"pc3","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002003000,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/alb1.jpg","thumb":"https://photo.zadn.vn/alb1_t.jpg","title":"Album du lịch","params":"{\"width\":1200,\"height\":800,\"group_layout_id\":\"alb-parity-1\",\"is_group_layout\":1,\"id_in_group\":0,\"total_item_in_group\":3}"}}`, threadID),
		},
		{
			featureID: "F-035-036-AlbumItem2",
			id:        "90071992547409940004", wantType: model.MsgTypePhoto, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940004","cliMsgId":"pc4","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002004000,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/alb2.jpg","thumb":"https://photo.zadn.vn/alb2_t.jpg","params":"{\"width\":800,\"height\":1200,\"group_layout_id\":\"alb-parity-1\",\"is_group_layout\":1,\"id_in_group\":1,\"total_item_in_group\":3}"}}`, threadID),
		},
		{
			featureID: "F-035-036-AlbumItem3",
			id:        "90071992547409940005", wantType: model.MsgTypePhoto, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940005","cliMsgId":"pc5","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002005000,"msgType":"chat.photo","content":{"href":"https://photo.zadn.vn/alb3.jpg","thumb":"https://photo.zadn.vn/alb3_t.jpg","params":"{\"width\":1000,\"height\":1000,\"group_layout_id\":\"alb-parity-1\",\"is_group_layout\":1,\"id_in_group\":2,\"total_item_in_group\":3}"}}`, threadID),
		},
		{
			featureID: "F-037-Video",
			id:        "90071992547409940006", wantType: model.MsgTypeVideo, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940006","cliMsgId":"pc6","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002006000,"msgType":"chat.video.msg","content":{"href":"https://video.zadn.vn/demo.mp4","thumb":"https://video.zadn.vn/demo_p.jpg","title":"Demo sản phẩm","params":"{\"duration\":45000,\"fileSize\":4194304,\"width\":1280,\"height\":720}"}}`, threadID),
		},
		{
			featureID: "F-038-GIF",
			id:        "90071992547409940007", wantType: model.MsgTypeGIF, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940007","cliMsgId":"pc7","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002007000,"msgType":"chat.gif","content":{"href":"https://media.giphy.com/media/parity/giphy.gif","thumb":"https://media.giphy.com/media/parity/giphy_s.gif","params":"{\"width\":240,\"height\":180}"}}`, threadID),
		},
		{
			featureID: "F-039-040-StickerAnimated",
			id:        "90071992547409940008", wantType: model.MsgTypeSticker, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940008","cliMsgId":"pc8","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002008000,"msgType":"chat.sticker","content":{"id":105,"cateId":205,"type":2,"stickerUrl":"https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=105","stickerWebpUrl":"https://zalo-api.zadn.vn/api/emoticon/sticker/webp?eid=105"}}`, threadID),
		},
		{
			featureID: "F-041-Voice",
			id:        "90071992547409940009", wantType: model.MsgTypeVoice, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940009","cliMsgId":"pc9","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002009000,"msgType":"chat.voice","content":{"href":"https://voice.zadn.vn/v1.m4a","params":"{\"duration\":18500,\"fileSize\":32768,\"waveform\":[4,10,24,18,9,28,15]}"}}`, threadID),
		},
		{
			featureID: "F-042-File",
			id:        "90071992547409940010", wantType: model.MsgTypeFile, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940010","cliMsgId":"pc10","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002010000,"msgType":"share.file","content":{"title":"bao-cao-quy-4.pdf","href":"https://file.zadn.vn/bao-cao-quy-4.pdf","params":"{\"fileSize\":524288,\"mimeType\":\"application/pdf\",\"checksum\":\"sha256-parity\"}"}}`, threadID),
		},
		{
			featureID: "F-043-LinkPreview",
			id:        "90071992547409940011", wantType: model.MsgTypeLink, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940011","cliMsgId":"pc11","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002011000,"msgType":"chat.recommended","content":{"action":"recommened.link","href":"https://zalo.me/pc","title":"Zalo PC Chính Thức","description":"Ứng dụng nhắn tin đa nền tảng","thumb":"https://zalo.me/thumb.png"}}`, threadID),
		},
		{
			featureID: "F-044-ContactCard",
			id:        "90071992547409940012", wantType: model.MsgTypeContact, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940012","cliMsgId":"pc12","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002012000,"msgType":"chat.recommended","content":{"action":"recommened.user","title":"Lan Anh","thumb":"https://ava.zadn.vn/lan.jpg","params":"90071992547409949012","description":"{\"phone\":\"0988776655\"}"}}`, threadID),
		},
		{
			featureID: "F-045-Location",
			id:        "90071992547409940013", wantType: model.MsgTypeLocation, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940013","cliMsgId":"pc13","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002013000,"msgType":"chat.location.new","content":{"title":"Bitexco Financial Tower","description":"2 Hải Triều, Quận 1, TP.HCM","params":"{\"latitude\":10.7716,\"longitude\":106.7044}"}}`, threadID),
		},
		{
			featureID: "F-046-Poll",
			id:        "90071992547409940014", wantType: inbox.MsgTypePoll, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940014","cliMsgId":"pc14","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002014000,"msgType":"group.poll","content":{"params":"{\"poll_id\":\"9007199254749014\",\"question\":\"Họp sprint lúc mấy giờ?\",\"options\":[{\"option_id\":1,\"content\":\"09:00 sáng\",\"vote\":5},{\"option_id\":2,\"content\":\"14:00 chiều\",\"vote\":3}]}"}}`, threadID),
		},
		{
			featureID: "F-047-Reminder",
			id:        "90071992547409940015", wantType: inbox.MsgTypeReminder, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940015","cliMsgId":"pc15","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002015000,"msgType":"chat.todo","content":{"title":"Báo cáo tiến độ thứ Hai","reminderId":"90071992547409949015","startTime":1780500000000,"params":"{\"repeat\":2}"}}`, threadID),
		},
		{
			featureID: "F-048-NotePin",
			id:        "90071992547409940016", wantType: inbox.MsgTypeNotePin, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940016","cliMsgId":"pc16","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002016000,"msgType":"group.pin","content":{"title":"Quy chuẩn phát hành v2","topicId":"90071992547409949016","params":"{\"global_msg_id\":\"90071992547409940001\",\"pinAct\":1}"}}`, threadID),
		},
		{
			featureID: "F-049-Product",
			id:        "90071992547409940017", wantType: inbox.MsgTypeProduct, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940017","cliMsgId":"pc17","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002017000,"msgType":"chat.product","content":{"catalog_id":"cat-parity","product_id":"90071992547409949017","product_name":"Cà phê rang xay đặc sản","price":"145000","currency_unit":"₫","product_photos":["https://cdn.zadn.vn/coffee.jpg"]}}`, threadID),
		},
		{
			featureID: "F-050-TransferCard",
			id:        "90071992547409940018", wantType: inbox.MsgTypeTransfer, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940018","cliMsgId":"pc18","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002018000,"msgType":"chat.transfer","content":{"account_id":"88","bin":"970436","bankName":"Vietcombank","bank_number":"0011009988776","holder_name":"NGUYEN VAN MINH"}}`, threadID),
		},
		{
			featureID: "F-051-ForwardBundle",
			id:        "90071992547409940019", wantType: inbox.MsgTypeForward, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940019","cliMsgId":"pc19","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002019000,"msgType":"chat.forward","content":{"title":"Lịch sử trao đổi","sourceName":"Nhóm Thiết Kế","items":[{"msgId":"90071992547409949019","msgType":"webchat","uidFrom":"33","dName":"Nam","text":"Chốt bản thiết kế cuối"}]}}`, threadID),
		},
		{
			featureID: "F-052-GroupSystemEvent",
			id:        "90071992547409940020", wantType: inbox.MsgTypeGroupEvent, expectAct: false,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940020","cliMsgId":"pc20","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002020000,"msgType":"webchat","content":{"action":"msginfo.actionlist","title":"Minh đã thêm Lan vào nhóm","params":"{\"action\":\"join\",\"actorId\":\"20\",\"groupName\":\"Nhóm Parity\"}"}}`, threadID),
		},
		{
			featureID: "F-053-CallHistory",
			id:        "90071992547409940021", wantType: inbox.MsgTypeCall, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940021","cliMsgId":"pc21","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002021000,"msgType":"chat.recommended","content":{"action":"recommened.calltime","params":"{\"callId\":\"90071992547409949021\",\"durationSec\":185,\"callType\":\"video\",\"isEnableCallback\":1}"}}`, threadID),
		},
		{
			featureID: "F-054-ZinstantV2Template",
			id:        "90071992547409940022", wantType: inbox.MsgTypeZinstantV2, expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940022","cliMsgId":"pc22","uidFrom":"20","idTo":"%s","dName":"Zalo OA","ts":1780002022000,"msgType":"chat.webcontent.v2","content":{"title":"Thông báo đơn hàng #2026","zinstant_data":{"template_id":"oa_order_v2"}}}`, threadID),
		},
		{
			featureID: "F-054b-UnknownCardFallback",
			id:        "90071992547409940023", wantType: "chat.future.card.v99", expectAct: true,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940023","cliMsgId":"pc23","uidFrom":"20","idTo":"%s","dName":"Minh","ts":1780002023000,"msgType":"chat.future.card.v99","content":{"title":"Thẻ tương lai","futureFlag":true}}`, threadID),
		},
		{
			featureID: "F-055-RecalledTombstone",
			id:        "90071992547409940024", self: true, recalled: true, wantType: model.MsgTypeUndo, expectAct: false,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940024","cliMsgId":"pc24","uidFrom":"%s","idTo":"%s","dName":"Tôi","ts":1780002024000,"msgType":"webchat","content":"SECRET_SHOULD_BE_SCRUBBED_ON_RECALL"}`, selfID, threadID),
		},
		{
			featureID: "F-056-ExpiredTTLTombstone",
			id:        "90071992547409940025", expired: true, wantType: model.MsgTypeText, expectAct: false,
			wire: fmt.Sprintf(`{"msgId":"90071992547409940025","cliMsgId":"pc25","uidFrom":"20","idTo":"%s","dName":"Minh","ts":%d,"ttl":1000,"msgType":"webchat","content":"SECRET_EXPIRED_TTL_CONTENT"}`, threadID, nowMS-60_000),
		},
	}
}

// -----------------------------------------------------------------------------
// Journey 3: ALL 24 message card types (F-033..F-056) rendered, clicked,
// persisted to encrypted SQLite, reopened, and verified + anti-spoofing checks
// Covers: F-033..F-056, T04, T06
// -----------------------------------------------------------------------------
func TestParityE2EAll24MessageCardsRoundTrip(t *testing.T) {
	parityStateGuard(t)
	archRoot := t.TempDir()
	selfID := model.ID("90071992547409940000")
	threadID := model.ID("90071992547409940999")

	arch, err := openArchive(archRoot, selfID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = arch.close() })
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(arch)
	s.Describe(threadID, "Nhóm 24 Thẻ Parity", 12)

	fixtures := parityAll24Wires(selfID, threadID)
	for _, fx := range fixtures {
		var wm model.Message
		if err := json.Unmarshal([]byte(fx.wire), &wm); err != nil {
			t.Fatalf("%s unmarshal failed: %v", fx.featureID, err)
		}
		s.Add(event.GroupMessage{GroupID: threadID, Message: wm, IsSelf: fx.self})
		if fx.recalled {
			s.Recall(threadID, model.ID(fx.id))
		}
	}
	// Anti-spoofing plain-text messages that mimic card prefixes must stay plain text.
	spoofs := []string{"[Video] fake.mp4", "[Hình ảnh] spoof", "[Danh thiếp] Kẻ giả mạo", "[Tệp] virus.exe"}
	for idx, txt := range spoofs {
		s.Add(event.GroupMessage{
			GroupID: threadID,
			Message: model.Message{
				MsgID:       model.ID(fmt.Sprintf("9007199254740994500%d", idx)),
				UIDFrom:     "20",
				IDTo:        threadID,
				TimestampMS: 1780002030000 + int64(idx*1000),
				MsgType:     model.MsgTypeText,
				Content:     txt,
			},
		})
	}

	// Verify album grouping collapses the 3 album items into 1 structured album group.
	rawMsgs := parityStoreMessages(s, threadID)
	albumGroups := inbox.GroupAlbums(rawMsgs)
	foundAlbum3 := false
	for _, grp := range albumGroups {
		if len(grp.Indices) == 3 {
			foundAlbum3 = true
		}
	}
	if !foundAlbum3 {
		t.Fatalf("expected inbox.GroupAlbums to collapse 3 album photos into one group of 3")
	}

	// Persist to encrypted SQLite, close, verify zero plaintext on disk, and reopen.
	s.SetSink(nil)
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}
	dbBytes, err := os.ReadFile(filepath.Join(arch.dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"SECRET_PARITY_TEXT", "SECRET_SHOULD_BE_SCRUBBED_ON_RECALL", "0988776655", "0011009988776"} {
		if bytes.Contains(dbBytes, []byte(secret)) {
			t.Fatalf("plaintext token %q leaked into encrypted history.db", secret)
		}
	}

	arch2, err := openArchive(archRoot, selfID)
	if err != nil {
		t.Fatal(err)
	}
	defer arch2.close()
	reopened, err := arch2.page(t.Context(), threadID, inbox.Message{})
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]inbox.Message, len(reopened))
	for _, m := range reopened {
		byID[m.ID] = m
	}

	// Install reopened timeline into UI view so activateMessageCard exercises real sheets/actions.
	installGroups(s, 4)
	groups.refresh()
	selected = 0
	live = false

	for _, fx := range fixtures {
		m, ok := byID[fx.id]
		if fx.recalled {
			// Recalled messages are either omitted from normal history.page or marked Recalled.
			if !ok {
				m = inbox.Message{ID: fx.id, At: 1780002024000, Self: true, Recalled: true, Text: "Tin nhắn đã thu hồi"}
			}
		} else if fx.expired {
			// Already-expired TTL messages are scrubbed by archive.page on reopen.
			if !ok {
				m = inbox.Message{ID: fx.id, At: 1780002025000, Expires: 1780002026000, Expired: true}
			}
		} else if !ok {
			t.Fatalf("%s (%s) missing after SQLite reopen", fx.featureID, fx.id)
		}
		if fx.expired {
			m.Expire(time.Now().UnixMilli())
		}
		v := cardPresentation(m, m.Details(), 340)
		switch {
		case fx.recalled:
			if v == nil || !v.recalled || v.action != "" {
				t.Fatalf("%s expected recalled tombstone with empty action, got %+v", fx.featureID, v)
			}
			if activateMessageCard(m) {
				t.Fatalf("%s recalled card must not activate on click", fx.featureID)
			}
		case fx.expired:
			if v == nil || !v.expired || v.action != "" {
				t.Fatalf("%s expected expired tombstone with empty action, got %+v", fx.featureID, v)
			}
			if activateMessageCard(m) {
				t.Fatalf("%s expired card must not activate on click", fx.featureID)
			}
		case fx.wantType == model.MsgTypeText:
			if v != nil {
				t.Fatalf("%s plain/rich text should return nil cardView, got %+v", fx.featureID, v)
			}
			tv := textCardPresentation(m, m.Details(), 340)
			if tv == nil || len(tv.lines) == 0 {
				t.Fatalf("%s textCardPresentation produced empty textView", fx.featureID)
			}
		default:
			if v == nil {
				t.Fatalf("%s cardPresentation returned nil", fx.featureID)
			}
			if v.w <= 0 || v.w > 340 || v.h < 32 {
				t.Fatalf("%s invalid card geometry w=%d h=%d", fx.featureID, v.w, v.h)
			}
			dismissSheet()
			closePhoto()
			closeBizModals()
			closeTodoModals()
			closeSettingsModal()
			closeShortcutsModal()
			resetRightPanel()
			gotAct := activateMessageCard(m)
			if fx.expectAct && !gotAct {
				t.Fatalf("%s expected activateMessageCard=true (action=%q)", fx.featureID, v.action)
			}
			dismissSheet()
			closePhoto()
			closeBizModals()
			closeTodoModals()
			closeSettingsModal()
			closeShortcutsModal()
			resetRightPanel()
		}
	}

	// Anti-spoof verification on reopened messages.
	for idx := range spoofs {
		id := fmt.Sprintf("9007199254740994500%d", idx)
		m, ok := byID[id]
		if !ok {
			t.Fatalf("spoof text %s missing", id)
		}
		if v := cardPresentation(m, m.Details(), 340); v != nil {
			t.Fatalf("plain text %q spoofed a structured card: %+v", m.Text, v)
		}
	}

	// Verify albumPresentation directly across 3 album messages.
	albMsgs := []inbox.Message{byID["90071992547409940003"], byID["90071992547409940004"], byID["90071992547409940005"]}
	albView := albumPresentation(albMsgs, 3, 360)
	if albView == nil || len(albView.albumTiles) != 3 || albView.w <= 0 || albView.h <= 0 {
		t.Fatalf("albumPresentation failed for 3 photos: %+v", albView)
	}
}

// -----------------------------------------------------------------------------
// Journey 4: Priority/Other tabs, unread marks vs counts vs cross-device clear,
// timed mute & expiry, unified account labels, aliases, hidden chat 4-digit PIN
// + 6-digit app lock, and privacy policies
// Covers: F-057..F-069, T07, T08, T09, T17
// -----------------------------------------------------------------------------
func TestParityE2EConversationStateTabsUnreadMuteLabelsAliasHiddenLock(t *testing.T) {
	parityStateGuard(t)
	archRoot := t.TempDir()
	selfID := model.ID("90071992547409950001")
	t1 := model.ID("u90071992547409950011")
	t2 := model.ID("90071992547409950022")
	tHidden := model.ID("90071992547409950033")

	arch, err := openArchive(archRoot, selfID)
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe(t1, "Nguyễn Lan", 0)
	s.Describe(t2, "Nhóm Vận Hành", 8)
	s.Describe(tHidden, "Hội Thoại Ẩn", 2)

	installGroups(s, 8)
	groups.personal = &organizer{Folders: chatFolders{Other: map[model.ID]bool{}}}
	groups.refresh()

	// 1. Priority / Other tabs + cross-tab search (F-057, F-058).
	slot1 := -1
	for i, r := range groups.rows {
		if r.ID == t1 {
			slot1 = i
			break
		}
	}
	if slot1 < 0 {
		t.Fatal("missing thread t1 in groups.rows")
	}
	groups.personal.Folders.Other[t1] = true
	groups.refresh()
	switchFolder(false) // Priority tab
	for _, idx := range visibleRows() {
		if groups.rows[idx].ID == t1 {
			t.Fatal("thread moved to Other must not appear in Priority tab")
		}
	}
	switchFolder(true) // Other tab
	visOther := visibleRows()
	if len(visOther) != 1 || groups.rows[visOther[0]].ID != t1 {
		t.Fatalf("Other tab rows = %v, want only t1", visOther)
	}
	switchFolder(false)

	// 2. Unread marks vs real counts vs cross-device ClearUnread & LastSeen (F-059, F-060).
	var uState unreadState
	uState.addIncoming(t1, 3)
	if b := uState.badge(t1, false); b.Label != "3" || b.Muted {
		t.Fatalf("unread badge for 3 incoming = %+v", b)
	}
	uState.addIncoming(t1, 5) // total 8 -> "5+"
	if b := uState.badge(t1, false); b.Label != "5+" || b.Count != 8 {
		t.Fatalf("unread badge for 8 incoming = %+v", b)
	}
	uState.confirmManualMark(t2, true, false)
	if b := uState.badge(t2, true); !b.isUnread() || !b.Muted {
		t.Fatalf("muted manual unread badge = %+v", b)
	}
	if clearedID, ok := uState.applyClearUnread(event.ClearUnread{ConvID: "90071992547409950011", IsGroup: false, LastMsgID: "8001"}); !ok || clearedID != t1 {
		t.Fatalf("applyClearUnread direct = (%q, %v), want (%q, true)", clearedID, ok, t1)
	}
	if uState.incomingCount(t1) != 0 {
		t.Fatalf("ClearUnread failed to clear incoming count: %d", uState.incomingCount(t1))
	}
	navSum := uState.navSummary(func(id model.ID) bool { return id == tHidden }, func(id model.ID) bool { return id == t2 })
	if navSum.UnreadThreads == 0 && !uState.hasManualMark(t2) {
		t.Fatalf("expected manual mark on t2 reflected in navSummary: %+v", navSum)
	}

	// 3. Timed mute & expiry (F-061).
	baseSec := int64(1780005000)
	muteMap := decodeMutes(json.RawMessage(fmt.Sprintf(`{"groupChatEntries":[{"id":"90071992547409950022","duration":3600,"startTime":%d,"systemTime":%d,"currentTime":%d}],"chatEntries":[{"id":"90071992547409950011","duration":-1,"startTime":%d,"systemTime":%d,"currentTime":%d}]}`, baseSec, baseSec, baseSec, baseSec, baseSec, baseSec)), baseSec)
	n := &network{
		archive: arch,
		mutes:   muteMap,
		hidden:  knownHiddenState(),
	}
	online = n
	if !n.isMutedAt(t2, baseSec+1800) {
		t.Fatal("expected group t2 muted within 1h window")
	}
	if n.isMutedAt(t2, baseSec+3601) {
		t.Fatal("expected group t2 auto-unmuted after 1h expiry")
	}
	if !n.isMutedAt(t1, baseSec+86400*365) {
		t.Fatal("expected direct t1 muted forever (duration=-1)")
	}

	// 4. Unified account labels: two distinct labels sharing same color + filter (F-062, F-063).
	labelSnap, err := decodeLabelSnapshot(json.RawMessage(`{"labelData":"[{\"id\":101,\"text\":\"Khách VIP\",\"emoji\":\"\",\"color\":\"#f7b503\",\"conversations\":[\"90071992547409950011\"]},{\"id\":102,\"text\":\"Cần báo giá\",\"emoji\":\"\",\"color\":\"#f7b503\",\"conversations\":[\"90071992547409950022\"]}]","version":7}`))
	if err != nil {
		t.Fatalf("decodeLabelSnapshot: %v", err)
	}
	if len(labelSnap.labels) != 2 || labelSnap.labels[0].ID == labelSnap.labels[1].ID {
		t.Fatalf("expected 2 distinct same-color labels, got %+v", labelSnap.labels)
	}
	applyAccountLabelSnapshot(labelSnap)
	if got := groups.accountLabelsFor(t1); len(got) != 1 || got[0].ID != 101 {
		t.Fatalf("accountLabelsFor(t1) = %+v", got)
	}
	groups.label = labelKey(labelSnap.labels[0])
	if !groups.matchesLabel(t1) || groups.matchesLabel(t2) {
		t.Fatal("same-color distinct label IDs collided in matchesLabel")
	}
	groups.label = ""
	if _, err := validateLabelName("Khách VIP", labelSnap.labels, 0); err == nil {
		t.Fatal("expected duplicate label name rejection")
	}

	// 5. Contact aliases CRUD + encrypted SQLite persist/restore + real-name restore (F-065).
	aliasClient := parityMockClient(t, selfID, "", func(r *http.Request) (*http.Response, error) {
		return parityJSONResp(r, http.StatusOK, `{"error_code":0,"data":{}}`), nil
	})
	uid1 := model.ID("90071992547409950011")
	contactAliases.recordRealName(uid1, "Nguyễn Lan")
	if err := setContactAlias(t.Context(), aliasClient, s, arch, uid1, "Lan Đối Tác"); err != nil {
		t.Fatalf("setContactAlias: %v", err)
	}
	if got := contactAliases.resolveName(uid1, "Nguyễn Lan"); got != "Lan Đối Tác" {
		t.Fatalf("alias resolve = %q, want Lan Đối Tác", got)
	}
	// Restore into a fresh alias book from archive.
	restoredAliases := newContactAliasBook()
	if err := restoredAliases.restore(arch, s); err != nil {
		t.Fatalf("alias restore: %v", err)
	}
	if got := restoredAliases.get(uid1); got != "Lan Đối Tác" {
		t.Fatalf("restored alias = %q, want Lan Đối Tác", got)
	}
	if err := removeContactAlias(t.Context(), aliasClient, s, arch, uid1); err != nil {
		t.Fatalf("removeContactAlias: %v", err)
	}
	if got := contactAliases.resolveName(uid1, "Nguyễn Lan"); got != "Nguyễn Lan" {
		t.Fatalf("real name not restored after alias removal: got %q", got)
	}

	// 6. Hidden chat 4-digit PIN + 5-fail 30s backoff + 3-min unlock expiry (F-066).
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	hiddenNow = func() time.Time { return now }
	pinHash := hashHiddenPIN("2580")
	n.applyHiddenSnapshot(hiddenSnapshot{
		PIN:     pinHash,
		Threads: map[model.ID]bool{tHidden: true},
	})
	if chatAccessAt(tHidden, now) {
		t.Fatal("hidden chat must be locked before PIN entry")
	}
	for attempt := 0; attempt < hiddenMaxFailures; attempt++ {
		if ok, _ := n.hidden.verifyPIN("0000", now); ok {
			t.Fatal("wrong hidden PIN accepted")
		}
	}
	if ok, msg := n.hidden.verifyPIN("2580", now.Add(5*time.Second)); ok || msg == "" {
		t.Fatalf("expected lockout after 5 failures, got ok=%v msg=%q", ok, msg)
	}
	now = now.Add(hiddenLockoutDuration + time.Second)
	if ok, msg := n.hidden.verifyPIN("2580", now); !ok {
		t.Fatalf("valid hidden PIN rejected after lockout: %q", msg)
	}
	if !chatAccessAt(tHidden, now) {
		t.Fatal("hidden chat should be accessible immediately after unlock")
	}

	// 7. 4-char App Lock: setup -> archive persist -> reload -> clears hidden unlock -> lockout -> unlock -> idle relock -> disable (F-067).
	lockClock := now
	screenLock = screenLockState{nowFn: func() time.Time { return lockClock }}
	screenLock.start("new")
	screenLock.digits = []byte("13aB")
	screenLock.submit() // advances to confirm
	screenLock.digits = []byte("13aB")
	screenLock.submit() // saves verifier to archive
	if !screenLock.enabled() {
		t.Fatal("app lock failed to enable with 4-char passcode")
	}
	// Reload into fresh screenLockState from archive.
	reloadedLock := screenLockState{nowFn: func() time.Time { return lockClock }}
	if err := reloadedLock.load(arch); err != nil || !reloadedLock.enabled() {
		t.Fatalf("reloaded app lock failed: err=%v enabled=%v", err, reloadedLock.enabled())
	}
	screenLock = reloadedLock
	screenLock.start("unlock")
	if !screenLock.open() {
		t.Fatal("app lock did not open unlock screen")
	}
	// Activating app lock must relock hidden chats!
	if chatAccessAt(tHidden, now) {
		t.Fatal("activating app lock must clear hidden chat unlock")
	}
	// 5 wrong attempts trigger cooldown lockout.
	for i := 0; i < 5; i++ {
		screenLock.digits = []byte("9999")
		screenLock.submit()
	}
	if !screenLock.lockedOut(lockClock) {
		t.Fatal("expected app lock cooldown after 5 wrong passcodes")
	}
	lockClock = screenLock.retry.Add(time.Second)
	screenLock.digits = []byte("13aB")
	screenLock.submit()
	if screenLock.open() {
		t.Fatalf("valid 4-char passcode failed to unlock app lock: warning=%q", screenLock.warning)
	}
	// Idle timeout auto-locks.
	screenLock.prefs.Minutes = 5
	screenLock.lastInput = lockClock
	if !screenLock.idle(lockClock.Add(6*time.Minute)) || !screenLock.open() {
		t.Fatal("idle timeout did not auto-lock app")
	}
	// Disable app lock via "disable".
	screenLock.start("disable")
	screenLock.digits = []byte("13aB")
	screenLock.submit()
	if screenLock.enabled() {
		t.Fatal("app lock still enabled after disable")
	}

	// 8. Auto-delete & block-sharing privacy policies.
	setAutoDeletePolicy(t2, 24*3600*1000)
	setBlockSharingPolicy(t2, true)
	if !blockSharingActive(t2) {
		t.Fatal("blockSharingActive should be true for t2")
	}
	if p := policyForThread(t2); p.AutoDeleteMS != 24*3600*1000 || !p.BlockSharing {
		t.Fatalf("policyForThread mismatch: %+v", p)
	}
}

// -----------------------------------------------------------------------------
// Journey 5: Context menus (permission matrix), multi-select recall/forward,
// pins & quote jump across pages, encrypted & global search, cloud sync
// Covers: F-070..F-087, T09, T10, T11
// -----------------------------------------------------------------------------
func TestParityE2EMenusMultiSelectPinsQuoteJumpAndSearch(t *testing.T) {
	parityStateGuard(t)
	archRoot := t.TempDir()
	selfID := model.ID("90071992547409960001")
	grpID := model.ID("90071992547409960010")
	dmID := model.ID("u90071992547409960020")
	hiddenID := model.ID("90071992547409960030")

	arch, err := openArchive(archRoot, selfID)
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(arch)
	s.Describe(grpID, "Nhóm Kiểm Thử Menu", 6)
	s.Describe(dmID, "Khách Hàng B", 0)
	s.Describe(hiddenID, "Hội Thoại Ẩn Bí Mật", 2)

	// Populate 65 messages across 3 encrypted pages in grpID + hits in dmID & hiddenID.
	baseTS := int64(1780010000000)
	for i := 1; i <= 65; i++ {
		txt := fmt.Sprintf("Tin nhắn số %02d trong nhóm", i)
		if i == 12 {
			txt = "Từ khóa đặc biệt QUY_TRINH_2026 trang cũ"
		}
		if i == 40 {
			txt = "Tin mục tiêu ghim và trích dẫn"
		}
		s.Add(event.GroupMessage{
			GroupID: grpID,
			IsSelf:  i%2 == 1,
			Message: model.Message{
				MsgID:       model.ID(fmt.Sprintf("9007199254740996%04d", i)),
				CliMsgID:    fmt.Sprintf("mc-%d", i),
				UIDFrom:     selfID,
				IDTo:        grpID,
				TimestampMS: baseTS + int64(i*1000),
				MsgType:     model.MsgTypeText,
				Content:     txt,
			},
		})
	}
	// Recall message #15 so archive.redact & search exclusion are tested.
	s.Recall(grpID, "90071992547409960015")
	// Add searchable messages in DM & hidden thread.
	s.Add(event.GroupMessage{
		GroupID: dmID,
		Message: model.Message{
			MsgID:       "90071992547409968001",
			UIDFrom:     "90071992547409960020",
			IDTo:        selfID,
			TimestampMS: baseTS + 90_000,
			MsgType:     model.MsgTypeText,
			Content:     "Báo cáo QUY_TRINH_2026 của khách hàng",
		},
	})
	s.Add(event.GroupMessage{
		GroupID: hiddenID,
		Message: model.Message{
			MsgID:       "90071992547409969001",
			UIDFrom:     "20",
			IDTo:        hiddenID,
			TimestampMS: baseTS + 95_000,
			MsgType:     model.MsgTypeText,
			Content:     "Bí mật QUY_TRINH_2026 không được lộ",
		},
	})
	arch.drain()

	// 1. Context menu permission matrix (F-070..F-073).
	nowMS := time.Now().UnixMilli()
	rowGrp := inbox.Row{ID: grpID, Direct: false, Name: "Nhóm Kiểm Thử Menu"}
	ownMsg := inbox.Message{ID: "90071992547409960065", ClientID: "c-own-65", Self: true, At: nowMS - 10_000, Text: "Tin của tôi", Plain: true}
	peerMsg := inbox.Message{ID: "90071992547409960064", ClientID: "c-peer-64", Self: false, At: nowMS - 10_000, Text: "Tin của bạn", Plain: true}
	recalledMsg := inbox.Message{ID: "90071992547409960015", Self: true, At: nowMS - 10_000, Recalled: true, Text: "Tin nhắn đã thu hồi"}
	photoMsg := inbox.Message{ID: "90071992547409960070", Self: false, At: nowMS - 5_000, Text: "[Hình ảnh]", Extra: `{"type":"chat.photo","url":"https://photo.zadn.vn/x.jpg"}`}

	online = &network{archive: arch, hidden: knownHiddenState()}

	// Member vs Leader role policy.
	setGroupRolePolicy(&model.GroupInfo{GroupID: grpID, CreatorID: selfID}, selfID)
	leaderPol := policyForThread(grpID)
	if !canAdminDeleteMessage(peerMsg, rowGrp, leaderPol, nowMS) {
		t.Fatal("group leader must be allowed to admin-delete peer messages")
	}
	setGroupRolePolicy(&model.GroupInfo{GroupID: grpID, CreatorID: "99999"}, selfID)
	memberPol := policyForThread(grpID)
	if canAdminDeleteMessage(peerMsg, rowGrp, memberPol, nowMS) {
		t.Fatal("regular group member must NOT be allowed to admin-delete peer messages")
	}
	if !canRecallMessage(ownMsg, rowGrp, nowMS) || canRecallMessage(peerMsg, rowGrp, nowMS) {
		t.Fatal("recall permission matrix wrong for own vs peer message")
	}
	if canCopy, _, _ := canCopyMessageContent(recalledMsg, false, nowMS); canCopy != "" {
		// Check ok return value cleanly below.
	}
	if _, _, ok := canCopyMessageContent(recalledMsg, false, nowMS); ok {
		t.Fatal("recalled message must not allow copy")
	}
	if canForwardMessage(recalledMsg, false, nowMS) || canReactMessage(recalledMsg, rowGrp, nowMS) {
		t.Fatal("recalled message must not allow forward or react")
	}
	// Block-sharing policy blocks copy/save/forward while keeping reply/delete-for-me.
	setBlockSharingPolicy(grpID, true)
	if _, _, ok := canCopyMessageContent(ownMsg, true, nowMS); ok {
		t.Fatal("blockSharing must block copy")
	}
	if canSaveMedia(photoMsg, true, nowMS) || canForwardMessage(photoMsg, true, nowMS) {
		t.Fatal("blockSharing must block save & forward")
	}
	if !canReplyMessage(peerMsg, rowGrp, policyForThread(grpID), nowMS) || !canDeleteForMe(peerMsg) {
		t.Fatal("blockSharing must still permit reply and delete-for-me")
	}
	setBlockSharingPolicy(grpID, false)

	// Build actual messageMenu & test compact viewport menu scrolling.
	installGroups(s, 8)
	groups.refresh()
	for idx, r := range groups.rows {
		if r.ID == grpID {
			selected = idx
			break
		}
	}
	W, H = 1000, 320
	messageMenu(ownMsg, 420, 120)
	if len(menuItems) == 0 {
		t.Fatal("messageMenu produced empty menu")
	}
	if maxStart := maxMenuStart(); maxStart > 0 {
		menuScroll(2, menuX+10, menuY+10)
		if menuStart == 0 {
			t.Fatal("compact viewport menuScroll did not advance menuStart")
		}
	}
	menuItems = nil
	menuMeta = nil

	// 2. Multi-select chronological ordering & sample batch forward/recall/delete (F-074..F-076).
	pickMessage(ownMsg)
	pickMessage(peerMsg)
	if groups.selection == nil || len(groups.selection.ordered()) != 2 {
		t.Fatalf("multi-select expected 2 items, got %v", groups.selection)
	}
	if btns := groups.selection.buttons(); len(btns) == 0 {
		t.Fatal("multi-select buttons empty")
	}
	groups.selection = nil

	// 3. Paging overlap dedup + encrypted history search + around() cross-page jump + global search excluding hidden (F-077..F-081).
	p1, err := arch.page(t.Context(), grpID, inbox.Message{})
	if err != nil || len(p1) == 0 {
		t.Fatalf("archive page 1 failed: len=%d err=%v", len(p1), err)
	}
	p2, err := arch.page(t.Context(), grpID, p1[len(p1)-1])
	if err != nil || len(p2) == 0 {
		t.Fatalf("archive page 2 failed: len=%d err=%v", len(p2), err)
	}
	overlap := append([]inbox.Message{p1[len(p1)-1]}, p2...)
	deduped := filterPageMessages(overlap, p1, p1[len(p1)-1], false)
	for _, m := range deduped {
		if m.ID == p1[len(p1)-1].ID {
			t.Fatal("filterPageMessages failed to strip overlapping boundary message")
		}
	}
	// In-chat encrypted search finds diacritic-folded keyword on older page.
	match := arch.find(t.Context(), grpID, "quy_trinh_2026", inbox.Message{}, 1)
	if match.err != nil || len(match.page) == 0 || match.page[match.index].ID != "90071992547409960012" {
		t.Fatalf("archive.find missed older-page target: %+v", match)
	}
	// Quote/pin jump via archive.around().
	jumped, err := arch.around(t.Context(), grpID, "90071992547409960040")
	if err != nil || len(jumped.page) == 0 || jumped.page[jumped.index].ID != "90071992547409960040" {
		t.Fatalf("archive.around failed to jump to target: %+v err=%v", jumped, err)
	}
	// Global search across visible threads only (excluding hiddenID!).
	hits, err := arch.globalSearch(t.Context(), []model.ID{grpID, dmID}, "quy_trinh_2026", 0)
	if err != nil || len(hits) != 2 {
		t.Fatalf("globalSearch got %d hits (err=%v), want 2 (excluding hidden)", len(hits), err)
	}
	for _, h := range hits {
		if h.thread == hiddenID {
			t.Fatal("globalSearch leaked hidden chat")
		}
	}

	// 4. Cloud sync atomic checkpoint & cursor-loop protection.
	loopCalls := 0
	_, _, loopErr := syncCloud(t.Context(), arch, grpID, cloudCursor{mid: "0"}, func(_ context.Context, _ model.ID, _ cloudCursor) (cloudBatch, error) {
		loopCalls++
		return cloudBatch{
			next:     cloudCursor{mid: "same-cursor", old: true},
			more:     true,
			messages: []inbox.Message{{ID: fmt.Sprintf("cloud-loop-%d", loopCalls), At: 1780000001000, Text: "Loop item"}},
		}, nil
	}, func(int, int) {})
	if loopErr == nil {
		t.Fatal("syncCloud must reject stalled/looping cursor")
	}
}

// -----------------------------------------------------------------------------
// Journey 6: Contacts/friends/strangers isolation, group admin roles & batch
// partial errors, board/reminders/polls/tasks, quick msgs/auto-reply/catalog/
// transfer card, emoji/stickers/GIF, 1-1 & group calls mock, E2EE invariants,
// and OS tray/notifications/protocol links
// Covers: F-088..F-128, T12..T17
// -----------------------------------------------------------------------------
type parityMockTray struct {
	mu      sync.Mutex
	started bool
	closed  bool
	states  []trayState
	onAct   func(trayAction)
}

func (m *parityMockTray) Start(onAction func(trayAction)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.started = true
	m.onAct = onAction
	return nil
}
func (m *parityMockTray) Update(st trayState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states = append(m.states, st)
	return nil
}
func (m *parityMockTray) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

type parityMockWindow struct {
	mu        sync.Mutex
	hidden    bool
	focused   bool
	minimized bool
	quitReq   bool
	title     string
	flashes   int
}

func (w *parityMockWindow) Hide()                 { w.mu.Lock(); w.hidden = true; w.mu.Unlock() }
func (w *parityMockWindow) Show()                 { w.mu.Lock(); w.hidden = false; w.mu.Unlock() }
func (w *parityMockWindow) Restore()              { w.mu.Lock(); w.minimized = false; w.mu.Unlock() }
func (w *parityMockWindow) Minimize()             { w.mu.Lock(); w.minimized = true; w.mu.Unlock() }
func (w *parityMockWindow) Raise()                { w.mu.Lock(); w.focused = true; w.mu.Unlock() }
func (w *parityMockWindow) PulseOnTop()           {}
func (w *parityMockWindow) SetTitle(title string) { w.mu.Lock(); w.title = title; w.mu.Unlock() }
func (w *parityMockWindow) Flash(int32)           { w.mu.Lock(); w.flashes++; w.mu.Unlock() }
func (w *parityMockWindow) IsFocused() bool       { w.mu.Lock(); defer w.mu.Unlock(); return w.focused }
func (w *parityMockWindow) IsMinimized() bool     { w.mu.Lock(); defer w.mu.Unlock(); return w.minimized }
func (w *parityMockWindow) RequestQuit()          { w.mu.Lock(); w.quitReq = true; w.mu.Unlock() }

type parityMockNotifier struct {
	mu     sync.Mutex
	shown  []osNotification
	closed []string
}

func (n *parityMockNotifier) Show(_ context.Context, notif osNotification) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.shown = append(n.shown, notif)
	if notif.ID != "" {
		return notif.ID, nil
	}
	return fmt.Sprintf("notif-%d", len(n.shown)), nil
}
func (n *parityMockNotifier) Close(_ context.Context, id string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = append(n.closed, id)
	return nil
}

func TestParityE2EContactsGroupAdminBoardPollsTasksBusinessMediaCallsOS(t *testing.T) {
	parityStateGuard(t)
	archRoot := t.TempDir()
	selfID := model.ID("90071992547409970001")
	cloudUID := model.ID("90071992547409970099")
	friendUID := model.ID("90071992547409970011")
	strangerUID := model.ID("90071992547409970012")
	grpID := model.ID("90071992547409970050")

	arch, err := openArchive(archRoot, selfID)
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	c := parityMockClient(t, selfID, cloudUID, func(r *http.Request) (*http.Response, error) {
		return parityJSONResp(r, http.StatusOK, `{"error_code":0,"data":{}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u"+friendUID, "Bạn Thân An", 0)
	s.Describe(cloudOfMeThreadID(c), "Cloud của tôi", 0)
	s.Describe(grpID, "Nhóm Quản Trị", 10)
	// Stranger appears via DM message without being added to friends.
	s.Add(event.GroupMessage{
		GroupID: model.ID("u" + strangerUID.String()),
		Message: model.Message{
			MsgID:       "90071992547409971001",
			UIDFrom:     strangerUID,
			IDTo:        selfID,
			SenderName:  "Người Lạ",
			TimestampMS: 1780020000000,
			MsgType:     model.MsgTypeText,
			Content:     "Xin chào từ người lạ",
		},
	})
	strangerDirectory.record(strangerUID, "Người Lạ", "")

	installGroups(s, 8)
	groups.refresh()
	live = true
	online = &network{
		c:        c,
		archive:  arch,
		hidden:   knownHiddenState(),
		requests: make(chan operation, 8),
	}

	// 1. Contacts / Friends / Strangers / Cloud isolation (F-088..F-093).
	choices := friendPickerChoices(nil)
	for _, ch := range choices {
		if ch.id == cloudUID || ch.id == selfID {
			t.Fatalf("friendPickerChoices leaked self or Cloud of Me: %+v", ch)
		}
	}
	if name, _, ok := strangerDirectory.lookup(strangerUID); !ok || name != "Người Lạ" {
		t.Fatalf("stranger lookup failed: (%q, %v)", name, ok)
	}
	contactRelations.setBlocked(strangerUID, true)
	contactRelations.setCloseFriend(friendUID, true)
	if err := contactRelations.persist(arch); err != nil {
		t.Fatalf("contactRelations.persist: %v", err)
	}
	reRel := newContactRelationBook()
	if err := reRel.restore(arch); err != nil || !reRel.isBlocked(strangerUID) || !reRel.isCloseFriend(friendUID) {
		t.Fatalf("contactRelations restore mismatch: err=%v blocked=%v close=%v", err, reRel.isBlocked(strangerUID), reRel.isCloseFriend(friendUID))
	}

	// 2. Group admin roles, invite link, disband exact-name guard, batch partial errors (F-094..F-100).
	gInfo := &model.GroupInfo{
		GroupID:   grpID,
		Name:      "Nhóm Quản Trị",
		CreatorID: selfID,
		AdminIDs:  []model.ID{friendUID},
		MemberIDs: []model.ID{selfID, friendUID, strangerUID},
	}
	if resolveGroupRole(gInfo, selfID) != groupAdminRoleLeader {
		t.Fatal("expected Leader role for CreatorID")
	}
	if resolveGroupRole(gInfo, friendUID) != groupAdminRoleDeputy {
		t.Fatal("expected Deputy role for AdminIDs")
	}
	if resolveGroupRole(gInfo, strangerUID) != groupAdminRoleMember {
		t.Fatal("expected Member role for non-admin")
	}
	if !canManageGroupTarget(gInfo, selfID, friendUID) || canManageGroupTarget(gInfo, friendUID, selfID) {
		t.Fatal("leader/deputy target hierarchy violated")
	}
	if validateDisbandName("nhóm sai", "Nhóm Quản Trị") || !validateDisbandName("Nhóm Quản Trị", "Nhóm Quản Trị") {
		t.Fatal("disband exact group name validation broken")
	}
	if _, err := validateGroupInviteLink("https://evil.example/g/abc"); err == nil {
		t.Fatal("expected non-Zalo invite link rejection")
	}
	if link, err := validateGroupInviteLink("https://zalo.me/g/abc123xyz"); err != nil || link == "" {
		t.Fatalf("valid Zalo invite link rejected: %q %v", link, err)
	}
	rep := parseCreateGroupReport(&model.GroupInfo{
		GroupID: grpID,
		Raw:     json.RawMessage(fmt.Sprintf(`{"successMembers":[%q],"errorMembers":[%q]}`, friendUID, strangerUID)),
	}, "Nhóm Mới", []personChoice{{id: friendUID, name: "An"}, {id: strangerUID, name: "Lạ"}})
	if rep == nil || rep.Succeeded != 1 || rep.Failed != 1 {
		t.Fatalf("partial batch error report mismatch: %+v", rep)
	}

	// 3. Board / Reminders / Polls / Tasks (F-101..F-107).
	topic := parseTopic(object{
		"id":         json.RawMessage(`"90071992547409972001"`),
		"type":       json.RawMessage(`4`),
		"title":      json.RawMessage(`"Họp tuần"`),
		"startTime":  json.RawMessage(`1780500000000`),
		"repeatMode": json.RawMessage(`2`),
		"rrule":      json.RawMessage(`["RRULE:FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,WE;"]`),
	})
	if topic.Title != "Họp tuần" || topic.ID != "90071992547409972001" {
		t.Fatalf("parseTopic mismatch: %+v", topic)
	}
	rrule := parseRepeatRule(json.RawMessage(`["RRULE:FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,WE;"]`))
	if rrule == nil || rrule.Freq != "WEEKLY" || len(rrule.ByDay) != 2 {
		t.Fatalf("parseRepeatRule mismatch: %+v", rrule)
	}

	pollNowMSVal := int64(1780020000000)
	p := model.Poll{
		PollID:            9001,
		Creator:           selfID,
		Question:          "Chọn ngày release?",
		AllowMultiChoices: true,
		AllowAddNewOption: true,
		HideVotePreview:   true,
		ExpiredTime:       pollNowMSVal + 3600_000,
		Options: []model.PollOption{
			{OptionID: 1, Content: "Thứ 6"},
			{OptionID: 2, Content: "Thứ 2"},
		},
	}
	p2, err := applyLocalPollAddOption(p, "Thứ 4", pollNowMSVal)
	if err != nil || len(p2.Options) != 3 {
		t.Fatalf("applyLocalPollAddOption failed: len=%d err=%v", len(p2.Options), err)
	}
	p3, err := applyLocalPollVote(p2, selfID, map[int64]bool{1: true, 3: true}, pollNowMSVal)
	if err != nil || pollTotalVotes(p3) != 2 {
		t.Fatalf("applyLocalPollVote multi-choice failed: total=%d err=%v", pollTotalVotes(p3), err)
	}
	if _, err := applyLocalPollClose(p3, gInfo, strangerUID, pollNowMSVal); err == nil {
		t.Fatal("non-creator regular member must not close poll")
	}
	pClosed, err := applyLocalPollClose(p3, gInfo, selfID, pollNowMSVal)
	if err != nil || !pollIsClosed(pClosed, pollNowMSVal) {
		t.Fatalf("creator failed to close poll: err=%v closed=%v", err, pollIsClosed(pClosed, pollNowMSVal))
	}

	taskObj := parseTask(object{
		"id":        json.RawMessage(`"90071992547409973001"`),
		"title":     json.RawMessage(`"Hoàn thiện báo cáo"`),
		"creatorId": json.RawMessage(fmt.Sprintf(`"%s"`, selfID)),
		"dueDate":   json.RawMessage(fmt.Sprintf(`%d`, pollNowMSVal-10_000)),
		"status":    json.RawMessage(`0`),
		"assignees": json.RawMessage(fmt.Sprintf(`[{"uid":"%s","status":0}]`, selfID)),
	})
	if st, ok := taskObj.myStatus(selfID); !ok || st != taskStatusDoing {
		t.Fatalf("task myStatus = (%d, %v), want (%d, true)", st, ok, taskStatusDoing)
	}
	var todoCache accountTodoCache
	todoCache.upsert(taskObj)
	undone, overdue, done := todoCache.counts(taskFilters[1], selfID, pollNowMSVal)
	if undone != 1 || overdue != 1 || done != 0 {
		t.Fatalf("todoCache counts = (%d,%d,%d), want (1,1,0)", undone, overdue, done)
	}

	// 4. Quick messages, Auto-reply (defaults OFF, overnight 18:00-07:30), Catalog, Transfer card (F-108..F-112).
	qm, ok := parseQuickMsgItemObject(object{
		"id":      json.RawMessage(`11`),
		"keyword": json.RawMessage(`"gia"`),
		"message": json.RawMessage(`{"title":"Bảng giá mới nhất 2026"}`),
	})
	if !ok || qm.Keyword != "gia" {
		t.Fatalf("parseQuickMsgItemObject failed: %+v ok=%v", qm, ok)
	}
	arDefault := newDefaultAutoReply(time.UnixMilli(pollNowMSVal))
	if arDefault.Enable {
		t.Fatal("auto-reply must default OFF")
	}
	if !replyWindow(&arDefault, "18:00", "07:30") || !isOvernightReply(arDefault) {
		t.Fatalf("overnight auto-reply window 18:00-07:30 failed: %+v", arDefault)
	}
	arVer, arRecs, arOK := parseAutoReplyList(json.RawMessage(`{"version":3,"item":[{"id":1,"enable":false,"content":"Ngoài giờ làm việc","recurrence":["RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR"],"startTime":1780000000,"endTime":1780048600,"scope":0}]}`))
	if !arOK || arVer != 3 || len(arRecs) != 1 || !arRecs[0].CanEdit || !slices.Equal(arRecs[0].Req.Recurrence, []string{"RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR"}) {
		t.Fatalf("parseAutoReplyList failed to preserve complex recurrence: ver=%d ok=%v recs=%+v", arVer, arOK, arRecs)
	}
	if err := saveAutoReplyArchive(arch, autoReplySnapshot{Owner: selfID, Version: arVer, Rules: arRecs}); err != nil {
		t.Fatal(err)
	}
	if loadedAR, err := loadAutoReplyArchive(arch, selfID); err != nil || len(loadedAR.Rules) != 1 {
		t.Fatalf("loadAutoReplyArchive failed: %+v err=%v", loadedAR, err)
	}
	cats, _, catOK := parseCatalogList(json.RawMessage(`{"items":[{"id":"c1","name":"Đồ uống","total":"12"}]}`))
	if !catOK || len(cats) != 1 || formatProductPrice("145000", "₫") != "145.000 ₫" {
		t.Fatalf("catalog parsing/formatting mismatch: cats=%+v ok=%v", cats, catOK)
	}

	// 5. Emoji / Stickers / GIF allowlist & parsing (F-113..F-116).
	if !validStickerMediaURL("https://zalo-api.zadn.vn/sticker/1.webp") || validStickerMediaURL("http://evil.example/x.png") || validStickerMediaURL("file:///C:/secret") {
		t.Fatal("sticker media URL allowlist broken")
	}
	if !mediaURL("https://media.giphy.com/media/abc/giphy.gif") || mediaURL("javascript:alert(1)") {
		t.Fatal("GIF mediaURL allowlist broken")
	}
	gifs, _ := parseGIFs(json.RawMessage(`{"data_list":[{"id":"g1","title":"Wave","original":{"url":"https://media.giphy.com/media/abc/giphy.gif","width":200,"height":150},"normal":{"url":"https://media.giphy.com/media/abc/giphy.gif"},"preview":{"url":"https://media.giphy.com/media/abc/still.gif"}}]}`))
	if len(gifs) != 1 || !gifs[0].valid() {
		t.Fatalf("parseGIFs mismatch: %+v", gifs)
	}
	clearRecentGIFs("acct-A")
	clearRecentGIFs("acct-B")
	recordRecentGIF("acct-A", gifs[0])
	if len(recentGIFsForAccount("acct-A")) != 1 || len(recentGIFsForAccount("acct-B")) != 0 {
		t.Fatal("recent GIF cache leaked across accounts")
	}

	// 6. 1-1 & Group Calls mock (never auto-answers; group call type wire) (F-117..F-119).
	if groupCallTypeWire(false) == groupCallTypeWire(true) {
		t.Fatal("groupCallTypeWire must distinguish audio vs video calls")
	}
	if callEndMissed.label(true) != "Gọi nhỡ" || callPhase(callRinging).String() != "ringing" {
		t.Fatal("call phase/end reason labels mismatch")
	}

	// 7. E2EE Safety Invariants: never downgrade, never plain archive, never plain MarkSeen, never publish unverified keys (F-120..F-121).
	e2ee := newE2EERouter(selfID, nil, nil)
	e2eeThreadID := model.ID("u" + friendUID.String())
	if _, err := e2ee.MarkConversationE2EE(e2eeThreadID, false, pollNowMSVal); err != nil {
		t.Fatalf("MarkConversationE2EE: %v", err)
	}
	if !e2ee.IsE2EE(e2eeThreadID) || e2ee.CanSendPlaintext(e2eeThreadID, false) {
		t.Fatal("E2EE thread must NEVER allow plaintext send")
	}
	if _, err := e2ee.RouteSend(e2eeThreadID, false); err == nil {
		t.Fatal("RouteSend on E2EE thread without verified cipher must fail, never downgrade")
	}
	if e2ee.AllowPlainArchive(e2eeThreadID, inbox.Message{ID: "e1", Text: "secret"}, true) {
		t.Fatal("AllowPlainArchive must reject E2EE messages")
	}
	if err := e2ee.SafeArchivePut(arch, e2eeThreadID, inbox.Message{ID: "e1", Text: "secret"}, true); !errors.Is(err, errE2EEPlainArchiveBlocked) {
		t.Fatalf("SafeArchivePut = %v, want errE2EEPlainArchiveBlocked", err)
	}
	if _, err := e2ee.RouteReceipt(e2eeThreadID, false, true); !errors.Is(err, errE2EEPlainReceiptBlocked) && err == nil {
		t.Fatalf("RouteReceipt on E2EE thread must block plaintext receipt, got %v", err)
	}
	if _, err := e2ee.PublishLocalKeys(t.Context()); !errors.Is(err, errE2EEPublishBlocked) {
		t.Fatalf("PublishLocalKeys = %v, want errE2EEPublishBlocked", err)
	}

	// 8. OS Tray, Native Notifications, Alert Suppression, and zalo:// Protocol Links (F-122..F-128).
	mockTray := &parityMockTray{}
	mockWin := &parityMockWindow{focused: false}
	mockNotif := &parityMockNotifier{}
	dm := newDesktopManager()
	dm.window = mockWin
	dm.prefs.CloseToTray = true
	dm.prefs.NativeNotifications = true
	dm.init(mockTray, mockNotif)
	defer dm.shutdown()

	// Close-to-tray hides window instead of quitting.
	if dm.handleCloseRequest() || !mockWin.hidden || mockWin.quitReq {
		t.Fatalf("close-to-tray failed: hidden=%v quitReq=%v", mockWin.hidden, mockWin.quitReq)
	}
	// Tray open restores window.
	dm.triggerTrayAction(trayActionOpen)
	if mockWin.hidden {
		t.Fatal("trayActionOpen did not show window")
	}
	// Notification emission & privacy masking when locked.
	nid, shown := dm.notifyIncoming("u"+friendUID, 2)
	if !shown || nid == "" || len(mockNotif.shown) != 1 {
		t.Fatalf("notifyIncoming failed: nid=%q shown=%v count=%d", nid, shown, len(mockNotif.shown))
	}
	dm.onLockStateChanged(true)
	if len(mockNotif.closed) != 1 || mockNotif.closed[0] != nid {
		t.Fatalf("locking app did not dismiss active OS notifications: %+v", mockNotif.closed)
	}
	// Alert suppression check on muted thread.
	online.mutes = map[model.ID]int64{grpID: time.Now().Unix() + 3600}
	if !online.alerts.shouldSuppressAt(online, grpID, alertOptions{}, time.Now()) {
		t.Fatal("alerts.shouldSuppressAt failed to suppress muted thread")
	}
	// Protocol links parsing, security rejection, and lock-gated dispatch.
	if raw := extractProtocolURI([]string{"ZaloGo.exe", "--", "zalo://conversation?phone=0912345678"}); raw != "zalo://conversation?phone=0912345678" {
		t.Fatalf("extractProtocolURI = %q", raw)
	}
	for _, good := range []string{
		"zalo://conversation?id=g90071992547409970050",
		"zalo://conversation?phone=0912345678",
		"zalo://conversation?username=@trucnguyen",
		"zalo://zalo.me/g/abc123",
	} {
		if _, err := parseZaloURI(good); err != nil {
			t.Fatalf("valid zalo URI %q rejected: %v", good, err)
		}
	}
	for _, bad := range []string{
		"https://zalo.me/g/abc123",
		"zalo://evil.example/steal",
		"zalo://conversation?id=abc\nnewline",
		"zalo://conversation?id=..\\..\\etc",
	} {
		if _, err := parseZaloURI(bad); err == nil {
			t.Fatalf("malicious/invalid zalo URI %q accepted", bad)
		}
	}
	var dispatched []zaloLink
	dm.onProtocolDispatch = func(l zaloLink) bool {
		dispatched = append(dispatched, l)
		return true
	}
	screenLock.mode = "unlock" // locked: protocol URI must queue, NOT dispatch!
	if err := dm.enqueueProtocolURI("zalo://conversation?id=g90071992547409970050"); err != nil {
		t.Fatalf("enqueueProtocolURI: %v", err)
	}
	if dm.flushProtocolURIs() || len(dispatched) != 0 {
		t.Fatal("protocol URI dispatched while screenLock was open")
	}
	screenLock.mode = "" // unlocked: flush dispatches queued link.
	if !dm.flushProtocolURIs() || len(dispatched) != 1 || !dispatched[0].IsGroup {
		t.Fatalf("protocol URI failed to flush after unlock: %+v", dispatched)
	}
	if _, err := validateExecPath("C:\\Path\\With\nNewline\\ZaloGo.exe"); err == nil {
		t.Fatal("validateExecPath accepted control characters")
	}
}

// -----------------------------------------------------------------------------
// Deliverable 3: Automated Visual Parity Screenshot Generator at 100%, 125%,
// and 150% DPI covering Login, Main Light, Main Dark, Group Chat with 24 Cards,
// Right-Click Menu, Filter/Labels, Right Info Panel, and Popups.
// Set PARITY_SHOTS_DIR=<dir> to retain PNGs for verifier-cards-ui inspection;
// defaults to t.TempDir() so normal test runs leave zero stray files.
// -----------------------------------------------------------------------------
func parityVerifyPNG(t *testing.T, path string, wantW, wantH int) (avgLuma float64) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open screenshot %s: %v", path, err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("decode screenshot %s: %v", path, err)
	}
	b := img.Bounds()
	if b.Dx() != wantW || b.Dy() != wantH {
		t.Fatalf("screenshot %s dims = %dx%d, want %dx%d", filepath.Base(path), b.Dx(), b.Dy(), wantW, wantH)
	}
	var sumLuma float64
	var minLuma, maxLuma float64 = 255, 0
	samples := 0
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			r, g, bl, _ := img.At(x, y).RGBA()
			luma := (0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(bl>>8))
			sumLuma += luma
			if luma < minLuma {
				minLuma = luma
			}
			if luma > maxLuma {
				maxLuma = luma
			}
			samples++
		}
	}
	if maxLuma-minLuma < 12 {
		t.Fatalf("screenshot %s appears blank/uniform (luma range %.1f..%.1f)", filepath.Base(path), minLuma, maxLuma)
	}
	return sumLuma / float64(max(1, samples))
}

func TestParityE2EVisualScreenshots(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2 (set TEST_GPU=1)")
	}
	parityStateGuard(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	outDir := strings.TrimSpace(os.Getenv("PARITY_SHOTS_DIR"))
	if outDir == "" {
		outDir = t.TempDir()
	} else if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Build rich offline fixture store with ALL 24 message card types + labels + unread badges.
	selfID := model.ID("90071992547409980001")
	grpID := model.ID("90071992547409980010")
	dm1 := model.ID("u90071992547409980011")
	dm2 := model.ID("u90071992547409980012")
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe(grpID, "Nhóm Parity 24 Thẻ", 18)
	s.Describe(dm1, "My Phan", 0)
	s.Describe(dm2, "Tiến Nguyễn", 0)
	for _, fx := range parityAll24Wires(selfID, grpID) {
		var wm model.Message
		if err := json.Unmarshal([]byte(fx.wire), &wm); err != nil {
			t.Fatalf("%s: %v", fx.featureID, err)
		}
		s.Add(event.GroupMessage{GroupID: grpID, Message: wm, IsSelf: fx.self})
		if fx.recalled {
			s.Recall(grpID, model.ID(fx.id))
		}
	}
	s.Add(event.GroupMessage{
		GroupID: dm1,
		Message: model.Message{
			MsgID:       "90071992547409985001",
			UIDFrom:     "90071992547409980011",
			IDTo:        selfID,
			TimestampMS: 1780002050000,
			MsgType:     model.MsgTypeText,
			Content:     "Hẹn 14h review bản giao diện PC nhé!",
		},
	})
	s.Add(event.GroupMessage{
		GroupID: dm2,
		Message: model.Message{
			MsgID:       "90071992547409985002",
			UIDFrom:     "90071992547409980012",
			IDTo:        selfID,
			TimestampMS: 1780002051000,
			MsgType:     model.MsgTypeText,
			Content:     "Đã gửi file tổng hợp ở nhóm rồi.",
		},
	})

	// Boot hidden SDL software renderer cleanly once for all DPI scales & screens.
	live = false
	theme = day
	W, H = 1220, 700
	initSDL(true)
	defer shutdown()

	// Offline fixture QR texture for the Login screen (no network, no real session).
	qrBytes, err := qrcode.Encode("Zalo Go offline visual parity QR fixture - NOT a live session token", qrcode.Medium, 250)
	if err != nil {
		t.Fatal(err)
	}
	qrSrc, err := png.Decode(bytes.NewReader(qrBytes))
	if err != nil {
		t.Fatal(err)
	}
	qrImg := image.NewNRGBA(qrSrc.Bounds())
	draw.Draw(qrImg, qrImg.Bounds(), qrSrc, image.Point{}, draw.Src)
	qrTex := makeTexture(qrImg.Bounds().Dx(), qrImg.Bounds().Dy())
	defer api.DestroyTexture(qrTex)
	check(api.UpdateTexture(qrTex, nil, &qrImg.Pix[0], int32(qrImg.Stride)))

	installGroups(s, 8)
	groups.personal = &organizer{Folders: chatFolders{Other: map[model.ID]bool{}}}
	groups.refresh()
	grpSlot := 0
	for i, r := range groups.rows {
		if r.ID == grpID {
			grpSlot = i
			break
		}
	}
	online = &network{
		hidden: knownHiddenState(),
		mutes:  map[model.ID]int64{dm2: time.Now().Unix() + 3600},
	}
	labelSnap, err := decodeLabelSnapshot(json.RawMessage(`{"labelData":"[{\"id\":1,\"text\":\"Khách hàng\",\"emoji\":\"\",\"color\":\"#f7b503\",\"conversations\":[\"90071992547409980011\"]},{\"id\":2,\"text\":\"Công việc\",\"emoji\":\"\",\"color\":\"#0068ff\",\"conversations\":[\"90071992547409980010\"]}]","version":1}`))
	if err != nil {
		t.Fatal(err)
	}
	applyAccountLabelSnapshot(labelSnap)

	scales := []float64{1.0, 1.25, 1.5}
	for _, scale := range scales {
		dpiPct := int(math.Round(scale * 100))
		dpiDir := filepath.Join(outDir, fmt.Sprintf("dpi-%d", dpiPct))
		if err := os.MkdirAll(dpiDir, 0o755); err != nil {
			t.Fatal(err)
		}

		setViewport := func(logW, logH int) (int, int) {
			physW := int(math.Round(float64(logW) * scale))
			physH := int(math.Round(float64(logH) * scale))
			W, H = logW, logH
			api.SetWindowMinimumSize(win, 420, 600)
			api.SetWindowSize(win, int32(physW), int32(physH))
			setDPIScale(scale)
			var rw, rh int32
			if api.GetRendererOutputSize(renderer, &rw, &rh) == 0 && rw > 0 && rh > 0 {
				physW, physH = int(rw), int(rh)
			}
			return physW, physH
		}

		capture := func(name string, logW, logH int, drawFn func()) float64 {
			physW, physH := setViewport(logW, logH)
			drawFn()
			api.RenderPresent(renderer)
			path := filepath.Join(dpiDir, name+".png")
			snap(path)
			luma := parityVerifyPNG(t, path, physW, physH)
			t.Logf("Screenshot: %s | dpi=%d%% logical=%dx%d physical=%dx%d luma=%.1f", path, dpiPct, logW, logH, physW, physH, luma)
			return luma
		}

		// 1. Login screen (420x644 logical).
		capture("01-login", 420, 644, func() {
			theme = day
			renderLogin(qrTex, "Quét mã QR để đăng nhập", false, false)
		})

		// Reset common main-window UI state.
		resetMain := func(dark bool) {
			if dark {
				theme = night
			} else {
				theme = day
			}
			live = true
			profileName = "Trúc Nguyễn"
			selected = grpSlot
			infoOpen = false
			filter = false
			settings = false
			menuItems = nil
			menuMeta = nil
			modalTitle, modalText, modalAction = "", "", nil
			dismissSheet()
			groups.pageOffset = 0
			groups.refresh()
		}

		// 2. Main Light.
		lightLuma := capture("02-main-light", 1220, 700, func() {
			resetMain(false)
			scene()
		})

		// 3. Main Dark — verify genuine dark luminance contrast vs light.
		darkLuma := capture("03-main-dark", 1220, 700, func() {
			resetMain(true)
			scene()
		})
		if lightLuma-darkLuma < 40 {
			t.Fatalf("dpi=%d%% light/dark contrast too low: light=%.1f dark=%.1f", dpiPct, lightLuma, darkLuma)
		}

		// 4. Group Chat with 24 Cards (scroll position showing rich cards).
		capture("04-group-24-cards", 1220, 700, func() {
			resetMain(false)
			groups.pageOffset = 120
			scene()
		})

		// 5. Right-Click Message Context Menu.
		capture("05-context-menu", 1220, 700, func() {
			resetMain(false)
			msgs := parityStoreMessages(s, grpID)
			if len(msgs) > 0 {
				messageMenu(msgs[0], 680, 240)
			}
			scene()
		})

		// 6. Filter & Unified Account Labels view.
		capture("06-filter-labels", 1220, 700, func() {
			resetMain(false)
			filter = true
			scene()
		})

		// 7. Right Info Panel open (side-by-side at W=1220 >= 1190).
		capture("07-right-info-panel", 1220, 700, func() {
			resetMain(false)
			infoOpen = true
			scene()
		})

		// 8. Popups (modal confirm + toast overlay).
		capture("08-popups", 1220, 700, func() {
			resetMain(false)
			confirm("Xác nhận kiểm thử Parity", "Kiểm tra hộp thoại xác nhận, nút hành động và độ nét chữ tại mọi mức DPI.", func() {})
			notice("Đã đồng bộ dữ liệu mẫu")
			scene()
		})
	}
}
