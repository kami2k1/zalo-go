package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
	photocodec "zalo-go/internal/photo"
)

const (
	maxViewerBytes = 16 << 20

	// Original Zalo PC MediaViewer v2 (3/Az, e0gR, d/Mq) chrome tokens.
	viewerHeaderH     = 32       // v2 .media-viewer__header (E.m=32)
	viewerFooterH     = 56       // v2 .media-viewer__footer (E.i=56)
	viewerSliderW     = 120      // v2 .media-viewer__body__right (120px)
	viewerThumbSide   = 88       // v2 E.j=88 (88x88px)
	viewerThumbGap    = 8        // vertical gap between non-album thumbs
	viewerAlbumGap    = 4        // tighter gap within same album group
	viewerDateHdrH    = 32       // sticky .sliderTime date header height
	viewerArrowSz     = 36       // circular prev/next navigation button
	viewerMinWinRail  = 600      // upstream min PTV width for rail visibility
	viewerMinZoom     = 100      // upstream minZoom = 1 (100% fit)
	viewerMaxZoomBase = 500      // MediaViewer v2 default maximum, 5x
	viewerHeaderBg    = 0x333333 // --title-ptv
	viewerCanvasBg    = 0x141414 // v2 --layer-background-ptv: #141414 opaque
	viewerSliderBg    = 0x212121 // --layer-background-ptv-thumbslider
	viewerFooterBg    = 0x333333 // v2 --layer-background-ptv-controlbar: #333
	viewerDividerCol  = 0x262626
	viewerGroupSepCol = 0x5c5c5c // --NG40 hairline divider between footer groups
	viewerHoverBg     = 0x454545
	viewerSubTextCol  = 0xd6dce0
	viewerDisabledCol = 0x73777c
	viewerCloseDanger = 0xc31818 // --R60 red close hover

	viewerRailThumbLimit         = 24
	viewerVideoControlsHideAfter = 3 * time.Second
)

// Testable hooks for PTV OCR, background rail thumbnails, lazy pagination, and video opening.
var (
	viewerThumbFetchFn  func(ctx context.Context, link string) *image.NRGBA
	viewerLoadMoreFn    func(oldest inbox.Message) bool
	viewerCopyPixelsFn  func(im *image.NRGBA) error
	viewerNowFn         = time.Now
	viewerSavedPaths    = map[string]string{}
	viewerVideoLauncher func(v *photoViewer, m inbox.Message, link string)
)

type viewerFetchResult struct {
	photoResult
	source  string
	err     error
	status  int
	expired bool
	tooBig  bool
	hd      bool
}

type viewerThumbResult struct {
	key string
	im  *image.NRGBA
}

type viewerDownloadResult struct {
	key  string
	path string
	err  error
}

type photoEntry struct {
	message         inbox.Message
	kind            model.MsgType
	albumVideoExtra string
	thumb           string
	stdURL          string
	hdURL           string
	originalURL     string
	caption         string
	albumID         string
	albumIndex      int
	albumTotal      int
	itemIndex       int
	itemID          model.ID
	orientation     uint8
}

func (e photoEntry) primaryKey() string {
	if e.thumb != "" {
		return e.thumb
	}
	if e.stdURL != "" {
		return e.stdURL
	}
	if e.hdURL != "" {
		return e.hdURL
	}
	return e.originalURL
}

// The slider selects a message, not a signed thumbnail URL. Inline albums
// add a slot and, where supplied, each child's own message ID.
func (e photoEntry) sameSelection(other photoEntry) bool {
	a, b := e.message, other.message
	if e.itemIndex != other.itemIndex || a.GlobalMsgID() != b.GlobalMsgID() ||
		e.itemID != "" && other.itemID != "" && e.itemID != other.itemID ||
		a.ThreadID != "" && b.ThreadID != "" && !sameViewerThread(a.ThreadID, b.ThreadID) ||
		a.ClientID != "" && b.ClientID != "" && a.ClientID != b.ClientID ||
		a.UID != "" && b.UID != "" && a.UID != b.UID && !(a.Self && b.Self && (a.UID == "0" || b.UID == "0")) ||
		e.kind != "" && other.kind != "" && e.kind != other.kind ||
		e.albumID != "" && other.albumID != "" && e.albumID != other.albumID {
		return false
	}
	if id := a.GlobalMsgID(); id == "" || id == "0" {
		// Profile and draft previews can have no message identity.
		return e.primaryKey() != "" && e.primaryKey() == other.primaryKey() &&
			e.stdURL == other.stdURL && e.hdURL == other.hdURL && e.originalURL == other.originalURL
	}
	if e.primaryKey() == other.primaryKey() {
		return true
	}
	if e.itemIndex < 0 {
		return sameViewerPhotoRecord(a, b)
	}
	return a.ThreadID != "" && b.ThreadID != "" && e.albumTotal == other.albumTotal &&
		(a.At == 0 || b.At == 0 || a.At == b.At)
}

func (e photoEntry) isVideo() bool {
	if e.kind != "" {
		return e.kind == model.MsgTypeVideo
	}
	return e.albumVideoExtra != "" || e.message.Kind() == model.MsgTypeVideo
}

// Keep the album ID and thread on the viewer, but give the player the
// selected video's kind, dimensions and duration instead of the album's.
func (e photoEntry) mediaMessage() inbox.Message {
	m := e.message
	if e.albumVideoExtra != "" {
		m.Extra, m.Thumb = e.albumVideoExtra, e.thumb
	}
	return m
}

func (e photoEntry) hasDistinctHD() bool {
	if e.isVideo() {
		return false
	}
	return mediaURL(e.hdURL) && mediaURL(e.stdURL) && photoCompatibilityURL(e.hdURL) != photoCompatibilityURL(e.stdURL)
}

// Some video records repeat the stream in the poster field. Use the same
// check in the timeline, gallery tiles, side panel and full-screen viewer.
func videoPosterURL(poster, stream, hd string) string {
	if !mediaURL(poster) || poster == stream || poster == hd {
		return ""
	}
	path, _, _ := strings.Cut(poster, "?")
	path, _, _ = strings.Cut(path, "#")
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".webm", ".mov", ".m4v", ".mkv", ".avi", ".m3u8":
		return ""
	}
	return poster
}

func (e photoEntry) fetchURL(hd bool) string {
	if e.isVideo() {
		return videoPosterURL(e.thumb, e.stdURL, e.hdURL)
	}
	if hd && mediaURL(e.hdURL) {
		return e.hdURL
	}
	if mediaURL(e.stdURL) {
		return e.stdURL
	}
	if mediaURL(e.hdURL) {
		return e.hdURL
	}
	if mediaURL(e.originalURL) {
		return e.originalURL
	}
	if mediaURL(e.thumb) {
		return e.thumb
	}
	return ""
}

func (e photoEntry) downloadURL(hd bool) string {
	if e.isVideo() {
		if mediaURL(e.stdURL) {
			return e.stdURL
		}
		if mediaURL(e.hdURL) {
			return e.hdURL
		}
		return ""
	}
	if hd && mediaURL(e.hdURL) {
		return e.hdURL
	}
	if mediaURL(e.stdURL) {
		return e.stdURL
	}
	if mediaURL(e.hdURL) {
		return e.hdURL
	}
	if mediaURL(e.originalURL) {
		return e.originalURL
	}
	if (e.kind == model.MsgTypeGIF || e.kind == model.MsgTypeSticker) && mediaURL(e.thumb) {
		return e.thumb
	}
	return ""
}

func (v *photoViewer) downloadEntryURL(e photoEntry) string {
	// The HD switch describes only the current image. A neighboring
	// slide may share its thumbnail while having different full sources.
	if v == nil || !v.entry.sameSelection(e) {
		return e.downloadURL(true)
	}
	if !e.isVideo() && v.hdLoaded == v.hdMode && e.originalURL != "" && e.originalURL == v.loadedSource {
		return v.loadedSource
	}
	return e.downloadURL(v.hdMode)
}

type viewerAction struct {
	id       string
	icon     string
	label    string
	tooltip  string
	group    int
	on       bool
	disabled bool
	rect     image.Rectangle
}

type viewerRailItem struct {
	isHeader  bool
	dateLabel string
	idx       int
	entry     photoEntry
	y, h      int
	sameAlbum bool
}

type photoViewer struct {
	link                   string
	sample                 int
	message                inbox.Message
	entry                  photoEntry
	full                   *tex
	texRenderer            uintptr // SDL_Renderer owning full + railThumbs
	lastPixels             *image.NRGBA
	ownedPixels            *photoPixelOwner
	zoom, rotation, dx, dy int
	anchorX, anchorY       int
	dragging               bool
	hdMode                 bool
	hdLoaded               bool
	loadedSource           string
	hideSlider             bool
	cancel                 context.CancelFunc
	pending                <-chan viewerFetchResult
	waitPreview            string
	loadStarted            time.Time
	processing             viewerProcessing
	railPage               []inbox.Message
	railStore              *inbox.Store
	railStoreSlot          int
	railStoreRevision      uint64
	railEntries            []photoEntry
	railEntryIndex         int
	railExpires            int64
	railChildStore         *inbox.Store
	railChildRevision      uint64
	railHasChildren        bool
	nearby                 *photoNeighbors
	ocr                    *photoOCR
	ocrCache               *photoOCRCache
	dlCancel               context.CancelFunc
	dlPending              <-chan viewerDownloadResult
	dlChoosing             bool
	dlStatus               string
	lastSavedPath          string
	animation              *gifPlayer
	failed                 bool
	expired                bool
	networkFailure         bool
	retryOnReconnect       bool
	errorMsg               string

	// v2 layout, hover, caption, reactions
	lastMediaRect     image.Rectangle
	captionExpanded   bool
	captionScroll     int
	captionMaxScroll  int
	captionBoxRect    image.Rectangle
	captionToggleRect image.Rectangle
	reactPopupOpen    bool
	reactBtnRect      image.Rectangle
	reactPopupRect    image.Rectangle
	reactEmojiHits    []timelineReactEmojiHit
	hoverKind         string // "", "close", "hd", "footer", "right", "prev", "next", "rail", "caption", "video"
	hoverID           string
	hoverRailIdx      int
	mouseX, mouseY    int
	lastTooltipText   string
	lastTooltipRect   image.Rectangle

	// Right thumbnail rail scroll, background prefetch & lazy pagination
	railScroll       int
	railMaxScroll    int
	railAutoFollow   bool
	railLastOldestID string
	panelSource      *panelPhotoSource
	railThumbs       map[string]*tex
	railThumbOrder   []string
	railThumbPending map[string]bool
	railThumbFailed  map[string]bool
	railThumbCtx     context.Context
	railThumbCancel  context.CancelFunc
	railThumbCh      chan viewerThumbResult

	// Integrated zvideo-player state inside PTV
	videoPlayer         *clipPlayer
	videoScrubbing      bool
	videoVolHover       bool
	videoVolDragging    bool
	videoFullscreen     bool
	videoCaptionsOn     bool
	videoControlsAt     time.Time
	videoControlsHidden bool
	videoBarRect        image.Rectangle
	videoScrubRect      image.Rectangle
	videoPlayBtnRect    image.Rectangle
	videoVolBtnRect     image.Rectangle
	videoVolPopRect     image.Rectangle
	videoCaptionBtnRect image.Rectangle
	videoFullBtnRect    image.Rectangle
}

var viewer *photoViewer

func photoOpen() bool { return gallery >= 0 || expandedPhoto != "" }

func photoViewerDetached() bool {
	return activePaintSub != nil && activePaintSub.kind == subWinPhoto
}

func clearPhotoViewerState() {
	if viewer != nil {
		if ptvSubWin != nil && !ptvSubWin.closing {
			withRenderTarget(ptvSubWin, func() {
				viewer.cleanupResources()
			})
		} else {
			viewer.cleanupResources()
		}
	}
	viewer = nil
	gallery = -1
	expandedPhoto = ""
	if len(menuItems) > 0 && menuKindTag == "ptv" {
		closeMenu()
	}
}

func closePhoto() {
	sub := ptvSubWin
	var openerID uint32
	if sub != nil && !sub.closing {
		openerID = sub.openerWinID
		recordPTVBoundsFromSub(sub)
		withRenderTarget(sub, func() {
			withPTVSubSheet(func() {
				if sheet != nil {
					dismissSheet()
				}
				if len(menuItems) > 0 {
					closeMenu()
				}
				modalTitle = ""
				modalText = ""
				modalAction = nil
				modalOffset = 0
			})
			if viewer != nil {
				viewer.cleanupResources()
			}
		})
		ptvOverlay = ptvOverlayState{}
	} else if viewer != nil {
		viewer.cleanupResources()
	}
	viewer = nil
	gallery = -1
	expandedPhoto = ""
	if len(menuItems) > 0 && menuKindTag == "ptv" {
		closeMenu()
	}
	if sub != nil {
		destroySubWindow(sub)
		if openerID != 0 {
			raiseWindowByID(openerID)
		}
	}
}

func (v *photoViewer) cleanupResources() {
	if v == nil {
		return
	}
	if pendingPhotoCopy != nil && pendingPhotoCopy.view == v {
		cancelPhotoCopy()
	}
	v.processing = viewerProcessing{}
	if v.nearby != nil {
		v.nearby.cancel()
		v.nearby = nil
	}
	v.stopOCR()
	v.ocrCache = nil
	v.dlChoosing = false
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	if v.dlCancel != nil {
		v.dlCancel()
		v.dlCancel = nil
	}
	if v.railThumbCancel != nil {
		v.railThumbCancel()
		v.railThumbCancel = nil
	}
	if v.videoPlayer != nil {
		v.videoPlayer.close()
		if v.videoPlayer.video != nil {
			v.videoPlayer.video.destroy()
		}
		v.videoPlayer = nil
	}
	if v.full != nil && (renderer != 0 || v.texRenderer != 0) {
		api.DestroyTexture(v.full.id)
		v.full = nil
	}
	if len(v.railThumbs) > 0 {
		for _, t := range v.railThumbs {
			if t != nil && (renderer != 0 || v.texRenderer != 0) {
				api.DestroyTexture(t.id)
			}
		}
		clear(v.railThumbs)
	}
	v.texRenderer = 0
	v.railThumbOrder = nil
	v.railThumbPending = nil
	v.railThumbFailed = nil
	v.releaseViewerPixels()
}

func viewerCaption(m inbox.Message, c inbox.Card) string {
	for _, s := range []string{c.Caption, c.Description, c.Title} {
		s = strings.TrimSpace(s)
		if s != "" && s != "[Hình ảnh]" && s != "[GIF]" && s != "[Sticker]" && s != "[Video]" {
			return s
		}
	}
	return ""
}

