package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// rightPanelScreen identifies the active screen in the docked 344px Right Info Panel stack.
type rightPanelScreen int

const (
	rpGeneral rightPanelScreen = iota
	rpMembers
	rpMedia
	rpBoard
	rpReminders
	rpGroupSetting
	rpApprovalQueue
	rpBlockedMembers
	rpOwnerAdmin
	rpMutualGroups
	rpProductDetail
)

const (
	rpPadX         = 16
	rpHeaderBtnSz  = 32
	rpSubTabH      = 48
	rpMemberRowH   = 64
	rpMultiBarH    = 54
	rpCheckSz      = 18
	rpCloudQuotaGB = int64(1) << 30 // 1 GiB baseline bar reference when server quota is absent
)

type rightHit struct {
	x, y, w, h   int
	hoverID      int
	cursor       bool
	tooltip      string
	onClick      func(mx, my int)
	onRightClick func(mx, my int)
}

func (h rightHit) contains(x, y int) bool {
	return h.w > 0 && h.h > 0 && x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h
}

type rpGeneralResult struct {
	threadID     model.ID
	availability groupAvailability
	missingCode  int
	media        []inbox.Message
	files        []inbox.Message
	links        []inbox.Message
	groupInfo    *model.GroupInfo
	linkDetail   *model.GroupLink
	pendingCnt   int
	mutualItems  []mutualGroupItem
	mutualKnown  bool
	cloudUsed    int64
	hasCloud     bool
	e2eeOn       bool
}

type rpMembersResult struct {
	threadID model.ID
	group    *model.GroupInfo
	all      []personChoice
	hidden   bool
	pending  int
	err      string
}

type rpMediaResult struct {
	threadID     model.ID
	tab          int
	dateFilter   int
	appendPage   bool
	items        []inbox.Message
	hasMore      bool
	nextServerID model.ID
	note         string
}

type rpBoardResult struct {
	threadID   model.ID
	tab        int
	page       int
	appendPage bool
	items      []boardTopic
	role       boardGroupRole
	pinVersion int64
	hasMore    bool
	err        string
}

type rpAdminResult struct {
	threadID        model.ID
	group           *model.GroupInfo
	linkDetail      *model.GroupLink
	pendingCnt      int
	blockShare      bool
	blockShareKnown bool
	err             string
}

type rpBlockedResult struct {
	threadID model.ID
	page     *blockedMembersPage
	err      string
}

type rpPendingResult struct {
	threadID model.ID
	items    []personChoice
	err      string
}

type rpMutualResult struct {
	threadID model.ID
	items    []mutualGroupItem
	err      string
}

type rpActionResult struct {
	threadID model.ID
	notice   string
	err      string
	reload   rightPanelScreen
	apply    func()
}

type rpSearchState struct {
	focused     bool
	query       string
	preedit     string
	allSelected bool
	box         shellRect
}

type rpMembersState struct {
	loaded        bool
	loading       bool
	err           string
	all           []personChoice
	filtered      []int
	filterQuery   string
	hidden        bool
	versions      map[model.ID]string
	avatarTried   map[model.ID]bool
	profilesCh    chan map[model.ID]personChoice
	stopProfiles  context.CancelFunc
	lastScrollRow int
}

type rpMediaState struct {
	tab          int
	loaded       bool
	loading      bool
	items        []inbox.Message
	hasMore      bool
	after        inbox.Message
	serverCursor model.ID
	senderFilter string
	dateFilter   int
	typeFilter   int
	senders      []string
	note         string
	multiSelect  bool
	picked       map[string]bool
	loadedTab    int
	loadedDate   int
	loadedThread model.ID
}

type rpBoardState struct {
	tab          int
	loaded       bool
	loading      bool
	items        []boardTopic
	role         boardGroupRole
	pinVersion   int64
	hasMore      bool
	page         int
	err          string
	loadedTab    int
	loadedThread model.ID
}

type rpAdminState struct {
	loaded          bool
	loading         bool
	setting         model.GroupSetting
	group           *model.GroupInfo
	linkDetail      *model.GroupLink
	isOwner         bool
	isAdmin         bool
	isCommunity     bool
	isE2EE          bool
	pendingCnt      int
	blockShare      bool
	blockShareKnown bool
	busyKey         string
	err             string

	blockedLoaded  bool
	blockedLoading bool
	blockedItems   []personChoice
	blockedTotal   int
	blockedPage    int
	blockedHasMore bool
	blockedErr     string

	pendingLoaded  bool
	pendingLoading bool
	pendingItems   []personChoice
	pendingErr     string
}

type rpMutualState struct {
	loaded  bool
	loading bool
	items   []mutualGroupItem
	err     string
}

type rightPanelState struct {
	threadID model.ID
	slot     int
	stack    []rightPanelScreen
	scrollY  map[rightPanelScreen]int
	contentH int
	viewH    int
	bounds   shellRect
	hits     []rightHit
	hoverID  int
	hoverTip string
	hoverBox shellRect
	search   rpSearchState

	// GENERAL cached previews & metadata for active thread
	generalLoaded bool
	generalLoad   bool
	mediaPrev     []inbox.Message
	filePrev      []inbox.Message
	linkPrev      []inbox.Message
	groupInfo     *model.GroupInfo
	linkDetail    *model.GroupLink
	pendingCnt    int
	mutualCnt     int
	mutualSource  []mutualGroupItem
	mutualKnown   bool
	cloudUsed     int64
	cloudHasData  bool
	e2eeOn        bool
	lastPageRev   uint64
	lastPageLen   int

	// Sub-view states
	members       rpMembersState
	media         rpMediaState
	board         rpBoardState
	admin         rpAdminState
	mutual        rpMutualState
	productDetail *catalogProductDetail

	// Async coordination (all results drained on SDL main thread in rightPanelPoll)
	ctx                      context.Context
	cancel                   context.CancelFunc
	generalCh                chan rpGeneralResult
	membersCh                chan rpMembersResult
	mediaCh                  chan rpMediaResult
	boardCh                  chan rpBoardResult
	mediaCancel, boardCancel context.CancelFunc
	adminCh                  chan rpAdminResult
	blockedCh                chan rpBlockedResult
	pendingCh                chan rpPendingResult
	mutualCh                 chan rpMutualResult
	actionCh                 chan rpActionResult
	nextHitSeq               int
}

var rightPanel = newRightPanelState()

func newRightPanelState() *rightPanelState {
	return &rightPanelState{
		slot:    -1,
		stack:   []rightPanelScreen{rpGeneral},
		scrollY: map[rightPanelScreen]int{},
		hoverID: -1,
		media: rpMediaState{
			picked: map[string]bool{},
		},
		members: rpMembersState{
			avatarTried: map[model.ID]bool{},
		},
	}
}

func (rp *rightPanelState) ensureInit() {
	if len(rp.stack) == 0 {
		rp.stack = []rightPanelScreen{rpGeneral}
	}
	if rp.scrollY == nil {
		rp.scrollY = map[rightPanelScreen]int{}
	}
	if rp.media.picked == nil {
		rp.media.picked = map[string]bool{}
	}
	if rp.members.avatarTried == nil {
		rp.members.avatarTried = map[model.ID]bool{}
	}
}

func (rp *rightPanelState) current() rightPanelScreen {
	rp.ensureInit()
	return rp.stack[len(rp.stack)-1]
}

func (rp *rightPanelState) scrollOffset() int {
	rp.ensureInit()
	return rp.scrollY[rp.current()]
}

func (rp *rightPanelState) setScrollOffset(v int) {
	rp.ensureInit()
	maxScroll := max(0, rp.contentH-rp.viewH)
	if v < 0 {
		v = 0
	}
	if v > maxScroll {
		v = maxScroll
	}
	rp.scrollY[rp.current()] = v
}

func (rp *rightPanelState) clearSearch() {
	rp.search.focused = false
	rp.search.query = ""
	rp.search.preedit = ""
	rp.search.allSelected = false
	rp.search.box = shellRect{}
	if focus == "rpSearch" {
		focus = ""
	}
}

func (rp *rightPanelState) cancelPending() {
	rp.stopMediaLoad()
	rp.stopBoardLoad()
	if rp.cancel != nil {
		rp.cancel()
		rp.cancel = nil
	}
	rp.ctx = nil
	if rp.members.stopProfiles != nil {
		rp.members.stopProfiles()
		rp.members.stopProfiles = nil
	}
	rp.members.profilesCh = nil
	rp.generalCh = nil
	rp.membersCh = nil
	rp.adminCh = nil
	rp.blockedCh = nil
	rp.pendingCh = nil
	rp.mutualCh = nil
	rp.actionCh = nil
}

func (rp *rightPanelState) activeCtx() context.Context {
	if rp.ctx != nil && rp.ctx.Err() == nil {
		return rp.ctx
	}
	base := context.Background()
	if online != nil && online.ctx != nil {
		base = online.ctx
	}
	rp.ctx, rp.cancel = context.WithCancel(base)
	return rp.ctx
}

func (rp *rightPanelState) currentSlotAndRow() (int, inbox.Row, bool) {
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		return selected, groups.rows[selected], true
	}
	if selected >= 0 && selected < len(people) {
		return selected, inbox.Row{
			ID:      model.ID(strconv.Itoa(selected)),
			Name:    people[selected].name,
			Members: people[selected].count,
			Direct:  people[selected].count == 0,
			Friend:  people[selected].count == 0,
		}, true
	}
	return -1, inbox.Row{}, false
}

func (rp *rightPanelState) syncThreadIfChanged() {
	slot, row, ok := rp.currentSlotAndRow()
	if !ok {
		return
	}
	if rp.slot != slot || rp.threadID != row.ID {
		resetRightPanel()
		rp.slot = slot
		rp.threadID = row.ID
	}
}

func (rp *rightPanelState) nextHoverID() int {
	rp.nextHitSeq++
	return rp.nextHitSeq
}

func (rp *rightPanelState) addHit(h rightHit) {
	if h.w <= 0 || h.h <= 0 {
		return
	}
	rp.hits = append(rp.hits, h)
}

func (rp *rightPanelState) addClippedHit(clipY, clipH int, h rightHit) {
	y0 := max(h.y, clipY)
	y1 := min(h.y+h.h, clipY+clipH)
	if y1 <= y0 || h.w <= 0 {
		return
	}
	h.y = y0
	h.h = y1 - y0
	rp.hits = append(rp.hits, h)
}

func (rp *rightPanelState) push(s rightPanelScreen) {
	rp.ensureInit()
	rp.syncThreadIfChanged()
	if rp.current() == s {
		rp.ensureScreenLoaded(s)
		return
	}
	if s == rpGeneral {
		rp.stack = []rightPanelScreen{rpGeneral}
	} else {
		rp.stack = append(rp.stack, s)
	}
	rp.scrollY[s] = 0
	rp.clearSearch()
	rp.hoverID = -1
	rp.hoverTip = ""
	rp.ensureScreenLoaded(s)
}

// --- Exact Cross-Wave Contract (4A & 4B) ---

func openRightPanelScreen(s rightPanelScreen) {
	infoOpen = true
	rightPanel.ensureInit()
	rightPanel.syncThreadIfChanged()
	if s == rpGeneral {
		rightPanel.stack = []rightPanelScreen{rpGeneral}
		rightPanel.scrollY[rpGeneral] = 0
		rightPanel.clearSearch()
		rightPanel.ensureScreenLoaded(rpGeneral)
		return
	}
	switch s {
	case rpMembers, rpMedia, rpBoard, rpReminders, rpGroupSetting, rpMutualGroups, rpProductDetail:
		rightPanel.stack = []rightPanelScreen{rpGeneral, s}
	case rpApprovalQueue, rpBlockedMembers, rpOwnerAdmin:
		if len(rightPanel.stack) == 0 {
			rightPanel.stack = []rightPanelScreen{rpGeneral}
		}
		if rightPanel.current() != s {
			rightPanel.stack = append(rightPanel.stack, s)
		}
	default:
		rightPanel.push(s)
		return
	}
	rightPanel.scrollY[s] = 0
	rightPanel.clearSearch()
	rightPanel.hoverID = -1
	rightPanel.hoverTip = ""
	rightPanel.ensureScreenLoaded(s)
}

func openRightPanelMediaTab(tab int) {
	if tab < libraryTabMedia || tab > libraryTabLink {
		tab = libraryTabMedia
	}
	// "Xem tất cả" starts an unfiltered view, even after returning
	// from a different category via the header's back button.
	rightPanel.media.senderFilter = ""
	rightPanel.media.dateFilter = libraryDateAll
	rightPanel.media.typeFilter = 0
	rightPanel.media.tab = tab
	rightPanel.media.multiSelect = false
	rightPanel.media.picked = map[string]bool{}
	rightPanel.media.loaded = false
	openRightPanelScreen(rpMedia)
}

func openRightPanelProductDetail(detail *catalogProductDetail) {
	rightPanel.productDetail = detail
	openRightPanelScreen(rpProductDetail)
}

func resetRightPanel() {
	rightPanel.cancelPending()
	rightPanel.stack = []rightPanelScreen{rpGeneral}
	rightPanel.scrollY = map[rightPanelScreen]int{}
	rightPanel.hits = nil
	rightPanel.hoverID = -1
	rightPanel.hoverTip = ""
	rightPanel.clearSearch()

	rightPanel.generalLoaded = false
	rightPanel.generalLoad = false
	rightPanel.mediaPrev = nil
	rightPanel.filePrev = nil
	rightPanel.linkPrev = nil
	rightPanel.groupInfo = nil
	rightPanel.linkDetail = nil
	rightPanel.pendingCnt = 0
	rightPanel.mutualCnt = 0
	rightPanel.mutualSource = nil
	rightPanel.mutualKnown = false
	rightPanel.cloudUsed = 0
	rightPanel.cloudHasData = false
	rightPanel.e2eeOn = false

	rightPanel.members = rpMembersState{avatarTried: map[model.ID]bool{}}
	rightPanel.media = rpMediaState{picked: map[string]bool{}}
	rightPanel.board = rpBoardState{pinVersion: -1}
	rightPanel.admin = rpAdminState{}
	rightPanel.mutual = rpMutualState{}

	slot, row, ok := rightPanel.currentSlotAndRow()
	if ok {
		rightPanel.slot = slot
		rightPanel.threadID = row.ID
	} else {
		rightPanel.slot = -1
		rightPanel.threadID = ""
	}
}

func drawRightPanel(x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	rp := rightPanel
	rp.ensureInit()
	rp.syncThreadIfChanged()
	rp.bounds = shellRect{X: x, Y: y, W: w, H: h}
	rp.hits = rp.hits[:0]
	rp.nextHitSeq = 0
	rp.viewH = max(0, h-headerH)

	p := theme
	rpFill(x, y, w, h, p.bg)
	rpFill(x, y, 1, h, p.line)

	slot, row, ok := rp.currentSlotAndRow()
	if !ok {
		rp.drawHeader(x, y, w, "Thông tin hội thoại", false, nil)
		rpCenter(x+w/2, y+headerH+48, pcFontBody, "Chưa chọn cuộc trò chuyện", p.sub, 0)
		return
	}

	// Refresh local preview automatically when page length changes on GENERAL.
	if groups != nil && rp.current() == rpGeneral {
		pageLen := len(groups.page)
		if !rp.generalLoaded && !rp.generalLoad {
			rp.loadGeneralAsync(slot, row)
		} else if rp.lastPageLen != pageLen {
			rp.lastPageLen = pageLen
			if local != nil {
				rp.refreshLocalGeneralPreview(slot, row)
			}
		}
	}

	switch rp.current() {
	case rpGeneral:
		rp.drawGeneral(x, y, w, h, slot, row)
	case rpMembers:
		rp.drawMembers(x, y, w, h, slot, row)
	case rpMedia:
		rp.drawMedia(x, y, w, h, slot, row)
	case rpBoard:
		rp.drawBoard(x, y, w, h, slot, row, false)
	case rpReminders:
		rp.drawBoard(x, y, w, h, slot, row, true)
	case rpGroupSetting:
		rp.drawGroupSetting(x, y, w, h, slot, row)
	case rpApprovalQueue:
		rp.drawApprovalQueue(x, y, w, h, slot, row)
	case rpBlockedMembers:
		rp.drawBlockedMembers(x, y, w, h, slot, row)
	case rpOwnerAdmin:
		rp.drawOwnerAdmin(x, y, w, h, slot, row)
	case rpMutualGroups:
		rp.drawMutualGroups(x, y, w, h, slot, row)
	case rpProductDetail:
		rp.drawProductDetail(x, y, w, h, slot, row)
	default:
		rp.drawGeneral(x, y, w, h, slot, row)
	}

	// Optional floating tooltip for ? help icons & icon buttons inside right panel.
	if rp.hoverTip != "" && rp.hoverBox.W > 0 {
		rp.drawInlineTooltip(x, y, w, h, rp.hoverTip, rp.hoverBox)
	}
}

func rpCanDraw() bool {
	return renderer != 0 && api.RenderSetClipRect != nil && api.RenderFillRect != nil
}

func rpFill(x, y, w, h int, c uint32) {
	if rpCanDraw() {
		fill(x, y, w, h, c)
	}
}
func rpBox(x, y, w, h, r int, c uint32) {
	if rpCanDraw() {
		box(x, y, w, h, r, c)
	}
}
func rpBoxAlpha(x, y, w, h, r int, c uint32, a uint8) {
	if rpCanDraw() {
		boxAlpha(x, y, w, h, r, c, a)
	}
}
func rpStrokeBoxAlpha(x, y, w, h, r int, c uint32, a uint8) {
	if rpCanDraw() {
		strokeBoxAlpha(x, y, w, h, r, c, a)
	}
}
func rpCircle(x, y, d int, c uint32) {
	if rpCanDraw() {
		circle(x, y, d, c)
	}
}
func rpIco(name string, x, y, sz int, c uint32) {
	if rpCanDraw() {
		ico(name, x, y, sz, c)
	}
}
func rpStr(x, cy, sz int, s string, c uint32, style int) {
	if rpCanDraw() {
		str(x, cy, sz, s, c, style)
	}
}
func rpCenter(x, y, sz int, s string, c uint32, style int) {
	if rpCanDraw() {
		center(x, y, sz, s, c, style)
	}
}
func rpEnd(x, y, sz int, s string, c uint32, style int) {
	if rpCanDraw() {
		end(x, y, sz, s, c, style)
	}
}
func rpClipPush(x, y, w, h int) {
	if rpCanDraw() {
		clipPush(x, y, w, h)
	}
}
func rpClipPop() {
	if rpCanDraw() {
		clipPop()
	}
}
func rpDrawInfoToggle(x, cy int, on bool) {
	if rpCanDraw() {
		drawInfoToggle(x, cy, on)
	}
}
func rpDrawScrollbar(x, y, trackH, total, visible, offset int) {
	if rpCanDraw() {
		drawScrollbar(x, y, trackH, total, visible, offset)
	}
}
func rpUser(i, x, y, d int) {
	if rpCanDraw() {
		user(i, x, y, d)
	}
}
func rpPhoto(name string, x, y, w, h, r int) {
	if rpCanDraw() {
		photo(name, x, y, w, h, r)
	}
}
func rpDrawMemberAvatar(slot int, uid, name, avatar string, x, y, d int) {
	if rpCanDraw() {
		drawMemberAvatar(slot, uid, name, avatar, x, y, d)
	}
}
func rpDrawAdminKeyBadge(role string, ax, ay, d int) {
	if rpCanDraw() {
		drawAdminKeyBadge(role, ax, ay, d)
	}
}
func rpDrawPreview(t *tex, x, y, w, h int) {
	if rpCanDraw() {
		drawPreview(t, x, y, w, h)
	}
}

func (rp *rightPanelState) ensureHitsFresh() {
	if !panel() && !panelOverlay() {
		return
	}
	expected := shellRect{X: detailsLeft(), Y: titleH, W: rightW, H: max(0, H-titleH)}
	slot, row, ok := rp.currentSlotAndRow()
	stale := rp.bounds != expected || len(rp.hits) == 0 || (ok && (rp.slot != slot || rp.threadID != row.ID))
	if stale {
		drawRightPanel(expected.X, expected.Y, expected.W, expected.H)
	}
}

func rightPanelClick(x, y int) bool {
	rp := rightPanel
	rp.ensureHitsFresh()
	if !rp.bounds.contains(x, y) {
		if rp.search.focused {
			rp.search.focused = false
			if focus == "rpSearch" {
				focus = ""
			}
		}
		return false
	}
	clickedSearch := rp.search.box.contains(x, y)
	if !clickedSearch && rp.search.focused {
		rp.search.focused = false
		if focus == "rpSearch" {
			focus = ""
		}
	}
	for i := len(rp.hits) - 1; i >= 0; i-- {
		h := rp.hits[i]
		if h.contains(x, y) {
			if h.onClick != nil {
				h.onClick(x, y)
			}
			return true
		}
	}
	return true
}

func rightPanelRightClick(x, y int) bool {
	rp := rightPanel
	rp.ensureHitsFresh()
	if !rp.bounds.contains(x, y) {
		return false
	}
	for i := len(rp.hits) - 1; i >= 0; i-- {
		h := rp.hits[i]
		if h.contains(x, y) && h.onRightClick != nil {
			h.onRightClick(x, y)
			return true
		}
	}
	return true
}

func rightPanelWheel(x, y, dy int) bool {
	rp := rightPanel
	if rp.contentH == 0 && len(rp.hits) == 0 {
		rp.ensureHitsFresh()
	}
	if !rp.bounds.contains(x, y) || dy == 0 {
		return false
	}
	prev := rp.scrollOffset()
	rp.setScrollOffset(prev - 48*normalizeTimelineWheel(dy))
	// Trigger infinite scroll when near bottom of rpMedia.
	if rp.current() == rpMedia && rp.media.hasMore && !rp.media.loading && rp.scrollOffset()+rp.viewH >= rp.contentH-180 {
		if slot, row, ok := rp.currentSlotAndRow(); ok {
			rp.loadMediaAsync(slot, row, true)
		}
	}
	return true
}

func rightPanelHover(x, y int) bool {
	rp := rightPanel
	rp.ensureHitsFresh()
	prevID := rp.hoverID
	prevTip := rp.hoverTip
	if !rp.bounds.contains(x, y) {
		rp.hoverID = -1
		rp.hoverTip = ""
		rp.hoverBox = shellRect{}
		return prevID != -1 || prevTip != ""
	}
	nextID := -1
	nextTip := ""
	var nextBox shellRect
	for i := len(rp.hits) - 1; i >= 0; i-- {
		h := rp.hits[i]
		if h.contains(x, y) {
			nextID = h.hoverID
			nextTip = h.tooltip
			nextBox = shellRect{X: h.x, Y: h.y, W: h.w, H: h.h}
			break
		}
	}
	rp.hoverID = nextID
	rp.hoverTip = nextTip
	rp.hoverBox = nextBox
	return nextID != prevID || nextTip != prevTip
}

func rightPanelKey(code int, mods uint16) bool {
	rp := rightPanel
	if !rp.search.focused && focus != "rpSearch" {
		return false
	}
	ctrl := mods&0x00c0 != 0 || mods&0x0c00 != 0
	switch {
	case code == 27:
		if rp.search.preedit != "" {
			rp.search.preedit = ""
			return true
		}
		if rp.search.query != "" {
			rp.search.query = ""
			rp.search.allSelected = false
			rp.onSearchChanged()
			return true
		}
		rp.search.focused = false
		if focus == "rpSearch" {
			focus = ""
		}
		return true
	case ctrl && (code == 'a' || code == 'A'):
		if rp.search.query != "" {
			rp.search.allSelected = true
		}
		return true
	case code == 8:
		rp.search.preedit = ""
		if rp.search.allSelected {
			rp.search.query = ""
			rp.search.allSelected = false
			rp.onSearchChanged()
			return true
		}
		if len(rp.search.query) > 0 {
			_, sz := utf8.DecodeLastRuneInString(rp.search.query)
			rp.search.query = rp.search.query[:len(rp.search.query)-sz]
			rp.onSearchChanged()
		}
		return true
	case code == 13:
		return true
	}
	return false
}

func rightPanelTextInput(text string) bool {
	rp := rightPanel
	if !rp.search.focused && focus != "rpSearch" {
		return false
	}
	text = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(text)
	if text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	rp.search.preedit = ""
	if rp.search.allSelected {
		rp.search.query = ""
		rp.search.allSelected = false
	}
	if utf8.RuneCountInString(rp.search.query)+utf8.RuneCountInString(text) > 100 {
		return true
	}
	rp.search.query += text
	rp.onSearchChanged()
	return true
}

func rightPanelSetComposition(text string) bool {
	rp := rightPanel
	if !rp.search.focused && focus != "rpSearch" {
		return false
	}
	return setPlainComposition(&rp.search.preedit, text)
}

func rightPanelActiveTextRect() (rect, bool) {
	rp := rightPanel
	if !rp.search.focused && focus != "rpSearch" {
		return rect{}, false
	}
	b := rp.search.box
	if b.W <= 0 || b.H <= 0 {
		return rect{}, false
	}
	tx := b.X + 34
	tw := width(rp.search.query+rp.search.preedit, pcFontBody, 0)
	cx := min(b.right()-26, tx+tw)
	return rr(cx, b.Y+max(2, (b.H-18)/2), 2, 18), true
}

