package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Upstream Zalo PC 26.10.20 E2EE protocol constants.
// Verified against study/renderer/compact-app-pc.pretty.js (lines 130517-130551, 163105-163429, 249821-259600, 604961-605476)
// and app/resources/upstream-ui/pc-dist/libs/libsignal-protocol.static.js.
const (
	e2eeDeviceMobile  uint32 = 0
	e2eeDeviceWeb     uint32 = 1
	e2eeDevicePC      uint32 = 2
	e2eeDeviceSystem  uint32 = 3
	e2eeDeviceUnknown uint32 = 6

	e2eeCmdGroupOffline              uint16 = 514
	e2eeCmdSessionOffline            uint16 = 516
	e2eeCmdSessionOfflineWeb         uint16 = 517
	e2eeCmdOfflineAckOneOne          uint16 = 518
	e2eeCmdOfflineAckGroup           uint16 = 519
	e2eeCmdPushMiss                  uint16 = 535
	e2eeCmdSubmitBundle              uint16 = 540
	e2eeCmdGetBundle                 uint16 = 541
	e2eeCmdSubmitPreKeys             uint16 = 542
	e2eeCmdInitSession               uint16 = 543
	e2eeCmdAckInitSession            uint16 = 544
	e2eeCmdInitSessionMobile         uint16 = 545 // Also ACK.DONE_PROCESS_SESSION
	e2eeCmdAckGroupSessionsStale     uint16 = 546
	e2eeCmdDeleteKey                 uint16 = 547
	e2eeCmdNotifyDeleteKey           uint16 = 548
	e2eeCmdRequestPreKeys            uint16 = 549
	e2eeCmdSubDeviceUnsupport        uint16 = 550
	e2eeCmdReceiveOneOne             uint16 = 551
	e2eeCmdReceiveGroup              uint16 = 552
	e2eeCmdDeliverSeenOneOne         uint16 = 553
	e2eeCmdDeliverSeenGroup          uint16 = 554
	e2eeCmdDeleteQueueAckOneOne      uint16 = 557
	e2eeCmdDeleteQueueAckGroup       uint16 = 558
	e2eeCmdAckProcessInitGroupFailed uint16 = 559
	e2eeCmdCheckCompatible           uint16 = 560
	e2eeCmdInitSessionGroup          uint16 = 561
	e2eeCmdCheckCompatibleGroup      uint16 = 562
	e2eeCmdGetListUserE2EE           uint16 = 563
	e2eeCmdGetKeyID                  uint16 = 564
	e2eeCmdDisableE2EE               uint16 = 580
	e2eeCmdEnableE2EE                uint16 = 581
	e2eeCmdDowngradeE2EEGroup        uint16 = 582

	e2eeGroupInitCreate   uint8 = 0
	e2eeGroupInitReinit   uint8 = 1
	e2eeGroupInitResponse uint8 = 2

	e2eeRequestOpKeys    int = 1
	e2eeRequestBundleKey int = 2

	e2eeDeleteMarkStale   int = 0
	e2eeDeleteDowngrade   int = 1
	e2eeDeleteForceReinit int = 3

	e2eeAckFailed  int = 0
	e2eeAckSuccess int = 1

	e2eeDecryptFailedOver2000 = -6

	e2eeFrameWhisper   byte = 1
	e2eeFramePreKey    byte = 3
	e2eeFrameSenderKey byte = 4
	e2eeWireVersion    byte = 0x33

	// Upstream PC bundle 26.10.20 explicitly sets DEACTIVATE_E2EE_GROUP = true
	// (compact-app-pc.pretty.js:163393, 491804).
	e2eeUpstreamPCGroupDeactivated = true
)

// Explicit E2EE safety & lifecycle errors.
var (
	errE2EEDowngradeBlocked    = errors.New("e2ee: refused to downgrade E2EE conversation to plaintext")
	errE2EEUnsupportedWire     = errors.New("e2ee: PC-compatible Signal wire cipher is unavailable or unverified")
	errE2EEPlainArchiveBlocked = errors.New("e2ee: refused to persist E2EE content into plain SQLite history archive")
	errE2EEPlainReceiptBlocked = errors.New("e2ee: refused to emit plaintext MarkSeen/MarkDelivered for E2EE thread")
	errE2EEPublishBlocked      = errors.New("e2ee: refused to publish keys without verified PC-compatible cipher, durable store, and explicit opt-in")
	errE2EEKeyRotationRequired = errors.New("e2ee: group sender key rotation required before sending")
	errE2EESessionNotReady     = errors.New("e2ee: session or sender key is not established")
	errE2EEGroupLeft           = errors.New("e2ee: local account has left or been removed from this E2EE group")
	errE2EETransportMissing    = errors.New("e2ee: transport is unavailable")
	errE2EEInvalidThread       = errors.New("e2ee: invalid conversation identifier")
	errE2EEUnsupportedAction   = errors.New("e2ee: unsupported outbound E2EE action")
	errE2EEInvalidPayload      = errors.New("e2ee: invalid encrypted payload or framing")
)

type e2eeThreadKind uint8

const (
	e2eeKindPersonal e2eeThreadKind = iota + 1
	e2eeKindGroup
)

type e2eeThreadStatus uint8

const (
	e2eeStatusOff e2eeThreadStatus = iota
	e2eeStatusDetected
	e2eeStatusUpgrading
	e2eeStatusReady
	e2eeStatusNeedsKeyRotation
	e2eeStatusNeedsSessionReinit
	e2eeStatusUnsupportedWire
	e2eeStatusDisabled
)

func (s e2eeThreadStatus) String() string {
	switch s {
	case e2eeStatusOff:
		return "off"
	case e2eeStatusDetected:
		return "detected"
	case e2eeStatusUpgrading:
		return "upgrading"
	case e2eeStatusReady:
		return "ready"
	case e2eeStatusNeedsKeyRotation:
		return "needs_key_rotation"
	case e2eeStatusNeedsSessionReinit:
		return "needs_session_reinit"
	case e2eeStatusUnsupportedWire:
		return "unsupported_wire"
	case e2eeStatusDisabled:
		return "disabled"
	default:
		return "unknown"
	}
}

type e2eeCipherCompatibility uint8

const (
	e2eeCompatUnverified e2eeCipherCompatibility = iota
	e2eeCompatIncompatibleKDF
	e2eeCompatPCVerified
)

func (c e2eeCipherCompatibility) String() string {
	switch c {
	case e2eeCompatIncompatibleKDF:
		return "incompatible_kdf_whisper_vs_zalo"
	case e2eeCompatPCVerified:
		return "pc_verified"
	default:
		return "unverified"
	}
}

type e2eeRouteKind uint8

const (
	e2eeRoutePlaintext e2eeRouteKind = iota
	e2eeRouteE2EE
	e2eeRouteBlocked
)

type e2eeProtocolDelta struct {
	ID            string
	Component     string
	UpstreamPC    string
	CurrentCore   string
	Impact        string
	SourceRef     string
	RequiredFixGo string
}

// e2eeKnownProtocolDeltas documents every verified wire/crypto/core gap between
// upstream Zalo PC 26.10.20 and ../zalo-api (service_e2ee.go + signal/ + client_events.go).
var e2eeKnownProtocolDeltas = []e2eeProtocolDelta{
	{
		ID:            "E2EE-DELTA-01",
		Component:     "HKDF Domain Separation Labels (1-1 & Group)",
		UpstreamPC:    "ZaloText / ZaloRatchet / ZaloMessageKeys (libsignal-protocol.static.js) and ZaloGroup (compact-app-pc.pretty.js:249991)",
		CurrentCore:   "go.mau.fi/libsignal v0.2.3 uses WhisperText / WhisperRatchet / WhisperMessageKeys / WhisperGroup (signal/README.md, signal/kdf_test.go)",
		Impact:        "All ciphertexts produced by ../zalo-api/signal fail MAC/decryption on Zalo PC and mobile clients.",
		SourceRef:     "libsignal-protocol.static.js; compact-app-pc.pretty.js:249991; ../zalo-api/signal/kdf_test.go",
		RequiredFixGo: "Use a Signal crypto implementation with configurable HKDF info labels (ZaloText/ZaloRatchet/ZaloMessageKeys/ZaloGroup) and verify cross-client test vectors.",
	},
	{
		ID:            "E2EE-DELTA-02",
		Component:     "SignalProtocolAddress & SenderKeyName Format",
		UpstreamPC:    "Address name is `${uid}_${deviceId}` with deviceId (`${uid}_${deviceId}.${deviceId}`); SenderKeyName is `${groupId}::${uid}_${deviceId}::${deviceId}`",
		CurrentCore:   "../zalo-api/signal uses raw `${uid}.${deviceId}` without `_${deviceId}` suffix (signal/signal.go:37)",
		Impact:        "Store addressing and cipherId hashing (`freezeCipherId`) diverge from Zalo PC store semantics.",
		SourceRef:     "compact-app-pc.pretty.js:132966,250989,257369,748728; ../zalo-api/signal/signal.go:37",
		RequiredFixGo: "Normalize Signal address name to `${uid}_${deviceId}` when matching PC store/cipherId derivation.",
	},
	{
		ID:            "E2EE-DELTA-03",
		Component:     "Group SenderKey Distribution Wire Format (Cmd 561)",
		UpstreamPC:    "Pairwise-encrypts raw 0x33||SenderKeyDistributionMessage (no group-ID prefix inside pairwise plaintext); wraps in cmd 561 JSON `{type, uidTo, tId, data:[{deviceId, data, ts}]}`",
		CurrentCore:   "signal/group.go:13-65 prepends `[len(group)]||group` inside pairwise plaintext; signal/pc_group.go only validates outer framing and cannot encrypt PC packets",
		Impact:        "ShareGroupKey/AcceptGroupKey output cannot be processed by Zalo PC; no requestSocket wrapper exists for cmd 561.",
		SourceRef:     "compact-app-pc.pretty.js:251051-251098,251927-251950,605042; ../zalo-api/signal/group.go:13-65; ../zalo-api/signal/pc_group.go:35-53",
		RequiredFixGo: "Encrypt raw PC SenderKeyDistributionMessage with Zalo* pairwise cipher and add E2EEService.InitGroupSession (requestSocket cmd 561).",
	},
	{
		ID:            "E2EE-DELTA-04",
		Component:     "Missing Core WS requestSocket Methods for Active Signal Commands",
		UpstreamPC:    "SignalServer sends request/reply WS commands with reqId: 543 INIT_SESSION, 544 ACK_INIT_SESSION, 545 DONE_PROCESS_SESSION, 546 ACK_GROUP_SESSIONS_STALE, 547 DELETE_KEY, 557/558 DELETE_QUEUE_ACK, 559 ACK_PROCESS_INIT_GROUP_FAILED, 561 INIT_SESSION_GROUP, 563 GET_LIST_USER_E2EE, 580 DISABLE_E2EE, 582 DOWNGRADE_E2EE_GROUP",
		CurrentCore:   "service_e2ee.go only exposes requestSocket for 540, 541, 542, 560, 562, 564; SendWSSignal uses fire-and-forget Raw.SendWS without reqId correlation; socket_requests.go:133 lists 543, 544, 561, 563 in isSignalRequest but exposes no public methods",
		Impact:        "App cannot fetch existing 1-1 E2EE thread list (563), execute correlated 1-1/group session handshakes (543/544/561), ACK processed sessions (545), or notify key deletion/downgrade (547/580/582).",
		SourceRef:     "compact-app-pc.pretty.js:163105-163141,604961-605476; ../zalo-api/service_e2ee.go:162-265; ../zalo-api/socket_requests.go:131-137",
		RequiredFixGo: "Add typed requestSocket methods on E2EEService for cmds 543, 544, 545, 546, 547, 557, 558, 559, 561, 563, 580, 582 and extend isSignalRequest.",
	},
	{
		ID:            "E2EE-DELTA-05",
		Component:     "Offline E2EE Signal Queue Misrouted in client_events.go",
		UpstreamPC:    "Cmds 516 (SESSION_OFFLINE) & 517 (SESSION_OFFLINE_WEB) carry `eesession[]`; cmds 518 (OFFLINE_ACK_ONE_ONE) & 519 (OFFLINE_ACK_GROUP) carry offline E2EE deliver-fail ACKs; 514/535 carry offline/miss E2EE messages",
		CurrentCore:   "../zalo-api/client_events.go:150 routes 516, 517, 518, 519 to handlePushPayload (which ignores `eesession`) instead of event.E2EESignal; 514 and 535 are unhandled",
		Impact:        "Offline Signal handshakes, enable/disable notices, key deletions, and group init events are silently dropped by core on reconnect.",
		SourceRef:     "compact-app-pc.pretty.js:163111-163114,253025-253057,258300-258366; ../zalo-api/client_events.go:150-180",
		RequiredFixGo: "Dispatch cmds 516, 517, 518, 519 to event.E2EESignal in ../zalo-api/client_events.go and handle 514/535 E2EE payloads.",
	},
	{
		ID:            "E2EE-DELTA-06",
		Component:     "E2EE Media Encryption (`?e2esession=` AES LINEAR & BLOCK_BY_BLOCK v2)",
		UpstreamPC:    "Encrypts photo/file/video blobs with per-attachment AES key/IV/tag embedded in URL query `?e2esession=<b64>` (`&version=2` for chunked video), then Signal-encrypts URL/metadata fields",
		CurrentCore:   "../zalo-api has no E2EE media AES cipher or `?e2esession=` URL codec; REST SendPhoto/SendFile/GroupSendPhoto/GroupSendFile accept pre-encrypted payloads only",
		Impact:        "E2EE media uploads/downloads cannot interoperate without media AES framing.",
		SourceRef:     "compact-app-pc.pretty.js:492854-492881,748634-748688; ../zalo-api/service_e2ee.go:20",
		RequiredFixGo: "Implement per-attachment AES LINEAR and v2 BLOCK_BY_BLOCK encryption/decryption and `?e2esession=` query parser before enabling E2EE media.",
	},
	{
		ID:            "E2EE-DELTA-07",
		Component:     "Upstream PC 26.10.20 Group E2EE Deactivation & SenderKey verifySignature Slice",
		UpstreamPC:    "Bundle 26.10.20 hardcodes `DEACTIVATE_E2EE_GROUP: !0` (compact-app-pc.pretty.js:163393,491804); SenderKeyMessage.verifySignature slices `0..a-64+1` while sign uses `0..a-64` (compact-app-pc.pretty.js:249847,249868)",
		CurrentCore:   "signal/pc_group.go checks framing only and does not verify Curve25519 signatures; no live PC interoperability test exists",
		Impact:        "Group E2EE wire interoperability cannot be assumed until verified against an active PC/mobile release that enables group E2EE.",
		SourceRef:     "compact-app-pc.pretty.js:163393,249847,249868,491804; ../zalo-api/signal/pc_group.go:76-84",
		RequiredFixGo: "Verify exact SenderKey signature byte range against a live-permitted test account/release before marking group E2EE PC-compatible.",
	},
	{
		ID:            "E2EE-DELTA-08",
		Component:     "GPL-3.0 Dependency Isolation & 1-1 Multi-Device Fan-out Envelope",
		UpstreamPC:    "1-1 REST `/api/e2ee/pc/message/*` requires `listParams` JSON array with per-device Signal ciphertexts (`toId`, `platform`, `e2eeExt:{version,compat_version,iid,sender_iid}`) for all peer devices + self subdevices",
		CurrentCore:   "../zalo-api/signal depends on go.mau.fi/libsignal v0.2.3 (GPL-3.0) in a separate Go module not imported by zalo-go; service_e2ee.go has no multi-device fan-out builder",
		Impact:        "zalo-go stays free of GPL-3.0 coupling and cannot fabricate compatible multi-device `listParams` payloads until a compatible, license-cleared cipher exists.",
		SourceRef:     "compact-app-pc.pretty.js:491809-492085,599704-599731; ../zalo-api/signal/README.md:3; docs/p2/e2e-crypto.md:43",
		RequiredFixGo: "Implement multi-device fan-out builder over a PC-compatible Signal backend with durable encrypted key storage.",
	},
}

// e2eeAPIDisposition classifies each of the 65 E2EEService CORE-* methods (plus related CORE-0188/CORE-0351).
type e2eeAPIDisposition string

const (
	e2eeAPIRoutedActive         e2eeAPIDisposition = "routed_active_guarded"
	e2eeAPIAliasActive          e2eeAPIDisposition = "alias_active_guarded"
	e2eeAPIWireGapFallback      e2eeAPIDisposition = "low_level_ws_with_core_gap"
	e2eeAPIDeprecatedNoPCEndpnt e2eeAPIDisposition = "deprecated_no_pc_endpoint_core_gap"
)

type e2eeAPISpec struct {
	CoreID      string
	API         string
	CoreSource  string
	Transport   string
	Cmd         int
	Disposition e2eeAPIDisposition
	AppCaller   string
	Evidence    string
}