func extractStandardPhotoURL(m inbox.Message, hdURL string) string {
	x := m.Details()
	if len(x.Payload) == 0 {
		return ""
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(decodeObject(x.Payload), &obj) != nil {
		return ""
	}
	for _, key := range []string{"normalUrl", "href", "url"} {
		v := bytes.TrimSpace(obj[key])
		if len(v) == 0 || v[0] != '"' {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil && mediaURL(s) && s != hdURL {
			return s
		}
	}
	return ""
}

func buildPhotoEntry(m inbox.Message, itemIndex int) (photoEntry, bool) {
	if m.DeletedForMe || m.Recalled || m.Expire(viewerNowFn().UnixMilli()) {
		return photoEntry{}, false
	}
	return buildPhotoEntryFromCard(m, m.Card(), itemIndex)
}

// Decode the album once. Parsing the complete payload again for each
// child makes opening a large gallery quadratic on the SDL thread.
func buildPhotoEntryFromCard(m inbox.Message, c inbox.Card, itemIndex int) (photoEntry, bool) {
	if c.Type == inbox.MsgTypePhotoGroup && len(c.Items) > 0 {
		if itemIndex < 0 {
			// Opening the group as a whole starts at the first usable
			// child. A click on a specific tile must never jump to a sibling.
			for i := range c.Items {
				if e, ok := buildPhotoEntryFromCard(m, c, i); ok {
					return e, true
				}
			}
			return photoEntry{}, false
		}
		if itemIndex >= len(c.Items) {
			return photoEntry{}, false
		}
		sub := c.Items[itemIndex]
		if !albumItemAvailable(sub, viewerNowFn().UnixMilli()) {
			return photoEntry{}, false
		}
		m.Expires = albumItemExpiry(m.Expires, sub.AlbumItemExpires)
		e := photoEntry{
			message:     m,
			kind:        sub.Type,
			thumb:       sub.Thumbnail,
			stdURL:      sub.URL,
			hdURL:       sub.HDURL,
			originalURL: sub.OriginalURL,
			caption:     viewerCaption(m, sub),
			albumID:     c.AlbumID,
			albumIndex:  itemIndex,
			albumTotal:  len(c.Items),
			itemIndex:   itemIndex,
			itemID:      sub.AlbumItemID,
			orientation: sub.PhotoOrientation,
		}
		if e.caption == "" {
			e.caption = viewerCaption(m, c)
		}
		if sub.Type == model.MsgTypeVideo {
			e.albumVideoExtra = syntheticItemMessage(m, sub, itemIndex).Extra
		} else if e.thumb == "" {
			e.thumb = e.stdURL
		}
		if !mediaURL(e.thumb) && !mediaURL(e.stdURL) && !mediaURL(e.hdURL) && !mediaURL(e.originalURL) {
			return photoEntry{}, false
		}
		return e, true
	}
	stdURL := c.URL
	if stdURL == "" && c.Type == model.MsgTypeVideo {
		stdURL = m.Details().URL
	}
	if c.HDURL != "" && c.Type != model.MsgTypeVideo && (stdURL == "" || stdURL == c.HDURL) {
		if alt := extractStandardPhotoURL(m, c.HDURL); alt != "" {
			stdURL = alt
		}
	}
	e := photoEntry{
		message:     m,
		kind:        c.Type,
		thumb:       c.Thumbnail,
		stdURL:      stdURL,
		hdURL:       c.HDURL,
		originalURL: c.OriginalURL,
		caption:     viewerCaption(m, c),
		albumID:     c.AlbumID,
		albumIndex:  c.AlbumIndex,
		albumTotal:  c.AlbumTotal,
		itemIndex:   -1,
		orientation: c.PhotoOrientation,
	}
	if e.thumb == "" {
		e.thumb = m.Thumb
	}
	if e.stdURL == "" && c.Type == model.MsgTypeGIF && c.AnimURL != "" {
		e.stdURL = c.AnimURL
	}
	if e.primaryKey() == "" {
		return photoEntry{}, false
	}
	return e, true
}

func openPhoto(m inbox.Message) {
	openPhotoAt(m, -1)
}

func openPhotoVideo(m inbox.Message, link string) {
	entry, ok := buildPhotoEntry(m, -1)
	if !ok {
		if !mediaURL(link) {
			return
		}
		entry = photoEntry{
			message:   m,
			thumb:     m.Thumb,
			stdURL:    link,
			caption:   viewerCaption(m, m.Card()),
			itemIndex: -1,
		}
	}
	if link != "" && entry.stdURL == "" {
		entry.stdURL = link
	}
	openPhotoEntry(entry, false, 0, true)
}

func openPhotoAt(m inbox.Message, itemIndex int) {
	entry, ok := buildPhotoEntry(m, itemIndex)
	if !ok {
		return
	}
	openPhotoEntry(entry, false, 0, true)
}

func openPhotoEntry(entry photoEntry, keepSliderState bool, railScroll int, autoFollow bool) {
	openPhotoEntryFrom(entry, keepSliderState, railScroll, autoFollow, nil)
}

func openPhotoEntryFrom(entry photoEntry, keepSliderState bool, railScroll int, autoFollow bool, panelSource *panelPhotoSource) {
	if entry.message.ThreadID == "" && groups != nil {
		entry.message.ThreadID = groups.activeThreadID().String()
	}
	openerID := activeOpenerWindowID()
	var sub *sdlSubWindow
	if multiWindowEnabled() {
		if s, ok := ensurePhotoSubWindow(openerID); ok {
			sub = s
		}
	}
	runOpen := func() {
		prevHide := false
		var previousRail *photoNeighbors
		var previousOCR *photoOCRCache
		var prevThumbs map[string]*tex
		var prevOrder []string
		if keepSliderState && viewer != nil {
			prevHide = viewer.hideSlider
			previousRail = viewer.nearby
			previousOCR = viewer.ocrCache
			// Reuse already-decoded rail thumbnails across slides in the same viewer session.
			if viewer.texRenderer == 0 || viewer.texRenderer == renderer {
				prevThumbs = viewer.railThumbs
				prevOrder = viewer.railThumbOrder
				viewer.railThumbs = nil
				viewer.railThumbOrder = nil
			}
		}
		clearPhotoViewerState()
		expandedPhoto = entry.primaryKey()
		if expandedPhoto == "" {
			for _, t := range prevThumbs {
				if t != nil && renderer != 0 {
					api.DestroyTexture(t.id)
				}
			}
			return
		}
		v := &photoViewer{
			sample:          -1,
			zoom:            viewerMinZoom,
			link:            expandedPhoto,
			message:         entry.message,
			entry:           entry,
			texRenderer:     renderer,
			hdMode:          !entry.isVideo() && mediaURL(entry.hdURL),
			hideSlider:      prevHide,
			hoverRailIdx:    -1,
			railScroll:      railScroll,
			railAutoFollow:  autoFollow,
			panelSource:     panelSource,
			ocrCache:        previousOCR,
			railThumbs:      prevThumbs,
			railThumbOrder:  prevOrder,
			videoControlsAt: viewerNowFn(),
		}
		if v.railThumbs == nil {
			v.railThumbs = map[string]*tex{}
		}
		if saved := viewerDownloadedPath(entry); saved != "" {
			v.lastSavedPath = saved
		}
		viewer = v
		if previousRail != nil {
			v.resumeNeighbors(previousRail)
		}
		v.startFetch()
		if entry.isVideo() {
			v.startVideo()
		}
	}
	if sub != nil {
		withRenderTarget(sub, runOpen)
		if !sub.closing {
			sub.dirty = true
		}
	} else {
		runOpen()
	}
}

func (v *photoViewer) threadID() model.ID {
	if v == nil {
		return ""
	}
	if slot := conversationSlotForMessage(v.message); slot >= 0 {
		return groups.rows[slot].ID
	}
	return model.ID(v.message.ThreadID)
}

func (v *photoViewer) threadTitle() string {
	if v == nil {
		return "Zalo Photo"
	}
	if v.sample >= 0 {
		return "Zalo Photo"
	}
	if slot := conversationSlotForMessage(v.message); slot >= 0 {
		if name := strings.TrimSpace(groups.rows[slot].Name); name != "" {
			return name
		}
	}
	if strings.TrimSpace(v.message.Sender) != "" {
		return v.message.Sender
	}
	return "Zalo Photo"
}

func sameViewerThread(a, b string) bool {
	if a == b {
		return true
	}
	// Desktop snapshots use bare numeric group IDs. Wire events may carry
	// the same group prefixed by g. Keep opaque and direct IDs distinct.
	group := strings.TrimPrefix(a, "g")
	return group == strings.TrimPrefix(b, "g") && validID(model.ID(group))
}

// A detached viewer may still be on the previous chat. Never route its
// reactions, recall, jump or other menu operations to the newly selected row.
func conversationSlotForMessage(m inbox.Message) int {
	if groups == nil {
		return -1
	}
	if selected >= 0 && selected < len(groups.rows) && (m.ThreadID == "" || sameViewerThread(groups.rows[selected].ID.String(), m.ThreadID)) {
		return selected
	}
	if m.ThreadID != "" {
		for i := range groups.rows {
			if sameViewerThread(groups.rows[i].ID.String(), m.ThreadID) {
				return i
			}
		}
	}
	return -1
}

func (v *photoViewer) isBlockSharing() bool {
	if v == nil || v.sample >= 0 {
		return false
	}
	tid, raw := v.threadID(), model.ID(v.message.ThreadID)
	return tid != "" && blockSharingActive(tid) || raw != "" && raw != tid && blockSharingActive(raw)
}

func (v *photoViewer) isVideo() bool {
	return v != nil && v.sample < 0 && v.entry.isVideo()
}

func (v *photoViewer) startVideo() {
	if v == nil || !v.isVideo() {
		return
	}
	m := v.entry.mediaMessage()
	link := v.entry.stdURL
	if link == "" {
		link = m.Details().URL
	}
	if link == "" && mediaURL(v.entry.hdURL) {
		link = v.entry.hdURL
	}
	if viewerVideoLauncher != nil {
		viewerVideoLauncher(v, m, link)
		return
	}
	if !mediaURL(link) {
		return
	}
	exe, err := findFFmpeg()
	if err != nil {
		v.errorMsg = "Cần FFmpeg để phát video"
		return
	}
	var parent context.Context = context.Background()
	if online != nil && online.ctx != nil {
		parent = online.ctx
	}
	p := newClipPlayer(parent, m, nil, nil)
	v.videoPlayer = p
	v.videoControlsAt = viewerNowFn()
	if online != nil && online.wg != nil {
		online.wg.Go(func() { p.start(exe, link, nil) })
	}
}

// Textures are renderer-local. Reuse only full-resolution static pixels
// retained on the main SDL thread, never an album tile or a GIF poster.
func (v *photoViewer) useNativePreview(link string, hd bool) bool {
	if previews == nil || renderer == 0 || v.isVideo() || !mediaURL(link) {
		return false
	}
	src, chosen := v.entry.cachedNativePhoto(link, hd && v.full == nil)
	if chosen != link {
		link, hd = chosen, chosen != v.entry.stdURL
	}
	if src == nil {
		return false
	}
	// cleanupResources clears private viewer memory on close. Sharing that
	// backing array would wipe the chat preview and every child renderer.
	img := *src
	img.Pix = bytes.Clone(img.Pix)
	v.setPixels(&img)
	if v.failed {
		return false
	}
	v.animation = nil
	v.hdLoaded, v.hdMode = hd, hd
	v.loadedSource = link
	return true
}

func (v *photoViewer) startFetch() {
	if v == nil || v.sample >= 0 {
		return
	}
	v.processing = viewerProcessing{}
	v.startPhotoRequest()
}

func (v *photoViewer) startPhotoRequest() {
	if v.failed && !v.expired && v.full == nil {
		v.refreshPhotoSources()
	}
	if v.waitPreview == "" || v.loadStarted.IsZero() {
		v.loadStarted = viewerNowFn()
	}
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.pending = nil
	v.waitPreview = ""
	v.networkFailure, v.retryOnReconnect = false, false
	v.failed = false
	v.expired = false
	v.errorMsg = ""
	// The stage and rail share the preview loader for video posters.
	// Do not start an independent full-size image download as well.
	if v.isVideo() && previews != nil && previews.want != nil {
		return
	}
	link := v.entry.fetchURL(v.hdMode)
	retrying := v.processing.source != ""
	if retrying {
		link = v.processing.source
	}
	if !mediaURL(link) {
		if !v.isVideo() {
			v.fetchFailed(viewerFetchResult{err: errAttachmentHostBlocked})
		}
		return
	}
	wantHD := v.hdMode && mediaURL(v.entry.hdURL) && link == v.entry.hdURL
	if retrying {
		wantHD = v.processing.hd
	}
	standard := v.entry.stdURL
	if v.useNativePreview(link, wantHD) {
		return
	}
	if online == nil || online.wg == nil || online.ctx == nil {
		if !v.isVideo() {
			v.fetchFailed(viewerFetchResult{})
		}
		return
	}
	if previews != nil && previews.pending[link] != 0 && !v.isVideo() {
		// A click during preview decode must not race it with a second GET.
		// Once the worker returns, a reduced tile still needs a full fetch.
		previews.promotePrefetchedImage(link)
		v.waitPreview = link
		return
	}
	if v.full == nil && !v.isVideo() && previews != nil && previews.isExhausted(link) {
		if wantHD && standard != link && v.useNativePreview(standard, false) {
			return
		}
		if (!wantHD || !mediaURL(standard) || previews.isExhausted(standard)) && v.useNativePreview(v.entry.originalURL, true) {
			return
		}
	}
	remaining := viewerLoadTimeout - viewerNowFn().Sub(v.loadStarted)
	ctx, stop := context.WithTimeout(withSavedPhotoMessage(online.ctx, v.threadID(), v.entry.message), remaining)
	ctx = photocodec.WithOrientation(ctx, v.entry.orientation)
	ch := make(chan viewerFetchResult, 1)
	v.cancel, v.pending = stop, ch
	client := http.DefaultClient
	fallback := !retrying && v.full == nil && wantHD && mediaURL(standard) && photoCompatibilityURL(standard) != photoCompatibilityURL(link)
	original := v.entry.originalURL
	tryOriginal := !retrying && v.full == nil && !v.isVideo() && mediaURL(original) &&
		photoCompatibilityURL(original) != photoCompatibilityURL(link) &&
		(!fallback || photoCompatibilityURL(original) != photoCompatibilityURL(standard))
	online.wg.Go(func() {
		defer stop()
		res := fetchViewerPhoto(ctx, client, link, wantHD)
		if res.pixels == nil && fallback && ctx.Err() == nil {
			res = res.withFallback(fetchViewerPhoto(ctx, client, standard, false))
		}
		if res.pixels == nil && tryOriginal && ctx.Err() == nil {
			res = res.withFallback(fetchViewerPhoto(ctx, client, original, true))
		}
		if err := ctx.Err(); err != nil {
			res = viewerFetchResult{hd: wantHD, err: err}
		}
		// One buffered result per attempt, including an expired deadline.
		ch <- res
		close(ch)
		wakeUI()
	})
}

func fetchViewerPhoto(ctx context.Context, client *http.Client, link string, hd bool) viewerFetchResult {
	res := viewerFetchResult{hd: hd, source: link}
	link = photoCompatibilityURL(link)
	if cache := sessionPhotos(ctx); cache != nil {
		if data := cache.load(ctx, link); len(data) > 0 {
			if photo := loadPhotoResultContext(ctx, data); photo.pixels != nil {
				res.photoResult = photo
				return res
			}
		}
	}
	body, status, err := openSafeMediaStream(ctx, client, link, maxViewerBytes)
	res.status = status
	if err != nil {
		res.err = err
		res.expired = status == http.StatusGone
		res.tooBig = errors.Is(err, errAttachmentTooLarge)
		return res
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, maxViewerBytes+1))
	if ctx.Err() != nil {
		res.err = ctx.Err()
		return res
	}
	if err != nil {
		res.err = err
		return res
	}
	if len(raw) == 0 {
		res.err = errors.New("empty image")
		return res
	}
	if len(raw) > maxViewerBytes {
		res.err = errAttachmentTooLarge
		res.tooBig = true
		return res
	}
	pr := loadPhotoResultContext(ctx, raw)
	if pr.pixels == nil {
		res.err = errors.New("unsupported or oversized image")
		res.tooBig = viewerImageExceedsBounds(raw)
		return res
	}
	res.photoResult = pr
	return res
}

func viewerImageExceedsBounds(data []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return false
	}
	return cfg.Width > photocodec.MaxDimension || cfg.Height > photocodec.MaxDimension || int64(cfg.Width)*int64(cfg.Height) > photocodec.MaxPixels
}

func decodeViewerImage(data []byte) *image.NRGBA {
	return decodeViewerImageContext(context.Background(), data)
}