func rightPanelBack() bool {
	rp := rightPanel
	rp.ensureInit()
	if rp.search.focused {
		rp.search.focused = false
		if focus == "rpSearch" {
			focus = ""
		}
		return true
	}
	if len(rp.stack) > 1 {
		rp.stack = rp.stack[:len(rp.stack)-1]
		rp.clearSearch()
		rp.hoverID = -1
		rp.hoverTip = ""
		rp.ensureScreenLoaded(rp.current())
		return true
	}
	return false
}

func rightPanelPoll() bool {
	rp := rightPanel
	changed := false

	if rp.generalCh != nil {
		select {
		case res := <-rp.generalCh:
			rp.generalCh = nil
			rp.generalLoad = false
			if res.threadID == rp.threadID {
				if res.missingCode != 0 && res.availability.id == res.threadID && res.availability.unavailable(res.missingCode) {
					return true
				}
				rp.generalLoaded = true
				rp.mediaPrev = res.media
				rp.filePrev = res.files
				rp.linkPrev = res.links
				if res.groupInfo != nil {
					publishPanelGroupPolicy(res.threadID, res.groupInfo)
					rp.groupInfo = res.groupInfo
					rp.admin.group = res.groupInfo
					rp.admin.setting = res.groupInfo.Setting
				}
				rp.linkDetail = res.linkDetail
				rp.pendingCnt = res.pendingCnt
				rp.mutualSource = res.mutualItems
				rp.mutualKnown = res.mutualKnown
				rp.cloudUsed = res.cloudUsed
				rp.cloudHasData = res.hasCloud
				rp.e2eeOn = res.e2eeOn
				changed = true
			}
		default:
		}
	}

	if rp.membersCh != nil {
		select {
		case res := <-rp.membersCh:
			rp.membersCh = nil
			rp.members.loading = false
			if res.threadID == rp.threadID {
				rp.members.loaded = true
				rp.members.err = res.err
				if res.group != nil {
					publishPanelGroupPolicy(res.threadID, res.group)
					rp.groupInfo = res.group
					rp.members.versions = extractGroupMemVerMap(res.group)
					if groups != nil && groups.store != nil {
						groups.store.DescribeWithAvatar(res.threadID, res.group.Name, res.group.TotalMember, res.group.Avatar)
					}
				}
				rp.members.all = res.all
				rp.members.hidden = res.hidden
				if res.pending >= 0 {
					rp.pendingCnt = res.pending
				}
				rp.members.filterQuery = "\x00" // force refilter
				rp.rebuildFilteredMembers()
				changed = true
			}
		default:
		}
	}

	if rp.members.profilesCh != nil {
		select {
		case profiles := <-rp.members.profilesCh:
			rp.members.profilesCh = nil
			rp.members.stopProfiles = nil
			updated := false
			for i := range rp.members.all {
				p := &rp.members.all[i]
				if v, ok := profiles[p.id]; ok {
					if v.name != "" && (p.name == "" || strings.HasPrefix(p.name, "Thành viên ")) {
						p.name = v.name
						updated = true
					}
					if av := normalizeTrustedAvatarURL(v.avatar); av != "" && p.avatar == "" {
						p.avatar = av
						updated = true
					}
				}
			}
			if updated {
				rp.members.filterQuery = "\x00"
				rp.rebuildFilteredMembers()
				changed = true
			}
		default:
		}
	} else if rp.current() == rpMembers && rp.members.loaded && len(rp.members.filtered) > 0 {
		rp.startMemberViewportHydration()
	}

	if rp.mediaCh != nil {
		select {
		case res := <-rp.mediaCh:
			rp.stopMediaLoad()
			if res.threadID == rp.threadID && res.tab == rp.media.tab && res.dateFilter == rp.media.dateFilter {
				rp.media.loaded = true
				rp.media.loadedTab = res.tab
				rp.media.loadedThread = res.threadID
				rp.media.loadedDate = res.dateFilter
				if res.appendPage {
					rp.media.items = mergeLibraryItems(rp.media.items, res.items)
				} else {
					rp.media.items = res.items
				}
				rp.media.hasMore = res.hasMore
				rp.media.serverCursor = res.nextServerID
				if len(res.items) > 0 {
					last := res.items[len(res.items)-1]
					rp.media.after = inbox.Message{ID: last.ID, At: last.At}
				}
				rp.media.note = res.note
				rp.collectMediaSenders()
				changed = true
			}
		default:
		}
	}

	if rp.boardCh != nil {
		select {
		case res := <-rp.boardCh:
			rp.stopBoardLoad()
			if res.threadID == rp.threadID && res.tab == rp.board.tab {
				rp.board.loaded = true
				rp.board.loadedTab = res.tab
				rp.board.loadedThread = res.threadID
				rp.board.err = res.err
				if res.err == "" {
					rp.board.page = max(1, res.page)
				}
				rp.board.role = res.role
				if res.pinVersion >= 0 {
					rp.board.pinVersion = res.pinVersion
				}
				if res.appendPage {
					rp.board.items = append(rp.board.items, res.items...)
				} else {
					rp.board.items = res.items
				}
				rp.board.hasMore = res.hasMore
				changed = true
			}
		default:
		}
	}

	if rp.adminCh != nil {
		select {
		case res := <-rp.adminCh:
			rp.adminCh = nil
			rp.admin.loading = false
			if res.threadID == rp.threadID {
				rp.admin.loaded = true
				rp.admin.err = res.err
				if res.group != nil {
					publishPanelGroupPolicy(res.threadID, res.group)
					rp.groupInfo = res.group
					rp.admin.group = res.group
					rp.admin.setting = res.group.Setting
					var selfID model.ID
					if online != nil && online.c != nil {
						selfID = online.c.SelfID()
					}
					role := resolveGroupRole(res.group, selfID)
					rp.admin.isOwner = role.isOwner()
					rp.admin.isAdmin = role.isAdmin()
					rp.admin.isCommunity = isCommunityGroup(res.group)
					rp.admin.isE2EE = isGroupE2EEEnabled(res.group)
				}
				rp.admin.linkDetail = res.linkDetail
				rp.linkDetail = res.linkDetail
				rp.admin.pendingCnt = res.pendingCnt
				rp.pendingCnt = res.pendingCnt
				rp.admin.blockShare = res.blockShare
				rp.admin.blockShareKnown = res.blockShareKnown
				if res.blockShareKnown {
					setBlockSharingPolicy(res.threadID, res.blockShare)
				}
				changed = true
			}
		default:
		}
	}

	if rp.blockedCh != nil {
		select {
		case res := <-rp.blockedCh:
			rp.blockedCh = nil
			rp.admin.blockedLoading = false
			if res.threadID == rp.threadID {
				rp.admin.blockedLoaded = true
				rp.admin.blockedErr = res.err
				if res.page != nil {
					rp.admin.blockedItems = res.page.Items
					rp.admin.blockedTotal = res.page.Total
					rp.admin.blockedPage = res.page.Page
					rp.admin.blockedHasMore = res.page.HasMore
				}
				changed = true
			}
		default:
		}
	}

	if rp.pendingCh != nil {
		select {
		case res := <-rp.pendingCh:
			rp.pendingCh = nil
			rp.admin.pendingLoading = false
			if res.threadID == rp.threadID {
				rp.admin.pendingLoaded = true
				rp.admin.pendingErr = res.err
				rp.admin.pendingItems = res.items
				rp.admin.pendingCnt = len(res.items)
				rp.pendingCnt = len(res.items)
				changed = true
			}
		default:
		}
	}

	if rp.mutualCh != nil {
		select {
		case res := <-rp.mutualCh:
			rp.mutualCh = nil
			rp.mutual.loading = false
			if res.threadID == rp.threadID {
				rp.mutual.loaded = true
				rp.mutualSource = res.items
				rp.mutual.items = res.items
				rp.mutual.err = res.err
				rp.mutualCnt = len(rp.mutual.items)
				rp.mutualKnown = res.err == ""
				changed = true
			}
		default:
		}
	}

	if rp.actionCh != nil {
		select {
		case res := <-rp.actionCh:
			rp.actionCh = nil
			rp.admin.busyKey = ""
			if res.apply != nil {
				res.apply()
			}
			if res.err != "" {
				notice(res.err)
			} else if res.notice != "" {
				notice(res.notice)
			}
			if res.threadID == rp.threadID && res.reload != 0 {
				rp.reloadScreen(res.reload)
			}
			changed = true
		default:
		}
	}

	return changed
}

func (rp *rightPanelState) onSearchChanged() {
	rp.setScrollOffset(0)
	if rp.current() == rpMembers {
		rp.rebuildFilteredMembers()
	}
}

func (rp *rightPanelState) ensureScreenLoaded(s rightPanelScreen) {
	slot, row, ok := rp.currentSlotAndRow()
	if !ok {
		return
	}
	switch s {
	case rpGeneral:
		if !rp.generalLoaded && !rp.generalLoad {
			rp.loadGeneralAsync(slot, row)
		}
	case rpMembers:
		if !rp.members.loaded && !rp.members.loading {
			rp.loadMembersAsync(slot, row)
		}
	case rpMedia:
		if !rp.media.loaded || rp.media.loadedTab != rp.media.tab || rp.media.loadedThread != row.ID || rp.media.loadedDate != rp.media.dateFilter {
			rp.loadMediaAsync(slot, row, false)
		}
	case rpBoard:
		wantTab := rp.board.tab
		if wantTab == boardTabReminders {
			wantTab = boardTabAll
		}
		if row.Direct && wantTab != boardTabPins && wantTab != boardTabReminders {
			wantTab = boardTabPins
		}
		rp.board.tab = wantTab
		if !rp.board.loaded || rp.board.loadedTab != wantTab || rp.board.loadedThread != row.ID {
			rp.loadBoardAsync(slot, row, wantTab, false)
		}
	case rpReminders:
		rp.board.tab = boardTabReminders
		if !rp.board.loaded || rp.board.loadedTab != boardTabReminders || rp.board.loadedThread != row.ID {
			rp.loadBoardAsync(slot, row, boardTabReminders, false)
		}
	case rpGroupSetting:
		if !rp.admin.loaded && !rp.admin.loading {
			rp.loadAdminAsync(slot, row)
		}
	case rpApprovalQueue:
		if !rp.admin.pendingLoaded && !rp.admin.pendingLoading {
			rp.loadPendingAsync(slot, row)
		}
	case rpBlockedMembers:
		if !rp.admin.blockedLoaded && !rp.admin.blockedLoading {
			rp.loadBlockedAsync(slot, row, 1)
		}
	case rpOwnerAdmin:
		if !rp.admin.loaded && !rp.admin.loading {
			rp.loadAdminAsync(slot, row)
		}
		if !rp.members.loaded && !rp.members.loading {
			rp.loadMembersAsync(slot, row)
		}
	case rpMutualGroups:
		if !rp.mutual.loaded && !rp.mutual.loading {
			rp.loadMutualAsync(slot, row)
		}
	}
}

func (rp *rightPanelState) reloadScreen(s rightPanelScreen) {
	slot, row, ok := rp.currentSlotAndRow()
	if !ok {
		return
	}
	switch s {
	case rpGeneral:
		rp.generalLoaded = false
		rp.loadGeneralAsync(slot, row)
	case rpMembers:
		rp.members.loaded = false
		rp.loadMembersAsync(slot, row)
	case rpMedia:
		rp.media.loaded = false
		rp.loadMediaAsync(slot, row, false)
	case rpBoard:
		rp.board.loaded = false
		rp.loadBoardAsync(slot, row, rp.board.tab, false)
	case rpReminders:
		rp.board.loaded = false
		rp.loadBoardAsync(slot, row, boardTabReminders, false)
	case rpGroupSetting:
		rp.admin.loaded = false
		rp.loadAdminAsync(slot, row)
	case rpApprovalQueue:
		rp.admin.pendingLoaded = false
		rp.loadPendingAsync(slot, row)
	case rpBlockedMembers:
		rp.admin.blockedLoaded = false
		rp.loadBlockedAsync(slot, row, max(1, rp.admin.blockedPage))
	case rpOwnerAdmin:
		rp.admin.loaded = false
		rp.members.loaded = false
		rp.loadAdminAsync(slot, row)
		rp.loadMembersAsync(slot, row)
	case rpMutualGroups:
		rp.mutual.loaded = false
		rp.loadMutualAsync(slot, row)
	}
}

// --- Async Loaders (Reusing Existing Backend Services) ---

func rpKnownDirectPeers() []personChoice {
	if groups == nil {
		return nil
	}
	var peers []personChoice
	for j, r := range groups.rows {
		if !r.Direct {
			continue
		}
		uid := socialStripUserID(r.ID)
		if uid.IsEmpty() || uid == "0" {
			continue
		}
		nm := r.Name
		if j < len(people) && people[j].name != "" {
			nm = people[j].name
		}
		if live {
			nm = contactAliases.resolveName(uid, nm)
		}
		peers = append(peers, personChoice{
			id:     uid,
			slot:   j,
			name:   nm,
			avatar: normalizeTrustedAvatarURL(r.Avatar),
		})
	}
	return peers
}

func (rp *rightPanelState) refreshLocalGeneralPreview(slot int, row inbox.Row) {
	rp.generalLoaded = true
	if local != nil {
		media := collectSampleLibraryItems(slot, libraryTabMedia)
		files := collectSampleLibraryItems(slot, libraryTabFile)
		links := collectSampleLibraryItems(slot, libraryTabLink)
		if len(media) > 8 {
			media = media[:8]
		}
		if len(files) > 3 {
			files = files[:3]
		}
		if len(links) > 3 {
			links = links[:3]
		}
		rp.mediaPrev, rp.filePrev, rp.linkPrev = media, files, links
		if row.Direct && !isCloudThreadSlot(slot) {
			rp.mutualCnt = len(local.commonGroups(slot))
			rp.mutualKnown = true
		}
		return
	}
	var page []inbox.Message
	if groups != nil {
		page = slices.Clone(groups.page)
	}
	rp.mediaPrev, rp.filePrev, rp.linkPrev = loadThreadMediaPreviews(context.Background(), nil, nil, row.ID, row.Direct, page)
}

func (rp *rightPanelState) loadGeneralAsync(slot int, row inbox.Row) {
	if local != nil || online == nil || online.wg == nil {
		rp.refreshLocalGeneralPreview(slot, row)
		return
	}
	rp.generalLoad = true
	tid := row.ID
	direct := row.Direct
	cloud := isCloudThreadSlot(slot)
	var pageCopy []inbox.Message
	if groups != nil {
		pageCopy = slices.Clone(groups.page)
	}
	extras, showGroups := &online.peerExtras, rowShowsPeerGroups(row)
	c := online.c
	a := online.archive
	ch := make(chan rpGeneralResult, 1)
	rp.generalCh = ch
	baseCtx := rp.activeCtx()
	check := watchGroupAvailability(tid)
	online.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		defer cancel()
		res := rpGeneralResult{threadID: tid}
		res.media, res.files, res.links = loadThreadMediaPreviews(ctx, c, a, tid, direct, pageCopy)
		if cloud && a != nil {
			if st, err := a.threadStat(ctx, tid); err == nil {
				res.cloudUsed = st.size + a.diskBytes()
				res.hasCloud = true
			}
		}
		if !direct && c != nil && c.Group != nil && validID(model.ID(tid.StripGroupPrefix())) {
			if g, err := c.Group.GetInfo(ctx, tid); err == nil && g != nil {
				res.groupInfo = g
				res.e2eeOn = isGroupE2EEEnabled(g)
				if resolveGroupRole(g, c.SelfID()).isAdmin() {
					if cnt, err := countPendingApprovals(ctx, c, tid); err == nil {
						res.pendingCnt = cnt
					}
				}
			} else if code := missingGroupCode(err); code != 0 && ctx.Err() == nil {
				res.availability, res.missingCode = check, code
				ch <- res
				wakeUI()
				return
			}
			if ld, err := c.Group.GetLinkDetail(ctx, tid); err == nil {
				res.linkDetail = ld
			}
		} else if direct && !cloud && showGroups {
			list, err := extras.groups(ctx, c, socialStripUserID(tid))
			res.mutualItems, res.mutualKnown = list, err == nil
		}
		ch <- res
		wakeUI()
	})
}

func (rp *rightPanelState) loadMembersAsync(slot int, row inbox.Row) {
	tid := row.ID
	if local != nil {
		list := local.roster(slot)
		rp.members.loaded = true
		rp.members.loading = false
		rp.members.err = ""
		rp.members.hidden = false
		rp.members.all = sortGroupMembersUpstream(list, nil, "self")
		rp.members.filterQuery = "\x00"
		rp.rebuildFilteredMembers()
		return
	}
	if online == nil || online.c == nil || online.wg == nil {
		rp.members.loaded = true
		rp.members.loading = false
		rp.members.all = nil
		rp.rebuildFilteredMembers()
		return
	}
	rp.members.loading = true
	rp.members.err = ""
	rp.members.avatarTried = map[model.ID]bool{}
	peers := rpKnownDirectPeers()
	c := online.c
	ch := make(chan rpMembersResult, 1)
	rp.membersCh = ch
	baseCtx := rp.activeCtx()
	online.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		g, err := c.Group.GetInfo(ctx, tid)
		if err != nil {
			ch <- rpMembersResult{threadID: tid, err: "Không tải được danh sách thành viên"}
			wakeUI()
			return
		}
		if g == nil || g.GroupID.StripGroupPrefix() != tid.StripGroupPrefix() {
			ch <- rpMembersResult{threadID: tid, err: "Thông tin nhóm không khớp"}
			wakeUI()
			return
		}
		selfID := c.SelfID()
		vis, hidden := visibleGroupRoster(g, selfID, peers)
		sorted := sortGroupMembersUpstream(vis, g, selfID)
		pending := -1
		if resolveGroupRole(g, selfID).isAdmin() {
			if cnt, pErr := countPendingApprovals(ctx, c, tid); pErr == nil {
				pending = cnt
			}
		}
		ch <- rpMembersResult{
			threadID: tid,
			group:    g,
			all:      sorted,
			hidden:   hidden,
			pending:  pending,
		}
		wakeUI()
	})
}

func (rp *rightPanelState) rebuildFilteredMembers() {
	q := strings.TrimSpace(rp.search.query)
	if rp.members.filterQuery == q && rp.members.filtered != nil {
		return
	}
	rp.members.filterQuery = q
	needle := searchFold(q)
	out := make([]int, 0, len(rp.members.all))
	for i, m := range rp.members.all {
		if needle == "" || strings.Contains(searchFold(m.name+" "+m.role+" "+m.id.String()), needle) {
			out = append(out, i)
		}
	}
	rp.members.filtered = out
}

func (rp *rightPanelState) startMemberViewportHydration() {
	if rp.members.profilesCh != nil || online == nil || online.c == nil || online.wg == nil {
		return
	}
	startIdx := max(0, rp.members.lastScrollRow-4)
	ids := collectMemberHydrateIDs(rp.members.all, rp.members.filtered, startIdx, rp.members.avatarTried)
	if len(ids) == 0 {
		return
	}
	versions := rp.members.versions
	c := online.c
	ch := make(chan map[model.ID]personChoice, 1)
	ctx, stop := context.WithTimeout(rp.activeCtx(), 10*time.Second)
	rp.members.profilesCh = ch
	rp.members.stopProfiles = stop
	online.wg.Go(func() {
		defer stop()
		ch <- fetchMemberProfileBatch(ctx, c, ids, versions)
		wakeUI()
	})
}

func (rp *rightPanelState) stopMediaLoad() {
	if rp.mediaCancel != nil {
		rp.mediaCancel()
		rp.mediaCancel = nil
	}
	rp.mediaCh = nil
	rp.media.loading = false
}
func (rp *rightPanelState) stopBoardLoad() {
	if rp.boardCancel != nil {
		rp.boardCancel()
		rp.boardCancel = nil
	}
	rp.boardCh = nil
	rp.board.loading = false
}

func (rp *rightPanelState) loadMediaAsync(slot int, row inbox.Row, appendPage bool) {
	tab := rp.media.tab
	if tab < libraryTabMedia || tab > libraryTabLink {
		tab = libraryTabMedia
		rp.media.tab = tab
	}
	dateFilter := rp.media.dateFilter
	// loaded* describes the key of the pending request as well. Repaints
	// must keep polling its existing channel instead of replacing the worker.
	if rp.media.loading && rp.media.loadedThread == row.ID && rp.media.loadedTab == tab && rp.media.loadedDate == dateFilter {
		return
	}
	rp.stopMediaLoad()
	rp.media.loadedTab, rp.media.loadedThread, rp.media.loadedDate = tab, row.ID, dateFilter
	if !appendPage {
		rp.media.loaded = false
		rp.media.after = inbox.Message{}
		rp.media.serverCursor = ""
		rp.media.items = nil
		rp.media.hasMore = false
	}
	if local != nil {
		items := collectSampleLibraryItems(slot, tab)
		rp.media.loaded = true
		rp.media.loading = false
		rp.media.loadedTab = tab
		rp.media.loadedThread = row.ID
		rp.media.loadedDate = rp.media.dateFilter
		rp.media.items = items
		rp.media.hasMore = false
		rp.media.note = ""
		rp.collectMediaSenders()
		return
	}
	if online == nil || online.wg == nil {
		var initItems []inbox.Message
		if groups != nil {
			for _, m := range groups.page {
				if libraryTabForKind(libraryKind(m)) == tab {
					initItems = append(initItems, m)
				}
			}
		}
		rp.media.loaded = true
		rp.media.loading = false
		rp.media.loadedTab = tab
		rp.media.loadedThread = row.ID
		rp.media.items = initItems
		rp.media.hasMore = false
		rp.collectMediaSenders()
		return
	}
	rp.media.loading = true
	tid := row.ID
	direct := row.Direct
	after := rp.media.after
	cursor := rp.media.serverCursor
	var initial []inbox.Message
	if !appendPage && groups != nil {
		for _, m := range groups.page {
			if libraryTabForKind(libraryKind(m)) == tab {
				initial = append(initial, m)
			}
		}
	}
	c := online.c
	a := online.archive
	ch := make(chan rpMediaResult, 1)
	rp.mediaCh = ch
	ctx, cancel := context.WithTimeout(rp.activeCtx(), 20*time.Second)
	rp.mediaCancel = cancel
	online.wg.Go(func() {
		defer cancel()
		items, more, nextID, note := loadMediaStorePage(ctx, c, a, tid, direct, tab, after, cursor, initial)
		ch <- rpMediaResult{
			threadID:     tid,
			tab:          tab,
			dateFilter:   dateFilter,
			appendPage:   appendPage,
			items:        items,
			hasMore:      more,
			nextServerID: nextID,
			note:         note,
		}
		wakeUI()
	})
}

func (rp *rightPanelState) collectMediaSenders() {
	seen := map[string]bool{}
	var names []string
	for _, m := range rp.media.items {
		s := strings.TrimSpace(m.Sender)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		names = append(names, s)
	}
	sort.Strings(names)
	rp.media.senders = names
}

func (rp *rightPanelState) loadBoardAsync(slot int, row inbox.Row, tab int, appendPage bool) {
	if rp.board.loading && rp.board.loadedTab == tab && rp.board.loadedThread == row.ID {
		return
	}
	rp.stopBoardLoad()
	rp.board.tab = tab
	rp.board.loadedTab, rp.board.loadedThread = tab, row.ID
	if !appendPage {
		rp.board.loaded = false
		rp.board.page = 1
		rp.board.items = nil
		rp.board.hasMore = false
		rp.board.err = ""
	}
	if local != nil || online == nil || online.c == nil || online.wg == nil {
		var items []boardTopic
		if tab == boardTabAll || tab == boardTabPins {
			if groups != nil {
				for idx, pm := range groups.board {
					items = append(items, boardTopic{
						ID:      model.ID(strconv.Itoa(idx + 1)),
						Kind:    topicKindMessage,
						Title:   pm.Text,
						Sender:  pm.Sender,
						Message: pm.ID,
					})
				}
			}
		}
		if tab == boardTabAll || tab == boardTabPolls {
			for _, pl := range personal().Polls[row.ID] {
				items = append(items, boardTopic{
					ID:    model.ID(strconv.FormatInt(pl.PollID, 10)),
					Kind:  topicKindPoll,
					Title: pl.Question,
				})
			}
		}
		if tab == boardTabAll || tab == boardTabNotes {
			for _, it := range personal().Items {
				if it.Kind == "note" && (it.Thread == "" || it.Thread == row.ID) {
					items = append(items, boardTopic{Kind: topicKindNote, Title: it.Text, Sender: it.Name, CreateTime: it.Due * 1000})
				}
			}
		}
		if tab == boardTabAll || tab == boardTabReminders {
			for _, it := range personal().Items {
				if it.Kind == "task" && (it.Thread == "" || it.Thread == row.ID) {
					startMS := it.Due * 1000
					items = append(items, boardTopic{Kind: topicKindReminder, Title: it.Text, Sender: it.Name, Start: startMS})
				}
			}
		}
		rp.board.loaded = true
		rp.board.loading = false
		rp.board.loadedTab = tab
		rp.board.loadedThread = row.ID
		rp.board.items = items
		rp.board.hasMore = false
		return
	}
	rp.board.loading = true
	tid := row.ID
	cur := boardCursor{Page: max(1, rp.board.page), ID: "0"}
	if appendPage && len(rp.board.items) > 0 {
		last := rp.board.items[len(rp.board.items)-1]
		cur = boardCursor{Page: rp.board.page + 1, Kind: last.BoardType, ID: last.ID.String()}
	}
	c := online.c
	ch := make(chan rpBoardResult, 1)
	rp.boardCh = ch
	ctx, cancel := context.WithTimeout(rp.activeCtx(), 15*time.Second)
	rp.boardCancel = cancel
	online.wg.Go(func() {
		defer cancel()
		items, role, ver, more, err := fetchBoardTabPage(ctx, c, row, tab, cur, 20)
		errText := ""
		if err != nil {
			errText = "Không tải được bảng tin"
		}
		ch <- rpBoardResult{
			threadID:   tid,
			tab:        tab,
			page:       cur.Page,
			appendPage: appendPage,
			items:      items,
			role:       role,
			pinVersion: ver,
			hasMore:    more,
			err:        errText,
		}
		wakeUI()
	})
}