// e2eeServiceAPICatalog maps EVERY ONE of the 65 E2EEService APIs (CORE-0202..CORE-0266)
// plus companion APIs CORE-0188 (Dispatcher.OnE2EESignal) and CORE-0351 (GroupService.ListE2EE).
var e2eeServiceAPICatalog = []e2eeAPISpec{
	// Companion APIs directly bound by e2eeRouter
	{CoreID: "CORE-0188", API: "Dispatcher.OnE2EESignal", CoreSource: "handle.go:196", Transport: "WS Event", Cmd: 0, Disposition: e2eeAPIRoutedActive, AppCaller: "e2ee_router.go:init (registerE2EEHook/registerE2EEThreadCheck) & e2eeRouter.BindDispatcher -> e2eeRouter.HandleSignal", Evidence: "Receives cmds 540-550,553,554,559-564,580-582 via sync.go:636; CORE-GAP E2EE-DELTA-05: cmds 516-519 misrouted in client_events.go:150."},
	{CoreID: "CORE-0351", API: "GroupService.ListE2EE", CoreSource: "service_group.go:918", Transport: "GET /api/group/getlg/e2ee", Cmd: 12146, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.SyncE2EEGroupsFromList", Evidence: "compact-app-pc.pretty.js:130686,251433,605463; marks returned groups E2EE without wiping existing state on error."},

	// All 65 E2EEService APIs in CORE ID order (CORE-0202 .. CORE-0266)
	{CoreID: "CORE-0202", API: "E2EEService.AckVerifySession", CoreSource: "service_legacy.go:130", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC REST endpoint; PC uses WS ACK_INIT_SESSION cmd 544 (compact-app-pc.pretty.js:605055). See E2EE-DELTA-04."},
	{CoreID: "CORE-0203", API: "E2EEService.CheckCompatible", CoreSource: "service_e2ee.go:252", Transport: "WS signal", Cmd: 560, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.CheckCompatibility (1-1)", Evidence: "compact-app-pc.pretty.js:163120,259347,605016; checks peer device compatibility before 1-1 upgrade."},
	{CoreID: "CORE-0204", API: "E2EEService.CheckGroupCompatible", CoreSource: "service_e2ee.go:256", Transport: "WS signal", Cmd: 562, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.CheckCompatibility (group)", Evidence: "compact-app-pc.pretty.js:163122,251976,605022; checks group member device compatibility."},
	{CoreID: "CORE-0205", API: "E2EEService.Delete", CoreSource: "service_e2ee.go:57", Transport: "POST /api/e2ee/pc/message/delete", Cmd: 16009, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=delete, direct)", Evidence: "compact-app-pc.pretty.js:130519,601867; guarded against plaintext downgrade."},
	{CoreID: "CORE-0206", API: "E2EEService.DeleteChatFlow", CoreSource: "service_legacy.go:120", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC endpoint; PC uses DeleteConversation (16010) + WS DELETE_KEY (547) / DISABLE_E2EE (580). See E2EE-DELTA-04."},
	{CoreID: "CORE-0207", API: "E2EEService.DeleteConversation", CoreSource: "service_e2ee.go:61", Transport: "POST /api/e2ee/pc/message/deleteconver", Cmd: 16010, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=delete_conv, direct)", Evidence: "compact-app-pc.pretty.js:130520,601923; guarded against plaintext downgrade."},
	{CoreID: "CORE-0208", API: "E2EEService.Forward", CoreSource: "service_e2ee.go:69", Transport: "POST /api/e2ee/pc/message/forward", Cmd: 16012, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=forward, direct)", Evidence: "compact-app-pc.pretty.js:130531,493240,599704; requires verified PC cipher (E2EE-DELTA-01/08)."},
	{CoreID: "CORE-0209", API: "E2EEService.GetKey", CoreSource: "service_e2ee.go:173", Transport: "WS signal", Cmd: 541, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.FetchPeerKeyBundles (single UID)", Evidence: "compact-app-pc.pretty.js:163108,605066; fetches peer prekey bundle via cmd 541."},
	{CoreID: "CORE-0210", API: "E2EEService.GetKeyID", CoreSource: "service_e2ee.go:243", Transport: "WS signal", Cmd: 564, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.CheckServerKeyRegistration", Evidence: "compact-app-pc.pretty.js:163124,258724,605212; checks local PC registration keyId on server."},
	{CoreID: "CORE-0211", API: "E2EEService.GetMediaRecent", CoreSource: "service_legacy.go:135", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No `/api/e2ee/pc/` recent-media endpoint in PC 26.10.20; media uses `?e2esession=` AES URLs (E2EE-DELTA-06)."},
	{CoreID: "CORE-0212", API: "E2EEService.GroupApprovePending", CoreSource: "service_legacy.go:205", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No E2EE-specific approve endpoint in PC 26.10.20; PC uses standard GroupService + CheckGroupCompatible (562) + cmd 561."},
	{CoreID: "CORE-0213", API: "E2EEService.GroupCheckMember", CoreSource: "service_legacy.go:160", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "Replaced by CheckGroupCompatible (CORE-0204, WS cmd 562, compact-app-pc.pretty.js:251951)."},
	{CoreID: "CORE-0214", API: "E2EEService.GroupDelete", CoreSource: "service_e2ee.go:117", Transport: "POST /api/e2ee/pc/group/deleteMsg", Cmd: 16109, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=delete, group)", Evidence: "compact-app-pc.pretty.js:130538,601895; guarded against plaintext downgrade."},
	{CoreID: "CORE-0215", API: "E2EEService.GroupDeleteConversation", CoreSource: "service_e2ee.go:121", Transport: "POST /api/e2ee/pc/group/deleteConv", Cmd: 16110, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=delete_conv, group)", Evidence: "compact-app-pc.pretty.js:130539,601951; guarded against plaintext downgrade."},
	{CoreID: "CORE-0216", API: "E2EEService.GroupDeleteFlow", CoreSource: "service_legacy.go:185", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC endpoint; PC uses GroupDeleteConversation (16110) + WS DELETE_KEY (547) / DOWNGRADE_E2EE_GROUP (582)."},
	{CoreID: "CORE-0217", API: "E2EEService.GroupForward", CoreSource: "service_e2ee.go:129", Transport: "POST /api/e2ee/pc/group/forward", Cmd: 16112, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=forward, group)", Evidence: "compact-app-pc.pretty.js:130551,493240; requires verified PC SenderKey cipher (E2EE-DELTA-01/03/07)."},
	{CoreID: "CORE-0218", API: "E2EEService.GroupGetConfig", CoreSource: "service_legacy.go:155", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC endpoint; PC uses GroupService.ListE2EE (12146, CORE-0351) + GroupInfo `e2ee` field (compact-app-pc.pretty.js:251412,251691)."},
	{CoreID: "CORE-0219", API: "E2EEService.GroupGetMediaRecent", CoreSource: "service_legacy.go:210", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No `/api/e2ee/pc/group/` recent-media endpoint in PC 26.10.20 (E2EE-DELTA-06)."},
	{CoreID: "CORE-0220", API: "E2EEService.GroupGetSenderKey", CoreSource: "service_legacy.go:165", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "Sender keys are never fetched via REST; peers push them inside pairwise-encrypted WS INIT_SESSION_GROUP (561, compact-app-pc.pretty.js:251927)."},
	{CoreID: "CORE-0221", API: "E2EEService.GroupInvite", CoreSource: "service_legacy.go:190", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No E2EE-specific invite endpoint; PC uses GroupService invite + CheckGroupCompatible (562) + member-change sender key distribution."},
	{CoreID: "CORE-0222", API: "E2EEService.GroupJoinInvBox", CoreSource: "service_legacy.go:200", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No E2EE-specific join endpoint; PC uses GroupService + E2EE error codes 292-296 (compact-app-pc.pretty.js:163226-163230)."},
	{CoreID: "CORE-0223", API: "E2EEService.GroupJoinLink", CoreSource: "service_legacy.go:195", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No E2EE-specific join-link endpoint; PC uses GroupService.JoinByLink + E2EE error codes 292-296 (compact-app-pc.pretty.js:163226-163230)."},
	{CoreID: "CORE-0224", API: "E2EEService.GroupMarkDelivered", CoreSource: "service_e2ee.go:137", Transport: "POST /api/e2ee/pc/t/group/delivered", Cmd: 16203, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchReceipt (group, seen=false)", Evidence: "compact-app-pc.pretty.js:130536,599185; blocks plaintext GroupService.MarkDeliveredV2 on E2EE groups."},
	{CoreID: "CORE-0225", API: "E2EEService.GroupMarkSeen", CoreSource: "service_e2ee.go:141", Transport: "POST /api/e2ee/pc/t/group/seen", Cmd: 16204, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchReceipt (group, seen=true)", Evidence: "compact-app-pc.pretty.js:130537,599259; blocks plaintext GroupService.MarkSeenV2 on E2EE groups."},
	{CoreID: "CORE-0226", API: "E2EEService.GroupMention", CoreSource: "service_e2ee.go:125", Transport: "POST /api/e2ee/pc/group/mention", Cmd: 16111, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=mention, group)", Evidence: "compact-app-pc.pretty.js:130542,491950; requires verified PC SenderKey cipher."},
	{CoreID: "CORE-0227", API: "E2EEService.GroupMultiUndo", CoreSource: "service_e2ee.go:113", Transport: "POST /api/e2ee/pc/group/multiUndoMsg", Cmd: 16108, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=multi_undo, group)", Evidence: "compact-app-pc.pretty.js:130541,602048; guarded against plaintext downgrade."},
	{CoreID: "CORE-0228", API: "E2EEService.GroupQuote", CoreSource: "service_e2ee.go:93", Transport: "POST /api/e2ee/pc/group/quote", Cmd: 16103, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=quote, group)", Evidence: "compact-app-pc.pretty.js:130544,492253; requires verified PC SenderKey cipher."},
	{CoreID: "CORE-0229", API: "E2EEService.GroupRequestSenderKey", CoreSource: "service_legacy.go:175", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC REST endpoint; PC uses WS INIT_SESSION_GROUP REINIT (561), ACK_GROUP_SESSIONS_STALE (546), or GroupMarkDelivered decrypt-error ACK (compact-app-pc.pretty.js:252093,252745,253262)."},
	{CoreID: "CORE-0230", API: "E2EEService.GroupSendContact", CoreSource: "service_e2ee.go:105", Transport: "POST /api/e2ee/pc/group/contact", Cmd: 16106, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=contact, group)", Evidence: "compact-app-pc.pretty.js:130550,493271; requires verified PC SenderKey cipher."},
	{CoreID: "CORE-0231", API: "E2EEService.GroupSendFile", CoreSource: "service_e2ee.go:101", Transport: "POST /api/e2ee/pc/group/file", Cmd: 16105, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=file, group)", Evidence: "compact-app-pc.pretty.js:130549,492881; requires verified PC SenderKey + media AES cipher (E2EE-DELTA-06)."},
	{CoreID: "CORE-0232", API: "E2EEService.GroupSendGIF", CoreSource: "service_e2ee.go:133", Transport: "POST /api/e2ee/pc/group/gif", Cmd: 16113, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=gif, group)", Evidence: "compact-app-pc.pretty.js:130546,492494; requires verified PC SenderKey cipher."},
	{CoreID: "CORE-0233", API: "E2EEService.GroupSendLink", CoreSource: "service_e2ee.go:89", Transport: "POST /api/e2ee/pc/group/link", Cmd: 16102, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=link, group)", Evidence: "compact-app-pc.pretty.js:130545,492365; requires verified PC SenderKey cipher."},
	{CoreID: "CORE-0234", API: "E2EEService.GroupSendMessage", CoreSource: "service_e2ee.go:81", Transport: "POST /api/e2ee/pc/group/sms", Cmd: 16100, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=send, group)", Evidence: "compact-app-pc.pretty.js:130543,492085; requires verified PC SenderKey cipher and enforces rotation guard."},
	{CoreID: "CORE-0235", API: "E2EEService.GroupSendMessageV2", CoreSource: "service_legacy.go:145", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "Replaced by GroupSendMessage (CORE-0234, `/api/e2ee/pc/group/sms`, cmd 16100)."},
	{CoreID: "CORE-0236", API: "E2EEService.GroupSendPhoto", CoreSource: "service_e2ee.go:97", Transport: "POST /api/e2ee/pc/group/photo", Cmd: 16104, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=photo, group)", Evidence: "compact-app-pc.pretty.js:130548,493387; requires verified PC SenderKey + media AES cipher (E2EE-DELTA-06)."},
	{CoreID: "CORE-0237", API: "E2EEService.GroupSendSticker", CoreSource: "service_e2ee.go:85", Transport: "POST /api/e2ee/pc/group/sticker", Cmd: 16101, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=sticker, group)", Evidence: "compact-app-pc.pretty.js:130547,492625; requires verified PC SenderKey cipher."},
	{CoreID: "CORE-0238", API: "E2EEService.GroupSubmitSenderKey", CoreSource: "service_legacy.go:170", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC REST endpoint; PC distributes sender keys via pairwise-encrypted WS INIT_SESSION_GROUP (cmd 561, compact-app-pc.pretty.js:605042). See E2EE-DELTA-03/04."},
	{CoreID: "CORE-0239", API: "E2EEService.GroupUndo", CoreSource: "service_e2ee.go:109", Transport: "POST /api/e2ee/pc/group/undoMsg", Cmd: 16107, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=undo, group)", Evidence: "compact-app-pc.pretty.js:130540,601998; guarded against plaintext downgrade."},
	{CoreID: "CORE-0240", API: "E2EEService.GroupUpdateChainInfo", CoreSource: "service_legacy.go:180", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "Sender-key ratchet chain state is strictly local (`SenderKeyRecordStructure`, compact-app-pc.pretty.js:249681,250048), never sent to server."},
	{CoreID: "CORE-0241", API: "E2EEService.GroupUpdateConfig", CoreSource: "service_legacy.go:150", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC REST endpoint; PC enables via cmd 562+561 (CREATE) and downgrades via WS DOWNGRADE_E2EE_GROUP (582, compact-app-pc.pretty.js:252952). See E2EE-DELTA-04."},
	{CoreID: "CORE-0242", API: "E2EEService.GroupUpdateMediaInfo", CoreSource: "service_legacy.go:215", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No `/api/e2ee/pc/group/` update-media-info endpoint in PC 26.10.20 (E2EE-DELTA-06)."},
	{CoreID: "CORE-0243", API: "E2EEService.MGetKey", CoreSource: "service_e2ee.go:230", Transport: "WS signal (alias GetKey)", Cmd: 541, Disposition: e2eeAPIAliasActive, AppCaller: "e2eeRouter.FetchPeerKeyBundles (multi-UID batch)", Evidence: "Alias of GetKey (service_e2ee.go:230-232) sending cmd 541 with `uids[]` array."},
	{CoreID: "CORE-0244", API: "E2EEService.MGetPreKeyIDs", CoreSource: "service_legacy.go:105", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC endpoint; PC uses GET_KEY_ID (564, CORE-0210) for self keyId and GET_BUNDLE (541, CORE-0209/0243) for peer prekeys."},
	{CoreID: "CORE-0245", API: "E2EEService.MarkDelivered", CoreSource: "service_e2ee.go:73", Transport: "POST /api/e2ee/pc/t/message/delivered", Cmd: 16200, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchReceipt (direct, seen=false)", Evidence: "compact-app-pc.pretty.js:130517,599180; blocks plaintext MessageService.MarkDeliveredV2 on E2EE threads."},
	{CoreID: "CORE-0246", API: "E2EEService.MarkSeen", CoreSource: "service_e2ee.go:77", Transport: "POST /api/e2ee/pc/t/message/seen", Cmd: 16201, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchReceipt (direct, seen=true)", Evidence: "compact-app-pc.pretty.js:130518,599211; blocks plaintext MessageService.MarkSeenV2 on E2EE threads."},
	{CoreID: "CORE-0247", API: "E2EEService.MultiUndo", CoreSource: "service_e2ee.go:53", Transport: "POST /api/e2ee/pc/message/multi_undo", Cmd: 16008, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=multi_undo, direct)", Evidence: "compact-app-pc.pretty.js:130522,602051; guarded against plaintext downgrade."},
	{CoreID: "CORE-0248", API: "E2EEService.Quote", CoreSource: "service_e2ee.go:33", Transport: "POST /api/e2ee/pc/message/quote", Cmd: 16003, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=quote, direct)", Evidence: "compact-app-pc.pretty.js:130524,492253; requires verified PC cipher (E2EE-DELTA-01/08)."},
	{CoreID: "CORE-0249", API: "E2EEService.RequestMessage", CoreSource: "service_legacy.go:90", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC REST endpoint; resend requests use E2EE deliver-fail ACK (`MarkDelivered` + WS cmd 557, compact-app-pc.pretty.js:604961,701977)."},
	{CoreID: "CORE-0250", API: "E2EEService.SendContact", CoreSource: "service_e2ee.go:45", Transport: "POST /api/e2ee/pc/message/contact", Cmd: 16006, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=contact, direct)", Evidence: "compact-app-pc.pretty.js:130530,493271; requires verified PC cipher."},
	{CoreID: "CORE-0251", API: "E2EEService.SendFile", CoreSource: "service_e2ee.go:41", Transport: "POST /api/e2ee/pc/message/file", Cmd: 16005, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=file, direct)", Evidence: "compact-app-pc.pretty.js:130529,492881; requires verified PC cipher + media AES (E2EE-DELTA-06)."},
	{CoreID: "CORE-0252", API: "E2EEService.SendGIF", CoreSource: "service_e2ee.go:65", Transport: "POST /api/e2ee/pc/message/gif", Cmd: 16011, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=gif, direct)", Evidence: "compact-app-pc.pretty.js:130526,492494; requires verified PC cipher."},
	{CoreID: "CORE-0253", API: "E2EEService.SendLink", CoreSource: "service_e2ee.go:29", Transport: "POST /api/e2ee/pc/message/link", Cmd: 16002, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=link, direct)", Evidence: "compact-app-pc.pretty.js:130525,492365; requires verified PC cipher."},
	{CoreID: "CORE-0254", API: "E2EEService.SendMessage", CoreSource: "service_e2ee.go:21", Transport: "POST /api/e2ee/pc/message/sms", Cmd: 16000, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=send, direct)", Evidence: "compact-app-pc.pretty.js:130523,492085; requires verified PC cipher + multi-device `listParams` (E2EE-DELTA-01/08)."},
	{CoreID: "CORE-0255", API: "E2EEService.SendMessageV2", CoreSource: "service_legacy.go:100", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "Replaced by SendMessage (CORE-0254, `/api/e2ee/pc/message/sms`, cmd 16000)."},
	{CoreID: "CORE-0256", API: "E2EEService.SendPhoto", CoreSource: "service_e2ee.go:37", Transport: "POST /api/e2ee/pc/message/photo", Cmd: 16004, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=photo, direct)", Evidence: "compact-app-pc.pretty.js:130528,493387; requires verified PC cipher + media AES (E2EE-DELTA-06)."},
	{CoreID: "CORE-0257", API: "E2EEService.SendSticker", CoreSource: "service_e2ee.go:25", Transport: "POST /api/e2ee/pc/message/sticker", Cmd: 16001, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=sticker, direct)", Evidence: "compact-app-pc.pretty.js:130527,492625; requires verified PC cipher."},
	{CoreID: "CORE-0258", API: "E2EEService.SendWSSignal", CoreSource: "service_e2ee.go:260", Transport: "WS raw frame (fire-and-forget)", Cmd: 0, Disposition: e2eeAPIWireGapFallback, AppCaller: "e2eeRouter.SendWSSignalRaw (guarded)", Evidence: "Raw.SendWS without reqId correlation; CORE-GAP E2EE-DELTA-04: request-reply cmds 543,544,545,546,547,557,558,559,561,563,580,582 need requestSocket methods in core."},
	{CoreID: "CORE-0259", API: "E2EEService.SubmitKey", CoreSource: "service_e2ee.go:234", Transport: "WS signal", Cmd: 540, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.PublishLocalKeys (explicitly guarded)", Evidence: "compact-app-pc.pretty.js:163107,605168; blocked unless PC-compatible cipher + durable store + explicit opt-in."},
	{CoreID: "CORE-0260", API: "E2EEService.SubmitPreKeys", CoreSource: "service_e2ee.go:238", Transport: "WS signal", Cmd: 542, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.ReplenishPreKeys (cmd 549 type=1)", Evidence: "compact-app-pc.pretty.js:163109,257257,605156; blocked unless PC-compatible cipher + durable store + explicit opt-in."},
	{CoreID: "CORE-0261", API: "E2EEService.Undo", CoreSource: "service_e2ee.go:49", Transport: "POST /api/e2ee/pc/message/undo", Cmd: 16007, Disposition: e2eeAPIRoutedActive, AppCaller: "e2eeRouter.DispatchOutbound (action=undo, direct)", Evidence: "compact-app-pc.pretty.js:130521,602009; guarded against plaintext downgrade."},
	{CoreID: "CORE-0262", API: "E2EEService.UpdateChainInfo", CoreSource: "service_legacy.go:110", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "Double-ratchet chain state is strictly local (`SessionStructure`, MessageProtocol.proto:46), never sent to server."},
	{CoreID: "CORE-0263", API: "E2EEService.UpdateKeyStore", CoreSource: "service_legacy.go:115", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "Local key store is local-only; server publication uses SubmitKey (540, CORE-0259) and SubmitPreKeys (542, CORE-0260)."},
	{CoreID: "CORE-0264", API: "E2EEService.UpdateMediaInfo", CoreSource: "service_legacy.go:140", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No `/api/e2ee/pc/message/` update-media-info endpoint in PC 26.10.20 (E2EE-DELTA-06)."},
	{CoreID: "CORE-0265", API: "E2EEService.UpgradeStatus", CoreSource: "service_legacy.go:95", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC REST endpoint; PC uses WS GET_LIST_USER_E2EE (563), ENABLE_E2EE (581), DISABLE_E2EE (580), INIT_SESSION (543), ACK_INIT_SESSION (544). See E2EE-DELTA-04."},
	{CoreID: "CORE-0266", API: "E2EEService.VerifySession", CoreSource: "service_legacy.go:125", Transport: "deprecated", Cmd: 0, Disposition: e2eeAPIDeprecatedNoPCEndpnt, AppCaller: "none (deprecated ErrUnsupportedOperation)", Evidence: "No PC REST endpoint; PC uses WS INIT_SESSION (cmd 543, compact-app-pc.pretty.js:605032). See E2EE-DELTA-04."},
}

// e2eeTransport abstracts all 39 active E2EEService methods plus GroupService.ListE2EE
// so e2eeRouter works identically against *zalo.Client and offline mock transports.
type e2eeTransport interface {
	// 15 Personal 1-1 REST methods
	SendMessage(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SendSticker(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SendLink(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	Quote(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SendPhoto(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SendFile(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SendContact(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	Undo(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	MultiUndo(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	Delete(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	DeleteConversation(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SendGIF(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	Forward(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	MarkDelivered(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	MarkSeen(ctx context.Context, payload map[string]any) (json.RawMessage, error)

	// 16 Group REST methods
	GroupSendMessage(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupSendSticker(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupSendLink(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupQuote(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupSendPhoto(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupSendFile(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupSendContact(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupUndo(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupMultiUndo(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupDelete(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupDeleteConversation(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupMention(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupForward(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupSendGIF(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupMarkDelivered(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupMarkSeen(ctx context.Context, payload map[string]any) (json.RawMessage, error)

	// 8 Signal/WS methods
	GetKey(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	MGetKey(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SubmitKey(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SubmitPreKeys(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GetKeyID(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	CheckCompatible(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	CheckGroupCompatible(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	SendWSSignal(ctx context.Context, cmd uint16, subCmd uint8, payload any) error

	// Companion GroupService discovery method (CORE-0351)
	ListE2EE(ctx context.Context) (json.RawMessage, error)
}

// zaloE2EEClientTransport adapts *zalo.Client to e2eeTransport, giving every
// active E2EEService method and GroupService.ListE2EE a concrete verified caller.
type zaloE2EEClientTransport struct {
	c *zalo.Client
}

func newZaloE2EETransport(c *zalo.Client) e2eeTransport {
	if c == nil {
		return nil
	}
	return zaloE2EEClientTransport{c: c}
}

func (t zaloE2EEClientTransport) ready() (*zalo.E2EEService, error) {
	if t.c == nil || t.c.E2EE == nil {
		return nil, errE2EETransportMissing
	}
	return t.c.E2EE, nil
}

func (t zaloE2EEClientTransport) SendMessage(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SendMessage(ctx, p)
}
func (t zaloE2EEClientTransport) SendSticker(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SendSticker(ctx, p)
}
func (t zaloE2EEClientTransport) SendLink(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SendLink(ctx, p)
}
func (t zaloE2EEClientTransport) Quote(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.Quote(ctx, p)
}
func (t zaloE2EEClientTransport) SendPhoto(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SendPhoto(ctx, p)
}
func (t zaloE2EEClientTransport) SendFile(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SendFile(ctx, p)
}
func (t zaloE2EEClientTransport) SendContact(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SendContact(ctx, p)
}
func (t zaloE2EEClientTransport) Undo(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.Undo(ctx, p)
}
func (t zaloE2EEClientTransport) MultiUndo(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.MultiUndo(ctx, p)
}
func (t zaloE2EEClientTransport) Delete(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.Delete(ctx, p)
}
func (t zaloE2EEClientTransport) DeleteConversation(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.DeleteConversation(ctx, p)
}
func (t zaloE2EEClientTransport) SendGIF(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SendGIF(ctx, p)
}
func (t zaloE2EEClientTransport) Forward(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.Forward(ctx, p)
}
func (t zaloE2EEClientTransport) MarkDelivered(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.MarkDelivered(ctx, p)
}
func (t zaloE2EEClientTransport) MarkSeen(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.MarkSeen(ctx, p)
}
func (t zaloE2EEClientTransport) GroupSendMessage(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupSendMessage(ctx, p)
}
func (t zaloE2EEClientTransport) GroupSendSticker(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupSendSticker(ctx, p)
}
func (t zaloE2EEClientTransport) GroupSendLink(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupSendLink(ctx, p)
}
func (t zaloE2EEClientTransport) GroupQuote(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupQuote(ctx, p)
}
func (t zaloE2EEClientTransport) GroupSendPhoto(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupSendPhoto(ctx, p)
}
func (t zaloE2EEClientTransport) GroupSendFile(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupSendFile(ctx, p)
}
func (t zaloE2EEClientTransport) GroupSendContact(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupSendContact(ctx, p)
}
func (t zaloE2EEClientTransport) GroupUndo(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupUndo(ctx, p)
}
func (t zaloE2EEClientTransport) GroupMultiUndo(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupMultiUndo(ctx, p)
}
func (t zaloE2EEClientTransport) GroupDelete(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupDelete(ctx, p)
}
func (t zaloE2EEClientTransport) GroupDeleteConversation(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupDeleteConversation(ctx, p)
}
func (t zaloE2EEClientTransport) GroupMention(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupMention(ctx, p)
}
func (t zaloE2EEClientTransport) GroupForward(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupForward(ctx, p)
}
func (t zaloE2EEClientTransport) GroupSendGIF(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupSendGIF(ctx, p)
}
func (t zaloE2EEClientTransport) GroupMarkDelivered(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupMarkDelivered(ctx, p)
}
func (t zaloE2EEClientTransport) GroupMarkSeen(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GroupMarkSeen(ctx, p)
}
func (t zaloE2EEClientTransport) GetKey(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GetKey(ctx, p)
}
func (t zaloE2EEClientTransport) MGetKey(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.MGetKey(ctx, p)
}
func (t zaloE2EEClientTransport) SubmitKey(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SubmitKey(ctx, p)
}
func (t zaloE2EEClientTransport) SubmitPreKeys(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.SubmitPreKeys(ctx, p)
}
func (t zaloE2EEClientTransport) GetKeyID(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.GetKeyID(ctx, p)
}
func (t zaloE2EEClientTransport) CheckCompatible(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.CheckCompatible(ctx, p)
}
func (t zaloE2EEClientTransport) CheckGroupCompatible(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	s, err := t.ready()
	if err != nil {
		return nil, err
	}
	return s.CheckGroupCompatible(ctx, p)
}
func (t zaloE2EEClientTransport) SendWSSignal(ctx context.Context, cmd uint16, subCmd uint8, payload any) error {
	s, err := t.ready()
	if err != nil {
		return err
	}
	return s.SendWSSignal(ctx, cmd, subCmd, payload)
}
func (t zaloE2EEClientTransport) ListE2EE(ctx context.Context) (json.RawMessage, error) {
	if t.c == nil || t.c.Group == nil {
		return nil, errE2EETransportMissing
	}
	return t.c.Group.ListE2EE(ctx)
}

// e2eeCryptoProvider decouples the router from any specific Signal library.
// A nil provider (or one reporting e2eeCompatIncompatibleKDF / e2eeCompatUnverified)
// guarantees fail-closed E2EE behavior without faking Zalo PC compatibility.
type e2eeCryptoProvider interface {
	Compatibility() e2eeCipherCompatibility
	DurableStore() bool
	EncryptOutbound(ctx context.Context, req e2eeOutboundReq) (map[string]any, error)
	PrepareReceipt(ctx context.Context, threadID model.ID, direct bool, seen bool, items []receiptMessage) (map[string]any, error)
	RotateGroupSenderKey(ctx context.Context, groupID model.ID, members []model.ID) (uint32, error)
	BuildBundlePayload(ctx context.Context) (map[string]any, error)
	BuildPreKeysPayload(ctx context.Context, count int) (map[string]any, error)
}

type e2eeCapability struct {
	Compatibility            e2eeCipherCompatibility
	PersonalReady            bool
	GroupReady               bool
	DurableStore             bool
	PublishKeysAllowed       bool
	UpstreamGroupDeactivated bool
	UserStatus               string
	ProtocolDeltas           []e2eeProtocolDelta
}

type e2eePeerDevice struct {
	UID      model.ID
	DeviceID uint32
}

type e2eeDeviceSession struct {
	DeviceID       uint32
	Established    bool
	RegistrationID uint32
	SessionTS      int64
	Stale          bool
	StaleTS        int64
	DelSSTS        int64
	WaitingAck     bool
	LastAckFailed  bool
	Inactive       bool
}

type e2eeSenderKeyMeta struct {
	KeyID      uint32
	ReceivedTS int64
	Stale      bool
	StaleTS    int64
}

type e2eeThreadState struct {
	ThreadID model.ID
	WireID   string
	Kind     e2eeThreadKind
	Status   e2eeThreadStatus

	// Personal 1-1 tracking
	Devices       map[uint32]*e2eeDeviceSession
	WaitingAck    bool
	LastInitTS    int64
	LastEnableTS  int64
	LastDisableTS int64

	// Group Sender-Key tracking
	SelfSenderKeyReady bool
	SelfSenderKeyID    uint32
	SelfSenderKeyEpoch uint64
	RotationRequired   bool
	RotationReason     string
	NeedsDistribution  map[model.ID]map[uint32]uint8
	MemberSenderKeys   map[e2eePeerDevice]*e2eeSenderKeyMeta
	KnownMembers       map[model.ID]bool
	SelfLeft           bool
	DowngradedAt       int64

	// Diagnostics & UI-facing banner
	LastError     error
	LastErrorCode int
	LastErrorAt   int64
	UserBanner    string
}

type e2eeThreadSnapshot struct {
	ThreadID           model.ID
	WireID             string
	Kind               e2eeThreadKind
	Status             e2eeThreadStatus
	IsE2EE             bool
	CanSendPlaintext   bool
	CanSendE2EE        bool
	WaitingAck         bool
	SelfSenderKeyReady bool
	SelfSenderKeyID    uint32
	SelfSenderKeyEpoch uint64
	RotationRequired   bool
	RotationReason     string
	PendingDistribCnt  int
	SelfLeft           bool
	StaleDeviceCount   int
	UserBanner         string
	LastError          error
	LastErrorCode      int
}

type e2eeOutboundReq struct {
	Action     string // send, quote, link, sticker, gif, photo, file, contact, mention, forward, undo, multi_undo, delete, delete_conv
	ThreadID   model.ID
	Direct     bool
	ClientID   string
	Text       string
	Payload    map[string]any // optional caller-supplied pre-encrypted or control payload
	HasQuote   bool
	HasMention bool
}

type e2eeRouteDecision struct {
	Route      e2eeRouteKind
	Status     e2eeThreadStatus
	UserBanner string
	Reason     string
}

type e2eeBundleFetchOpts struct {
	IsReInit      bool
	MsgInfoNoti   bool
	IsAutoUpgrade bool
}

type e2eeKeyRegistration struct {
	Registered bool
	KeyID      *uint32
	SubmitTS   *int64
}

type e2eeCompatDevice struct {
	UID      model.ID
	DeviceID uint32
}

type e2eeIncompatibleEntry struct {
	UID      model.ID
	DeviceID uint32
	ErrCode  int
}

type e2eeCompatibilityResult struct {
	Compatible   []e2eeCompatDevice
	Incompatible []e2eeIncompatibleEntry
	ErrorCode    int
	ErrorKey     string
}

type e2eePeerBundle struct {
	UID      model.ID
	DeviceID uint32
	RegID    uint32
	Identity []byte
	SignedID uint32
	Signed   []byte
	Sig      []byte
	OneTime  []e2eePublicKey
}

type e2eePublicKey struct {
	ID  uint32 `json:"id"`
	Key []byte `json:"key"`
}

type e2eeSignalOutcome struct {
	Cmd                   uint16
	Handled               bool
	AffectedThreads       []model.ID
	PendingOpKeyReplenish bool
	PendingBundleRefresh  bool
	SubdeviceUnsupported  bool
	NeedsSessionAck       []e2eeSessionAckItem
	RotationTriggered     bool
	IgnoredStale          bool
	Err                   error
}

type e2eeSessionAckItem struct {
	GID      string `json:"gid"`
	Cmd      uint16 `json:"cmd"`
	SubCmd   uint8  `json:"subCmd"`
	SID      string `json:"sid"`
	DeviceID uint32 `json:"deviceId"`
}

type e2eeMemberChangeOutcome struct {
	ThreadID             model.ID
	TrackedE2EE          bool
	RotationTriggered    bool
	SelfLeft             bool
	DistributionQueued   int
	ClearedMemberDevices int
	IgnoredStale         bool
}

// e2eeRouter owns per-conversation E2EE capability & session routing state,
// enforcing strict no-downgrade, no-plain-archive, no-plain-receipt, and
// no-accidental-key-publish invariants.
type e2eeRouter struct {
	mu                    sync.RWMutex
	selfID                model.ID
	deviceID              uint32
	transport             e2eeTransport
	crypto                e2eeCryptoProvider
	allowKeyPublish       bool
	now                   func() int64
	lastInitTS            int64
	pendingOpKeyReplenish bool
	pendingBundleRefresh  bool
	subdeviceUnsupported  bool
	threads               map[model.ID]*e2eeThreadState
	onStateChange         func(e2eeThreadSnapshot)
}

func newE2EERouter(selfID model.ID, transport e2eeTransport, crypto e2eeCryptoProvider) *e2eeRouter {
	return &e2eeRouter{
		selfID:    selfID,
		deviceID:  e2eeDevicePC,
		transport: transport,
		crypto:    crypto,
		now:       func() int64 { return time.Now().UnixMilli() },
		threads:   make(map[model.ID]*e2eeThreadState),
	}
}

func (r *e2eeRouter) SetAllowKeyPublish(allow bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.allowKeyPublish = allow
	r.mu.Unlock()
}

func (r *e2eeRouter) SetLastInitTS(ts int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if ts > r.lastInitTS {
		r.lastInitTS = ts
	}
	r.mu.Unlock()
}

func (r *e2eeRouter) SetOnStateChange(fn func(e2eeThreadSnapshot)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.onStateChange = fn
	r.mu.Unlock()
}

func (r *e2eeRouter) Capability() e2eeCapability {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.capabilityLocked()
}

func (r *e2eeRouter) capabilityLocked() e2eeCapability {
	compat := e2eeCompatIncompatibleKDF
	durable := false
	if r.crypto != nil {
		compat = r.crypto.Compatibility()
		durable = r.crypto.DurableStore()
	}
	verified := compat == e2eeCompatPCVerified
	cap := e2eeCapability{
		Compatibility:            compat,
		PersonalReady:            verified,
		GroupReady:               verified,
		DurableStore:             durable,
		PublishKeysAllowed:       verified && durable && r.allowKeyPublish,
		UpstreamGroupDeactivated: e2eeUpstreamPCGroupDeactivated,
		ProtocolDeltas:           slices.Clone(e2eeKnownProtocolDeltas),
	}
	switch compat {
	case e2eeCompatPCVerified:
		if !durable {
			cap.UserStatus = "Đã nạp bộ mã hóa E2EE tương thích PC nhưng chưa có kho khóa bền vững — chặn công bố khóa."
		} else {
			cap.UserStatus = "E2EE tương thích Zalo PC đã sẵn sàng."
		}
	case e2eeCompatIncompatibleKDF:
		cap.UserStatus = "Mã hóa đầu cuối chưa sẵn sàng gửi/nhận trên thiết bị này. Đã bật khóa bảo vệ không hạ cấp tin nhắn."
	default:
		cap.UserStatus = "Mã hóa đầu cuối chưa sẵn sàng trên thiết bị này. Đã bật khóa bảo vệ không hạ cấp tin nhắn."
	}
	return cap
}

// e2eeCanonicalThread normalizes direct ("u<uid>") vs group ("<gid>") thread IDs
// while preserving arbitrary-length >2^53 numeric IDs as strings.
func e2eeCanonicalThread(id model.ID, isGroup bool) (thread model.ID, direct bool, wireID string, ok bool) {
	raw := strings.TrimSpace(id.String())
	if raw == "" || raw == "0" {
		return "", false, "", false
	}
	if strings.HasPrefix(raw, "u") {
		if isGroup {
			return "", false, "", false
		}
		bare := strings.TrimPrefix(raw, "u")
		if !isNumericE2EEID(bare) {
			return "", false, "", false
		}
		return model.ID("u" + bare), true, bare, true
	}
	if strings.HasPrefix(raw, "g") {
		bare := strings.TrimPrefix(raw, "g")
		if !isNumericE2EEID(bare) {
			return "", false, "", false
		}
		return model.ID(bare), false, bare, true
	}
	if !isNumericE2EEID(raw) {
		return "", false, "", false
	}
	if isGroup {
		return model.ID(raw), false, raw, true
	}
	return model.ID("u" + raw), true, raw, true
}

func isNumericE2EEID(s string) bool {
	if s == "" || s == "0" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func e2eeSignalAddressName(uid model.ID, deviceID uint32) string {
	bare := strings.TrimPrefix(strings.TrimSpace(uid.String()), "u")
	return bare + "_" + strconv.FormatUint(uint64(deviceID), 10)
}

func (r *e2eeRouter) hasVerifiedCryptoLocked() bool {
	return r.crypto != nil && r.crypto.Compatibility() == e2eeCompatPCVerified
}

func (r *e2eeRouter) ensureThreadLocked(thread model.ID, wireID string, kind e2eeThreadKind) *e2eeThreadState {
	st, ok := r.threads[thread]
	if ok {
		return st
	}
	st = &e2eeThreadState{
		ThreadID:          thread,
		WireID:            wireID,
		Kind:              kind,
		Status:            e2eeStatusOff,
		Devices:           make(map[uint32]*e2eeDeviceSession),
		NeedsDistribution: make(map[model.ID]map[uint32]uint8),
		MemberSenderKeys:  make(map[e2eePeerDevice]*e2eeSenderKeyMeta),
		KnownMembers:      make(map[model.ID]bool),
	}
	r.threads[thread] = st
	return st
}

func (r *e2eeRouter) refreshStatusAndBannerLocked(st *e2eeThreadState) {
	if st == nil || st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
		if st != nil && st.Status == e2eeStatusDisabled {
			st.UserBanner = "Mã hóa đầu cuối đã được tắt theo xác nhận từ máy chủ."
		}
		return
	}
	if st.Kind == e2eeKindGroup && st.SelfLeft {
		st.UserBanner = "Bạn đã rời khỏi nhóm E2EE này. Không thể gửi tin."
		return
	}
	if !r.hasVerifiedCryptoLocked() {
		st.Status = e2eeStatusUnsupportedWire
		if st.Kind == e2eeKindGroup {
			if st.RotationRequired {
				st.UserBanner = "Nhóm mã hóa đầu cuối (E2EE) cần xoay khóa do thay đổi thành viên và chưa có bộ mã hóa tương thích Zalo PC — đã chặn gửi bản rõ."
			} else {
				st.UserBanner = "Nhóm mã hóa đầu cuối (E2EE) — chưa hỗ trợ khóa tương thích Zalo PC, đã chặn gửi bản rõ để bảo vệ quyền riêng tư."
			}
		} else {
			st.UserBanner = "Hội thoại mã hóa đầu cuối (E2EE) — chưa hỗ trợ khóa tương thích Zalo PC, đã chặn gửi bản rõ để bảo vệ quyền riêng tư."
		}
		return
	}
	if st.Kind == e2eeKindGroup {
		if st.RotationRequired {
			st.Status = e2eeStatusNeedsKeyRotation
			st.UserBanner = "Cần xoay khóa nhóm E2EE trước khi gửi tin (" + st.RotationReason + ")."
			return
		}
		if len(st.NeedsDistribution) > 0 {
			st.Status = e2eeStatusNeedsSessionReinit
			st.UserBanner = "Đang chờ phân phối Sender Key tới thành viên/thiết bị mới trong nhóm E2EE."
			return
		}
		if st.SelfSenderKeyReady {
			st.Status = e2eeStatusReady
			st.UserBanner = "Nhóm đã được mã hóa đầu cuối (E2EE)."
			return
		}
		st.Status = e2eeStatusDetected
		st.UserBanner = "Nhóm E2EE chưa khởi tạo Sender Key cục bộ."
		return
	}
	// Personal 1-1 thread with verified crypto
	if st.WaitingAck {
		st.Status = e2eeStatusUpgrading
		st.UserBanner = "Đang thiết lập phiên mã hóa đầu cuối (chờ ACK từ thiết bị đối tác)..."
		return
	}
	established := 0
	stale := 0
	for _, d := range st.Devices {
		if d.Stale {
			stale++
		} else if d.Established {
			established++
		}
	}
	if stale > 0 {
		st.Status = e2eeStatusNeedsSessionReinit
		st.UserBanner = "Phiên E2EE với thiết bị đối tác đã cũ/lệch khóa, cần thiết lập lại trước khi gửi."
		return
	}
	if established > 0 {
		st.Status = e2eeStatusReady
		st.UserBanner = "Hội thoại đã được mã hóa đầu cuối (E2EE)."
		return
	}
	st.Status = e2eeStatusDetected
	st.UserBanner = "Hội thoại E2EE chưa có phiên khóa sẵn sàng."
}

func (r *e2eeRouter) snapshotLocked(st *e2eeThreadState) e2eeThreadSnapshot {
	isE2EE := st.Status != e2eeStatusOff && st.Status != e2eeStatusDisabled
	staleCount := 0
	for _, d := range st.Devices {
		if d.Stale {
			staleCount++
		}
	}
	pendingDistrib := 0
	for _, devs := range st.NeedsDistribution {
		pendingDistrib += len(devs)
	}
	canSendE2EE := isE2EE && r.hasVerifiedCryptoLocked() && st.Status == e2eeStatusReady && !st.RotationRequired && !st.SelfLeft
	return e2eeThreadSnapshot{
		ThreadID:           st.ThreadID,
		WireID:             st.WireID,
		Kind:               st.Kind,
		Status:             st.Status,
		IsE2EE:             isE2EE,
		CanSendPlaintext:   !isE2EE,
		CanSendE2EE:        canSendE2EE,
		WaitingAck:         st.WaitingAck,
		SelfSenderKeyReady: st.SelfSenderKeyReady,
		SelfSenderKeyID:    st.SelfSenderKeyID,
		SelfSenderKeyEpoch: st.SelfSenderKeyEpoch,
		RotationRequired:   st.RotationRequired,
		RotationReason:     st.RotationReason,
		PendingDistribCnt:  pendingDistrib,
		SelfLeft:           st.SelfLeft,
		StaleDeviceCount:   staleCount,
		UserBanner:         st.UserBanner,
		LastError:          st.LastError,
		LastErrorCode:      st.LastErrorCode,
	}
}

func (r *e2eeRouter) notifyLocked(st *e2eeThreadState) (func(e2eeThreadSnapshot), e2eeThreadSnapshot) {
	if st == nil {
		return nil, e2eeThreadSnapshot{}
	}
	return r.onStateChange, r.snapshotLocked(st)
}

// IsE2EE reports whether the conversation is currently locked to E2EE.
// Unknown threads return false; confirmed E2EE threads remain true until an explicit,
// non-stale server DISABLE_E2EE (580) or DOWNGRADE_E2EE_GROUP (582) signal arrives.
func (r *e2eeRouter) IsE2EE(threadID model.ID) bool {
	if r == nil {
		return false
	}
	key, _, ok := r.resolveKnownKey(threadID)
	if !ok {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	st := r.threads[key]
	return st != nil && st.Status != e2eeStatusOff && st.Status != e2eeStatusDisabled
}

func (r *e2eeRouter) resolveKnownKey(id model.ID) (model.ID, e2eeThreadKind, bool) {
	raw := strings.TrimSpace(id.String())
	if raw == "" || raw == "0" {
		return "", 0, false
	}
	if strings.HasPrefix(raw, "u") {
		if k, _, _, ok := e2eeCanonicalThread(id, false); ok {
			return k, e2eeKindPersonal, true
		}
		return "", 0, false
	}
	if strings.HasPrefix(raw, "g") {
		if k, _, _, ok := e2eeCanonicalThread(id, true); ok {
			return k, e2eeKindGroup, true
		}
		return "", 0, false
	}
	if isNumericE2EEID(raw) {
		return model.ID(raw), e2eeKindGroup, true
	}
	return "", 0, false
}

// State returns a thread-safe snapshot of a conversation's E2EE state.
func (r *e2eeRouter) State(threadID model.ID, isGroup bool) (e2eeThreadSnapshot, bool) {
	if r == nil {
		return e2eeThreadSnapshot{}, false
	}
	key, _, _, ok := e2eeCanonicalThread(threadID, isGroup)
	if !ok {
		return e2eeThreadSnapshot{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	st, exists := r.threads[key]
	if !exists {
		return e2eeThreadSnapshot{
			ThreadID:         key,
			Kind:             kindFromBool(isGroup),
			Status:           e2eeStatusOff,
			CanSendPlaintext: true,
		}, false
	}
	return r.snapshotLocked(st), true
}

func kindFromBool(isGroup bool) e2eeThreadKind {
	if isGroup {
		return e2eeKindGroup
	}
	return e2eeKindPersonal
}

// MarkConversationE2EE marks a personal or group conversation as E2EE-enabled.
func (r *e2eeRouter) MarkConversationE2EE(threadID model.ID, isGroup bool, ts int64) (e2eeThreadSnapshot, error) {
	if r == nil {
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	key, _, wireID, ok := e2eeCanonicalThread(threadID, isGroup)
	if !ok {
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	if ts <= 0 {
		ts = r.now()
	}
	r.mu.Lock()
	st := r.ensureThreadLocked(key, wireID, kindFromBool(isGroup))
	if ts > st.LastEnableTS {
		st.LastEnableTS = ts
	}
	if st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
		st.Status = e2eeStatusDetected
	}
	r.refreshStatusAndBannerLocked(st)
	cb, snap := r.notifyLocked(st)
	r.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
	return snap, nil
}

// MarkPersonalSessionEstablished records an established pairwise device session
// (used after verified Signal handshake completion or in offline fixtures).
func (r *e2eeRouter) MarkPersonalSessionEstablished(peerUID model.ID, deviceID uint32, regID uint32, ts int64) (e2eeThreadSnapshot, error) {
	if r == nil {
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	key, _, wireID, ok := e2eeCanonicalThread(peerUID, false)
	if !ok {
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	if ts <= 0 {
		ts = r.now()
	}
	r.mu.Lock()
	st := r.ensureThreadLocked(key, wireID, e2eeKindPersonal)
	if ts > st.LastEnableTS {
		st.LastEnableTS = ts
	}
	if st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
		st.Status = e2eeStatusDetected
	}
	dev := st.Devices[deviceID]
	if dev == nil {
		dev = &e2eeDeviceSession{DeviceID: deviceID}
		st.Devices[deviceID] = dev
	}
	dev.Established = true
	dev.RegistrationID = regID
	dev.SessionTS = ts
	dev.Stale = false
	dev.WaitingAck = false
	dev.LastAckFailed = false
	st.WaitingAck = false
	r.refreshStatusAndBannerLocked(st)
	cb, snap := r.notifyLocked(st)
	r.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
	return snap, nil
}

// MarkGroupSenderKeyEstablished records an initialized local group sender key
// and known group membership (used after verified distribution or offline fixtures).
func (r *e2eeRouter) MarkGroupSenderKeyEstablished(groupID model.ID, keyID uint32, members []model.ID, ts int64) (e2eeThreadSnapshot, error) {
	if r == nil {
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	key, _, wireID, ok := e2eeCanonicalThread(groupID, true)
	if !ok {
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	if ts <= 0 {
		ts = r.now()
	}
	r.mu.Lock()
	st := r.ensureThreadLocked(key, wireID, e2eeKindGroup)
	if ts > st.LastEnableTS {
		st.LastEnableTS = ts
	}
	st.SelfLeft = false
	st.SelfSenderKeyReady = true
	st.SelfSenderKeyID = keyID
	if st.SelfSenderKeyEpoch == 0 {
		st.SelfSenderKeyEpoch = 1
	}
	st.RotationRequired = false
	st.RotationReason = ""
	clear(st.NeedsDistribution)
	for _, m := range members {
		bare := model.ID(strings.TrimPrefix(strings.TrimSpace(m.String()), "u"))
		if isNumericE2EEID(bare.String()) {
			st.KnownMembers[bare] = true
		}
	}
	if st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
		st.Status = e2eeStatusDetected
	}
	r.refreshStatusAndBannerLocked(st)
	cb, snap := r.notifyLocked(st)
	r.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
	return snap, nil
}

// ObserveIncomingMessage detects E2EE conversations automatically from incoming
// messages (e.g., WS cmd 551/552 setting msg.IsE2EE=true). Receiving a non-E2EE
// message on an already-E2EE thread NEVER silently downgrades the thread.
func (r *e2eeRouter) ObserveIncomingMessage(threadID model.ID, isGroup bool, msg model.Message) {
	if r == nil || !msg.IsE2EE {
		return
	}
	ts := msg.TimestampMS
	if ts <= 0 {
		ts = r.now()
	}
	_, _ = r.MarkConversationE2EE(threadID, isGroup, ts)
}

// CanSendPlaintext enforces the strict NO-DOWNGRADE invariant.
// Returns true ONLY when the conversation is NOT E2EE.
func (r *e2eeRouter) CanSendPlaintext(threadID model.ID, isGroup bool) bool {
	if r == nil {
		return true
	}
	key, _, _, ok := e2eeCanonicalThread(threadID, isGroup)
	if !ok {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	st := r.threads[key]
	return st == nil || st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled
}

// RouteSend decides whether an outbound action must go through plaintext,
// E2EE, or be strictly blocked. It NEVER downgrades an E2EE thread to plaintext.
func (r *e2eeRouter) RouteSend(threadID model.ID, isGroup bool) (e2eeRouteDecision, error) {
	if r == nil {
		return e2eeRouteDecision{Route: e2eeRoutePlaintext, Status: e2eeStatusOff}, nil
	}
	key, _, _, ok := e2eeCanonicalThread(threadID, isGroup)
	if !ok {
		return e2eeRouteDecision{Route: e2eeRouteBlocked, Reason: "invalid_thread"}, errE2EEInvalidThread
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	st := r.threads[key]
	if st == nil || st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
		return e2eeRouteDecision{Route: e2eeRoutePlaintext, Status: e2eeStatusOff}, nil
	}
	if st.Kind == e2eeKindGroup && st.SelfLeft {
		return e2eeRouteDecision{
			Route:      e2eeRouteBlocked,
			Status:     st.Status,
			UserBanner: st.UserBanner,
			Reason:     "group_left",
		}, fmt.Errorf("%w: %w", errE2EEDowngradeBlocked, errE2EEGroupLeft)
	}
	if !r.hasVerifiedCryptoLocked() {
		return e2eeRouteDecision{
			Route:      e2eeRouteBlocked,
			Status:     e2eeStatusUnsupportedWire,
			UserBanner: st.UserBanner,
			Reason:     "incompatible_or_unverified_wire_cipher",
		}, fmt.Errorf("%w: %w", errE2EEDowngradeBlocked, errE2EEUnsupportedWire)
	}
	if st.Kind == e2eeKindGroup && st.RotationRequired {
		return e2eeRouteDecision{
			Route:      e2eeRouteBlocked,
			Status:     e2eeStatusNeedsKeyRotation,
			UserBanner: st.UserBanner,
			Reason:     "sender_key_rotation_required:" + st.RotationReason,
		}, fmt.Errorf("%w: %w", errE2EEDowngradeBlocked, errE2EEKeyRotationRequired)
	}
	if st.Status != e2eeStatusReady {
		return e2eeRouteDecision{
			Route:      e2eeRouteBlocked,
			Status:     st.Status,
			UserBanner: st.UserBanner,
			Reason:     "session_not_ready:" + st.Status.String(),
		}, fmt.Errorf("%w: %w", errE2EEDowngradeBlocked, errE2EESessionNotReady)
	}
	return e2eeRouteDecision{
		Route:      e2eeRouteE2EE,
		Status:     st.Status,
		UserBanner: st.UserBanner,
	}, nil
}

// CheckOperation evaluates a zalo-go sync operation against the E2EE router.
// Any outbound mutation on an E2EE conversation is prevented from falling back
// to plaintext MessageService / GroupService endpoints.
func (r *e2eeRouter) CheckOperation(op operation) (e2eeRouteDecision, error) {
	return r.RouteSend(op.id, !op.direct)
}

// DispatchOutbound routes an E2EE conversation's outbound message or message-control
// action exclusively to the matching E2EEService REST endpoint.
// It refuses non-E2EE threads (caller must handle plaintext explicitly) and NEVER
// downgrades an E2EE thread to plaintext when crypto or transport fails.
func (r *e2eeRouter) DispatchOutbound(ctx context.Context, req e2eeOutboundReq) (json.RawMessage, error) {
	if r == nil {
		return nil, errE2EETransportMissing
	}
	isGroup := !req.Direct
	decision, err := r.RouteSend(req.ThreadID, isGroup)
	if err != nil {
		return nil, err
	}
	if decision.Route != e2eeRouteE2EE {
		return nil, errors.New("e2ee: DispatchOutbound called for non-E2EE conversation")
	}
	r.mu.RLock()
	transport := r.transport
	crypto := r.crypto
	r.mu.RUnlock()
	if transport == nil {
		return nil, fmt.Errorf("%w: %w", errE2EEDowngradeBlocked, errE2EETransportMissing)
	}
	if crypto == nil || crypto.Compatibility() != e2eeCompatPCVerified {
		return nil, fmt.Errorf("%w: %w", errE2EEDowngradeBlocked, errE2EEUnsupportedWire)
	}
	payload, err := crypto.EncryptOutbound(ctx, req)
	if err != nil {
		r.recordThreadError(req.ThreadID, isGroup, err, 0)
		return nil, fmt.Errorf("%w: %w", errE2EEDowngradeBlocked, err)
	}
	if len(payload) == 0 {
		err = errE2EEInvalidPayload
		r.recordThreadError(req.ThreadID, isGroup, err, 0)
		return nil, fmt.Errorf("%w: %w", errE2EEDowngradeBlocked, err)
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "send" {
		if req.HasQuote {
			action = "quote"
		} else if !req.Direct && req.HasMention {
			action = "mention"
		}
	}
	var raw json.RawMessage
	if req.Direct {
		switch action {
		case "send":
			raw, err = transport.SendMessage(ctx, payload)
		case "sticker":
			raw, err = transport.SendSticker(ctx, payload)
		case "link":
			raw, err = transport.SendLink(ctx, payload)
		case "quote":
			raw, err = transport.Quote(ctx, payload)
		case "photo":
			raw, err = transport.SendPhoto(ctx, payload)
		case "file":
			raw, err = transport.SendFile(ctx, payload)
		case "contact":
			raw, err = transport.SendContact(ctx, payload)
		case "undo":
			raw, err = transport.Undo(ctx, payload)
		case "multi_undo":
			raw, err = transport.MultiUndo(ctx, payload)
		case "delete":
			raw, err = transport.Delete(ctx, payload)
		case "delete_conv":
			raw, err = transport.DeleteConversation(ctx, payload)
		case "gif":
			raw, err = transport.SendGIF(ctx, payload)
		case "forward":
			raw, err = transport.Forward(ctx, payload)
		default:
			return nil, fmt.Errorf("%w: direct action %q", errE2EEUnsupportedAction, action)
		}
	} else {
		switch action {
		case "send":
			raw, err = transport.GroupSendMessage(ctx, payload)
		case "sticker":
			raw, err = transport.GroupSendSticker(ctx, payload)
		case "link":
			raw, err = transport.GroupSendLink(ctx, payload)
		case "quote":
			raw, err = transport.GroupQuote(ctx, payload)
		case "photo":
			raw, err = transport.GroupSendPhoto(ctx, payload)
		case "file":
			raw, err = transport.GroupSendFile(ctx, payload)
		case "contact":
			raw, err = transport.GroupSendContact(ctx, payload)
		case "undo":
			raw, err = transport.GroupUndo(ctx, payload)
		case "multi_undo":
			raw, err = transport.GroupMultiUndo(ctx, payload)
		case "delete":
			raw, err = transport.GroupDelete(ctx, payload)
		case "delete_conv":
			raw, err = transport.GroupDeleteConversation(ctx, payload)
		case "mention":
			raw, err = transport.GroupMention(ctx, payload)
		case "forward":
			raw, err = transport.GroupForward(ctx, payload)
		case "gif":
			raw, err = transport.GroupSendGIF(ctx, payload)
		default:
			return nil, fmt.Errorf("%w: group action %q", errE2EEUnsupportedAction, action)
		}
	}
	if err != nil {
		r.recordThreadError(req.ThreadID, isGroup, err, 0)
		return nil, err
	}
	return raw, nil
}

// AllowPlainArchive enforces the strict NO-PLAIN-ARCHIVE invariant:
// NEVER persist E2EE or decrypted E2EE content into the plain SQLite history archive.
func (r *e2eeRouter) AllowPlainArchive(threadID model.ID, msg inbox.Message, wireIsE2EE bool) bool {
	if wireIsE2EE || msg.Transient {
		return false
	}
	if e2eeMessageHasSensitiveMarker(msg) {
		return false
	}
	if r != nil && r.IsE2EE(threadID) {
		return false
	}
	return true
}

// ShouldSuppressNotification returns true when an E2EE conversation is in a wait,
// upgrading, reinit, key-rotation, or unsupported-wire state so desktop notifications
// never display raw ciphertext or incomplete wait-state banners (matching Zalo PC
// compact-app-pc.pretty.js:737140-737451).
func (r *e2eeRouter) ShouldSuppressNotification(threadID model.ID, isGroup bool) bool {
	if r == nil {
		return false
	}
	key, _, _, ok := e2eeCanonicalThread(threadID, isGroup)
	if !ok {
		return false
	}
	r.mu.RLock()
	st := r.threads[key]
	if st == nil {
		r.mu.RUnlock()
		return false
	}
	status := st.Status
	r.mu.RUnlock()
	switch status {
	case e2eeStatusDetected,
		e2eeStatusUpgrading,
		e2eeStatusNeedsKeyRotation,
		e2eeStatusNeedsSessionReinit,
		e2eeStatusUnsupportedWire:
		return true
	default:
		return false
	}
}

func e2eeMessageHasSensitiveMarker(msg inbox.Message) bool {
	return strings.Contains(msg.Text, "e2esession=") ||
		strings.Contains(msg.Thumb, "e2esession=") ||
		strings.Contains(msg.Extra, "e2esession=")
}

// SanitizeForInbox guarantees that any message belonging to an E2EE conversation
// (or flagged wireIsE2EE) is marked Transient=true before entering inbox.Store,
// preventing inbox.Store's Sink from ever writing it to SQLite archive.
func (r *e2eeRouter) SanitizeForInbox(threadID model.ID, msg *inbox.Message, wireIsE2EE bool) {
	if msg == nil {
		return
	}
	if !r.AllowPlainArchive(threadID, *msg, wireIsE2EE) {
		msg.Transient = true
	}
}

// SafeArchivePut writes msg into the SQLite history archive ONLY if AllowPlainArchive approves.
// On any E2EE thread or E2EE-flagged message it refuses and returns errE2EEPlainArchiveBlocked.
func (r *e2eeRouter) SafeArchivePut(a *archive, threadID model.ID, msg inbox.Message, wireIsE2EE bool) error {
	if !r.AllowPlainArchive(threadID, msg, wireIsE2EE) {
		return errE2EEPlainArchiveBlocked
	}
	if a != nil {
		a.Put(threadID, msg)
	}
	return nil
}

// RouteReceipt enforces the strict NO-PLAINTEXT-RECEIPT invariant:
// NEVER emit normal MessageService.MarkSeenV2 / GroupService.MarkSeenV2 (or MarkDeliveredV2)
// for an E2EE thread or E2EE-flagged message.
func (r *e2eeRouter) RouteReceipt(threadID model.ID, isGroup bool, wireIsE2EE bool) (e2eeRouteDecision, error) {
	key, _, _, ok := e2eeCanonicalThread(threadID, isGroup)
	if !ok {
		return e2eeRouteDecision{Route: e2eeRouteBlocked, Reason: "invalid_thread"}, errE2EEInvalidThread
	}
	isE2EE := wireIsE2EE || (r != nil && r.IsE2EE(key))
	if !isE2EE {
		return e2eeRouteDecision{Route: e2eeRoutePlaintext, Status: e2eeStatusOff}, nil
	}
	if r == nil {
		return e2eeRouteDecision{Route: e2eeRouteBlocked, Status: e2eeStatusUnsupportedWire, Reason: "no_router"}, fmt.Errorf("%w: %w", errE2EEPlainReceiptBlocked, errE2EEUnsupportedWire)
	}
	r.mu.RLock()
	verified := r.hasVerifiedCryptoLocked()
	var status e2eeThreadStatus = e2eeStatusUnsupportedWire
	var banner string
	if st := r.threads[key]; st != nil {
		status = st.Status
		banner = st.UserBanner
	}
	r.mu.RUnlock()
	if !verified {
		return e2eeRouteDecision{
			Route:      e2eeRouteBlocked,
			Status:     e2eeStatusUnsupportedWire,
			UserBanner: banner,
			Reason:     "plaintext_receipt_blocked_unverified_e2ee",
		}, fmt.Errorf("%w: %w", errE2EEPlainReceiptBlocked, errE2EEUnsupportedWire)
	}
	return e2eeRouteDecision{Route: e2eeRouteE2EE, Status: status, UserBanner: banner}, nil
}

// DispatchReceipt sends an E2EE Delivered or Seen receipt via E2EEService.{MarkDelivered,MarkSeen}
// or E2EEService.{GroupMarkDelivered,GroupMarkSeen} (cmds 16200, 16201, 16203, 16204).
// It NEVER routes an E2EE conversation through plaintext receipt endpoints.
func (r *e2eeRouter) DispatchReceipt(ctx context.Context, threadID model.ID, isGroup bool, wireIsE2EE bool, seen bool, items []receiptMessage) (json.RawMessage, error) {
	decision, err := r.RouteReceipt(threadID, isGroup, wireIsE2EE)
	if err != nil {
		return nil, err
	}
	if decision.Route != e2eeRouteE2EE {
		return nil, errors.New("e2ee: DispatchReceipt called for non-E2EE conversation")
	}
	if len(items) == 0 {
		return nil, errE2EEInvalidPayload
	}
	r.mu.RLock()
	transport := r.transport
	crypto := r.crypto
	r.mu.RUnlock()
	if transport == nil {
		return nil, fmt.Errorf("%w: %w", errE2EEPlainReceiptBlocked, errE2EETransportMissing)
	}
	if crypto == nil || crypto.Compatibility() != e2eeCompatPCVerified {
		return nil, fmt.Errorf("%w: %w", errE2EEPlainReceiptBlocked, errE2EEUnsupportedWire)
	}
	payload, err := crypto.PrepareReceipt(ctx, threadID, !isGroup, seen, items)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errE2EEPlainReceiptBlocked, err)
	}
	if len(payload) == 0 {
		return nil, fmt.Errorf("%w: %w", errE2EEPlainReceiptBlocked, errE2EEInvalidPayload)
	}
	switch {
	case !isGroup && seen:
		return transport.MarkSeen(ctx, payload)
	case !isGroup && !seen:
		return transport.MarkDelivered(ctx, payload)
	case isGroup && seen:
		return transport.GroupMarkSeen(ctx, payload)
	default:
		return transport.GroupMarkDelivered(ctx, payload)
	}
}

// RotateGroupSenderKey performs explicit sender-key rotation for an E2EE group
// when member removal/leave/kick/block or >2000-msg drift triggered RotationRequired.
func (r *e2eeRouter) RotateGroupSenderKey(ctx context.Context, groupID model.ID) (e2eeThreadSnapshot, error) {
	if r == nil {
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	key, _, _, ok := e2eeCanonicalThread(groupID, true)
	if !ok {
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	r.mu.RLock()
	st := r.threads[key]
	if st == nil || st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
		r.mu.RUnlock()
		return e2eeThreadSnapshot{}, errors.New("e2ee: group is not E2EE")
	}
	if st.SelfLeft {
		r.mu.RUnlock()
		return e2eeThreadSnapshot{}, errE2EEGroupLeft
	}
	crypto := r.crypto
	members := make([]model.ID, 0, len(st.KnownMembers))
	for uid := range st.KnownMembers {
		members = append(members, uid)
	}
	r.mu.RUnlock()
	if crypto == nil || crypto.Compatibility() != e2eeCompatPCVerified {
		return e2eeThreadSnapshot{}, errE2EEUnsupportedWire
	}
	slices.Sort(members)
	newKeyID, err := crypto.RotateGroupSenderKey(ctx, key, members)
	if err != nil {
		r.recordThreadError(key, true, err, 0)
		return e2eeThreadSnapshot{}, err
	}
	r.mu.Lock()
	st = r.threads[key]
	if st == nil {
		r.mu.Unlock()
		return e2eeThreadSnapshot{}, errE2EEInvalidThread
	}
	st.SelfSenderKeyReady = true
	st.SelfSenderKeyID = newKeyID
	st.SelfSenderKeyEpoch++
	st.RotationRequired = false
	st.RotationReason = ""
	clear(st.NeedsDistribution)
	r.refreshStatusAndBannerLocked(st)
	cb, snap := r.notifyLocked(st)
	r.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
	return snap, nil
}

// SyncE2EEGroupsFromList queries GroupService.ListE2EE (CORE-0351, /api/group/getlg/e2ee)
// and marks all returned groups as E2EE. Errors never clear existing E2EE group flags.
func (r *e2eeRouter) SyncE2EEGroupsFromList(ctx context.Context) ([]model.ID, error) {
	if r == nil {
		return nil, errE2EETransportMissing
	}
	r.mu.RLock()
	transport := r.transport
	r.mu.RUnlock()
	if transport == nil {
		return nil, errE2EETransportMissing
	}
	raw, err := transport.ListE2EE(ctx)
	if err != nil {
		return nil, err
	}
	ids, err := decodeE2EEGroupList(raw)
	if err != nil {
		return nil, err
	}
	ts := r.now()
	marked := make([]model.ID, 0, len(ids))
	for _, gid := range ids {
		if snap, mErr := r.MarkConversationE2EE(gid, true, ts); mErr == nil {
			marked = append(marked, snap.ThreadID)
		}
	}
	return marked, nil
}

func decodeE2EEGroupList(raw json.RawMessage) ([]model.ID, error) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil, errors.New("e2ee: empty group list payload")
	}
	// Format 1: direct JSON array of group IDs (strings or large numbers)
	var list []model.ID
	if json.Unmarshal(data, &list) == nil {
		return filterValidGroupIDs(list), nil
	}
	// Format 2: object containing groupIds / groups / gridVerMap
	var obj struct {
		GroupIDs   []model.ID     `json:"groupIds"`
		Groups     []model.ID     `json:"groups"`
		GridVerMap map[string]any `json:"gridVerMap"`
		Data       []model.ID     `json:"data"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("e2ee: decode group e2ee list: %w", err)
	}
	var out []model.ID
	out = append(out, obj.GroupIDs...)
	out = append(out, obj.Groups...)
	out = append(out, obj.Data...)
	for k := range obj.GridVerMap {
		out = append(out, model.ID(k))
	}
	slices.Sort(out)
	return filterValidGroupIDs(out), nil
}

func filterValidGroupIDs(in []model.ID) []model.ID {
	seen := make(map[model.ID]bool, len(in))
	out := make([]model.ID, 0, len(in))
	for _, id := range in {
		if key, _, _, ok := e2eeCanonicalThread(id, true); ok && !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}

// CheckServerKeyRegistration queries E2EEService.GetKeyID (CORE-0210, cmd 564)
// to verify whether this PC device has a registered keyId on Zalo servers.
func (r *e2eeRouter) CheckServerKeyRegistration(ctx context.Context) (e2eeKeyRegistration, error) {
	if r == nil {
		return e2eeKeyRegistration{}, errE2EETransportMissing
	}
	r.mu.RLock()
	transport := r.transport
	devID := r.deviceID
	r.mu.RUnlock()
	if transport == nil {
		return e2eeKeyRegistration{}, errE2EETransportMissing
	}
	raw, err := transport.GetKeyID(ctx, map[string]any{"platformType": devID})
	if err != nil {
		return e2eeKeyRegistration{}, err
	}
	data := decodeObject(raw)
	var wire struct {
		KeyID    *uint32 `json:"keyId"`
		SubmitTS *int64  `json:"submitTs"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return e2eeKeyRegistration{}, fmt.Errorf("e2ee: decode GetKeyID: %w", err)
	}
	return e2eeKeyRegistration{
		Registered: wire.KeyID != nil,
		KeyID:      wire.KeyID,
		SubmitTS:   wire.SubmitTS,
	}, nil
}

// CheckCompatibility calls E2EEService.CheckCompatible (CORE-0203, cmd 560) for 1-1
// or E2EEService.CheckGroupCompatible (CORE-0204, cmd 562) for groups.
func (r *e2eeRouter) CheckCompatibility(ctx context.Context, threadID model.ID, isGroup bool, memberUIDs []model.ID, enableEE bool) (e2eeCompatibilityResult, error) {
	if r == nil {
		return e2eeCompatibilityResult{}, errE2EETransportMissing
	}
	_, _, wireID, ok := e2eeCanonicalThread(threadID, isGroup)
	if !ok {
		return e2eeCompatibilityResult{}, errE2EEInvalidThread
	}
	r.mu.RLock()
	transport := r.transport
	r.mu.RUnlock()
	if transport == nil {
		return e2eeCompatibilityResult{}, errE2EETransportMissing
	}
	var (
		raw json.RawMessage
		err error
	)
	if !isGroup {
		raw, err = transport.CheckCompatible(ctx, map[string]any{"uids": []string{wireID}})
	} else {
		uids := make([]string, 0, len(memberUIDs))
		for _, m := range memberUIDs {
			bare := strings.TrimPrefix(strings.TrimSpace(m.String()), "u")
			if isNumericE2EEID(bare) {
				uids = append(uids, bare)
			}
		}
		if len(uids) == 0 {
			return e2eeCompatibilityResult{}, errors.New("e2ee: group compatibility check requires member UIDs")
		}
		enableInt := 0
		if enableEE {
			enableInt = 1
		}
		raw, err = transport.CheckGroupCompatible(ctx, map[string]any{
			"uids":     uids,
			"groupId":  wireID,
			"enableEE": enableInt,
		})
	}
	if err != nil {
		r.recordThreadError(threadID, isGroup, err, 0)
		return e2eeCompatibilityResult{}, err
	}
	return decodeE2EECompatibility(raw)
}

func decodeE2EECompatibility(raw json.RawMessage) (e2eeCompatibilityResult, error) {
	data := decodeObject(raw)
	var wire struct {
		Err        int `json:"err"`
		Compatible []struct {
			UID      model.ID `json:"uid"`
			DeviceID uint32   `json:"deviceId"`
		} `json:"compatible"`
		Incompatible []struct {
			UID      model.ID `json:"uid"`
			DeviceID uint32   `json:"deviceId"`
			Err      int      `json:"err"`
		} `json:"incompatible"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return e2eeCompatibilityResult{}, fmt.Errorf("e2ee: decode compatibility: %w", err)
	}
	res := e2eeCompatibilityResult{
		ErrorCode: wire.Err,
		ErrorKey:  e2eeCompatErrorKey(wire.Err),
	}
	for _, c := range wire.Compatible {
		if c.DeviceID == e2eeDeviceUnknown || c.UID.IsEmpty() {
			continue
		}
		res.Compatible = append(res.Compatible, e2eeCompatDevice{UID: c.UID, DeviceID: c.DeviceID})
	}
	for _, inc := range wire.Incompatible {
		res.Incompatible = append(res.Incompatible, e2eeIncompatibleEntry{UID: inc.UID, DeviceID: inc.DeviceID, ErrCode: inc.Err})
	}
	return res, nil
}

func e2eeCompatErrorKey(code int) string {
	switch code {
	case 0:
		return ""
	case -2:
		return "STR_E2EE_NOT_EXIST_IN_BETA_USERS"
	case -3, -5:
		return "STR_E2EE_GROUP_INIT_FAILED_VERSION_NOT_SUPPORT"
	case -6:
		return "STR_ONLY_OWNER_ADMIN"
	case -10:
		return "STR_E2EE_GROUP_INIT_FAILED_USER_IN_BLACKLIST"
	case -11:
		return "STR_E2EE_GROUP_INIT_FAILED_I_AM_IN_BLACKLIST"
	default:
		return "STR_E2EE_GROUP_INIT_FAILED_UNKNOWN_ERROR"
	}
}

// FetchPeerKeyBundles calls E2EEService.GetKey (CORE-0209, single UID) or
// E2EEService.MGetKey (CORE-0243, multiple UIDs) over WS cmd 541 and validates
// all returned Signal key lengths without modifying or publishing local keys.
func (r *e2eeRouter) FetchPeerKeyBundles(ctx context.Context, uids []model.ID, deviceID int, opts e2eeBundleFetchOpts) ([]e2eePeerBundle, error) {
	if r == nil {
		return nil, errE2EETransportMissing
	}
	r.mu.RLock()
	transport := r.transport
	r.mu.RUnlock()
	if transport == nil {
		return nil, errE2EETransportMissing
	}
	if deviceID < -1 {
		return nil, errors.New("e2ee: invalid bundle deviceId")
	}
	clean := make([]string, 0, len(uids))
	for _, u := range uids {
		bare := strings.TrimPrefix(strings.TrimSpace(u.String()), "u")
		if isNumericE2EEID(bare) {
			clean = append(clean, bare)
		}
	}
	if len(clean) == 0 {
		return nil, errors.New("e2ee: at least one valid UID is required")
	}
	var (
		raw json.RawMessage
		err error
	)
	if len(clean) == 1 {
		payload := map[string]any{
			"uid":           clean[0],
			"deviceId":      deviceID,
			"isReInit":      opts.IsReInit,
			"msgInfoNoti":   opts.MsgInfoNoti,
			"isAutoUpgrade": opts.IsAutoUpgrade,
		}
		raw, err = transport.GetKey(ctx, payload)
	} else {
		entries := make([]map[string]any, 0, len(clean))
		for _, u := range clean {
			entries = append(entries, map[string]any{"uid": u, "deviceId": deviceID})
		}
		payload := map[string]any{
			"uids":          entries,
			"isReInit":      opts.IsReInit,
			"msgInfoNoti":   opts.MsgInfoNoti,
			"isAutoUpgrade": opts.IsAutoUpgrade,
		}
		raw, err = transport.MGetKey(ctx, payload)
	}
	if err != nil {
		return nil, err
	}
	return decodeE2EEBundles(raw)
}

func decodeE2EEBundles(raw json.RawMessage) ([]e2eePeerBundle, error) {
	data := decodeObject(raw)
	var resp struct {
		Err  int `json:"err"`
		Keys []struct {
			UID  model.ID `json:"uid"`
			Keys []struct {
				DeviceID uint32 `json:"deviceId"`
				PreKey   struct {
					Identity  e2eePublicKey `json:"iKey"`
					Signed    e2eePublicKey `json:"spKey"`
					Signature []byte        `json:"signature"`
				} `json:"preKey"`
				OneTime []e2eePublicKey `json:"opKeys"`
			} `json:"keys"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("e2ee: decode bundles: %w", err)
	}
	if resp.Err != 0 {
		return nil, fmt.Errorf("e2ee: server bundle error %d", resp.Err)
	}
	var out []e2eePeerBundle
	for _, row := range resp.Keys {
		for _, b := range row.Keys {
			if len(b.PreKey.Identity.Key) != 33 || len(b.PreKey.Signed.Key) != 33 || len(b.PreKey.Signature) != 64 {
				return nil, fmt.Errorf("e2ee: malformed prekey bundle for %s.%d", row.UID, b.DeviceID)
			}
			for _, op := range b.OneTime {
				if op.ID == 0 || len(op.Key) != 33 {
					return nil, fmt.Errorf("e2ee: malformed one-time prekey for %s.%d", row.UID, b.DeviceID)
				}
			}
			out = append(out, e2eePeerBundle{
				UID:      row.UID,
				DeviceID: b.DeviceID,
				RegID:    b.PreKey.Identity.ID,
				Identity: slices.Clone(b.PreKey.Identity.Key),
				SignedID: b.PreKey.Signed.ID,
				Signed:   slices.Clone(b.PreKey.Signed.Key),
				Sig:      slices.Clone(b.PreKey.Signature),
				OneTime:  slices.Clone(b.OneTime),
			})
		}
	}
	return out, nil
}

// PublishLocalKeys calls E2EEService.SubmitKey (CORE-0259, cmd 540) ONLY when
// all three safety conditions hold: PC-compatible cipher, durable key store,
// and explicit opt-in via SetAllowKeyPublish(true). NEVER publishes test keys.
func (r *e2eeRouter) PublishLocalKeys(ctx context.Context) (json.RawMessage, error) {
	if r == nil {
		return nil, errE2EEPublishBlocked
	}
	r.mu.RLock()
	transport := r.transport
	crypto := r.crypto
	allowed := r.allowKeyPublish
	r.mu.RUnlock()
	if !allowed || crypto == nil || crypto.Compatibility() != e2eeCompatPCVerified || !crypto.DurableStore() {
		return nil, errE2EEPublishBlocked
	}
	if transport == nil {
		return nil, errE2EETransportMissing
	}
	payload, err := crypto.BuildBundlePayload(ctx)
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, errE2EEInvalidPayload
	}
	// Never request remote session deletion accidentally unless explicitly set by verified crypto builder.
	safePayload := maps.Clone(payload)
	if _, hasDel := safePayload["delSS"]; !hasDel {
		safePayload["delSS"] = 0
	}
	res, err := transport.SubmitKey(ctx, safePayload)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.pendingBundleRefresh = false
	r.mu.Unlock()
	return res, nil
}

// ReplenishPreKeys calls E2EEService.SubmitPreKeys (CORE-0260, cmd 542) in response
// to server REQUEST_PREKEYS (cmd 549 type=1), under the exact same publication safety latch.
func (r *e2eeRouter) ReplenishPreKeys(ctx context.Context, count int) (json.RawMessage, error) {
	if r == nil {
		return nil, errE2EEPublishBlocked
	}
	if count < 1 || count > 100 {
		return nil, errors.New("e2ee: invalid prekey batch count")
	}
	r.mu.RLock()
	transport := r.transport
	crypto := r.crypto
	allowed := r.allowKeyPublish
	r.mu.RUnlock()
	if !allowed || crypto == nil || crypto.Compatibility() != e2eeCompatPCVerified || !crypto.DurableStore() {
		return nil, errE2EEPublishBlocked
	}
	if transport == nil {
		return nil, errE2EETransportMissing
	}
	payload, err := crypto.BuildPreKeysPayload(ctx, count)
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, errE2EEInvalidPayload
	}
	res, err := transport.SubmitPreKeys(ctx, payload)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.pendingOpKeyReplenish = false
	r.mu.Unlock()
	return res, nil
}

// SendWSSignalRaw exposes E2EEService.SendWSSignal (CORE-0258) under a strict guard
// that blocks key-publishing commands (540/542) unless verified+durable+opted-in.
func (r *e2eeRouter) SendWSSignalRaw(ctx context.Context, cmd uint16, subCmd uint8, payload any) error {
	if r == nil {
		return errE2EETransportMissing
	}
	r.mu.RLock()
	transport := r.transport
	crypto := r.crypto
	allowed := r.allowKeyPublish
	r.mu.RUnlock()
	if (cmd == e2eeCmdSubmitBundle || cmd == e2eeCmdSubmitPreKeys) && (!allowed || crypto == nil || crypto.Compatibility() != e2eeCompatPCVerified || !crypto.DurableStore()) {
		return errE2EEPublishBlocked
	}
	if transport == nil {
		return errE2EETransportMissing
	}
	return transport.SendWSSignal(ctx, cmd, subCmd, payload)
}

// BindDispatcher connects the router to Dispatcher.OnE2EESignal (CORE-0188),
// OnMessage, OnGroupMessage, and OnGroupControl. Returns a single idempotent
// unsubscribe function.
func (r *e2eeRouter) BindDispatcher(d *zalo.Dispatcher) func() {
	if r == nil || d == nil {
		return func() {}
	}
	offSig := d.OnE2EESignal(func(ctx context.Context, sig event.E2EESignal) {
		_ = r.HandleSignal(ctx, sig)
	})
	offMsg := d.OnMessage(func(_ context.Context, ev event.Message) {
		peer := ev.UIDFrom
		if ev.IsSelf {
			peer = ev.IDTo
		}
		r.ObserveIncomingMessage(peer, false, ev.Message)
	})
	offGrp := d.OnGroupMessage(func(_ context.Context, ev event.GroupMessage) {
		r.ObserveIncomingMessage(ev.GroupID, true, ev.Message)
	})
	offCtrl := d.OnGroupControl(func(_ context.Context, ev event.GroupControl) {
		_ = r.HandleGroupControl(ev)
	})
	var once sync.Once
	return func() {
		once.Do(func() {
			offSig()
			offMsg()
			offGrp()
			offCtrl()
		})
	}
}

type e2eeWireSessionItem struct {
	MsgID       model.ID            `json:"msgId"`
	Cmd         uint16              `json:"cmd"`
	SessionData e2eeWireSessionData `json:"sessionData"`
}

type e2eeWireSessionData struct {
	UIDFrom     model.ID        `json:"uidFrom"`
	UIDTo       model.ID        `json:"uidTo"`
	ThreadID    model.ID        `json:"threadId"`
	TID         model.ID        `json:"tId"`
	GroupID     model.ID        `json:"groupId"`
	GroupIDs    []model.ID      `json:"groupIds"`
	DeviceID    uint32          `json:"deviceId"`
	Type        int             `json:"type"`
	DeleteType  int             `json:"deleteType"`
	Data        string          `json:"data"`
	TS          json.RawMessage `json:"ts"`
	ReqServerTS json.RawMessage `json:"reqServerTs"`
	Ignore      bool            `json:"ignore"`
	ProcessOnly bool            `json:"processOnly"`
	Err         int             `json:"err"`
}

func (d e2eeWireSessionData) timestamp() int64 {
	if ts := parseE2EEInt64(d.TS); ts > 0 {
		return ts
	}
	return parseE2EEInt64(d.ReqServerTS)
}

func parseE2EEInt64(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		n, _ = strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	}
	return n
}

// HandleSignal processes an inbound event.E2EESignal frame (CORE-0188) and updates
// personal 1-1 and group sender-key state machines deterministically.
func (r *e2eeRouter) HandleSignal(ctx context.Context, sig event.E2EESignal) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: sig.Cmd}
	if r == nil {
		return out
	}
	data := decodeObject(sig.Raw)
	if len(data) == 0 {
		out.Err = errE2EEInvalidPayload
		return out
	}
	switch sig.Cmd {
	case e2eeCmdSessionOffline, e2eeCmdSessionOfflineWeb:
		return r.handleOfflineSessionBatch(ctx, sig.Cmd, data)
	case e2eeCmdInitSession, e2eeCmdInitSessionMobile:
		return r.handleInitSessionPush(sig.Cmd, data)
	case e2eeCmdAckInitSession:
		return r.handleAckInitSessionPush(sig.Cmd, data)
	case e2eeCmdInitSessionGroup:
		return r.handleInitGroupPush(sig.Cmd, data)
	case e2eeCmdNotifyDeleteKey:
		return r.handleNotifyDeleteKeyPush(sig.Cmd, data)
	case e2eeCmdRequestPreKeys:
		return r.handleRequestPreKeysPush(sig.Cmd, data)
	case e2eeCmdSubDeviceUnsupport:
		r.mu.Lock()
		r.subdeviceUnsupported = true
		r.mu.Unlock()
		out.Handled = true
		out.SubdeviceUnsupported = true
		return out
	case e2eeCmdEnableE2EE:
		return r.handleEnableE2EEPush(sig.Cmd, data)
	case e2eeCmdDisableE2EE:
		return r.handleDisableE2EEPush(sig.Cmd, data)
	case e2eeCmdDowngradeE2EEGroup:
		return r.handleDowngradeGroupPush(sig.Cmd, data)
	case e2eeCmdAckProcessInitGroupFailed:
		return r.handleAckProcessInitGroupFailedPush(sig.Cmd, data)
	case e2eeCmdAckGroupSessionsStale:
		return r.handleAckGroupSessionsStalePush(sig.Cmd, data)
	case e2eeCmdDeliverSeenOneOne, e2eeCmdDeliverSeenGroup, e2eeCmdOfflineAckOneOne, e2eeCmdOfflineAckGroup:
		return r.handleDeliverStatusPush(sig.Cmd, data)
	case e2eeCmdGetListUserE2EE:
		return r.handleGetListUserE2EEPush(sig.Cmd, data)
	default:
		return out
	}
}

func decodeEESessions(data json.RawMessage) ([]e2eeWireSessionItem, error) {
	var wrap struct {
		EESession []e2eeWireSessionItem `json:"eesession"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		return nil, err
	}
	return wrap.EESession, nil
}

func (r *e2eeRouter) handleOfflineSessionBatch(ctx context.Context, cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	// Exact parity with compact-app-pc.pretty.js:258187-258299 (_preprocessOffline):
	// Determine the latest state per thread so an older offline DISABLE_E2EE does NOT
	// disable a thread that was subsequently re-enabled or re-initialized.
	type latestState struct {
		state int // +1 enable/init, -1 disable
		msgID string
	}
	latest := make(map[string]latestState)
	updateLatest := func(thread string, state int, msgID string) {
		thread = strings.TrimPrefix(strings.TrimSpace(thread), "u")
		if thread == "" {
			return
		}
		prev, ok := latest[thread]
		if !ok || e2eeMsgIDGreater(msgID, prev.msgID) {
			latest[thread] = latestState{state: state, msgID: msgID}
		}
	}
	for _, it := range items {
		switch it.Cmd {
		case e2eeCmdDisableE2EE:
			updateLatest(it.SessionData.ThreadID.String(), -1, it.MsgID.String())
		case e2eeCmdInitSession, e2eeCmdInitSessionMobile:
			updateLatest(it.SessionData.UIDFrom.String(), 1, it.MsgID.String())
		case e2eeCmdEnableE2EE:
			updateLatest(it.SessionData.Data, 1, it.MsgID.String())
		}
	}
	out.Handled = true
	seen := make(map[model.ID]bool)
	for i := range items {
		it := items[i]
		if it.Cmd == e2eeCmdSessionOffline || it.Cmd == e2eeCmdSessionOfflineWeb {
			continue
		}
		tidKey := strings.TrimPrefix(strings.TrimSpace(it.SessionData.ThreadID.String()), "u")
		dataKey := strings.TrimPrefix(strings.TrimSpace(it.SessionData.Data), "u")
		fromKey := strings.TrimPrefix(strings.TrimSpace(it.SessionData.UIDFrom.String()), "u")
		if it.Cmd == e2eeCmdDisableE2EE && latest[tidKey].state == 1 {
			it.SessionData.Ignore = true
		} else if it.Cmd == e2eeCmdEnableE2EE && latest[dataKey].state == -1 {
			it.SessionData.Ignore = true
		} else if (it.Cmd == e2eeCmdInitSession || it.Cmd == e2eeCmdInitSessionMobile) && latest[fromKey].state == -1 {
			it.SessionData.ProcessOnly = true
		}
		nested, _ := json.Marshal(map[string]any{"eesession": []e2eeWireSessionItem{it}})
		sub := r.HandleSignal(ctx, event.E2EESignal{Cmd: it.Cmd, Raw: nested})
		for _, tid := range sub.AffectedThreads {
			if !seen[tid] {
				seen[tid] = true
				out.AffectedThreads = append(out.AffectedThreads, tid)
			}
		}
		out.PendingOpKeyReplenish = out.PendingOpKeyReplenish || sub.PendingOpKeyReplenish
		out.PendingBundleRefresh = out.PendingBundleRefresh || sub.PendingBundleRefresh
		out.RotationTriggered = out.RotationTriggered || sub.RotationTriggered
		out.IgnoredStale = out.IgnoredStale || sub.IgnoredStale
		out.NeedsSessionAck = append(out.NeedsSessionAck, sub.NeedsSessionAck...)
	}
	return out
}

func e2eeMsgIDGreater(a, b string) bool {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		return len(a) > len(b)
	}
	return a > b
}

func (r *e2eeRouter) handleInitSessionPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		key, _, wireID, ok := e2eeCanonicalThread(sd.UIDFrom, false)
		if !ok {
			continue
		}
		ts := sd.timestamp()
		if ts <= 0 {
			ts = r.now()
		}
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdInitSession, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		r.mu.Lock()
		if r.lastInitTS > 0 && ts < r.lastInitTS {
			r.mu.Unlock()
			out.IgnoredStale = true
			continue
		}
		st := r.ensureThreadLocked(key, wireID, e2eeKindPersonal)
		if ts > st.LastEnableTS {
			st.LastEnableTS = ts
		}
		if !sd.ProcessOnly && (st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled) {
			st.Status = e2eeStatusDetected
		}
		dev := st.Devices[sd.DeviceID]
		if dev == nil {
			dev = &e2eeDeviceSession{DeviceID: sd.DeviceID}
			st.Devices[sd.DeviceID] = dev
		}
		if validPairwiseFrame(sd.Data) && r.hasVerifiedCryptoLocked() {
			dev.Established = true
			dev.Stale = false
			dev.SessionTS = ts
		} else {
			dev.Stale = true
			dev.StaleTS = ts
			if !validPairwiseFrame(sd.Data) && sd.Data != "" {
				st.LastError = errE2EEInvalidPayload
				st.LastErrorAt = ts
			}
		}
		r.refreshStatusAndBannerLocked(st)
		cb, snap := r.notifyLocked(st)
		r.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		out.AffectedThreads = append(out.AffectedThreads, key)
	}
	return out
}

func (r *e2eeRouter) handleAckInitSessionPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		key, _, wireID, ok := e2eeCanonicalThread(sd.UIDFrom, false)
		if !ok {
			continue
		}
		ts := sd.timestamp()
		if ts <= 0 {
			ts = r.now()
		}
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdAckInitSession, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		r.mu.Lock()
		st := r.ensureThreadLocked(key, wireID, e2eeKindPersonal)
		if st.Status == e2eeStatusOff {
			st.Status = e2eeStatusDetected
		}
		dev := st.Devices[sd.DeviceID]
		if dev == nil {
			dev = &e2eeDeviceSession{DeviceID: sd.DeviceID}
			st.Devices[sd.DeviceID] = dev
		}
		if sd.Type == e2eeAckFailed {
			// NEVER silently downgrade on failed ACK! Mark device stale and require reinit.
			dev.Stale = true
			dev.StaleTS = ts
			dev.LastAckFailed = true
			dev.WaitingAck = false
			st.WaitingAck = false
			st.LastError = errors.New("e2ee: peer device reported init-session ACK failure")
			st.LastErrorAt = ts
		} else {
			dev.WaitingAck = false
			dev.LastAckFailed = false
			if r.hasVerifiedCryptoLocked() {
				dev.Established = true
				dev.Stale = false
				dev.SessionTS = ts
			}
			st.WaitingAck = false
		}
		r.refreshStatusAndBannerLocked(st)
		cb, snap := r.notifyLocked(st)
		r.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		out.AffectedThreads = append(out.AffectedThreads, key)
	}
	return out
}

func (r *e2eeRouter) handleInitGroupPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		gid := sd.TID
		if gid.IsEmpty() {
			gid = sd.GroupID
		}
		key, _, wireID, ok := e2eeCanonicalThread(gid, true)
		if !ok {
			continue
		}
		ts := sd.timestamp()
		if ts <= 0 {
			ts = r.now()
		}
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdInitSessionGroup, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		r.mu.Lock()
		if r.lastInitTS > 0 && ts < r.lastInitTS {
			r.mu.Unlock()
			out.IgnoredStale = true
			continue
		}
		st := r.ensureThreadLocked(key, wireID, e2eeKindGroup)
		if ts > st.LastEnableTS {
			st.LastEnableTS = ts
		}
		if st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
			st.Status = e2eeStatusDetected
		}
		senderUID := model.ID(strings.TrimPrefix(sd.UIDFrom.String(), "u"))
		if isNumericE2EEID(senderUID.String()) {
			st.KnownMembers[senderUID] = true
			peer := e2eePeerDevice{UID: senderUID, DeviceID: sd.DeviceID}
			meta := st.MemberSenderKeys[peer]
			if meta == nil {
				meta = &e2eeSenderKeyMeta{}
				st.MemberSenderKeys[peer] = meta
			}
			if validPairwiseFrame(sd.Data) && r.hasVerifiedCryptoLocked() {
				meta.ReceivedTS = ts
				meta.Stale = false
			} else {
				meta.Stale = true
				meta.StaleTS = ts
			}
			switch uint8(sd.Type) {
			case e2eeGroupInitCreate, e2eeGroupInitReinit:
				if st.NeedsDistribution[senderUID] == nil {
					st.NeedsDistribution[senderUID] = make(map[uint32]uint8)
				}
				st.NeedsDistribution[senderUID][sd.DeviceID] = e2eeGroupInitResponse
			}
		}
		r.refreshStatusAndBannerLocked(st)
		cb, snap := r.notifyLocked(st)
		r.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		out.AffectedThreads = append(out.AffectedThreads, key)
	}
	return out
}

func (r *e2eeRouter) handleNotifyDeleteKeyPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	seen := make(map[model.ID]bool)
	for _, it := range items {
		sd := it.SessionData
		ts := sd.timestamp()
		if ts <= 0 {
			ts = r.now()
		}
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdDeleteKey, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		peerUID := model.ID(strings.TrimPrefix(sd.UIDFrom.String(), "u"))
		if !isNumericE2EEID(peerUID.String()) {
			continue
		}
		personalKey := model.ID("u" + peerUID.String())
		r.mu.Lock()
		var notifyCB func(e2eeThreadSnapshot)
		var notifySnaps []e2eeThreadSnapshot
		// 1-1: NEVER silently downgrade even if deleteType == 1 (matches strict no-downgrade invariant
		// and compact-app-pc.pretty.js:258076 when default_11_allow_downgrade is active).
		if st := r.threads[personalKey]; st != nil && st.Status != e2eeStatusOff && st.Status != e2eeStatusDisabled {
			dev := st.Devices[sd.DeviceID]
			if dev == nil {
				dev = &e2eeDeviceSession{DeviceID: sd.DeviceID}
				st.Devices[sd.DeviceID] = dev
			}
			dev.Stale = true
			dev.StaleTS = ts
			dev.DelSSTS = ts
			if sd.DeleteType == e2eeDeleteForceReinit {
				dev.Established = false
			}
			r.refreshStatusAndBannerLocked(st)
			if cb, snap := r.notifyLocked(st); cb != nil {
				notifyCB = cb
				notifySnaps = append(notifySnaps, snap)
			}
			if !seen[personalKey] {
				seen[personalKey] = true
				out.AffectedThreads = append(out.AffectedThreads, personalKey)
			}
		}
		// Groups: mark peer device stale in every E2EE group that includes peerUID
		for gid, st := range r.threads {
			if st.Kind != e2eeKindGroup || st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
				continue
			}
			if !st.KnownMembers[peerUID] {
				continue
			}
			peer := e2eePeerDevice{UID: peerUID, DeviceID: sd.DeviceID}
			meta := st.MemberSenderKeys[peer]
			if meta == nil {
				meta = &e2eeSenderKeyMeta{}
				st.MemberSenderKeys[peer] = meta
			}
			if meta.StaleTS < ts {
				meta.Stale = true
				meta.StaleTS = ts
				if st.NeedsDistribution[peerUID] == nil {
					st.NeedsDistribution[peerUID] = make(map[uint32]uint8)
				}
				st.NeedsDistribution[peerUID][sd.DeviceID] = e2eeGroupInitResponse
				r.refreshStatusAndBannerLocked(st)
				if cb, snap := r.notifyLocked(st); cb != nil {
					notifyCB = cb
					notifySnaps = append(notifySnaps, snap)
				}
				if !seen[gid] {
					seen[gid] = true
					out.AffectedThreads = append(out.AffectedThreads, gid)
				}
			}
		}
		r.mu.Unlock()
		if notifyCB != nil {
			for _, snap := range notifySnaps {
				notifyCB(snap)
			}
		}
	}
	return out
}

func (r *e2eeRouter) handleRequestPreKeysPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdRequestPreKeys, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		r.mu.Lock()
		switch sd.Type {
		case e2eeRequestOpKeys:
			r.pendingOpKeyReplenish = true
			out.PendingOpKeyReplenish = true
		case e2eeRequestBundleKey:
			r.pendingBundleRefresh = true
			out.PendingBundleRefresh = true
		}
		r.mu.Unlock()
	}
	return out
}

func (r *e2eeRouter) handleEnableE2EEPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdEnableE2EE, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		if sd.Ignore {
			out.IgnoredStale = true
			continue
		}
		target := model.ID(sd.Data)
		if target.IsEmpty() {
			target = sd.ThreadID
		}
		snap, mErr := r.MarkConversationE2EE(target, false, sd.timestamp())
		if mErr == nil {
			out.AffectedThreads = append(out.AffectedThreads, snap.ThreadID)
		}
	}
	return out
}

func (r *e2eeRouter) handleDisableE2EEPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdDisableE2EE, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		if sd.Ignore {
			out.IgnoredStale = true
			continue
		}
		key, _, wireID, ok := e2eeCanonicalThread(sd.ThreadID, false)
		if !ok {
			continue
		}
		ts := sd.timestamp()
		r.mu.Lock()
		st := r.ensureThreadLocked(key, wireID, e2eeKindPersonal)
		if ts <= 0 || (st.LastEnableTS > 0 && ts < st.LastEnableTS) || (r.lastInitTS > 0 && ts < r.lastInitTS) {
			r.mu.Unlock()
			out.IgnoredStale = true
			continue
		}
		st.Status = e2eeStatusDisabled
		st.LastDisableTS = ts
		st.WaitingAck = false
		clear(st.Devices)
		r.refreshStatusAndBannerLocked(st)
		cb, snap := r.notifyLocked(st)
		r.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		out.AffectedThreads = append(out.AffectedThreads, key)
	}
	return out
}

func (r *e2eeRouter) handleDowngradeGroupPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		gid := sd.ThreadID
		if gid.IsEmpty() {
			gid = sd.TID
		}
		if gid.IsEmpty() {
			gid = sd.GroupID
		}
		key, _, wireID, ok := e2eeCanonicalThread(gid, true)
		if !ok {
			continue
		}
		ts := sd.timestamp()
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdDowngradeE2EEGroup, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		r.mu.Lock()
		st := r.ensureThreadLocked(key, wireID, e2eeKindGroup)
		if ts <= 0 || (st.LastEnableTS > 0 && ts < st.LastEnableTS) || (r.lastInitTS > 0 && ts < r.lastInitTS) {
			r.mu.Unlock()
			out.IgnoredStale = true
			continue
		}
		st.Status = e2eeStatusDisabled
		st.DowngradedAt = ts
		st.SelfSenderKeyReady = false
		st.RotationRequired = false
		st.RotationReason = ""
		clear(st.MemberSenderKeys)
		clear(st.NeedsDistribution)
		r.refreshStatusAndBannerLocked(st)
		cb, snap := r.notifyLocked(st)
		r.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		out.AffectedThreads = append(out.AffectedThreads, key)
	}
	return out
}

func (r *e2eeRouter) handleAckProcessInitGroupFailedPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		gid := sd.GroupID
		if gid.IsEmpty() {
			gid = sd.TID
		}
		key, _, wireID, ok := e2eeCanonicalThread(gid, true)
		if !ok {
			continue
		}
		ts := sd.timestamp()
		if ts <= 0 {
			ts = r.now()
		}
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdAckProcessInitGroupFailed, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		peerUID := model.ID(strings.TrimPrefix(sd.UIDFrom.String(), "u"))
		r.mu.Lock()
		st := r.ensureThreadLocked(key, wireID, e2eeKindGroup)
		if st.Status == e2eeStatusOff {
			st.Status = e2eeStatusDetected
		}
		if isNumericE2EEID(peerUID.String()) {
			if st.NeedsDistribution[peerUID] == nil {
				st.NeedsDistribution[peerUID] = make(map[uint32]uint8)
			}
			st.NeedsDistribution[peerUID][sd.DeviceID] = e2eeGroupInitReinit
		}
		st.LastError = fmt.Errorf("e2ee: peer %s.%d failed to process group init (err=%d)", peerUID, sd.DeviceID, sd.Err)
		st.LastErrorCode = sd.Err
		st.LastErrorAt = ts
		r.refreshStatusAndBannerLocked(st)
		cb, snap := r.notifyLocked(st)
		r.mu.Unlock()
		if cb != nil {
			cb(snap)
		}
		out.AffectedThreads = append(out.AffectedThreads, key)
	}
	return out
}

func (r *e2eeRouter) handleAckGroupSessionsStalePush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	items, err := decodeEESessions(data)
	if err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	for _, it := range items {
		sd := it.SessionData
		ts := sd.timestamp()
		if ts <= 0 {
			ts = r.now()
		}
		out.NeedsSessionAck = append(out.NeedsSessionAck, e2eeSessionAckItem{
			GID: it.MsgID.String(), Cmd: e2eeCmdAckGroupSessionsStale, SID: sd.UIDFrom.String(), DeviceID: sd.DeviceID,
		})
		r.mu.RLock()
		beforeInit := r.lastInitTS > 0 && ts < r.lastInitTS
		r.mu.RUnlock()
		if beforeInit {
			out.IgnoredStale = true
			continue
		}
		peerUID := model.ID(strings.TrimPrefix(sd.UIDFrom.String(), "u"))
		for _, gid := range sd.GroupIDs {
			key, _, wireID, ok := e2eeCanonicalThread(gid, true)
			if !ok {
				continue
			}
			r.mu.Lock()
			st := r.ensureThreadLocked(key, wireID, e2eeKindGroup)
			if st.Status == e2eeStatusOff {
				st.Status = e2eeStatusDetected
			}
			if isNumericE2EEID(peerUID.String()) {
				if st.NeedsDistribution[peerUID] == nil {
					st.NeedsDistribution[peerUID] = make(map[uint32]uint8)
				}
				st.NeedsDistribution[peerUID][sd.DeviceID] = e2eeGroupInitResponse
			}
			r.refreshStatusAndBannerLocked(st)
			cb, snap := r.notifyLocked(st)
			r.mu.Unlock()
			if cb != nil {
				cb(snap)
			}
			out.AffectedThreads = append(out.AffectedThreads, key)
		}
	}
	return out
}

func (r *e2eeRouter) handleDeliverStatusPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	var payload struct {
		Delivereds []struct {
			GroupID       model.ID        `json:"groupId"`
			ThreadID      model.ID        `json:"threadId"`
			DeliveredUIDs []model.ID      `json:"deliveredUids"`
			DeviceID      uint32          `json:"deviceId"`
			Err           int             `json:"err"`
			TS            json.RawMessage `json:"ts"`
		} `json:"delivereds"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	isGroupCmd := cmd == e2eeCmdDeliverSeenGroup || cmd == e2eeCmdOfflineAckGroup
	for _, d := range payload.Delivereds {
		if d.Err == 0 {
			continue
		}
		ts := parseE2EEInt64(d.TS)
		if ts <= 0 {
			ts = r.now()
		}
		if isGroupCmd || !d.GroupID.IsEmpty() {
			key, _, wireID, ok := e2eeCanonicalThread(d.GroupID, true)
			if !ok {
				continue
			}
			r.mu.Lock()
			st := r.ensureThreadLocked(key, wireID, e2eeKindGroup)
			if st.Status == e2eeStatusOff {
				st.Status = e2eeStatusDetected
			}
			if d.Err == e2eeDecryptFailedOver2000 {
				st.RotationRequired = true
				st.RotationReason = "over_2000_msgs"
				out.RotationTriggered = true
			}
			if len(d.DeliveredUIDs) > 0 {
				peerUID := model.ID(strings.TrimPrefix(d.DeliveredUIDs[0].String(), "u"))
				if isNumericE2EEID(peerUID.String()) {
					if st.NeedsDistribution[peerUID] == nil {
						st.NeedsDistribution[peerUID] = make(map[uint32]uint8)
					}
					st.NeedsDistribution[peerUID][d.DeviceID] = e2eeGroupInitReinit
				}
			}
			st.LastErrorCode = d.Err
			st.LastErrorAt = ts
			st.LastError = fmt.Errorf("e2ee: group deliver decrypt failure (err=%d)", d.Err)
			r.refreshStatusAndBannerLocked(st)
			cb, snap := r.notifyLocked(st)
			r.mu.Unlock()
			if cb != nil {
				cb(snap)
			}
			out.AffectedThreads = append(out.AffectedThreads, key)
		} else {
			target := d.ThreadID
			if target.IsEmpty() && len(d.DeliveredUIDs) > 0 {
				target = d.DeliveredUIDs[0]
			}
			key, _, wireID, ok := e2eeCanonicalThread(target, false)
			if !ok {
				continue
			}
			r.mu.Lock()
			st := r.ensureThreadLocked(key, wireID, e2eeKindPersonal)
			if st.Status == e2eeStatusOff {
				st.Status = e2eeStatusDetected
			}
			dev := st.Devices[d.DeviceID]
			if dev == nil {
				dev = &e2eeDeviceSession{DeviceID: d.DeviceID}
				st.Devices[d.DeviceID] = dev
			}
			dev.Stale = true
			dev.StaleTS = ts
			st.LastErrorCode = d.Err
			st.LastErrorAt = ts
			st.LastError = fmt.Errorf("e2ee: 1-1 deliver decrypt failure (err=%d)", d.Err)
			r.refreshStatusAndBannerLocked(st)
			cb, snap := r.notifyLocked(st)
			r.mu.Unlock()
			if cb != nil {
				cb(snap)
			}
			out.AffectedThreads = append(out.AffectedThreads, key)
		}
	}
	return out
}

func (r *e2eeRouter) handleGetListUserE2EEPush(cmd uint16, data json.RawMessage) e2eeSignalOutcome {
	out := e2eeSignalOutcome{Cmd: cmd}
	var payload struct {
		UIDs    []model.ID `json:"uids"`
		Threads []struct {
			UID model.ID `json:"uid"`
		} `json:"threads"`
		WaitUids []model.ID `json:"waitUids"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		out.Err = err
		return out
	}
	out.Handled = true
	seen := make(map[model.ID]bool)
	ts := r.now()
	mark := func(uid model.ID) {
		if uid == r.selfID {
			return
		}
		if snap, err := r.MarkConversationE2EE(uid, false, ts); err == nil && !seen[snap.ThreadID] {
			seen[snap.ThreadID] = true
			out.AffectedThreads = append(out.AffectedThreads, snap.ThreadID)
		}
	}
	for _, u := range payload.UIDs {
		mark(u)
	}
	for _, t := range payload.Threads {
		mark(t.UID)
	}
	for _, w := range payload.WaitUids {
		mark(w)
	}
	return out
}

// HandleGroupControl reacts to group membership changes on E2EE groups
// (compact-app-pc.pretty.js:252600-252681):
//   - member left/kicked/blocked -> purge their sender keys across devices + REQUIRE sender key rotation!
//   - self left/kicked/blocked/dispersed -> mark SelfLeft + purge local group keys!
//   - member added/joined -> add to KnownMembers + queue sender-key distribution!
//   - self joined/rejoined -> clear SelfLeft + require fresh sender-key rotation!
func (r *e2eeRouter) HandleGroupControl(ev event.GroupControl) e2eeMemberChangeOutcome {
	out := e2eeMemberChangeOutcome{}
	if r == nil {
		return out
	}
	key, _, _, ok := e2eeCanonicalThread(ev.GroupID, true)
	if !ok {
		return out
	}
	out.ThreadID = key
	r.mu.Lock()
	st := r.threads[key]
	if st == nil || st.Status == e2eeStatusOff || st.Status == e2eeStatusDisabled {
		r.mu.Unlock()
		return out
	}
	out.TrackedE2EE = true
	evTS := ev.Timestamp.UnixMilli()
	if st.DowngradedAt > 0 && evTS > 0 && st.DowngradedAt > evTS {
		r.mu.Unlock()
		out.IgnoredStale = true
		return out
	}
	selfBare := model.ID(strings.TrimPrefix(r.selfID.String(), "u"))
	hasMe := false
	memberUIDs := make([]model.ID, 0, len(ev.UpdateMembers))
	for _, m := range ev.UpdateMembers {
		bare := model.ID(strings.TrimPrefix(strings.TrimSpace(m.UID.String()), "u"))
		if !isNumericE2EEID(bare.String()) {
			continue
		}
		if bare == selfBare && selfBare != "" {
			hasMe = true
		}
		memberUIDs = append(memberUIDs, bare)
	}
	if ev.Type == event.GroupMemberLeft && model.ID(strings.TrimPrefix(ev.SourceID.String(), "u")) == selfBare && selfBare != "" {
		hasMe = true
	}

	switch ev.Type {
	case event.GroupDispersed:
		st.SelfLeft = true
		st.SelfSenderKeyReady = false
		clear(st.MemberSenderKeys)
		clear(st.NeedsDistribution)
		out.SelfLeft = true
	case event.GroupMemberLeft, event.GroupMemberKicked, event.GroupMemberBlocked:
		if hasMe {
			st.SelfLeft = true
			st.SelfSenderKeyReady = false
			clear(st.MemberSenderKeys)
			clear(st.NeedsDistribution)
			out.SelfLeft = true
		} else {
			for _, uid := range memberUIDs {
				delete(st.KnownMembers, uid)
				delete(st.NeedsDistribution, uid)
				for _, devID := range []uint32{e2eeDeviceMobile, e2eeDeviceWeb, e2eeDevicePC} {
					peer := e2eePeerDevice{UID: uid, DeviceID: devID}
					if _, existed := st.MemberSenderKeys[peer]; existed {
						delete(st.MemberSenderKeys, peer)
						out.ClearedMemberDevices++
					}
				}
			}
			// Forward secrecy: any removed/left/blocked member had the prior sender key,
			// so we MUST rotate our sender key before encrypting another group message.
			st.RotationRequired = true
			switch ev.Type {
			case event.GroupMemberKicked:
				st.RotationReason = "member_kicked"
			case event.GroupMemberBlocked:
				st.RotationReason = "member_blocked"
			default:
				st.RotationReason = "member_left"
			}
			out.RotationTriggered = true
		}
	case event.GroupMemberAdded, event.GroupMemberJoined:
		if hasMe {
			st.SelfLeft = false
			st.RotationRequired = true
			st.RotationReason = "self_rejoined"
			out.RotationTriggered = true
		} else {
			for _, uid := range memberUIDs {
				if uid == selfBare {
					continue
				}
				st.KnownMembers[uid] = true
				if st.NeedsDistribution[uid] == nil {
					st.NeedsDistribution[uid] = make(map[uint32]uint8)
				}
				for _, devID := range []uint32{e2eeDeviceMobile, e2eeDeviceWeb, e2eeDevicePC} {
					st.NeedsDistribution[uid][devID] = e2eeGroupInitResponse
					out.DistributionQueued++
				}
			}
		}
	default:
		r.mu.Unlock()
		return out
	}

	r.refreshStatusAndBannerLocked(st)
	cb, snap := r.notifyLocked(st)
	r.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
	return out
}

func (r *e2eeRouter) PendingKeyRequests() (opKeys bool, bundleKey bool) {
	if r == nil {
		return false, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.pendingOpKeyReplenish, r.pendingBundleRefresh
}

func (r *e2eeRouter) SubdeviceUnsupported() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.subdeviceUnsupported
}

func (r *e2eeRouter) recordThreadError(threadID model.ID, isGroup bool, err error, code int) {
	key, _, wireID, ok := e2eeCanonicalThread(threadID, isGroup)
	if !ok || err == nil {
		return
	}
	r.mu.Lock()
	st := r.ensureThreadLocked(key, wireID, kindFromBool(isGroup))
	st.LastError = err
	st.LastErrorCode = code
	st.LastErrorAt = r.now()
	r.refreshStatusAndBannerLocked(st)
	cb, snap := r.notifyLocked(st)
	r.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
}

func validPairwiseFrame(packet string) bool {
	if packet == "" {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(packet)
	if err != nil || len(raw) < 3 {
		return false
	}
	return (raw[0] == e2eeFrameWhisper || raw[0] == e2eeFramePreKey) && raw[1] == e2eeWireVersion
}

func validE2EEGroupFrame(packet string) bool {
	if packet == "" {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(packet)
	if err != nil || len(raw) < 1+1+16+64 {
		return false
	}
	return raw[0] == e2eeFrameSenderKey && raw[1] == e2eeWireVersion
}

// Runtime registration with sync.go's E2EE hooks (registerE2EEHook & registerE2EEThreadCheck).
// Each live *network gets at most one isolated e2eeRouter bound to its lifetime context,
// keeping OnE2EESignal (CORE-0188), incoming IsE2EE detection, group member-change key
// rotation, plaintext-downgrade blocking, and plaintext-receipt blocking active at runtime.
var (
	e2eeRoutersMu sync.Mutex
	e2eeRouters   = make(map[*network]*e2eeRouter)
	e2eeCleanups  = make(map[*network]func())
)

func init() {
	registerE2EEHook(handleNetworkE2EESignal)
	registerE2EEThreadCheck(checkNetworkE2EEThread)
}

func handleNetworkE2EESignal(n *network, sig event.E2EESignal) {
	r := networkE2EERouter(n)
	if r == nil {
		return
	}
	ctx := context.Background()
	if n != nil && n.ctx != nil {
		ctx = n.ctx
	}
	_ = r.HandleSignal(ctx, sig)
}

func checkNetworkE2EEThread(n *network, id model.ID) bool {
	if n == nil || id == "" {
		return false
	}
	// If a live client is attached, ensure the router is bound so incoming IsE2EE
	// messages and GroupControl member changes are observed before the first send.
	if n.c != nil && n.c.Handle != nil {
		r := networkE2EERouter(n)
		return r != nil && r.IsE2EE(id)
	}
	e2eeRoutersMu.Lock()
	r := e2eeRouters[n]
	e2eeRoutersMu.Unlock()
	return r != nil && r.IsE2EE(id)
}

func networkE2EERouter(n *network) *e2eeRouter {
	if n == nil {
		return nil
	}
	e2eeRoutersMu.Lock()
	if r, ok := e2eeRouters[n]; ok {
		e2eeRoutersMu.Unlock()
		return r
	}
	var selfID model.ID
	var tr e2eeTransport
	if n.c != nil {
		selfID = n.c.SelfID()
		tr = newZaloE2EETransport(n.c)
	}
	r := newE2EERouter(selfID, tr, nil)
	e2eeRouters[n] = r
	var unsubs []func()
	if n.c != nil && n.c.Handle != nil {
		// OnE2EESignal is already delivered via sync.go's e2eeHook; subscribe here
		// for incoming IsE2EE message detection and group member-change rotation.
		unsubs = append(unsubs,
			n.c.Handle.OnMessage(func(_ context.Context, ev event.Message) {
				peer := ev.UIDFrom
				if ev.IsSelf {
					peer = ev.IDTo
				}
				r.ObserveIncomingMessage(peer, false, ev.Message)
			}),
			n.c.Handle.OnGroupMessage(func(_ context.Context, ev event.GroupMessage) {
				r.ObserveIncomingMessage(ev.GroupID, true, ev.Message)
			}),
			n.c.Handle.OnGroupControl(func(_ context.Context, ev event.GroupControl) {
				_ = r.HandleGroupControl(ev)
			}),
		)
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			for _, off := range unsubs {
				off()
			}
			e2eeRoutersMu.Lock()
			if e2eeRouters[n] == r {
				delete(e2eeRouters, n)
			}
			delete(e2eeCleanups, n)
			e2eeRoutersMu.Unlock()
		})
	}
	e2eeCleanups[n] = cleanup
	ctx := n.ctx
	e2eeRoutersMu.Unlock()
	if ctx != nil {
		go func() {
			<-ctx.Done()
			cleanup()
		}()
	}
	return r
}

func detachNetworkE2EERouter(n *network) {
	if n == nil {
		return
	}
	e2eeRoutersMu.Lock()
	fn := e2eeCleanups[n]
	e2eeRoutersMu.Unlock()
	if fn != nil {
		fn()
	}
}
