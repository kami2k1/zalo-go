package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

func TestSessionFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, e := clientConfig(true)
	if e != nil {
		t.Fatal(e)
	}
	if cfg.SessionFile != filepath.Join(dir, "ZaloGo", "cookies.json") {
		t.Fatal("wrong private session path")
	}
	cfgDemo, e := clientConfig(false)
	if e != nil || cfgDemo.SessionFile != "" {
		t.Fatal("offline account accessed real storage")
	}
	plain, _ := json.Marshal(zalo.SessionSnapshot{Version: 1, ComputerName: "test-machine", IMEI: "fake-device-only"})
	data := plain
	if cfg.SessionCodec != nil {
		data, e = cfg.SessionCodec.Seal(plain)
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(data, []byte("fake-device-only")) || !json.Valid(data) {
			t.Fatal("unencrypted data or malformed document")
		}
		restored, e := cfg.SessionCodec.Open(data)
		if e != nil || !bytes.Equal(plain, restored) {
			t.Fatal("failed session round trip")
		}
		clear(restored)
		if _, e := cfg.SessionCodec.Open(plain); e == nil {
			t.Fatal("unsafe fallback")
		}
	} else if runtime.GOOS == "windows" {
		t.Fatal("missing protection")
	}
	if e := os.MkdirAll(filepath.Dir(cfg.SessionFile), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(cfg.SessionFile, data, 0600); e != nil {
		t.Fatal(e)
	}
	c, e := zalo.NewClient(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if !strings.HasPrefix(c.Session().IMEI, "fake-device-") {
		t.Fatal("core did not restore session")
	}
}

func tinyQRPNG(t *testing.T, shade uint8) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			im.SetNRGBA(x, y, color.NRGBA{shade, shade, shade, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type mockQRDriver struct {
	saved bool
	mu    sync.Mutex
	calls []bool
	fn    func(ctx context.Context, attempt int, opts zalo.LoginQROptions) error
}

func (m *mockQRDriver) HasSavedSession() bool { return m.saved }

func (m *mockQRDriver) LoginQR(ctx context.Context, opts zalo.LoginQROptions) error {
	m.mu.Lock()
	attempt := len(m.calls)
	m.calls = append(m.calls, opts.Force)
	m.mu.Unlock()
	return m.fn(ctx, attempt, opts)
}

func waitQRPhase(t *testing.T, ch <-chan qrUpdate, want qrPhase) qrUpdate {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case u := <-ch:
			if u.Phase == want {
				return u
			}
		case <-deadline:
			t.Fatalf("timed out waiting for QR phase %q", want)
		}
	}
}

func TestQRStateMachineExpiryAutoRefreshAndScanned(t *testing.T) {
	png1 := tinyQRPNG(t, 10)
	png2 := tinyQRPNG(t, 200)
	var ctrl *qrLoginController

	driver := &mockQRDriver{
		fn: func(ctx context.Context, attempt int, opts zalo.LoginQROptions) error {
			opts.OnState(zalo.QRStateRequesting)
			if attempt == 0 {
				opts.OnQRImage(png1)
				opts.OnState(zalo.QRStateWaitingScan)
				return &zalo.APIError{ServiceCode: 11133, ErrorCode: zalo.CodeQRExpired, Message: "qr timeout"}
			}
			opts.OnQRImage(png2)
			opts.OnState(zalo.QRStateWaitingScan)
			opts.OnState(zalo.QRStateWaitingConfirm)
			if ctrl != nil {
				ctrl.NotifyScanned(qrScannedProfile{DisplayName: "Nguyễn Văn A", AvatarURL: "https://ava.zadn.vn/a.jpg"})
			}
			opts.OnState(zalo.QRStateAuthenticated)
			return nil
		},
	}

	ctrl = newQRLoginController(t.Context(), driver, qrControllerConfig{AutoRefreshDelay: 5 * time.Millisecond})
	defer ctrl.Close()

	var seenPhases []qrPhase
	var readyPNGs [][]byte
	var scannedProfile qrScannedProfile
	deadline := time.After(3 * time.Second)
	for {
		select {
		case u := <-ctrl.Updates():
			seenPhases = append(seenPhases, u.Phase)
			if len(u.PNG) > 0 {
				readyPNGs = append(readyPNGs, u.PNG)
			}
			if u.Phase == qrPhaseScanned && u.Scanned.DisplayName != "" {
				scannedProfile = u.Scanned
			}
			if u.Phase == qrPhaseConfirmed {
				goto verify
			}
		case <-deadline:
			t.Fatalf("QR state machine stalled; phases=%v", seenPhases)
		}
	}
verify:
	if len(readyPNGs) != 2 || bytes.Equal(readyPNGs[0], readyPNGs[1]) {
		t.Fatalf("expected 2 distinct QR PNG generations, got %d", len(readyPNGs))
	}
	if ctrl.Generation() != 2 {
		t.Fatalf("generation = %d, want 2", ctrl.Generation())
	}
	if scannedProfile.DisplayName != "Nguyễn Văn A" || scannedProfile.AvatarURL != "https://ava.zadn.vn/a.jpg" {
		t.Fatalf("scanned profile lost: %+v", scannedProfile)
	}
	hasExpired := false
	for _, p := range seenPhases {
		if p == qrPhaseExpired {
			hasExpired = true
		}
	}
	if !hasExpired {
		t.Fatalf("missing qrPhaseExpired transition: %v", seenPhases)
	}
}

func TestQRManualRefreshNetworkErrorRejectedAndCancel(t *testing.T) {
	png1 := tinyQRPNG(t, 20)
	png2 := tinyQRPNG(t, 140)
	attempt0Waiting := make(chan struct{})

	driver := &mockQRDriver{
		fn: func(ctx context.Context, attempt int, opts zalo.LoginQROptions) error {
			switch attempt {
			case 0:
				opts.OnQRImage(png1)
				opts.OnState(zalo.QRStateWaitingScan)
				close(attempt0Waiting)
				<-ctx.Done()
				return ctx.Err()
			case 1:
				return &zalo.APIError{ServiceCode: 11133, ErrorCode: zalo.CodeQRUserRejected, Message: "user rejected"}
			case 2:
				return io.ErrUnexpectedEOF
			default:
				opts.OnQRImage(png2)
				opts.OnState(zalo.QRStateWaitingScan)
				opts.OnState(zalo.QRStateAuthenticated)
				return nil
			}
		},
	}

	ctrl := newQRLoginController(t.Context(), driver, qrControllerConfig{AutoRefreshDelay: 5 * time.Millisecond})
	defer ctrl.Close()

	<-attempt0Waiting
	ctrl.Refresh()

	errRejected := waitQRPhase(t, ctrl.Updates(), qrPhaseError)
	if errRejected.Failure.Kind != authErrQRRejected {
		t.Fatalf("expected authErrQRRejected, got %+v", errRejected.Failure)
	}
	ctrl.Retry()

	errNet := waitQRPhase(t, ctrl.Updates(), qrPhaseError)
	if errNet.Failure.Kind != authErrNetwork {
		t.Fatalf("expected authErrNetwork, got %+v", errNet.Failure)
	}
	ctrl.Retry()

	confirmed := waitQRPhase(t, ctrl.Updates(), qrPhaseConfirmed)
	if confirmed.Generation != 2 {
		t.Fatalf("expected generation 2 after manual refresh + retries, got %d", confirmed.Generation)
	}

	// Verify cancellation exits promptly with zero goroutine leaks.
	ctx, cancel := context.WithCancel(t.Context())
	cancelDriver := &mockQRDriver{
		fn: func(c context.Context, _ int, opts zalo.LoginQROptions) error {
			opts.OnQRImage(png1)
			<-c.Done()
			return c.Err()
		},
	}
	ctrl2 := newQRLoginController(ctx, cancelDriver, qrControllerConfig{AutoRefreshDelay: 5 * time.Millisecond})
	waitQRPhase(t, ctrl2.Updates(), qrPhaseReady)
	cancel()
	done := make(chan struct{})
	go func() {
		ctrl2.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled QR login controller leaked goroutine")
	}
}

func TestSessionRestoreAndExpiredTransitionBackToQR(t *testing.T) {
	// 1. Valid saved session restores directly without generating a QR.
	validDriver := &mockQRDriver{
		saved: true,
		fn: func(_ context.Context, _ int, opts zalo.LoginQROptions) error {
			if opts.Force {
				t.Error("valid restore unexpectedly forced fresh QR")
			}
			opts.OnState(zalo.QRStateAuthenticated)
			return nil
		},
	}
	ctrlValid := newQRLoginController(t.Context(), validDriver, qrControllerConfig{AutoRefreshDelay: 5 * time.Millisecond})
	defer ctrlValid.Close()
	waitQRPhase(t, ctrlValid.Updates(), qrPhaseRestoring)
	u := waitQRPhase(t, ctrlValid.Updates(), qrPhaseConfirmed)
	if u.Generation != 0 {
		t.Fatalf("valid saved session should not generate QR, gen=%d", u.Generation)
	}

	// 2. Expired/revoked saved session transitions to session_expired with clear reason and then fresh QR (never fake live mode).
	pngFresh := tinyQRPNG(t, 88)
	expiredDriver := &mockQRDriver{
		saved: true,
		fn: func(_ context.Context, attempt int, opts zalo.LoginQROptions) error {
			if attempt == 0 {
				if opts.Force {
					t.Error("first attempt should try saved session before forcing QR")
				}
				return &zalo.APIError{ServiceCode: 11134, ErrorCode: 600, Message: "zpw_sek not found or invalid"}
			}
			if !opts.Force {
				t.Error("fallback after expired session must set Force=true")
			}
			opts.OnQRImage(pngFresh)
			opts.OnState(zalo.QRStateWaitingScan)
			opts.OnState(zalo.QRStateAuthenticated)
			return nil
		},
	}
	ctrlExp := newQRLoginController(t.Context(), expiredDriver, qrControllerConfig{AutoRefreshDelay: 5 * time.Millisecond})
	defer ctrlExp.Close()
	exp := waitQRPhase(t, ctrlExp.Updates(), qrPhaseSessionExpired)
	if !exp.Failure.RequiresRelogin || exp.Detail == "" {
		t.Fatalf("expired session missing relogin flag or reason: %+v", exp)
	}
	ready := waitQRPhase(t, ctrlExp.Updates(), qrPhaseReady)
	if len(ready.PNG) == 0 {
		t.Fatal("missing replacement QR after session expiry")
	}
	waitQRPhase(t, ctrlExp.Updates(), qrPhaseConfirmed)
}

type mockListenerRunner struct {
	started atomic.Int32
	block   chan struct{}
	err     error
}

func (r *mockListenerRunner) Listen(ctx context.Context) error {
	r.started.Add(1)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.block:
		return r.err
	}
}