func (rp *rightPanelState) loadAdminAsync(slot int, row inbox.Row) {
	tid := row.ID
	if local != nil {
		var s model.GroupSetting
		if saved := local.pref("settings/" + tid.String()); saved != "" {
			_ = json.Unmarshal([]byte(saved), &s)
		}
		rp.admin.loaded = true
		rp.admin.loading = false
		rp.admin.setting = s
		rp.admin.isOwner = true
		rp.admin.isAdmin = true
		rp.admin.isCommunity = row.IsCommunity
		rp.admin.isE2EE = row.IsE2EE
		rp.admin.blockShare = policyForThread(tid).BlockSharing
		rp.admin.blockShareKnown = true
		rp.admin.err = ""
		return
	}
	if online == nil || online.c == nil || online.wg == nil {
		rp.admin.loaded = true
		rp.admin.loading = false
		return
	}
	rp.admin.loading = true
	rp.admin.err = ""
	c := online.c
	ch := make(chan rpAdminResult, 1)
	rp.adminCh = ch
	baseCtx := rp.activeCtx()
	online.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		g, err := c.Group.GetInfo(ctx, tid)
		if err != nil {
			ch <- rpAdminResult{threadID: tid, err: "Không tải được cài đặt nhóm"}
			wakeUI()
			return
		}
		res := rpAdminResult{threadID: tid, group: g}
		if ld, lErr := c.Group.GetLinkDetail(ctx, tid); lErr == nil {
			res.linkDetail = ld
		}
		if resolveGroupRole(g, c.SelfID()).isAdmin() {
			if cnt, pErr := countPendingApprovals(ctx, c, tid); pErr == nil {
				res.pendingCnt = cnt
			}
		}
		if c.Conv != nil {
			if rawShare, bErr := c.Conv.GetBlockSharing(ctx); bErr == nil {
				if v, ok := privacySetting(rawShare, model.ID(tid.StripGroupPrefix()), true, "isEnabled"); ok {
					res.blockShareKnown = true
					res.blockShare = v != 0
				}
			}
		}
		ch <- res
		wakeUI()
	})
}

func (rp *rightPanelState) loadBlockedAsync(slot int, row inbox.Row, page int) {
	tid := row.ID
	if online == nil || online.c == nil || online.wg == nil {
		rp.admin.blockedLoaded = true
		rp.admin.blockedLoading = false
		rp.admin.blockedItems = nil
		return
	}
	rp.admin.blockedLoading = true
	rp.admin.blockedErr = ""
	c := online.c
	ch := make(chan rpBlockedResult, 1)
	rp.blockedCh = ch
	baseCtx := rp.activeCtx()
	online.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		bp, err := fetchBlockedMembersPage(ctx, c, tid, page, blockedPageSize)
		errText := ""
		if err != nil {
			if msg := groupErrorMessage(err); msg != "" {
				errText = msg
			} else {
				errText = "Không tải được danh sách chặn"
			}
		}
		ch <- rpBlockedResult{threadID: tid, page: bp, err: errText}
		wakeUI()
	})
}

func (rp *rightPanelState) loadPendingAsync(slot int, row inbox.Row) {
	tid := row.ID
	if online == nil || online.c == nil || online.wg == nil {
		rp.admin.pendingLoaded = true
		rp.admin.pendingLoading = false
		rp.admin.pendingItems = nil
		return
	}
	rp.admin.pendingLoading = true
	rp.admin.pendingErr = ""
	c := online.c
	ch := make(chan rpPendingResult, 1)
	rp.pendingCh = ch
	baseCtx := rp.activeCtx()
	online.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		list, err := fetchPendingMembers(ctx, c, tid)
		errText := ""
		if err != nil {
			if msg := groupErrorMessage(err); msg != "" {
				errText = msg
			} else {
				errText = "Không tải được danh sách chờ duyệt"
			}
		}
		ch <- rpPendingResult{threadID: tid, items: list, err: errText}
		wakeUI()
	})
}

func (rp *rightPanelState) loadMutualAsync(slot int, row inbox.Row) {
	tid := row.ID
	if local != nil {
		var items []mutualGroupItem
		for _, gidSlot := range local.commonGroups(slot) {
			if gidSlot < 0 || gidSlot >= len(groups.rows) || gidSlot >= len(people) || groups.rows[gidSlot].Direct {
				continue
			}
			items = append(items, mutualGroupItem{
				GroupID:     model.ID(strconv.Itoa(gidSlot)),
				Name:        people[gidSlot].name,
				MemberCount: people[gidSlot].count,
				Slot:        gidSlot,
			})
		}
		rp.mutual.loaded = true
		rp.mutual.loading = false
		rp.mutual.items = items
		rp.mutual.err = ""
		rp.mutualCnt = len(items)
		rp.mutualKnown = true
		return
	}
	if online == nil || online.c == nil || online.wg == nil {
		rp.mutual.loaded = true
		rp.mutual.loading = false
		return
	}
	uid := socialStripUserID(tid)
	if !rowShowsPeerGroups(row) || !socialNumericID(uid) {
		rp.mutual.loaded = true
		rp.mutual.loading = false
		return
	}
	rp.mutual.loading = true
	rp.mutual.err = ""
	c, extras := online.c, &online.peerExtras
	var rowsCopy []inbox.Row
	var namesCopy []thread
	if groups != nil {
		rowsCopy = slices.Clone(groups.rows)
		namesCopy = slices.Clone(people)
	}
	ch := make(chan rpMutualResult, 1)
	rp.mutualCh = ch
	baseCtx := rp.activeCtx()
	online.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		defer cancel()
		list, err := extras.groups(ctx, c, uid)
		if err != nil {
			ch <- rpMutualResult{threadID: tid, err: "Không tải được nhóm chung"}
			wakeUI()
			return
		}
		items := hydrateMutualGroupMetadata(list, rowsCopy, namesCopy)
		ch <- rpMutualResult{threadID: tid, items: items}
		wakeUI()
	})
}

func (rp *rightPanelState) runAsyncAction(busyKey string, reload rightPanelScreen, fn func(context.Context, *zalo.Client) (string, func(), error)) {
	if online == nil || online.c == nil || online.wg == nil {
		return
	}
	rp.admin.busyKey = busyKey
	tid := rp.threadID
	c := online.c
	ch := make(chan rpActionResult, 1)
	rp.actionCh = ch
	baseCtx := rp.activeCtx()
	online.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		okMsg, apply, err := fn(ctx, c)
		errText := ""
		if err != nil {
			if m := groupErrorMessage(err); m != "" {
				errText = m
			} else {
				errText = "Thao tác không thành công"
			}
		}
		ch <- rpActionResult{
			threadID: tid,
			notice:   okMsg,
			err:      errText,
			reload:   reload,
			apply:    apply,
		}
		wakeUI()
	})
}

// --- Shared Chrome Helpers ---

func (rp *rightPanelState) drawHeader(x, y, w int, title string, showBack bool, drawRight func()) {
	p := theme
	rpFill(x+1, y, w-1, headerH, p.bg)
	rpFill(x+1, y+headerH-1, w-1, 1, p.dividerBold)
	if showBack {
		hid := rp.nextHoverID()
		bx, by := x+8, y+(headerH-rpHeaderBtnSz)/2
		if rp.hoverID == hid {
			rpBox(bx, by, rpHeaderBtnSz, rpHeaderBtnSz, rpHeaderBtnSz/2, p.hover)
		}
		rpIco("Chevron_Left_24_Line", bx+rpHeaderBtnSz/2, by+rpHeaderBtnSz/2, 20, p.iconPrimary)
		rp.addHit(rightHit{
			x: bx, y: by, w: rpHeaderBtnSz, h: rpHeaderBtnSz,
			hoverID: hid, cursor: true,
			onClick: func(int, int) { rightPanelBack() },
		})
	} else if panelOverlay() {
		hid := rp.nextHoverID()
		bx, by := x+w-40, y+(headerH-rpHeaderBtnSz)/2
		if rp.hoverID == hid {
			rpBox(bx, by, rpHeaderBtnSz, rpHeaderBtnSz, rpHeaderBtnSz/2, p.hover)
		}
		rpIco("Close_24_Line", bx+rpHeaderBtnSz/2, by+rpHeaderBtnSz/2, 18, p.iconPrimary)
		rp.addHit(rightHit{
			x: bx, y: by, w: rpHeaderBtnSz, h: rpHeaderBtnSz,
			hoverID: hid, cursor: true,
			onClick: func(int, int) { infoOpen = false },
		})
	}
	maxTitleW := w - 96
	rpCenter(x+w/2, y+headerH/2, pcFont18, trim(title, maxTitleW, pcFont18, 1), p.fg, 1)
	if drawRight != nil {
		drawRight()
	}
}

func (rp *rightPanelState) drawSectionHeader(x, y, w, clipY, clipH int, key, title string) int {
	p := theme
	rpFill(x+1, y, w-1, pcInfoSecSepH, p.subtle)
	hdrY := y + pcInfoSecSepH
	hdrCY := hdrY + pcInfoSecHdrH/2
	hid := rp.nextHoverID()
	if rp.hoverID == hid {
		rpFill(x+1, hdrY, w-1, pcInfoSecHdrH, p.hover)
	}
	rpStr(x+rpPadX, hdrCY, pcFont16, title, p.fg, 1)
	chevron := "icon-solid-down-1"
	if isInfoSectionCollapsed(key) {
		chevron = "solid-right-1"
	}
	rpIco(chevron, x+w-26, hdrCY, 12, p.label)
	rp.addClippedHit(clipY, clipH, rightHit{
		x: x + 1, y: hdrY, w: w - 1, h: pcInfoSecHdrH,
		hoverID: hid, cursor: true,
		onClick: func(int, int) { toggleInfoSection(key) },
	})
	return hdrY + pcInfoSecHdrH
}

func (rp *rightPanelState) drawSearchPill(x, y, w, clipY, clipH int, hint string) int {
	p := theme
	sx, sy, sw, sh := x+rpPadX, y, w-2*rpPadX, 32
	rp.search.box = shellRect{X: sx, Y: sy, W: sw, H: sh}
	focused := rp.search.focused || focus == "rpSearch"
	edge := p.line
	bg := p.field
	if focused {
		edge = p.accent
		bg = p.bg
	}
	rpBox(sx, sy, sw, sh, 16, edge)
	rpBox(sx+1, sy+1, sw-2, sh-2, 15, bg)
	cy := sy + sh/2
	rpIco("outline-search", sx+17, cy, 16, p.sub)

	tx := sx + 34
	maxW := max(24, sw-60)
	s := rp.search.query
	pre := rp.search.preedit
	if s == "" && pre == "" {
		rpStr(tx, cy, pcFontBody, trim(hint, maxW, pcFontBody, 0), p.soft, 0)
		if focused {
			rpFill(tx, cy-8, 1, 16, p.fg)
		}
	} else if pre != "" {
		preDraw := trim(pre, maxW, pcFontBody, 0)
		preW := width(preDraw, pcFontBody, 0)
		base := ""
		if s != "" && !rp.search.allSelected {
			base = trim(s, max(0, maxW-preW), pcFontBody, 0)
		}
		baseW := width(base, pcFontBody, 0)
		if base != "" {
			rpStr(tx, cy, pcFontBody, base, p.fg, 0)
		}
		rpStr(tx+baseW, cy, pcFontBody, preDraw, p.fg, 0)
		rpFill(tx+baseW, cy+8, max(1, preW), 1, p.accent)
		if focused {
			rpFill(tx+baseW+preW, cy-8, 1, 16, p.fg)
		}
	} else {
		v := trim(s, maxW, pcFontBody, 0)
		vw := width(v, pcFontBody, 0)
		if focused && rp.search.allSelected && vw > 0 {
			rpFill(tx, cy-8, vw, 16, shade(0xb6d9ff, 0x285484))
		}
		rpStr(tx, cy, pcFontBody, v, p.fg, 0)
		if focused {
			rpFill(tx+vw, cy-8, 1, 16, p.fg)
		}
	}

	// Main search box focus hit
	rp.addClippedHit(clipY, clipH, rightHit{
		x: sx, y: sy, w: sw, h: sh,
		hoverID: rp.nextHoverID(),
		onClick: func(int, int) {
			rp.search.focused = true
			focus = "rpSearch"
		},
	})

	if s != "" {
		cx := sx + sw - 26
		hid := rp.nextHoverID()
		ink := p.label
		if rp.hoverID == hid {
			ink = p.accent
		}
		rpIco("solid-close", cx+10, cy, 14, ink)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: cx, y: sy + 4, w: 22, h: 24,
			hoverID: hid, cursor: true,
			onClick: func(int, int) {
				rp.search.query = ""
				rp.search.preedit = ""
				rp.search.allSelected = false
				rp.onSearchChanged()
			},
		})
	}
	return sy + sh
}

func (rp *rightPanelState) drawPanelScrollbar(x, bodyY, w, bodyH int) {
	if rp.contentH <= bodyH || bodyH <= 0 {
		return
	}
	rpDrawScrollbar(x+w-6, bodyY+4, max(16, bodyH-8), rp.contentH, bodyH, rp.scrollOffset())
}

func (rp *rightPanelState) drawInlineTooltip(px, py, pw, ph int, tip string, anchor shellRect) {
	p := theme
	lines := wrapLines(tip, min(260, pw-24), pcFontFootnote, 0, 3)
	if len(lines) == 0 {
		return
	}
	maxW := 0
	for _, ln := range lines {
		maxW = max(maxW, width(ln, pcFontFootnote, 0))
	}
	tw := maxW + 18
	th := len(lines)*16 + 12
	tx := anchor.cx() - tw/2
	if tx < px+6 {
		tx = px + 6
	}
	if tx+tw > px+pw-6 {
		tx = px + pw - 6 - tw
	}
	ty := anchor.Y - th - 6
	if ty < py+headerH+4 {
		ty = anchor.bottom() + 6
	}
	if ty+th > py+ph-4 {
		ty = py + ph - th - 4
	}
	rpBoxAlpha(tx, ty, tw, th, 6, p.toastBg, 236)
	for i, ln := range lines {
		rpStr(tx+9, ty+14+i*16, pcFontFootnote, ln, white, 0)
	}
}

func (rp *rightPanelState) drawCheckbox(x, y int, checked, disabled bool) {
	p := theme
	if checked {
		bg := p.accent
		if disabled {
			bg = p.btnPrimaryOff
		}
		rpBox(x, y, rpCheckSz, rpCheckSz, 4, bg)
		rpIco("check", x+rpCheckSz/2, y+rpCheckSz/2, 11, white)
		return
	}
	border := p.borderBold
	bg := p.bg
	if disabled {
		border = p.line
		bg = p.subtle
	}
	rpBox(x, y, rpCheckSz, rpCheckSz, 4, border)
	rpBox(x+1, y+1, rpCheckSz-2, rpCheckSz-2, 3, bg)
}

func rpDrawTabBar(rp *rightPanelState, x, y, w int, labels []string, activeIdx int, onSelect func(idx int)) int {
	p := theme
	rpFill(x+1, y, w-1, rpSubTabH, p.bg)
	rpFill(x+1, y+rpSubTabH-1, w-1, 1, p.line)
	n := len(labels)
	if n == 0 {
		return y + rpSubTabH
	}
	tabW := (w - 16) / n
	for idx, label := range labels {
		tx := x + 8 + idx*tabW
		hid := rp.nextHoverID()
		ink := p.sub
		weight := 0
		if idx == activeIdx {
			ink = p.accent
			weight = 1
			rpFill(tx+8, y+rpSubTabH-2, max(12, tabW-16), 2, p.accent)
		} else if rp.hoverID == hid {
			ink = p.fg
		}
		rpCenter(tx+tabW/2, y+rpSubTabH/2, pcFontBody, trim(label, max(24, tabW-6), pcFontBody, weight), ink, weight)
		sel := idx
		rp.addHit(rightHit{
			x: tx, y: y, w: tabW, h: rpSubTabH,
			hoverID: hid, cursor: true,
			onClick: func(int, int) { onSelect(sel) },
		})
	}
	return y + rpSubTabH
}

func rpFormatShortDate(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("02/01/2006")
}

func rpMediaThumbURL(m inbox.Message) string {
	c := m.Card()
	if c.Type == model.MsgTypeVideo {
		if poster := videoPosterURL(m.Thumb, c.URL, c.HDURL); poster != "" {
			return poster
		}
		return videoPosterURL(c.Thumbnail, c.URL, c.HDURL)
	}
	if m.Thumb != "" && mediaURL(m.Thumb) {
		return m.Thumb
	}
	if c.Thumbnail != "" && mediaURL(c.Thumbnail) {
		return c.Thumbnail
	}
	if c.URL != "" && mediaURL(c.URL) && libraryKind(m) == 1 {
		return c.URL
	}
	if mediaURL(c.HDURL) && libraryKind(m) == 1 {
		return c.HDURL
	}
	if (c.Type == model.MsgTypePhoto || c.Type == inbox.MsgTypeDoodle) && mediaURL(c.OriginalURL) && libraryKind(m) == 1 {
		return c.OriginalURL
	}
	return ""
}

func libraryTilePreview(m inbox.Message, thumb string, size int) *tex {
	if previews == nil || size < 1 {
		return nil
	}
	c := m.Card()
	if c.Type == model.MsgTypeVideo {
		thumb = videoPosterURL(thumb, c.URL, c.HDURL)
	}
	if c.Type != model.MsgTypePhoto && c.Type != inbox.MsgTypeDoodle {
		// Never use the linked page or video stream as an image fallback.
		if !mediaURL(thumb) {
			return nil
		}
		side := albumPreviewSide(size, size)
		if tx := previews.displayPreview(thumb, side, false); tx != nil {
			return tx
		}
		return previews.displayPreview(thumb, side, true)
	}
	previews.bindSavedPhotoMessage(m, c)
	defer previews.clearPhotoBinding()
	links := [4]string{thumb, c.URL, c.HDURL}
	if c.Type == model.MsgTypePhoto {
		// PC media-store SmallFirst uses the actual thumbnail. The generic
		// sidebar helper may have substituted the normal URL when it's absent.
		// Keep HD in the cache search even if a larger decode failed.
		links = [4]string{c.Thumbnail, c.HDURL, c.URL, c.OriginalURL}
	} else if mediaURL(c.OriginalURL) && (!mediaURL(c.HDURL) || previews.isExhausted(c.HDURL)) {
		links[2] = c.OriginalURL
	}
	return previews.squarePhotoTile(links, size, c.Width, c.Height)
}

func rpOpenMediaMessage(m inbox.Message) {
	if m.Recalled {
		notice("Tin nhắn đã thu hồi")
		return
	}
	kind := libraryKind(m)
	c := m.Card()
	switch kind {
	case 1, 2:
		if m.Image > 0 {
			gallery = m.Image - 1
			return
		}
		// The store includes older pages and has its own filters. Capture
		// the visible collection instead of navigating the chat timeline.
		items := rightPanel.mediaPrev
		if rightPanel.current() == rpMedia {
			items = rightPanel.filteredMediaItems()
		} else {
			items = slices.Clone(items)
		}
		openPanelMedia(rightPanel.threadID, items, m)
	case 3:
		attachmentMenu(m)
	case 4:
		links := messageLinks(m)
		link := c.URL
		if len(links) > 0 {
			link = links[0]
		}
		if link != "" {
			openInlineLinkDirect(link)
		}
	}
}

func rpDownloadMediaItem(m inbox.Message) {
	if !canSaveMedia(m, blockSharingActive(rightPanel.threadID), time.Now().UnixMilli()) || libraryItemExpired(m, time.Now().UnixMilli()) {
		return
	}
	c := m.Card()
	if c.Type == inbox.MsgTypePhotoGroup {
		downloadMessageAlbum([]inbox.Message{m}, rightPanel.threadID)
		return
	}
	if c.Type != model.MsgTypeFile {
		saveMessageMediaAs(m, rightPanel.threadID)
		return
	}
	dlURL := c.URL
	if !mediaURL(dlURL) {
		notice("Không có liên kết tải xuống hợp lệ")
		return
	}
	name := c.FileName
	if name == "" {
		name = "attachment.bin"
	}
	notice("Đang tải xuống " + name + "…")
	if online == nil || online.wg == nil {
		return
	}
	thread := rightPanel.threadID
	rightPanel.runAsyncAction("dl", 0, func(ctx context.Context, _ *zalo.Client) (string, func(), error) {
		ctx = withSavedPhotoMessage(ctx, thread, m)
		dir, err := safeDownloadDir()
		if err != nil {
			return "", nil, err
		}
		path, err := downloadMediaFile(ctx, http.DefaultClient, dir, name, dlURL, c.Type, c.Checksum, nil)
		if err != nil {
			return "", nil, err
		}
		return "Đã lưu: " + filepath.Base(path), nil, nil
	})
}

func rpIsThreadHidden(id model.ID) bool {
	if online == nil {
		return false
	}
	return online.hidden.ready && online.hidden.snapshot.Threads[id]
}

// --- View 0: GENERAL (Thread-Aware Main View + Cloud của tôi Dedicated View) ---

type rpQuickAction struct {
	icon   string
	line1  string
	line2  string
	active bool
	off    bool
	onTap  func(mx, my int)
}

func (rp *rightPanelState) generalQuickActions(slot int, row inbox.Row) []rpQuickAction {
	cloud := isCloudThreadSlot(slot)
	if cloud {
		return nil // Cloud của tôi strictly has 0 quick-action buttons
	}
	if row.Direct {
		if isThreadOARow(row) {
			muteIcon, muteL1 := "mute-outline", "Tắt"
			if row.Muted {
				muteIcon, muteL1 = "muted-outline", "Bật"
			}
			pinIcon, pinL1 := "pin-outline", "Ghim"
			if row.Pinned {
				pinIcon, pinL1 = "un-pin-outline", "Bỏ ghim"
			}
			return []rpQuickAction{
				{icon: muteIcon, line1: muteL1, line2: "thông báo", active: row.Muted, onTap: func(mx, my int) { muteMenu(slot, mx, my) }},
				{icon: pinIcon, line1: pinL1, line2: "hội thoại", active: row.Pinned, onTap: func(int, int) { pinConversation(slot) }},
			}
		}
		if !row.Friend && live {
			return nil // 1-1 Stranger strictly has 0 quick-action buttons
		}
		muteIcon, muteL1 := "mute-outline", "Tắt"
		if row.Muted {
			muteIcon, muteL1 = "muted-outline", "Bật"
		}
		pinIcon, pinL1 := "pin-outline", "Ghim"
		if row.Pinned {
			pinIcon, pinL1 = "un-pin-outline", "Bỏ ghim"
		}
		return []rpQuickAction{
			{icon: muteIcon, line1: muteL1, line2: "thông báo", active: row.Muted, onTap: func(mx, my int) { muteMenu(slot, mx, my) }},
			{icon: pinIcon, line1: pinL1, line2: "hội thoại", active: row.Pinned, onTap: func(int, int) { pinConversation(slot) }},
			{icon: "outline-create-group", line1: "Tạo nhóm", line2: "trò chuyện", onTap: func(int, int) { openSocial("create", slot) }},
		}
	}
	// Group / Community: 4 quick-action columns!
	muteIcon, muteL1 := "mute-outline", "Tắt"
	if row.Muted {
		muteIcon, muteL1 = "muted-outline", "Bật"
	}
	pinIcon, pinL1 := "pin-outline", "Ghim"
	if row.Pinned {
		pinIcon, pinL1 = "un-pin-outline", "Bỏ ghim"
	}
	canAdd := !row.Left
	if rp.groupInfo != nil && online != nil && online.c != nil {
		canAdd = canAdd && canAddGroupMembers(rp.groupInfo, online.c.SelfID())
	}
	manageLine2 := "nhóm"
	if row.IsCommunity || isCommunityGroup(rp.groupInfo) {
		manageLine2 = "cộng đồng"
	}
	return []rpQuickAction{
		{icon: muteIcon, line1: muteL1, line2: "thông báo", active: row.Muted, off: row.Left, onTap: func(mx, my int) { muteMenu(slot, mx, my) }},
		{icon: pinIcon, line1: pinL1, line2: "hội thoại", active: row.Pinned, off: row.Left, onTap: func(int, int) { pinConversation(slot) }},
		{icon: "outline-add-member", line1: "Thêm", line2: "thành viên", off: !canAdd, onTap: func(int, int) {
			if canAdd {
				openSocial("invite", slot)
			}
		}},
		{icon: "icon-outline-settings", line1: "Quản lý", line2: manageLine2, off: row.Left, onTap: func(int, int) { openRightPanelScreen(rpGroupSetting) }},
	}
}