func decodeViewerImageContext(ctx context.Context, data []byte) *image.NRGBA {
	if ctx.Err() != nil || len(data) == 0 || len(data) > maxViewerBytes {
		return nil
	}
	if isAnimatedPhotoWebP(data) {
		return photoWebPPoster(data)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > photocodec.MaxDimension || cfg.Height > photocodec.MaxDimension || int64(cfg.Width)*int64(cfg.Height) > photocodec.MaxPixels {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return photocodec.OrientPixels(ctx, src, photocodec.FileOrientation(ctx, data))
}

func (v *photoViewer) setPixels(im *image.NRGBA) {
	if im == nil {
		v.failed = true
		return
	}
	if renderer == 0 {
		v.failed = true
		return
	}
	w, h := im.Rect.Dx(), im.Rect.Dy()
	if w < 1 || h < 1 || w > photocodec.MaxDimension || h > photocodec.MaxDimension || int64(w)*int64(h) > photocodec.MaxPixels {
		v.failed = true
		return
	}
	id := api.CreateTexture(renderer, rgba32, 0, int32(w), int32(h))
	if id == 0 {
		v.failed = true
		return
	}
	if api.UpdateTexture(id, nil, &im.Pix[0], int32(im.Stride)) < 0 {
		api.DestroyTexture(id)
		v.failed = true
		return
	}
	api.SetTextureBlendMode(id, 1)
	if api.SetTextureScaleMode != nil {
		_ = api.SetTextureScaleMode(id, 1)
	}
	if v.full != nil {
		api.DestroyTexture(v.full.id)
	}
	// A toggle or a different message may upload entirely new pixels
	// under the same thumbnail URL. Invalidate its rounded rail crop too.
	previewUploadID++
	ck := "ptv-full:" + strconv.FormatUint(previewUploadID, 10)
	v.full = &tex{id: id, w: w, h: h, src: rr(0, 0, w, h), srcNRGBA: im, cacheKey: ck}
	v.replaceOCRFrame()
	v.ownViewerPixels(im)
	v.texRenderer = renderer
	v.failed = false
}

func currentPhoto() *photoViewer {
	if viewer != nil && viewer.sample == gallery && viewer.link == expandedPhoto {
		return viewer
	}
	idx, link := gallery, expandedPhoto
	if idx >= 0 {
		openerID := activeOpenerWindowID()
		var sub *sdlSubWindow
		if multiWindowEnabled() {
			if s, ok := ensurePhotoSubWindow(openerID); ok {
				sub = s
			}
		}
		initSample := func() {
			clearPhotoViewerState()
			gallery = idx
			viewer = &photoViewer{sample: idx, zoom: viewerMinZoom, texRenderer: renderer, hoverRailIdx: -1, railAutoFollow: true}
			raw, _ := files.ReadFile("assets/" + pic(idx))
			viewer.setPixels(decodeViewerImage(raw))
		}
		if sub != nil {
			withRenderTarget(sub, initSample)
			if !sub.closing {
				sub.dirty = true
			}
		} else {
			initSample()
		}
	} else {
		clearPhotoViewerState()
		var m inbox.Message
		m.Thumb = link
		itemIdx := 0
		if groups != nil {
			for _, msg := range groups.page {
				if msg.Recalled || msg.Expire(viewerNowFn().UnixMilli()) {
					continue
				}
				c := msg.Card()
				if msg.Thumb == link || c.Thumbnail == link || c.URL == link || c.HDURL == link {
					m = msg
					break
				}
				if c.Type == inbox.MsgTypePhotoGroup {
					for k, sub := range c.Items {
						if sub.Thumbnail == link || sub.URL == link || sub.HDURL == link {
							m = msg
							itemIdx = k
							break
						}
					}
					if m.ID != "" {
						break
					}
				}
			}
		}
		openPhotoAt(m, itemIdx)
	}
	return viewer
}

// The main request owns both the selected source and its automatic fallback.
// An unrelated thumbnail may load while it runs, but drawing the stage or rail
// must never turn a failed download into a new request.
func (v *photoViewer) ownsPhotoLoad(link string) bool {
	if link == "" || (v.pending == nil && v.waitPreview == "" && v.processing.due.IsZero() && !v.failed) {
		return false
	}
	return link == v.entry.fetchURL(v.hdMode) || (v.hdMode && link == v.entry.stdURL) || link == v.entry.originalURL
}

// The rail must not launch a second set of full-size downloads. Reuse an
// available frame first, then ask one loader for just the thumbnail.
func (v *photoViewer) railPreview(e photoEntry) *tex {
	var first, pending string
	sources := [4]string{e.thumb, e.stdURL, e.hdURL, e.originalURL}
	if e.isVideo() {
		sources = [4]string{e.fetchURL(false)}
	} else {
		previews.bindSavedPhotoMessage(e.message, e.previewCard())
		defer previews.clearPhotoBinding()
	}
	if tx, _, _ := previews.cachedPhotoTile(sources[:], viewerThumbSide); tx != nil {
		return tx
	}
	for _, link := range sources {
		if !mediaURL(link) {
			continue
		}
		if v.texRenderer == 0 || v.texRenderer == renderer {
			if tx := v.railThumbs[link]; tx != nil {
				return tx
			}
		}
		if pending == "" && previews != nil && previews.pending[link] != 0 {
			pending = link
		}
		if first == "" && (!previewFailed(link) || previews != nil && previews.photoRetryDue(link)) {
			first = link
		}
	}
	if e.sameSelection(v.entry) {
		if v.full != nil && (v.texRenderer == 0 || v.texRenderer == renderer) {
			return v.full
		}
		if v.failed {
			return nil
		}
	}
	if pending != "" {
		previews.usePreview(pending)
		previews.promotePrefetchedImage(pending)
		return nil
	}
	if first != "" && !v.ownsPhotoLoad(first) {
		v.enqueueRailThumbOriented(first, e.orientation)
	}
	return nil
}

func (v *photoViewer) stagePreview() *tex {
	if previews == nil {
		return nil
	}
	if v.isVideo() {
		poster := v.entry.fetchURL(false)
		if poster == "" {
			return nil
		}
		// A poster already decoded for a tile is enough until the first
		// video frame. Avoid upgrading a cached thumbnail by downloading it again.
		if tx := previews.displayPreview(poster, 0, false); tx != nil || v.pending != nil || v.failed || previewFailed(poster) {
			return tx
		}
		return previewTexture(poster)
	}
	previews.bindSavedPhotoMessage(v.entry.message, v.entry.previewCard())
	defer previews.clearPhotoBinding()
	for _, link := range []string{v.entry.fetchURL(v.hdMode), v.entry.stdURL, v.entry.originalURL, v.link} {
		if !mediaURL(link) {
			continue
		}
		if tx := previews.displayPreview(link, 0, false); tx != nil {
			return tx
		}
	}
	if v.failed || v.ownsPhotoLoad(v.link) || previewFailed(v.link) {
		return nil
	}
	return previewTexture(v.link)
}

func (v *photoViewer) enqueueRailThumb(link string) {
	v.enqueueRailThumbOriented(link, 0)
}

func (v *photoViewer) enqueueRailThumbOriented(link string, orientation uint8) {
	if v == nil || link == "" || !mediaURL(link) {
		return
	}
	if v.railThumbs != nil && v.railThumbs[link] != nil {
		return
	}
	if v.railThumbPending[link] || v.railThumbFailed[link] {
		return
	}
	if previews != nil && previews.want != nil && viewerThumbFetchFn == nil {
		previews.displayPreview(link, albumPreviewSide(viewerThumbSide, viewerThumbSide), true)
		return
	}
	canCustomFetch := viewerThumbFetchFn != nil
	canNetFetch := online != nil && online.wg != nil && online.ctx != nil
	if !canCustomFetch && !canNetFetch {
		return
	}
	if v.railThumbPending == nil {
		v.railThumbPending = map[string]bool{}
	}
	if len(v.railThumbPending) >= 6 {
		return
	}
	if v.railThumbCh == nil {
		v.railThumbCh = make(chan viewerThumbResult, 12)
	}
	if v.railThumbCancel == nil {
		parent := context.Background()
		if online != nil && online.ctx != nil {
			parent = online.ctx
		}
		v.railThumbCtx, v.railThumbCancel = context.WithCancel(parent)
	}
	v.railThumbPending[link] = true
	baseCtx := photocodec.WithOrientation(v.railThumbCtx, orientation)
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ch := v.railThumbCh
	fetch, client := viewerThumbFetchFn, http.DefaultClient
	run := func() {
		ctx, stop := context.WithTimeout(baseCtx, 12*time.Second)
		defer stop()
		var im *image.NRGBA
		if fetch != nil {
			im = fetch(ctx, link)
		} else {
			im = fetchImage(ctx, client, link, true)
		}
		if ctx.Err() != nil {
			im = nil
		}
		select {
		case ch <- viewerThumbResult{key: link, im: im}:
			wakeUI()
		case <-baseCtx.Done():
		default:
		}
	}
	if online != nil && online.wg != nil {
		online.wg.Go(run)
	} else {
		go run()
	}
}

func (v *photoViewer) collectRailThumbs() bool {
	if v == nil || v.railThumbCh == nil {
		return false
	}
	changed := false
	for {
		select {
		case res, ok := <-v.railThumbCh:
			if !ok {
				v.railThumbCh = nil
				clear(v.railThumbPending)
				return changed
			}
			if v.railThumbPending != nil {
				delete(v.railThumbPending, res.key)
			}
			if res.im == nil {
				if v.railThumbFailed == nil {
					v.railThumbFailed = make(map[string]bool)
				}
				v.railThumbFailed[res.key] = true
				continue
			}
			if renderer == 0 {
				continue
			}
			w, h := res.im.Rect.Dx(), res.im.Rect.Dy()
			if w < 1 || h < 1 {
				continue
			}
			id := api.CreateTexture(renderer, rgba32, 0, int32(w), int32(h))
			if id == 0 {
				continue
			}
			if api.UpdateTexture(id, nil, &res.im.Pix[0], int32(res.im.Stride)) < 0 {
				api.DestroyTexture(id)
				continue
			}
			api.SetTextureBlendMode(id, 1)
			if v.railThumbs == nil {
				v.railThumbs = map[string]*tex{}
			}
			if old := v.railThumbs[res.key]; old != nil {
				api.DestroyTexture(old.id)
			} else {
				v.railThumbOrder = append(v.railThumbOrder, res.key)
			}
			previewUploadID++
			v.railThumbs[res.key] = &tex{id: id, w: w, h: h, src: rr(0, 0, w, h), srcNRGBA: res.im, cacheKey: "rail:" + strconv.FormatUint(previewUploadID, 10)}
			v.texRenderer = renderer
			for len(v.railThumbOrder) > viewerRailThumbLimit {
				// Keep protected keys in the queue so a later slide can
				// evict them. Dropping only their FIFO entry leaks textures.
				i := slices.IndexFunc(v.railThumbOrder, func(k string) bool { return k != res.key && k != v.link })
				if i < 0 {
					break
				}
				evictKey := v.railThumbOrder[i]
				v.railThumbOrder = slices.Delete(v.railThumbOrder, i, i+1)
				if old := v.railThumbs[evictKey]; old != nil {
					api.DestroyTexture(old.id)
					delete(v.railThumbs, evictKey)
				}
			}
			changed = true
		default:
			return changed
		}
	}
}

func (v *photoViewer) maybeLoadMore() bool {
	if v == nil || v.panelSource != nil || v.sample >= 0 || groups == nil || len(groups.page) == 0 {
		return false
	}
	if !v.ownsTimeline() {
		return false
	}
	oldest := groups.page[len(groups.page)-1]
	if oldest.ID == "" || oldest.ID == v.railLastOldestID {
		return false
	}
	if viewerLoadMoreFn != nil {
		if viewerLoadMoreFn(oldest) {
			v.railLastOldestID = oldest.ID
			return true
		}
		return false
	}
	if online == nil || groups.noOlder || groups.syncing {
		return false
	}
	v.railLastOldestID = oldest.ID
	online.earlier(oldest)
	return true
}

func (v *photoViewer) videoControlsVisible(now time.Time) bool {
	if v == nil || !v.isVideo() {
		return false
	}
	if v.videoPlayer == nil || v.videoPlayer.paused() || v.videoPlayer.isFinished() || v.videoPlayer.isLoading() {
		return true
	}
	if v.videoScrubbing || v.videoVolHover || v.videoVolDragging || v.hoverKind == "video" {
		return true
	}
	if v.videoControlsAt.IsZero() {
		return true
	}
	return now.Sub(v.videoControlsAt) < viewerVideoControlsHideAfter
}

func photoViewerAnimating() bool {
	if !photoOpen() || viewer == nil {
		return false
	}
	v := viewer
	if v.loadingIndicator(viewerNowFn()) || v.dlPending != nil {
		return true
	}
	if v.animation != nil && !v.animation.paused && !v.animation.ended {
		return true
	}
	if v.videoPlayer != nil {
		if clipPlayerActive(v.videoPlayer) || v.videoPlayer.isLoading() {
			return true
		}
	}
	return false
}

func pollPhoto() bool {
	if ptvSubWin != nil && !ptvSubWin.closing {
		changed := false
		withRenderTarget(ptvSubWin, func() {
			if ptvOverlay.sheet != nil {
				withPTVSubSheet(func() {
					if sheet != nil && sheet.poll() {
						changed = true
					}
				})
			}
			if pollPhotoLocked() {
				changed = true
			}
		})
		if changed {
			if ptvSubWin != nil && !ptvSubWin.closing {
				ptvSubWin.dirty = true
				return false
			}
			return true
		}
		return false
	}
	return pollPhotoLocked()
}

func (r viewerFetchResult) networkError() bool {
	return r.status == 0 && !r.expired && !r.tooBig && r.err != nil &&
		!errors.Is(r.err, context.Canceled) && !errors.Is(r.err, errAttachmentHostBlocked)
}

func (r viewerFetchResult) withFallback(alt viewerFetchResult) viewerFetchResult {
	if alt.pixels != nil || photoFailurePriority(alt.status, alt.networkError()) > photoFailurePriority(r.status, r.networkError()) {
		return alt
	}
	return r
}

func (v *photoViewer) fetchFailed(res viewerFetchResult) {
	res.expired = res.expired || v.missingPhotoExpired(res)
	if !res.expired && v.scheduleProcessing(res) {
		return
	}
	v.processing = viewerProcessing{}
	// An unsuccessful resolution change must not hide the pixels, animation
	// or zoom of the rendition that is still visible.
	if v.full != nil {
		v.hdMode = v.hdLoaded
		v.failed, v.expired = false, false
		v.errorMsg = "Không tải được ảnh HD"
		if v.hdLoaded {
			v.errorMsg = "Đang giữ ảnh HD"
		}
		return
	}
	v.failed, v.expired = true, res.expired
	v.dragging, v.reactPopupOpen = false, false
	v.networkFailure = res.networkError()
	switch {
	case res.expired:
		v.errorMsg = "Ảnh đã hết hạn hoặc không còn trên máy chủ"
	case res.tooBig:
		v.errorMsg = "Ảnh vượt giới hạn an toàn (16 MiB / 24 MP)"
	case errors.Is(res.err, context.DeadlineExceeded):
		v.errorMsg = "Đã hết thời gian chờ tải ảnh. Vui lòng thử lại."
	case errors.Is(res.err, context.Canceled):
		v.errorMsg = "Tải ảnh bị gián đoạn. Vui lòng thử lại."
	case errors.Is(res.err, errAttachmentHostBlocked):
		v.errorMsg = "Không thể mở liên kết ảnh này."
	case res.status == http.StatusForbidden:
		v.errorMsg = "Máy chủ từ chối truy cập ảnh."
	case res.status == http.StatusNotFound:
		v.errorMsg = "Không tìm thấy ảnh trên máy chủ."
	case res.status >= 500 || res.status == http.StatusTooManyRequests:
		v.errorMsg = "Máy chủ tạm thời không có sẵn. Vui lòng thử lại."
	case res.status == 0 && res.pixels == nil:
		v.errorMsg = "Không tải được ảnh. Kiểm tra kết nối và thử lại."
	default:
		v.errorMsg = "Không mở được ảnh."
	}
}

func pollPhotoLocked() bool {
	if !photoOpen() {
		if viewer != nil {
			closePhoto()
		}
		return false
	}
	v := currentPhoto()
	if v == nil {
		return true
	}
	if pendingPhotoCopy != nil && pendingPhotoCopy.view == v && pendingPhotoCopy.waitViewer {
		defer v.finishWaitingCopy()
	}
	now := viewerNowFn()
	if !v.hasLiveAnchor(now.UnixMilli()) || v.nearby != nil && !v.nearby.active(conversationSlotForMessage(v.message)) {
		closePhoto()
		return true
	}
	if v.message.ID != "" && groups != nil && groups.store != nil {
		slot := conversationSlotForMessage(v.message)
		if slot >= 0 && slot < len(groups.rows) {
			one := []inbox.Message{v.message}
			groups.store.ApplyChanges(slot, one)
			if one[0].Recalled || one[0].DeletedForMe {
				if !v.showAfterRemoval(slot, one[0]) {
					closePhoto()
				}
				return true
			}
			if one[0].Reaction != v.message.Reaction || one[0].ReactionCount != v.message.ReactionCount {
				v.message.Reaction = one[0].Reaction
				v.message.ReactionCount = one[0].ReactionCount
			}
		}
	}
	changed := v.pollNeighbors()
	if n := v.nearby; n != nil && n.revision != n.store.Revision() {
		previous := v.railEntries
		entries, _ := v.neighborEntries()
		changed = changed || !slices.Equal(previous, entries)
	}
	if changed && v.message.DeletedForMe {
		closePhoto()
		return true
	}
	// A child can disappear while the parent message remains intact.
	// Recheck even when the slider is hidden and no navigation occurs.
	if v.entry.itemIndex >= 0 && v.entry.albumTotal > 0 {
		if _, at := v.neighborEntries(); at < 0 {
			closePhoto()
			return true
		}
	}
	if v.pollProcessing(now) {
		changed = true
	}
	if v.retryOnReconnect {
		v.retryOnReconnect = false
		if v.failed && v.networkFailure && !v.expired && !v.loadingPhoto() && !v.isVideo() && !screenLock.open() {
			v.startFetch()
			changed = true
		}
	}
	if v.waitPreview != "" && !v.loadStarted.IsZero() && !now.Before(v.loadStarted.Add(viewerLoadTimeout)) {
		v.waitPreview = ""
		v.fetchFailed(viewerFetchResult{err: context.DeadlineExceeded})
		changed = true
	} else if v.waitPreview != "" && (previews == nil || previews.pending[v.waitPreview] == 0) {
		v.startPhotoRequest()
		changed = true
	}
	if v.collectRailThumbs() {
		changed = true
	}
	if v.videoPlayer != nil {
		if v.videoPlayer.tickEmbedded() {
			changed = true
		}
		vis := v.videoControlsVisible(now)
		if !vis != v.videoControlsHidden {
			v.videoControlsHidden = !vis
			changed = true
		}
	}
	if v.dlPending != nil {
		select {
		case dl, ok := <-v.dlPending:
			v.dlPending = nil
			v.dlCancel = nil
			if !ok || dl.err != nil || dl.path == "" {
				v.dlStatus = mediaSaveError(dl.err)
			} else {
				v.dlStatus = "Đã lưu: " + filepath.Base(dl.path)
				if dl.key != "" {
					viewerSavedPaths[dl.key] = dl.path
					if dl.key == v.entry.savedKey() {
						v.lastSavedPath = dl.path
					}
				}
				notice("Đã lưu về máy")
			}
			changed = true
		default:
		}
	}
	if v.pending != nil {
		select {
		case res, ok := <-v.pending:
			v.pending = nil
			v.cancel = nil
			if !ok {
				res.err = context.Canceled
			}
			if res.pixels != nil {
				v.setPixels(res.pixels)
			}
			if res.pixels != nil && !v.failed {
				v.processing = viewerProcessing{}
				v.animation = res.animation
				v.hdLoaded = res.hd
				v.hdMode = res.hd
				v.loadedSource = res.source
				v.expired = false
				v.errorMsg = ""
			} else {
				v.fetchFailed(res)
			}
			v.pollOCR()
			return true
		default:
		}
	}
	if v.pollOCR() {
		changed = true
	}
	if v.animation.tick(v.full) {
		changed = true
	}
	return changed
}

func isViewerMediaType(t model.MsgType) bool {
	switch t {
	case model.MsgTypePhoto, model.MsgTypeVideo, inbox.MsgTypeDoodle, inbox.MsgTypePhotoGroup:
		return true
	}
	return false
}

// collectPhotoEntries orders timeline photos & videos chronologically (oldest -> newest)
// while keeping grouped album runs strictly ordered by AlbumIndex.
func collectPhotoEntries(page []inbox.Message, current photoEntry) ([]photoEntry, int) {
	page, current = preparePhotoRail(page, current, current.primaryKey() == "")
	now := viewerNowFn().UnixMilli()
	runs := inbox.GroupAlbums(page)
	runByIdx := map[int]inbox.AlbumRun{}
	inRun := map[int]bool{}
	for _, run := range runs {
		if len(run.Indices) > 0 {
			runByIdx[run.Indices[len(run.Indices)-1]] = run
			for _, idx := range run.Indices {
				inRun[idx] = true
			}
		}
	}

	var list []photoEntry
	at := -1
	removed := false
	inlineParentPresent := false
	appendMessage := func(m inbox.Message, albumPos, albumTotal int) {
		if current.message.ThreadID != "" && m.ThreadID != "" && !sameViewerThread(m.ThreadID, current.message.ThreadID) {
			return
		}
		if m.Recalled || m.DeletedForMe || m.Expired || m.Expire(now) {
			if m.GlobalMsgID() != "" && m.GlobalMsgID() == current.message.GlobalMsgID() {
				removed = true
			}
			return
		}
		c := m.Card()
		if c.Type == inbox.MsgTypePhotoGroup && current.itemIndex >= 0 && current.albumTotal > 0 &&
			m.GlobalMsgID() != "" && m.GlobalMsgID() == current.message.GlobalMsgID() &&
			(m.ClientID == "" || current.message.ClientID == "" || m.ClientID == current.message.ClientID) {
			// The live parent is authoritative. Re-appending an older copy
			// here would restore a revoked or replaced child (and siblings).
			inlineParentPresent = true
		}
		if !viewerRailMedia(m, c.Type) {
			return
		}
		if c.Type == inbox.MsgTypePhotoGroup && len(c.Items) > 0 {
			for k := range c.Items {
				e, ok := buildPhotoEntryFromCard(m, c, k)
				if !ok || (!mediaURL(e.fetchURL(true)) && !mediaURL(e.thumb) && !mediaURL(e.stdURL)) {
					continue
				}
				if current.sameSelection(e) {
					at = len(list)
				}
				list = append(list, e)
			}
			return
		}
		e, ok := buildPhotoEntryFromCard(m, c, -1)
		if !ok || (!mediaURL(e.thumb) && !mediaURL(e.stdURL) && !mediaURL(e.hdURL) && !mediaURL(e.originalURL)) {
			return
		}
		if albumTotal >= 2 {
			e.albumIndex = albumPos
			e.albumTotal = albumTotal
		}
		if current.sameSelection(e) {
			at = len(list)
		}
		list = append(list, e)
	}

	for j := len(page) - 1; j >= 0; j-- {
		if inRun[j] {
			if run, ok := runByIdx[j]; ok {
				for pos, idx := range run.Indices {
					appendMessage(page[idx], pos, run.Total)
				}
			}
			continue
		}
		appendMessage(page[j], 0, 0)
	}

	if removed || inlineParentPresent && at < 0 || current.message.DeletedForMe || current.message.Recalled || current.message.Expired || current.message.Expire(now) {
		return nil, -1
	}
	if at < 0 && current.primaryKey() != "" {
		c := current.message.Card()
		if c.Type == inbox.MsgTypePhotoGroup && len(c.Items) > 0 {
			for k := range c.Items {
				if e, ok := buildPhotoEntryFromCard(current.message, c, k); ok {
					if k == current.itemIndex {
						at = len(list)
					}
					list = append(list, e)
				}
			}
		} else {
			list = append(list, current)
			at = len(list) - 1
		}
	}
	if len(list) == 0 {
		return nil, -1
	}
	if at < 0 {
		at = 0
	}
	return list, at
}

func (v *photoViewer) ownsTimeline() bool {
	if groups == nil {
		return false
	}
	id := v.message.ThreadID
	if id == "" {
		return true
	}
	if selectedID := groups.activeThreadID(); selectedID != "" {
		return sameViewerThread(selectedID.String(), id)
	}
	return len(groups.page) > 0 && sameViewerThread(groups.page[0].ThreadID, id)
}

func (v *photoViewer) neighborEntries() ([]photoEntry, int) {
	if v == nil {
		return nil, -1
	}
	now := viewerNowFn().UnixMilli()
	if !v.hasLiveAnchor(now) {
		if v.nearby != nil {
			if v.nearby.cancel != nil {
				v.nearby.cancel()
			}
			v.nearby = nil
		}
		v.railPage, v.railEntries, v.railEntryIndex = nil, nil, -1
		v.railStore, v.railChildStore = nil, nil
		return nil, -1
	}
	if v.panelSource != nil {
		entries, at := v.panelSource.neighbors(v.entry)
		if len(entries) != len(v.railEntries) || len(entries) > 0 && &entries[0] != &v.railEntries[0] {
			v.preserveRailPosition(v.railEntries, entries)
			v.railEntries = entries
		}
		return entries, at
	}
	var page []inbox.Message
	var source *inbox.Store
	slot := -1
	var revision uint64
	origin := conversationSlotForMessage(v.message)
	v.startNeighbors(origin)
	if v.nearby != nil {
		if v.ownsTimeline() {
			page = groups.page
		}
		var allowed bool
		if page, allowed = v.nearby.page(origin, v.message, page); !allowed {
			return nil, -1
		}
	} else if v.ownsTimeline() {
		page = groups.page
	} else if groups != nil && groups.store != nil && v.message.ThreadID != "" {
		if i := conversationSlotForMessage(v.message); i >= 0 && !groups.rows[i].Left && !groups.rows[i].Removed {
			source, slot = groups.store, i
			revision = source.Revision()
			if source == v.railStore && slot == v.railStoreSlot && revision == v.railStoreRevision {
				page = v.railPage
			} else {
				page, _, _ = source.Page(i, -1, inbox.MaxPage)
			}
		}
	}
	v.railStore, v.railStoreSlot, v.railStoreRevision = source, slot, revision
	// A timeline can update a record in place after a recall. Comparing
	// immutable message values also catches this without re-parsing JSON
	// on mouse motion, zoom and paint.
	var childStore *inbox.Store
	var childRevision uint64
	if groups != nil && groups.store != nil && origin >= 0 {
		childStore = groups.store
		childRevision = childStore.Revision()
	}
	// The on-screen timeline may still be a frame behind the inbox at the
	// time a delete event advances the viewer. Recheck its parent messages
	// as well as album children before offering that page for navigation.
	checkTimeline := v.nearby == nil && source == nil && childStore != nil
	if v.railEntries != nil && (v.railExpires == 0 || now < v.railExpires) &&
		(!checkTimeline && !v.railHasChildren || v.railChildStore == childStore && v.railChildRevision == childRevision) &&
		slices.Equal(v.railPage, page) {
		return v.railEntries, v.railEntryIndex
	}
	v.railPage = slices.Clone(page)
	v.railChildStore, v.railChildRevision = childStore, childRevision
	if checkTimeline {
		page = slices.Clone(page)
		childStore.ApplyChanges(origin, page)
	}
	entries, at := collectPhotoEntries(page, v.entry)
	entries, at, v.railExpires, v.railHasChildren = checkRailChildren(entries, at, childStore, origin)
	if at >= 0 && at < len(entries) && samePromotedPhoto(v.message, entries[at].message) {
		v.message, v.entry = entries[at].message, entries[at]
		v.link = v.entry.primaryKey()
		if viewer == v {
			expandedPhoto = v.link
		}
	}
	v.preserveRailPosition(v.railEntries, entries)
	v.railEntries, v.railEntryIndex = entries, at
	return v.railEntries, v.railEntryIndex
}

func (v *photoViewer) selectEntry(e photoEntry) {
	v.selectEntryWithFollow(e, true)
}

func (v *photoViewer) selectEntryWithFollow(e photoEntry, autoFollow bool) {
	if e.message.ThreadID == "" {
		e.message.ThreadID = v.threadID().String()
	}
	openPhotoEntryFrom(e, true, v.railScroll, autoFollow, v.panelSource)
}

func (v *photoViewer) next(delta int) {
	if v == nil {
		return
	}
	if v.sample >= 0 {
		gallery = (v.sample + delta + 8) % 8
		currentPhoto()
		return
	}
	list, i := v.neighborEntries()
	if len(list) > 1 && i >= 0 && i < len(list) {
		nextIdx := i + delta
		if nextIdx < 0 || nextIdx >= len(list) {
			return
		}
		if nextIdx <= 2 {
			v.maybeLoadMore()
		}
		v.selectEntryWithFollow(list[nextIdx], true)
	}
}

func (v *photoViewer) toggleHD() {
	if v == nil || v.sample >= 0 || !v.entry.hasDistinctHD() {
		return
	}
	v.hdMode = !v.hdMode
	// A successful standard fallback clears the viewer's failure state.
	// Recheck the same attachment before retrying its old HD URL, while
	// keeping the current pixels and viewport until the upgrade succeeds.
	if v.hdMode && v.full != nil && !v.hdLoaded {
		v.refreshPhotoSources()
	}
	v.dlStatus = ""
	v.startFetch()
}

func (e photoEntry) savedKey() string {
	if e.message.GlobalMsgID() == "" {
		return e.primaryKey()
	}
	return e.message.ThreadID + "\x00" + e.message.GlobalMsgID() + "\x00" + strconv.Itoa(e.itemIndex)
}

func viewerDownloadedPath(e photoEntry) string {
	for _, k := range [2]string{e.savedKey(), e.primaryKey()} {
		if p := viewerSavedPaths[k]; k != "" && p != "" {
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
	}
	if e.itemIndex >= 0 && e.albumTotal > 1 {
		return ""
	}
	return downloadedFilePathForMessage(e.message)
}

func (v *photoViewer) startDownload() {
	if v == nil || v.sample >= 0 || v.message.Recalled || v.message.Transient || v.message.Expire(viewerNowFn().UnixMilli()) {
		return
	}
	// P6C-01: Enforce Block Sharing policy on PTV download (footer button, right-click, and 's' shortcut).
	if v.isBlockSharing() {
		v.dlStatus = "Không thể lưu (đang chặn chia sẻ)"
		notice("Cuộc trò chuyện này đang bật chặn chia sẻ")
		return
	}
	v.startDownloadEntry(v.entry)
}

func (v *photoViewer) startDownloadEntry(e photoEntry) {
	if v == nil || v.sample >= 0 || e.message.Recalled || e.message.Transient || e.message.Expire(viewerNowFn().UnixMilli()) {
		return
	}
	if v.isBlockSharing() {
		v.dlStatus = "Không thể lưu (đang chặn chia sẻ)"
		notice("Cuộc trò chuyện này đang bật chặn chia sẻ")
		return
	}
	link := v.downloadEntryURL(e)
	if !mediaURL(link) {
		v.dlStatus = "Không có liên kết để tải"
		return
	}
	if online == nil || online.wg == nil || online.ctx == nil {
		m := e.mediaMessage()
		closePhoto()
		attachmentMenu(m)
		if sheet != nil && sheet.download != nil {
			sheet.download()
		}
		return
	}
	if v.dlPending != nil || v.dlChoosing {
		return
	}
	c := e.message.Card()
	if c.Type == inbox.MsgTypePhotoGroup && e.itemIndex >= 0 && e.itemIndex < len(c.Items) {
		c = c.Items[e.itemIndex]
	}
	if c.Type == model.MsgTypePhoto || c.Type == model.MsgTypeVideo || c.Type == inbox.MsgTypeDoodle || c.Type == model.MsgTypeGIF {
		f, ok := selectedFileForCard(e.message, c, e.itemIndex, false, viewerNowFn().UnixMilli())
		if !ok {
			return
		}
		f.links = sourceChoices(c.Type, append([]string{link}, f.links...)...)
		saveMediaAs(f, v.threadID(), v, e.savedKey())
		return
	}
	name := c.FileName
	if name == "" {
		switch c.Type {
		case model.MsgTypeVideo:
			name = "video.mp4"
		case model.MsgTypeGIF:
			name = "animation.gif"
		case model.MsgTypeSticker:
			name = "sticker.webp"
		default:
			name = "image.jpg"
		}
	}
	ctx, stop := context.WithTimeout(withSavedPhotoMessage(online.ctx, v.threadID(), e.message), 3*time.Minute)
	key := e.savedKey()
	ch := make(chan viewerDownloadResult, 1)
	v.dlCancel, v.dlPending = stop, ch
	if e.isVideo() {
		v.dlStatus = "Đang tải video…"
	} else {
		v.dlStatus = "Đang tải ảnh…"
	}
	dest := activeDownloadTarget()
	online.wg.Go(func() {
		defer stop()
		dir, err := dest.forSave()
		if err != nil {
			ch <- viewerDownloadResult{err: err}
			close(ch)
			wakeUI()
			return
		}
		path, err := downloadMediaFile(ctx, http.DefaultClient, dir, name, link, c.Type, c.Checksum, nil)
		ch <- viewerDownloadResult{key: key, path: path, err: err}
		close(ch)
		wakeUI()
	})
}

func (v *photoViewer) forwardCurrent() {
	if v == nil || v.sample >= 0 || v.message.Recalled || v.message.Expire(viewerNowFn().UnixMilli()) {
		return
	}
	if v.isBlockSharing() {
		notice("Cuộc trò chuyện này đang bật chặn chia sẻ")
		return
	}
	openForwardMessageSheet(v.message, v.threadID())
}

func (v *photoViewer) copyCurrentImage() bool {
	if v == nil || v.isVideo() {
		return false
	}
	return copyPhotoEntry(v.entry, v)
}

func (v *photoViewer) canvasWidth(total int) int {
	if v != nil && v.videoFullscreen {
		return W
	}
	if total > 1 && W >= viewerMinWinRail && !v.hideSlider {
		return W - viewerSliderW
	}
	return W
}

func (v *photoViewer) maxZoom() int {
	z := viewerMaxZoomBase
	if v != nil && v.full != nil && v.full.w > 0 && v.full.h > 0 {
		cw, bodyH := viewerFitBounds()
		w, h := v.full.w, v.full.h
		if v.rotation%2 != 0 {
			w, h = h, w
		}
		fitScale := min(float64(cw)/float64(w), float64(bodyH)/float64(h))
		if fitScale > 0 && fitScale < 1 {
			natPct := int(math.Ceil(100.0 / fitScale))
			if natPct > z {
				z = min(1600, natPct)
			}
		}
	}
	return z
}

func (v *photoViewer) scale(amount, x, y int) {
	if v == nil || v.isVideo() || v.failed {
		return
	}
	if v.zoom < viewerMinZoom {
		v.zoom = viewerMinZoom
	}
	z := min(v.maxZoom(), max(viewerMinZoom, v.zoom+amount))
	cw := v.canvasWidth(1)
	if v.sample >= 0 {
		cw = v.canvasWidth(8)
	} else {
		list, _ := v.neighborEntries()
		cw = v.canvasWidth(len(list))
	}
	cx := cw / 2
	cy := viewerHeaderH + (H-viewerHeaderH-viewerFooterH)/2
	v.dx = (v.dx+cx-x)*z/v.zoom + x - cx
	v.dy = (v.dy+cy-y)*z/v.zoom + y - cy
	v.zoom = z
	if v.zoom <= viewerMinZoom {
		v.dx, v.dy = 0, 0
	} else {
		v.captionExpanded = false
	}
}

func (v *photoViewer) rotateBy(steps int) {
	if v == nil || v.isVideo() || v.failed {
		return
	}
	v.rotation = (v.rotation + steps%4 + 4) % 4
	v.captionExpanded = false
}

func (v *photoViewer) reset() {
	if v == nil {
		return
	}
	v.zoom, v.dx, v.dy, v.rotation = viewerMinZoom, 0, 0, 0
}

// toolbar returns the exact 3-group upstream v2 footer center controls:
// [Forward, Download] | [Rotate Left, OCR] | [Zoom In, Zoom Out].
func (v *photoViewer) toolbar() []viewerAction {
	blockShare := v.isBlockSharing()
	isVid := v.isVideo()
	now := viewerNowFn().UnixMilli()
	invalidMsg := v.sample >= 0 || v.message.Recalled || v.message.Expire(now)
	noDL := invalidMsg || v.message.Transient || blockShare || !mediaURL(v.entry.downloadURL(v.hdMode))
	noFwd := invalidMsg || blockShare
	noImage := isVid || v.failed
	noZoomIn := noImage || v.zoom >= v.maxZoom()
	noZoomOut := noImage || v.zoom <= viewerMinZoom

	actions := []viewerAction{
		{id: "forward", icon: "Share_24_Line", tooltip: "Chia sẻ", group: 0, disabled: noFwd},
		{id: "download", icon: "Download_24_Line", tooltip: "Lưu về máy (S)", group: 0, disabled: noDL},
		{id: "rot_left", icon: "Rotation_24_Line", tooltip: "Xoay trái (Shift+R)", group: 1, disabled: noImage},
		{id: "zoom_in", icon: "Zoomin_24_Line", tooltip: "Phóng to (+)", group: 2, disabled: noZoomIn},
		{id: "zoom_out", icon: "ZoomOut_24_Line", tooltip: "Thu nhỏ (-)", group: 2, disabled: noZoomOut},
	}
	if a, ok := v.ocrAction(); ok {
		actions = slices.Insert(actions, 3, a)
	}
	return actions
}

func (v *photoViewer) layoutFooterCenter(fy int) ([]viewerAction, []int) {
	acts := v.toolbar()
	const btnSz = 36
	const btnGap = 6
	const divPad = 12 // gap + 1px divider + gap
	totalW := 0
	for i, a := range acts {
		if i > 0 {
			if a.group != acts[i-1].group {
				totalW += divPad * 2
			} else {
				totalW += btnGap
			}
		}
		totalW += btnSz
	}
	curX := (W - totalW) / 2
	by := fy + (viewerFooterH-btnSz)/2
	var dividers []int
	for i := range acts {
		if i > 0 {
			if acts[i].group != acts[i-1].group {
				dividers = append(dividers, curX+divPad)
				curX += divPad * 2
			} else {
				curX += btnGap
			}
		}
		acts[i].rect = image.Rect(curX, by, curX+btnSz, by+btnSz)
		curX += btnSz
	}
	return acts, dividers
}

func (v *photoViewer) layoutFooterRight(fy, total int) (reactBtn, sliderBtn, moreBtn image.Rectangle, hasReact, hasSlider bool) {
	const btnSz = 36
	by := fy + (viewerFooterH-btnSz)/2
	// Rightmost: More_24_Line (...) centered at W - 26
	moreBtn = image.Rect(W-44, by, W-8, by+btnSz)
	nextRight := moreBtn.Min.X - 6

	// Middle: Toggle Slider when total > 1 && W >= 600
	if total > 1 && W >= viewerMinWinRail {
		hasSlider = true
		sliderBtn = image.Rect(nextRight-btnSz, by, nextRight, by+btnSz)
		nextRight = sliderBtn.Min.X - 8
	}

	// Left: Inline Reaction button / summary pill
	if v.sample < 0 && v.message.ID != "" && !v.failed {
		hasReact = true
		emojis, count := collectReactionSummary(groups, v.message)
		rw := btnSz
		if len(emojis) > 0 && count > 0 {
			cntStr := strconv.Itoa(count)
			rw = max(btnSz, 10+len(emojis)*18+width(cntStr, 12, 0)+10)
		}
		reactBtn = image.Rect(nextRight-rw, by, nextRight, by+btnSz)
	}
	return reactBtn, sliderBtn, moreBtn, hasReact, hasSlider
}

func viewerDateHeaderLabel(ms int64, now time.Time) string {
	if ms <= 0 {
		return ""
	}
	t := time.UnixMilli(ms).In(now.Location())
	y1, m1, d1 := now.Date()
	y2, m2, d2 := t.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return "Hôm nay"
	}
	yest := now.AddDate(0, 0, -1)
	yy, ym, yd := yest.Date()
	if yy == y2 && ym == m2 && yd == d2 {
		return "Hôm qua"
	}
	return t.Format("02/01/2006")
}

func (v *photoViewer) layoutRail(entries []photoEntry, total int) ([]viewerRailItem, int) {
	now := viewerNowFn()
	var items []viewerRailItem
	y := 8
	lastDate := ""
	lastAlbum := ""
	for idx := 0; idx < total; idx++ {
		var e photoEntry
		if v.sample < 0 && idx < len(entries) {
			e = entries[idx]
		}
		if v.sample < 0 && e.message.At > 0 {
			dl := viewerDateHeaderLabel(e.message.At, now)
			if dl != "" && dl != lastDate {
				items = append(items, viewerRailItem{
					isHeader:  true,
					dateLabel: dl,
					idx:       -1,
					y:         y,
					h:         viewerDateHdrH,
				})
				y += viewerDateHdrH
				lastDate = dl
				lastAlbum = ""
			}
		}
		sameAlbum := e.albumID != "" && e.albumID == lastAlbum
		if idx > 0 && (len(items) == 0 || !items[len(items)-1].isHeader) {
			if sameAlbum {
				y += viewerAlbumGap
			} else {
				y += viewerThumbGap
			}
		}
		items = append(items, viewerRailItem{
			idx:       idx,
			entry:     e,
			y:         y,
			h:         viewerThumbSide,
			sameAlbum: sameAlbum,
		})
		y += viewerThumbSide
		lastAlbum = e.albumID
	}
	return items, y + 12
}

func (v *photoViewer) drawSpinner(cx, cy, diam int) {
	circleStroke(cx-diam/2, cy-diam/2, diam, 0xffffff, 70)
	// Rotating bright dot/arc along ring perimeter
	ang := float64(viewerNowFn().UnixMilli()%1000) / 1000.0 * 2 * math.Pi
	rad := float64(diam)/2 - 3
	for k := 0; k < 5; k++ {
		a := ang - float64(k)*0.28
		px := cx + int(math.Round(math.Cos(a)*rad))
		py := cy + int(math.Round(math.Sin(a)*rad))
		alpha := uint8(max(60, 255-k*45))
		circleAlpha(px-3, py-3, 6, white, alpha)
	}
}

func (v *photoViewer) drawVideoStage(x, y, cw, bodyH int) {
	p := v.videoPlayer
	// Draw video surface or poster thumbnail
	drawnFrame := false
	if p != nil && p.video != nil {
		if vr, ok := p.video.drawFit(x, y, cw, bodyH); ok {
			v.lastMediaRect = vr
			drawnFrame = true
		}
	}
	if !drawnFrame {
		t := v.full
		if t == nil {
			t = v.stagePreview()
		}
		if t != nil && t.w > 0 && t.h > 0 {
			availW, availH := max(1, cw-48), max(1, bodyH-48)
			sc := min(float64(availW)/float64(t.w), float64(availH)/float64(t.h))
			dw, dh := max(1, int(float64(t.w)*sc)), max(1, int(float64(t.h)*sc))
			rx, ry := x+(cw-dw)/2, y+(bodyH-dh)/2
			v.lastMediaRect = image.Rect(rx, ry, rx+dw, ry+dh)
			drawPreview(t, rx, ry, dw, dh)
		} else {
			v.lastMediaRect = image.Rect(x+40, y+40, max(x+41, x+cw-40), max(y+41, y+bodyH-40))
			ico("Video_24_Line", x+cw/2, y+bodyH/2-12, 48, viewerSubTextCol)
		}
	}

	// Loading spinner or paused center play affordance
	if p != nil && p.isLoading() {
		v.drawSpinner(x+cw/2, y+bodyH/2, 40)
	} else if p == nil || p.paused() || p.isFinished() {
		if !drawPCAsset("Play-Circle-Opacity", x+cw/2-28, y+bodyH/2-28, 56, 56) {
			circleAlpha(x+cw/2-28, y+bodyH/2-28, 56, 0x000000, 165)
			icon := "Play_24_Filled"
			if p != nil && p.isFinished() {
				icon = "ReplayBtn_24_Filled"
			}
			ico(icon, x+cw/2, y+bodyH/2, 26, white)
		}
	}

	// Error / status text if playback failed
	if p != nil {
		if st := p.statusText(); st != "" && (p.err() != nil || p.isLoading()) {
			center(x+cw/2, y+bodyH/2+42, 13, trim(st, cw-64, 13, 0), viewerSubTextCol, 0)
		}
	} else if v.errorMsg != "" {
		center(x+cw/2, y+bodyH/2+42, 13, trim(v.errorMsg, cw-64, 13, 0), viewerSubTextCol, 0)
	}

	// Floating video captions overlay (bottom: 58px above video stage bottom)
	if v.videoCaptionsOn {
		capStr := v.entry.caption
		if capStr == "" {
			capStr = "Phụ đề đang bật"
		}
		capW := min(cw-48, max(160, width(capStr, 14, 0)+28))
		capX := x + (cw-capW)/2
		capY := y + bodyH - 58 - 30
		boxAlpha(capX, capY, capW, 30, 6, 0x000000, 196)
		center(x+cw/2, capY+15, 14, trim(capStr, capW-20, 14, 0), white, 0)
	}

	// Auto-hiding 580x40 dark pill control bar (rgba(0,0,0,0.65), r=8, bottom=8px)
	v.videoBarRect = image.Rectangle{}
	v.videoScrubRect = image.Rectangle{}
	v.videoPlayBtnRect = image.Rectangle{}
	v.videoVolBtnRect = image.Rectangle{}
	v.videoVolPopRect = image.Rectangle{}
	v.videoCaptionBtnRect = image.Rectangle{}
	v.videoFullBtnRect = image.Rectangle{}

	if !v.videoControlsVisible(viewerNowFn()) {
		return
	}
	barW := min(580, max(280, cw-32))
	const barH = 40
	barX := x + (cw-barW)/2
	barY := y + bodyH - barH - 8
	v.videoBarRect = image.Rect(barX, barY, barX+barW, barY+barH)
	boxAlpha(barX, barY, barW, barH, 8, 0x000000, 166)

	midY := barY + barH/2
	// Play / Pause / Replay button
	playR := image.Rect(barX+8, barY+4, barX+40, barY+barH-4)
	v.videoPlayBtnRect = playR
	if v.hoverKind == "video" && v.hoverID == "play" {
		boxAlpha(playR.Min.X, playR.Min.Y, playR.Dx(), playR.Dy(), 6, white, 36)
	}
	playIcon := "Play_24_Filled"
	if p != nil && p.isFinished() {
		playIcon = "ReplayBtn_24_Filled"
	} else if p != nil && !p.paused() {
		playIcon = "Pause_24_Filled"
	}
	ico(playIcon, playR.Min.X+playR.Dx()/2, midY, 18, white)

	var elapsed, dur time.Duration
	prog := 0.0
	vol := viewerVideoVolume
	muted := vol == 0
	if p != nil {
		elapsed = p.position()
		dur = p.totalDuration()
		prog = p.progress()
		vol = p.volume()
		muted = p.muted()
	} else if c := v.message.Card(); c.DurationMS > 0 {
		dur = time.Duration(c.DurationMS) * time.Millisecond
	}
	elText := clockTime(elapsed)
	durText := clockTime(dur)
	elW := max(40, width(elText, 12, 0)+8)
	durW := max(40, width(durText, 12, 0)+8)

	// Right buttons inside pill: [Speaker, Captions, Fullscreen]
	fullR := image.Rect(barX+barW-38, barY+4, barX+barW-6, barY+barH-4)
	capR := image.Rect(fullR.Min.X-34, barY+4, fullR.Min.X-2, barY+barH-4)
	volR := image.Rect(capR.Min.X-34, barY+4, capR.Min.X-2, barY+barH-4)
	v.videoFullBtnRect = fullR
	v.videoCaptionBtnRect = capR
	v.videoVolBtnRect = volR

	str(playR.Max.X+4, midY, 12, elText, white, 0)
	durX := volR.Min.X - durW - 4
	str(durX, midY, 12, durText, viewerSubTextCol, 0)

	// Scrub bar: 4px #b5b5b5 track, #fff progress, 12px thumb on hover/scrub
	sx := playR.Max.X + elW + 8
	sw := max(36, durX-sx-8)
	sy := midY - 2
	v.videoScrubRect = image.Rect(sx, barY+4, sx+sw, barY+barH-4)
	box(sx, sy, sw, 4, 2, 0xb5b5b5)
	filled := int(prog * float64(sw))
	if filled > 0 {
		box(sx, sy, min(sw, filled), 4, 2, white)
	}
	scrubHovered := v.videoScrubbing || (v.hoverKind == "video" && v.hoverID == "scrub")
	if scrubHovered || filled > 0 {
		thumbR := 4
		if scrubHovered {
			thumbR = 6
		}
		tx := sx + min(sw, max(0, filled))
		circle(tx-thumbR, midY-thumbR, thumbR*2, white)
	}

	// Speaker icon + hover vertical volume slider (20x76px pill above speaker)
	if v.hoverKind == "video" && v.hoverID == "vol" {
		boxAlpha(volR.Min.X, volR.Min.Y, volR.Dx(), volR.Dy(), 6, white, 36)
	}
	ico(speakerIconForVolume(vol, muted), volR.Min.X+volR.Dx()/2, midY, 18, white)

	if v.videoVolHover || v.videoVolDragging {
		const popW, popH = 24, 80
		px := volR.Min.X + (volR.Dx()-popW)/2
		py := barY - popH - 6
		v.videoVolPopRect = image.Rect(px, py, px+popW, py+popH)
		boxAlpha(px, py, popW, popH, 6, 0x000000, 210)
		trackX := px + popW/2 - 2
		trackTop := py + 10
		trackH := popH - 20
		box(trackX, trackTop, 4, trackH, 2, 0x666666)
		fillH := trackH * vol / 100
		if fillH > 0 {
			box(trackX, trackTop+trackH-fillH, 4, fillH, 2, white)
		}
		knobY := trackTop + trackH - fillH
		circle(trackX+2-5, knobY-5, 10, white)
	}

	// Captions toggle
	if v.hoverKind == "video" && v.hoverID == "caption" {
		boxAlpha(capR.Min.X, capR.Min.Y, capR.Dx(), capR.Dy(), 6, white, 36)
	}
	capIcon := "CaptionOff_24_Line"
	if v.videoCaptionsOn {
		capIcon = "CaptionOn_24_Filled"
	}
	ico(capIcon, capR.Min.X+capR.Dx()/2, midY, 18, white)

	// Fullscreen toggle
	if v.hoverKind == "video" && v.hoverID == "fullscreen" {
		boxAlpha(fullR.Min.X, fullR.Min.Y, fullR.Dx(), fullR.Dy(), 6, white, 36)
	}
	fullIcon := "Fullscreen_24_Filled"
	if v.videoFullscreen {
		fullIcon = "ExitFullscreen_24_Filled"
	}
	ico(fullIcon, fullR.Min.X+fullR.Dx()/2, midY, 18, white)
}

func (v *photoViewer) drawCaption(cw int) {
	v.captionBoxRect = image.Rectangle{}
	v.captionToggleRect = image.Rectangle{}
	if v.entry.caption == "" || v.videoFullscreen {
		return
	}
	maxW := min(960, max(180, cw*60/100))
	lines := wrapText(v.entry.caption, maxW-44, 24)
	if len(lines) == 0 {
		return
	}
	const lineH = 20
	expandable := len(lines) > 1
	shownLines := 1
	if v.captionExpanded {
		shownLines = min(len(lines), 6) // up to ~136px
	}
	boxH := min(136, shownLines*lineH+14)
	textW := 0
	for i := 0; i < min(len(lines), shownLines); i++ {
		if w := width(lines[i], 13, 0); w > textW {
			textW = w
		}
	}
	capW := min(maxW, max(120, textW+32))
	if expandable {
		capW = min(maxW, max(capW, textW+48))
	}
	capX := (cw - capW) / 2
	bottomOff := viewerFooterH + 14
	if v.isVideo() {
		bottomOff += 48
	}
	capY := H - bottomOff - boxH
	v.captionBoxRect = image.Rect(capX, capY, capX+capW, capY+boxH)
	boxAlpha(capX, capY, capW, boxH, 10, 0x1f2021, 224)

	maxVis := max(1, (boxH-14)/lineH)
	v.captionMaxScroll = max(0, len(lines)-maxVis)
	if !v.captionExpanded {
		v.captionScroll = 0
	} else {
		v.captionScroll = min(v.captionMaxScroll, max(0, v.captionScroll))
	}
	textAreaW := capW - 24
	if expandable {
		textAreaW -= 22
	}
	for i := 0; i < maxVis && v.captionScroll+i < len(lines); i++ {
		ly := capY + 7 + i*lineH + lineH/2
		line := lines[v.captionScroll+i]
		if !v.captionExpanded && len(lines) > 1 {
			line = trim(line, textAreaW-12, 13, 0) + "…"
		} else {
			line = trim(line, textAreaW, 13, 0)
		}
		str(capX+12, ly, 13, line, white, 0)
	}
	if expandable {
		tr := image.Rect(capX+capW-28, capY+4, capX+capW-4, capY+28)
		v.captionToggleRect = tr
		chev := "Chevron_Down_24_Filled"
		if v.captionExpanded {
			chev = "Chevron_Up_24_Filled"
		}
		ico(chev, tr.Min.X+12, tr.Min.Y+12, 14, viewerSubTextCol)
	}
}

func (v *photoViewer) drawInlineReactionPopup(fy int) {
	v.reactPopupRect = image.Rectangle{}
	v.reactEmojiHits = v.reactEmojiHits[:0]
	if !v.reactPopupOpen || v.sample >= 0 || v.message.ID == "" {
		return
	}
	const popH = 38
	const itemSz = 28
	const gap = 4
	hasClear := v.message.Reaction != ""
	popW := 10 + len(pcReactions)*itemSz + (len(pcReactions)-1)*gap + 10
	if hasClear {
		popW += gap + 24
	}
	anchorX := v.reactBtnRect.Min.X + v.reactBtnRect.Dx()/2
	px := max(8, min(W-popW-8, anchorX-popW/2))
	py := fy - popH - 8
	v.reactPopupRect = image.Rect(px, py, px+popW, py+popH)
	box(px, py, popW, popH, popH/2, 0x26282b)
	cx := px + 10
	for _, def := range pcReactions {
		hr := image.Rect(cx, py+(popH-itemSz)/2, cx+itemSz, py+(popH+itemSz)/2)
		ey := py + (popH-22)/2
		if image.Pt(v.mouseX, v.mouseY).In(hr) {
			circle(cx, py+(popH-itemSz)/2, itemSz, viewerHoverBg)
			ey -= 2
		}
		drawReactionEmojiIcon(def.emoji, cx+3, ey, 22)
		v.reactEmojiHits = append(v.reactEmojiHits, timelineReactEmojiHit{
			x: hr.Min.X, y: hr.Min.Y, w: hr.Dx(), h: hr.Dy(), emoji: def.emoji,
		})
		cx += itemSz + gap
	}
	if hasClear {
		hr := image.Rect(cx, py+(popH-24)/2, cx+24, py+(popH+24)/2)
		if image.Pt(v.mouseX, v.mouseY).In(hr) {
			circle(cx, py+(popH-24)/2, 24, viewerHoverBg)
		}
		ico("Close_24_Line", cx+12, py+popH/2, 14, viewerSubTextCol)
		v.reactEmojiHits = append(v.reactEmojiHits, timelineReactEmojiHit{
			x: hr.Min.X, y: hr.Min.Y, w: hr.Dx(), h: hr.Dy(), emoji: "",
		})
	}
}

func (v *photoViewer) drawTopOverlays() {
	if sheet != nil {
		sheet.draw()
	}
	if len(menuItems) > 0 {
		drawMenuLevel(rootMenuLevel(), true)
		for _, sub := range menuSubStack {
			drawMenuLevel(sub, false)
		}
	}
	if modalTitle != "" {
		p := theme
		h := modalHeight()
		x := (W - 430) / 2
		y := (H - h) / 2
		tint(0, 0, W, H, 0x0b1728, 120)
		box(x, y, 430, h, 10, p.bg)
		str(x+20, y+27, pcFont16, modalTitle, p.fg, 1)
		ico("Close_24_Line", x+403, y+27, 20, p.fg)
		fill(x, y+52, 430, 1, p.line)
		lines := wrapText(modalText, 386, 4096)
		show := max(1, (h-130)/21)
		modalOffset = min(max(0, modalOffset), max(0, len(lines)-show))
		for i := modalOffset; i < len(lines) && i < modalOffset+show; i++ {
			str(x+22, y+79+(i-modalOffset)*21, pcFontBody, lines[i], p.fg, 0)
		}
		if modalAction != nil {
			box(x+224, y+h-52, 78, 36, 5, p.tile)
			center(x+263, y+h-34, pcFont16, "Hủy", p.fg, 1)
		}
		box(x+311, y+h-52, 99, 36, 5, p.accent)
		label := "Đóng"
		if modalAction != nil {
			label = "Xác nhận"
		}
		center(x+360, y+h-34, pcFont16, label, white, 1)
	}
	if toast != "" && viewerNowFn().Before(toastUntil) {
		w := min(W-30, width(toast, 14, 0)+36)
		box((W-w)/2, H-viewerFooterH-54, w, 36, 18, 0x344050)
		center(W/2, H-viewerFooterH-36, 14, trim(toast, w-22, 14, 0), white, 0)
	}
	if v.lastTooltipText != "" && !v.lastTooltipRect.Empty() && len(menuItems) == 0 && modalTitle == "" {
		tw := width(v.lastTooltipText, 12, 0) + 16
		th := 24
		tx := max(6, min(W-tw-6, (v.lastTooltipRect.Min.X+v.lastTooltipRect.Max.X)/2-tw/2))
		ty := v.lastTooltipRect.Min.Y - th - 6
		if ty < viewerHeaderH+4 {
			ty = v.lastTooltipRect.Max.Y + 6
		}
		box(tx, ty, tw, th, 4, 0x1b1d20)
		center(tx+tw/2, ty+th/2, 12, v.lastTooltipText, white, 0)
	}
}

func (v *photoViewer) draw() {
	if ptvSubWin != nil && activePaintSub != ptvSubWin {
		return
	}
	var entries []photoEntry
	number, total := v.sample+1, 8
	if v.sample < 0 {
		var i int
		entries, i = v.neighborEntries()
		number, total = i+1, len(entries)
	}

	// Main lightbox backdrop: opaque v2 --layer-background-ptv (#141414)
	fill(0, 0, W, H, viewerCanvasBg)

	// Video fullscreen mode takes entire window cleanly.
	if v.isVideo() && v.videoFullscreen {
		v.drawVideoStage(0, 0, W, H)
		v.drawTopOverlays()
		return
	}

	cw := v.canvasWidth(total)
	bodyH := max(1, H-viewerHeaderH-viewerFooterH)

	// Top title bar (--title-ptv: #333)
	fill(0, 0, W, viewerHeaderH, viewerHeaderBg)
	fill(0, viewerHeaderH-1, W, 1, viewerDividerCol)

	idxLabel := fmt.Sprintf("%d / %d", number, total)
	if v.entry.albumTotal >= 2 {
		idxLabel = fmt.Sprintf("Album (%d / %d)  ·  %d / %d", v.entry.albumIndex+1, v.entry.albumTotal, number, total)
	}
	str(14, viewerHeaderH/2, 12, trim(idxLabel, max(80, W/3-20), 12, 0), viewerSubTextCol, 0)
	center(W/2, viewerHeaderH/2, 13, trim(v.threadTitle(), max(120, W/3), 13, 1), white, 1)

	stage := v.full
	if stage == nil && v.link != "" && !v.isVideo() && !v.failed && !v.loadingPhoto() {
		stage = v.stagePreview()
	}
	status := fmt.Sprintf("%d%%", v.zoom)
	if v.isVideo() {
		status = "Video"
		if v.dlStatus != "" {
			status = v.dlStatus
		}
	} else if v.dlStatus != "" {
		status = v.dlStatus
	} else if v.full != nil && v.errorMsg != "" {
		status = v.errorMsg
	} else if a := v.animation; a != nil {
		if a.ended {
			status = "Space · Phát lại"
		} else if a.paused {
			status = "Space · Tiếp tục"
		} else {
			status = "Space · Tạm dừng"
		}
	} else if v.loadingIndicator(viewerNowFn()) || !v.processing.due.IsZero() {
		status = "Đang tải ảnh…"
	} else if v.hdLoaded {
		status = fmt.Sprintf("HD · %d%%", v.zoom)
	} else if v.failed {
		if v.expired {
			status = "Đã hết hạn"
		} else {
			status = "Không tải được ảnh"
		}
	}
	detached := photoViewerDetached()
	statusRight := W - 52
	if detached {
		statusRight = W - 140
	}
	if v.sample < 0 && v.entry.hasDistinctHD() {
		hdBg, hdFg := uint32(0x4a4a4a), uint32(white)
		if v.hdMode {
			hdBg, hdFg = theme.btnPrimary, theme.btnPrimaryFG
		}
		hdX := W - 86
		if detached {
			hdX = W - 174
		}
		box(hdX, 4, 30, 20, 4, hdBg)
		center(hdX+15, viewerHeaderH/2, 11, "HD", hdFg, 1)
		statusRight = hdX - 8
	}
	end(statusRight, viewerHeaderH/2, 12, status, viewerSubTextCol, 0)

	if detached {
		// Detached "Zalo Photo" OS window controls: Minimize, Maximize/Restore, Close.
		if v.hoverKind == "min" {
			fill(W-132, 0, 44, viewerHeaderH, viewerHoverBg)
		}
		ico("Minus_24_Line", W-110, viewerHeaderH/2, 16, white)

		if v.hoverKind == "max" {
			fill(W-88, 0, 44, viewerHeaderH, viewerHoverBg)
		}
		maxIco := "Maximize_24_Line"
		if activePaintSub != nil && activePaintSub.maximized {
			maxIco = "Minimize_24_Line"
		}
		ico(maxIco, W-66, viewerHeaderH/2, 15, white)
	}

	// Close X with viewerCloseDanger (#c31818) hover highlight
	if v.hoverKind == "close" {
		fill(W-44, 0, 44, viewerHeaderH, viewerCloseDanger)
	}
	ico("Close_24_Line", W-22, viewerHeaderH/2, 16, white)

	// Render video or photo inside main canvas
	v.lastMediaRect = image.Rectangle{}
	if v.isVideo() {
		v.drawVideoStage(0, viewerHeaderH, cw, bodyH)
	} else {
		t := stage
		if t != nil {
			w, h := t.w, t.h
			if v.rotation%2 != 0 {
				w, h = h, w
			}
			availW, availH := viewerFitBounds()
			dw, dh := fitViewerImage(w, h, v.zoom)
			limitX, limitY := max(0, (dw-availW)/2), max(0, (dh-availH)/2)
			v.dx = min(limitX, max(-limitX, v.dx))
			v.dy = min(limitY, max(-limitY, v.dy))
			visW, visH := dw, dh
			if v.rotation%2 != 0 {
				dw, dh = dh, dw
			}
			rx := (cw-dw)/2 + v.dx
			ry := viewerHeaderH + (bodyH-dh)/2 + v.dy
			dest := rr(rx, ry, dw, dh)
			vx := (cw-visW)/2 + v.dx
			vy := viewerHeaderH + (bodyH-visH)/2 + v.dy
			v.lastMediaRect = image.Rect(vx, vy, vx+visW, vy+visH)
			clip(0, viewerHeaderH, cw, bodyH)
			api.SetTextureColorMod(t.id, 255, 255, 255)
			api.RenderCopyEx(renderer, t.id, &t.src, &dest, float64(v.rotation*90), 0, 0)
			v.drawOCR()
			unclip()
		}
		if v.loadingIndicator(viewerNowFn()) {
			v.drawSpinner(cw/2, viewerHeaderH+bodyH/2, 48)
		} else if t == nil && v.failed {
			v.drawPhotoFailure(cw, bodyH)
		}
	}

	// Multi-line expandable .mvr-caption
	v.drawCaption(cw)

	// Prev / Next circular nav buttons with hover opacity ramp
	if total > 1 {
		midY := viewerHeaderH + bodyH/2
		half := viewerArrowSz / 2
		prevA, nextA := uint8(155), uint8(155)
		if v.hoverKind == "prev" {
			prevA = 215
		}
		if v.hoverKind == "next" {
			nextA = 215
		}
		boxAlpha(18, midY-half, viewerArrowSz, viewerArrowSz, half, 0x000000, prevA)
		boxAlpha(cw-18-viewerArrowSz, midY-half, viewerArrowSz, viewerArrowSz, half, 0x000000, nextA)
		ico("ArrowLeft_24_Line", 18+half, midY, 20, white)
		ico("ArrowRight_24_Line", cw-18-half, midY, 20, white)
	}

	// Right 120px v2 thumbnail slider rail (#212121, 88x88 thumbs, sticky date headers, album grouping)
	if cw < W {
		fill(cw, viewerHeaderH, viewerSliderW, bodyH, viewerSliderBg)
		fill(cw, viewerHeaderH, 1, bodyH, viewerDividerCol)
		railItems, contentH := v.layoutRail(entries, total)
		v.railMaxScroll = max(0, contentH-bodyH)
		curIdx := number - 1
		if v.railAutoFollow {
			for _, it := range railItems {
				if !it.isHeader && it.idx == curIdx {
					target := it.y - (bodyH-it.h)/2
					v.railScroll = max(0, min(v.railMaxScroll, target))
					break
				}
			}
			v.railAutoFollow = false
		}
		v.railScroll = max(0, min(v.railMaxScroll, v.railScroll))

		clip(cw+1, viewerHeaderH, viewerSliderW-1, bodyH)
		tx := cw + (viewerSliderW-viewerThumbSide)/2
		activeAlbumID := ""
		if v.sample < 0 && curIdx >= 0 && curIdx < len(entries) {
			activeAlbumID = entries[curIdx].albumID
		}
		stickyDate := ""
		for _, it := range railItems {
			ry := viewerHeaderH + it.y - v.railScroll
			if it.isHeader {
				if ry <= viewerHeaderH {
					stickyDate = it.dateLabel
				}
				if ry+it.h < viewerHeaderH || ry > viewerHeaderH+bodyH {
					continue
				}
				fill(cw+1, ry, viewerSliderW-1, it.h, viewerSliderBg)
				center(cw+viewerSliderW/2, ry+it.h/2, 11, it.dateLabel, viewerSubTextCol, 1)
				continue
			}
			// Prefetch thumbs within 2-slot overscan so scrolling feels instant.
			var th *tex
			if ry+it.h >= viewerHeaderH-200 && ry <= viewerHeaderH+bodyH+200 && v.sample < 0 && it.idx < len(entries) {
				th = v.railPreview(entries[it.idx])
			}
			if ry+it.h < viewerHeaderH || ry > viewerHeaderH+bodyH {
				continue
			}
			isActive := it.idx == curIdx
			inActiveAlbum := activeAlbumID != "" && it.entry.albumID == activeAlbumID
			if it.entry.albumID != "" {
				accentBar := uint32(0x4a5568)
				if inActiveAlbum {
					accentBar = theme.accent
				}
				fill(cw+4, ry, 3, viewerThumbSide, accentBar)
			}
			if isActive {
				box(tx-2, ry-2, viewerThumbSide+4, viewerThumbSide+4, 6, white)
			} else if v.hoverKind == "rail" && v.hoverRailIdx == it.idx {
				box(tx-1, ry-1, viewerThumbSide+2, viewerThumbSide+2, 5, 0x8a8f96)
			}
			box(tx, ry, viewerThumbSide, viewerThumbSide, 4, 0x333333)
			if v.sample >= 0 {
				photo(pic(it.idx), tx, ry, viewerThumbSide, viewerThumbSide, 4)
			} else if it.idx < len(entries) {
				if th != nil {
					drawPreviewCoverRounded(th, tx, ry, viewerThumbSide, viewerThumbSide, 4, 4, 4, 4)
				} else if entries[it.idx].isVideo() {
					ico("Video_24_Line", tx+viewerThumbSide/2, ry+viewerThumbSide/2, 22, viewerSubTextCol)
				} else {
					ico("Photo_24_Line", tx+viewerThumbSide/2, ry+viewerThumbSide/2, 22, viewerSubTextCol)
				}
			}
			// Brightness state: active=1.0, same-album=0.8 (alpha 51), other=0.4 (alpha 140; hover=90)
			if !isActive {
				dimA := uint8(140)
				if inActiveAlbum {
					dimA = 51
				} else if v.hoverKind == "rail" && v.hoverRailIdx == it.idx {
					dimA = 90
				}
				tint(tx, ry, viewerThumbSide, viewerThumbSide, 0x000000, dimA)
			}
			// Video badge on rail thumbnail
			if v.sample < 0 && it.idx < len(entries) && entries[it.idx].isVideo() {
				circleAlpha(tx+viewerThumbSide/2-12, ry+viewerThumbSide/2-12, 24, 0x000000, 165)
				ico("Play_24_Filled", tx+viewerThumbSide/2, ry+viewerThumbSide/2, 12, white)
				if c := entries[it.idx].mediaMessage().Card(); c.DurationMS > 0 {
					durStr := clockTime(time.Duration(c.DurationMS) * time.Millisecond)
					dw := width(durStr, 10, 0) + 8
					boxAlpha(tx+viewerThumbSide-dw-3, ry+viewerThumbSide-17, dw, 14, 3, 0x000000, 180)
					center(tx+viewerThumbSide-dw/2-3, ry+viewerThumbSide-10, 10, durStr, white, 0)
				}
			}
		}
		// Sticky date header pinned at top of rail when scrolled past
		if stickyDate != "" && v.railScroll > 8 {
			fill(cw+1, viewerHeaderH, viewerSliderW-1, viewerDateHdrH, viewerSliderBg)
			fill(cw+1, viewerHeaderH+viewerDateHdrH-1, viewerSliderW-1, 1, viewerDividerCol)
			center(cw+viewerSliderW/2, viewerHeaderH+viewerDateHdrH/2, 11, stickyDate, white, 1)
		}
		// Subtle rail scrollbar
		if v.railMaxScroll > 0 && contentH > 0 {
			thumbH := max(24, bodyH*bodyH/contentH)
			thumbY := viewerHeaderH + (bodyH-thumbH)*v.railScroll/v.railMaxScroll
			boxAlpha(W-5, thumbY, 3, thumbH, 2, 0xffffff, 90)
		}
		unclip()
	}

	// Bottom 56px bar (v2 .media-viewer__footer: #333)
	fy := H - viewerFooterH
	fill(0, fy, W, viewerFooterH, viewerFooterBg)
	fill(0, fy, W, 1, viewerDividerCol)

	// Left: 40x40 sender avatar + 14px/600 name + 12px/400 timestamp
	if v.sample < 0 && (v.message.Sender != "" || v.message.At > 0) {
		sx := 16
		senderMaxW := max(60, W*28/100-72)
		if v.message.Sender != "" {
			if photos == nil || groups == nil || !photos.show(groups.senderPhotos[v.message.UID], sx, fy+8, 40) {
				drawFallbackAvatar(v.message.UID, v.message.Sender, sx, fy+8, 40)
			}
			sx += 52
			str(sx, fy+20, 14, trim(v.message.Sender, senderMaxW, 14, 1), white, 1)
		}
		if v.message.At > 0 {
			str(sx, fy+38, 12, time.UnixMilli(v.message.At).Format("15:04  02/01/2006"), viewerSubTextCol, 0)
		}
	}

	// Center: 3-group toolbar with 16px dividers
	acts, dividers := v.layoutFooterCenter(fy)
	for _, dx := range dividers {
		fill(dx, fy+(viewerFooterH-16)/2, 1, 16, viewerGroupSepCol)
	}
	for _, act := range acts {
		if !act.disabled && (act.on || v.hoverKind == "footer" && v.hoverID == act.id) {
			box(act.rect.Min.X, act.rect.Min.Y, act.rect.Dx(), act.rect.Dy(), 6, viewerHoverBg)
		}
		col := uint32(white)
		if act.disabled {
			col = viewerDisabledCol
		}
		ico(act.icon, (act.rect.Min.X+act.rect.Max.X)/2, (act.rect.Min.Y+act.rect.Max.Y)/2, 20, col)
	}

	// Right: [Inline Reaction, Toggle Slider, More_24_Line (...)]
	reactR, sliderR, moreR, hasReact, hasSlider := v.layoutFooterRight(fy, total)
	v.reactBtnRect = reactR
	if hasReact {
		if v.reactPopupOpen || (v.hoverKind == "right" && v.hoverID == "react") {
			box(reactR.Min.X, reactR.Min.Y, reactR.Dx(), reactR.Dy(), 18, viewerHoverBg)
		}
		emojis, count := collectReactionSummary(groups, v.message)
		if len(emojis) > 0 && count > 0 {
			ex := reactR.Min.X + 8
			for _, em := range emojis {
				drawReactionEmojiIcon(em, ex, reactR.Min.Y+(reactR.Dy()-16)/2, 16)
				ex += 18
			}
			str(ex+2, reactR.Min.Y+reactR.Dy()/2, 12, strconv.Itoa(count), white, 1)
		} else {
			drawReactionEmojiIcon("👍", reactR.Min.X+(reactR.Dx()-18)/2, reactR.Min.Y+(reactR.Dy()-18)/2, 18)
		}
	}
	if hasSlider {
		if v.hoverKind == "right" && v.hoverID == "slider" {
			box(sliderR.Min.X, sliderR.Min.Y, sliderR.Dx(), sliderR.Dy(), 6, viewerHoverBg)
		}
		icon := "Sidebar_24_Filled"
		if v.hideSlider {
			icon = "Sidebar_24_Line"
		}
		ico(icon, (sliderR.Min.X+sliderR.Max.X)/2, (sliderR.Min.Y+sliderR.Max.Y)/2, 20, white)
	}
	if v.hoverKind == "right" && v.hoverID == "more" {
		box(moreR.Min.X, moreR.Min.Y, moreR.Dx(), moreR.Dy(), 6, viewerHoverBg)
	}
	ico("More_24_Line", (moreR.Min.X+moreR.Max.X)/2, (moreR.Min.Y+moreR.Max.Y)/2, 20, white)

	// Inline 6-emoji reaction bar above footer
	v.drawInlineReactionPopup(fy)

	// Render any active menu, sheet, modal, toast, or tooltip ON TOP of PTV
	v.drawTopOverlays()
}

func (v *photoViewer) hitRailEntry(x, y int) (int, photoEntry, bool) {
	if v == nil || v.videoFullscreen {
		return -1, photoEntry{}, false
	}
	var entries []photoEntry
	total := 8
	if v.sample < 0 {
		entries, _ = v.neighborEntries()
		total = len(entries)
	}
	cw := v.canvasWidth(total)
	if cw >= W || x < cw || y < viewerHeaderH || y >= H-viewerFooterH {
		return -1, photoEntry{}, false
	}
	railItems, _ := v.layoutRail(entries, total)
	for _, it := range railItems {
		if it.isHeader {
			continue
		}
		ry := viewerHeaderH + it.y - v.railScroll
		if y >= ry && y < ry+it.h {
			if v.sample >= 0 {
				return it.idx, photoEntry{}, true
			}
			if it.idx >= 0 && it.idx < len(entries) {
				return it.idx, entries[it.idx], true
			}
		}
	}
	return -1, photoEntry{}, false
}

func (v *photoViewer) handleVideoScrubAt(x int) {
	if v == nil || v.videoPlayer == nil || v.videoScrubRect.Empty() {
		return
	}
	ratio := float64(x-v.videoScrubRect.Min.X) / float64(max(1, v.videoScrubRect.Dx()))
	v.videoPlayer.scrubToRatio(ratio)
	v.videoControlsAt = viewerNowFn()
}

func (v *photoViewer) handleVideoVolumeAt(y int) {
	if v == nil || v.videoVolPopRect.Empty() {
		return
	}
	trackTop := v.videoVolPopRect.Min.Y + 10
	trackH := max(1, v.videoVolPopRect.Dy()-20)
	pct := 100 - (y-trackTop)*100/trackH
	pct = max(0, min(100, pct))
	if v.videoPlayer != nil {
		v.videoPlayer.setVolume(pct)
	} else {
		viewerVideoVolume = pct
	}
	v.videoControlsAt = viewerNowFn()
}

func (v *photoViewer) click(x, y int, double bool) {
	if v == nil {
		return
	}
	v.mouseX, v.mouseY = x, y
	v.videoControlsAt = viewerNowFn()

	// Forward clicks to any open overlay (confirm modal, OCR dialog, right-click/More menu, Forward chooser, sheet).
	if modalTitle != "" || len(menuItems) > 0 || sheet != nil {
		if overlayClick(x, y) {
			return
		}
	}

	// Inline reaction popup click
	if v.reactPopupOpen {
		pt := image.Pt(x, y)
		for _, eh := range v.reactEmojiHits {
			if x >= eh.x && x < eh.x+eh.w && y >= eh.y && y < eh.y+eh.h {
				sendTimelineReaction(v.message, eh.emoji)
				if slot := conversationSlotForMessage(v.message); slot >= 0 && groups.store != nil && (v.message.ID != "" || v.message.GlobalID != "") {
					tmp := []inbox.Message{v.message}
					groups.store.ApplyChanges(slot, tmp)
					v.message = tmp[0]
				} else {
					v.message.Reaction = eh.emoji
					if eh.emoji == "" {
						v.message.ReactionCount = 0
					} else {
						v.message.ReactionCount++
					}
				}
				v.reactPopupOpen = false
				return
			}
		}
		if !pt.In(v.reactPopupRect) && !pt.In(v.reactBtnRect) {
			v.reactPopupOpen = false
		}
	}

	// Video control bar & volume slider clicks (both normal and fullscreen)
	if v.isVideo() {
		pt := image.Pt(x, y)
		if !v.videoVolPopRect.Empty() && pt.In(v.videoVolPopRect) {
			v.videoVolDragging = true
			v.handleVideoVolumeAt(y)
			return
		}
		if !v.videoBarRect.Empty() && pt.In(v.videoBarRect) {
			switch {
			case pt.In(v.videoPlayBtnRect):
				if v.videoPlayer != nil {
					v.videoPlayer.toggle()
				}
			case pt.In(v.videoScrubRect):
				v.videoScrubbing = true
				v.handleVideoScrubAt(x)
			case pt.In(v.videoVolBtnRect):
				if v.videoPlayer != nil {
					v.videoPlayer.toggleMute()
				} else {
					if viewerVideoVolume > 0 {
						viewerVideoVolume = 0
					} else {
						viewerVideoVolume = 100
					}
				}
			case pt.In(v.videoCaptionBtnRect):
				v.videoCaptionsOn = !v.videoCaptionsOn
			case pt.In(v.videoFullBtnRect):
				v.videoFullscreen = !v.videoFullscreen
			}
			return
		}
		if v.videoFullscreen {
			if double {
				v.videoFullscreen = false
			} else if v.videoPlayer != nil {
				v.videoPlayer.toggle()
			}
			return
		}
	}

	// Top header bar clicks
	if y < viewerHeaderH {
		if x >= W-44 {
			closePhoto()
			return
		}
		if photoViewerDetached() {
			if x >= W-88 && x < W-44 {
				activePaintSub.toggleMaximize()
				return
			}
			if x >= W-132 && x < W-88 {
				activePaintSub.minimize()
				return
			}
			if v.sample < 0 && v.entry.hasDistinctHD() && x >= W-174 && x < W-144 {
				v.toggleHD()
				return
			}
			return
		}
		if v.sample < 0 && v.entry.hasDistinctHD() && x >= W-86 && x < W-56 {
			v.toggleHD()
			return
		}
		return
	}

	var entries []photoEntry
	number, total := v.sample+1, 8
	if v.sample < 0 {
		var i int
		entries, i = v.neighborEntries()
		number, total = i+1, len(entries)
	}
	cw := v.canvasWidth(total)
	bodyH := max(1, H-viewerHeaderH-viewerFooterH)

	// Footer clicks
	fy := H - viewerFooterH
	if y >= fy {
		pt := image.Pt(x, y)
		reactR, sliderR, moreR, hasReact, hasSlider := v.layoutFooterRight(fy, total)
		if pt.In(moreR) {
			showActionForPhotoViewItem(v.entry, moreR.Min.X, fy-4, false)
			return
		}
		if hasSlider && pt.In(sliderR) {
			v.hideSlider = !v.hideSlider
			return
		}
		if hasReact && pt.In(reactR) {
			v.reactPopupOpen = !v.reactPopupOpen
			return
		}
		acts, _ := v.layoutFooterCenter(fy)
		for _, act := range acts {
			if !pt.In(act.rect) {
				continue
			}
			if act.disabled {
				if (act.id == "forward" || act.id == "download" || act.id == "ocr") && v.isBlockSharing() {
					notice("Cuộc trò chuyện này đang bật chặn chia sẻ")
				}
				return
			}
			switch act.id {
			case "forward":
				v.forwardCurrent()
			case "download":
				v.startDownload()
			case "rot_left":
				v.rotateBy(-1)
			case "ocr":
				v.runOCR()
			case "zoom_in":
				v.scale(25, cw/2, viewerHeaderH+bodyH/2)
			case "zoom_out":
				v.scale(-25, cw/2, viewerHeaderH+bodyH/2)
			}
			return
		}
		return
	}

	// Thumbnail slider click
	if cw < W && x >= cw && y >= viewerHeaderH {
		curIdx := number - 1
		if target, entry, ok := v.hitRailEntry(x, y); ok && target != curIdx {
			if v.sample >= 0 {
				gallery = target
				currentPhoto()
			} else {
				v.selectEntryWithFollow(entry, false)
			}
		}
		return
	}

	// Caption expand/collapse toggle click
	if !v.captionToggleRect.Empty() && image.Pt(x, y).In(v.captionToggleRect) {
		v.captionExpanded = !v.captionExpanded
		v.captionScroll = 0
		return
	}
	if !v.captionBoxRect.Empty() && image.Pt(x, y).In(v.captionBoxRect) {
		if !v.captionToggleRect.Empty() {
			v.captionExpanded = !v.captionExpanded
			v.captionScroll = 0
		}
		return
	}

	// Prev / Next circular arrow clicks (exact circle rect match)
	midY := viewerHeaderH + bodyH/2
	half := viewerArrowSz / 2
	if total > 1 && y >= midY-half && y <= midY+half {
		if x >= 18 && x <= 18+viewerArrowSz {
			v.next(-1)
			return
		}
		if x >= cw-18-viewerArrowSz && x <= cw-18 {
			v.next(1)
			return
		}
	}

	if image.Pt(x, y).In(v.retryTarget(cw, bodyH)) {
		v.startFetch()
		return
	}

	// Video canvas click: toggle play/pause (double-click toggles fullscreen)
	if v.isVideo() {
		if !photoViewerDetached() && !v.lastMediaRect.Empty() && !image.Pt(x, y).In(v.lastMediaRect) {
			closePhoto()
			return
		}
		if double {
			v.videoFullscreen = !v.videoFullscreen
		} else if v.videoPlayer != nil {
			v.videoPlayer.toggle()
		}
		return
	}

	if v.failed {
		return
	}
	if v.ocrMouseDown(x, y, double) {
		return
	}
	// Double-click zooms photo
	if double {
		if v.zoom > viewerMinZoom {
			v.reset()
		} else {
			v.scale(100, x, y)
		}
		return
	}

	// Outer backdrop click closes inline PTV when at 100% zoom and clicking empty canvas outside the media rect.
	if !photoViewerDetached() && v.zoom <= viewerMinZoom && !v.lastMediaRect.Empty() && !image.Pt(x, y).In(v.lastMediaRect) {
		closePhoto()
		return
	}

	v.dragging = true
	v.anchorX = x - v.dx
	v.anchorY = y - v.dy
}

func (v *photoViewer) key(code int) {
	v.keyWithMods(code, false, code == 'R')
}

func (v *photoViewer) keyWithMods(code int, ctrl, shift bool) bool {
	if v == nil {
		return false
	}
	v.videoControlsAt = viewerNowFn()

	// Forward keyboard events to open overlays on top of PTV first.
	if modalTitle != "" {
		switch code {
		case 27:
			modalTitle = ""
			modalAction = nil
		case 13:
			if modalAction != nil {
				act := modalAction
				modalTitle = ""
				modalAction = nil
				act()
			} else {
				modalTitle = ""
			}
		case keyUpArrow:
			modalOffset--
		case keyDownArrow:
			modalOffset++
		}
		return true
	}
	if len(menuItems) > 0 {
		if chooser != nil && chooser.key(code, ctrl) {
			return true
		}
		menuKeyHandle(code, ctrl, shift, false)
		return true
	}
	if sheet != nil {
		sheet.key(code, ctrl)
		return true
	}

	if ctrl {
		if v.ocrKeyDown(code) {
			return true
		}
		switch code {
		case 'c', 'C':
			v.copyCurrentImage()
			return true
		case 'w', 'W':
			closePhoto()
			return true
		case keyLeft:
			if v.isVideo() && v.videoPlayer != nil {
				_ = v.videoPlayer.seekBy(-clipSeekStep)
				return true
			}
		case keyRight:
			if v.isVideo() && v.videoPlayer != nil {
				_ = v.videoPlayer.seekBy(clipSeekStep)
				return true
			}
		}
	}

	var total int
	if v.sample >= 0 {
		total = 8
	} else {
		list, _ := v.neighborEntries()
		total = len(list)
	}
	cw := v.canvasWidth(total)
	bodyH := max(1, H-viewerHeaderH-viewerFooterH)

	switch code {
	case 27:
		if v.reactPopupOpen {
			v.reactPopupOpen = false
			return true
		}
		if v.videoFullscreen {
			v.videoFullscreen = false
			return true
		}
		closePhoto()
	case 32:
		if v.isVideo() && v.videoPlayer != nil {
			v.videoPlayer.toggle()
		} else if v.animation != nil {
			v.animation.toggle()
		}
	case keyLeft, keyUpArrow:
		v.next(-1)
	case keyRight, keyDownArrow:
		v.next(1)
	case '+', '=', 1073741911: // + / = / KP_PLUS (centered on canvas cw/2!)
		v.scale(25, cw/2, viewerHeaderH+bodyH/2)
	case '-', 1073741910: // - / KP_MINUS (centered on canvas cw/2!)
		v.scale(-25, cw/2, viewerHeaderH+bodyH/2)
	case '0', 1073741922: // 0 / KP_0
		v.reset()
	case 'r', 'R':
		if shift || code == 'R' {
			v.rotateBy(-1) // Shift+R -> CCW
		} else {
			v.rotateBy(1) // R -> CW
		}
	case 'h', 'H':
		v.toggleHD()
	case 's', 'S':
		v.startDownload()
	case 't', 'T':
		v.hideSlider = !v.hideSlider
	case 'm', 'M':
		if v.isVideo() && v.videoPlayer != nil {
			v.videoPlayer.toggleMute()
		}
	case 'f', 'F':
		if v.isVideo() {
			v.videoFullscreen = !v.videoFullscreen
		}
	case 'c', 'C':
		if v.isVideo() {
			v.videoCaptionsOn = !v.videoCaptionsOn
		}
	case 13:
		if v.isVideo() && v.videoPlayer != nil {
			v.videoPlayer.toggle()
		} else if v.failed && !v.expired {
			v.startFetch()
		}
	default:
		return false
	}
	return true
}

// --- Cross-Wave 6C-1 <-> 6C-3 Contract Helpers ---

// photoViewerKeyWithMods handles all PTV keyboard shortcuts with ctrl/shift modifiers.
func photoViewerKeyWithMods(code int, ctrl, shift bool) bool {
	if !photoOpen() {
		return false
	}
	v := currentPhoto()
	if v == nil {
		return false
	}
	return v.keyWithMods(code, ctrl, shift)
}

// photoViewerWheel scrolls the thumbnail rail when over mx >= cw and zooms the photo when over canvas.
func photoViewerWheel(x, y, dy int) bool {
	if !photoOpen() || dy == 0 {
		return false
	}
	if modalTitle != "" {
		modalOffset -= 3 * dy
		return true
	}
	if len(menuItems) > 0 {
		if chooser != nil {
			chooser.start -= dy * 3
			chooser.show()
			return true
		}
		return menuWheelScroll(x, y, dy)
	}
	v := currentPhoto()
	if v == nil {
		return false
	}
	var entries []photoEntry
	total := 8
	if v.sample < 0 {
		entries, _ = v.neighborEntries()
		total = len(entries)
	}
	cw := v.canvasWidth(total)
	bodyH := max(1, H-viewerHeaderH-viewerFooterH)

	// Mouse over right thumbnail rail -> scroll thumbnails (NEVER zoom photo!).
	if !v.videoFullscreen && cw < W && x >= cw && y >= viewerHeaderH && y < H-viewerFooterH {
		_, contentH := v.layoutRail(entries, total)
		v.railMaxScroll = max(0, contentH-bodyH)
		v.railAutoFollow = false
		v.railScroll = max(0, min(v.railMaxScroll, v.railScroll-dy*48))
		if v.railScroll <= 100 {
			v.maybeLoadMore()
		}
		return true
	}

	// Mouse over expanded caption -> scroll caption lines.
	if v.captionExpanded && v.captionMaxScroll > 0 && image.Pt(x, y).In(v.captionBoxRect) {
		v.captionScroll = max(0, min(v.captionMaxScroll, v.captionScroll-dy))
		return true
	}

	// Over main canvas -> zoom photo (no-op for video).
	if !v.isVideo() && y >= viewerHeaderH && y < H-viewerFooterH {
		v.scale(dy*25, x, y)
		return true
	}
	return false
}

// photoViewerRightClick opens showActionForPhotoViewItem on the main canvas or a rail thumbnail.
func photoViewerRightClick(x, y int) bool {
	if !photoOpen() {
		return false
	}
	if modalTitle != "" {
		return false
	}
	if len(menuItems) > 0 && menuPointInAnyLevel(x, y) {
		closeMenu()
		return true
	}
	v := currentPhoto()
	if v == nil {
		return false
	}
	v.reactPopupOpen = false
	// Rail thumbnail right-click targets that specific entry.
	if idx, entry, ok := v.hitRailEntry(x, y); ok {
		if v.sample >= 0 {
			showActionForPhotoViewItem(photoEntry{message: inbox.Message{Image: idx + 1}}, x, y, false)
		} else {
			showActionForPhotoViewItem(entry, x, y, false)
		}
		return true
	}
	// Main canvas right-click targets current item.
	if y >= viewerHeaderH && y < H-viewerFooterH {
		if v.ocrContextMenu(x, y) {
			return true
		}
		showActionForPhotoViewItem(v.entry, x, y, true)
		return true
	}
	return false
}

// photoViewerHover updates close/footer/rail/video hover states, tooltips, and video control auto-hide timer.
func photoViewerHover(x, y int) bool {
	if !photoOpen() {
		return false
	}
	if len(menuItems) > 0 {
		return menuHoverMotion(x, y)
	}
	v := currentPhoto()
	if v == nil {
		return false
	}
	changed := false
	v.mouseX, v.mouseY = x, y

	if v.isVideo() {
		wasHidden := v.videoControlsHidden
		v.videoControlsAt = viewerNowFn()
		v.videoControlsHidden = false
		if wasHidden {
			changed = true
		}
		if v.videoScrubbing {
			v.handleVideoScrubAt(x)
			return true
		}
		if v.videoVolDragging {
			v.handleVideoVolumeAt(y)
			return true
		}
	}

	prevKind, prevID, prevRail := v.hoverKind, v.hoverID, v.hoverRailIdx
	prevVolHover := v.videoVolHover
	v.hoverKind, v.hoverID, v.hoverRailIdx = "", "", -1
	v.lastTooltipText = ""
	v.lastTooltipRect = image.Rectangle{}

	var total int
	if v.sample >= 0 {
		total = 8
	} else {
		list, _ := v.neighborEntries()
		total = len(list)
	}
	cw := v.canvasWidth(total)
	bodyH := max(1, H-viewerHeaderH-viewerFooterH)
	fy := H - viewerFooterH
	pt := image.Pt(x, y)

	if v.isVideo() {
		volZone := !v.videoVolBtnRect.Empty() && pt.In(v.videoVolBtnRect)
		if !volZone && v.videoVolHover && !v.videoVolPopRect.Empty() {
			bridge := v.videoVolPopRect.Union(v.videoVolBtnRect)
			volZone = pt.In(bridge)
		}
		v.videoVolHover = volZone
		switch {
		case !v.videoPlayBtnRect.Empty() && pt.In(v.videoPlayBtnRect):
			v.hoverKind, v.hoverID = "video", "play"
		case !v.videoScrubRect.Empty() && pt.In(v.videoScrubRect):
			v.hoverKind, v.hoverID = "video", "scrub"
		case volZone:
			v.hoverKind, v.hoverID = "video", "vol"
		case !v.videoCaptionBtnRect.Empty() && pt.In(v.videoCaptionBtnRect):
			v.hoverKind, v.hoverID = "video", "caption"
			v.lastTooltipText, v.lastTooltipRect = "Phụ đề (C)", v.videoCaptionBtnRect
		case !v.videoFullBtnRect.Empty() && pt.In(v.videoFullBtnRect):
			v.hoverKind, v.hoverID = "video", "fullscreen"
			v.lastTooltipText, v.lastTooltipRect = "Toàn màn hình (F)", v.videoFullBtnRect
		}
	}

	if v.hoverKind == "" && !v.videoFullscreen {
		switch {
		case y < viewerHeaderH && x >= W-44:
			v.hoverKind = "close"
			v.lastTooltipText = "Đóng (Esc)"
			v.lastTooltipRect = image.Rect(W-44, 0, W, viewerHeaderH)
		case photoViewerDetached() && y < viewerHeaderH && x >= W-88 && x < W-44:
			v.hoverKind = "max"
			if activePaintSub != nil && activePaintSub.maximized {
				v.lastTooltipText = "Khôi phục"
			} else {
				v.lastTooltipText = "Phóng to"
			}
			v.lastTooltipRect = image.Rect(W-88, 0, W-44, viewerHeaderH)
		case photoViewerDetached() && y < viewerHeaderH && x >= W-132 && x < W-88:
			v.hoverKind = "min"
			v.lastTooltipText = "Thu nhỏ"
			v.lastTooltipRect = image.Rect(W-132, 0, W-88, viewerHeaderH)
		case y >= fy:
			reactR, sliderR, moreR, hasReact, hasSlider := v.layoutFooterRight(fy, total)
			switch {
			case pt.In(moreR):
				v.hoverKind, v.hoverID = "right", "more"
				v.lastTooltipText, v.lastTooltipRect = "Tùy chọn thêm", moreR
			case hasSlider && pt.In(sliderR):
				v.hoverKind, v.hoverID = "right", "slider"
				v.lastTooltipText, v.lastTooltipRect = "Ẩn/Hiện danh sách (T)", sliderR
			case hasReact && pt.In(reactR):
				v.hoverKind, v.hoverID = "right", "react"
				v.lastTooltipText, v.lastTooltipRect = "Thả cảm xúc", reactR
			default:
				acts, _ := v.layoutFooterCenter(fy)
				for _, act := range acts {
					if pt.In(act.rect) {
						v.hoverKind, v.hoverID = "footer", act.id
						v.lastTooltipText, v.lastTooltipRect = act.tooltip, act.rect
						break
					}
				}
			}
		case cw < W && x >= cw && y >= viewerHeaderH:
			if idx, _, ok := v.hitRailEntry(x, y); ok {
				v.hoverKind, v.hoverRailIdx = "rail", idx
			}
		case total > 1:
			midY := viewerHeaderH + bodyH/2
			half := viewerArrowSz / 2
			if y >= midY-half && y <= midY+half {
				if x >= 18 && x <= 18+viewerArrowSz {
					v.hoverKind = "prev"
				} else if x >= cw-18-viewerArrowSz && x <= cw-18 {
					v.hoverKind = "next"
				}
			}
		}
	}

	if v.ocrHover(pt, cw) {
		changed = true
	}
	if v.hoverKind == "" && pt.In(v.retryTarget(cw, bodyH)) && !pt.In(v.captionBoxRect) {
		v.hoverKind = "retry"
		v.lastTooltipText = "Thử lại"
		v.lastTooltipRect = image.Rect(cw/2-22, viewerHeaderH+bodyH/2-22, cw/2+22, viewerHeaderH+bodyH/2+22)
	}
	if v.reactPopupOpen && pt.In(v.reactPopupRect) {
		changed = true
	}
	if v.hoverKind != prevKind || v.hoverID != prevID || v.hoverRailIdx != prevRail || v.videoVolHover != prevVolHover {
		changed = true
	}
	return changed
}

// photoViewerMotion handles pointer motion with left-button drag (photo pan, video scrub, volume drag) plus hover.
func photoViewerMotion(x, y int, leftDown bool) bool {
	if !photoOpen() {
		return false
	}
	v := currentPhoto()
	if v == nil {
		return false
	}
	if v.ocrMotion(x, y, leftDown) {
		return true
	}
	if !leftDown {
		v.dragging = false
		v.videoScrubbing = false
		v.videoVolDragging = false
	} else {
		if v.videoScrubbing {
			v.handleVideoScrubAt(x)
			return true
		}
		if v.videoVolDragging {
			v.handleVideoVolumeAt(y)
			return true
		}
		if v.dragging {
			v.dx, v.dy = x-v.anchorX, y-v.anchorY
			return true
		}
	}
	return photoViewerHover(x, y)
}

// photoViewerMouseUp clears active drag/scrub/volume-drag state in PTV.
func photoViewerMouseUp() bool {
	if viewer == nil {
		return false
	}
	was := viewer.ocrMouseUp() || viewer.dragging || viewer.videoScrubbing || viewer.videoVolDragging
	viewer.dragging = false
	viewer.videoScrubbing = false
	viewer.videoVolDragging = false
	return was
}