func TestSessionSingleListenerGuaranteeAndRevocationCallback(t *testing.T) {
	l := &sessionListener{}
	r1 := &mockListenerRunner{block: make(chan struct{})}
	if err := l.Start(t.Context(), r1, nil); err != nil {
		t.Fatal(err)
	}
	if !l.Active() || l.StartCount() != 1 {
		t.Fatal("listener did not become active")
	}
	// Starting a second listener on the same session must be rejected.
	r2 := &mockListenerRunner{block: make(chan struct{})}
	if err := l.Start(t.Context(), r2, nil); !errors.Is(err, errListenerAlreadyActive) {
		t.Fatalf("expected errListenerAlreadyActive, got %v", err)
	}
	if r2.started.Load() != 0 || l.StartCount() != 1 {
		t.Fatal("duplicate listener started")
	}
	l.Stop()
	if l.Active() {
		t.Fatal("listener still active after Stop")
	}
	// Replacement listener allowed only after prior one fully stopped.
	if err := l.Start(t.Context(), r2, nil); err != nil {
		t.Fatal(err)
	}
	l.Stop()
	if l.StartCount() != 2 {
		t.Fatalf("StartCount = %d, want 2", l.StartCount())
	}

	// 1. Unauthenticated client triggers immediate session_expired callback via startClientListener.
	unauthClient, err := zalo.NewClient(zalo.Config{HandlerWorkers: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer unauthClient.Close()
	unauthCh := make(chan authFailure, 1)
	_, unauthCleanup, err := startClientListener(t.Context(), unauthClient, func(f authFailure) {
		select {
		case unauthCh <- f:
		default:
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-unauthCh:
		if !f.RequiresRelogin || f.Kind != authErrSessionExpired {
			t.Fatalf("unexpected unauthenticated classification: %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("unauthenticated client did not trigger relogin callback")
	}
	unauthCleanup()

	// 2. Active listener + Dispatcher.OnError detects code 3000 revocation cleanly.
	d := zalo.NewDispatcher(1)
	defer func() { d.Close(); d.Wait() }()
	blockingRunner := &mockListenerRunner{block: make(chan struct{})}
	revokedCh := make(chan authFailure, 1)
	_, cleanup, err := startListenerWithHandle(t.Context(), blockingRunner, d, func(f authFailure) {
		select {
		case revokedCh <- f:
		default:
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := d.Dispatch(t.Context(), &zalo.APIError{ErrorCode: 3000, Message: "maximum WebSocket connections"}); err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-revokedCh:
		if !f.RequiresRelogin || f.ErrorCode != 3000 {
			t.Fatalf("unexpected revocation classification: %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not detect session revocation via Dispatcher.OnError")
	}
}

func TestSessionCorruptFileAndInvalidSnapshotProtection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cookies.json")
	codec := sessionProtection()

	// Missing file -> sessionFileMissing.
	if _, st, err := inspectSessionFile(path, codec); err != nil || st != sessionFileMissing {
		t.Fatalf("missing file state=%v err=%v", st, err)
	}

	// Corrupt bytes on disk must be detected and NEVER overwritten.
	corrupt := []byte("{broken-json-never-overwrite")
	if err := os.WriteFile(path, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	if _, st, err := inspectSessionFile(path, codec); err == nil || st != sessionFileCorrupt {
		t.Fatalf("corrupt file not detected: state=%v err=%v", st, err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(after, corrupt) {
		t.Fatal("corrupt session file was modified")
	}

	// Unsupported version must be rejected cleanly.
	badVer, _ := json.Marshal(zalo.SessionSnapshot{Version: 99, IMEI: "x"})
	if codec != nil {
		badVer, _ = codec.Seal(badVer)
	}
	if err := os.WriteFile(path, badVer, 0600); err != nil {
		t.Fatal(err)
	}
	if _, st, err := inspectSessionFile(path, codec); !errors.Is(err, zalo.ErrUnsupportedSessionVersion) || st != sessionFileCorrupt {
		t.Fatalf("unsupported version not rejected: state=%v err=%v", st, err)
	}

	// Invalid snapshots rejected before LoginSession so existing valid session on disk stays untouched.
	validKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	goodSnap := zalo.SessionSnapshot{
		Version:      1,
		SelfID:       "90071992547409931111",
		DecryptKey:   validKey,
		IMEI:         "valid-imei",
		ComputerName: "Zalo Go",
	}
	goodBytes, _ := json.Marshal(goodSnap)
	if codec != nil {
		goodBytes, _ = codec.Seal(goodBytes)
	}
	if err := os.WriteFile(path, goodBytes, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{SessionFile: path, SessionCodec: codec})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	ctrl := newSessionController(c)
	if err := ctrl.RestoreSnapshot(t.Context(), zalo.SessionSnapshot{Version: 1, DecryptKey: "not-base64"}); err == nil {
		t.Fatal("accepted corrupt snapshot")
	}
	stillGood, _ := os.ReadFile(path)
	if !bytes.Equal(stillGood, goodBytes) {
		t.Fatal("valid session file was overwritten by invalid RestoreSnapshot")
	}
}

func makeMockAuthClient(t *testing.T, handler func(r *http.Request) (*http.Response, error)) (*zalo.Client, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "cookies.json")
	validKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	snapJSON := `{"version":1,"self_id":"90071992547409931111","decrypt_key":"` + validKey + `","imei":"imei-current-pc","computer_name":"My-PC","cookies":[{"name":"zpw_sek","value":"mock-sek","domain":".zaloapp.com","path":"/"}],"service_domains":{"aext":"https://auth.mock.invalid","auth":"https://auth.mock.invalid"}}`
	if err := os.WriteFile(path, []byte(snapJSON), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		AuthDomain:  "https://auth.mock.invalid",
		HTTPClient:  &http.Client{Transport: fakeTransport(handler)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, path
}

func jsonResp(r *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Request:    r,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSessionSignOutCloseVsLogoutVsForgetLocal(t *testing.T) {
	var paths []string
	var mu sync.Mutex
	handler := func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		return jsonResp(r, `{"error_code":0,"data":{"ok":true}}`), nil
	}

	// 1. Close window keeps BOTH session file and archive files.
	c1, sess1 := makeMockAuthClient(t, handler)
	defer c1.Close()
	archRoot := t.TempDir()
	a1, err := openArchive(archRoot, "acc-1")
	if err != nil {
		t.Fatal(err)
	}
	dir1 := a1.dir
	_ = a1.close()
	resClose := performSignOut(t.Context(), c1, signOutCloseWindow, signOutOptions{SessionPath: sess1, ArchiveDir: dir1})
	if resClose.ServerLoggedOut || resClose.LocalSessionGone || resClose.LocalArchiveGone {
		t.Fatalf("close window modified session/archive: %+v", resClose)
	}
	if _, err := os.Stat(sess1); err != nil {
		t.Fatal("close window deleted session file")
	}
	if _, err := os.Stat(filepath.Join(dir1, "history.db")); err != nil {
		t.Fatal("close window deleted archive")
	}

	// 2. Logout revokes server session and removes cookies.json, keeping per-account encrypted archive.
	resLogout := performSignOut(t.Context(), c1, signOutLogoutOnly, signOutOptions{SessionPath: sess1, ArchiveDir: dir1})
	if !resLogout.ServerLoggedOut || !resLogout.LocalSessionGone || resLogout.LocalArchiveGone || resLogout.Err != nil {
		t.Fatalf("logout result wrong: %+v", resLogout)
	}
	if _, err := os.Stat(sess1); !os.IsNotExist(err) {
		t.Fatal("logout did not remove session file")
	}
	if _, err := os.Stat(filepath.Join(dir1, "history.db")); err != nil {
		t.Fatal("logout unexpectedly deleted encrypted archive")
	}

	// 3. Forget local data revokes server session, calls CompleteRemoveData when sk given,
	// wipes session + account 1 archive, leaving sibling account 2 archive intact.
	c2, sess2 := makeMockAuthClient(t, handler)
	defer c2.Close()
	a2, err := openArchive(archRoot, "acc-2")
	if err != nil {
		t.Fatal(err)
	}
	dir2 := a2.dir
	_ = a2.close()
	resForget := performSignOut(t.Context(), c2, signOutForgetLocal, signOutOptions{
		SessionPath:      sess2,
		ArchiveDir:       dir1,
		RemoveDataSecret: "sk-token-test",
	})
	if !resForget.ServerLoggedOut || !resForget.RemovedDataCalled || !resForget.LocalSessionGone || !resForget.LocalArchiveGone || resForget.Err != nil {
		t.Fatalf("forget local result wrong: %+v", resForget)
	}
	if _, err := os.Stat(filepath.Join(dir1, "history.db")); !os.IsNotExist(err) {
		t.Fatal("forget local left history.db behind")
	}
	if _, err := os.Stat(filepath.Join(dir2, "history.db")); err != nil {
		t.Fatal("forget local touched sibling account archive")
	}

	// 4. LogoutV1 fallback when v2 /api/v2/login/logOut returns an error.
	c3, sess3 := makeMockAuthClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/v2/login/logOut" {
			return jsonResp(r, `{"error_code":404,"error_message":"not found"}`), nil
		}
		return jsonResp(r, `{"error_code":0,"data":{"ok":true}}`), nil
	})
	defer c3.Close()
	resFallback := performSignOut(t.Context(), c3, signOutLogoutOnly, signOutOptions{SessionPath: sess3})
	if !resFallback.ServerLoggedOut || !resFallback.UsedLegacyLogout || !resFallback.LocalSessionGone || resFallback.Err != nil {
		t.Fatalf("LogoutV1 fallback failed: %+v", resFallback)
	}
}

func TestLoginAuthErrorClassificationAndT02APIWrappers(t *testing.T) {
	// Exercise APIError.Error(), APIError.Unwrap(), and error classifier across all T02 error classes.
	errCases := []struct {
		err     error
		kind    authErrorKind
		relogin bool
	}{
		{&zalo.APIError{ServiceCode: 11133, ErrorCode: zalo.CodeQRExpired, Message: "expired"}, authErrQRExpired, false},
		{&zalo.APIError{ServiceCode: 11133, ErrorCode: zalo.CodeQRUserRejected, Message: "rejected"}, authErrQRRejected, false},
		{&zalo.APIError{ServiceCode: 11133, ErrorCode: zalo.CodeRelinkFail, Message: "relink"}, authErrQRRelinkFailed, false},
		{&zalo.APIError{ServiceCode: 11134, ErrorCode: 600, Message: "zpw_sek not found"}, authErrSessionExpired, true},
		{&zalo.APIError{ErrorCode: 3000, Message: "maximum WebSocket connections"}, authErrSessionExpired, true},
		{&zalo.APIError{ServiceCode: 11134, ErrorCode: zalo.CodeRateLimitExceeded, Message: "slow down"}, authErrRateLimited, false},
		{&zalo.APIError{ServiceCode: 11176, ErrorCode: zalo.CodeInvalidEncryptProto, Message: "bad proto"}, authErrEncryption, true},
		{&zalo.APIError{ServiceCode: 11200, ErrorCode: zalo.CodeGroupLocked, Message: "locked"}, authErrPermission, false},
		{context.Canceled, authErrCancelled, false},
		{context.DeadlineExceeded, authErrNetwork, false},
	}
	for _, tc := range errCases {
		got := classifyAuthError(tc.err)
		if got.Kind != tc.kind || got.RequiresRelogin != tc.relogin || got.UserMessage == "" {
			t.Fatalf("classify(%v) = %+v, want kind=%s relogin=%v", tc.err, got, tc.kind, tc.relogin)
		}
		var apiErr *zalo.APIError
		if errors.As(tc.err, &apiErr) && got.Detail != apiErr.Error() {
			t.Fatalf("APIError.Error() not preserved: %q vs %q", got.Detail, apiErr.Error())
		}
	}

	// Exercise every T02 AuthService wrapper against mock HTTP transport.
	hit := map[string]int{}
	c, _ := makeMockAuthClient(t, func(r *http.Request) (*http.Response, error) {
		hit[r.URL.Path]++
		switch r.URL.Path {
		case "/api/devices/linked":
			return jsonResp(r, `{"error_code":0,"data":{"devices":[{"deviceName":"My-PC","platform":"Windows","loginTime":1780000000,"sessionInfo":"imei-current-pc"},{"deviceName":"Phone","platform":"iOS","loginTime":1779000000,"sessionInfo":"other-device"}]}}`), nil
		case "/api/login/getServerInfo":
			return jsonResp(r, `{"error_code":0,"data":{"zpw_ver":694,"zpw_type":30,"zpw_ws":["wss://mock.invalid/ws"]}}`), nil
		case "/api/login/getLoginInfo":
			return jsonResp(r, `{"error_code":0,"data":{"uid":"90071992547409931111","zpw_enk":"MDEyMzQ1Njc4OWFiY2RlZg==","config":{"zpw_ws":["wss://mock.invalid/ws"]}}}`), nil
		case "/api/update/checkHasPassword":
			return jsonResp(r, `{"error_code":0,"data":{"has_password":1}}`), nil
		default:
			return jsonResp(r, `{"error_code":0,"data":{"ok":true}}`), nil
		}
	})
	defer c.Close()

	ctrl := newSessionController(c)
	devs, f := ctrl.ActiveDevices(t.Context())
	if f.Kind != authErrNone || len(devs) != 2 || !devs[0].IsCurrent || devs[1].IsCurrent {
		t.Fatalf("ActiveDevices wrong: %+v %+v", devs, f)
	}
	if _, f := ctrl.ServerInfo(t.Context()); f.Kind != authErrNone {
		t.Fatalf("ServerInfo failed: %+v", f)
	}
	if _, f := ctrl.LoginInfo(t.Context()); f.Kind != authErrNone {
		t.Fatalf("LoginInfo failed: %+v", f)
	}
	if f := ctrl.Refresh(t.Context()); f.Kind != authErrNone {
		t.Fatalf("Refresh failed: %+v", f)
	}
	if _, f := ctrl.HasNewMessages(t.Context(), "vk-1"); f.Kind != authErrNone {
		t.Fatalf("HasNewMessages failed: %+v", f)
	}
	if hasPwd, f := ctrl.HasPassword(t.Context()); f.Kind != authErrNone || !hasPwd {
		t.Fatalf("HasPassword failed: %v %+v", hasPwd, f)
	}
	if f := ctrl.UpdatePassword(t.Context(), "", "new"); f.Kind == authErrNone {
		t.Fatal("empty current password should fail validation")
	}
	if f := ctrl.UpdatePassword(t.Context(), "old", "new"); f.Kind != authErrNone {
		t.Fatalf("UpdatePassword failed: %+v", f)
	}
	if _, f := ctrl.Update2FA(t.Context(), map[string]any{"enable": 1}); f.Kind != authErrNone {
		t.Fatalf("Update2FA failed: %+v", f)
	}
	if _, f := ctrl.GetCaptcha(t.Context()); f.Kind != authErrNone {
		t.Fatalf("GetCaptcha failed: %+v", f)
	}
	if _, f := ctrl.LoginPassword(t.Context(), zalo.LoginPasswordReq{PhoneNumber: "0900000001", Password: "pw"}); f.Kind != authErrNone {
		t.Fatalf("LoginPassword failed: %+v", f)
	}
	if _, f := ctrl.LoginEnterprise(t.Context(), zalo.LoginEnterpriseReq{Email: "user@example.invalid", Password: "pw"}); f.Kind != authErrNone {
		t.Fatalf("LoginEnterprise failed: %+v", f)
	}
	if _, f := ctrl.RequestLoginPopup(t.Context(), "0900000001", "VN"); f.Kind != authErrNone {
		t.Fatalf("RequestLoginPopup failed: %+v", f)
	}
	if _, f := ctrl.VerifyPhone(t.Context(), zalo.VerifyPhoneReq{PhoneNumber: "0900000001", ISOCode: "VN"}); f.Kind != authErrNone {
		t.Fatalf("VerifyPhone failed: %+v", f)
	}
	for _, ch := range []otpChannel{otpChannelSMS, otpChannelVoice, otpChannelZalo} {
		if _, f := ctrl.RequestActiveCode(t.Context(), ch, zalo.ActiveCodeReq{PhoneNumber: "0900000001", ISOCode: "VN"}); f.Kind != authErrNone {
			t.Fatalf("RequestActiveCode(%s) failed: %+v", ch, f)
		}
	}
	if _, f := ctrl.ValidateActiveCode(t.Context(), zalo.ValidateActiveCodeReq{PhoneNumber: "0900000001", ISOCode: "VN", OTPCode: "123456"}); f.Kind != authErrNone {
		t.Fatalf("ValidateActiveCode failed: %+v", f)
	}
	if _, f := ctrl.SignUpWithPassword(t.Context(), zalo.SignUpPasswordReq{PhoneNumber: "0900000001", ISOCode: "VN", Password: "pw", SignUpToken: "tok"}); f.Kind != authErrNone {
		t.Fatalf("SignUpWithPassword failed: %+v", f)
	}
	if hit["/api/devices/linked"] != 1 || hit["/api/register/getActiveCodeBySms"] != 1 || hit["/api/register/getActiveCodeByVoice"] != 1 || hit["/api/login/getActiveCodeByZalo"] != 1 {
		t.Fatalf("unexpected route hit map: %+v", hit)
	}

	// Verify runManualAuthAction dispatch & signOut mode state transitions.
	if _, f := runManualAuthAction(t.Context(), c, manualAuthRequest{Kind: "captcha"}); f.Kind != authErrNone {
		t.Fatalf("runManualAuthAction(captcha) failed: %+v", f)
	}
	if _, f := runManualAuthAction(t.Context(), c, manualAuthRequest{Kind: "unknown"}); f.Kind == authErrNone {
		t.Fatal("unknown manual auth action should fail")
	}
	oldExit := exitRequested
	defer func() { exitRequested = oldExit; requestedSignOutMode.Store(int32(signOutCloseWindow)) }()
	exitRequested = false
	requestSessionLogout()
	if !exitRequested || consumeSignOutMode(exitRequested) != signOutLogoutOnly {
		t.Fatal("requestSessionLogout did not record signOutLogoutOnly")
	}
	exitRequested = false
	requestForgetLocalData()
	if !exitRequested || consumeSignOutMode(exitRequested) != signOutForgetLocal {
		t.Fatal("requestForgetLocalData did not record signOutForgetLocal")
	}
	if consumeSignOutMode(false) != signOutCloseWindow {
		t.Fatal("default consumeSignOutMode should be signOutCloseWindow")
	}
}

func TestSessionDispatcherT02LifecycleAndEventHooks(t *testing.T) {
	d := zalo.NewDispatcher(2)
	var count atomic.Int32
	inc := func() { count.Add(1) }

	unsubs := []func(){
		d.OnConnected(func(context.Context, event.Connected) { inc() }),
		d.OnDisconnected(func(context.Context, event.Disconnected) { inc() }),
		d.OnError(func(context.Context, error) { inc() }),
		d.OnDelivered(func(context.Context, event.Delivered) { inc() }),
		d.OnSeen(func(context.Context, event.Seen) { inc() }),
		d.OnClearUnread(func(context.Context, event.ClearUnread) { inc() }),
		d.OnBoardUpdate(func(context.Context, event.BoardUpdate) { inc() }),
		d.OnCallSignal(func(context.Context, event.CallSignal) { inc() }),
		d.OnCloudUpdate(func(context.Context, event.CloudUpdate) { inc() }),
		d.OnE2EESignal(func(context.Context, event.E2EESignal) { inc() }),
		d.OnRawFrame(func(context.Context, event.RawFrame) { inc() }),
		d.On(func(context.Context, event.Message) { inc() }),
	}
	events := []any{
		event.Connected{Endpoint: "wss://mock.invalid"},
		event.Disconnected{Code: 1006, WillRetry: true},
		errors.New("mock err"),
		event.Delivered{MsgID: "1", ConvID: "2"},
		event.Seen{MsgID: "1", ConvID: "2"},
		event.ClearUnread{ConvID: "2"},
		event.BoardUpdate{GroupID: "2"},
		event.CallSignal{CallID: 9},
		event.CloudUpdate{Cmd: 620},
		event.E2EESignal{Cmd: 540},
		event.RawFrame{Cmd: 1},
		event.Message{Message: model.Message{MsgID: "1"}},
	}
	for _, ev := range events {
		if err := d.Dispatch(t.Context(), ev); err != nil {
			t.Fatalf("Dispatch(%T): %v", ev, err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for count.Load() < int32(len(events)) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := count.Load(); got != int32(len(events)) {
		t.Fatalf("dispatched count = %d, want %d", got, len(events))
	}
	for _, u := range unsubs {
		u()
	}
	// After unsubscribe, dispatching must not invoke handlers.
	_ = d.Dispatch(t.Context(), event.Connected{})
	time.Sleep(20 * time.Millisecond)
	if got := count.Load(); got != int32(len(events)) {
		t.Fatalf("unsubscribed handler fired: %d", got)
	}
	d.Close()
	d.Wait()
	if err := d.Dispatch(t.Context(), event.Connected{}); !errors.Is(err, zalo.ErrDispatcherClosed) {
		t.Fatalf("expected ErrDispatcherClosed after Close, got %v", err)
	}
}