func (rp *rightPanelState) drawGeneral(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	mid := x + w/2
	direct := row.Direct
	cloud := isCloudThreadSlot(slot)
	isOA := isThreadOARow(row)
	bodyY := y + headerH
	bodyH := max(0, h-headerH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll

	rpClipPush(x+1, bodyY, w-1, bodyH)

	// 1. Profile block (56x56 clickable avatar + name + edit pencil + optional Community pill)
	avaX, avaY := mid-pcAvaXL/2, curY+14
	rpUser(slot, avaX, avaY, pcAvaXL)
	if !cloud {
		rp.addClippedHit(bodyY, bodyH, rightHit{
			x: avaX, y: avaY, w: pcAvaXL, h: pcAvaXL,
			hoverID: rp.nextHoverID(), cursor: true,
			onClick: func(int, int) {
				if direct {
					openPeerProfile(slot)
				} else {
					openRightPanelScreen(rpGroupSetting)
				}
			},
		})
	}

	name := row.Name
	if slot >= 0 && slot < len(people) && people[slot].name != "" {
		name = people[slot].name
	}
	canEditName := !cloud && !isOA && !row.Left
	if direct && !row.Friend && live {
		canEditName = false
	}
	if !direct && rp.groupInfo != nil && online != nil && online.c != nil {
		canEditName = canEditName && canChangeGroupInfo(rp.groupInfo, online.c.SelfID())
	}
	nameLines := wrapLines(name, w-88, pcFont18, 1, 2)
	if len(nameLines) == 0 {
		nameLines = []string{name}
	}
	nameY := avaY + pcAvaXL + 20
	for li, ln := range nameLines {
		rpCenter(mid, nameY+li*22, pcFont18, ln, p.fg, 1)
	}
	if canEditName {
		firstW := width(nameLines[0], pcFont18, 1)
		ex := min(x+w-24, mid+firstW/2+18)
		ey := nameY - 12
		hid := rp.nextHoverID()
		bg := p.subtle
		if rp.hoverID == hid {
			bg = p.hover
		}
		rpCircle(ex-12, ey, 24, bg)
		rpIco("icon-outline-edit", ex, nameY, 14, p.iconPrimary)
		// Cover both the centered name text and the inline pencil button for effortless clicking.
		editX := min(mid-firstW/2-8, ex-12)
		editR := max(mid+firstW/2+8, ex+12)
		rp.addClippedHit(bodyY, bodyH, rightHit{
			x: max(x+12, editX), y: ey, w: max(24, min(x+w-12, editR)-max(x+12, editX)), h: max(28, len(nameLines)*22+4),
			hoverID: hid, cursor: true,
			onClick: func(int, int) {
				if direct {
					openThreadAliasEditor(slot)
				} else {
					openSocial("rename", slot)
				}
			},
		})
	}
	curY = nameY + (len(nameLines)-1)*22 + 18

	isCommunity := row.IsCommunity || isCommunityGroup(rp.groupInfo)
	if !direct && isCommunity {
		pillText := "Cộng đồng"
		pw := width(pillText, pcFontFootnote, 1) + 28
		px := mid - pw/2
		rpBox(px, curY, pw, 22, 11, p.infoBg)
		rpIco("Community_16_Filled", px+12, curY+11, 13, p.accent)
		rpStr(px+22, curY+11, pcFontFootnote, pillText, p.accent, 1)
		curY += 30
	}

	// 2. Thread-Aware Action Area (Cloud storage card vs Group 4-col vs Friend 3-col vs Stranger 0-col)
	if cloud {
		desc := "Lưu trữ và truy cập nhanh những nội dung quan trọng của bạn ngay trên Zalo"
		dLines := wrapLines(desc, w-40, pcFontSmall, 0, 3)
		for i, ln := range dLines {
			rpCenter(mid, curY+10+i*18, pcFontSmall, ln, p.sub, 0)
		}
		curY += len(dLines)*18 + 14

		// Dedicated Cloud storage usage card + bar + "Xem và dọn dẹp" CTA
		cardX, cardW, cardH := x+rpPadX, w-2*rpPadX, 94
		rpBox(cardX, curY, cardW, cardH, 6, p.subtle)
		rpStr(cardX+12, curY+18, pcFontBody, "Dung lượng lưu trữ", p.fg, 1)
		usedBytes := rp.cloudUsed
		usedLabel := "Đã dùng " + dataSize(usedBytes)
		if !rp.cloudHasData && usedBytes == 0 {
			usedLabel = "Đang lưu trữ an toàn trên máy & Cloud"
		}
		rpStr(cardX+12, curY+38, pcFontFootnote, trim(usedLabel, cardW-24, pcFontFootnote, 0), p.sub, 0)
		barX, barY, barW := cardX+12, curY+52, cardW-24
		rpBox(barX, barY, barW, 6, 3, p.line)
		fillW := 18
		if usedBytes > 0 {
			fillW = max(12, min(barW, int(usedBytes*int64(barW)/rpCloudQuotaGB)))
		}
		rpBox(barX, barY, fillW, 6, 3, p.accent)

		ctaX, ctaY, ctaW, ctaH := cardX+12, curY+66, barW, 24
		hid := rp.nextHoverID()
		ctaBg := p.bg
		if rp.hoverID == hid {
			ctaBg = p.hover
		}
		rpBox(ctaX, ctaY, ctaW, ctaH, 4, ctaBg)
		rpCenter(ctaX+ctaW/2, ctaY+ctaH/2, pcFontSmall, "Xem và dọn dẹp", p.accent, 1)
		rp.addClippedHit(bodyY, bodyH, rightHit{
			x: ctaX, y: ctaY, w: ctaW, h: ctaH,
			hoverID: hid, cursor: true,
			onClick: func(int, int) { localDataMenu() },
		})
		curY += cardH + 14
	} else {
		actions := rp.generalQuickActions(slot, row)
		if len(actions) > 0 {
			colW := 84
			if len(actions) == 4 {
				colW = 80
			}
			totalW := len(actions) * colW
			startX := mid - totalW/2
			for i, act := range actions {
				cx := startX + i*colW + colW/2
				hid := rp.nextHoverID()
				circleBg := p.tile
				iconInk := p.iconPrimary
				if act.off {
					circleBg = p.subtle
					iconInk = p.iconDisabled
				} else if act.active {
					circleBg = p.btnTonal
					iconInk = p.btnTonalFG
				} else if rp.hoverID == hid {
					circleBg = p.tileHover
				}
				rpBox(cx-16, curY+4, pcBtnMdH, pcBtnMdH, pcBtnMdH/2, circleBg)
				rpIco(act.icon, cx, curY+20, 19, iconInk)
				labelInk := p.fg
				if act.off {
					labelInk = p.fgDisabled
				}
				rpCenter(cx, curY+52, pcFontFootnote, act.line1, labelInk, 0)
				rpCenter(cx, curY+67, pcFontFootnote, act.line2, labelInk, 0)
				if !act.off && act.onTap != nil {
					tap := act.onTap
					rp.addClippedHit(bodyY, bodyH, rightHit{
						x: startX + i*colW, y: curY, w: colW, h: 78,
						hoverID: hid, cursor: true,
						onClick: func(mx, my int) { tap(mx, my) },
					})
				}
			}
			curY += 86
		} else {
			curY += 8
		}
	}

	// 3. Group-Only Section: Thành viên nhóm / Thành viên cộng đồng
	if !direct && !cloud {
		memSecTitle := "Thành viên nhóm"
		if isCommunity {
			memSecTitle = "Thành viên cộng đồng"
		}
		curY = rp.drawSectionHeader(x, curY, w, bodyY, bodyH, "members", memSecTitle)
		if !isInfoSectionCollapsed("members") {
			count := row.Members
			if rp.groupInfo != nil && groupMemberCount(rp.groupInfo) > 0 {
				count = groupMemberCount(rp.groupInfo)
			} else if slot >= 0 && slot < len(people) && people[slot].count > count {
				count = people[slot].count
			}
			memLabel := "Xem thành viên"
			if count > 0 {
				memLabel = fmt.Sprintf("%d thành viên", count)
			}
			rowHMem := itemH
			hasPending := rp.pendingCnt > 0
			if hasPending {
				rowHMem = 58
			}
			hid := rp.nextHoverID()
			if rp.hoverID == hid {
				rpFill(x+1, curY, w-1, rowHMem, p.hover)
			}
			rpIco("icon-outline-member", x+27, curY+rowHMem/2, 20, p.iconPrimary)
			rp.addClippedHit(bodyY, bodyH, rightHit{
				x: x + 1, y: curY, w: w - 1, h: rowHMem,
				hoverID: hid, cursor: true,
				onClick: func(int, int) { openRightPanelScreen(rpMembers) },
			})
			if hasPending {
				rpStr(x+54, curY+20, pcFontBody, memLabel, p.fg, 0)
				rpCircle(x+54, curY+37, 6, p.badgeRed)
				pendText := fmt.Sprintf("%d yêu cầu chờ duyệt", rp.pendingCnt)
				rpStr(x+65, curY+40, pcFontFootnote, pendText, p.accent, 1)
				rp.addClippedHit(bodyY, bodyH, rightHit{
					x: x + 50, y: curY + 30, w: w - 66, h: 24,
					hoverID: rp.nextHoverID(), cursor: true,
					onClick: func(int, int) { openRightPanelScreen(rpApprovalQueue) },
				})
			} else {
				rpStr(x+54, curY+rowHMem/2, pcFontBody, memLabel, p.fg, 0)
			}
			curY += rowHMem

			// Optional Link tham gia nhóm row (when groupLink.enabled)
			if active, _ := linkIsActive(rp.linkDetail, time.Now().UnixMilli()); active && rp.linkDetail != nil {
				linkH := 56
				lhid := rp.nextHoverID()
				if rp.hoverID == lhid {
					rpFill(x+1, curY, w-1, linkH, p.hover)
				}
				rpIco("icon-outline-link", x+27, curY+linkH/2, 20, p.iconPrimary)
				rpStr(x+54, curY+19, pcFontBody, "Link tham gia nhóm", p.fg, 0)
				rpStr(x+54, curY+39, pcFontFootnote, trim(rp.linkDetail.Link, w-136, pcFontFootnote, 0), p.accent, 0)
				linkStr := rp.linkDetail.Link

				// Copy circle button
				copyX, btnY := x+w-72, curY+(linkH-28)/2
				chid := rp.nextHoverID()
				cbg := p.tile
				if rp.hoverID == chid {
					cbg = p.tileHover
				}
				rpBox(copyX, btnY, 28, 28, 14, cbg)
				rpIco("icon-outline-copy", copyX+14, btnY+14, 15, p.iconPrimary)
				rp.addClippedHit(bodyY, bodyH, rightHit{
					x: copyX, y: btnY, w: 28, h: 28,
					hoverID: chid, cursor: true, tooltip: "Sao chép link",
					onClick: func(int, int) {
						copyText(linkStr)
						notice("Đã sao chép link tham gia nhóm")
					},
				})

				// Share circle button
				shareX := x + w - 38
				shid := rp.nextHoverID()
				sbg := p.tile
				if rp.hoverID == shid {
					sbg = p.tileHover
				}
				rpBox(shareX, btnY, 28, 28, 14, sbg)
				rpIco("icon-outline-share", shareX+14, btnY+14, 15, p.iconPrimary)
				rp.addClippedHit(bodyY, bodyH, rightHit{
					x: shareX, y: btnY, w: 28, h: 28,
					hoverID: shid, cursor: true, tooltip: "Chia sẻ link",
					onClick: func(mx, my int) {
						openGroupLinkShare(row, linkStr, nil)
					},
				})

				rp.addClippedHit(bodyY, bodyH, rightHit{
					x: x + 1, y: curY, w: w - 80, h: linkH,
					hoverID: lhid, cursor: true,
					onClick: func(int, int) {
						copyText(linkStr)
						notice("Đã sao chép link tham gia nhóm")
					},
				})
				curY += linkH
			}
		}
	}

	// 4. Bảng tin nhóm / cộng đồng (Group) / Direct Items (1-1, NO collapsible "Thông tin chung" header!) — Omitted on Cloud & OA
	if !cloud && !isOA {
		if !direct {
			boardSecTitle := "Bảng tin nhóm"
			if isCommunity {
				boardSecTitle = "Bảng tin cộng đồng"
			}
			curY = rp.drawSectionHeader(x, curY, w, bodyY, bodyH, "board", boardSecTitle)
			if !isInfoSectionCollapsed("board") {
				curY = rp.drawSimpleActionRow(x, curY, w, bodyY, bodyH, "icon-outline-reminder", "Danh sách nhắc hẹn", p.iconPrimary, p.fg, func(int, int) {
					openRightPanelScreen(rpReminders)
				})
				curY = rp.drawSimpleActionRow(x, curY, w, bodyY, bodyH, "icon-outline-noted", "Ghi chú, ghim, bình chọn", p.iconPrimary, p.fg, func(int, int) {
					rp.board.tab = boardTabAll
					openRightPanelScreen(rpBoard)
				})
			}
		} else {
			rpFill(x+1, curY, w-1, pcInfoSecSepH, p.subtle)
			curY += pcInfoSecSepH
			curY = rp.drawSimpleActionRow(x, curY, w, bodyY, bodyH, "icon-outline-reminder", "Danh sách nhắc hẹn", p.iconPrimary, p.fg, func(int, int) {
				openRightPanelScreen(rpReminders)
			})
			if label, invite := rp.mutualAction(row); label != "" {
				icon := "icon-outline-nhom-chung"
				if invite {
					icon = "icon-outline-add-to-group"
				}
				curY = rp.drawSimpleActionRow(x, curY, w, bodyY, bodyH, icon, label, p.iconPrimary, p.fg, func(int, int) {
					if invite {
						openSocial("multiInvite", slot)
					} else {
						openRightPanelScreen(rpMutualGroups)
					}
				})
			}
		}
	}

	// 5. Section: Ảnh/Video (4x2 72x72 bordered grid + "Xem tất cả" -> rpMedia(0))
	curY = rp.drawSectionHeader(x, curY, w, bodyY, bodyH, "media", "Ảnh/Video")
	if !isInfoSectionCollapsed("media") {
		items := rp.mediaPrev
		if len(items) == 0 {
			lines := wrapLines("Chưa có Ảnh/Video được chia sẻ trong hội thoại này", w-48, pcFontBody, 0, 2)
			for i, ln := range lines {
				rpCenter(mid, curY+14+i*18, pcFontBody, ln, p.sub, 0)
			}
			curY += len(lines)*18 + 20
		} else {
			gridY := curY + 4
			showN := min(8, len(items))
			for j := 0; j < showN; j++ {
				m := items[j]
				tx, ty := x+rpPadX+j%4*79, gridY+j/4*79
				rp.drawMediaTile(tx, ty, pcMediaThumbSm, m, false, false, bodyY, bodyH, func(int, int) {
					rpOpenMediaMessage(m)
				}, nil)
			}
			rowsCount := (showN + 3) / 4
			curY = gridY + rowsCount*79 + 4
		}
		curY = rp.drawFullWidthNeutralBtn(x, curY, w, bodyY, bodyH, "Xem tất cả", func(int, int) {
			openRightPanelMediaTab(libraryTabMedia)
		})
	}

	// 6. Section: File (up to 3 typed rows + "Xem tất cả" -> rpMedia(1))
	curY = rp.drawSectionHeader(x, curY, w, bodyY, bodyH, "files", "File")
	if !isInfoSectionCollapsed("files") {
		if len(rp.filePrev) == 0 {
			lines := wrapLines("Chưa có File được chia sẻ trong hội thoại này", w-48, pcFontBody, 0, 2)
			for i, ln := range lines {
				rpCenter(mid, curY+14+i*18, pcFontBody, ln, p.sub, 0)
			}
			curY += len(lines)*18 + 20
		} else {
			for j := 0; j < min(3, len(rp.filePrev)); j++ {
				m := rp.filePrev[j]
				curY = rp.drawFileRow(x, curY, w, bodyY, bodyH, m, false, false, false)
			}
			curY += 4
		}
		curY = rp.drawFullWidthNeutralBtn(x, curY, w, bodyY, bodyH, "Xem tất cả", func(int, int) {
			openRightPanelMediaTab(libraryTabFile)
		})
	}

	// 7. Section: Link (up to 3 rows w/ thumb+domain+date + "Xem tất cả" -> rpMedia(2))
	curY = rp.drawSectionHeader(x, curY, w, bodyY, bodyH, "links", "Link")
	if !isInfoSectionCollapsed("links") {
		if len(rp.linkPrev) == 0 {
			lines := wrapLines("Chưa có Link được chia sẻ trong hội thoại này", w-48, pcFontBody, 0, 2)
			for i, ln := range lines {
				rpCenter(mid, curY+14+i*18, pcFontBody, ln, p.sub, 0)
			}
			curY += len(lines)*18 + 20
		} else {
			for j := 0; j < min(3, len(rp.linkPrev)); j++ {
				m := rp.linkPrev[j]
				curY = rp.drawLinkRow(x, curY, w, bodyY, bodyH, m, false, false, false)
			}
			curY += 4
		}
		curY = rp.drawFullWidthNeutralBtn(x, curY, w, bodyY, bodyH, "Xem tất cả", func(int, int) {
			openRightPanelMediaTab(libraryTabLink)
		})
	}

	// 8. Section: Thiết lập bảo mật (strictly omitted on Cloud unless hidden; OA hides E2EE, Auto-Delete TTL, BlockSharing)
	hidden := rpIsThreadHidden(row.ID)
	if !cloud || hidden {
		curY = rp.drawSectionHeader(x, curY, w, bodyY, bodyH, "security", "Thiết lập bảo mật")
		if !isInfoSectionCollapsed("security") {
			if !isOA {
				policy := policyForThread(row.ID)
				e2eeActive := row.IsE2EE || rp.e2eeOn
				e2eeIcon, e2eeSub := "e2ee-outline-unlock", "Chưa nâng cấp"
				if e2eeActive {
					e2eeIcon, e2eeSub = "e2ee-outline-lock", "Đang bật"
				}
				curY = rp.drawTwoLineActionRow(x, curY, w, bodyY, bodyH, e2eeIcon, "Mã hóa đầu cuối", e2eeSub, func(int, int) {
					if online != nil {
						threadPrivacy(slot)
					} else {
						notice("Mã hóa đầu cuối: " + e2eeSub)
					}
				})

				ttlSub := "Không bao giờ"
				if policy.KnownPrivacy && policy.AutoDeleteMS > 0 {
					ttlSub = formatAutoDeleteLabel(policy.AutoDeleteMS)
				}
				curY = rp.drawTwoLineActionRow(x, curY, w, bodyY, bodyH, "outline-clock", "Tin nhắn tự xóa", ttlSub, func(mx, my int) {
					autoDeleteMenu(slot, mx, my)
				})

				if !isCommunity && !row.Left {
					curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "BlockSharing_24_Line", "Chặn chia sẻ", policy.BlockSharing, false, "", func(int, int) {
						toggleBlockSharingAction(slot)
					})
				}
			}

			curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "icon-outline-hidden", "Ẩn trò chuyện", hidden, false, "", func(int, int) {
				if online == nil {
					notice("Ẩn trò chuyện cần kết nối tài khoản Zalo")
					return
				}
				if hidden {
					hiddenConversations()
				} else {
					hideConversation(slot, nil)
				}
			})
		}
	}

	// 9. Danger Footer (strictly omitted on Cloud của tôi)
	if !cloud {
		rpFill(x+1, curY, w-1, pcInfoSecSepH, p.subtle)
		curY += pcInfoSecSepH
		if isOA {
			oaUID := socialStripUserID(row.ID)
			blockedOA := row.Blocked || isPeerBlocked(oaUID)
			oaBlockLabel := "Chặn tin nhắn từ OA"
			if blockedOA {
				oaBlockLabel = "Bỏ chặn OA"
			}
			curY = rp.drawSimpleActionRow(x, curY, w, bodyY, bodyH, "Block_24_Line", oaBlockLabel, p.iconPrimary, p.fg, func(int, int) {
				toggleBlockOAAction(slot, oaUID, name, !blockedOA)
			})
		}
		curY = rp.drawSimpleActionRow(x, curY, w, bodyY, bodyH, "icon-outline-report", "Báo xấu", p.iconPrimary, p.fg, func(int, int) {
			rp.openReportFlow(slot, row)
		})
		curY = rp.drawSimpleActionRow(x, curY, w, bodyY, bodyH, "outline-trash", "Xoá lịch sử trò chuyện", p.err, p.err, func(int, int) {
			deleteConversationAction(slot)
		})
		if !direct && !row.Left {
			leaveLabel := "Rời nhóm"
			if isCommunity {
				leaveLabel = "Rời cộng đồng"
			}
			curY = rp.drawSimpleActionRow(x, curY, w, bodyY, bodyH, "Exit_24_Line", leaveLabel, p.err, p.err, func(int, int) {
				rp.triggerLeaveGroup(slot, row)
			})
		}
	}

	curY += 16
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()

	rp.drawPanelScrollbar(x, bodyY, w, bodyH)

	// Sticky 68px Header drawn AFTER scrolled body so header hits win cleanly.
	headerTitle := "Thông tin hội thoại"
	if !direct && !cloud {
		if isCommunity {
			headerTitle = "Thông tin cộng đồng"
		} else {
			headerTitle = "Thông tin nhóm"
		}
	}
	rp.drawHeader(x, y, w, headerTitle, false, nil)
}

func (rp *rightPanelState) drawSimpleActionRow(x, y, w, clipY, clipH int, iconName, label string, iconInk, textInk uint32, onClick func(mx, my int)) int {
	p := theme
	hid := rp.nextHoverID()
	if rp.hoverID == hid {
		rpFill(x+1, y, w-1, itemH, p.hover)
	}
	cy := y + itemH/2
	rpIco(iconName, x+27, cy, 20, iconInk)
	rpStr(x+54, cy, pcFontBody, trim(label, w-70, pcFontBody, 0), textInk, 0)
	rp.addClippedHit(clipY, clipH, rightHit{
		x: x + 1, y: y, w: w - 1, h: itemH,
		hoverID: hid, cursor: true,
		onClick: onClick,
	})
	return y + itemH
}

func (rp *rightPanelState) drawTwoLineActionRow(x, y, w, clipY, clipH int, iconName, label, sub string, onClick func(mx, my int)) int {
	p := theme
	hid := rp.nextHoverID()
	if rp.hoverID == hid {
		rpFill(x+1, y, w-1, pcInfoItem2H, p.hover)
	}
	rpIco(iconName, x+27, y+pcInfoItem2H/2, 20, p.iconPrimary)
	rpStr(x+54, y+22, pcFontBody, trim(label, w-70, pcFontBody, 0), p.fg, 0)
	rpStr(x+54, y+44, pcFontFootnote, trim(sub, w-70, pcFontFootnote, 0), p.sub, 0)
	rp.addClippedHit(clipY, clipH, rightHit{
		x: x + 1, y: y, w: w - 1, h: pcInfoItem2H,
		hoverID: hid, cursor: true,
		onClick: onClick,
	})
	return y + pcInfoItem2H
}

func (rp *rightPanelState) drawToggleActionRow(x, y, w, clipY, clipH int, iconName, label string, on, disabled bool, tip string, onClick func(mx, my int)) int {
	p := theme
	hid := rp.nextHoverID()
	if !disabled && rp.hoverID == hid {
		rpFill(x+1, y, w-1, itemH, p.hover)
	}
	cy := y + itemH/2
	textX := x + rpPadX
	if iconName != "" {
		ink := p.iconPrimary
		if disabled {
			ink = p.iconDisabled
		}
		rpIco(iconName, x+27, cy, 20, ink)
		textX = x + 54
	}
	ink := p.fg
	if disabled {
		ink = p.fgDisabled
	}
	maxLabelW := w - (textX - x) - 64
	if tip != "" {
		maxLabelW -= 24
	}
	lbl := trim(label, max(60, maxLabelW), pcFontBody, 0)
	rpStr(textX, cy, pcFontBody, lbl, ink, 0)
	rpDrawInfoToggle(x+w-51, cy, on)
	if !disabled && onClick != nil {
		rp.addClippedHit(clipY, clipH, rightHit{
			x: x + 1, y: y, w: w - 1, h: itemH,
			hoverID: hid, cursor: true,
			onClick: onClick,
		})
	}
	if tip != "" {
		qx := textX + width(lbl, pcFontBody, 0) + 12
		qhid := rp.nextHoverID()
		rpIco("icon-outline-ask", qx, cy, 15, p.sub)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: qx - 10, y: cy - 10, w: 20, h: 20,
			hoverID: qhid, tooltip: tip,
		})
	}
	return y + itemH
}

func (rp *rightPanelState) drawFullWidthNeutralBtn(x, y, w, clipY, clipH int, label string, onClick func(mx, my int)) int {
	p := theme
	bx, by, bw, bh := x+rpPadX, y+6, w-2*rpPadX, pcBtnMdH
	hid := rp.nextHoverID()
	bg := p.tile
	if rp.hoverID == hid {
		bg = p.tileHover
	}
	rpBox(bx, by, bw, bh, pcMediaThumbR, bg)
	rpCenter(bx+bw/2, by+bh/2, pcFont16, label, p.fg, 1)
	rp.addClippedHit(clipY, clipH, rightHit{
		x: bx, y: by, w: bw, h: bh,
		hoverID: hid, cursor: true,
		onClick: onClick,
	})
	return by + bh + 12
}

func (rp *rightPanelState) drawMediaTile(tx, ty, sz int, m inbox.Message, multi, selectedItem bool, clipY, clipH int, onClick, onRightClick func(mx, my int)) {
	p := theme
	hid := rp.nextHoverID()
	if clipH <= 0 || ty+sz <= clipY || ty >= clipY+clipH {
		return
	}
	rpBox(tx, ty, sz, sz, pcMediaThumbR, p.tile)
	kind := libraryKind(m)
	thumb := rpMediaThumbURL(m)
	if m.Image > 0 {
		rpPhoto(pic((m.Image-1)%8), tx, ty, sz, sz, pcMediaThumbR)
	} else if thumb != "" {
		if t := libraryTilePreview(m, thumb, sz); t != nil {
			side := min(t.w, t.h)
			src := rr((t.w-side)/2, (t.h-side)/2, max(1, side), max(1, side))
			dst := rr(tx, ty, sz, sz)
			if api.RenderCopy != nil && renderer != 0 {
				check(api.RenderCopy(renderer, t.id, &src, &dst))
			}
		} else if ph := pendingPhotoPlaceholder(m.Card()); ph != nil {
			drawRoundedTex(ph, tx, ty, sz, sz, pcMediaThumbR, pcMediaThumbR, pcMediaThumbR, pcMediaThumbR, true)
		} else {
			rpIco("chatbar-photo", tx+sz/2, ty+sz/2, 22, p.sub)
		}
	} else if kind == 2 {
		rpIco("icon-outline-video", tx+sz/2, ty+sz/2, 22, p.sub)
	} else {
		rpIco("chatbar-photo", tx+sz/2, ty+sz/2, 22, p.sub)
	}
	rpStrokeBoxAlpha(tx, ty, sz, sz, pcMediaThumbR, p.borderAlpha.rgb, p.borderAlpha.a)

	if kind == 2 {
		rpBoxAlpha(tx+sz/2-12, ty+sz/2-12, 24, 24, 12, 0x000000, 130)
		rpIco("icon-play", tx+sz/2+1, ty+sz/2, 12, white)
		if dur := m.Card().DurationMS; dur > 0 {
			s := dur / 1000
			durTxt := fmt.Sprintf("%d:%02d", s/60, s%60)
			dw := width(durTxt, pcFontBadge, 1) + 8
			rpBoxAlpha(tx+sz-dw-4, ty+sz-18, dw, 14, 3, 0x000000, 150)
			rpCenter(tx+sz-dw/2-4, ty+sz-11, pcFontBadge, durTxt, white, 1)
		}
	}
	if multi {
		cx, cy := tx+sz-22, ty+4
		if selectedItem {
			rpBox(cx, cy, 18, 18, 9, p.accent)
			rpIco("check", cx+9, cy+9, 10, white)
		} else {
			rpBoxAlpha(cx, cy, 18, 18, 9, 0x000000, 100)
			rpStrokeBoxAlpha(cx, cy, 18, 18, 9, white, 220)
		}
	} else if rp.hoverID == hid {
		rpStrokeBoxAlpha(tx, ty, sz, sz, pcMediaThumbR, p.accent, 220)
	}
	rp.addClippedHit(clipY, clipH, rightHit{
		x: tx, y: ty, w: sz, h: sz,
		hoverID: hid, cursor: true,
		onClick:      onClick,
		onRightClick: onRightClick,
	})
}

func (rp *rightPanelState) drawFileRow(x, y, w, clipY, clipH int, m inbox.Message, multi, picked, showHoverBtns bool) int {
	p := theme
	rowH := 56
	hid := rp.nextHoverID()
	if clipH <= 0 || y+rowH <= clipY || y >= clipY+clipH {
		return y + rowH
	}
	hovered := rp.hoverID == hid
	if hovered {
		rpFill(x+1, y, w-1, rowH, p.hover)
	}
	left := x + rpPadX
	if multi {
		rp.drawCheckbox(left, y+(rowH-rpCheckSz)/2, picked, false)
		left += 28
	}
	c := m.Card()
	ext := c.FileExt
	if ext == "" {
		ext = filepath.Ext(c.FileName)
	}
	rpBox(left, y+8, 40, 40, 4, p.subtle)
	rpIco(libraryFileIcon(ext), left+20, y+28, 22, p.accent)

	name := c.FileName
	if name == "" {
		name = strings.TrimPrefix(excerpt(m.Text), "[Tệp] ")
	}
	if name == "" {
		name = "Tệp đính kèm"
	}
	rightReserve := 20
	if showHoverBtns && !multi {
		rightReserve = 66
	}
	textX := left + 50
	maxW := max(60, x+w-textX-rightReserve)
	rpStr(textX, y+20, pcFontBody, trim(name, maxW, pcFontBody, 1), p.fg, 1)

	sizeStr := ""
	if c.Size > 0 {
		sizeStr = formatAttachmentSize(c.Size)
	}
	dateStr := rpFormatShortDate(m.At)
	if sizeStr != "" {
		rpStr(textX, y+40, pcFontFootnote, sizeStr, p.sub, 0)
	}
	if dateStr != "" {
		rpEnd(x+w-rpPadX, y+40, pcFontFootnote, dateStr, p.sub, 0)
	}

	rp.addClippedHit(clipY, clipH, rightHit{
		x: x + 1, y: y, w: w - 1, h: rowH,
		hoverID: hid, cursor: true,
		onClick: func(mx, my int) {
			if multi {
				rp.toggleMediaPick(m)
				return
			}
			rpOpenMediaMessage(m)
		},
		onRightClick: func(mx, my int) { rp.openMediaItemContextMenu(m, mx, my) },
	})

	if showHoverBtns && !multi {
		dlX, btnY := x+w-68, y+6
		dlHid := rp.nextHoverID()
		if rp.hoverID == dlHid {
			rpBox(dlX, btnY, 26, 26, 4, p.tile)
		}
		rpIco("Download_24_Line", dlX+13, btnY+13, 15, p.iconPrimary)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: dlX, y: btnY, w: 26, h: 26,
			hoverID: dlHid, cursor: true, tooltip: "Tải xuống",
			onClick: func(int, int) { rpDownloadMediaItem(m) },
		})

		moreX := x + w - 38
		mHid := rp.nextHoverID()
		if rp.hoverID == mHid {
			rpBox(moreX, btnY, 26, 26, 4, p.tile)
		}
		rpIco("icon-solid-more", moreX+13, btnY+13, 15, p.iconPrimary)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: moreX, y: btnY, w: 26, h: 26,
			hoverID: mHid, cursor: true,
			onClick: func(mx, my int) { rp.openMediaItemContextMenu(m, mx, my) },
		})
	}
	return y + rowH
}

func (rp *rightPanelState) drawLinkRow(x, y, w, clipY, clipH int, m inbox.Message, multi, picked, showHoverBtns bool) int {
	p := theme
	rowH := 56
	hid := rp.nextHoverID()
	if clipH <= 0 || y+rowH <= clipY || y >= clipY+clipH {
		return y + rowH
	}
	if rp.hoverID == hid {
		rpFill(x+1, y, w-1, rowH, p.hover)
	}
	left := x + rpPadX
	if multi {
		rp.drawCheckbox(left, y+(rowH-rpCheckSz)/2, picked, false)
		left += 28
	}
	c := m.Card()
	rpBox(left, y+8, 40, 40, 4, p.subtle)
	thumb := rpMediaThumbURL(m)
	if thumb != "" {
		if t := libraryTilePreview(m, thumb, 40); t != nil {
			side := min(t.w, t.h)
			src := rr((t.w-side)/2, (t.h-side)/2, max(1, side), max(1, side))
			dst := rr(left, y+8, 40, 40)
			if api.RenderCopy != nil && renderer != 0 {
				check(api.RenderCopy(renderer, t.id, &src, &dst))
			}
		} else {
			rpIco("icon-outline-link", left+20, y+28, 18, p.accent)
		}
	} else {
		rpIco("icon-outline-link", left+20, y+28, 18, p.accent)
	}

	rawLink := c.URL
	if links := messageLinks(m); len(links) > 0 && rawLink == "" {
		rawLink = links[0]
	}
	title := c.Title
	if title == "" {
		title = rawLink
	}
	if title == "" {
		title = excerpt(m.Text)
	}
	domain := c.Domain
	if domain == "" && rawLink != "" {
		if u, ok := parseWebAddress(rawLink); ok && u.Host != "" {
			domain = u.Host
		} else {
			domain = rawLink
		}
	}

	textX := left + 50
	dateStr := rpFormatShortDate(m.At)
	dateW := width(dateStr, pcFontFootnote, 0) + 12
	maxTitleW := max(60, x+w-textX-24)
	if showHoverBtns && !multi {
		maxTitleW = max(50, x+w-textX-68)
	}
	rpStr(textX, y+20, pcFontBody, trim(title, maxTitleW, pcFontBody, 1), p.fg, 1)
	rpStr(textX, y+40, pcFontFootnote, trim(domain, max(50, x+w-textX-dateW-rpPadX), pcFontFootnote, 0), p.accent, 0)
	if dateStr != "" {
		rpEnd(x+w-rpPadX, y+40, pcFontFootnote, dateStr, p.sub, 0)
	}

	rp.addClippedHit(clipY, clipH, rightHit{
		x: x + 1, y: y, w: w - 1, h: rowH,
		hoverID: hid, cursor: true,
		onClick: func(int, int) {
			if multi {
				rp.toggleMediaPick(m)
				return
			}
			rpOpenMediaMessage(m)
		},
		onRightClick: func(mx, my int) { rp.openMediaItemContextMenu(m, mx, my) },
	})

	if showHoverBtns && !multi {
		cpX, btnY := x+w-68, y+6
		cpHid := rp.nextHoverID()
		if rp.hoverID == cpHid {
			rpBox(cpX, btnY, 26, 26, 4, p.tile)
		}
		rpIco("icon-outline-copy", cpX+13, btnY+13, 15, p.iconPrimary)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: cpX, y: btnY, w: 26, h: 26,
			hoverID: cpHid, cursor: true, tooltip: "Sao chép liên kết",
			onClick: func(int, int) {
				if rawLink != "" {
					copyText(rawLink)
					notice("Đã sao chép liên kết")
				}
			},
		})

		moreX := x + w - 38
		mHid := rp.nextHoverID()
		if rp.hoverID == mHid {
			rpBox(moreX, btnY, 26, 26, 4, p.tile)
		}
		rpIco("icon-solid-more", moreX+13, btnY+13, 15, p.iconPrimary)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: moreX, y: btnY, w: 26, h: 26,
			hoverID: mHid, cursor: true,
			onClick: func(mx, my int) { rp.openMediaItemContextMenu(m, mx, my) },
		})
	}
	return y + rowH
}

func (rp *rightPanelState) openReportFlow(slot int, row inbox.Row) {
	name := row.Name
	if slot >= 0 && slot < len(people) && people[slot].name != "" {
		name = people[slot].name
	}
	form("Báo xấu · "+name, "Nhập lý do báo xấu", "", "Gửi báo xấu", nil, func(reason string) {
		reason = strings.TrimSpace(reason)
		if reason == "" {
			if sheet != nil {
				sheet.status = "Vui lòng nhập lý do báo xấu"
			}
			return
		}
		if online == nil || online.c == nil {
			dismissSheet()
			notice("Đã ghi nhận báo xấu")
			return
		}
		uid := socialStripUserID(row.ID)
		if !row.Direct {
			uid = model.ID(row.ID.StripGroupPrefix())
		}
		dismissSheet()
		rp.runAsyncAction("report", 0, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
			if err := reportContactAbuse(ctx, c, uid, 0, reason); err != nil {
				return "", nil, err
			}
			return "Đã gửi báo xấu", nil, nil
		})
	})
}

func (rp *rightPanelState) triggerLeaveGroup(slot int, row inbox.Row) {
	if row.Direct || row.Left {
		return
	}
	if local != nil {
		showGroupDeparture(row.ID, nil, personChoice{}, row.IsCommunity, row.Members == 1)
		return
	}
	if online != nil && online.c != nil {
		beginGroupDeparture(row.ID)
	}
}

// --- View 1: rpMembers (← Thành viên) ---

func (rp *rightPanelState) drawMembers(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	bodyY := y + headerH
	bodyH := max(0, h-headerH)
	rp.viewH = bodyH
	if !rp.members.loaded && !rp.members.loading {
		rp.loadMembersAsync(slot, row)
	}
	rp.rebuildFilteredMembers()

	var selfID model.ID
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	role := resolveGroupRole(rp.groupInfo, selfID)
	isAdmin := role.isAdmin() || local != nil
	canAdd := !row.Left && (rp.groupInfo == nil || canAddGroupMembers(rp.groupInfo, selfID))
	memberTypes := groupMemberTypes(rp.groupInfo)

	scroll := rp.scrollOffset()
	curY := bodyY - scroll
	rpClipPush(x+1, bodyY, w-1, bodyH)

	// Top CTA: full-width "Thêm thành viên"
	if canAdd {
		bx, by, bw, bh := x+rpPadX, curY+14, w-2*rpPadX, pcBtnMdH
		hid := rp.nextHoverID()
		bg := p.tile
		if rp.hoverID == hid {
			bg = p.tileHover
		}
		rpBox(bx, by, bw, bh, pcMediaThumbR, bg)
		label := "Thêm thành viên"
		lw := width(label, pcFontBody, 1)
		startX := bx + (bw-lw-24)/2
		rpIco("outline-add-member", startX+9, by+bh/2, 18, p.iconPrimary)
		rpStr(startX+24, by+bh/2, pcFontBody, label, p.fg, 1)
		rp.addClippedHit(bodyY, bodyH, rightHit{
			x: bx, y: by, w: bw, h: bh,
			hoverID: hid, cursor: true,
			onClick: func(int, int) { openSocial("invite", slot) },
		})
		curY = by + bh + 10
	} else {
		curY += 10
	}

	// Inline pending approval banner (admin & pending > 0)
	if isAdmin && rp.pendingCnt > 0 {
		ph := 44
		hid := rp.nextHoverID()
		bg := p.infoBg
		if rp.hoverID == hid {
			bg = p.btnTonal
		}
		rpBox(x+rpPadX, curY, w-2*rpPadX, ph, 6, bg)
		rpCircle(x+rpPadX+12, curY+ph/2-3, 6, p.badgeRed)
		rpStr(x+rpPadX+24, curY+ph/2, pcFontBody, fmt.Sprintf("Duyệt thành viên (%d)", rp.pendingCnt), p.accent, 1)
		rpIco("Chevron_Right_24_Line", x+w-rpPadX-14, curY+ph/2, 16, p.accent)
		rp.addClippedHit(bodyY, bodyH, rightHit{
			x: x + rpPadX, y: curY, w: w - 2*rpPadX, h: ph,
			hoverID: hid, cursor: true,
			onClick: func(int, int) { rp.push(rpApprovalQueue) },
		})
		curY += ph + 10
	}

	// Title row: "Danh sách thành viên (N)" + ... menu
	totalN := len(rp.members.all)
	if rp.groupInfo != nil && groupMemberCount(rp.groupInfo) > totalN && !rp.members.hidden {
		totalN = groupMemberCount(rp.groupInfo)
	}
	rpStr(x+rpPadX, curY+14, pcFontBody, fmt.Sprintf("Danh sách thành viên (%d)", totalN), p.fg, 1)
	moreX, moreY := x+w-rpPadX-28, curY
	mhid := rp.nextHoverID()
	if rp.hoverID == mhid {
		rpBox(moreX, moreY, 28, 28, 14, p.hover)
	}
	rpIco("icon-solid-more", moreX+14, moreY+14, 16, p.iconPrimary)
	rp.addClippedHit(bodyY, bodyH, rightHit{
		x: moreX, y: moreY, w: 28, h: 28,
		hoverID: mhid, cursor: true,
		onClick: func(mx, my int) {
			name := row.Name
			if slot >= 0 && slot < len(people) && people[slot].name != "" {
				name = people[slot].name
			}
			popupAt(mx, my,
				menuEntry{"icon-outline-copy", "Sao chép tên nhóm", func() { copyText(name); notice("Đã sao chép tên nhóm") }},
				menuEntry{"icon-outline-settings", "Quản lý nhóm", func() { openRightPanelScreen(rpGroupSetting) }},
			)
		},
	})
	curY += 34

	// Rounded search pill (focus="rpSearch", Vietnamese IME + accent-folded filter)
	curY = rp.drawSearchPill(x, curY, w, bodyY, bodyH, "Tìm kiếm thành viên") + 8

	// lockViewMember privacy notice banner
	if rp.members.hidden {
		bh := 44
		rpBox(x+rpPadX, curY, w-2*rpPadX, bh, 6, p.subtle)
		rpIco("Lock_24_Line", x+rpPadX+16, curY+bh/2, 16, p.sub)
		lines := wrapLines("Chỉ trưởng và phó nhóm mới xem được danh sách thành viên", w-2*rpPadX-40, pcFontFootnote, 0, 2)
		for i, ln := range lines {
			rpStr(x+rpPadX+32, curY+14+i*16, pcFontFootnote, ln, p.sub, 0)
		}
		curY += bh + 8
	}

	if rp.members.loading && len(rp.members.all) == 0 {
		rpCenter(x+w/2, curY+40, pcFontBody, "Đang tải danh sách thành viên…", p.sub, 0)
		curY += 80
	} else if rp.members.err != "" && len(rp.members.all) == 0 {
		rpCenter(x+w/2, curY+40, pcFontBody, rp.members.err, p.err, 0)
		curY += 80
	} else if len(rp.members.filtered) == 0 {
		msg := "Không tìm thấy thành viên"
		if rp.search.query == "" {
			msg = "Chưa có thành viên"
		}
		rpCenter(x+w/2, curY+40, pcFontBody, msg, p.sub, 0)
		curY += 80
	} else {
		// Virtualized row draw so large groups stay fast and trigger viewport avatar hydration
		listTopY := curY
		firstVisible := max(0, (bodyY-listTopY)/rpMemberRowH)
		lastVisible := min(len(rp.members.filtered), firstVisible+bodyH/rpMemberRowH+3)
		rp.members.lastScrollRow = firstVisible
		if rp.members.profilesCh == nil {
			rp.startMemberViewportHydration()
		}
		for idx := firstVisible; idx < lastVisible; idx++ {
			m := rp.members.all[rp.members.filtered[idx]]
			ry := listTopY + idx*rpMemberRowH
			rp.drawMemberRow(x, ry, w, bodyY, bodyH, slot, row, m, selfID, memberTypes)
		}
		curY = listTopY + len(rp.members.filtered)*rpMemberRowH + 12
	}

	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)
	rp.drawHeader(x, y, w, "Thành viên", true, nil)
}

func (rp *rightPanelState) drawMemberRow(x, y, w, clipY, clipH, slot int, row inbox.Row, m personChoice, selfID model.ID, memberTypes map[model.ID]int) {
	p := theme
	hid := rp.nextHoverID()
	hovered := rp.hoverID == hid
	if hovered {
		rpFill(x+1, y, w-1, rpMemberRowH, p.hover)
	}

	// 40x40 real circular avatar (.zavatar-m) + 16x16 Gold/Silver Key_24_Filled badge
	ax, ay := x+rpPadX, y+(rpMemberRowH-avaM)/2
	rpDrawMemberAvatar(m.slot, m.id.String(), m.name, m.avatar, ax, ay, avaM)
	rpDrawAdminKeyBadge(m.role, ax, ay, avaM)

	isSelf := (!selfID.IsEmpty() && m.id == selfID) || m.id == "self"
	isBot := isZaloBotType(memberTypes[m.id])
	isFriend := m.slot >= 0 && groups != nil && m.slot < len(groups.rows) && (groups.rows[m.slot].Friend || !live)

	subtitle := m.role
	if isSelf {
		if subtitle != "" {
			subtitle += " · Bạn"
		} else {
			subtitle = "Bạn"
		}
	} else if isBot && subtitle == "" {
		subtitle = "Zalo Bot"
	}

	// Register parent row hit FIRST so child buttons ("Kết bạn" / "...") win in reverse hit-test order.
	member := m
	rp.addClippedHit(clipY, clipH, rightHit{
		x: x + 1, y: y, w: w - 1, h: rpMemberRowH,
		hoverID: hid, cursor: true,
		onClick: func(int, int) {
			rp.openMemberProfile(member, isSelf)
		},
		onRightClick: func(cx, cy int) {
			rp.openMemberContextMenu(slot, row, member, selfID, cx, cy)
		},
	})

	// Right controls: inline "Kết bạn" for non-friends & hover "..." menu button
	rightPad := rpPadX
	mhid := rp.nextHoverID()
	fhid := rp.nextHoverID()
	showMore := hovered || rp.hoverID == mhid || rp.hoverID == fhid
	if showMore {
		mx := x + w - rpPadX - 28
		my := y + (rpMemberRowH-28)/2
		if rp.hoverID == mhid {
			rpBox(mx, my, 28, 28, 14, p.tile)
		}
		rpIco("icon-solid-more", mx+14, my+14, 16, p.iconPrimary)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: mx, y: my, w: 28, h: 28,
			hoverID: mhid, cursor: true,
			onClick: func(cx, cy int) { rp.openMemberContextMenu(slot, row, member, selfID, cx, cy) },
		})
		rightPad += 34
	}
	if !isSelf && !isBot && !isFriend && live && validID(m.id) {
		btnW, btnH := 64, 26
		bx := x + w - rightPad - btnW
		by := y + (rpMemberRowH-btnH)/2
		fbg := p.btnTonal
		if rp.hoverID == fhid {
			fbg = p.btnTonalHover
		}
		rpBox(bx, by, btnW, btnH, 4, fbg)
		rpCenter(bx+btnW/2, by+btnH/2, pcFontFootnote, "Kết bạn", p.btnTonalFG, 1)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: bx, y: by, w: btnW, h: btnH,
			hoverID: fhid, cursor: true,
			onClick: func(int, int) {
				rp.sendMemberFriendRequest(member)
			},
		})
		rightPad += btnW + 8
	}

	textX := ax + avaM + 12
	nameMaxW := max(60, x+w-textX-rightPad)
	if subtitle != "" {
		rpStr(textX, y+22, pcFontBody, trim(m.name, nameMaxW, pcFontBody, 1), p.fg, 1)
		rpStr(textX, y+42, pcFontFootnote, trim(subtitle, nameMaxW, pcFontFootnote, 0), p.sub, 0)
	} else {
		rpStr(textX, y+rpMemberRowH/2, pcFontBody, trim(m.name, nameMaxW, pcFontBody, 1), p.fg, 1)
	}
}

func (rp *rightPanelState) openMemberProfile(m personChoice, isSelf bool) {
	if isSelf {
		openSelfProfile()
		return
	}
	if m.slot >= 0 {
		openPeerProfile(m.slot)
		return
	}
	openProfileByUser(&model.UserProfile{
		UID:         m.id,
		DisplayName: m.name,
		Avatar:      m.avatar,
	}, "")
}

func (rp *rightPanelState) sendMemberFriendRequest(m personChoice) {
	if online == nil || online.c == nil {
		return
	}
	confirm("Gửi lời mời kết bạn", "Gửi lời mời kết bạn tới "+m.name+"?", func() {
		rp.runAsyncAction("friend", 0, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
			if _, err := c.Friend.SendRequest(ctx, zalo.FriendRequestReq{ToUID: m.id, Message: "Xin chào, mình là " + profileName}); err != nil {
				return "", nil, err
			}
			return "Đã gửi lời mời kết bạn tới " + m.name, nil, nil
		})
	})
}

func (rp *rightPanelState) openMemberContextMenu(slot int, row inbox.Row, m personChoice, selfID model.ID, mx, my int) {
	isSelf := (!selfID.IsEmpty() && m.id == selfID) || m.id == "self"
	var b menuBuilder
	if !isSelf {
		b.add("tab-msg-act", "Nhắn tin", func() {
			if m.slot >= 0 {
				focusConversation(m.slot)
			} else {
				showConversation("u"+m.id, m.name, 0, m.avatar)
			}
		})
	}
	b.add("User_24_Line", "Xem trang cá nhân", func() {
		rp.openMemberProfile(m, isSelf)
	})

	if isSelf && !row.Left {
		b.sep()
		b.addDanger("Exit_24_Line", "Rời nhóm", func() {
			rp.triggerLeaveGroup(slot, row)
		})
		popupStyled(mx, my, b.items)
		return
	}

	if local != nil && m.slot >= 0 && m.role != "Trưởng nhóm" {
		b.sep()
		if m.role == "Phó nhóm" {
			b.add("icon-outline-admin", "Xóa phó nhóm", func() {
				if sampleRole(slot, m, "demote") {
					rp.reloadScreen(rpMembers)
				}
			})
		} else {
			b.add("icon-outline-admin", "Thêm phó nhóm", func() {
				if sampleRole(slot, m, "promote") {
					rp.reloadScreen(rpMembers)
				}
			})
		}
		b.addDanger("Exit_24_Line", "Xóa khỏi nhóm", func() {
			confirm("Xóa khỏi nhóm", "Xóa "+m.name+" khỏi nhóm?", func() {
				if sampleRole(slot, m, "kick") {
					rp.reloadScreen(rpMembers)
				}
			})
		})
		popupStyled(mx, my, b.items)
		return
	}

	if rp.groupInfo != nil && canManageGroupTarget(rp.groupInfo, selfID, m.id) {
		owner := resolveGroupRole(rp.groupInfo, selfID).isOwner()
		gid := row.ID
		b.sep()
		if owner {
			if m.role == "Phó nhóm" {
				b.add("icon-outline-admin", "Xóa phó nhóm", func() {
					rp.runAsyncAction("demote", rpMembers, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
						return "Đã xóa quyền phó nhóm", nil, memberWrite(ctx, c, gid, m.id, "demote")
					})
				})
			} else {
				b.add("icon-outline-admin", "Thêm phó nhóm", func() {
					rp.runAsyncAction("promote", rpMembers, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
						return "Đã bổ nhiệm phó nhóm", nil, memberWrite(ctx, c, gid, m.id, "promote")
					})
				})
			}
		}
		b.addDanger("Exit_24_Line", "Xóa khỏi nhóm", func() {
			confirm("Xóa khỏi nhóm", "Xóa "+m.name+" khỏi nhóm?", func() {
				rp.runAsyncAction("kick", rpMembers, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
					return "Đã xóa " + m.name + " khỏi nhóm", nil, memberWrite(ctx, c, gid, m.id, "kick")
				})
			})
		})
		b.addDanger("icon-outline-block", "Chặn tham gia lại", func() {
			confirm("Chặn tham gia nhóm", "Xóa và chặn "+m.name+" tham gia lại nhóm?", func() {
				rp.runAsyncAction("block", rpMembers, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
					return "Đã chặn " + m.name, nil, memberWrite(ctx, c, gid, m.id, "block")
				})
			})
		})
	}
	popupStyled(mx, my, b.items)
}

// --- View 2: rpMedia (← Kho lưu trữ) ---

func (rp *rightPanelState) mediaPickKey(m inbox.Message) string {
	if id := m.GlobalMsgID(); id != "" {
		return id
	}
	return fmt.Sprintf("at:%d:%s", m.At, m.Text)
}

func (rp *rightPanelState) toggleMediaPick(m inbox.Message) {
	k := rp.mediaPickKey(m)
	if rp.media.picked[k] {
		delete(rp.media.picked, k)
	} else {
		rp.media.picked[k] = true
	}
}

func (rp *rightPanelState) pickedMediaItems() []inbox.Message {
	seen := make(map[string]bool, len(rp.media.picked))
	items := make([]inbox.Message, 0, len(rp.media.picked))
	for _, m := range rp.media.items {
		key := rp.mediaPickKey(m)
		if rp.media.picked[key] && !seen[key] {
			items = append(items, m)
			seen[key] = true
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.At != b.At {
			return a.At < b.At
		}
		if len(a.ID) != len(b.ID) {
			return len(a.ID) < len(b.ID)
		}
		return a.ID < b.ID
	})
	return items
}

func (rp *rightPanelState) filteredMediaItems() []inbox.Message {
	lib := &chatLibrary{
		tab:          rp.media.tab,
		senderFilter: rp.media.senderFilter,
		dateFilter:   rp.media.dateFilter,
		typeFilter:   rp.media.typeFilter,
	}
	needle := searchFold(strings.TrimSpace(rp.search.query))
	now := time.Now()
	out := make([]inbox.Message, 0, len(rp.media.items))
	for _, m := range rp.media.items {
		if !lib.matchesFilters(m, now) {
			continue
		}
		if needle != "" {
			c := m.Card()
			hay := searchFold(m.Text + " " + m.Sender + " " + c.FileName + " " + c.Title + " " + c.URL + " " + c.Domain)
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

func (rp *rightPanelState) drawMedia(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	rp.ensureScreenLoaded(rpMedia)
	multi := rp.media.multiSelect
	footerH := 0
	if multi {
		footerH = rpMultiBarH
	}
	tabsTop := y + headerH
	bodyY := tabsTop + rpSubTabH
	bodyH := max(0, h-headerH-rpSubTabH-footerH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll
	rpClipPush(x+1, bodyY, w-1, bodyH)

	// Inline .media-filter-bar
	curY += 10
	if rp.media.tab == libraryTabFile || rp.media.tab == libraryTabLink {
		hint := "Tìm kiếm file"
		if rp.media.tab == libraryTabLink {
			hint = "Tìm kiếm link"
		}
		curY = rp.drawSearchPill(x, curY, w, bodyY, bodyH, hint) + 8
	}

	// Inline dropdown pills: Người gửi | Ngày gửi | (Loại on Ảnh/Video & File)
	px := x + rpPadX
	drawFilterPill := func(label string, active bool, onTap func(mx, my int)) {
		pw := min(110, width(label, pcFontFootnote, 1)+26)
		if px+pw > x+w-rpPadX {
			px = x + rpPadX
			curY += 32
		}
		hid := rp.nextHoverID()
		bg := p.field
		ink := p.fg
		if active {
			bg = p.infoBg
			ink = p.accent
		} else if rp.hoverID == hid {
			bg = p.hover
		}
		rpBox(px, curY, pw, 26, 13, bg)
		rpStr(px+10, curY+13, pcFontFootnote, trim(label, pw-24, pcFontFootnote, 1), ink, 1)
		rpIco("icon-solid-down-1", px+pw-10, curY+13, 8, ink)
		rp.addClippedHit(bodyY, bodyH, rightHit{
			x: px, y: curY, w: pw, h: 26,
			hoverID: hid, cursor: true,
			onClick: onTap,
		})
		px += pw + 6
	}

	senderLbl := "Người gửi"
	if rp.media.senderFilter != "" {
		senderLbl = rp.media.senderFilter
	}
	drawFilterPill(senderLbl, rp.media.senderFilter != "", func(mx, my int) {
		var items []menuEntry
		items = append(items, menuEntry{"User_24_Line", "Tất cả người gửi", func() {
			rp.media.senderFilter = ""
			rp.setScrollOffset(0)
		}})
		for _, nm := range rp.media.senders {
			who := nm
			items = append(items, menuEntry{"User_24_Line", who, func() {
				rp.media.senderFilter = who
				rp.setScrollOffset(0)
			}})
		}
		popupAt(mx, my, items...)
	})

	dateLabels := []string{"Ngày gửi", "Hôm nay", "7 ngày qua", "30 ngày qua"}
	dateLbl := dateLabels[max(0, min(len(dateLabels)-1, rp.media.dateFilter))]
	drawFilterPill(dateLbl, rp.media.dateFilter != libraryDateAll, func(mx, my int) {
		var items []menuEntry
		for idx, opt := range []string{"Mọi thời gian", "Hôm nay", "7 ngày qua", "30 ngày qua"} {
			v := idx
			items = append(items, menuEntry{"outline-clock", opt, func() {
				rp.media.dateFilter = v
				rp.setScrollOffset(0)
				rp.loadMediaAsync(slot, row, false)
			}})
		}
		popupAt(mx, my, items...)
	})

	if rp.media.tab == libraryTabMedia || rp.media.tab == libraryTabFile {
		lib := &chatLibrary{tab: rp.media.tab}
		typeLbl := "Loại"
		if rp.media.typeFilter != 0 {
			typeLbl = lib.typeFilterLabel(rp.media.typeFilter)
		}
		drawFilterPill(typeLbl, rp.media.typeFilter != 0, func(mx, my int) {
			maxOpt := 2
			if rp.media.tab == libraryTabFile {
				maxOpt = 5
			}
			var items []menuEntry
			for opt := 0; opt <= maxOpt; opt++ {
				v := opt
				items = append(items, menuEntry{"icon-outline-file", lib.typeFilterLabel(v), func() {
					rp.media.typeFilter = v
					rp.setScrollOffset(0)
				}})
			}
			popupAt(mx, my, items...)
		})
	}
	curY += 34

	if rp.media.note != "" {
		rpStr(x+rpPadX, curY+8, pcFontFootnote, trim(rp.media.note, w-2*rpPadX, pcFontFootnote, 0), p.sub, 0)
		curY += 20
	}

	filtered := rp.filteredMediaItems()
	if rp.media.loading && len(filtered) == 0 {
		rpCenter(x+w/2, curY+48, pcFontBody, "Đang tải kho lưu trữ…", p.sub, 0)
		curY += 96
	} else if len(filtered) == 0 {
		empty := "Chưa có Ảnh/Video nào"
		if rp.media.tab == libraryTabFile {
			empty = "Chưa có File nào"
		} else if rp.media.tab == libraryTabLink {
			empty = "Chưa có Link nào"
		}
		rpCenter(x+w/2, curY+48, pcFontBody, empty, p.sub, 0)
		curY += 96
	} else {
		// Group items by date header ("Ngày dd/mm/yyyy")
		type dateGroup struct {
			label string
			items []inbox.Message
		}
		var groupsList []dateGroup
		for _, m := range filtered {
			lbl := "Gần đây"
			if m.At > 0 {
				lbl = "Ngày " + time.UnixMilli(m.At).Format("02/01/2006")
			}
			if len(groupsList) == 0 || groupsList[len(groupsList)-1].label != lbl {
				groupsList = append(groupsList, dateGroup{label: lbl, items: []inbox.Message{m}})
			} else {
				groupsList[len(groupsList)-1].items = append(groupsList[len(groupsList)-1].items, m)
			}
		}

		for _, grp := range groupsList {
			rpStr(x+rpPadX, curY+14, pcFontSmall, grp.label, p.fg, 1)
			curY += 28
			if rp.media.tab == libraryTabMedia {
				// Date-grouped 3-column 98x98 grid (pcMediaThumbLg)
				for idx, m := range grp.items {
					col := idx % 3
					ridx := idx / 3
					tx := x + rpPadX + col*(pcMediaThumbLg+8)
					ty := curY + ridx*(pcMediaThumbLg+8)
					item := m
					picked := rp.media.picked[rp.mediaPickKey(item)]
					rp.drawMediaTile(tx, ty, pcMediaThumbLg, item, multi, picked, bodyY, bodyH, func(int, int) {
						if multi {
							rp.toggleMediaPick(item)
							return
						}
						rpOpenMediaMessage(item)
					}, func(mx, my int) {
						rp.openMediaItemContextMenu(item, mx, my)
					})
				}
				rowsN := (len(grp.items) + 2) / 3
				curY += rowsN*(pcMediaThumbLg+8) + 6
			} else if rp.media.tab == libraryTabFile {
				for _, m := range grp.items {
					picked := rp.media.picked[rp.mediaPickKey(m)]
					curY = rp.drawFileRow(x, curY, w, bodyY, bodyH, m, multi, picked, true)
				}
				curY += 6
			} else {
				for _, m := range grp.items {
					picked := rp.media.picked[rp.mediaPickKey(m)]
					curY = rp.drawLinkRow(x, curY, w, bodyY, bodyH, m, multi, picked, true)
				}
				curY += 6
			}
		}

		if rp.media.hasMore {
			if rp.media.loading {
				rpCenter(x+w/2, curY+20, pcFontFootnote, "Đang tải thêm…", p.sub, 0)
				curY += 40
			} else {
				curY = rp.drawFullWidthNeutralBtn(x, curY, w, bodyY, bodyH, "Tải thêm", func(int, int) {
					rp.loadMediaAsync(slot, row, true)
				})
			}
		}
	}

	curY += 12
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)

	// Sticky 54px Multi-Select bottom bar
	if multi {
		fy := y + h - rpMultiBarH
		rpFill(x+1, fy, w-1, rpMultiBarH, p.bg)
		rpFill(x+1, fy, w-1, 1, p.line)
		nPicked := len(rp.media.picked)
		pillText := fmt.Sprintf("Đã chọn %d", nPicked)
		pillW := width(pillText, pcFontSmall, 1) + 20
		rpBox(x+rpPadX, fy+14, pillW, 26, 13, p.infoBg)
		rpCenter(x+rpPadX+pillW/2, fy+27, pcFontSmall, pillText, p.accent, 1)

		// Action icons: Forward, Download, Delete
		drawBarIcon := func(bx int, iconName, tip string, danger bool, onTap func(mx, my int)) {
			hid := rp.nextHoverID()
			if rp.hoverID == hid && nPicked > 0 {
				rpBox(bx, fy+11, 32, 32, 16, p.hover)
			}
			ink := p.iconPrimary
			if danger {
				ink = p.err
			}
			if nPicked == 0 {
				ink = p.iconDisabled
			}
			rpIco(iconName, bx+16, fy+27, 19, ink)
			if nPicked > 0 {
				rp.addHit(rightHit{
					x: bx, y: fy + 11, w: 32, h: 32,
					hoverID: hid, cursor: true, tooltip: tip,
					onClick: onTap,
				})
			}
		}
		clearPicked := func() {
			if groups != nil && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == row.ID {
				rp.media.picked = map[string]bool{}
				rp.media.multiSelect = false
			}
		}
		drawBarIcon(x+w-120, "icon-outline-share", "Chia sẻ", false, func(int, int) {
			openForwardDialog(row.ID, rp.pickedMediaItems(), nil, clearPicked)
		})
		drawBarIcon(x+w-84, "Download_24_Line", "Tải về", false, func(int, int) {
			downloadSelectedMedia(rp.pickedMediaItems(), row.ID, clearPicked)
		})
		drawBarIcon(x+w-48, "outline-trash", "Xóa chỉ ở phía tôi", true, func(int, int) {
			picked := rp.pickedMediaItems()
			if len(picked) == 0 {
				return
			}
			confirm("Xóa khỏi kho lưu trữ", fmt.Sprintf("Xóa %d mục đã chọn chỉ ở phía bạn?", len(picked)), func() {
				rp.media.multiSelect = false
				rp.media.picked = map[string]bool{}
				if online == nil || online.c == nil {
					return
				}
				direct := row.Direct
				tid := row.ID
				a := online.archive
				rp.runAsyncAction("rmMedia", rpMedia, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
					if err := removeLibraryItems(ctx, c, a, tid, direct, picked); err != nil {
						return "", nil, err
					}
					return "Đã xóa khỏi kho lưu trữ", func() { rp.invalidateRemovedMedia(tid) }, nil
				})
			})
		})
	}

	// Sticky 48px 3-tab bar
	rpDrawTabBar(rp, x, tabsTop, w, libraryTabs, rp.media.tab, func(idx int) {
		if idx != rp.media.tab {
			rp.media.tab = idx
			rp.media.typeFilter = 0
			rp.media.multiSelect = false
			rp.media.picked = map[string]bool{}
			rp.setScrollOffset(0)
			rp.clearSearch()
			rp.loadMediaAsync(slot, row, false)
		}
	})

	// Sticky 68px Header with top-right "Chọn" / "Hủy" toggle
	rp.drawHeader(x, y, w, "Kho lưu trữ", true, func() {
		lbl := "Chọn"
		ink := p.fg
		if rp.media.multiSelect {
			lbl = "Hủy"
			ink = p.accent
		}
		bw := width(lbl, pcFontBody, 1) + 16
		bx := x + w - bw - 8
		by := y + (headerH-28)/2
		hid := rp.nextHoverID()
		if rp.hoverID == hid {
			rpBox(bx, by, bw, 28, 4, p.hover)
		}
		rpCenter(bx+bw/2, by+14, pcFontBody, lbl, ink, 1)
		rp.addHit(rightHit{
			x: bx, y: by, w: bw, h: 28,
			hoverID: hid, cursor: true,
			onClick: func(int, int) {
				rp.media.multiSelect = !rp.media.multiSelect
				if !rp.media.multiSelect {
					rp.media.picked = map[string]bool{}
				}
			},
		})
	})
}

// Both the general preview and the full library can remove a row. Refresh
// the visible preview now and invalidate the off-screen one for the next visit.
func (rp *rightPanelState) invalidateRemovedMedia(id model.ID) {
	if rp.threadID != id {
		return
	}
	rp.generalLoaded = false
	if rp.current() == rpGeneral {
		rp.reloadScreen(rpGeneral)
	}
}

func (rp *rightPanelState) openMediaItemContextMenu(m inbox.Message, mx, my int) {
	slot, row, ok := rp.currentSlotAndRow()
	if !ok {
		return
	}
	var b menuBuilder
	blocked := blockSharingActive(row.ID)
	if blocked {
		b.addDisabled("icon-outline-share", "Chia sẻ", nil)
	} else {
		b.add("icon-outline-share", "Chia sẻ", func() {
			if !blockSharingActive(row.ID) {
				openForwardMessageSheet(m, row.ID)
			}
		})
	}
	if m.ID != "" {
		b.add("Jumpmsg_24_Line", "Xem tin nhắn gốc", func() { jumpMessage(slot, row.ID, m.ID, m.Text) })
	}
	kind := libraryKind(m)
	if kind == 1 || kind == 2 || kind == 3 {
		if !canSaveMedia(m, blocked, time.Now().UnixMilli()) || libraryItemExpired(m, time.Now().UnixMilli()) {
			b.addDisabled("Download_24_Line", "Tải về", nil)
		} else {
			b.add("Download_24_Line", "Tải về", func() {
				if rp.threadID == row.ID {
					rpDownloadMediaItem(m)
				}
			})
		}
	}
	if kind == 4 {
		c := m.Card()
		link := c.URL
		if links := messageLinks(m); len(links) > 0 && link == "" {
			link = links[0]
		}
		if link != "" {
			if blocked {
				b.addDisabled("icon-outline-copy", "Sao chép liên kết", nil)
			} else {
				b.add("icon-outline-copy", "Sao chép liên kết", func() {
					if !blockSharingActive(row.ID) {
						copyText(link)
						notice("Đã sao chép liên kết")
					}
				})
			}
		}
	}
	if online != nil && online.c != nil && m.ID != "" {
		b.sep()
		b.addDanger("outline-trash", "Xóa chỉ ở phía tôi", func() {
			confirm("Xóa khỏi kho lưu trữ", "Xóa mục này chỉ ở phía bạn?", func() {
				tid := row.ID
				direct := row.Direct
				if online == nil || rp.threadID != tid {
					return
				}
				a := online.archive
				rp.runAsyncAction("rmOneMedia", rpMedia, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
					if err := removeLibraryItems(ctx, c, a, tid, direct, []inbox.Message{m}); err != nil {
						return "", nil, err
					}
					return "Đã xóa khỏi kho lưu trữ", func() { rp.invalidateRemovedMedia(tid) }, nil
				})
			})
		})
	}
	popupStyled(mx, my, b.items)
}

// --- View 3: rpBoard (← Bảng tin nhóm) & rpReminders (← Danh sách nhắc hẹn) ---

func (rp *rightPanelState) drawBoard(x, y, w, h, slot int, row inbox.Row, remindersOnly bool) {
	p := theme
	if remindersOnly {
		rp.ensureScreenLoaded(rpReminders)
	} else {
		rp.ensureScreenLoaded(rpBoard)
	}

	tabsH := 0
	if !remindersOnly && !row.Direct {
		tabsH = rpSubTabH
	}
	bodyY := y + headerH + tabsH
	bodyH := max(0, h-headerH-tabsH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll + 8
	rpClipPush(x+1, bodyY, w-1, bodyH)

	if rp.board.loading && len(rp.board.items) == 0 {
		rpCenter(x+w/2, curY+56, pcFontBody, "Đang tải…", p.sub, 0)
		curY += 100
	} else if rp.board.err != "" && len(rp.board.items) == 0 {
		rpCenter(x+w/2, curY+56, pcFontBody, rp.board.err, p.err, 0)
		curY += 100
	} else if len(rp.board.items) == 0 {
		// P4C-19: clean empty-state illustration + explanatory copy + tonal create CTA
		curY = rp.drawBoardEmptyState(x, curY, w, bodyY, bodyH, slot, row, remindersOnly)
	} else {
		for _, topic := range rp.board.items {
			t := topic
			if remindersOnly || t.isReminder() {
				curY = rp.drawReminderCard(x, curY, w, bodyY, bodyH, slot, row, t)
			} else {
				curY = rp.drawBoardCard(x, curY, w, bodyY, bodyH, slot, row, t)
			}
		}
		if rp.board.hasMore {
			curY = rp.drawFullWidthNeutralBtn(x, curY, w, bodyY, bodyH, "Xem thêm", func(int, int) {
				rp.loadBoardAsync(slot, row, rp.board.tab, true)
			})
		}
	}

	curY += 12
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)

	// Sticky 48px tabs for rpBoard (Tất cả | Tin ghim | Ghi chú | Bình chọn — Tin ghim switches IN-PLACE!)
	if !remindersOnly && !row.Direct {
		boardTabs := []struct {
			tab   int
			label string
		}{
			{boardTabAll, "Tất cả"},
			{boardTabPins, "Tin ghim"},
			{boardTabNotes, "Ghi chú"},
			{boardTabPolls, "Bình chọn"},
		}
		labels := []string{"Tất cả", "Tin ghim", "Ghi chú", "Bình chọn"}
		activeIdx := 0
		for i, bt := range boardTabs {
			if bt.tab == rp.board.tab {
				activeIdx = i
				break
			}
		}
		rpDrawTabBar(rp, x, y+headerH, w, labels, activeIdx, func(idx int) {
			target := boardTabs[idx].tab
			if target != rp.board.tab {
				rp.board.tab = target
				rp.setScrollOffset(0)
				rp.loadBoardAsync(slot, row, target, false)
			}
		})
	}

	// Sticky 68px header + right "+" create button
	hdrTitle := "Bảng tin nhóm"
	if row.IsCommunity || isCommunityGroup(rp.groupInfo) {
		hdrTitle = "Bảng tin cộng đồng"
	}
	if remindersOnly {
		hdrTitle = "Danh sách nhắc hẹn"
	}
	rp.drawHeader(x, y, w, hdrTitle, true, func() {
		if row.Left {
			return
		}
		bx, by := x+w-40, y+(headerH-28)/2
		hid := rp.nextHoverID()
		if rp.hoverID == hid {
			rpBox(bx, by, 28, 28, 14, p.hover)
		}
		rpIco("ic_plus", bx+14, by+14, 18, p.iconPrimary)
		rp.addHit(rightHit{
			x: bx, y: by, w: 28, h: 28,
			hoverID: hid, cursor: true, tooltip: "Tạo mới",
			onClick: func(mx, my int) {
				if remindersOnly || row.Direct {
					rp.openCreateReminder(slot)
					return
				}
				popupAt(mx, my,
					menuEntry{"icon-outline-noted", "Tạo ghi chú", func() { rp.openCreateNote(slot) }},
					menuEntry{"outline-poll", "Tạo bình chọn", func() { startCreatePollFrom(slot, pollSourceBoardPlus) }},
					menuEntry{"icon-outline-reminder", "Tạo nhắc hẹn", func() { rp.openCreateReminder(slot) }},
				)
			},
		})
	})
}

func (rp *rightPanelState) openCreateNote(slot int) {
	editBoardTopic(slot, boardTopic{Kind: topicKindNote, Start: -1}, func() {
		rp.reloadScreen(rpBoard)
	})
}

func (rp *rightPanelState) openCreateReminder(slot int) {
	editBoardTopic(slot, boardTopic{
		Kind:  topicKindReminder,
		Start: reminderQuickTime("in30Minutes", time.Now(), time.Local).UnixMilli(),
	}, func() {
		rp.reloadScreen(rp.current())
	})
}

func (rp *rightPanelState) drawBoardEmptyState(x, y, w, clipY, clipH, slot int, row inbox.Row, remindersOnly bool) int {
	p := theme
	mid := x + w/2
	iconName := "icon-outline-noted"
	copyTextStr := "Chia sẻ ghi chú, tin ghim và bình chọn với nhóm tại đây"
	ctaLabel := "Tạo ghi chú"
	var onCTA func(int, int)
	switch {
	case remindersOnly:
		iconName = "icon-outline-reminder"
		copyTextStr = "Chưa có nhắc hẹn nào trong cuộc trò chuyện này"
		ctaLabel = "Tạo nhắc hẹn"
		onCTA = func(int, int) { rp.openCreateReminder(slot) }
	case rp.board.tab == boardTabPins:
		iconName = "outline-pin"
		copyTextStr = "Chưa có tin nhắn nào được ghim trong nhóm"
		ctaLabel = ""
	case rp.board.tab == boardTabPolls:
		iconName = "outline-poll"
		copyTextStr = "Tạo bình chọn để lấy ý kiến nhanh từ thành viên nhóm"
		ctaLabel = "Tạo bình chọn"
		onCTA = func(int, int) { startCreatePollFrom(slot, pollSourceBoard) }
	default:
		onCTA = func(int, int) { rp.openCreateNote(slot) }
	}
	cy := y + 48
	rpCircle(mid-28, cy-28, 56, p.infoBg)
	rpIco(iconName, mid, cy, 26, p.accent)
	lines := wrapLines(copyTextStr, w-56, pcFontBody, 0, 3)
	ly := cy + 44
	for i, ln := range lines {
		rpCenter(mid, ly+i*20, pcFontBody, ln, p.sub, 0)
	}
	ly += len(lines)*20 + 16
	if ctaLabel != "" && !row.Left && onCTA != nil {
		bw := min(w-64, width(ctaLabel, pcFontBody, 1)+36)
		bx := mid - bw/2
		hid := rp.nextHoverID()
		bg := p.btnTonal
		if rp.hoverID == hid {
			bg = p.btnTonalHover
		}
		rpBox(bx, ly, bw, pcBtnMdH, 4, bg)
		rpCenter(mid, ly+pcBtnMdH/2, pcFontBody, ctaLabel, p.btnTonalFG, 1)
		rp.addClippedHit(clipY, clipH, rightHit{
			x: bx, y: ly, w: bw, h: pcBtnMdH,
			hoverID: hid, cursor: true,
			onClick: onCTA,
		})
		ly += pcBtnMdH + 16
	}
	return ly
}

func (rp *rightPanelState) drawBoardCard(x, y, w, clipY, clipH, slot int, row inbox.Row, t boardTopic) int {
	p := theme
	cx, cw := x+12, w-24
	badgeIcon := "icon-outline-noted"
	badgeColor := p.accents.orange.text
	badgeBg := p.accents.orange.bgSubtle
	badgeLabel := "Ghi chú"
	switch t.Kind {
	case topicKindMessage, topicKindLink:
		badgeIcon = "outline-pin"
		badgeColor = p.accent
		badgeBg = p.infoBg
		badgeLabel = "Tin ghim"
	case topicKindPoll:
		badgeIcon = "outline-poll"
		badgeColor = p.accents.green.text
		badgeBg = p.accents.green.bgSubtle
		badgeLabel = "Bình chọn"
	}

	titleLines := wrapLines(t.Title, cw-24, pcFontBody, 1, 2)
	if len(titleLines) == 0 {
		titleLines = []string{badgeLabel}
	}
	// Check if we have poll options to render inline progress bars
	var matchedPoll *model.Poll
	if t.Kind == topicKindPoll {
		for idx := range personal().Polls[row.ID] {
			pl := &personal().Polls[row.ID][idx]
			if strconv.FormatInt(pl.PollID, 10) == t.ID.String() || pl.Question == t.Title {
				matchedPoll = pl
				break
			}
		}
	}
	pollExtraH := 0
	if matchedPoll != nil && len(matchedPoll.Options) > 0 {
		pollExtraH = min(3, len(matchedPoll.Options))*26 + 8
	}

	cardH := 56 + len(titleLines)*20 + pollExtraH
	hid := rp.nextHoverID()
	bg := p.bg
	if rp.hoverID == hid {
		bg = p.hover
	}
	rpBox(cx, y, cw, cardH, 4, bg)
	rpStrokeBoxAlpha(cx, y, cw, cardH, 4, p.borderAlpha.rgb, p.borderAlpha.a)

	// Top row: colored type badge + sender/date + "..." menu
	rpCircle(cx+12, y+10, 22, badgeBg)
	rpIco(badgeIcon, cx+23, y+21, 13, badgeColor)
	meta := badgeLabel
	if t.Sender != "" {
		meta = t.Sender
	}
	if t.CreateTime > 0 {
		meta += " · " + rpFormatShortDate(t.CreateTime)
	}
	rpStr(cx+40, y+21, pcFontFootnote, trim(meta, cw-82, pcFontFootnote, 0), p.sub, 0)

	// Register card hit FIRST so top-right "..." button wins in reverse hit-test order.
	rp.addClippedHit(clipY, clipH, rightHit{
		x: cx, y: y, w: cw, h: cardH,
		hoverID: hid, cursor: true,
		onClick: func(int, int) {
				if t.Kind == topicKindMessage && t.hasMessageTarget() {
					t.jumpToOriginal(slot, row.ID)
				return
			}
			if t.Kind == topicKindPoll {
				if matchedPoll != nil {
					openPoll(slot, *matchedPoll)
					return
				}
				if n, err := t.ID.Int64(); err == nil && n > 0 {
					openPoll(slot, model.Poll{PollID: n, Question: t.Title})
					return
				}
			}
			topicDetails(slot, t, rp.board.tab == boardTabPins, func() { rp.reloadScreen(rp.current()) })
		},
		onRightClick: func(px, py int) { rp.openBoardTopicMenu(slot, row, t, px, py) },
	})

	mx, my := cx+cw-32, y+8
	mhid := rp.nextHoverID()
	if rp.hoverID == mhid {
		rpBox(mx, my, 24, 24, 12, p.tile)
	}
	rpIco("icon-solid-more", mx+12, my+12, 14, p.iconPrimary)
	rp.addClippedHit(clipY, clipH, rightHit{
		x: mx, y: my, w: 24, h: 24,
		hoverID: mhid, cursor: true,
		onClick: func(px, py int) { rp.openBoardTopicMenu(slot, row, t, px, py) },
	})

	ty := y + 44
	for i, ln := range titleLines {
		rpStr(cx+12, ty+i*20, pcFontBody, ln, p.fg, 1)
	}
	ty += len(titleLines)*20 + 2

	if matchedPoll != nil && len(matchedPoll.Options) > 0 {
		totalVotes := 0
		for _, opt := range matchedPoll.Options {
			if opt.Votes > 0 {
				totalVotes += opt.Votes
			}
		}
		showOpts := min(3, len(matchedPoll.Options))
		for oi := 0; oi < showOpts; oi++ {
			opt := matchedPoll.Options[oi]
			oy := ty + oi*26
			barW := cw - 24
			rpBox(cx+12, oy, barW, 20, 4, p.subtle)
			if totalVotes > 0 && opt.Votes > 0 {
				fw := max(6, barW*opt.Votes/totalVotes)
				rpBox(cx+12, oy, fw, 20, 4, p.btnTonal)
			}
			rpStr(cx+18, oy+10, pcFontFootnote, trim(opt.Content, barW-42, pcFontFootnote, 0), p.fg, 0)
			rpEnd(cx+cw-18, oy+10, pcFontFootnote, strconv.Itoa(max(0, opt.Votes)), p.sub, 1)
		}
	}
	return y + cardH + 8
}

func (rp *rightPanelState) drawReminderCard(x, y, w, clipY, clipH, slot int, row inbox.Row, t boardTopic) int {
	p := theme
	cx, cw := x+12, w-24
	occ := nextReminderOccurrence(t, time.Now(), time.Local)
	if occ.IsZero() && t.Start > 0 {
		occ = time.UnixMilli(t.Start)
	}
	if occ.IsZero() {
		occ = time.Now()
	}

	hasRSVP := !row.Direct && !row.Left && validID(t.ID)
	cardH := 104
	if hasRSVP {
		cardH = 132
	}
	hid := rp.nextHoverID()
	bg := p.bg
	if rp.hoverID == hid {
		bg = p.hover
	}
	rpBox(cx, y, cw, cardH, 4, bg)
	rpStrokeBoxAlpha(cx, y, cw, cardH, 4, p.borderAlpha.rgb, p.borderAlpha.a)

	// 70x83 calendar date tile on the left (.group-reminder-item)
	tx, ty, tw, th := cx+10, y+10, 70, 83
	rpBox(tx, ty, tw, th, 6, p.bg)
	rpStrokeBoxAlpha(tx, ty, tw, th, 6, p.borderAlpha.rgb, p.borderAlpha.a)
	rpBox(tx, ty, tw, 22, 6, p.accent)
	rpFill(tx, ty+14, tw, 8, p.accent)
	rpCenter(tx+tw/2, ty+11, pcFontBadge, fmt.Sprintf("Tháng %d", int(occ.Month())), white, 1)
	rpCenter(tx+tw/2, ty+46, pcFont24, fmt.Sprintf("%02d", occ.Day()), p.fg, 1)
	wkLabels := [7]string{"CN", "Thứ 2", "Thứ 3", "Thứ 4", "Thứ 5", "Thứ 6", "Thứ 7"}
	rpCenter(tx+tw/2, ty+71, pcFontBadge, wkLabels[int(occ.Weekday())], p.sub, 0)

	// Right side details
	rx := tx + tw + 12
	rw := cw - (rx - cx) - 30
	titleLines := wrapLines(t.Title, rw, pcFontBody, 1, 2)
	if len(titleLines) == 0 {
		titleLines = []string{"Nhắc hẹn"}
	}
	for i, ln := range titleLines {
		rpStr(rx, y+20+i*18, pcFontBody, ln, p.fg, 1)
	}
	timeText := occ.Format("15:04")
	if rep := repeatLabel(t.Repeat, t.RepeatRule); rep != "" {
		timeText += " · " + rep
	}
	rpStr(rx, y+60, pcFontFootnote, trim(timeText, rw+18, pcFontFootnote, 0), p.sub, 0)
	if !row.Direct {
		rsvpTxt := fmt.Sprintf("%d tham gia · %d từ chối", t.AcceptCount, t.RejectCount)
		rpStr(rx, y+78, pcFontFootnote, trim(rsvpTxt, rw+18, pcFontFootnote, 0), p.sub, 0)
	}

	// Register card hit FIRST so top-right "..." and inline RSVP buttons win in reverse hit-test order.
	rp.addClippedHit(clipY, clipH, rightHit{
		x: cx, y: y, w: cw, h: cardH,
		hoverID: hid, cursor: true,
		onClick: func(int, int) {
			topicDetails(slot, t, false, func() { rp.reloadScreen(rp.current()) })
		},
		onRightClick: func(px, py int) { rp.openBoardTopicMenu(slot, row, t, px, py) },
	})

	// Top-right "..." button
	mx, my := cx+cw-30, y+8
	mhid := rp.nextHoverID()
	if rp.hoverID == mhid {
		rpBox(mx, my, 24, 24, 12, p.tile)
	}
	rpIco("icon-solid-more", mx+12, my+12, 14, p.iconPrimary)
	rp.addClippedHit(clipY, clipH, rightHit{
		x: mx, y: my, w: 24, h: 24,
		hoverID: mhid, cursor: true,
		onClick: func(px, py int) { rp.openBoardTopicMenu(slot, row, t, px, py) },
	})

	// Inline Tham gia / Từ chối RSVP buttons
	if hasRSVP {
		btnY := y + 98
		btnW := (cw - 28) / 2
		drawRSVP := func(bx int, label string, resp int) {
			bhid := rp.nextHoverID()
			active := t.MyResp == resp
			bbg := p.tile
			ink := p.fg
			if active {
				bbg = p.btnTonal
				ink = p.btnTonalFG
			} else if rp.hoverID == bhid {
				bbg = p.tileHover
			}
			rpBox(bx, btnY, btnW, 26, 4, bbg)
			rpCenter(bx+btnW/2, btnY+13, pcFontFootnote, label, ink, 1)
			topic := t
			rp.addClippedHit(clipY, clipH, rightHit{
				x: bx, y: btnY, w: btnW, h: 26,
				hoverID: bhid, cursor: true,
				onClick: func(int, int) {
					if online == nil || online.c == nil {
						return
					}
					rp.runAsyncAction("rsvp", rp.current(), func(ctx context.Context, c *zalo.Client) (string, func(), error) {
						if _, err := c.Board.UpdateEventResponse(ctx, row.ID, topic.ID.String(), resp); err != nil {
							return "", nil, err
						}
						updated := applyReminderResponse(topic, resp)
						return "Đã phản hồi: " + label, func() {
							boardUpsertCachedTopic(row.ID, updated, false)
							syncReminderCardPayload(row.ID, updated, false)
						}, nil
					})
				},
			})
		}
		drawRSVP(cx+10, "Tham gia", eventRespAccept)
		drawRSVP(cx+18+btnW, "Từ chối", eventRespReject)
	}
	return y + cardH + 8
}

func (rp *rightPanelState) openBoardTopicMenu(slot int, row inbox.Row, t boardTopic, mx, my int) {
	var b menuBuilder
	if t.hasMessageTarget() {
		b.add("Jumpmsg_24_Line", "Xem tin nhắn gốc", func() { t.jumpToOriginal(slot, row.ID) })
	}
	b.add("icon-outline-copy", "Copy nội dung", func() { copyText(t.Title); notice("Đã sao chép") })
	if online != nil && online.c != nil && validID(t.ID) && !row.Left {
		if rp.board.tab == boardTabPins && !row.Direct {
			b.sep()
			b.addDanger("outline-pin", "Bỏ ghim", func() {
				confirm("Bỏ ghim", "Bỏ ghim mục này khỏi đầu hội thoại?", func() {
					rp.runAsyncAction("unpin", rpBoard, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
						return "Đã bỏ ghim", nil, unpinGroupTopicWithRetry(ctx, c, row.ID, t)
					})
				})
			})
		}
	}
	popupStyled(mx, my, b.items)
}

// --- View 4: rpGroupSetting (← Quản lý nhóm) + Nested Admin Sub-Views ---

func (rp *rightPanelState) toggleSettingInstant(slot int, row inbox.Row, key string, mutate func(*model.GroupSetting)) {
	expected := rp.admin.setting
	next := expected
	mutate(&next)

	// Confirm ONLY when turning JoinAppr OFF with pending requests (real Zalo PC rule).
	if key == "joinAppr" && expected.JoinAppr != 0 && next.JoinAppr == 0 && rp.admin.pendingCnt > 0 {
		confirm("Tắt tính năng phê duyệt", fmt.Sprintf("Toàn bộ %d yêu cầu tham gia hiện tại sẽ bị xóa. Bạn có muốn tiếp tục?", rp.admin.pendingCnt), func() {
			rp.commitSettingInstant(slot, row, key, expected, next)
		})
		return
	}
	rp.commitSettingInstant(slot, row, key, expected, next)
}

func (rp *rightPanelState) commitSettingInstant(slot int, row inbox.Row, key string, expected, next model.GroupSetting) {
	// Optimistic update (NO confirm() modal per checkbox click!)
	rp.admin.setting = next
	if rp.admin.group != nil {
		rp.admin.group.Setting = next
	}
	if local != nil {
		b, _ := json.Marshal(next)
		local.savePref("settings/"+row.ID.String(), string(b))
		return
	}
	if online == nil || online.c == nil {
		return
	}
	gid := row.ID
	rp.runAsyncAction(key, 0, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
		updated, err := updateGroupSettingChecked(ctx, c, gid, expected, next)
		if err != nil {
			// Roll back optimistic state on error
			return "", func() {
				rp.admin.setting = expected
				if rp.admin.group != nil {
					rp.admin.group.Setting = expected
				}
			}, err
		}
		return "", func() {
			if updated != nil {
				rp.admin.group = updated
				publishPanelGroupPolicy(gid, updated)
				rp.groupInfo = updated
				rp.admin.setting = updated.Setting
			}
		}, nil
	})
}

func (rp *rightPanelState) drawGroupSetting(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	rp.ensureScreenLoaded(rpGroupSetting)
	bodyY := y + headerH
	bodyH := max(0, h-headerH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll
	rpClipPush(x+1, bodyY, w-1, bodyH)

	if rp.admin.loading && !rp.admin.loaded {
		rpCenter(x+w/2, curY+56, pcFontBody, "Đang tải quản lý nhóm…", p.sub, 0)
		curY += 100
	} else {
		editable := rp.admin.isAdmin && !row.Left
		// P4C-12: Non-admin disabled lock banner
		if !editable {
			bh := 40
			rpFill(x+1, curY, w-1, bh, p.subtle)
			rpIco("Lock_24_Line", x+26, curY+bh/2, 16, p.sub)
			rpStr(x+44, curY+bh/2, pcFontSmall, "Tính năng chỉ dành cho quản trị viên", p.sub, 0)
			curY += bh + 4
		}

		// Block 1: 5 Inline 18x18 Checkboxes (instant toggle via updateGroupSettingChecked, NO confirm modal!)
		curY += 10
		rpStr(x+rpPadX, curY+10, pcFontBody, "Cho phép các thành viên trong nhóm:", p.fg, 1)
		curY += 26

		permChecks := []struct {
			key     string
			label   string
			checked bool
			mutate  func(*model.GroupSetting)
		}{
			{"blockName", "Thay đổi tên & ảnh đại diện của nhóm", rp.admin.setting.BlockName == 0, func(s *model.GroupSetting) { s.BlockName = boolInt(s.BlockName == 0) }},
			{"setTopicOnly", "Ghim tin nhắn, ghi chú, bình chọn lên đầu hội thoại", rp.admin.setting.SetTopicOnly == 0, func(s *model.GroupSetting) { s.SetTopicOnly = boolInt(s.SetTopicOnly == 0) }},
			{"lockCreatePost", "Tạo mới ghi chú, nhắc hẹn", rp.admin.setting.LockCreatePost == 0, func(s *model.GroupSetting) { s.LockCreatePost = boolInt(s.LockCreatePost == 0) }},
			{"lockCreatePoll", "Tạo mới bình chọn", rp.admin.setting.LockCreatePoll == 0, func(s *model.GroupSetting) { s.LockCreatePoll = boolInt(s.LockCreatePoll == 0) }},
			{"lockSendMsg", "Gửi tin nhắn", rp.admin.setting.LockSendMsg == 0, func(s *model.GroupSetting) { s.LockSendMsg = boolInt(s.LockSendMsg == 0) }},
		}
		for _, chk := range permChecks {
			if chk.key == "lockSendMsg" && !adminChatRestrictionEnabled() {
				continue
			}
			c := chk
			lines := wrapLines(c.label, w-2*rpPadX-30, pcFontBody, 0, 2)
			rh := max(38, len(lines)*20+14)
			hid := rp.nextHoverID()
			if editable && rp.hoverID == hid {
				rpFill(x+1, curY, w-1, rh, p.hover)
			}
			rp.drawCheckbox(x+rpPadX, curY+(rh-rpCheckSz)/2, c.checked, !editable)
			ink := p.fg
			if !editable {
				ink = p.fgDisabled
			}
			baseTY := curY + (rh-len(lines)*20)/2 + 10
			for li, ln := range lines {
				rpStr(x+rpPadX+28, baseTY+li*20, pcFontBody, ln, ink, 0)
			}
			if editable {
				rp.addClippedHit(bodyY, bodyH, rightHit{
					x: x + 1, y: curY, w: w - 1, h: rh,
					hoverID: hid, cursor: true,
					onClick: func(int, int) { rp.toggleSettingInstant(slot, row, c.key, c.mutate) },
				})
			}
			curY += rh
		}

		// Block 2: Pill Switches (35x20 drawInfoToggle) + ? tooltips
		rpFill(x+1, curY+4, w-1, pcInfoSecSepH, p.subtle)
		curY += pcInfoSecSepH + 4

		// 6. Ẩn danh sách thành viên (community only)
		lockMemDisabled := !editable || (!rp.admin.isCommunity && online != nil)
		curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Ẩn danh sách thành viên",
			rp.admin.setting.LockViewMember != 0, lockMemDisabled,
			"Khi bật, thành viên thường không xem được danh sách thành viên khác (chỉ áp dụng cho cộng đồng).",
			func(int, int) {
				rp.toggleSettingInstant(slot, row, "lockViewMember", func(s *model.GroupSetting) { s.LockViewMember = boolInt(s.LockViewMember == 0) })
			})

		// 7. Chế độ phê duyệt thành viên mới + inline approval queue link
		curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Chế độ phê duyệt thành viên mới",
			rp.admin.setting.JoinAppr != 0, !editable,
			"Thành viên mới phải được trưởng/phó nhóm duyệt trước khi vào nhóm.",
			func(int, int) {
				rp.toggleSettingInstant(slot, row, "joinAppr", func(s *model.GroupSetting) { s.JoinAppr = boolInt(s.JoinAppr == 0) })
			})
		if rp.admin.setting.JoinAppr != 0 && editable {
			ah := 34
			ahid := rp.nextHoverID()
			if rp.hoverID == ahid {
				rpFill(x+1, curY, w-1, ah, p.hover)
			}
			rpStr(x+rpPadX, curY+ah/2, pcFontSmall, fmt.Sprintf("Xem danh sách chờ duyệt (%d)", rp.admin.pendingCnt), p.accent, 1)
			rpIco("Chevron_Right_24_Line", x+w-24, curY+ah/2, 14, p.accent)
			rp.addClippedHit(bodyY, bodyH, rightHit{
				x: x + 1, y: curY, w: w - 1, h: ah,
				hoverID: ahid, cursor: true,
				onClick: func(int, int) { rp.push(rpApprovalQueue) },
			})
			curY += ah
		}

		// 8. Đánh dấu tin nhắn từ trưởng/phó nhóm
		curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Đánh dấu tin nhắn từ trưởng/phó nhóm",
			rp.admin.setting.SignAdminMsg != 0, !editable,
			"Tin nhắn từ trưởng/phó nhóm sẽ hiển thị biểu tượng chìa khóa.",
			func(int, int) {
				rp.toggleSettingInstant(slot, row, "signAdminMsg", func(s *model.GroupSetting) { s.SignAdminMsg = boolInt(s.SignAdminMsg == 0) })
			})

		// 9. Cho phép thành viên mới đọc tin nhắn gần nhất
		histDisabled := !editable || rp.admin.isE2EE
		curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Thành viên mới đọc tin nhắn gần nhất",
			rp.admin.setting.EnableMsgHistory != 0, histDisabled,
			"Cho phép thành viên mới xem lại tin nhắn trước khi tham gia (không hỗ trợ nhóm E2EE).",
			func(int, int) {
				rp.toggleSettingInstant(slot, row, "enableMsgHistory", func(s *model.GroupSetting) { s.EnableMsgHistory = boolInt(s.EnableMsgHistory == 0) })
			})

		// 10. Cho phép dùng link tham gia nhóm + inline 40px .invitation-link box
		linkActive, _ := linkIsActive(rp.admin.linkDetail, time.Now().UnixMilli())
		curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Cho phép dùng link tham gia nhóm",
			linkActive, !editable,
			"Bật để mời thành viên tham gia nhóm qua đường dẫn.",
			func(int, int) {
				if online == nil || online.c == nil {
					return
				}
				enable := !linkActive
				gid := row.ID
				rp.runAsyncAction("linkToggle", rpGroupSetting, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
					ld, err := toggleGroupLink(ctx, c, gid, enable)
					if err != nil {
						return "", nil, err
					}
					return "Đã cập nhật link tham gia nhóm", func() {
						rp.admin.linkDetail = ld
						rp.linkDetail = ld
					}, nil
				})
			})
		if linkActive && rp.admin.linkDetail != nil && rp.admin.linkDetail.Link != "" {
			bx, by, bw, bh := x+rpPadX, curY+2, w-2*rpPadX, 40
			rpBox(bx, by, bw, bh, 6, p.infoBg)
			linkStr := rp.admin.linkDetail.Link
			rpStr(bx+10, by+bh/2, pcFontSmall, trim(linkStr, bw-108, pcFontSmall, 0), p.accent, 0)

			drawLinkIcon := func(ix int, iconName, tip string, onTap func(mx, my int)) {
				ihid := rp.nextHoverID()
				if rp.hoverID == ihid {
					rpBox(ix, by+6, 28, 28, 14, p.btnTonal)
				}
				rpIco(iconName, ix+14, by+20, 15, p.accent)
				rp.addClippedHit(bodyY, bodyH, rightHit{
					x: ix, y: by + 6, w: 28, h: 28,
					hoverID: ihid, cursor: true, tooltip: tip,
					onClick: onTap,
				})
			}
			drawLinkIcon(bx+bw-94, "icon-outline-copy", "Sao chép link", func(int, int) {
				copyText(linkStr)
				notice("Đã sao chép link tham gia nhóm")
			})
			drawLinkIcon(bx+bw-64, "icon-outline-share", "Chia sẻ link", func(mx, my int) {
				openGroupLinkShare(row, linkStr, nil)
			})
			if editable {
				drawLinkIcon(bx+bw-34, "icon-outline-sync", "Tạo link mới", func(int, int) {
					confirm("Đổi link tham gia nhóm", "Link hiện tại sẽ không còn hiệu lực. Bạn muốn tạo link mới?", func() {
						gid := row.ID
						rp.runAsyncAction("linkReset", rpGroupSetting, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
							ld, err := resetGroupLinkChecked(ctx, c, gid)
							if err != nil {
								return "", nil, err
							}
							return "Đã tạo link tham gia nhóm mới", func() {
								rp.admin.linkDetail = ld
								rp.linkDetail = ld
							}, nil
						})
					})
				})
			}
			curY = by + bh + 8
		}

		// Collapsible "Nâng cao" block preserving ALL remaining flags (addMemberOnly, bannFeature, dirtyMedia, banDuration, blockSharing)
		curY = rp.drawSectionHeader(x, curY, w, bodyY, bodyH, "adminAdvanced", "Nâng cao")
		if !isInfoSectionCollapsed("adminAdvanced") {
			curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Chỉ trưởng/phó nhóm được thêm thành viên",
				rp.admin.setting.AddMemberOnly != 0, !editable, "",
				func(int, int) {
					rp.toggleSettingInstant(slot, row, "addMemberOnly", func(s *model.GroupSetting) { s.AddMemberOnly = boolInt(s.AddMemberOnly == 0) })
				})
			curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Hạn chế tính năng nhóm",
				rp.admin.setting.BannFeature != 0, !editable, "",
				func(int, int) {
					rp.toggleSettingInstant(slot, row, "bannFeature", func(s *model.GroupSetting) { s.BannFeature = boolInt(s.BannFeature == 0) })
				})
			curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Lọc nội dung media nhạy cảm",
				rp.admin.setting.DirtyMedia != 0, !editable, "",
				func(int, int) {
					rp.toggleSettingInstant(slot, row, "dirtyMedia", func(s *model.GroupSetting) { s.DirtyMedia = boolInt(s.DirtyMedia == 0) })
				})
			// Duration selector row
			durH := 44
			dhid := rp.nextHoverID()
			if editable && rp.hoverID == dhid {
				rpFill(x+1, curY, w-1, durH, p.hover)
			}
			dInk := p.fg
			if !editable {
				dInk = p.fgDisabled
			}
			rpStr(x+rpPadX, curY+durH/2, pcFontBody, "Thời hạn lọc media", dInk, 0)
			rpEnd(x+w-rpPadX, curY+durH/2, pcFontSmall, formatBanDuration(rp.admin.setting.BanDuration), p.accent, 1)
			if editable {
				rp.addClippedHit(bodyY, bodyH, rightHit{
					x: x + 1, y: curY, w: w - 1, h: durH,
					hoverID: dhid, cursor: true,
					onClick: func(mx, my int) {
						var items []menuEntry
						for _, opt := range banDurationChoices {
							choice := opt
							items = append(items, menuEntry{"outline-clock", choice.label, func() {
								rp.toggleSettingInstant(slot, row, "banDuration", func(s *model.GroupSetting) { s.BanDuration = choice.seconds })
							}})
						}
						popupAt(mx, my, items...)
					},
				})
			}
			curY += durH

			bsDisabled := !editable || rp.admin.isCommunity
			curY = rp.drawToggleActionRow(x, curY, w, bodyY, bodyH, "", "Chặn chia sẻ tin nhắn",
				rp.admin.blockShare, bsDisabled,
				"Ngăn thành viên chuyển tiếp/lưu tin nhắn trong nhóm (không hỗ trợ cộng đồng).",
				func(int, int) {
					nextVal := !rp.admin.blockShare
					rp.admin.blockShare = nextVal
					if local != nil {
						setBlockSharingPolicy(row.ID, nextVal)
						return
					}
					gid := row.ID
					rp.runAsyncAction("blockShare", 0, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
						if err := updateGroupBlockShareChecked(ctx, c, gid, nextVal); err != nil {
							return "", func() { rp.admin.blockShare = !nextVal }, err
						}
						return "Đã cập nhật Chặn chia sẻ", func() { setBlockSharingPolicy(gid, nextVal) }, nil
					})
				})
		}

		// Block 3: Admin Navigation Rows (Chặn khỏi nhóm & Owner Trưởng & phó nhóm)
		rpFill(x+1, curY, w-1, pcInfoSecSepH, p.subtle)
		curY += pcInfoSecSepH
		curY = rp.drawNavSubRow(x, curY, w, bodyY, bodyH, "icon-outline-block", "Chặn khỏi nhóm", func(int, int) {
			rp.push(rpBlockedMembers)
		})
		if rp.admin.isOwner {
			curY = rp.drawNavSubRow(x, curY, w, bodyY, bodyH, "Key_24_Filled", "Trưởng & phó nhóm", func(int, int) {
				rp.push(rpOwnerAdmin)
			})
		}

		// Block 4: Owner Disband Footer (danger-tonal full-width button)
		if rp.admin.isOwner && !row.Left {
			rpFill(x+1, curY, w-1, pcInfoSecSepH, p.subtle)
			curY += pcInfoSecSepH + 14
			bx, bw, bh := x+rpPadX, w-2*rpPadX, pcBtnMdH
			hid := rp.nextHoverID()
			bg := p.btnDangerTonal
			if rp.hoverID == hid {
				bg = p.btnDangerTonalHover
			}
			disbandLabel := "Giải tán nhóm"
			if rp.admin.isCommunity {
				disbandLabel = "Giải tán cộng đồng"
			}
			rpBox(bx, curY, bw, bh, 4, bg)
			rpCenter(bx+bw/2, curY+bh/2, pcFontBody, disbandLabel, p.btnDangerTonalFG, 1)
			rp.addClippedHit(bodyY, bodyH, rightHit{
				x: bx, y: curY, w: bw, h: bh,
				hoverID: hid, cursor: true,
				onClick: func(int, int) {
					name := row.Name
					if rp.admin.group != nil && rp.admin.group.Name != "" {
						name = rp.admin.group.Name
					} else if slot >= 0 && slot < len(people) && people[slot].name != "" {
						name = people[slot].name
					}
					disbandGroup(slot, row.ID, name)
				},
			})
			curY += bh + 18
		}
	}

	curY += 12
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)
	adminHdrTitle := "Quản lý nhóm"
	if rp.admin.isCommunity {
		adminHdrTitle = "Quản lý cộng đồng"
	}
	rp.drawHeader(x, y, w, adminHdrTitle, true, nil)
}

func (rp *rightPanelState) drawNavSubRow(x, y, w, clipY, clipH int, iconName, label string, onClick func(mx, my int)) int {
	p := theme
	hid := rp.nextHoverID()
	if rp.hoverID == hid {
		rpFill(x+1, y, w-1, itemH, p.hover)
	}
	cy := y + itemH/2
	rpIco(iconName, x+27, cy, 19, p.iconPrimary)
	rpStr(x+54, cy, pcFontBody, label, p.fg, 0)
	rpIco("Chevron_Right_24_Line", x+w-24, cy, 16, p.sub)
	rp.addClippedHit(clipY, clipH, rightHit{
		x: x + 1, y: y, w: w - 1, h: itemH,
		hoverID: hid, cursor: true,
		onClick: onClick,
	})
	return y + itemH
}

// --- View 5: rpApprovalQueue (← Duyệt thành viên) ---

func (rp *rightPanelState) drawApprovalQueue(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	rp.ensureScreenLoaded(rpApprovalQueue)
	bodyY := y + headerH
	bodyH := max(0, h-headerH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll
	rpClipPush(x+1, bodyY, w-1, bodyH)

	if rp.admin.pendingLoading && !rp.admin.pendingLoaded {
		rpCenter(x+w/2, curY+56, pcFontBody, "Đang tải danh sách chờ duyệt…", p.sub, 0)
		curY += 100
	} else if rp.admin.pendingErr != "" {
		rpCenter(x+w/2, curY+56, pcFontBody, rp.admin.pendingErr, p.err, 0)
		curY += 100
	} else if len(rp.admin.pendingItems) == 0 {
		rpCenter(x+w/2, curY+56, pcFontBody, "Không có yêu cầu chờ duyệt", p.sub, 0)
		curY += 100
	} else {
		// Full-width "Duyệt tất cả" CTA
		bx, by, bw, bh := x+rpPadX, curY+14, w-2*rpPadX, pcBtnMdH
		hid := rp.nextHoverID()
		bg := p.btnTonal
		if rp.hoverID == hid {
			bg = p.btnTonalHover
		}
		rpBox(bx, by, bw, bh, 4, bg)
		rpCenter(bx+bw/2, by+bh/2, pcFontBody, fmt.Sprintf("Duyệt tất cả (%d)", len(rp.admin.pendingItems)), p.btnTonalFG, 1)
		rp.addClippedHit(bodyY, bodyH, rightHit{
			x: bx, y: by, w: bw, h: bh,
			hoverID: hid, cursor: true,
			onClick: func(int, int) {
				ids := make([]model.ID, 0, len(rp.admin.pendingItems))
				for _, m := range rp.admin.pendingItems {
					ids = append(ids, m.id)
				}
				gid := row.ID
				rp.runAsyncAction("approveAll", rpApprovalQueue, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
					if _, err := adminInfo(ctx, c, gid, false); err != nil {
						return "", nil, err
					}
					return "Đã duyệt tất cả thành viên", nil, c.Group.ReviewPendingMembers(ctx, gid, ids, true)
				})
			},
		})
		curY = by + bh + 12

		for _, item := range rp.admin.pendingItems {
			m := item
			rh := 76
			rhid := rp.nextHoverID()
			if rp.hoverID == rhid {
				rpFill(x+1, curY, w-1, rh, p.hover)
			}
			rpDrawMemberAvatar(m.slot, m.id.String(), m.name, m.avatar, x+rpPadX, curY+10, avaM)
			tx := x + rpPadX + avaM + 12
			rpStr(tx, curY+18, pcFontBody, trim(m.name, w-rpPadX-tx+x, pcFontBody, 1), p.fg, 1)
			if m.role != "" {
				rpStr(tx, curY+36, pcFontFootnote, trim(m.role, w-rpPadX-tx+x, pcFontFootnote, 0), p.sub, 0)
			}
			// Inline Từ chối & Duyệt buttons
			btnY := curY + 46
			btnW := (w - rpPadX - (tx - x) - 8) / 2
			rejHid := rp.nextHoverID()
			rbg := p.tile
			if rp.hoverID == rejHid {
				rbg = p.tileHover
			}
			rpBox(tx, btnY, btnW, 24, 4, rbg)
			rpCenter(tx+btnW/2, btnY+12, pcFontFootnote, "Từ chối", p.fg, 1)
			gid := row.ID
			rp.addClippedHit(bodyY, bodyH, rightHit{
				x: tx, y: btnY, w: btnW, h: 24,
				hoverID: rejHid, cursor: true,
				onClick: func(int, int) {
					rp.runAsyncAction("reject:"+m.id.String(), rpApprovalQueue, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
						if _, err := adminInfo(ctx, c, gid, false); err != nil {
							return "", nil, err
						}
						return "Đã từ chối " + m.name, nil, c.Group.ReviewPendingMembers(ctx, gid, []model.ID{m.id}, false)
					})
				},
			})

			appX := tx + btnW + 8
			appHid := rp.nextHoverID()
			abg := p.btnTonal
			if rp.hoverID == appHid {
				abg = p.btnTonalHover
			}
			rpBox(appX, btnY, btnW, 24, 4, abg)
			rpCenter(appX+btnW/2, btnY+12, pcFontFootnote, "Duyệt", p.btnTonalFG, 1)
			rp.addClippedHit(bodyY, bodyH, rightHit{
				x: appX, y: btnY, w: btnW, h: 24,
				hoverID: appHid, cursor: true,
				onClick: func(int, int) {
					rp.runAsyncAction("approve:"+m.id.String(), rpApprovalQueue, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
						if _, err := adminInfo(ctx, c, gid, false); err != nil {
							return "", nil, err
						}
						return "Đã duyệt " + m.name, nil, c.Group.ReviewPendingMembers(ctx, gid, []model.ID{m.id}, true)
					})
				},
			})

			curY += rh
		}
	}

	curY += 12
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)
	rp.drawHeader(x, y, w, "Duyệt thành viên", true, nil)
}

// --- View 6: rpBlockedMembers (← Chặn khỏi nhóm) ---

func (rp *rightPanelState) drawBlockedMembers(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	rp.ensureScreenLoaded(rpBlockedMembers)
	bodyY := y + headerH
	bodyH := max(0, h-headerH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll
	rpClipPush(x+1, bodyY, w-1, bodyH)

	// Top red-tonal "Thêm vào danh sách chặn" button
	bx, by, bw, bh := x+rpPadX, curY+14, w-2*rpPadX, pcBtnMdH
	hid := rp.nextHoverID()
	bg := p.btnDangerTonal
	if rp.hoverID == hid {
		bg = p.btnDangerTonalHover
	}
	rpBox(bx, by, bw, bh, 4, bg)
	rpCenter(bx+bw/2, by+bh/2, pcFontBody, "Thêm vào danh sách chặn", p.btnDangerTonalFG, 1)
	rp.addClippedHit(bodyY, bodyH, rightHit{
		x: bx, y: by, w: bw, h: bh,
		hoverID: hid, cursor: true,
		onClick: func(int, int) {
			openBlockCandidates(slot, func() { rp.reloadScreen(rpBlockedMembers) })
		},
	})
	curY = by + bh + 12

	if rp.admin.blockedLoading && !rp.admin.blockedLoaded {
		rpCenter(x+w/2, curY+48, pcFontBody, "Đang tải danh sách chặn…", p.sub, 0)
		curY += 96
	} else if rp.admin.blockedErr != "" {
		rpCenter(x+w/2, curY+48, pcFontBody, rp.admin.blockedErr, p.err, 0)
		curY += 96
	} else if len(rp.admin.blockedItems) == 0 {
		rpCenter(x+w/2, curY+48, pcFontBody, "Không có thành viên bị chặn", p.sub, 0)
		curY += 96
	} else {
		for _, item := range rp.admin.blockedItems {
			m := item
			rhid := rp.nextHoverID()
			if rp.hoverID == rhid {
				rpFill(x+1, curY, w-1, rpMemberRowH, p.hover)
			}
			rpDrawMemberAvatar(m.slot, m.id.String(), m.name, m.avatar, x+rpPadX, curY+(rpMemberRowH-avaM)/2, avaM)
			tx := x + rpPadX + avaM + 12
			rpStr(tx, curY+rpMemberRowH/2, pcFontBody, trim(m.name, w-(tx-x)-84, pcFontBody, 1), p.fg, 1)

			ubW, ubH := 68, 28
			ubX, ubY := x+w-rpPadX-ubW, curY+(rpMemberRowH-ubH)/2
			ubHid := rp.nextHoverID()
			ubBg := p.tile
			if rp.hoverID == ubHid {
				ubBg = p.tileHover
			}
			rpBox(ubX, ubY, ubW, ubH, 4, ubBg)
			rpCenter(ubX+ubW/2, ubY+ubH/2, pcFontFootnote, "Bỏ chặn", p.fg, 1)
			gid := row.ID
			rp.addClippedHit(bodyY, bodyH, rightHit{
				x: ubX, y: ubY, w: ubW, h: ubH,
				hoverID: ubHid, cursor: true,
				onClick: func(int, int) {
					rp.runAsyncAction("unblock:"+m.id.String(), rpBlockedMembers, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
						if _, err := adminInfo(ctx, c, gid, false); err != nil {
							return "", nil, err
						}
						return "Đã bỏ chặn " + m.name, nil, c.Group.RemoveBlockedMembers(ctx, gid, []model.ID{m.id})
					})
				},
			})
			curY += rpMemberRowH
		}
	}

	curY += 12
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)
	rp.drawHeader(x, y, w, "Chặn khỏi nhóm", true, nil)
}

// --- View 7: rpOwnerAdmin (← Trưởng & phó nhóm) ---

func (rp *rightPanelState) drawOwnerAdmin(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	rp.ensureScreenLoaded(rpOwnerAdmin)
	bodyY := y + headerH
	bodyH := max(0, h-headerH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll + 8
	rpClipPush(x+1, bodyY, w-1, bodyH)

	var selfID model.ID
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	var leaders, deputies, regulars []personChoice
	for _, m := range rp.members.all {
		switch m.role {
		case "Trưởng nhóm":
			leaders = append(leaders, m)
		case "Phó nhóm":
			deputies = append(deputies, m)
		default:
			if validID(m.id) && m.id != selfID && !isZaloBotMember(rp.groupInfo, m.id) {
				regulars = append(regulars, m)
			}
		}
	}

	drawAdminRow := func(m personChoice, removable bool) {
		rhid := rp.nextHoverID()
		if rp.hoverID == rhid {
			rpFill(x+1, curY, w-1, rpMemberRowH, p.hover)
		}
		ax, ay := x+rpPadX, curY+(rpMemberRowH-avaM)/2
		rpDrawMemberAvatar(m.slot, m.id.String(), m.name, m.avatar, ax, ay, avaM)
		rpDrawAdminKeyBadge(m.role, ax, ay, avaM)
		tx := ax + avaM + 12
		rightReserve := rpPadX
		if removable {
			rightReserve = 72
		}
		rpStr(tx, curY+22, pcFontBody, trim(m.name, w-(tx-x)-rightReserve, pcFontBody, 1), p.fg, 1)
		rpStr(tx, curY+42, pcFontFootnote, m.role, p.sub, 0)
		if removable {
			rmW, rmH := 52, 26
			rmX, rmY := x+w-rpPadX-rmW, curY+(rpMemberRowH-rmH)/2
			rmHid := rp.nextHoverID()
			rmBg := p.btnDangerTonal
			if rp.hoverID == rmHid {
				rmBg = p.btnDangerTonalHover
			}
			rpBox(rmX, rmY, rmW, rmH, 4, rmBg)
			rpCenter(rmX+rmW/2, rmY+rmH/2, pcFontFootnote, "Xóa", p.btnDangerTonalFG, 1)
			member := m
			gid := row.ID
			rp.addClippedHit(bodyY, bodyH, rightHit{
				x: rmX, y: rmY, w: rmW, h: rmH,
				hoverID: rmHid, cursor: true,
				onClick: func(int, int) {
					confirm("Xóa phó nhóm", "Gỡ quyền phó nhóm của "+member.name+"?", func() {
						rp.runAsyncAction("rmDep:"+member.id.String(), rpOwnerAdmin, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
							return "Đã gỡ quyền phó nhóm", nil, removeDeputyChecked(ctx, c, gid, member.id)
						})
					})
				},
			})
		}
		curY += rpMemberRowH
	}

	for _, m := range leaders {
		drawAdminRow(m, false)
	}
	for _, m := range deputies {
		drawAdminRow(m, rp.admin.isOwner && m.id != selfID)
	}

	if rp.admin.isOwner && !row.Left {
		curY += 8
		curY = rp.drawFullWidthNeutralBtn(x, curY, w, bodyY, bodyH, "Thêm phó nhóm", func(int, int) {
			if len(regulars) == 0 {
				notice("Không có thành viên để bổ nhiệm phó nhóm")
				return
			}
			name := row.Name
			gid := row.ID
			chooseMany("Thêm phó nhóm", regulars, nil, func() { rp.reloadScreen(rpOwnerAdmin) }, func(chosen []personChoice) {
				dismissSheet()
				rp.runAsyncAction("addDep", rpOwnerAdmin, func(ctx context.Context, c *zalo.Client) (string, func(), error) {
					_, err := executeGroupBatch(ctx, c, gid, name, batchAddDeputy, chosen)
					return "Đã cập nhật phó nhóm", nil, err
				})
			})
		})
		curY = rp.drawFullWidthNeutralBtn(x, curY-4, w, bodyY, bodyH, "Chuyển quyền trưởng nhóm", func(int, int) {
			transferLeaderSheet(slot, rp.groupInfo, rp.members.all, func() { rp.reloadScreen(rpOwnerAdmin) })
		})
	}

	curY += 12
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)
	rp.drawHeader(x, y, w, "Trưởng & phó nhóm", true, nil)
}

// Hidden membership must not reveal the group count or show an invite
// action for a peer who already shares a hidden group.
func (rp *rightPanelState) mutualAction(row inbox.Row) (string, bool) {
	if !rp.mutualKnown || !rowShowsPeerGroups(row) {
		return "", false
	}
	count := rp.mutualCnt
	if rp.mutualSource != nil {
		count = 0
		for _, g := range rp.mutualSource {
			if visiblePeerGroup(g.GroupID) {
				count++
			}
		}
	}
	if count > 0 {
		return fmt.Sprintf("%d nhóm chung", count), false
	}
	if row.Friend && len(rp.mutualSource) == 0 {
		return "Thêm vào nhóm", true
	}
	return "", false
}

// --- View 8: rpMutualGroups (← Nhóm chung) ---

func (rp *rightPanelState) drawMutualGroups(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	rp.ensureScreenLoaded(rpMutualGroups)
	bodyY := y + headerH
	bodyH := max(0, h-headerH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll + 12
	rpClipPush(x+1, bodyY, w-1, bodyH)

	curY = rp.drawSearchPill(x, curY, w, bodyY, bodyH, "Tìm kiếm nhóm chung") + 8

	needle := searchFold(strings.TrimSpace(rp.search.query))
	var shown []mutualGroupItem
	for _, g := range rp.mutual.items {
		if local == nil && !visiblePeerGroup(g.GroupID) {
			continue
		}
		if needle == "" || strings.Contains(searchFold(g.Name), needle) {
			shown = append(shown, g)
		}
	}

	if rp.mutual.loading && !rp.mutual.loaded {
		rpCenter(x+w/2, curY+48, pcFontBody, "Đang tải nhóm chung…", p.sub, 0)
		curY += 96
	} else if rp.mutual.err != "" {
		rpCenter(x+w/2, curY+48, pcFontBody, rp.mutual.err, p.err, 0)
		curY += 96
	} else if len(shown) == 0 {
		msg := "Chưa có nhóm chung"
		if needle != "" {
			msg = "Không tìm thấy nhóm chung"
		}
		rpCenter(x+w/2, curY+44, pcFontBody, msg, p.sub, 0)
		curY += 76
		if needle == "" && row.Friend && len(rp.mutual.items) == 0 && rowShowsPeerGroups(row) {
			curY = rp.drawFullWidthNeutralBtn(x, curY, w, bodyY, bodyH, "Thêm vào nhóm", func(int, int) {
				openSocial("multiInvite", slot)
			})
		}
	} else {
		for _, item := range shown {
			g := item
			rhid := rp.nextHoverID()
			if rp.hoverID == rhid {
				rpFill(x+1, curY, w-1, rpMemberRowH, p.hover)
			}
			ax, ay := x+rpPadX, curY+(rpMemberRowH-avaM)/2
			rpDrawMemberAvatar(g.Slot, g.GroupID.String(), g.Name, g.Avatar, ax, ay, avaM)
			tx := ax + avaM + 12
			rpStr(tx, curY+22, pcFontBody, trim(g.Name, w-(tx-x)-34, pcFontBody, 1), p.fg, 1)
			sub := "Nhóm"
			if g.MemberCount > 0 {
				sub = fmt.Sprintf("%d thành viên", g.MemberCount)
			}
			rpStr(tx, curY+42, pcFontFootnote, sub, p.sub, 0)
			rpIco("Chevron_Right_24_Line", x+w-24, curY+rpMemberRowH/2, 16, p.sub)
			rp.addClippedHit(bodyY, bodyH, rightHit{
				x: x + 1, y: curY, w: w - 1, h: rpMemberRowH,
				hoverID: rhid, cursor: true,
				onClick: func(int, int) {
					if local != nil && g.Slot >= 0 {
						focusConversation(g.Slot)
						return
					}
					openRelatedGroup(g.GroupID, g.Name, g.MemberCount, g.Avatar)
				},
			})
			curY += rpMemberRowH
		}
	}

	curY += 12
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)
	rp.drawHeader(x, y, w, "Nhóm chung", true, nil)
}

// --- View 9: rpProductDetail (← Chi tiết sản phẩm) ---

func (rp *rightPanelState) drawProductDetail(x, y, w, h, slot int, row inbox.Row) {
	p := theme
	bodyY := y + headerH
	bodyH := max(0, h-headerH)
	rp.viewH = bodyH

	scroll := rp.scrollOffset()
	curY := bodyY - scroll + 12
	rpClipPush(x+1, bodyY, w-1, bodyH)

	det := rp.productDetail
	if det == nil {
		rpCenter(x+w/2, curY+56, pcFontBody, "Chưa chọn sản phẩm", p.sub, 0)
		curY += 100
	} else {
		// Product photo preview
		imgW := w - 2*rpPadX
		imgH := min(220, imgW)
		rpBox(x+rpPadX, curY, imgW, imgH, 8, p.subtle)
		if len(det.req.Photos) > 0 && mediaURL(det.req.Photos[0]) {
			if t := previewTexture(det.req.Photos[0]); t != nil {
				rpDrawPreview(t, x+rpPadX, curY, imgW, imgH)
			} else {
				rpIco("chatbar-photo", x+w/2, curY+imgH/2, 28, p.sub)
			}
		} else {
			rpIco("chatbar-photo", x+w/2, curY+imgH/2, 28, p.sub)
		}
		curY += imgH + 14

		nameLines := wrapLines(det.req.ProductName, imgW, pcFont16, 1, 3)
		for i, ln := range nameLines {
			rpStr(x+rpPadX, curY+10+i*22, pcFont16, ln, p.fg, 1)
		}
		curY += max(1, len(nameLines))*22 + 8

		priceStr := formatProductPrice(det.req.Price, det.req.CurrencyUnit)
		rpStr(x+rpPadX, curY+10, pcFont18, priceStr, p.accent, 1)
		curY += 28

		if strings.TrimSpace(det.req.Description) != "" {
			descLines := wrapLines(det.req.Description, imgW, pcFontBody, 0, 12)
			for i, ln := range descLines {
				rpStr(x+rpPadX, curY+10+i*20, pcFontBody, ln, p.sub, 0)
			}
			curY += len(descLines)*20 + 14
		}

		shareLink := productShareLink(det.req.ProductID, det.path)
		if shareLink != "" {
			curY = rp.drawFullWidthNeutralBtn(x, curY, w, bodyY, bodyH, "Sao chép liên kết", func(int, int) {
				copyText(shareLink)
				notice("Đã sao chép liên kết sản phẩm")
			})
			curY = rp.drawFullWidthNeutralBtn(x, curY-4, w, bodyY, bodyH, "Chia sẻ sản phẩm", func(mx, my int) {
				shareProductFrom(row.ID, det.req, det.path, nil)
			})
		}
	}

	curY += 12
	rp.contentH = curY - (bodyY - scroll)
	rpClipPop()
	rp.drawPanelScrollbar(x, bodyY, w, bodyH)
	rp.drawHeader(x, y, w, "Chi tiết sản phẩm", true, nil)
}
