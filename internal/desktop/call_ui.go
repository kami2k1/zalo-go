package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"time"
	"weak"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"golang.org/x/image/font"
	"zalo-go/internal/inbox"
)

// Exact Real Zalo PC (ZaloCall.exe v26.10.20) Call UI color & layout palette:
// #1A1A1A stage base, #0A0A0A 50px bottom bar, #000000 after-call bar,
// #3989FF ZCalleeWindow incoming blue, #EF4E49 / #782529 End Call,
// #00C578 / #0A5E41 Accept / Call Back, #DB342E muted slash,
// #15A85F / #42D58C / #FFFFFF / #F5A623 signal-colored timer, #FBA94A gold shield.
const (
	callWinScrim        = 0x0b0e11
	callWinChrome       = 0x1a1a1a
	callWinBorder       = 0x2f333a
	callWinStage        = 0x1a1a1a
	callWinBottomBar    = 0x0a0a0a
	callWinAfterBar     = 0x000000
	callWinTile         = 0x23252a
	callWinDock         = 0x26292e
	callWinTileRing     = 0x42d58c
	callWinBtnBG        = 0x32363d
	callWinBtnOffBG     = 0xffffff
	callWinBtnOffFG     = 0x1f1f1f
	callWinCapsuleHover = 0x646464
	callWinEndRed       = 0xef4e49
	callWinEndRedHover  = 0x782529
	callWinSlashRed     = 0xdb342e
	callWinGreen        = 0x00c578
	callWinGreenHover   = 0x0a5e41
	callWinSignalGood   = 0x15a85f
	callWinSignalGroup  = 0x42d58c
	callWinGreenDark    = 0x1a4d2e
	callWinAmber        = 0xf5a623
	callWinAmberDark    = 0x473415
	callWinShieldGold   = 0xfba94a
	callWinIncomingBlue = 0x3989ff
	callWinBlue         = 0x005ae0
	callWinText         = 0xffffff
	callWinSub          = 0xc8d0da
	callWinMutedText    = 0x738296
	callBottomBarH      = 50
	callHistoryCap      = 250
)

// This is a local call log. It is stored alongside the account's encrypted
// organizer and never contains packets, media or signaling details.
type callLogEntry struct {
	Thread                  model.ID
	Name, Direction, Result string
	Video                   bool
	When                    int64
	Seconds                 int
	CallID                  int    `json:"CallID,omitempty"`
	Group                   bool   `json:"Group,omitempty"`
	Participants            int    `json:"Participants,omitempty"`
	Reason                  string `json:"Reason,omitempty"`
}

// callCardPresentation mirrors original Zalo PC's `.call-msg` / `r6Qt` timeline call card model (F-053).
type callCardPresentation struct {
	Title         string
	Subtitle      string
	Icon          string
	AssetName     string // exact upstream pc-dist/assets/call-*.svg basename
	Danger        bool
	CanCallback   bool
	CallbackLabel string
	Video         bool
	Group         bool
	Missed        bool
	Direction     string
	DurationSec   int64
}

func addCallLog(v callLogEntry) {
	if groups == nil || v.Thread == "" || exitRequested {
		return
	}
	if v.When == 0 {
		v.When = time.Now().UnixMilli()
	}
	o := personal()
	if len(o.Calls) >= callHistoryCap {
		o.Calls = o.Calls[:callHistoryCap-1]
	}
	o.Calls = append(o.Calls, callLogEntry{})
	copy(o.Calls[1:], o.Calls[:len(o.Calls)-1])
	o.Calls[0] = v
	o.save()
}

func deleteCallLog(target callLogEntry) bool {
	if groups == nil {
		return false
	}
	o := personal()
	if k := slices.Index(o.Calls, target); k >= 0 {
		o.Calls = slices.Delete(o.Calls, k, k+1)
		o.save()
		return true
	}
	return false
}

func clearCallHistory() bool {
	if groups == nil {
		return false
	}
	o := personal()
	if len(o.Calls) == 0 {
		return false
	}
	o.Calls = nil
	o.save()
	return true
}

func isMissedCallLog(v callLogEntry) bool {
	if v.Result == "Gọi nhỡ" || v.Reason == "missed" {
		return true
	}
	return v.Direction == "Cuộc gọi đến" && v.Seconds == 0 && (v.Reason == "timeout" || v.Reason == "canceled" || v.Reason == "busy")
}

func countMissedCalls() int {
	if groups == nil {
		return 0
	}
	n := 0
	for _, v := range personal().Calls {
		if isMissedCallLog(v) {
			n++
		}
	}
	return n
}

func callHistoryEntries(missedOnly bool, query string) []callLogEntry {
	if groups == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	rows := personal().Calls
	out := make([]callLogEntry, 0, len(rows))
	for _, v := range rows {
		if missedOnly && !isMissedCallLog(v) {
			continue
		}
		if q != "" {
			when := time.UnixMilli(v.When).Format("15:04 02/01/2006")
			hay := strings.ToLower(v.Name + " " + v.Direction + " " + v.Result + " " + when)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, v)
	}
	return out
}

func callHistoryForThread(thread model.ID) []callLogEntry {
	if groups == nil || thread == "" {
		return nil
	}
	clean := thread.StripGroupPrefix()
	var out []callLogEntry
	for _, v := range personal().Calls {
		if v.Thread == thread || v.Thread.StripGroupPrefix() == clean ||
			strings.TrimPrefix(string(v.Thread), "u") == strings.TrimPrefix(string(thread), "u") {
			out = append(out, v)
		}
	}
	return out
}

// formatCallDurationVN matches original Zalo PC's `b(e)` in compact-app-pc.pretty.js:99609.
func formatCallDurationVN(sec int) string {
	if sec < 0 {
		sec = 0
	}
	s := sec % 60
	m := (sec / 60) % 60
	h := sec / 3600
	out := fmt.Sprintf("%d phút %d giây", m, s)
	if h > 0 {
		out = fmt.Sprintf("%d giờ %s", h, out)
	}
	return out
}

func callCardAssetName(incoming, missed, rejected, video bool) string {
	return callCardAssetNameWithRead(incoming, missed, rejected, video, false)
}

func callCardAssetNameWithRead(incoming, missed, rejected, video, grayscale bool) string {
	media := "audio"
	if video {
		media = "video"
	}
	if rejected {
		return "call-rejected-" + media
	}
	if incoming {
		if missed {
			if grayscale {
				return "call-incoming-missed-" + media + "-grayscale"
			}
			return "call-incoming-missed-" + media
		}
		return "call-incoming-" + media
	}
	if missed {
		return "call-outgoing-missed-" + media
	}
	return "call-outgoing-" + media
}

// callCardFromLog builds the exact Zalo PC timeline call card presentation (F-053) from a local log entry.
func callCardFromLog(e callLogEntry) callCardPresentation {
	incoming := e.Direction == "Cuộc gọi đến"
	missed := isMissedCallLog(e)
	rejected := e.Reason == "rejected" || e.Result == "Đã từ chối" || e.Result == "Bạn đã từ chối" || e.Result == "Người nhận từ chối"
	pres := callCardPresentation{
		Video:         e.Video,
		Group:         e.Group,
		Missed:        missed,
		AssetName:     callCardAssetName(incoming, missed || e.Seconds == 0 && e.Reason != "normal", rejected, e.Video),
		Direction:     "outgoing",
		DurationSec:   int64(e.Seconds),
		CanCallback:   e.Thread != "",
		CallbackLabel: "GỌI LẠI",
	}
	if incoming {
		pres.Direction = "incoming"
	}
	if missed {
		pres.Direction = "missed"
	}

	if e.Group {
		if e.Video {
			pres.Title = "Cuộc gọi video nhóm"
		} else {
			pres.Title = "Cuộc gọi nhóm"
		}
		if missed && incoming {
			pres.Title = "Bạn bị nhỡ cuộc gọi nhóm"
			pres.Danger = true
		}
		if e.Seconds > 0 {
			pres.Subtitle = formatCallDurationVN(e.Seconds)
			if e.Participants > 1 {
				pres.Subtitle += fmt.Sprintf(" · %d người", e.Participants)
			}
		} else if e.Result != "" {
			pres.Subtitle = e.Result
		} else if e.Video {
			pres.Subtitle = "Cuộc gọi video"
		} else {
			pres.Subtitle = "Cuộc gọi thoại"
		}
		pres.Icon = "Group_24_Line"
		if pres.Danger {
			pres.Icon = "chat_bubble_icon_misscall"
		}
		return pres
	}

	// Exact Zalo PC 1-1 call card titles & subtitles from module r6Qt / lang-vi.
	if !incoming {
		switch {
		case e.Seconds > 0:
			if e.Video {
				pres.Title = "Cuộc gọi video đi"
			} else {
				pres.Title = "Cuộc gọi thoại đi"
			}
			pres.Subtitle = formatCallDurationVN(e.Seconds)
			pres.Icon = "chat_bubble_icon_call_outgoing"
		case e.Reason == "busy" || e.Result == "Người nhận bận":
			pres.Title = "Người nhận bận"
			pres.Subtitle = callMediaTypeLabel(e.Video)
			pres.Icon = "chat_bubble_icon_call_outgoing"
		case e.Reason == "rejected" || e.Result == "Người nhận từ chối":
			pres.Title = "Người nhận từ chối"
			pres.Subtitle = callMediaTypeLabel(e.Video)
			pres.Icon = "chat_bubble_icon_call_outgoing"
		case e.Reason == "canceled" || e.Result == "Bạn đã hủy":
			pres.Title = "Bạn đã hủy"
			pres.Subtitle = callMediaTypeLabel(e.Video)
			pres.Icon = "chat_bubble_icon_call_outgoing"
		case e.Reason == "timeout" || e.Reason == "missed" || e.Result == "Không trả lời" || e.Result == "Không có người trả lời" || e.Result == "Gọi nhỡ":
			if e.Video {
				pres.Title = "Cuộc gọi video đi"
			} else {
				pres.Title = "Cuộc gọi thoại đi"
			}
			pres.Subtitle = formatCallDurationVN(0)
			pres.Icon = "chat_bubble_icon_call_outgoing"
		default:
			if e.Video {
				pres.Title = "Cuộc gọi video đi"
			} else {
				pres.Title = "Cuộc gọi thoại đi"
			}
			if e.Result != "" && e.Result != "Gọi nhỡ" {
				pres.Subtitle = e.Result
			} else {
				pres.Subtitle = formatCallDurationVN(0)
			}
			pres.Icon = "chat_bubble_icon_call_outgoing"
		}
		return pres
	}

	// Incoming 1-1 call card
	switch {
	case e.Seconds > 0:
		if e.Video {
			pres.Title = "Cuộc gọi video đến"
		} else {
			pres.Title = "Cuộc gọi thoại đến"
		}
		pres.Subtitle = formatCallDurationVN(e.Seconds)
		pres.Icon = "chat_bubble_icon_call_incoming"
	case e.Reason == "rejected" || e.Result == "Đã từ chối" || e.Result == "Bạn đã từ chối":
		pres.Title = "Bạn đã từ chối"
		pres.Subtitle = callMediaTypeLabel(e.Video)
		pres.Icon = "chat_bubble_icon_call_incoming"
		pres.Danger = true
	case missed:
		pres.Title = "Bạn bị nhỡ"
		pres.Subtitle = callMediaTypeLabel(e.Video)
		pres.Icon = "chat_bubble_icon_misscall"
		pres.Danger = true
	default:
		if e.Video {
			pres.Title = "Cuộc gọi video đến"
		} else {
			pres.Title = "Cuộc gọi thoại đến"
		}
		if e.Result != "" {
			pres.Subtitle = e.Result
		} else {
			pres.Subtitle = callMediaTypeLabel(e.Video)
		}
		pres.Icon = "chat_bubble_icon_call_incoming"
	}
	return pres
}

func callMediaTypeLabel(video bool) string {
	if video {
		return "Cuộc gọi video"
	}
	return "Cuộc gọi thoại"
}

// callCardFromInbox converts an inbox.CallCard (parsed from wire/archived messages)
// into exact Zalo PC timeline call card presentation fields (F-053 / CL-01..06).
func callCardFromInbox(c *inbox.CallCard, self bool) callCardPresentation {
	if c == nil {
		return callCardPresentation{
			Title:         "Cuộc gọi thoại",
			Subtitle:      "Cuộc gọi thoại",
			Icon:          "chat_bubble_icon_call_outgoing",
			AssetName:     "call-outgoing-audio",
			CanCallback:   true,
			CallbackLabel: "GỌI LẠI",
		}
	}
	video := c.CallType == "video" || c.CallType == "group_video"
	incoming := true
	if self || c.Direction == "outgoing" || c.Action == "recommened.calling" {
		incoming = false
	}
	entry := callLogEntry{
		Thread:    "card",
		Video:     video,
		Group:     c.GroupCall,
		Seconds:   int(c.DurationSec),
		Direction: "Cuộc gọi đến",
	}
	if !incoming {
		entry.Direction = "Cuộc gọi đi"
	}
	rejected := false
	switch c.Reason {
	case 1:
		entry.Reason = "busy"
		if !incoming {
			entry.Result = "Người nhận bận"
		} else {
			entry.Result = "Gọi nhỡ"
		}
	case 2:
		entry.Reason = "timeout"
		if incoming {
			entry.Result = "Gọi nhỡ"
		} else {
			entry.Result = "Không trả lời"
		}
	case 3:
		entry.Reason = "rejected"
		rejected = true
		if incoming {
			entry.Result = "Bạn đã từ chối"
		} else {
			entry.Result = "Người nhận từ chối"
		}
	case 4, 5:
		entry.Reason = "canceled"
		if incoming {
			entry.Result = "Gọi nhỡ"
		} else {
			entry.Result = "Bạn đã hủy"
		}
	}
	if entry.Reason == "" {
		switch strings.ToLower(c.Direction) {
		case "rejected":
			entry.Reason = "rejected"
			rejected = true
			if incoming {
				entry.Result = "Bạn đã từ chối"
			} else {
				entry.Result = "Người nhận từ chối"
			}
		case "cancelled", "canceled":
			entry.Reason = "canceled"
			if incoming {
				entry.Result = "Gọi nhỡ"
			} else {
				entry.Result = "Bạn đã hủy"
			}
		}
	}
	if c.DurationSec > 0 && !rejected {
		entry.Result = "Đã kết nối"
		if entry.Reason == "" {
			entry.Reason = "normal"
		}
	} else if entry.Reason == "" && (c.Missed || c.Direction == "missed" || c.Action == "recommened.misscall") {
		entry.Result = "Gọi nhỡ"
		entry.Reason = "missed"
	}

	pres := callCardFromLog(entry)
	// Red title strictly for incoming callee missed calls — never outgoing!
	if !incoming {
		pres.Danger = false
	}
	// Select grayscale missed SVG variant when the incoming missed call is already read.
	if incoming && pres.Missed && !rejected && c.Read {
		pres.AssetName = callCardAssetNameWithRead(true, true, false, video, true)
	}
	// Respect wire isEnableCallback flag (default true unless explicitly false).
	pres.CanCallback = c.EnableCallback
	if !pres.CanCallback {
		pres.CallbackLabel = ""
	}
	return pres
}

// callLogToInboxMessage creates a canonical F-053 timeline call message payload matching
// Zalo PC's generateCallMsgTemplate and inbox.parseCallCard.
func callLogToInboxMessage(e callLogEntry) inbox.Message {
	incoming := e.Direction == "Cuộc gọi đến"
	missed := isMissedCallLog(e)
	action := "recommened.calling"
	if missed {
		action = "recommened.misscall"
	} else if incoming {
		action = "recommened.receivecall"
	} else if e.Seconds > 0 {
		action = "recommened.calltime"
	}
	reasonCode := 0
	switch e.Reason {
	case "busy":
		reasonCode = 1
	case "timeout":
		reasonCode = 2
	case "rejected":
		reasonCode = 3
	case "canceled":
		reasonCode = 4
	}
	callTypeNum := 0
	if e.Video {
		callTypeNum = 1
	}
	paramsObj := map[string]any{
		"callId":           e.CallID,
		"duration":         e.Seconds,
		"durationSec":      e.Seconds,
		"calltype":         callTypeNum,
		"callType":         map[bool]string{true: "video", false: "voice"}[e.Video],
		"direction":        map[bool]string{true: "incoming", false: "outgoing"}[incoming],
		"isVideo":          e.Video,
		"isGroupCall":      e.Group,
		"isCaller":         !incoming,
		"missed":           missed,
		"reason":           reasonCode,
		"isEnableCallback": 1,
	}
	paramsRaw, _ := json.Marshal(paramsObj)
	pres := callCardFromLog(e)
	payloadObj := map[string]any{
		"action":      action,
		"title":       pres.Title,
		"description": pres.Subtitle,
		"duration":    e.Seconds,
		"params":      string(paramsRaw),
	}
	payloadRaw, _ := json.Marshal(payloadObj)
	extraRaw, _ := json.Marshal(inbox.Extra{
		Type:    inbox.MsgTypeCall,
		Payload: payloadRaw,
	})
	when := e.When
	if when == 0 {
		when = time.Now().UnixMilli()
	}
	return inbox.Message{
		ID:       fmt.Sprintf("call-%d-%d", e.CallID, when),
		ThreadID: e.Thread.String(),
		At:       when,
		Self:     !incoming,
		Sender:   e.Name,
		Text:     pres.Title,
		Extra:    string(extraRaw),
	}
}

func redialFromCallCard(thread model.ID, video bool) bool {
	if groups == nil || thread == "" {
		return false
	}
	i := callSlot(thread)
	if i < 0 {
		clean := strings.TrimPrefix(string(thread), "u")
		if i = callSlot("u" + model.ID(clean)); i < 0 {
			i = callSlot(model.ID(clean))
		}
	}
	if i < 0 || i >= len(groups.rows) || groups.rows[i].Left {
		return false
	}
	launchCall(i, video)
	return true
}

func callSlot(id model.ID) int {
	if groups == nil {
		return -1
	}
	for i, r := range groups.rows {
		if r.ID == id {
			return i
		}
	}
	return -1
}

func (o *callOffer) log(result string) {
	reason := callEndMissed
	if result == "Đã từ chối" {
		reason = callEndRejected
	}
	o.logWithReason(result, reason)
}

func (o *callOffer) logWithReason(result string, reason callEndReason) {
	if o == nil || o.call == nil || o.logged {
		return
	}
	o.logged = true
	when := o.started.UnixMilli()
	if when <= 0 {
		when = o.until.Add(-callOfferTimeout).UnixMilli()
	}
	if o.call.IsGroup {
		gid := o.groupID
		if gid == "" {
			gid = "u" + o.call.CallerID
		}
		name := resolveGroupName(o.groupID, o.groupName)
		addCallLog(callLogEntry{
			Thread:       gid,
			Name:         name,
			Direction:    "Cuộc gọi đến",
			Result:       result,
			Video:        o.call.IsVideo,
			When:         when,
			CallID:       o.call.CallID,
			Group:        true,
			Participants: len(o.participants) + 1,
			Reason:       reason.key(),
		})
		return
	}
	id := "u" + o.call.CallerID
	name := "Người dùng Zalo"
	if i := callSlot(id); i >= 0 && i < len(people) {
		name = people[i].name
	}
	addCallLog(callLogEntry{
		Thread:    id,
		Name:      name,
		Direction: "Cuộc gọi đến",
		Result:    result,
		Video:     o.call.IsVideo,
		When:      when,
		CallID:    o.call.CallID,
		Reason:    reason.key(),
	})
}

func (a *callState) finishLog() {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.logged {
		a.mu.Unlock()
		return
	}
	a.logged = true
	since := a.since
	status := a.status
	reason := a.endReason
	incoming := a.incoming
	thread := a.thread
	name := a.name
	video := a.video
	started := a.started
	cid := a.callID
	isGroup := a.isGroup
	pCount := len(a.participants)
	a.mu.Unlock()

	if a.bridge != nil {
		a.bridge.surface.destroy()
		a.bridge.selfSurface.destroy()
		a.bridge.screenSurface.destroy()
	}

	result := "Không kết nối"
	duration := 0
	if !since.IsZero() {
		result = "Đã kết nối"
		duration = max(1, int(time.Since(since).Seconds()))
	} else {
		switch reason {
		case callEndBusy:
			result = "Người nhận bận"
		case callEndRejected:
			if incoming {
				result = "Đã từ chối"
			} else {
				result = "Người nhận từ chối"
			}
		case callEndCanceled:
			if incoming {
				result = "Gọi nhỡ"
			} else {
				result = "Bạn đã hủy"
			}
		case callEndTimeout:
			if incoming {
				result = "Gọi nhỡ"
			} else {
				result = "Không trả lời"
			}
		case callEndMissed:
			result = "Gọi nhỡ"
		case callEndDisconnected:
			result = "Mất kết nối"
		case callEndDeviceError:
			result = "Lỗi thiết bị"
		case callEndHostEnded:
			result = "Người tổ chức đã kết thúc"
		case callEndKicked:
			result = "Đã bị mời khỏi cuộc gọi"
		default:
			if status == "Không có người trả lời" {
				result = "Không trả lời"
			}
		}
	}
	direction := "Cuộc gọi đi"
	if incoming {
		direction = "Cuộc gọi đến"
	}
	addCallLog(callLogEntry{
		Thread:       thread,
		Name:         name,
		Direction:    direction,
		Result:       result,
		Video:        video,
		When:         started.UnixMilli(),
		Seconds:      duration,
		CallID:       cid,
		Group:        isGroup,
		Participants: pCount,
		Reason:       reason.key(),
	})
}

func callHistory() { showCalls(false) }

func showCalls(missed bool) {
	d := newSheet("Lịch sử cuộc gọi", nil)
	d.hint, d.search = "Tìm theo tên hoặc ngày", true
	missedCount := countMissedCalls()
	missedTab := "Cuộc gọi nhỡ"
	if missedCount > 0 {
		missedTab = fmt.Sprintf("Cuộc gọi nhỡ (%d)", missedCount)
	}
	d.tabs = []string{"Tất cả", missedTab}
	if missed {
		d.activeTab = 1
	} else {
		d.activeTab = 0
	}
	d.onTab = func(tab int) { showCalls(tab == 1) }
	rows := callHistoryEntries(missed, "")
	for _, entry := range rows {
		v := entry
		pres := callCardFromLog(v)
		detail := time.UnixMilli(v.When).Format("15:04 · 02/01/2006") + " · " + pres.Title
		if v.Seconds > 0 {
			detail += " · " + clockTime(time.Duration(v.Seconds)*time.Second)
		} else if pres.Subtitle != "" && pres.Subtitle != pres.Title {
			detail += " · " + pres.Subtitle
		}
		if v.Group && v.Participants > 1 {
			detail += fmt.Sprintf(" · %d người", v.Participants)
		}
		icon := "Call-To"
		if v.Direction == "Cuộc gọi đến" {
			icon = "Call-Receive"
		}
		if v.Video {
			icon = "Video_24_Line"
		}
		if v.Group {
			icon = "Group_24_Line"
		}
		if pres.Danger {
			icon = "Miss-Call"
		}
		d.rows = append(d.rows, sheetRow{
			icon:   icon,
			title:  v.Name,
			detail: detail,
			danger: pres.Danger,
			pick: func() {
				x := newSheet(v.Name, func() { showCalls(missed) })
				x.add(icon, pres.Title, detail, nil)
				open := func(call bool, forceVideo bool) {
					i := callSlot(v.Thread)
					if i < 0 && online != nil && strings.HasPrefix(string(v.Thread), "u") {
						groups.store.Describe(v.Thread, v.Name, 0)
						groups.refresh()
						i = callSlot(v.Thread)
					}
					if i < 0 || groups.rows[i].Left {
						x.status = "Hội thoại không còn khả dụng"
						return
					}
					if call {
						launchCall(i, forceVideo)
					} else {
						dismissSheet()
						focusConversation(i)
					}
				}
				x.add("outline-call", "Gọi lại", callMediaTypeLabel(v.Video), func() { open(true, v.Video) })
				if !v.Video {
					x.add("icon-outline-video", "Gọi video", "", func() { open(true, true) })
				} else {
					x.add("outline-call", "Gọi thoại", "", func() { open(true, false) })
				}
				x.add("tab-msg-act", "Nhắn tin", "", func() { open(false, false) })
				x.remove("Xóa khỏi lịch sử", func() {
					confirm("Xóa lịch sử", "Chỉ xóa bản ghi này trên máy?", func() {
						deleteCallLog(v)
						showCalls(missed)
					})
				})
			},
		})
	}
	if len(rows) > 0 {
		d.remove("Xóa toàn bộ lịch sử cuộc gọi", func() {
			confirm("Xóa lịch sử cuộc gọi", "Xóa tất cả bản ghi cuộc gọi lưu trên máy?", func() {
				clearCallHistory()
				showCalls(missed)
			})
		})
	} else {
		emptyMsg := "Chưa có cuộc gọi"
		if missed {
			emptyMsg = "Không có cuộc gọi nhỡ"
		}
		d.add("outline-call", emptyMsg, "", nil)
	}
}

func (a *callState) markDirty() {
	if callSubWin != nil && !callSubWin.closing {
		callSubWin.dirty = true
	}
	wakeUI()
}

func (a *callState) muteMic() {
	if a == nil || a.bridge == nil {
		return
	}
	a.mu.Lock()
	next := !a.bridge.muted.Load()
	if a.phase == callEnded || a.released.Load() || !next && a.mediaHeldLocked() {
		a.mu.Unlock()
		return
	}
	a.bridge.muted.Store(next)
	if a.mediaHeldLocked() && next {
		a.preHoldMuted = true
	}
	if p := a.findParticipantLocked(a.selfID); p != nil {
		p.MicMuted = next
	}
	a.mu.Unlock()
	a.sendLocalMediaState()
	a.update()
	a.markDirty()
}

func (a *callState) mediaHeldLocked() bool {
	return a.localHold || a.remoteHold || a.phase == callHeld
}

func (a *callState) canEnableCameraLocked(version uint64) bool {
	return a.cameraOffVersion == version && !a.mediaHeldLocked() && a.phase != callEnded &&
		!a.released.Load() && !a.screenSharing && (a.screenChange == nil || !a.screenChange.enable)
}

// A newer OFF wins over any prior camera snapshot, including a delayed
// unhold, video upgrade, or the end of a screen capture.
func (a *callState) rememberCameraOffLocked() {
	a.cameraOffVersion++
	if a.mediaHeldLocked() {
		a.preHoldPaused = true
	}
	a.bridge.screenMu.Lock()
	a.bridge.preScreenCamPaused = true
	a.bridge.paused.Store(true)
	a.bridge.screenMu.Unlock()
}

func (a *callState) pauseCamera() {
	if a == nil || a.bridge == nil {
		return
	}
	a.mu.Lock()
	starting := a.screenChange != nil && a.screenChange.enable
	desiredPaused := starting || !a.bridge.paused.Load()
	if !a.video || a.phase == callEnded || a.released.Load() || !desiredPaused && a.mediaHeldLocked() {
		a.mu.Unlock()
		return
	}
	sharing, version := a.screenSharing, a.cameraOffVersion
	if desiredPaused {
		a.rememberCameraOffLocked()
	}
	a.mu.Unlock()
	if starting {
		a.stopSharingKeepCameraOff()
	}
	// If screen sharing is active and user explicitly turns camera ON, stop
	// screen share first so camera and screen capture never collide on b.videoOut.
	if sharing && !desiredPaused {
		if err := a.changeScreenShare(false, false, true); err != nil {
			return
		}
	}
	// Close the sender gate before stopping the device. Terminating capture
	// can take time and its output queue may still contain encoded frames.
	if desiredPaused {
		a.reconcileVideoGate()
		a.bridge.setCameraPaused(true)
	}
	a.mu.Lock()
	if !desiredPaused {
		if !a.canEnableCameraLocked(version) {
			a.mu.Unlock()
			return
		}
		a.bridge.setCameraPaused(false)
	}
	paused := a.bridge.paused.Load()
	if p := a.findParticipantLocked(a.selfID); p != nil {
		p.CamOff = paused
	}
	if paused && a.warning != "" && strings.Contains(strings.ToLower(a.warning), "camera") {
		a.warning = ""
	}
	a.mu.Unlock()
	if paused && onSDLThread() {
		callSelfPipImg = nil
		callSelfPipGen = 0
		if a.bridge.selfSurface != nil {
			a.bridge.selfSurface.destroy()
		}
	}
	a.reconcileVideoGate()
	a.sendLocalMediaState()
	a.update()
	a.markDirty()
}

func (a *callState) muteSpeaker() {
	if a == nil || a.bridge == nil {
		return
	}
	a.bridge.audio.muted.Store(!a.bridge.audio.muted.Load())
	a.update()
}

func (a *callState) showParticipantsSheet() {
	if a == nil || !a.isGroup {
		return
	}
	isHost := a.canHostControl()
	list := a.activeParticipants()
	d := newSheet(fmt.Sprintf("Người tham gia (%d)", len(list)), func() {
		if activeCall == a {
			a.show()
		}
	})
	d.hint, d.search = "Tìm người tham gia", true
	d.add("AddUser_24_Line", "Thêm người vào cuộc gọi", fmt.Sprintf("Tối đa %d thành viên", a.maxParticipants), a.showInviteParticipantSheet)
	if !a.sample {
		d.add("group_icon_refresh", "Làm mới danh sách", "Đồng bộ trạng thái thành viên từ máy chủ", func() {
			if err := a.refreshGroupCallInfo(); err != nil {
				d.status = "Không làm mới được: " + err.Error()
				return
			}
			a.showParticipantsSheet()
		})
	}
	for _, member := range list {
		p := member
		roleLabel := "Thành viên"
		if p.Role == "host" {
			roleLabel = "Người tổ chức"
		}
		if p.IsSelf {
			roleLabel += " (Bạn)"
		}
		var flags []string
		flags = append(flags, roleLabel)
		switch p.State {
		case "ringing":
			flags = append(flags, "Đang gọi…")
		case "busy":
			flags = append(flags, "Bận")
		case "rejected":
			flags = append(flags, "Từ chối")
		default:
			flags = append(flags, "Đang kết nối")
		}
		if p.MicMuted {
			flags = append(flags, "Tắt mic")
		}
		if p.CamOff {
			flags = append(flags, "Tắt cam")
		}
		if p.SharingScreen {
			flags = append(flags, "Chia sẻ màn hình")
		}
		icon := "User_24_Filled"
		if p.Role == "host" {
			icon = "crown"
		}
		var pick func()
		if isHost && !p.IsSelf {
			pick = func() { a.showHostMemberActions(p) }
		}
		d.add(icon, p.Name, strings.Join(flags, " · "), pick)
	}
	if isHost {
		d.remove("Kết thúc cuộc gọi cho tất cả", func() {
			confirm("Kết thúc cuộc gọi", "Kết thúc cuộc gọi nhóm cho tất cả thành viên?", func() {
				if err := a.endGroupCallForAll(); err != nil {
					notice(err.Error())
				}
			})
		})
	}
}

func (a *callState) showHostMemberActions(p callParticipant) {
	if a == nil || !a.canHostControl() {
		return
	}
	x := newSheet(p.Name, a.showParticipantsSheet)
	x.add("Mic-off_24_Filled", "Tắt mic thành viên", "Quyền người tổ chức", func() {
		if err := a.muteParticipant(p.ID); err != nil {
			x.status = err.Error()
			return
		}
		notice("Đã tắt mic của " + p.Name)
		a.showParticipantsSheet()
	})
	x.remove("Mời rời cuộc gọi", func() {
		confirm("Mời rời cuộc gọi", "Mời "+p.Name+" rời khỏi cuộc gọi nhóm?", func() {
			if err := a.kickParticipant(p.ID); err != nil {
				notice(err.Error())
				return
			}
			notice("Đã mời " + p.Name + " rời cuộc gọi")
			a.showParticipantsSheet()
		})
	})
}

func (a *callState) showInviteParticipantSheet() {
	if a == nil || !a.isGroup {
		return
	}
	d := newSheet("Thêm người vào cuộc gọi", a.showParticipantsSheet)
	d.hint, d.search, d.ok = "Tìm kiếm thành viên", true, "Thêm"
	var chosen []model.ID
	var chosenOrder []string
	chosenNames := map[model.ID]string{}
	remainingCap := func() int {
		limit := a.maxParticipants
		if limit < 10 {
			limit = defaultMaxGroupCallUsers
		}
		return max(0, limit-len(a.activeParticipants()))
	}
	updateStatus := func(privacyNotice string) {
		if len(chosen) > 0 {
			d.ok = fmt.Sprintf("Thêm (%d)", len(chosen))
			d.status = fmt.Sprintf("Đã chọn (%d): %s", len(chosen), strings.Join(chosenOrder, ", "))
		} else {
			d.ok = "Thêm"
			d.status = privacyNotice
		}
	}
	populate := func(peers []personChoice, me model.ID, hideNonAdmins bool, adminSet map[model.ID]bool) {
		privacyNotice := ""
		if hideNonAdmins {
			privacyNotice = "Nhóm đang ẩn danh sách thành viên — chỉ hiển thị trưởng/phó nhóm"
		}
		for _, p := range peers {
			id := p.id
			if id == "" || id == me || id == a.selfID {
				continue
			}
			if local == nil && !validID(id) {
				continue
			}
			if hideNonAdmins && p.role == "" && !adminSet[id] {
				continue
			}
			a.mu.Lock()
			existing := a.findParticipantLocked(id)
			alreadyIn := existing != nil && existing.State != "left" && existing.State != "kicked"
			a.mu.Unlock()
			if alreadyIn {
				detail := "Đã trong cuộc gọi"
				if p.role != "" {
					detail = p.role + " · " + detail
				}
				d.rows = append(d.rows, sheetRow{
					icon:     "icn-todo-list-checkbox-checked",
					title:    p.name,
					detail:   detail,
					checked:  true,
					disabled: true,
				})
				continue
			}
			choice := p
			idx := len(d.rows)
			d.add("icn-todo-list-checkbox-empty", choice.name, choice.role, func() {
				if j := slices.Index(chosen, choice.id); j >= 0 {
					chosen = slices.Delete(chosen, j, j+1)
					chosenOrder = slices.Delete(chosenOrder, j, j+1)
					delete(chosenNames, choice.id)
					d.rows[idx].icon = "icn-todo-list-checkbox-empty"
					d.rows[idx].checked = false
				} else {
					if rem := remainingCap(); len(chosen) >= rem {
						d.status = fmt.Sprintf("Đã đạt giới hạn tối đa %d người tham gia", a.maxParticipants)
						return
					}
					chosen = append(chosen, choice.id)
					chosenOrder = append(chosenOrder, choice.name)
					chosenNames[choice.id] = choice.name
					d.rows[idx].icon = "icn-todo-list-checkbox-checked"
					d.rows[idx].checked = true
				}
				updateStatus(privacyNotice)
			})
		}
		if len(d.rows) == 0 && privacyNotice == "" {
			d.status = "Không có thành viên khả dụng để mời thêm"
		} else {
			updateStatus(privacyNotice)
		}
	}
	d.accept = func(string) {
		if len(chosen) == 0 {
			d.status = "Chọn ít nhất một người"
			return
		}
		if err := a.inviteParticipants(chosen, chosenNames); err != nil {
			d.status = err.Error()
			return
		}
		notice(fmt.Sprintf("Đã mời thêm %d thành viên", len(chosen)))
		a.show()
	}
	if local != nil {
		if slot := callSlot(a.thread); slot >= 0 {
			populate(local.roster(slot), "self", false, nil)
		}
		return
	}
	gid := a.groupID
	if gid == "" {
		gid = model.ID(a.thread.StripGroupPrefix())
	}
	if gid == "" {
		d.status = "Không xác định được nhóm cuộc gọi"
		return
	}
	contacts := gatherKnownContactsForCallRoster()
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		info, e := callFetchGroupInfoFn(ctx, c, gid)
		if e != nil {
			return nil, e
		}
		if info == nil || info.GroupID.StripGroupPrefix() != gid.StripGroupPrefix() {
			return nil, fmt.Errorf("không khớp thông tin nhóm")
		}
		me := a.selfID
		if c != nil && c.SelfID() != "" {
			me = c.SelfID()
		}
		peers := groupRoster(info, contacts)
		hideNonAdmins := info.Setting.LockViewMember != 0 && !canViewGroupMembers(info, me)
		adminSet := groupAdminIDSet(info)
		return func() { populate(peers, me, hideNonAdmins, adminSet) }, nil
	})
}

func (a *callState) showCallDevicesSheet() {
	if a == nil {
		return
	}
	d := newSheet("Thiết bị cuộc gọi", func() {
		if activeCall == a {
			a.show()
		}
	})
	if a.sample {
		d.add("icon-outline-voice-msg", "Chế độ dữ liệu mẫu", "Mô phỏng ngoại tuyến, không mở thiết bị thật", nil)
		return
	}
	cfg := selectedAudio()
	mic := cfg.Microphone
	if mic == "" {
		mic = "Mặc định của hệ thống"
	}
	spk := cfg.Speaker
	if spk == "" {
		spk = "Mặc định của hệ thống"
	}
	cam := cfg.Camera
	if cam == "" {
		cam = "Mặc định của hệ thống"
		if a.bridge != nil {
			if activeCam, isVirt := a.bridge.getActiveCamera(); activeCam != "" {
				cam = fmt.Sprintf("Mặc định (%s)", activeCam)
				if isVirt {
					cam += " · Camera ảo"
				}
			}
		}
	}
	backToDevices := func() {
		if activeCall == a {
			a.showCallDevicesSheet()
		}
	}
	d.add("Mic_24_Filled", "Micrô", mic, func() { soundSettingsWithBack(backToDevices) })
	d.add("Speaker_s2_24_Filled", "Loa / Tai nghe", spk, func() { soundSettingsWithBack(backToDevices) })
	d.add("icon-outline-video", "Camera", cam, func() { cameraSettingsWithBack(backToDevices) })
	d.add("Mic_24_Filled", "Kiểm tra micrô", "Xem mức âm lượng micrô trực tiếp", func() { openMicTestSheet(backToDevices) })
	d.add("Speaker_s2_24_Filled", "Kiểm tra âm thanh loa", "Phát âm thanh kiểm tra loa/tai nghe", func() {
		if err := playSpeakerTestSound(selectedAudio().Speaker); err != nil {
			d.status = err.Error()
			return
		}
		d.status = "Đang phát âm thanh kiểm tra…"
	})
}

func callWindowDetached() bool {
	return activePaintSub != nil && activePaintSub.kind == subWinCall && activePaintSub != incomingCallSubWin
}

func incomingCallDetached() bool {
	return activePaintSub != nil && incomingCallSubWin != nil && activePaintSub == incomingCallSubWin
}

func (a *callState) bounds() (int, int, int, int) {
	if callWindowDetached() {
		return 0, 0, W, H
	}
	a.mu.Lock()
	maxed := a.maximized
	vid := a.video || a.isGroup || a.screenSharing || a.remoteScreenShare
	a.mu.Unlock()
	if maxed {
		w := max(420, W-24)
		h := max(400, H-32)
		return (W - w) / 2, (H - h) / 2, w, h
	}
	var w, h int
	if vid {
		// Real Zalo PC 16:9 Video / Group Call window (960x540 on 1080p, scaled cleanly).
		w = min(960, max(480, W-48))
		h = max(360, w*9/16)
		if h > H-32 {
			h = max(360, H-32)
			w = min(W-24, max(480, h*16/9))
		}
	} else {
		// Real Zalo PC portrait 1-1 Voice Call window (452x695, min 420x400).
		h = min(695, max(400, H-32))
		w = max(420, h*452/695)
		if w > W-24 {
			w = max(340, W-24)
		}
	}
	w = min(w, max(320, W-16))
	h = min(h, max(340, H-16))
	return (W - w) / 2, (H - h) / 2, w, h
}

type callControl struct {
	id          string
	icon, label string
	tooltip     string
	off         bool
	disabled    bool
	activeColor uint32
	danger      bool
	action      func()
}

type callBarBtn struct {
	id       string
	rect     rect
	cx, cy   int
	icon     string
	tooltip  string
	disabled bool
	active   bool
	off      bool
	danger   bool
	action   func()
}

type callBarLayout struct {
	barRect    rect
	camCapsule rect
	micCapsule rect
	buttons    []callBarBtn
}

func (a *callState) hasOpenPopup() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activePopup != ""
}

func (a *callState) closeActivePopup() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	was := a.activePopup != ""
	a.activePopup = ""
	a.cameras.close()
	a.mu.Unlock()
	if was {
		a.markDirty()
	}
	return was
}

func (a *callState) togglePopup(kind string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.activePopup == kind {
		a.activePopup = ""
	} else {
		a.activePopup = kind
	}
	opened := a.activePopup
	a.deviceFirst = 0
	a.mu.Unlock()
	a.cameras.close()
	if opened == "mic" {
		refreshCallMicPopupList()
	} else if opened == "cam" {
		var ctx context.Context
		if a.bridge != nil {
			ctx = a.bridge.ctx
		}
		a.cameras.refresh(ctx, a.sample || local != nil)
	}
	a.markDirty()
}

func (a *callState) toggleSplitScreen() {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.isGroup {
		a.spotlightMode = !a.spotlightMode
	} else if a.video {
		a.splitScreen = !a.splitScreen
	}
	a.mu.Unlock()
	a.update()
	a.markDirty()
}

func (a *callState) toggleSelfPipCollapsed() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.selfPipCollapsed = !a.selfPipCollapsed
	a.selfPipCollapseAt = time.Now()
	a.mu.Unlock()
	a.update()
	a.markDirty()
}

func (a *callState) selfPipCollapseProgress() float64 {
	a.mu.Lock()
	collapsed := a.selfPipCollapsed
	at := a.selfPipCollapseAt
	a.mu.Unlock()
	if at.IsZero() {
		if collapsed {
			return 1.0
		}
		return 0.0
	}
	t := float64(time.Since(at)) / float64(200*time.Millisecond)
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	// Smooth ease-out cubic
	ease := 1 - (1-t)*(1-t)*(1-t)
	if collapsed {
		return ease
	}
	return 1 - ease
}

// controls returns the authentic active bottom-bar controls (ZERO invented
// "Giữ máy" Hold or "Tắt loa" Speaker Mute buttons).
func (a *callState) controls() []callControl {
	muted := a.bridge != nil && a.bridge.muted.Load()
	camPaused := a.bridge != nil && a.bridge.paused.Load()

	a.mu.Lock()
	video := a.video
	isGroup := a.isGroup
	sharing := a.screenSharing
	changing := a.screenChange
	connected := a.phase == callConnected
	held := a.mediaHeldLocked()
	splitOn := a.splitScreen
	spotOn := a.spotlightMode
	a.mu.Unlock()

	var out []callControl
	if video || isGroup {
		share := callControl{
			id:       "share",
			icon:     "Window_24_Line",
			label:    "Chia sẻ màn hình",
			tooltip:  "Chia sẻ màn hình",
			disabled: !connected,
			action:   func() { a.screenShareAction() },
		}
		if sharing {
			share.label, share.tooltip, share.activeColor = "Dừng chia sẻ màn hình", "Dừng chia sẻ màn hình", callWinGreen
		} else if changing != nil {
			share.label, share.tooltip = changing.label(), changing.label()
			share.disabled = !changing.enable
		}
		out = append(out, share)
	}
	if isGroup {
		out = append(out, callControl{
			id:      "invite",
			icon:    "AddUser_24_Line",
			label:   "Thêm người",
			tooltip: "Thêm người",
			action:  a.showInviteParticipantSheet,
		})
	}

	cam := callControl{
		id:       "cam",
		icon:     "videocall_video_on",
		label:    "Tắt camera",
		tooltip:  "Tắt camera",
		disabled: !video && !isGroup || held && (!video || camPaused),
		action: func() {
			if video {
				a.pauseCamera()
			} else if isGroup {
				_ = a.upgradeToVideo()
			}
		},
	}
	if !video && !isGroup {
		cam.tooltip = "Camera chỉ dành cho cuộc gọi video"
		cam.label = cam.tooltip
	} else if !video || camPaused {
		cam.off = true
		cam.label = "Bật camera"
		cam.tooltip = "Bật camera"
	}
	out = append(out, cam)

	endBtn := callControl{
		id:      "end",
		icon:    "videocall_btn_end",
		label:   "Kết thúc",
		tooltip: "Kết thúc",
		danger:  true,
		action:  a.hangupFromUI,
	}
	out = append(out, endBtn)

	mic := callControl{
		disabled: held && muted,
		id:       "mic",
		icon:     "Mic_24_Filled",
		label:    "Tắt tiếng",
		tooltip:  "Tắt tiếng",
		action:   a.muteMic,
	}
	if muted {
		mic.off = true
		mic.label = "Bật tiếng"
		mic.tooltip = "Bật tiếng"
	}
	out = append(out, mic)

	if video || isGroup {
		layoutTip := "Chia đôi màn hình"
		if isGroup {
			layoutTip = "Hiển thị người nói chính"
			if spotOn {
				layoutTip = "Hiển thị dạng lưới"
			}
		} else if splitOn {
			layoutTip = "Dừng chia đôi màn hình"
		}
		layoutCtrl := callControl{
			id:      "layout",
			icon:    "Grid",
			label:   layoutTip,
			tooltip: layoutTip,
			action:  a.toggleSplitScreen,
		}
		if (isGroup && spotOn) || (!isGroup && splitOn) {
			layoutCtrl.activeColor = callWinBlue
		}
		out = append(out, layoutCtrl)
	}

	out = append(out, callControl{
		id:      "settings",
		icon:    "Setting_20_Line",
		label:   "Cài đặt",
		tooltip: "Cài đặt",
		action:  a.showCallDevicesSheet,
	})
	out = append(out, callControl{
		id:      "more",
		icon:    "MoreV_24_Line",
		label:   "Thêm",
		tooltip: "Thêm",
		action:  func() { a.togglePopup("more") },
	})
	return out
}

// barLayout computes Real Zalo PC's exact 3-zone 50px #0A0A0A bottom control bar
// (ZCallMainWindowVideo_v2::_initBottomWidget / ZCallGroupWindow::_initBottomWidget).
func (a *callState) barLayout(x, y, w, h int) callBarLayout {
	barY := y + h - callBottomBarH
	cy := barY + callBottomBarH/2
	centerX := x + w/2

	muted := a.bridge != nil && a.bridge.muted.Load()
	camPaused := a.bridge != nil && a.bridge.paused.Load()

	a.mu.Lock()
	video := a.video
	isGroup := a.isGroup
	sharing := a.screenSharing
	changing := a.screenChange
	connected := a.phase == callConnected
	held := a.mediaHeldLocked()
	splitOn := a.splitScreen
	spotOn := a.spotlightMode
	a.mu.Unlock()

	layout := callBarLayout{
		barRect:    rr(x, barY, w, callBottomBarH),
		camCapsule: rr(centerX-119, barY+6, 77, 38),
		micCapsule: rr(centerX+42, barY+6, 77, 38),
	}

	leftSpace := int(layout.camCapsule.X) - (x + 5) - 6
	rightStart := int(layout.micCapsule.X+layout.micCapsule.W) + 6
	rightSpace := (x + w - 5) - rightStart

	// Left Zone: [ShareScreen (video/group), Invite (group)].
	lx := x + 5
	if (video || isGroup) && leftSpace >= 40 {
		tip := "Chia sẻ màn hình"
		if sharing {
			tip = "Dừng chia sẻ màn hình"
		} else if changing != nil {
			tip = changing.label()
		}
		layout.buttons = append(layout.buttons, callBarBtn{
			id:       "share",
			rect:     rr(lx, cy-20, 40, 40),
			cx:       lx + 20,
			cy:       cy,
			icon:     "Window_24_Line",
			tooltip:  tip,
			disabled: !connected || changing != nil && !changing.enable,
			active:   sharing,
			action:   func() { a.screenShareAction() },
		})
		lx += 44
		leftSpace -= 44
	}
	if isGroup && leftSpace >= 40 {
		layout.buttons = append(layout.buttons, callBarBtn{
			id:      "invite",
			rect:    rr(lx, cy-20, 40, 40),
			cx:      lx + 20,
			cy:      cy,
			icon:    "AddUser_24_Line",
			tooltip: "Thêm người",
			action:  a.showInviteParticipantSheet,
		})
	}

	// Center Zone (240px): [Camera 40x40 + ^ 37x37] [EndCall 40x40 #EF4E49] [Mic 40x40 + ^ 37x37].
	camDisabled := !video && !isGroup || held && (!video || camPaused)
	camTip := "Tắt camera"
	camOff := !video || camPaused
	if !video && !isGroup {
		camTip = "Camera chỉ dành cho cuộc gọi video"
		camOff = false
	} else if camOff {
		camTip = "Bật camera"
	}
	camMenuTip := "Cài đặt camera"
	if !video && !isGroup {
		camMenuTip = "Camera chỉ dành cho cuộc gọi video"
	}
	layout.buttons = append(layout.buttons,
		callBarBtn{
			id:       "cam",
			rect:     rr(int(layout.camCapsule.X), barY+5, 40, 40),
			cx:       int(layout.camCapsule.X) + 20,
			cy:       cy,
			icon:     "videocall_video_on",
			tooltip:  camTip,
			disabled: camDisabled,
			off:      camOff,
			action: func() {
				if camDisabled {
					return
				}
				if video {
					a.pauseCamera()
				} else if isGroup {
					_ = a.upgradeToVideo()
				}
			},
		},
		callBarBtn{
			id:       "cam_menu",
			rect:     rr(int(layout.camCapsule.X)+40, barY+6, 37, 37),
			cx:       int(layout.camCapsule.X) + 58,
			cy:       cy,
			icon:     "Chevron_Up_24_Line",
			tooltip:  camMenuTip,
			disabled: camDisabled,
			action: func() {
				if !camDisabled {
					a.togglePopup("cam")
				}
			},
		},
		callBarBtn{
			id:      "end",
			rect:    rr(centerX-20, cy-20, 40, 40),
			cx:      centerX,
			cy:      cy,
			icon:    "videocall_btn_end",
			tooltip: "Kết thúc",
			danger:  true,
			action:  a.hangupFromUI,
		},
	)

	micTip := "Tắt tiếng"
	if muted {
		micTip = "Bật tiếng"
	}
	layout.buttons = append(layout.buttons,
		callBarBtn{
			id:       "mic",
			disabled: held && muted,
			rect:     rr(int(layout.micCapsule.X), barY+5, 40, 40),
			cx:       int(layout.micCapsule.X) + 20,
			cy:       cy,
			icon:     "Mic_24_Filled",
			tooltip:  micTip,
			off:      muted,
			action:   a.muteMic,
		},
		callBarBtn{
			id:      "mic_menu",
			rect:    rr(int(layout.micCapsule.X)+40, barY+6, 37, 37),
			cx:      int(layout.micCapsule.X) + 58,
			cy:      cy,
			icon:    "Chevron_Up_24_Line",
			tooltip: "Cài đặt microphone",
			action:  func() { a.togglePopup("mic") },
		},
	)

	// Right Zone (right-aligned): [SplitScreen/Grid (video/group), Settings, More ⋮].
	rx := x + w - 5
	// More ⋮ (32x40) always rightmost when room permits.
	if rightSpace >= 32 {
		rx -= 32
		layout.buttons = append(layout.buttons, callBarBtn{
			id:      "more",
			rect:    rr(rx, cy-20, 32, 40),
			cx:      rx + 16,
			cy:      cy,
			icon:    "MoreV_24_Line",
			tooltip: "Thêm",
			action:  func() { a.togglePopup("more") },
		})
		rightSpace -= 36
		rx -= 4
	}
	if rightSpace >= 40 {
		rx -= 40
		layout.buttons = append(layout.buttons, callBarBtn{
			id:      "settings",
			rect:    rr(rx, cy-20, 40, 40),
			cx:      rx + 20,
			cy:      cy,
			icon:    "Setting_20_Line",
			tooltip: "Cài đặt",
			action:  a.showCallDevicesSheet,
		})
		rightSpace -= 44
		rx -= 4
	}
	if (video || isGroup) && rightSpace >= 40 {
		rx -= 40
		tip := "Chia đôi màn hình"
		active := splitOn
		if isGroup {
			active = spotOn
			if spotOn {
				tip = "Hiển thị dạng lưới"
			} else {
				tip = "Hiển thị người nói chính"
			}
		} else if splitOn {
			tip = "Dừng chia đôi màn hình"
		}
		layout.buttons = append(layout.buttons, callBarBtn{
			id:      "layout",
			rect:    rr(rx, cy-20, 40, 40),
			cx:      rx + 20,
			cy:      cy,
			icon:    "Grid",
			tooltip: tip,
			active:  active,
			action:  a.toggleSplitScreen,
		})
	}
	return layout
}

type callControlHit struct {
	id     string
	cx, cy int
	ctrl   callControl
}

func (a *callState) controlLayout(x, y, w, h int) []callControlHit {
	bl := a.barLayout(x, y, w, h)
	out := make([]callControlHit, 0, len(bl.buttons))
	for _, b := range bl.buttons {
		if b.id == "cam_menu" || b.id == "mic_menu" {
			continue
		}
		var actCol uint32
		if b.active {
			actCol = callWinGreen
		}
		out = append(out, callControlHit{
			id: b.id,
			cx: b.cx,
			cy: b.cy,
			ctrl: callControl{
				id:          b.id,
				icon:        b.icon,
				label:       b.tooltip,
				tooltip:     b.tooltip,
				off:         b.off,
				disabled:    b.disabled,
				activeColor: actCol,
				danger:      b.danger,
				action:      b.action,
			},
		})
	}
	return out
}

type callGridTileRect struct {
	x, y, w, h  int
	participant callParticipant
}

func callGridDims(n int) (cols, rows int) {
	switch {
	case n <= 1:
		return 1, 1
	case n == 2:
		return 2, 1
	case n <= 4:
		return 2, 2
	case n <= 6:
		return 3, 2
	case n <= 9:
		return 3, 3
	default:
		return 4, 3
	}
}

func (a *callState) groupTileRects(sx, sy, sw, sh int) (tiles []callGridTileRect, page, totalPages int) {
	list := a.activeParticipants()
	const perPage = 12
	totalPages = max(1, (len(list)+perPage-1)/perPage)
	a.mu.Lock()
	if a.participantPage >= totalPages {
		a.participantPage = totalPages - 1
	}
	if a.participantPage < 0 {
		a.participantPage = 0
	}
	page = a.participantPage
	a.mu.Unlock()

	start := page * perPage
	endIdx := min(len(list), start+perPage)
	slice := list[start:endIdx]
	cols, rows := callGridDims(len(slice))
	const gap = 8
	padX, padY := 12, 12
	availH := sh - padY*2
	if totalPages > 1 {
		availH -= 30
	}
	tw := max(80, (sw-padX*2-gap*(cols-1))/cols)
	th := max(72, (availH-gap*(rows-1))/rows)
	tiles = make([]callGridTileRect, len(slice))
	for i, p := range slice {
		r, c := i/cols, i%cols
		tiles[i] = callGridTileRect{
			x:           sx + padX + c*(tw+gap),
			y:           sy + padY + r*(th+gap),
			w:           tw,
			h:           th,
			participant: p,
		}
	}
	return tiles, page, totalPages
}

func callPeerSlot(thread, peerID model.ID) int {
	if i := callSlot(thread); i >= 0 {
		return i
	}
	if peerID != "" {
		clean := strings.TrimPrefix(peerID.String(), "u")
		if i := callSlot("u" + model.ID(clean)); i >= 0 {
			return i
		}
		if i := callSlot(model.ID(clean)); i >= 0 {
			return i
		}
	}
	return -1
}

// drawVideoSurface blits a videoSurface texture into (x,y,w,h) with optional
// aspect-fill cover crop and horizontal mirror (SDL_FLIP_HORIZONTAL = 1).
func drawVideoSurface(v *videoSurface, x, y, w, h int, cover, mirror bool) bool {
	if v == nil || renderer == 0 || w <= 0 || h <= 0 {
		return false
	}
	if !v.ensureTextureForCurrentRenderer() {
		return false
	}
	videoWidth, videoHeight := v.dimensions()
	var src rect
	var dst rect
	if cover {
		srcW, srcH := videoWidth, videoHeight
		if videoWidth*h > videoHeight*w {
			srcW = max(2, videoHeight*w/h)
		} else {
			srcH = max(2, videoWidth*h/w)
		}
		src = rr((videoWidth-srcW)/2, (videoHeight-srcH)/2, srcW, srcH)
		dst = rr(x, y, w, h)
	} else {
		tw := max(1, min(w, h*videoWidth/videoHeight))
		th := max(1, tw*videoHeight/videoWidth)
		src = rr(0, 0, videoWidth, videoHeight)
		dst = rr(x+(w-tw)/2, y+(h-th)/2, tw, th)
	}
	flip := int32(0)
	if mirror {
		flip = 1 // SDL_FLIP_HORIZONTAL
	}
	if api.RenderCopyEx != nil {
		return api.RenderCopyEx(renderer, v.texture, &src, &dst, 0, 0, flip) == 0
	}
	return api.RenderCopy(renderer, v.texture, &src, &dst) == 0
}

// selfPipRect returns Real Zalo PC's Local Self-PiP bounds:
// dynamic width max(170, sw/3), anchored bottom-right above the 50px bar,
// with 35x35 collapsible drawer animation and drag-clamp support.
func (a *callState) selfPipRect(sx, sy, sw, sh int) (px, py, pw, ph int) {
	pw = max(170, sw/3)
	if sw < 220 {
		pw = max(120, sw-16)
	} else if pw > sw-24 {
		pw = sw - 24
	}
	ph = max(96, pw*9/16)
	if maxH := max(96, sh-44); ph > maxH {
		ph = maxH
	}
	prog := a.selfPipCollapseProgress()
	if prog > 0 {
		visW := int(math.Round(float64(pw) * (1.0 - prog)))
		if visW <= 0 {
			return sx + sw, sy + sh - ph, 0, ph
		}
		return sx + sw - visW, sy + sh - ph, visW, ph
	}
	minX := sx + 8
	if sw >= pw+48 {
		// Reserve room on the left for the 35x35 › collapse toggle + 2px gap
		// so dragging Self-PiP never causes the chevron to overlap Self-PiP.
		minX = sx + 40
	}
	maxX := max(minX, sx+sw-pw)
	minY := sy + 8
	maxY := max(minY, sy+sh-ph)
	a.mu.Lock()
	custom := a.selfPipCustom
	cx, cy := a.selfPipX, a.selfPipY
	a.mu.Unlock()
	if !custom {
		return maxX, maxY, pw, ph
	}
	return max(minX, min(maxX, cx)), max(minY, min(maxY, cy)), pw, ph
}

func (a *callState) selfPipCollapseBtnRect(sx, sy, sw, sh int) rect {
	px, py, pw, _ := a.selfPipRect(sx, sy, sw, sh)
	if pw <= 0 {
		return rr(sx+sw-35, py, 35, 35)
	}
	// Strictly 2px disjoint to the left of Self-PiP so the › handle never overlaps Self-PiP.
	bx := max(sx, px-37)
	return rr(bx, py, 35, 35)
}

func callRectsOverlap(a, b rect) bool {
	return a.W > 0 && a.H > 0 && b.W > 0 && b.H > 0 &&
		a.X < b.X+b.W && a.X+a.W > b.X &&
		a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

// localStatusPillRect computes the floating #_localStatus pill above the 50px
// bottom bar while guaranteeing ZERO overlap with Self-PiP ("Bạn" strip) or
// its › collapse drawer toggle.
func (a *callState) localStatusPillRect(x, y, w, h, timerY int, statusMsg string) rect {
	stageY, stageH := y, h-callBottomBarH
	barY := y + stageH
	centerX := x + w/2
	maxPillW := max(140, w-28)
	textW := width(statusMsg, 13, 0)
	pillW := min(maxPillW, max(140, textW+46))
	pillX := centerX - pillW/2
	pillTop := barY - 50
	const pillH = 40

	a.mu.Lock()
	hasSelfPip := !a.isGroup && a.video && !a.splitScreen
	a.mu.Unlock()
	if !hasSelfPip {
		return rr(pillX, pillTop, pillW, pillH)
	}

	px, py, pw, ph := a.selfPipRect(x, stageY, w, stageH)
	cb := a.selfPipCollapseBtnRect(x, stageY, w, stageH)

	cand := rr(pillX, pillTop, pillW, pillH)
	pipKeepout := rr(px-10, py-8, pw+20, ph+16)
	cbKeepout := rr(int(cb.X)-8, int(cb.Y)-6, int(cb.W)+16, int(cb.H)+12)

	overlapsPip := pw > 0 && ph > 0 && callRectsOverlap(cand, pipKeepout)
	overlapsCB := callRectsOverlap(cand, cbKeepout)
	if !overlapsPip && !overlapsCB {
		return cand
	}

	// Find tightest horizontal blocker among Self-PiP and collapse toggle on this row.
	blockLeft := x + w
	blockRight := x
	if pw > 0 && ph > 0 && pillTop < py+ph && pillTop+pillH > py {
		blockLeft = min(blockLeft, px)
		blockRight = max(blockRight, px+pw)
	}
	if pillTop < int(cb.Y+cb.H) && pillTop+pillH > int(cb.Y) {
		blockLeft = min(blockLeft, int(cb.X))
		blockRight = max(blockRight, int(cb.X+cb.W))
	}

	const margin = 12
	availLeft := (blockLeft - margin) - (x + margin)
	availRight := (x + w - margin) - (blockRight + margin)

	if availLeft >= 200 {
		pwFit := min(pillW, availLeft)
		pxFit := max(x+margin, min(centerX-pwFit/2, blockLeft-margin-pwFit))
		return rr(pxFit, pillTop, pwFit, pillH)
	}
	if availRight >= 200 {
		pwFit := min(pillW, availRight)
		pxFit := blockRight + margin
		return rr(pxFit, pillTop, pwFit, pillH)
	}
	// Narrow window fallback: place cleanly above Self-PiP / collapse button.
	topBlock := py
	if int(cb.Y) < topBlock {
		topBlock = int(cb.Y)
	}
	aboveY := max(timerY+8, topBlock-pillH-8)
	return rr(centerX-pillW/2, aboveY, pillW, pillH)
}

const (
	callIncomingAudioAcceptIcon = "icon-call"
	callMicBarOffsetY           = 26
	callUITexType               = 20
	afterCallAutoCloseDur       = 10 * time.Second
)

var (
	callSelfPipImg  *image.NRGBA
	callSelfPipGen  uint64
	callMiniPipImg  *image.NRGBA
	callMiniPipGen  uint64
	selfPipSource   pipFrameSource
	remotePipSource pipFrameSource
	callPipTintImg  *image.NRGBA
	callPipMaskImgs = map[string]*image.NRGBA{}

	// Cached blurred peer-avatar CPU buffer (computed ONCE per peer avatar!).
	callBlurCache struct {
		key string
		img *image.NRGBA
	}
	callMicPopupCache []string
)

// Preview generations restart at one on every bridge. Both the CPU buffer
// and the renderer's texture slot must change when a new call starts, even
// if its first frame has the same generation as the last call's frame.
// The UI cache must not retain the previous call or its media pipeline.
type pipFrameSource struct {
	bridge   weak.Pointer[mediaBridge]
	revision uint64
}

func callPipFrame(b *mediaBridge, remote bool) (*image.NRGBA, uint64, bool) {
	source, pixels, generation := &selfPipSource, &callSelfPipImg, &callSelfPipGen
	copyFrame := b.copySelfPreviewInto
	if remote {
		source, pixels, generation = &remotePipSource, &callMiniPipImg, &callMiniPipGen
		copyFrame = b.copyRemotePreviewInto
	}
	if source.bridge.Value() != b {
		source.bridge = weak.Make(b)
		*pixels, *generation = nil, 0
	}
	img, gen, ok := copyFrame(*pixels, *generation)
	if !ok || img == nil {
		return nil, 0, false
	}
	if *generation != gen || *pixels != img {
		source.revision++
	}
	*pixels, *generation = img, gen
	return img, source.revision, true
}

func refreshCallMicPopupList() {
	callMicPopupCache = nil
	if local != nil {
		return
	}
	if list, err := audioList(true); err == nil {
		callMicPopupCache = list
	}
}

// buildCallBlurredBackdrop downscales the peer avatar to a compact 96x96 buffer,
// fills circular-alpha corners with the avatar's mean color (preventing dark
// corner vignetting), and runs 3 separable horizontal+vertical box blur passes
// (~85px visual Gaussian blur when linearly upscaled to the full call stage).
func buildCallBlurredBackdrop(src *image.NRGBA, fallbackRGB uint32) *image.NRGBA {
	const dim = 96
	buf := image.NewNRGBA(image.Rect(0, 0, dim, dim))

	fr := uint8((fallbackRGB >> 16) & 0xff)
	fg := uint8((fallbackRGB >> 8) & 0xff)
	fb := uint8(fallbackRGB & 0xff)

	if src != nil && src.Bounds().Dx() > 0 && src.Bounds().Dy() > 0 {
		b := src.Bounds()
		sw, sh := b.Dx(), b.Dy()
		var sumR, sumG, sumB, cnt int64
		for y := b.Min.Y; y < b.Max.Y; y += 2 {
			for x := b.Min.X; x < b.Max.X; x += 2 {
				c := src.NRGBAAt(x, y)
				if c.A >= 128 {
					sumR += int64(c.R)
					sumG += int64(c.G)
					sumB += int64(c.B)
					cnt++
				}
			}
		}
		avgR, avgG, avgB := fr, fg, fb
		if cnt > 0 {
			avgR = uint8(sumR / cnt)
			avgG = uint8(sumG / cnt)
			avgB = uint8(sumB / cnt)
		}
		// Center cover-crop into 96x96 with alpha-composited edges.
		crop := min(sw, sh)
		ox := b.Min.X + (sw-crop)/2
		oy := b.Min.Y + (sh-crop)/2
		for y := 0; y < dim; y++ {
			sy := oy + y*crop/dim
			for x := 0; x < dim; x++ {
				sx := ox + x*crop/dim
				c := src.NRGBAAt(sx, sy)
				a := int(c.A)
				inv := 255 - a
				r := uint8((int(c.R)*a + int(avgR)*inv + 127) / 255)
				g := uint8((int(c.G)*a + int(avgG)*inv + 127) / 255)
				bl := uint8((int(c.B)*a + int(avgB)*inv + 127) / 255)
				buf.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: bl, A: 255})
			}
		}
	} else {
		// Atmospheric blurred portrait tone derived from peer's Zalo avatar palette.
		cx, cy := float64(dim)*0.5, float64(dim)*0.42
		for y := 0; y < dim; y++ {
			for x := 0; x < dim; x++ {
				dist := math.Hypot(float64(x)-cx, float64(y)-cy) / (float64(dim) * 0.78)
				if dist > 1 {
					dist = 1
				}
				w := 0.82 - 0.50*dist*dist
				r := uint8(clamp01(float64(fr)*w/255.0+0.04) * 255.0)
				g := uint8(clamp01(float64(fg)*w/255.0+0.04) * 255.0)
				bl := uint8(clamp01(float64(fb)*w/255.0+0.05) * 255.0)
				buf.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: bl, A: 255})
			}
		}
	}

	// 3-pass separable O(N) box blur (radius=10 on 96x96 -> silky Gaussian blur).
	const rad = 10
	const span = rad*2 + 1
	tmp := image.NewNRGBA(image.Rect(0, 0, dim, dim))
	for range 3 {
		// Horizontal pass: buf -> tmp
		for y := 0; y < dim; y++ {
			row := y * buf.Stride
			trow := y * tmp.Stride
			var rSum, gSum, bSum int
			for dx := -rad; dx <= rad; dx++ {
				ix := max(0, min(dim-1, dx))
				off := row + ix*4
				rSum += int(buf.Pix[off])
				gSum += int(buf.Pix[off+1])
				bSum += int(buf.Pix[off+2])
			}
			for x := 0; x < dim; x++ {
				toff := trow + x*4
				tmp.Pix[toff] = uint8(rSum / span)
				tmp.Pix[toff+1] = uint8(gSum / span)
				tmp.Pix[toff+2] = uint8(bSum / span)
				tmp.Pix[toff+3] = 255
				remX := max(0, x-rad)
				addX := min(dim-1, x+rad+1)
				roff := row + remX*4
				aoff := row + addX*4
				rSum += int(buf.Pix[aoff]) - int(buf.Pix[roff])
				gSum += int(buf.Pix[aoff+1]) - int(buf.Pix[roff+1])
				bSum += int(buf.Pix[aoff+2]) - int(buf.Pix[roff+2])
			}
		}
		// Vertical pass: tmp -> buf
		for x := 0; x < dim; x++ {
			var rSum, gSum, bSum int
			for dy := -rad; dy <= rad; dy++ {
				iy := max(0, min(dim-1, dy))
				off := iy*tmp.Stride + x*4
				rSum += int(tmp.Pix[off])
				gSum += int(tmp.Pix[off+1])
				bSum += int(tmp.Pix[off+2])
			}
			for y := 0; y < dim; y++ {
				boff := y*buf.Stride + x*4
				buf.Pix[boff] = uint8(rSum / span)
				buf.Pix[boff+1] = uint8(gSum / span)
				buf.Pix[boff+2] = uint8(bSum / span)
				buf.Pix[boff+3] = 255
				remY := max(0, y-rad)
				addY := min(dim-1, y+rad+1)
				roff := remY*tmp.Stride + x*4
				aoff := addY*tmp.Stride + x*4
				rSum += int(tmp.Pix[aoff]) - int(tmp.Pix[roff])
				gSum += int(tmp.Pix[aoff+1]) - int(tmp.Pix[roff+1])
				bSum += int(tmp.Pix[aoff+2]) - int(tmp.Pix[roff+2])
			}
		}
	}
	return buf
}

func resolveCallPeerAvatarForBlur(slot int, peerID model.ID, avatarHint string) (cacheKey string, src *image.NRGBA) {
	link := normalizeTrustedAvatarURL(avatarHint)
	if link == "" && groups != nil {
		if slot >= 0 && slot < len(groups.rows) {
			link = normalizeTrustedAvatarURL(conversationAvatar(groups.rows[slot]))
		}
		if link == "" && peerID != "" && groups.senderPhotos != nil {
			clean := strings.TrimPrefix(peerID.String(), "u")
			link = normalizeTrustedAvatarURL(groups.senderPhotos[clean])
		}
	}
	if link != "" && photos != nil {
		k := photos.key(link)
		if t := textures[k]; t != nil && t.srcNRGBA != nil {
			return "url:" + link, t.srcNRGBA
		}
		if mainTexturesRef != nil {
			if t := mainTexturesRef[k]; t != nil && t.srcNRGBA != nil {
				return "url:" + link, t.srcNRGBA
			}
		}
		if im := photos.getCPUAvatar(link); im != nil {
			return "url:" + link, im
		}
		photos.enqueue(link)
	}
	return fmt.Sprintf("fallback:%s:%06x", peerID.String(), avatarFallbackColor(peerID.String())), nil
}

// drawCallBlurredBackdrop renders Real Zalo PC's full-bleed blurred peer avatar
// with rgba(0,0,0,104) scrim over #1A1A1A (ZCallMainWindowVideo_v2::_updateBlurredBackground).
func drawCallBlurredBackdrop(slot int, peerID model.ID, avatarHint string, sx, sy, sw, sh int) {
	fill(sx, sy, sw, sh, callWinStage)
	if renderer == 0 || sw <= 0 || sh <= 0 {
		return
	}
	ck, src := resolveCallPeerAvatarForBlur(slot, peerID, avatarHint)
	if callBlurCache.key != ck || callBlurCache.img == nil {
		callBlurCache.img = buildCallBlurredBackdrop(src, avatarFallbackColor(peerID.String()))
		callBlurCache.key = ck
	}
	if callBlurCache.img == nil {
		tint(sx, sy, sw, sh, 0x000000, 104)
		return
	}
	// Single reusable 96x96 linear texture in textures[k] -> auto-destroyed on subwindow/app close (0 leaks!).
	k := key{typ: callUITexType, size: 96, mode: 1, val: "blur"}
	tx := textures[k]
	if tx == nil || tx.id == 0 || tx.cacheKey != ck {
		tx = uploadScaled(k, callBlurCache.img, 96, 96, true)
		if tx != nil {
			tx.cacheKey = ck
		}
	}
	if tx != nil && tx.id != 0 {
		// Cover-crop 96x96 square cleanly into sw x sh.
		srcW, srcH := 96, 96
		if sw > sh {
			srcH = max(2, 96*sh/sw)
		} else if sh > sw {
			srcW = max(2, 96*sw/sh)
		}
		srcRect := rr((96-srcW)/2, (96-srcH)/2, srcW, srcH)
		dstRect := rr(sx, sy, sw, sh)
		tx.frame = frame
		check(api.SetTextureColorMod(tx.id, 255, 255, 255))
		check(api.RenderCopy(renderer, tx.id, &srcRect, &dstRect))
	}
	// Exact Real Zalo PC scrim: rgba(0, 0, 0, 104) (~40.8% black).
	tint(sx, sy, sw, sh, 0x000000, 104)
}

func drawCallThickRing(cx, cy, outerD int, strokeW float64, col uint32, alpha uint8) {
	if renderer == 0 || outerD <= 4 || alpha == 0 {
		return
	}
	dpi := dpiScalePercent()
	mode := int(math.Round(strokeW*10)) | (dpi << 10)
	k := key{typ: callUITexType, size: outerD, mode: mode, val: "ring"}
	t := textures[k]
	if t == nil {
		scale := currentDPIScale()
		pd := max(4, scalePx(outerD))
		half := float64(pd) * 0.5
		outerR := half - 0.5
		innerR := max(0.0, outerR-strokeW*scale)
		im := image.NewNRGBA(image.Rect(0, 0, pd, pd))
		for j := 0; j < pd; j++ {
			for i := 0; i < pd; i++ {
				var sum float64
				for sy := 0; sy < 4; sy++ {
					py := float64(j) + (float64(sy)+0.5)*0.25 - half
					for sx := 0; sx < 4; sx++ {
						px := float64(i) + (float64(sx)+0.5)*0.25 - half
						dist := math.Hypot(px, py)
						cov := clamp01((outerR-dist)*2.0+0.5) - clamp01((innerR-dist)*2.0+0.5)
						if cov > 0 {
							sum += cov
						}
					}
				}
				al := uint8(math.Round(clamp01(sum/16.0) * 255.0))
				im.SetNRGBA(i, j, color.NRGBA{255, 255, 255, al})
			}
		}
		t = uploadScaled(k, im, outerD, outerD, true)
	}
	t.drawAlpha(cx-outerD/2, cy-outerD/2, col, alpha)
}

// drawCallSpinnerArc renders ZEffectRunRing: a smooth 3px rotating white arc
// around the peer avatar during dialing/ringing/connecting.
func drawCallSpinnerArc(cx, cy, ringD int) {
	if renderer == 0 || ringD <= 10 {
		return
	}
	drawCallThickRing(cx, cy, ringD, 3.0, white, 50)

	dpi := dpiScalePercent()
	k := key{typ: callUITexType, size: ringD, mode: dpi, val: "arc"}
	t := textures[k]
	if t == nil {
		scale := currentDPIScale()
		pd := max(8, scalePx(ringD))
		half := float64(pd) * 0.5
		outerR := half - 0.5
		innerR := max(0.0, outerR-3.0*scale)
		midR := (outerR + innerR) * 0.5
		capR := (outerR - innerR) * 0.5
		const sweepRad = 115.0 * math.Pi / 180.0
		im := image.NewNRGBA(image.Rect(0, 0, pd, pd))
		for j := 0; j < pd; j++ {
			for i := 0; i < pd; i++ {
				var sum float64
				for sy := 0; sy < 4; sy++ {
					py := float64(j) + (float64(sy)+0.5)*0.25 - half
					for sx := 0; sx < 4; sx++ {
						px := float64(i) + (float64(sx)+0.5)*0.25 - half
						dist := math.Hypot(px, py)
						ang := math.Atan2(py, px)
						if ang < 0 {
							ang += 2 * math.Pi
						}
						var cov float64
						if ang <= sweepRad {
							cov = clamp01((outerR-dist)*2.0+0.5) - clamp01((innerR-dist)*2.0+0.5)
						} else {
							// Smooth rounded caps at angle 0 and sweepRad
							d0 := math.Hypot(px-midR, py)
							d1 := math.Hypot(px-midR*math.Cos(sweepRad), py-midR*math.Sin(sweepRad))
							c0 := clamp01((capR-d0)*2.0 + 0.5)
							c1 := clamp01((capR-d1)*2.0 + 0.5)
							cov = max(c0, c1)
						}
						if cov > 0 {
							sum += cov
						}
					}
				}
				al := uint8(math.Round(clamp01(sum/16.0) * 255.0))
				im.SetNRGBA(i, j, color.NRGBA{255, 255, 255, al})
			}
		}
		t = uploadScaled(k, im, ringD, ringD, true)
	}
	angle := float64(time.Now().UnixMilli()%1400) * 360.0 / 1400.0
	dst := rr(cx-ringD/2, cy-ringD/2, ringD, ringD)
	t.frame = frame
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	if api.RenderCopyEx != nil {
		_ = api.RenderCopyEx(renderer, t.id, &t.src, &dst, angle, 0, 0)
	} else {
		_ = api.RenderCopy(renderer, t.id, &t.src, &dst)
	}
}

// drawCallShieldBadge draws Real Zalo PC's 20x20 gold encrypted-call shield
// badge (#FBA94A) next to the top-left timer ("Cuộc gọi bảo mật").
func drawCallShieldBadge(x, y int) {
	if renderer == 0 {
		return
	}
	const sz = 20
	dpi := dpiScalePercent()
	k := key{typ: callUITexType, size: sz, mode: dpi, val: "shield"}
	t := textures[k]
	if t == nil {
		pd := max(20, scalePx(sz))
		im := image.NewNRGBA(image.Rect(0, 0, pd, pd))
		fpd := float64(pd)
		for j := 0; j < pd; j++ {
			for i := 0; i < pd; i++ {
				var inside, checkCnt int
				for sy := 0; sy < 4; sy++ {
					ny := (float64(j) + (float64(sy)+0.5)*0.25) / fpd
					for sx := 0; sx < 4; sx++ {
						nx := (float64(i) + (float64(sx)+0.5)*0.25) / fpd
						ax := math.Abs(nx - 0.5)
						// Shield outline: top gentle arch, tapered bottom point
						topY := 0.10 + ax*0.18
						var maxX float64
						if ny < 0.52 {
							maxX = 0.36
						} else {
							u := (ny - 0.52) / 0.39
							maxX = 0.36 * (1.0 - u*u)
						}
						if ny >= topY && ny <= 0.91 && ax <= maxX {
							inside++
							// Inner checkmark stroke (distance to 2 segments)
							d1 := distPtSeg(nx, ny, 0.34, 0.52, 0.46, 0.64)
							d2 := distPtSeg(nx, ny, 0.46, 0.64, 0.67, 0.40)
							if min(d1, d2) <= 0.055 {
								checkCnt++
							}
						}
					}
				}
				if inside == 0 {
					continue
				}
				al := uint8(math.Round(float64(inside) * 255.0 / 16.0))
				// Blend gold (#FBA94A) with dark/white checkmark cutout
				r, g, b := uint8(0xfb), uint8(0xa9), uint8(0x4a)
				if checkCnt > 0 {
					w := float64(checkCnt) / float64(inside)
					r = uint8(float64(r)*(1-w) + 0x1a*w)
					g = uint8(float64(g)*(1-w) + 0x1a*w)
					b = uint8(float64(b)*(1-w) + 0x1a*w)
				}
				im.SetNRGBA(i, j, color.NRGBA{R: r, G: g, B: b, A: al})
			}
		}
		t = uploadScaled(k, im, sz, sz, true)
	}
	t.draw(x, y, white)
}

func distPtSeg(px, py, ax, ay, bx, by float64) float64 {
	vx, vy := bx-ax, by-ay
	l2 := vx*vx + vy*vy
	if l2 == 0 {
		return math.Hypot(px-ax, py-ay)
	}
	t := clamp01(((px-ax)*vx + (py-ay)*vy) / l2)
	return math.Hypot(px-(ax+t*vx), py-(ay+t*vy))
}

// drawCallRedSlash overlays Real Zalo PC's crisp #DB342E red diagonal slash
// across muted white Camera/Mic glyphs (matching offical-v2/mic3_off & camera_off1).
func drawCallRedSlash(cx, cy, sz int) {
	if renderer == 0 || sz <= 4 {
		return
	}
	dpi := dpiScalePercent()
	k := key{typ: callUITexType, size: sz, mode: dpi, val: "slash"}
	t := textures[k]
	if t == nil {
		pd := max(16, scalePx(sz))
		im := image.NewNRGBA(image.Rect(0, 0, pd, pd))
		fpd := float64(pd)
		for j := 0; j < pd; j++ {
			for i := 0; i < pd; i++ {
				var redCnt, darkCnt int
				for sy := 0; sy < 4; sy++ {
					ny := (float64(j) + (float64(sy)+0.5)*0.25) / fpd
					for sx := 0; sx < 4; sx++ {
						nx := (float64(i) + (float64(sx)+0.5)*0.25) / fpd
						d := distPtSeg(nx, ny, 0.16, 0.16, 0.84, 0.84)
						if d <= 0.068 {
							redCnt++
						} else if d <= 0.105 && nx-ny < 0 {
							// Subtle dark backing edge on upper side for clean contrast against white glyph
							darkCnt++
						}
					}
				}
				cov := redCnt + darkCnt
				if cov == 0 {
					continue
				}
				al := uint8(math.Round(float64(cov) * 255.0 / 16.0))
				r := uint8((0xdb*redCnt + 0x16*darkCnt + cov/2) / cov)
				g := uint8((0x34*redCnt + 0x16*darkCnt + cov/2) / cov)
				b := uint8((0x2e*redCnt + 0x16*darkCnt + cov/2) / cov)
				im.SetNRGBA(i, j, color.NRGBA{R: r, G: g, B: b, A: al})
			}
		}
		t = uploadScaled(k, im, sz, sz, true)
	}
	t.draw(cx-sz/2, cy-sz/2, white)
}

func drawCallMiniGradientBG(x, y, w, h int) {
	if renderer == 0 || w <= 0 || h <= 0 {
		return
	}
	const dim = 64
	k := key{typ: callUITexType, size: dim, mode: 5, val: "mini-bg"}
	t := textures[k]
	if t == nil {
		im := image.NewNRGBA(image.Rect(0, 0, dim, dim))
		// Exact ZCallMiniMainWindow diagonal gradient: #0B0E0F -> #263134 -> #0B0E0F
		for j := 0; j < dim; j++ {
			for i := 0; i < dim; i++ {
				u := (float64(i) + float64(j)) / float64(2*(dim-1))
				var f float64
				if u <= 0.5 {
					f = u * 2.0
				} else {
					f = (1.0 - u) * 2.0
				}
				r := uint8(math.Round(11 + (38-11)*f))
				g := uint8(math.Round(14 + (49-14)*f))
				b := uint8(math.Round(15 + (52-15)*f))
				im.SetNRGBA(i, j, color.NRGBA{R: r, G: g, B: b, A: 255})
			}
		}
		t = uploadScaled(k, im, dim, dim, true)
	}
	dst := rr(x, y, w, h)
	t.frame = frame
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	check(api.RenderCopy(renderer, t.id, &t.src, &dst))
}

func drawCallBottomFadeOverlay(x, y, w, h int) {
	if renderer == 0 || w <= 0 || h <= 0 {
		return
	}
	k := key{typ: callUITexType, size: h, mode: 6, val: "mini-fade"}
	t := textures[k]
	if t == nil {
		im := image.NewNRGBA(image.Rect(0, 0, 4, h))
		for j := 0; j < h; j++ {
			// Top transparent (alpha=0) -> bottom rgba(0,0,0,200)
			u := float64(j) / float64(max(1, h-1))
			a := uint8(math.Round(200.0 * u))
			for i := 0; i < 4; i++ {
				im.SetNRGBA(i, j, color.NRGBA{R: 0, G: 0, B: 0, A: a})
			}
		}
		t = uploadScaled(k, im, 4, h, true)
	}
	dst := rr(x, y, w, h)
	t.frame = frame
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	check(api.RenderCopy(renderer, t.id, &t.src, &dst))
}

func drawCallTooltip(text string, anchorX, anchorY, minX, maxX int, below bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	tw := width(text, 12, 0) + 18
	th := 26
	tx := anchorX - tw/2
	if tx < minX+6 {
		tx = minX + 6
	}
	if tx+tw > maxX-6 {
		tx = max(minX+6, maxX-6-tw)
	}
	ty := anchorY - th - 8
	if below {
		ty = anchorY + 8
	}
	boxAlpha(tx, ty, tw, th, 4, 0x111316, 236)
	strokeBoxAlpha(tx, ty, tw, th, 4, 0xffffff, 42)
	center(tx+tw/2, ty+th/2, 12, text, white, 0)
}

// callIconFitSize returns the largest font size <= baseSz for a zalo-font.ttf
// glyph whose true bounding box fits within maxW x maxH logical pixels so wide
// icons (videocall_btn_end 2.83:1, videocall_video_on 1.63:1) center cleanly
// inside circular call buttons without overflowing or clipping.
func callIconFitSize(name string, maxW, maxH, baseSz int) int {
	const minSz = 6
	if baseSz <= minSz {
		return max(1, baseSz)
	}
	v, ok := icons[name]
	if !ok {
		return baseSz
	}
	s := string(v)
	measure := func(sz int) (int, int) {
		b, _ := font.BoundString(getFace(2, sz), s)
		gw := max(1, b.Max.X.Ceil()-b.Min.X.Floor())
		gh := max(1, b.Max.Y.Ceil()-b.Min.Y.Floor())
		return gw, gh
	}
	gw, gh := measure(baseSz)
	if (maxW <= 0 || gw <= maxW) && (maxH <= 0 || gh <= maxH) {
		return baseSz
	}
	sz := baseSz
	if maxW > 0 && gw > maxW {
		sz = min(sz, max(minSz, baseSz*maxW/gw))
	}
	if maxH > 0 && gh > maxH {
		sz = min(sz, max(minSz, baseSz*maxH/gh))
	}
	for sz > minSz {
		w, h := measure(sz)
		if (maxW <= 0 || w <= maxW) && (maxH <= 0 || h <= maxH) {
			break
		}
		sz--
	}
	return sz
}

func callIconFit(name string, cx, cy, maxW, maxH, baseSz int, col uint32) {
	fitH := maxH
	if baseSz > 0 && (fitH <= 0 || baseSz < fitH) {
		fitH = baseSz
	}
	icoFit(name, cx, cy, maxW, fitH, col)
}

func callControlBG(c callControl, hovered bool) (bg, fg uint32) {
	bg, fg = callWinBtnBG, white
	if c.activeColor != 0 {
		bg, fg = c.activeColor, white
	}
	if c.danger {
		bg, fg = callWinEndRed, white
	}
	if hovered {
		switch {
		case c.danger:
			bg = callWinEndRedHover
		case c.activeColor == callWinGreen:
			bg = callWinGreenHover
		default:
			bg = callWinCapsuleHover
		}
	}
	return bg, fg
}

func getCallPipLabelTintImg() *image.NRGBA {
	if callPipTintImg != nil {
		return callPipTintImg
	}
	im := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	col := color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 128}
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			im.SetNRGBA(x, y, col)
		}
	}
	callPipTintImg = im
	return im
}

func buildRoundedPiPBorderMask(w, h, r int, outerRGB, borderRGB uint32) *image.NRGBA {
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	or, og, ob := uint8(outerRGB>>16), uint8(outerRGB>>8), uint8(outerRGB)
	br, bg, bb := uint8(borderRGB>>16), uint8(borderRGB>>8), uint8(borderRGB)
	rOuter := float64(r + 1)
	rInner := float64(max(1, r-1))
	fw, fh := float64(w), float64(h)

	inRounded := func(px, py, inset, rad float64) bool {
		if px < inset || px > fw-inset || py < inset || py > fh-inset {
			return false
		}
		lx := px - inset
		rx := (fw - inset) - px
		ty := py - inset
		by := (fh - inset) - py
		if lx < rad && ty < rad {
			dx, dy := rad-lx, rad-ty
			return dx*dx+dy*dy <= rad*rad
		}
		if rx < rad && ty < rad {
			dx, dy := rad-rx, rad-ty
			return dx*dx+dy*dy <= rad*rad
		}
		if lx < rad && by < rad {
			dx, dy := rad-lx, rad-by
			return dx*dx+dy*dy <= rad*rad
		}
		if rx < rad && by < rad {
			dx, dy := rad-rx, rad-by
			return dx*dx+dy*dy <= rad*rad
		}
		return true
	}

	const samples = 4
	const total = samples * samples
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x >= r+2 && x < w-(r+2) && y >= 2 && y < h-2 {
				continue
			}
			var outCnt, bdrCnt int
			for sy := 0; sy < samples; sy++ {
				py := float64(y) + (float64(sy)+0.5)/samples
				for sx := 0; sx < samples; sx++ {
					px := float64(x) + (float64(sx)+0.5)/samples
					if inRounded(px, py, 2.0, rInner) {
						continue
					}
					if inRounded(px, py, 0.0, rOuter) {
						bdrCnt++
					} else if px >= 1.0 && px <= fw-1.0 && py >= 1.0 && py <= fh-1.0 {
						outCnt++
					}
				}
			}
			cov := outCnt + bdrCnt
			if cov == 0 {
				continue
			}
			a := uint8(math.Round(float64(cov) * 255.0 / total))
			rCol := uint8((int(or)*outCnt + int(br)*bdrCnt + cov/2) / cov)
			gCol := uint8((int(og)*outCnt + int(bg)*bdrCnt + cov/2) / cov)
			bCol := uint8((int(ob)*outCnt + int(bb)*bdrCnt + cov/2) / cov)
			im.SetNRGBA(x, y, color.NRGBA{R: rCol, G: gCol, B: bCol, A: a})
		}
	}
	return im
}

func selfPipSwitchBtnRect(px, py, pw, _ int) rect {
	return rr(px+pw-26, py+4, 22, 22)
}

func (a *callState) selfPipOverlayLabel() string {
	if a != nil && a.bridge != nil {
		if a.bridge.paused.Load() {
			return "Cam tắt"
		}
		if ph, reason := a.bridge.isSelfCamPlaceholder(); ph {
			return reason
		}
	}
	return "Bạn"
}

// stageSubtitle matches Real Zalo PC (ZCallMainWindowVideo_v2):
// hidden once connected unless showing remote mute/camera-off status or waiting for video.
func (a *callState) stageSubtitle(statusText string, since time.Time, video, drewStageVideo, remoteCamOff bool) string {
	a.mu.Lock()
	phase := a.phase
	remoteMicMuted := a.remoteMicMuted
	peerName := a.name
	localHold := a.localHold
	remoteHold := a.remoteHold
	a.mu.Unlock()
	if peerName == "" {
		peerName = "Đối phương"
	}

	if !since.IsZero() && phase != callReconnecting {
		if localHold {
			return "Đang giữ cuộc gọi"
		}
		if remoteHold {
			return peerName + " đang giữ cuộc gọi"
		}
		if video && !drewStageVideo {
			if remoteCamOff && remoteMicMuted {
				return peerName + " đang tắt camera và mic"
			}
			if remoteCamOff {
				return peerName + " đang tắt camera"
			}
			if !a.sample {
				return "Đang chờ video từ đối phương ..."
			}
		}
		if remoteMicMuted {
			return peerName + " đang tắt mic"
		}
		// Connected: hide subtitle under peer name (timer lives top-left (0,0)!)
		return ""
	}
	switch phase {
	case callPreparing:
		return "Đang kiểm tra thiết bị"
	case callDialing:
		return "Đang kết nối ..."
	case callRinging:
		return "Đang đổ chuông ..."
	case callConnecting:
		return "Đang vào cuộc gọi ..."
	case callReconnecting:
		return "Đang kết nối lại ..."
	}
	return statusText
}

func (a *callState) drawSelfPipTile(sx, sy, sw, sh int) {
	px, py, pipW, pipH := a.selfPipRect(sx, sy, sw, sh)
	collapseBtn := a.selfPipCollapseBtnRect(sx, sy, sw, sh)

	// Draw 35x35 collapsible drawer toggle button (collapse.svg chevron).
	colAlpha := uint8(136)
	if floatingCallUI.hoverKey == "win:pip:collapse" {
		colAlpha = 204
	}
	tint(int(collapseBtn.X), int(collapseBtn.Y), int(collapseBtn.W), int(collapseBtn.H), 0x000000, colAlpha)
	chevIcon := "Chevron_Right_24_Line"
	if pipW <= 0 {
		chevIcon = "Chevron_Left_24_Line"
	}
	ico(chevIcon, int(collapseBtn.X+collapseBtn.W/2), int(collapseBtn.Y+collapseBtn.H/2), 16, white)

	if pipW <= 0 || pipH <= 0 {
		return
	}

	// Sharp-corner Real Zalo PC local self-PiP with 26px rgba(0,0,0,128) bottom strip.
	clipPush(px, py, pipW, pipH)
	defer clipPop()

	fill(px, py, pipW, pipH, callWinTile)
	strokeBoxAlpha(px, py, pipW, pipH, 0, white, 36)

	paused := a.bridge != nil && a.bridge.paused.Load()
	muted := a.bridge != nil && a.bridge.muted.Load()
	placeholder := false
	if paused {
		callSelfPipImg = nil
		callSelfPipGen = 0
		if a.bridge != nil && a.bridge.selfSurface != nil && (a.bridge.selfSurface.texture != 0 || len(a.bridge.selfSurface.last.pixels) > 0) {
			a.bridge.selfSurface.destroy()
		}
	} else if a.bridge != nil {
		placeholder, _ = a.bridge.isSelfCamPlaceholder()
	}

	drewFrame := false
	if !paused && !placeholder && a.bridge != nil {
		if img, gen, ok := callPipFrame(a.bridge, false); ok {
			drawRoundedDynamicNRGBA("call:selfpip", gen, img, px+1, py+1, pipW-2, pipH-2, 0, 0, 0, 0, true)
			drewFrame = true
		} else if a.bridge.selfSurface != nil {
			drewFrame = drawVideoSurface(a.bridge.selfSurface, px+1, py+1, pipW-2, pipH-2, true, true)
		}
	}

	if !drewFrame {
		centerY := py + (pipH-26)/2
		if paused {
			callIconFit("videocall_video_off", px+pipW/2, centerY, 26, 22, 22, callWinSub)
		} else if placeholder {
			callIconFit("videocall_video_off", px+pipW/2, centerY-10, 24, 20, 20, callWinAmber)
			center(px+pipW/2, centerY+12, 11, "Camera ảo chưa phát hình", callWinSub, 0)
		} else {
			avaSz := min(44, max(28, min(pipW-24, pipH-38)))
			drawMemberAvatar(-1, a.selfID.String(), "Bạn", "", px+(pipW-avaSz)/2, centerY-avaSz/2, avaSz)
		}
	}

	// 26px rgba(0,0,0,128) bottom info strip (_localInfoWidgetBottom).
	stripY := py + pipH - 26
	tint(px+1, stripY, max(1, pipW-2), 25, 0x000000, 128)
	label := "Bạn"
	if paused {
		label = "Bạn · Cam tắt"
	}
	maxTextW := max(24, pipW-18)
	if muted {
		maxTextW = max(24, pipW-36)
	}
	str(px+8, stripY+13, 13, trim(label, maxTextW, 13, 0), white, 0)
	if muted {
		ico("Mic-off_24_Filled", px+pipW-14, stripY+13, 14, callWinSlashRed)
	}

	// Subtle camera settings icon on hover or virtual placeholder.
	showCamSwitch := placeholder || floatingCallUI.hoverKey == "win:pip" || floatingCallUI.hoverKey == "win:pip:cam"
	if showCamSwitch && pipW >= 80 {
		btn := selfPipSwitchBtnRect(px, py, pipW, pipH)
		btnAlpha := uint8(152)
		if floatingCallUI.hoverKey == "win:pip:cam" {
			btnAlpha = 220
		}
		boxAlpha(int(btn.X), int(btn.Y), int(btn.W), int(btn.H), 11, 0x000000, btnAlpha)
		callIconFit("Setting_20_Line", int(btn.X+btn.W/2), int(btn.Y+btn.H/2), 14, 14, 13, white)
	}
}

// drawSplitScreen1v1 renders Real Zalo PC's side-by-side Split-Screen mode
// (tileW = sw/2 - 3, tileH = 0.6 * tileW, vertically centered, 26px rgba(0,0,0,128) bars).
func (a *callState) drawSplitScreen1v1(sx, sy, sw, sh int, remoteCamOff bool) {
	fill(sx, sy, sw, sh, callWinStage)
	tileW := max(120, (sw-6)/2)
	tileH := min(sh-16, max(120, tileW*6/10))
	tileY := sy + (sh-tileH)/2
	leftX := sx
	rightX := sx + tileW + 6

	a.mu.Lock()
	remoteMicMuted := a.remoteMicMuted
	remoteSharing := a.remoteScreenShare
	sharing := a.screenSharing
	a.mu.Unlock()

	// Left Tile: Remote Peer
	fill(leftX, tileY, tileW, tileH, callWinTile)
	drewRemote := false
	if a.bridge != nil {
		if sharing && a.bridge.screenSurface != nil {
			drewRemote = drawVideoSurface(a.bridge.screenSurface, leftX, tileY, tileW, tileH, false, false)
		}
		if !drewRemote && (!remoteCamOff || remoteSharing) && (a.video || remoteSharing) && a.bridge.remoteVideoFresh(2500*time.Millisecond) && a.bridge.surface != nil {
			drewRemote = drawVideoSurface(a.bridge.surface, leftX, tileY, tileW, tileH, !remoteSharing, false)
		}
	}
	if !drewRemote {
		slot := callPeerSlot(a.thread, a.peerID)
		avaSz := min(95, max(48, min(tileW-32, tileH-48)))
		drawMemberAvatar(slot, a.peerID.String(), a.name, a.peerAvatarURL, leftX+(tileW-avaSz)/2, tileY+(tileH-26-avaSz)/2, avaSz)
	}
	tint(leftX, tileY+tileH-26, tileW, 26, 0x000000, 128)
	str(leftX+10, tileY+tileH-13, 13, trim(a.name, max(36, tileW-38), 13, 0), white, 0)
	if remoteMicMuted {
		ico("Mic-off_24_Filled", leftX+tileW-14, tileY+tileH-13, 14, callWinSlashRed)
	}

	// Right Tile: Local Self
	fill(rightX, tileY, tileW, tileH, callWinTile)
	paused := a.bridge != nil && a.bridge.paused.Load()
	muted := a.bridge != nil && a.bridge.muted.Load()
	placeholder := a.bridge != nil && !paused && a.bridge.selfCamPlaceholder.Load()
	drewSelf := false
	if !paused && !placeholder && a.bridge != nil {
		if img, gen, ok := callPipFrame(a.bridge, false); ok {
			drawRoundedDynamicNRGBA("call:split:self", gen, img, rightX, tileY, tileW, tileH, 0, 0, 0, 0, true)
			drewSelf = true
		} else if a.bridge.selfSurface != nil {
			drewSelf = drawVideoSurface(a.bridge.selfSurface, rightX, tileY, tileW, tileH, true, true)
		}
	}
	if !drewSelf {
		avaSz := min(76, max(44, min(tileW-32, tileH-48)))
		if paused {
			callIconFit("videocall_video_off", rightX+tileW/2, tileY+(tileH-26)/2, 32, 26, 26, callWinSub)
		} else {
			drawMemberAvatar(-1, a.selfID.String(), "Bạn", "", rightX+(tileW-avaSz)/2, tileY+(tileH-26-avaSz)/2, avaSz)
		}
	}
	tint(rightX, tileY+tileH-26, tileW, 26, 0x000000, 128)
	str(rightX+10, tileY+tileH-13, 13, "Bạn", white, 0)
	if muted {
		ico("Mic-off_24_Filled", rightX+tileW-14, tileY+tileH-13, 14, callWinSlashRed)
	}
}

type callPopupItem struct {
	label   string
	checked bool
	action  func()
}

func (a *callState) popupMenuSpec(x, y, w, h int) (menuRect rect, title string, items []callPopupItem) {
	a.mu.Lock()
	kind := a.activePopup
	video := a.video
	isGroup := a.isGroup
	splitOn := a.splitScreen
	spotOn := a.spotlightMode
	maxed := a.maximized
	sharing := a.screenSharing
	changing := a.screenChange
	connected := a.phase == callConnected
	a.mu.Unlock()
	if kind == "" {
		return rect{}, "", nil
	}
	if callWindowDetached() && activePaintSub != nil {
		maxed = activePaintSub.maximized
	}
	bl := a.barLayout(x, y, w, h)
	var anchorCX int
	switch kind {
	case "mic":
		title = "Chọn micro"
		anchorCX = int(bl.micCapsule.X + bl.micCapsule.W/2)
		cur := selectedAudio().Microphone
		addMic := func(devID, label string) {
			id := devID
			items = append(items, callPopupItem{
				label:   label,
				checked: cur == id,
				action: func() {
					if a != activeCall || a.released.Load() {
						return
					}
					a.closeActivePopup()
					notice(chooseCallAudio(a, true, id))
				},
			})
		}
		addMic("", "Mặc định của hệ thống")
		for _, dev := range callMicPopupCache {
			addMic(dev, dev)
		}
		items = append(items, callPopupItem{
			label: "Cài đặt âm thanh...",
			action: func() {
				a.closeActivePopup()
				a.showCallDevicesSheet()
			},
		})
	case "cam":
		title = "Chọn camera"
		anchorCX = int(bl.camCapsule.X + bl.camCapsule.W/2)
		items = a.cameraPopupItems()
		items = append(items, callPopupItem{
			label: "Cài đặt camera...",
			action: func() {
				a.closeActivePopup()
				cameraSettingsWithBack(func() {
					if activeCall == a {
						a.show()
					}
				})
			},
		})
	case "more":
		anchorCX = x + w - 24
		fullLabel := "Toàn màn hình"
		if maxed {
			fullLabel = "Thoát toàn màn hình"
		}
		items = append(items, callPopupItem{
			label: fullLabel,
			action: func() {
				a.closeActivePopup()
				if callWindowDetached() && activePaintSub != nil {
					activePaintSub.toggleMaximize()
					a.mu.Lock()
					a.maximized = activePaintSub.maximized
					a.mu.Unlock()
				} else {
					a.mu.Lock()
					a.maximized = !a.maximized
					a.mu.Unlock()
				}
			},
		})
		if video || isGroup {
			layLabel := "Chia đôi màn hình"
			if isGroup {
				if spotOn {
					layLabel = "Hiển thị dạng lưới"
				} else {
					layLabel = "Hiển thị người nói chính"
				}
			} else if splitOn {
				layLabel = "Dừng chia đôi màn hình"
			}
			items = append(items, callPopupItem{
				label: layLabel,
				action: func() {
					a.closeActivePopup()
					a.toggleSplitScreen()
				},
			})
			if connected {
				shLabel := "Chia sẻ màn hình"
				if changing != nil {
					shLabel = changing.label()
				} else if sharing {
					shLabel = "Dừng chia sẻ màn hình"
				}
				items = append(items, callPopupItem{
					label: shLabel,
					action: func() {
						a.closeActivePopup()
						a.screenShareAction()
					},
				})
			}
		}
		if isGroup {
			items = append(items,
				callPopupItem{
					label: "Người tham gia",
					action: func() {
						a.closeActivePopup()
						a.showParticipantsSheet()
					},
				},
				callPopupItem{
					label: "Thêm người",
					action: func() {
						a.closeActivePopup()
						a.showInviteParticipantSheet()
					},
				},
			)
		}
		items = append(items, callPopupItem{
			label: "Cài đặt",
			action: func() {
				a.closeActivePopup()
				a.showCallDevicesSheet()
			},
		})
	default:
		return rect{}, "", nil
	}

	const rowH = 34
	hdrH := 0
	if title != "" {
		hdrH = 30
		// Pin the settings entry while scrolling through long device lists.
		limit := max(3, (h-callBottomBarH-hdrH-28)/rowH)
		if len(items) > limit {
			a.deviceFirst = min(a.deviceFirst, len(items)-limit)
			last := items[len(items)-1]
			items = items[a.deviceFirst : a.deviceFirst+limit]
			items[limit-1] = last
		} else {
			a.deviceFirst = 0
		}
	}
	mw := min(244, max(180, w-24))
	mh := hdrH + len(items)*rowH + 12
	mx := anchorCX - mw/2
	if mx < x+8 {
		mx = x + 8
	}
	if mx+mw > x+w-8 {
		mx = max(x+8, x+w-8-mw)
	}
	my := max(y+8, int(bl.barRect.Y)-mh-6)
	return rr(mx, my, mw, mh), title, items
}

func (a *callState) scrollDevices(delta int) bool {
	if a == nil || delta == 0 {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activePopup != "cam" && a.activePopup != "mic" {
		return false
	}
	a.deviceFirst = max(0, a.deviceFirst-delta)
	return true
}

func (a *callState) drawActivePopup(x, y, w, h int) {
	mr, title, items := a.popupMenuSpec(x, y, w, h)
	if mr.W <= 0 || len(items) == 0 {
		return
	}
	mx, my, mw, mh := int(mr.X), int(mr.Y), int(mr.W), int(mr.H)
	// Real Zalo PC ZMenuSetting light card: r=10px, white bg, 1px solid #D8D8D8.
	boxAlpha(mx-2, my+2, mw+4, mh+4, 12, 0x000000, 76)
	box(mx, my, mw, mh, 10, white)
	strokeBox(mx, my, mw, mh, 10, 0xd8d8d8)

	cy := my + 6
	if title != "" {
		str(mx+14, cy+14, 12, title, 0x5a6981, 1)
		fill(mx+10, cy+28, mw-20, 1, 0xe8eaed)
		cy += 30
	}
	const rowH = 34
	for i, it := range items {
		ry := cy + i*rowH
		if floatingCallUI.hoverKey == fmt.Sprintf("win:popup:%d", i) {
			box(mx+4, ry+1, mw-8, rowH-2, 6, 0xf1f3f6)
		}
		textX := mx + 14
		maxW := mw - 28
		if title != "" {
			if it.checked {
				ico("Check_16_Line", mx+16, ry+rowH/2, 13, callWinBlue)
			}
			textX = mx + 30
			maxW = mw - 42
		}
		str(textX, ry+rowH/2, 13, trim(it.label, maxW, 13, 0), 0x081b3a, 0)
	}
}

func (a *callState) overlayCornerBtns(x, y, w int) (minBtn, closeBtn rect) {
	// Only shown in single-window overlay fallback (native OS titlebar owns min/max/close when detached).
	return rr(x+w-64, y+8, 26, 26), rr(x+w-34, y+8, 26, 26)
}

func (a *callState) draw() {
	x, y, w, h := a.bounds()
	centerX := x + w/2

	a.mu.Lock()
	video := a.video
	isGroup := a.isGroup
	statusText := a.status
	since := a.since
	phase := a.phase
	sharing := a.screenSharing
	changing := a.screenChange
	waitingForAudio := a.screenAudioReady != nil
	remoteSharing := a.remoteScreenShare
	remoteCamOff := a.remoteCamOff
	splitScreen := a.splitScreen
	localHold := a.localHold
	remoteHold := a.remoteHold
	pendingUpgrade := a.pendingVideoUpgrade
	warning := a.warning
	sigQ := a.signalQuality
	pttActive := a.pttActive
	peerAvatar := a.peerAvatarURL
	a.mu.Unlock()

	detached := callWindowDetached()
	if !detached {
		tint(0, 0, W, H, callWinScrim, 168)
		box(x-1, y-1, w+2, h+2, 9, callWinBorder)
	}

	// Stage fills y .. y + h - 50 (ZERO fake 48px dark header bar!).
	stageY, stageH := y, h-callBottomBarH
	barY := y + h - callBottomBarH
	fill(x, stageY, w, stageH, callWinStage)

	if isGroup {
		a.drawGroupStage(x, stageY, w, stageH)
	} else if video && splitScreen && !since.IsZero() {
		a.drawSplitScreen1v1(x, stageY, w, stageH, remoteCamOff)
	} else {
		drewStageVideo := false
		if sharing && a.bridge != nil && a.bridge.screenSurface != nil {
			drewStageVideo = drawVideoSurface(a.bridge.screenSurface, x, stageY, w, stageH, false, false)
		}
		remoteFresh := a.bridge != nil && a.bridge.remoteVideoFresh(2500*time.Millisecond)
		if !drewStageVideo && (video || remoteSharing) && (!remoteCamOff || remoteSharing) && remoteFresh && a.bridge != nil && a.bridge.surface != nil {
			drewStageVideo = drawVideoSurface(a.bridge.surface, x, stageY, w, stageH, !remoteSharing, false)
		}
		if drewStageVideo {
			if video {
				a.drawSelfPipTile(x, stageY, w, stageH)
			}
		} else {
			// Full-bleed blurred peer avatar backdrop + rgba(0,0,0,104) scrim over #1A1A1A.
			slot := callPeerSlot(a.thread, a.peerID)
			drawCallBlurredBackdrop(slot, a.peerID, peerAvatar, x, stageY, w, stageH)

			// Center Stage: 125x125 (voice) / 95x95 (video) avatar + 5px rgba(250,250,250,50) ring
			// + rotating 3px white arc (ZEffectRunRing) while dialing/ringing/connecting!
			avaD := 125
			if video {
				avaD = 95
			}
			cy := stageY + stageH/2 - 22
			drawCallThickRing(centerX, cy, avaD+10, 5.0, 0xfafafa, 50)
			if (since.IsZero() && phase != callEnded) || phase == callReconnecting {
				drawCallSpinnerArc(centerX, cy, avaD+16)
			}
			drawMemberAvatar(slot, a.peerID.String(), a.name, peerAvatar, centerX-avaD/2, cy-avaD/2, avaD)

			nameY := cy + avaD/2 + 24
			center(centerX, nameY, 18, trim(a.name, min(300, max(180, w-32)), 18, 1), white, 1)

			stageStatus := a.stageSubtitle(statusText, since, video, drewStageVideo, remoteCamOff)
			if stageStatus != "" {
				center(centerX, nameY+24, 14, trim(stageStatus, min(300, max(180, w-32)), 14, 0), white, 0)
			}
			if video {
				a.drawSelfPipTile(x, stageY, w, stageH)
			}
		}
	}

	// Optional 40px top device-warning strip (shifts top-left timer down by 40px like ZaloCall.exe).
	timerY := stageY
	if warning != "" && !pendingUpgrade {
		tint(x, stageY, w, 40, 0x3b1b1e, 224)
		center(centerX, stageY+20, 13, trim(warning, max(80, w-24), 13, 0), white, 0)
		timerY = stageY + 40
	}

	// Top-Left (0,0) Sharp Timer Box (62x33, r=0, rgba(0,0,0,128)) + 20x20 Gold Shield Badge!
	var hoveredTooltip string
	var hoverTipX, hoverTipY int
	hoverTipBelow := false
	if !since.IsZero() {
		timerStr := clockTime(time.Since(since))
		boxW := max(62, width(timerStr, 12, 1)+18)
		tint(x, timerY, boxW, 33, 0x000000, 128)
		timerCol := uint32(callWinSignalGood)
		if isGroup {
			timerCol = callWinSignalGroup
		}
		if sigQ == 2 {
			timerCol = white
		} else if sigQ <= 1 {
			timerCol = callWinAmber
		}
		center(x+boxW/2, timerY+16, 12, timerStr, timerCol, 1)

		shieldX, shieldY := x+boxW+8, timerY+6
		drawCallShieldBadge(shieldX, shieldY)
		if floatingCallUI.hoverKey == "win:shield" {
			hoveredTooltip = "Cuộc gọi bảo mật"
			hoverTipX, hoverTipY = shieldX+10, shieldY+20
			hoverTipBelow = true
		}
	}

	// Subtle top-right overlay Min/Close buttons ONLY when falling back to single-window mode.
	if !detached {
		minBtn, closeBtn := a.overlayCornerBtns(x, y, w)
		drawCorner := func(r rect, key, ic string, danger bool) {
			bg, al := uint32(0x000000), uint8(116)
			if floatingCallUI.hoverKey == key {
				if danger {
					bg, al = callWinEndRed, 235
				} else {
					al = 188
				}
			}
			boxAlpha(int(r.X), int(r.Y), int(r.W), int(r.H), 13, bg, al)
			ico(ic, int(r.X+r.W/2), int(r.Y+r.H/2), 14, white)
		}
		drawCorner(minBtn, "win:min", "videocall_minimize", false)
		drawCorner(closeBtn, "win:close", "Close_24_Line", true)
	}

	// Screen-share / remote hold status badge (top-center when active).
	pillY := timerY + 10
	if changing != nil {
		txt := "Đang dừng chia sẻ màn hình…"
		if changing.enable {
			txt = "Đang chuẩn bị chia sẻ · Nhấn nút chia sẻ để hủy"
			if changing.ctx.Err() != nil {
				txt = "Đang hủy chia sẻ màn hình…"
			}
		}
		pw := min(w-24, width(txt, 13, 1)+42)
		boxAlpha(centerX-pw/2, pillY, pw, 28, 14, callWinBlue, 230)
		ico("Window_24_Line", centerX-pw/2+16, pillY+14, 15, white)
		str(centerX-pw/2+30, pillY+14, 13, trim(txt, pw-40, 13, 1), white, 1)
		pillY += 34
	} else if sharing {
		txt := "Đang chia sẻ màn hình · Không có âm thanh hệ thống"
		if waitingForAudio {
			txt = "Đang chia sẻ màn hình · Đang mở âm thanh hệ thống…"
		} else if a.bridge != nil && a.bridge.systemAudio.Load() != nil {
			txt = "Đang chia sẻ màn hình và âm thanh hệ thống"
		}
		pw := min(w-24, width(txt, 13, 1)+42)
		boxAlpha(centerX-pw/2, pillY, pw, 28, 14, callWinGreenDark, 230)
		ico("Window_24_Line", centerX-pw/2+16, pillY+14, 15, white)
		str(centerX-pw/2+30, pillY+14, 13, trim(txt, pw-40, 13, 1), white, 1)
		pillY += 34
	} else if remoteSharing {
		txt := "Đang xem chia sẻ màn hình"
		pw := min(w-24, width(txt, 13, 1)+42)
		boxAlpha(centerX-pw/2, pillY, pw, 28, 14, callWinBlue, 230)
		ico("Window_24_Line", centerX-pw/2+16, pillY+14, 15, white)
		str(centerX-pw/2+30, pillY+14, 13, trim(txt, pw-40, 13, 1), white, 1)
		pillY += 34
	}
	if localHold || remoteHold {
		txt := "Đang giữ cuộc gọi"
		if !localHold && remoteHold {
			txt = "Đối phương đang giữ cuộc gọi"
		}
		pw := min(w-24, width(txt, 13, 1)+42)
		boxAlpha(centerX-pw/2, pillY, pw, 28, 14, callWinAmberDark, 230)
		ico("Pause_24_Filled", centerX-pw/2+16, pillY+14, 14, white)
		str(centerX-pw/2+30, pillY+14, 13, trim(txt, pw-40, 13, 1), white, 1)
	}

	// Incoming voice -> video upgrade consent banner (never auto-enables camera!).
	if pendingUpgrade {
		bw := min(w-32, 360)
		bx, by := centerX-bw/2, barY-54
		boxAlpha(bx, by, bw, 42, 8, 0x16181c, 236)
		strokeBoxAlpha(bx, by, bw, 42, 8, white, 36)
		str(bx+14, by+21, 13, trim("Chuyển sang gọi video?", bw-174, 13, 1), white, 1)
		box(bx+bw-156, by+7, 74, 28, 6, callWinBlue)
		center(bx+bw-119, by+21, 12, "Bật video", white, 1)
		box(bx+bw-76, by+7, 64, 28, 6, callWinBtnBG)
		center(bx+bw-44, by+21, 12, "Từ chối", white, 0)
	}

	// #_localStatus floating dark pill above 50px bar: Spacebar Push-to-Talk & OS speaker muted hint.
	muted := a.bridge != nil && a.bridge.muted.Load()
	spkMuted := a.bridge != nil && a.bridge.audio.muted.Load()
	if !pendingUpgrade && !a.hasOpenPopup() && (pttActive || muted || spkMuted) {
		var statusIcon, statusMsg string
		iconCol := uint32(white)
		switch {
		case pttActive:
			statusIcon = "Mic_24_Filled"
			statusMsg = "Đang mở mic tạm thời (nhả phím cách để tắt)"
			iconCol = callWinGreen
		case muted:
			statusIcon = "Mic-off_24_Filled"
			statusMsg = "Bạn đang tắt mic. Nhấn và giữ phím cách để mở mic tạm thời"
			iconCol = callWinSlashRed
		case spkMuted:
			statusIcon = "SpeakerOff_24_Filled"
			statusMsg = "Loa hoặc tai nghe của bạn đang ở chế độ im lặng. Vui lòng mở tiếng để nghe"
			iconCol = callWinAmber
		}
		pr := a.localStatusPillRect(x, y, w, h, timerY, statusMsg)
		pillX, pillTop, pillW, pillH := int(pr.X), int(pr.Y), int(pr.W), int(pr.H)
		boxAlpha(pillX, pillTop, pillW, pillH, 4, 0x000000, 230)
		ico(statusIcon, pillX+20, pillTop+pillH/2, 18, iconCol)
		str(pillX+36, pillTop+pillH/2, 13, trim(statusMsg, max(60, pillW-46), 13, 0), white, 0)
	}

	// 50px Solid #0A0A0A 3-Zone Bottom Control Bar (ZERO text labels under buttons — tooltips only!).
	bl := a.barLayout(x, y, w, h)
	fill(int(bl.barRect.X), int(bl.barRect.Y), int(bl.barRect.W), int(bl.barRect.H), callWinBottomBar)

	// Draw ZButtonWrapper capsules (Camera + ^, Mic + ^): r=19, 1.5px rgba(255,255,255,50) border, rgba(255,255,255,20) fill.
	drawCapsule := func(capRect rect, disabled bool) {
		rx, ry, rw, rh := int(capRect.X), int(capRect.Y), int(capRect.W), int(capRect.H)
		borderA := uint8(50)
		if disabled {
			borderA = 20
		}
		boxAlpha(rx, ry, rw, rh, 19, white, 20)
		strokeBoxAlpha(rx, ry, rw, rh, 19, white, borderA)
	}
	held := phase == callHeld || localHold || remoteHold
	camDisabled := !video && !isGroup || held && (!video || a.bridge != nil && a.bridge.paused.Load())
	drawCapsule(bl.camCapsule, camDisabled)
	drawCapsule(bl.micCapsule, held && muted)

	// Render every control icon in Left / Center / Right zones.
	for _, b := range bl.buttons {
		hKey := "win:bar:" + b.id
		hovered := floatingCallUI.hoverKey == hKey
		if hovered && b.tooltip != "" {
			hoveredTooltip = b.tooltip
			hoverTipX, hoverTipY = b.cx, int(bl.barRect.Y)
			hoverTipBelow = false
		}
		switch b.id {
		case "end":
			bg := uint32(callWinEndRed)
			if hovered {
				bg = callWinEndRedHover
			}
			circle(b.cx-20, b.cy-20, 40, bg)
			callIconFit(b.icon, b.cx, b.cy, 26, 20, 20, white)
		case "cam", "mic":
			if hovered && !b.disabled {
				circle(b.cx-19, b.cy-19, 38, callWinCapsuleHover)
			}
			col := uint32(white)
			if b.disabled {
				col = 0x6e6e6e
			}
			callIconFit(b.icon, b.cx, b.cy, 22, 20, 20, col)
			if b.off && !b.disabled {
				drawCallRedSlash(b.cx, b.cy, 24)
			}
		case "cam_menu", "mic_menu":
			if hovered && !b.disabled {
				circle(b.cx-18, b.cy-18, 36, callWinCapsuleHover)
			}
			col := uint32(white)
			if b.disabled {
				col = 0x6e6e6e
			}
			ico(b.icon, b.cx, b.cy, 15, col)
		default:
			if hovered && !b.disabled {
				circleAlpha(b.cx-20, b.cy-20, 40, white, 50)
			} else if b.active {
				circleAlpha(b.cx-20, b.cy-20, 40, callWinGreen, 60)
			}
			col := uint32(white)
			if b.disabled {
				col = 0x555555
			} else if b.active && b.id == "share" {
				col = callWinGreen
			}
			callIconFit(b.icon, b.cx, b.cy, 22, 20, 20, col)
		}
	}

	// Render active light ZMenuSetting / device dropup popup above bottom bar.
	a.drawActivePopup(x, y, w, h)

	// Render hover tooltip (never overlaps open popup menu).
	if hoveredTooltip != "" && !a.hasOpenPopup() {
		drawCallTooltip(hoveredTooltip, hoverTipX, hoverTipY, x, x+w, hoverTipBelow)
	}
}

// =============================================================================
// 50px After-Call Bar (#_aftercallBottomWidget: Close × + Call Back)
// =============================================================================

type afterCallState struct {
	thread     model.ID
	peerID     model.ID
	name       string
	avatarURL  string
	video      bool
	reasonText string
	until      time.Time
	screen     *deskSheet
	hoverKey   string
}

var afterCall *afterCallState

func enterAfterCallState(thread, peerID model.ID, name, avatarURL string, video bool, reasonText string, prevSheet *deskSheet) {
	if strings.TrimSpace(reasonText) == "" {
		reasonText = "Kết thúc"
	}
	st := &afterCallState{
		thread:     thread,
		peerID:     peerID,
		name:       name,
		avatarURL:  avatarURL,
		video:      video,
		reasonText: reasonText,
		until:      time.Now().Add(afterCallAutoCloseDur),
	}
	afterCall = st
	if callSubWin != nil && !callSubWin.closing {
		if sheet != nil && prevSheet != nil && sheet == prevSheet {
			dismissSheet()
		}
		callSubWin.dirty = true
		wakeUI()
		return
	}
	if prevSheet != nil && sheet == prevSheet {
		dismissSheet()
	}
	d := newSheet("Kết thúc cuộc gọi", nil)
	d.panel = &afterCallPanel{}
	st.screen = d
	wakeUI()
}

func dismissAfterCall() {
	st := afterCall
	afterCall = nil
	if st != nil && st.screen != nil && sheet == st.screen {
		dismissSheet()
	}
	if activeCall == nil && callSubWin != nil {
		closeCallSubWindow()
	}
}

func tickAfterCall(now time.Time) bool {
	if afterCall == nil {
		return false
	}
	if !afterCall.until.IsZero() && now.After(afterCall.until) {
		dismissAfterCall()
		return true
	}
	return false
}

func (ac *afterCallState) bounds(detached bool) (int, int, int, int) {
	if detached {
		return 0, 0, W, H
	}
	var w, h int
	if ac.video {
		w = min(960, max(480, W-48))
		h = min(H-32, max(360, w*9/16))
	} else {
		h = min(695, max(400, H-32))
		w = min(W-24, max(420, h*452/695))
	}
	return (W - w) / 2, (H - h) / 2, w, h
}

func (ac *afterCallState) buttonRects(x, y, w, h int) (closeBtn, callbackBtn rect) {
	barY := y + h - callBottomBarH
	cy := barY + callBottomBarH/2
	centerX := x + w/2
	// Two 40x40 circles with 30px spacing: centers at centerX - 35 and centerX + 35.
	return rr(centerX-55, cy-20, 40, 40), rr(centerX+15, cy-20, 40, 40)
}

func (ac *afterCallState) draw(x, y, w, h int, detached bool) {
	if ac == nil {
		return
	}
	if !detached {
		tint(0, 0, W, H, callWinScrim, 168)
		box(x-1, y-1, w+2, h+2, 9, callWinBorder)
	}
	stageH := h - callBottomBarH
	barY := y + stageH
	centerX := x + w/2

	slot := callPeerSlot(ac.thread, ac.peerID)
	drawCallBlurredBackdrop(slot, ac.peerID, ac.avatarURL, x, y, w, stageH)

	avaD := 125
	if ac.video {
		avaD = 95
	}
	cy := y + stageH/2 - 22
	drawCallThickRing(centerX, cy, avaD+10, 5.0, 0xfafafa, 50)
	drawMemberAvatar(slot, ac.peerID.String(), ac.name, ac.avatarURL, centerX-avaD/2, cy-avaD/2, avaD)

	nameY := cy + avaD/2 + 24
	center(centerX, nameY, 18, trim(ac.name, min(300, max(180, w-32)), 18, 1), white, 1)
	center(centerX, nameY+24, 14, trim(ac.reasonText, min(300, max(180, w-32)), 14, 0), white, 0)

	// 50px solid #000000 After-Call bar (#_aftercallBottomWidget).
	fill(x, barY, w, callBottomBarH, callWinAfterBar)
	closeBtn, callbackBtn := ac.buttonRects(x, y, w, h)

	closeBg := uint32(callWinEndRed)
	if ac.hoverKey == "after:close" {
		closeBg = callWinEndRedHover
	}
	circle(int(closeBtn.X), int(closeBtn.Y), 40, closeBg)
	ico("Close_24_Line", int(closeBtn.X+20), int(closeBtn.Y+20), 18, white)

	cbBg := uint32(callWinGreen)
	if ac.hoverKey == "after:callback" {
		cbBg = callWinGreenHover
	}
	circle(int(callbackBtn.X), int(callbackBtn.Y), 40, cbBg)
	cbIcon := callIncomingAudioAcceptIcon
	if ac.video {
		cbIcon = "videocall_video_on"
	}
	callIconFit(cbIcon, int(callbackBtn.X+20), int(callbackBtn.Y+20), 22, 20, 18, white)

	if ac.hoverKey == "after:close" {
		drawCallTooltip("Thoát", int(closeBtn.X+20), barY, x, x+w, false)
	} else if ac.hoverKey == "after:callback" {
		drawCallTooltip("Gọi lại", int(callbackBtn.X+20), barY, x, x+w, false)
	}
}

func (ac *afterCallState) motion(x, y, w, h, mx, my int) bool {
	if ac == nil {
		return false
	}
	closeBtn, callbackBtn := ac.buttonRects(x, y, w, h)
	next := ""
	switch {
	case rectContainsPt(closeBtn, mx, my):
		next = "after:close"
	case rectContainsPt(callbackBtn, mx, my):
		next = "after:callback"
	}
	if next != ac.hoverKey {
		ac.hoverKey = next
		return true
	}
	return false
}

func (ac *afterCallState) click(x, y, w, h, mx, my int) bool {
	if ac == nil {
		return false
	}
	closeBtn, callbackBtn := ac.buttonRects(x, y, w, h)
	if rectContainsPt(closeBtn, mx, my) {
		dismissAfterCall()
		return true
	}
	if rectContainsPt(callbackBtn, mx, my) {
		thread, peerID, name, vid := ac.thread, ac.peerID, ac.name, ac.video
		dismissAfterCall()
		if !redialFromCallCard(thread, vid) && peerID != "" {
			beginCall(name, zalo.MediaCallConfig{CalleeID: peerID, IsVideo: vid}, nil)
		}
		return true
	}
	return true
}

type afterCallPanel struct{}

func (p *afterCallPanel) draw(*deskSheet) {
	if afterCall == nil {
		return
	}
	x, y, w, h := afterCall.bounds(false)
	afterCall.draw(x, y, w, h, false)
}

func (p *afterCallPanel) click(_ *deskSheet, mx, my int, right bool) {
	if right || afterCall == nil {
		return
	}
	x, y, w, h := afterCall.bounds(false)
	if mx < x || mx >= x+w || my < y || my >= y+h {
		dismissAfterCall()
		return
	}
	afterCall.click(x, y, w, h, mx, my)
}

func (p *afterCallPanel) scroll(*deskSheet, int) {}
func (p *afterCallPanel) key(_ *deskSheet, code int, _ bool) bool {
	if code == 27 {
		dismissAfterCall()
		return true
	}
	return false
}
func (p *afterCallPanel) onInput(*deskSheet) {}
func (p *afterCallPanel) poll(*deskSheet) bool {
	return tickAfterCall(time.Now())
}
func (p *afterCallPanel) close() {
	if afterCall != nil && afterCall.screen != nil {
		afterCall = nil
	}
}

func (a *callState) spotlightParticipant(list []callParticipant) (int, bool) {
	if len(list) == 0 {
		return -1, false
	}
	a.mu.Lock()
	spotMode := a.spotlightMode
	spotID := a.spotlightID
	a.mu.Unlock()
	for i, p := range list {
		if p.SharingScreen {
			return i, true
		}
	}
	if !spotMode {
		return -1, false
	}
	if spotID != "" {
		for i, p := range list {
			if p.ID == spotID {
				return i, true
			}
		}
	}
	for i, p := range list {
		if p.Speaking && !p.IsSelf {
			return i, true
		}
	}
	for i, p := range list {
		if p.Speaking {
			return i, true
		}
	}
	for i, p := range list {
		if !p.IsSelf && p.State == "connected" {
			return i, true
		}
	}
	return 0, true
}

func (a *callState) groupSpotlightRects(sx, sy, sw, sh int) (tiles []callGridTileRect, active bool) {
	list := a.activeParticipants()
	spotIdx, ok := a.spotlightParticipant(list)
	if !ok || spotIdx < 0 || spotIdx >= len(list) {
		return nil, false
	}
	const pad = 10
	const gap = 8
	if len(list) == 1 {
		return []callGridTileRect{{
			x: sx + pad, y: sy + pad, w: max(120, sw-pad*2), h: max(96, sh-pad*2),
			participant: list[0],
		}}, true
	}
	stripH := min(104, max(74, sh/4))
	mainH := max(120, sh-pad*2-gap-stripH)
	tiles = append(tiles, callGridTileRect{
		x: sx + pad, y: sy + pad, w: max(140, sw-pad*2), h: mainH,
		participant: list[spotIdx],
	})
	others := make([]callParticipant, 0, len(list)-1)
	for i, p := range list {
		if i != spotIdx {
			others = append(others, p)
		}
	}
	maxStrip := min(len(others), max(1, (sw-pad*2+gap)/120))
	tw := max(96, (sw-pad*2-gap*(maxStrip-1))/maxStrip)
	stripY := sy + pad + mainH + gap
	for i := 0; i < maxStrip; i++ {
		tiles = append(tiles, callGridTileRect{
			x: sx + pad + i*(tw+gap), y: stripY, w: tw, h: stripH,
			participant: others[i],
		})
	}
	return tiles, true
}

func (a *callState) drawGroupStage(sx, sy, sw, sh int) {
	var tiles []callGridTileRect
	page, totalPages := 0, 1
	if spotTiles, ok := a.groupSpotlightRects(sx, sy, sw, sh); ok {
		tiles = spotTiles
	} else {
		tiles, page, totalPages = a.groupTileRects(sx, sy, sw, sh)
	}

	a.mu.Lock()
	video := a.video
	remoteShare := a.remoteScreenShare
	a.mu.Unlock()

	primaryRemoteID := model.ID("")
	for _, tile := range tiles {
		p := tile.participant
		if !p.IsSelf && p.State == "connected" && p.SharingScreen {
			remoteShare = true
			primaryRemoteID = p.ID
			break
		}
	}
	if primaryRemoteID == "" {
		for _, tile := range tiles {
			p := tile.participant
			if !p.IsSelf && p.Speaking && !p.CamOff {
				primaryRemoteID = p.ID
				break
			}
		}
	}
	if primaryRemoteID == "" {
		for _, tile := range tiles {
			p := tile.participant
			if !p.IsSelf && p.State == "connected" && !p.CamOff {
				primaryRemoteID = p.ID
				break
			}
		}
	}

	for _, tile := range tiles {
		p := tile.participant
		if p.Speaking {
			box(tile.x-2, tile.y-2, tile.w+4, tile.h+4, 8, callWinTileRing)
		} else if floatingCallUI.hoverKey == "win:tile:"+p.ID.String() {
			box(tile.x-1, tile.y-1, tile.w+2, tile.h+2, 7, callWinBorder)
		}
		box(tile.x, tile.y, tile.w, tile.h, 6, callWinTile)

		drewVideo := false
		if a.bridge != nil {
			if p.IsSelf {
				if p.SharingScreen && a.bridge.screenSurface != nil {
					drewVideo = drawVideoSurface(a.bridge.screenSurface, tile.x+2, tile.y+2, tile.w-4, tile.h-4, false, false)
				} else if video && !p.CamOff && !a.bridge.paused.Load() && !a.bridge.selfCamPlaceholder.Load() && a.bridge.selfSurface != nil {
					drewVideo = drawVideoSurface(a.bridge.selfSurface, tile.x+2, tile.y+2, tile.w-4, tile.h-4, true, true)
				}
			} else if p.ID == primaryRemoteID && (video || remoteShare) && (!p.CamOff || p.SharingScreen) && a.bridge.remoteVideoFresh(2500*time.Millisecond) && a.bridge.surface != nil {
				drewVideo = drawVideoSurface(a.bridge.surface, tile.x+2, tile.y+2, tile.w-4, tile.h-4, !p.SharingScreen, false)
			}
		}

		if !drewVideo {
			avaSize := min(64, min(tile.w-24, tile.h-36))
			if avaSize < 32 {
				avaSize = 32
			}
			ax := tile.x + (tile.w-avaSize)/2
			ay := tile.y + (tile.h-avaSize)/2 - 8
			drawMemberAvatar(p.Slot, p.ID.String(), p.Name, "", ax, ay, avaSize)

			if p.State != "connected" {
				st := "Đang vào"
				col := uint32(callWinSub)
				switch p.State {
				case "busy":
					st, col = "Máy bận", callWinAmber
				case "rejected":
					st, col = "Đã từ chối", callWinEndRed
				}
				center(tile.x+tile.w/2, ay+avaSize+12, 11, st, col, 0)
			}
		}

		tint(tile.x, tile.y+tile.h-26, tile.w, 26, 0x000000, 128)
		nameLeft := tile.x + 8
		if p.Role == "host" {
			ico("crown", nameLeft+7, tile.y+tile.h-13, 13, callWinAmber)
			nameLeft += 18
		}
		badgeW := 8
		if p.MicMuted {
			badgeW += 20
		}
		if p.CamOff {
			badgeW += 20
		}
		if p.SharingScreen {
			badgeW += 20
		}
		label := p.Name
		if p.IsSelf {
			label = p.Name + " (Bạn)"
		}
		str(nameLeft, tile.y+tile.h-13, 12, trim(label, max(24, tile.w-(nameLeft-tile.x)-badgeW), 12, 0), white, 0)

		bx := tile.x + tile.w - 14
		if p.MicMuted {
			ico("Mic-off_24_Filled", bx, tile.y+tile.h-13, 13, callWinSlashRed)
			bx -= 20
		}
		if p.CamOff {
			callIconFit("videocall_video_off", bx, tile.y+tile.h-13, 16, 13, 13, callWinSub)
			bx -= 20
		}
		if p.SharingScreen {
			ico("Window_24_Line", bx, tile.y+tile.h-13, 13, callWinGreen)
		}
	}

	if totalPages > 1 {
		py := sy + sh - 18
		cx := sx + sw/2
		box(cx-64, py-11, 128, 22, 11, callWinTile)
		prevCol := uint32(callWinText)
		if page <= 0 {
			prevCol = callWinMutedText
		}
		nextCol := uint32(callWinText)
		if page+1 >= totalPages {
			nextCol = callWinMutedText
		}
		center(cx-44, py, 13, "‹", prevCol, 1)
		center(cx, py, 12, fmt.Sprintf("%d / %d", page+1, totalPages), callWinSub, 0)
		center(cx+44, py, 13, "›", nextCol, 1)
	}
}

func (a *callState) click(mx, my int) {
	detached := callWindowDetached()
	x, y, w, h := a.bounds()
	if mx < x || mx >= x+w || my < y || my >= y+h {
		if a.closeActivePopup() {
			return
		}
		if !detached {
			a.minimize()
		}
		return
	}

	// 1. Active device / More popup menu click.
	if a.hasOpenPopup() {
		mr, title, items := a.popupMenuSpec(x, y, w, h)
		if rectContainsPt(mr, mx, my) {
			cy := int(mr.Y) + 6
			if title != "" {
				cy += 30
			}
			idx := (my - cy) / 34
			if my >= cy && idx >= 0 && idx < len(items) && items[idx].action != nil {
				items[idx].action()
			}
			return
		}
		a.closeActivePopup()
		// Fall through if user clicked another bottom-bar button directly.
	}

	// 2. Single-window overlay corner Min / Close buttons (no fake 48px header!).
	if !detached {
		minBtn, closeBtn := a.overlayCornerBtns(x, y, w)
		if rectContainsPt(closeBtn, mx, my) {
			a.hangupFromUI()
			return
		}
		if rectContainsPt(minBtn, mx, my) {
			a.minimize()
			return
		}
	}

	// 3. 50px Bottom Control Bar clicks.
	bl := a.barLayout(x, y, w, h)
	if rectContainsPt(bl.barRect, mx, my) {
		for _, b := range bl.buttons {
			if rectContainsPt(b.rect, mx, my) {
				if !b.disabled && b.action != nil {
					b.action()
				}
				return
			}
		}
		return
	}

	stageY, stageH := y, h-callBottomBarH

	// 4. Pending voice -> video upgrade banner clicks.
	a.mu.Lock()
	pendingUpgrade := a.pendingVideoUpgrade
	isGroup := a.isGroup
	video := a.video
	splitScreen := a.splitScreen
	a.mu.Unlock()
	if pendingUpgrade {
		centerX := x + w/2
		bw := min(w-32, 360)
		bx, by := centerX-bw/2, stageY+stageH-54
		if my >= by && my <= by+42 && mx >= bx && mx <= bx+bw {
			if mx >= bx+bw-156 && mx <= bx+bw-82 {
				_ = a.acceptVideoUpgrade()
				return
			}
			if mx >= bx+bw-76 && mx <= bx+bw-12 {
				a.declineVideoUpgrade()
				return
			}
		}
	}

	// 5. Collapsible & draggable 1-1 Self-PiP (normal mode only).
	if !isGroup && video && !splitScreen && my >= stageY && my < stageY+stageH {
		collapseBtn := a.selfPipCollapseBtnRect(x, stageY, w, stageH)
		if rectContainsPt(collapseBtn, mx, my) {
			a.toggleSelfPipCollapsed()
			return
		}
		px, py, pw, ph := a.selfPipRect(x, stageY, w, stageH)
		if pw > 0 && mx >= px && mx < px+pw && my >= py && my < py+ph {
			placeholder := a.bridge != nil && !a.bridge.paused.Load() && a.bridge.selfCamPlaceholder.Load()
			switchBtn := selfPipSwitchBtnRect(px, py, pw, ph)
			if (placeholder || floatingCallUI.hoverKey == "win:pip" || floatingCallUI.hoverKey == "win:pip:cam") && rectContainsPt(switchBtn, mx, my) {
				cameraSettingsWithBack(func() {
					if activeCall == a {
						a.show()
					}
				})
				return
			}
			floatingCallUI.selfPipDragging = true
			floatingCallUI.selfPipStartX = mx
			floatingCallUI.selfPipStartY = my
			floatingCallUI.selfPipOrigX = px
			floatingCallUI.selfPipOrigY = py
			return
		}
	}

	// 6. Group stage clicks (pagination + tile spotlight / host actions).
	if isGroup && my >= stageY && my < stageY+stageH {
		var tiles []callGridTileRect
		page, totalPages := 0, 1
		if spotTiles, ok := a.groupSpotlightRects(x, stageY, w, stageH); ok {
			tiles = spotTiles
		} else {
			tiles, page, totalPages = a.groupTileRects(x, stageY, w, stageH)
		}
		if totalPages > 1 {
			py := stageY + stageH - 18
			cx := x + w/2
			if my >= py-14 && my <= py+14 && mx >= cx-68 && mx <= cx+68 {
				a.mu.Lock()
				if mx < cx {
					if page > 0 {
						a.participantPage = page - 1
					}
				} else if page+1 < totalPages {
					a.participantPage = page + 1
				}
				a.mu.Unlock()
				return
			}
		}
		for _, tile := range tiles {
			if mx >= tile.x && mx < tile.x+tile.w && my >= tile.y && my < tile.y+tile.h {
				if a.canHostControl() && !tile.participant.IsSelf {
					a.showHostMemberActions(tile.participant)
					return
				}
				a.mu.Lock()
				if a.spotlightMode && a.spotlightID == tile.participant.ID {
					a.spotlightMode = false
					a.spotlightID = ""
				} else {
					a.spotlightMode = true
					a.spotlightID = tile.participant.ID
				}
				a.mu.Unlock()
				return
			}
		}
	}
}

func (a *callState) indicator() string {
	if a == nil {
		return ""
	}
	a.mu.Lock()
	name := a.name
	status := a.status
	since := a.since
	video := a.video
	isGroup := a.isGroup
	held := a.localHold || a.remoteHold
	sharing := a.screenSharing
	pCount := 0
	for _, p := range a.participants {
		if p.State != "left" && p.State != "kicked" {
			pCount++
		}
	}
	a.mu.Unlock()

	if since.IsZero() {
		return fmt.Sprintf("%s · %s", status, name)
	}
	prefix := "Đang gọi thoại"
	if isGroup {
		prefix = fmt.Sprintf("Cuộc gọi nhóm (%d)", max(1, pCount))
	} else if video {
		prefix = "Đang gọi video"
	}
	if held {
		prefix = "Đang giữ cuộc gọi"
	}
	out := fmt.Sprintf("%s · %s · %s", prefix, name, clockTime(time.Since(since)))
	if sharing {
		out += " · Chia sẻ màn hình"
	}
	return out
}

// --- Floating Call Widgets: Real Zalo PC Blue Incoming Popup (ZCalleeWindow),
//     300x200 Minimized Mini-PiP (ZCallMiniMainWindow), Repeated-Reject Snackbar &
//     Cross-Wave Contract (scene.go / events.go) ---

var floatingCallUI struct {
	miniCustomPos   bool
	miniX, miniY    int
	miniDragging    bool
	miniDragMoved   bool
	miniDragStartX  int
	miniDragStartY  int
	miniDragOrigX   int
	miniDragOrigY   int
	selfPipDragging bool
	selfPipStartX   int
	selfPipStartY   int
	selfPipOrigX    int
	selfPipOrigY    int
	hoverKey        string
}

func resetFloatingCallDragState() {
	floatingCallUI.miniDragging = false
	floatingCallUI.miniDragMoved = false
	floatingCallUI.selfPipDragging = false
	floatingCallUI.hoverKey = ""
}

func activeIncomingCallOffer() *callOffer {
	if online == nil || online.offer == nil || online.offer.call == nil {
		return nil
	}
	if !online.offer.presented || screenLock.open() || activeCall != nil {
		return nil
	}
	if time.Now().After(online.offer.until) {
		return nil
	}
	return online.offer
}

func incomingCallTypeLabel(o *callOffer) string {
	if o == nil || o.call == nil {
		return "Cuộc gọi thoại đến"
	}
	if o.call.IsGroup {
		if o.call.IsVideo {
			return "Cuộc gọi video nhóm đến"
		}
		return "Cuộc gọi nhóm đến"
	}
	if o.call.IsVideo {
		return "Cuộc gọi video đến"
	}
	return "Cuộc gọi thoại đến"
}

// incomingPopupSubtitle returns exact ZCalleeWindow (ZaloCall.exe) subtitle copy.
func incomingPopupSubtitle(o *callOffer) string {
	if o == nil || o.call == nil {
		return "Zalo: Cuộc gọi thoại đến"
	}
	if o.call.IsGroup {
		if o.callerName != "" && o.callerName != "Người dùng Zalo" {
			return o.callerName + " mời bạn vào cuộc gọi nhóm"
		}
		if o.call.IsVideo {
			return "Zalo: Cuộc gọi video nhóm đến"
		}
		return "Zalo: Cuộc gọi nhóm đến"
	}
	if o.call.IsVideo {
		return "Zalo: Cuộc gọi video đến"
	}
	return "Zalo: Cuộc gọi thoại đến"
}

type incomingPopupGeom struct {
	card                 rect
	dismissBtn           rect // 22x22 top-right × ("Bỏ qua")
	declineBtn           rect // 48x48 red #EF4E49
	acceptBtn            rect // 48x48 pulsing green #00C578
	acceptNoCamBtn       rect // 300x40 translucent "Trả lời không mở camera" bar (video/group ONLY)
	acceptAudioBtn       rect // maps to acceptBtn (voice) or acceptNoCamBtn (video/group)
	acceptVideoBtn       rect // maps to acceptBtn (video/group)
	hasVideoAccept       bool
	declineCX, declineCY int
	acceptCX, acceptCY   int
	audioCX, audioCY     int
	videoCX, videoCY     int
}

// incomingPopupGeometry computes exact ZCalleeWindow geometry:
// bottom-right (10px inset), 344x232 (voice) / 344x291 (video/group),
// top-right 22x22 ×, two 48x48 circles (30px gap), plus 300x40 cam-off bar on video/group.
func incomingPopupGeometry(o *callOffer) incomingPopupGeom {
	isVidOrGrp := o != nil && o.call != nil && (o.call.IsVideo || o.call.IsGroup)
	var x, y, w, h int
	if incomingCallDetached() {
		w, h = W, H
		x, y = 0, 0
	} else {
		w = min(344, max(260, W-16))
		h = 232
		if isVidOrGrp {
			h = 291
		}
		x = max(8, W-w-10)
		y = max(titleH+8, H-h-10)
	}
	g := incomingPopupGeom{
		card:           rr(x, y, w, h),
		dismissBtn:     rr(x+w-32, y+10, 22, 22),
		hasVideoAccept: isVidOrGrp,
	}
	const btnR = 24
	// Two 48x48 circles with 30px gap -> centers at centerX - 39 and centerX + 39.
	if isVidOrGrp {
		btnY := y + 186
		g.declineCX, g.declineCY = x+w/2-39, btnY
		g.acceptCX, g.acceptCY = x+w/2+39, btnY
		g.declineBtn = rr(g.declineCX-btnR, g.declineCY-btnR, 48, 48)
		g.acceptBtn = rr(g.acceptCX-btnR, g.acceptCY-btnR, 48, 48)
		g.acceptVideoBtn = g.acceptBtn
		g.videoCX, g.videoCY = g.acceptCX, g.acceptCY

		barW := min(300, w-24)
		barX := x + (w-barW)/2
		barY := y + h - 52 // 20px below Row 0, 12px bottom margin
		g.acceptNoCamBtn = rr(barX, barY, barW, 40)
		g.acceptAudioBtn = g.acceptNoCamBtn
		g.audioCX, g.audioCY = barX+barW/2, barY+20
	} else {
		btnY := y + h - 46
		g.declineCX, g.declineCY = x+w/2-39, btnY
		g.acceptCX, g.acceptCY = x+w/2+39, btnY
		g.declineBtn = rr(g.declineCX-btnR, g.declineCY-btnR, 48, 48)
		g.acceptBtn = rr(g.acceptCX-btnR, g.acceptCY-btnR, 48, 48)
		g.acceptAudioBtn = g.acceptBtn
		g.audioCX, g.audioCY = g.acceptCX, g.acceptCY
	}
	return g
}

type miniBarGeom struct {
	card       rect
	videoArea  rect
	shareBtn   rect // 40x40 Share Screen (video/group/sharing) or Mic Mute (1-1 voice)
	muteBtn    rect // alias for voice mic mute / primary left-center action
	hangupBtn  rect // 40x40 Red End Call (#EF4E49)
	restoreBtn rect // 40x40 Bottom-Right Expand Window
	isVideoPiP bool
}

// A group state event can update a single participant without changing
// the direct-call flags. Only connected senders can supply a live image.
// The caller holds a.mu.
func (a *callState) miniRemoteMediaLocked() (camera, sharing bool) {
	if !a.isGroup || len(a.participants) == 0 {
		return a.video && !a.remoteCamOff, a.remoteScreenShare
	}
	for _, p := range a.participants {
		if p.IsSelf || p.State != "connected" {
			continue
		}
		camera = camera || a.video && !p.CamOff
		sharing = sharing || p.SharingScreen
	}
	return camera, sharing
}

// minimizedCallBarGeometry computes exact ZCallMiniMainWindow geometry:
// 300x200 anchored top-right (W-340, 64 clamped inside window), draggable,
// with 40x40 Share/Mic, End Call, and Expand controls in the bottom fade bar.
func minimizedCallBarGeometry(a *callState) miniBarGeom {
	if a == nil {
		return miniBarGeom{}
	}
	a.mu.Lock()
	_, remoteSharing := a.miniRemoteMediaLocked()
	isVid := a.video || a.screenSharing || remoteSharing
	a.mu.Unlock()

	w, h := 300, 200
	if W > 32 && w > W-16 {
		w = max(200, W-16)
	}
	if H > titleH+60 && h > H-titleH-16 {
		h = max(140, H-titleH-16)
	}
	minX := 8
	maxX := max(minX, W-w-8)
	minY := titleH + 8
	maxY := max(minY, H-h-8)

	var x, y int
	if floatingCallUI.miniCustomPos {
		x = max(minX, min(maxX, floatingCallUI.miniX))
		y = max(minY, min(maxY, floatingCallUI.miniY))
	} else {
		x = max(minX, min(maxX, W-340))
		y = max(minY, min(maxY, 64))
	}
	g := miniBarGeom{
		card:       rr(x, y, w, h),
		videoArea:  rr(x, y, w, h),
		isVideoPiP: isVid,
	}
	const btnSz = 40
	by := y + h - 48
	// Bottom-right Expand button + centered pair (Share/Mic + Red End Call).
	g.restoreBtn = rr(x+w-48, by, btnSz, btnSz)
	centerZoneW := max(110, w-64)
	cx := x + centerZoneW/2
	g.shareBtn = rr(cx-46, by, btnSz, btnSz)
	g.muteBtn = g.shareBtn
	g.hangupBtn = rr(cx+6, by, btnSz, btnSz)
	return g
}

type rejectSnackbarGeom struct {
	card        rect
	settingsBtn rect
	closeBtn    rect
}

func rejectSnackbarGeometry() rejectSnackbarGeom {
	w := min(470, max(280, W-32))
	h := 46
	x := (W - w) / 2
	y := max(titleH+12, H-h-20)
	return rejectSnackbarGeom{
		card:        rr(x, y, w, h),
		settingsBtn: rr(x+w-102, y+9, 68, 28),
		closeBtn:    rr(x+w-30, y+9, 24, 28),
	}
}

func rectContainsPt(r rect, x, y int) bool {
	return r.W > 0 && r.H > 0 && x >= int(r.X) && x < int(r.X+r.W) && y >= int(r.Y) && y < int(r.Y+r.H)
}

// drawFloatingIncomingCallPopup renders Real Zalo PC's ZCalleeWindow:
// bright Zalo Blue (#3989FF), bottom-right (10px inset), 344x232 / 344x291,
// top-right 22x22 ×, 60x60 avatar, 2 icon-only 48x48 circles (Decline + pulsing Accept),
// and on video/group calls a 300x40 translucent "Trả lời không mở camera" bar.
func drawFloatingIncomingCallPopup(o *callOffer) {
	if o == nil || o.call == nil {
		return
	}
	g := incomingPopupGeometry(o)
	x, y, w, h := int(g.card.X), int(g.card.Y), int(g.card.W), int(g.card.H)
	centerX := x + w/2

	// Subtle drop shadow (single-window fallback only) + frameless solid Zalo Blue #3989FF card.
	if !incomingCallDetached() {
		boxAlpha(x-3, y+2, w+6, h+6, 6, 0x000000, 96)
	}
	fill(x, y, w, h, callWinIncomingBlue)
	strokeBoxAlpha(x, y, w, h, 0, white, 40)

	// Top-right 22x22 Dismiss × ("Bỏ qua") with thin white border.
	if floatingCallUI.hoverKey == "in:dismiss" {
		tint(int(g.dismissBtn.X), int(g.dismissBtn.Y), int(g.dismissBtn.W), int(g.dismissBtn.H), 0x000000, 100)
	}
	strokeBoxAlpha(int(g.dismissBtn.X), int(g.dismissBtn.Y), int(g.dismissBtn.W), int(g.dismissBtn.H), 0, white, 180)
	ico("Close_24_Line", int(g.dismissBtn.X+g.dismissBtn.W/2), int(g.dismissBtn.Y+g.dismissBtn.H/2), 12, white)

	displayName, avatar, slot := resolveIncomingOfferIdentity(o)
	if avatar == "" {
		avatar = o.callerAvatar
	}
	if slot < 0 {
		slot = o.callerSlot
	}
	uid := o.call.CallerID.String()
	if o.call.IsGroup && o.groupID != "" {
		uid = "g" + o.groupID.StripGroupPrefix()
	}

	// Centered 60x60 caller avatar (top margin 19px).
	ax, ay := centerX-30, y+19
	drawCallThickRing(centerX, ay+30, 64, 2.0, white, 90)
	drawMemberAvatar(slot, uid, displayName, avatar, ax, ay, 60)

	// Centered caller name (18px SemiBold #FFFFFF) & subtitle (14px Regular #FFFFFF).
	center(centerX, y+98, 18, trim(displayName, max(160, w-28), 18, 1), white, 1)
	sub := incomingPopupSubtitle(o)
	center(centerX, y+122, 14, trim(sub, max(160, w-28), 14, 0), white, 0)

	// Row 0: Two 48x48 circles ONLY (Decline #EF4E49 + 600ms pulsing Accept #00C578) — tooltips only!
	decBg := uint32(callWinEndRed)
	if floatingCallUI.hoverKey == "in:decline" {
		decBg = callWinEndRedHover
	}
	circle(g.declineCX-24, g.declineCY-24, 48, decBg)
	callIconFit("videocall_btn_end", g.declineCX, g.declineCY, 30, 22, 22, white)

	// 600ms smooth pulse halo behind 48x48 green Accept circle.
	phase := float64(time.Now().UnixMilli()%600) / 600.0
	pulseExpand := int(math.Round(phase * 10.0))
	pulseAlpha := uint8(math.Round((1.0 - phase) * 140.0))
	if pulseAlpha > 4 {
		circleAlpha(g.acceptCX-24-pulseExpand, g.acceptCY-24-pulseExpand, 48+pulseExpand*2, white, pulseAlpha)
	}
	accBg := uint32(callWinGreen)
	if floatingCallUI.hoverKey == "in:accept" {
		accBg = callWinGreenHover
	}
	circle(g.acceptCX-24, g.acceptCY-24, 48, accBg)
	if g.hasVideoAccept {
		callIconFit("videocall_video_on", g.acceptCX, g.acceptCY, 26, 24, 20, white)
	} else {
		callIconFit(callIncomingAudioAcceptIcon, g.acceptCX, g.acceptCY, 22, 22, 20, white)
	}

	// Row 1 (video/group ONLY): 300x40 translucent bar "Trả lời không mở camera".
	if g.hasVideoAccept && g.acceptNoCamBtn.W > 0 {
		bx, by, bw, bh := int(g.acceptNoCamBtn.X), int(g.acceptNoCamBtn.Y), int(g.acceptNoCamBtn.W), int(g.acceptNoCamBtn.H)
		barAlpha := uint8(40)
		if floatingCallUI.hoverKey == "in:accept_nocam" {
			barAlpha = 100
		}
		boxAlpha(bx, by, bw, bh, 4, 0x000000, barAlpha)
		strokeBoxAlpha(bx, by, bw, bh, 4, white, 180)
		const barText = "Trả lời không mở camera"
		tw := width(barText, 14, 0)
		totalW := 22 + 8 + tw
		startX := bx + max(10, (bw-totalW)/2)
		callIconFit("videocall_video_off", startX+11, by+bh/2, 22, 18, 18, white)
		str(startX+30, by+bh/2, 14, trim(barText, max(60, bw-44), 14, 0), white, 0)
	}

	// Hover tooltips (NO permanent labels under circular buttons).
	switch floatingCallUI.hoverKey {
	case "in:dismiss":
		drawCallTooltip("Bỏ qua", int(g.dismissBtn.X+11), int(g.dismissBtn.Y+22), x, x+w, true)
	case "in:decline":
		drawCallTooltip("Từ chối", g.declineCX, g.declineCY-24, x, x+w, false)
	case "in:accept":
		tip := "Trả lời thoại"
		if g.hasVideoAccept {
			tip = "Trả lời với camera"
		}
		drawCallTooltip(tip, g.acceptCX, g.acceptCY-24, x, x+w, false)
	}
}

// drawFloatingMinimizedCallBar renders Real Zalo PC's 300x200 ZCallMiniMainWindow:
// diagonal #0B0E0F -> #263134 -> #0B0E0F gradient, sharp black top-left timer,
// and bottom transparent fade bar with 40x40 Share/Mic, End, and Expand buttons.
func drawFloatingMinimizedCallBar(a *callState) {
	if a == nil {
		return
	}
	g := minimizedCallBarGeometry(a)
	x, y, w, h := int(g.card.X), int(g.card.Y), int(g.card.W), int(g.card.H)

	a.mu.Lock()
	name := a.name
	status := a.status
	since := a.since
	sharing := a.screenSharing
	remoteCamera, remoteSharing := a.miniRemoteMediaLocked()
	connected := a.phase == callConnected && !a.localHold && !a.remoteHold
	isGroup := a.isGroup
	video := a.video
	sigQ := a.signalQuality
	peerAvatar := a.peerAvatarURL
	a.mu.Unlock()

	muted := a.bridge != nil && a.bridge.muted.Load()

	// Drop shadow + diagonal #0B0E0F -> #263134 -> #0B0E0F container.
	boxAlpha(x-3, y+2, w+6, h+6, 4, 0x000000, 110)
	drawCallMiniGradientBG(x, y, w, h)

	slot := callPeerSlot(a.thread, a.peerID)
	uid := a.peerID.String()
	if isGroup && a.groupID != "" {
		uid = "g" + a.groupID.StripGroupPrefix()
	}

	drewVid := false
	if g.isVideoPiP && a.bridge != nil && connected {
		if sharing && a.bridge.screenSurface != nil {
			drewVid = drawVideoSurface(a.bridge.screenSurface, x, y, w, h, false, false)
		}
		// The remote camera can be off while a screen is being sent.
		// A stale share must not look like a live feed of our own camera.
		if !sharing && (remoteSharing || remoteCamera) && a.bridge.lastRemoteVideoNS.Load() != 0 &&
			a.bridge.remoteVideoFresh(2500*time.Millisecond) {
			if img, gen, ok := callPipFrame(a.bridge, true); ok {
				drawRoundedDynamicNRGBA("call:minipip:remote", gen, img, x, y, w, h, 0, 0, 0, 0, true)
				drewVid = true
			} else if a.bridge.surface != nil {
				drewVid = drawVideoSurface(a.bridge.surface, x, y, w, h, !remoteSharing, false)
			}
		}
		if !drewVid && !sharing && !remoteSharing && video && !a.bridge.paused.Load() && !a.bridge.selfCamPlaceholder.Load() {
			if img, gen, ok := callPipFrame(a.bridge, false); ok {
				drawRoundedDynamicNRGBA("call:minipip:self", gen, img, x, y, w, h, 0, 0, 0, 0, true)
				drewVid = true
			} else if a.bridge.selfSurface != nil {
				drewVid = drawVideoSurface(a.bridge.selfSurface, x, y, w, h, true, true)
			}
		}
	}
	if !drewVid {
		drawCallThickRing(x+w/2, y+h/2-18, 76, 3.0, 0xfafafa, 50)
		drawMemberAvatar(slot, uid, name, peerAvatar, x+w/2-34, y+h/2-52, 68)
		center(x+w/2, y+h/2+32, 14, trim(name, w-24, 14, 1), white, 1)
	}

	// Top-left sharp black timer (r=0, solid #000000, 10px padding, 14px SemiBold signal-colored).
	timerTxt := status
	timerCol := uint32(white)
	if !since.IsZero() {
		timerTxt = clockTime(time.Since(since))
		timerCol = callWinSignalGroup
		if sigQ == 2 {
			timerCol = white
		} else if sigQ <= 1 {
			timerCol = callWinAmber
		}
	}
	timerW := min(w-12, max(62, width(timerTxt, 14, 1)+20))
	fill(x, y, timerW, 30, 0x000000)
	center(x+timerW/2, y+15, 14, trim(timerTxt, max(24, timerW-12), 14, 1), timerCol, 1)

	// Bottom gradient fade overlay bar: rgba(0,0,0,200) -> transparent.
	drawCallBottomFadeOverlay(x, y+h-58, w, 58)

	// 40x40 Share (on video/group/sharing) or Mic (on 1-1 voice).
	showShare := video || isGroup || sharing
	sx, sy := int(g.shareBtn.X), int(g.shareBtn.Y)
	if showShare {
		if floatingCallUI.hoverKey == "mini:share" {
			circleAlpha(sx, sy, 40, white, 64)
		} else if sharing {
			circleAlpha(sx, sy, 40, callWinGreen, 110)
		} else {
			circleAlpha(sx, sy, 40, white, 34)
		}
		scol := uint32(white)
		if sharing {
			scol = callWinGreen
		}
		callIconFit("Window_24_Line", sx+20, sy+20, 22, 20, 20, scol)
	} else {
		if floatingCallUI.hoverKey == "mini:mute" || floatingCallUI.hoverKey == "mini:share" {
			circle(sx, sy, 40, callWinCapsuleHover)
		} else {
			circleAlpha(sx, sy, 40, white, 34)
		}
		callIconFit("Mic_24_Filled", sx+20, sy+20, 22, 20, 20, white)
		if muted {
			drawCallRedSlash(sx+20, sy+20, 24)
		}
	}

	// 40x40 Red End Call (#EF4E49, hover #782529).
	hx, hy := int(g.hangupBtn.X), int(g.hangupBtn.Y)
	hBg := uint32(callWinEndRed)
	if floatingCallUI.hoverKey == "mini:hangup" {
		hBg = callWinEndRedHover
	}
	circle(hx, hy, 40, hBg)
	callIconFit("videocall_btn_end", hx+20, hy+20, 26, 20, 20, white)

	// 40x40 Bottom-Right Expand Window.
	rx, ry := int(g.restoreBtn.X), int(g.restoreBtn.Y)
	if floatingCallUI.hoverKey == "mini:restore" {
		circleAlpha(rx, ry, 40, white, 56)
	}
	callIconFit("Expand_24_Line", rx+20, ry+20, 18, 18, 18, white)

	strokeBoxAlpha(x, y, w, h, 0, white, 34)

	// Hover tooltip cleanly above Mini-PiP button.
	switch floatingCallUI.hoverKey {
	case "mini:share", "mini:mute":
		tip := "Tắt tiếng"
		if showShare {
			tip = "Chia sẻ màn hình"
			if sharing {
				tip = "Dừng chia sẻ màn hình"
			}
		} else if muted {
			tip = "Bật tiếng"
		}
		drawCallTooltip(tip, sx+20, sy, x, x+w, false)
	case "mini:hangup":
		drawCallTooltip("Kết thúc", hx+20, hy, x, x+w, false)
	case "mini:restore":
		drawCallTooltip("Mở rộng", rx+20, ry, x, x+w, false)
	}
}

func drawCallRejectSnackbar() {
	if !callRejectSnackbarActive() {
		return
	}
	g := rejectSnackbarGeometry()
	x, y, w, h := int(g.card.X), int(g.card.Y), int(g.card.W), int(g.card.H)
	boxAlpha(x-2, y+2, w+4, h+4, 10, 0x000000, 90)
	box(x-1, y-1, w+2, h+2, 9, callWinBorder)
	box(x, y, w, h, 8, callWinChrome)
	str(x+14, y+h/2, 12, trim(callRejectSnackbarMessage, max(80, int(g.settingsBtn.X)-(x+14)-8), 12, 0), callWinText, 0)

	sbg := uint32(callWinBlue)
	if floatingCallUI.hoverKey == "snack:settings" {
		sbg = 0x1a75ff
	}
	box(int(g.settingsBtn.X), int(g.settingsBtn.Y), int(g.settingsBtn.W), int(g.settingsBtn.H), 5, sbg)
	center(int(g.settingsBtn.X+g.settingsBtn.W/2), int(g.settingsBtn.Y+g.settingsBtn.H/2), 12, "Cài đặt", white, 1)

	if floatingCallUI.hoverKey == "snack:close" {
		box(int(g.closeBtn.X), int(g.closeBtn.Y), int(g.closeBtn.W), int(g.closeBtn.H), 5, callWinBtnBG)
	}
	ico("Close_24_Line", int(g.closeBtn.X+g.closeBtn.W/2), int(g.closeBtn.Y+g.closeBtn.H/2), 14, callWinSub)
}

// drawFloatingCallWidgets renders:
// (a) the draggable 300x200 Minimized Mini-PiP when activeCall != nil && activeCall.isMinimized(),
// (b) the bright Zalo Blue #3989FF Incoming Call Popup ABOVE ALL overlays when pending, and
// (c) the repeated-reject settings snackbar when active.
func drawFloatingCallWidgets() {
	if activeCall != nil && activeCall.isMinimized() {
		drawFloatingMinimizedCallBar(activeCall)
	}
	if offer := activeIncomingCallOffer(); offer != nil && (incomingCallSubWin == nil || incomingCallSubWin.closing) {
		drawFloatingIncomingCallPopup(offer)
	}
	if callRejectSnackbarActive() {
		drawCallRejectSnackbar()
	}
}

func floatingCallClick(x, y int) bool {
	inDetached := incomingCallDetached()
	// 1. Floating Incoming Call Popup (ZCalleeWindow) sits ABOVE ALL overlays.
	if offer := activeIncomingCallOffer(); offer != nil && (inDetached || incomingCallSubWin == nil || incomingCallSubWin.closing) {
		g := incomingPopupGeometry(offer)
		if rectContainsPt(g.card, x, y) {
			if rectContainsPt(g.dismissBtn, x, y) {
				online.ignoreIncomingOffer(offer)
				return true
			}
			if rectContainsPt(g.declineBtn, x, y) {
				online.declineIncomingOffer(offer)
				return true
			}
			if g.hasVideoAccept && rectContainsPt(g.acceptNoCamBtn, x, y) {
				// "Trả lời không mở camera": full video session with StartCameraPaused=true (isOnCam=0)!
				online.acceptIncomingOfferOpts(offer, true, true)
				return true
			}
			if rectContainsPt(g.acceptBtn, x, y) {
				online.acceptIncomingOfferOpts(offer, g.hasVideoAccept, false)
				return true
			}
			return true
		}
	}
	if inDetached {
		return false
	}

	// 2. Repeated-reject snackbar.
	if callRejectSnackbarActive() {
		g := rejectSnackbarGeometry()
		if rectContainsPt(g.card, x, y) {
			if rectContainsPt(g.settingsBtn, x, y) {
				dismissCallRejectSnackbar()
				openSettingsModal(settingsTabCall)
				return true
			}
			if rectContainsPt(g.closeBtn, x, y) {
				dismissCallRejectSnackbar()
				return true
			}
			return true
		}
	}

	// 3. Draggable 300x200 Minimized Mini-PiP (ZCallMiniMainWindow).
	if activeCall != nil && activeCall.isMinimized() {
		g := minimizedCallBarGeometry(activeCall)
		if rectContainsPt(g.card, x, y) {
			if rectContainsPt(g.shareBtn, x, y) {
				activeCall.mu.Lock()
				showShare := activeCall.video || activeCall.isGroup || activeCall.screenSharing
				activeCall.mu.Unlock()
				if showShare {
					activeCall.screenShareAction()
				} else {
					activeCall.muteMic()
				}
				return true
			}
			if rectContainsPt(g.hangupBtn, x, y) {
				activeCall.hangup()
				return true
			}
			if rectContainsPt(g.restoreBtn, x, y) {
				activeCall.show()
				return true
			}
			floatingCallUI.miniDragging = true
			floatingCallUI.miniDragMoved = false
			floatingCallUI.miniDragStartX = x
			floatingCallUI.miniDragStartY = y
			floatingCallUI.miniDragOrigX = int(g.card.X)
			floatingCallUI.miniDragOrigY = int(g.card.Y)
			return true
		}
	}
	return false
}

func floatingCallMotion(x, y int, dragging bool) bool {
	detached := callWindowDetached()
	inDetached := incomingCallDetached()

	if inDetached {
		nextHover := ""
		if offer := activeIncomingCallOffer(); offer != nil {
			g := incomingPopupGeometry(offer)
			switch {
			case rectContainsPt(g.dismissBtn, x, y):
				nextHover = "in:dismiss"
			case rectContainsPt(g.declineBtn, x, y):
				nextHover = "in:decline"
			case rectContainsPt(g.acceptBtn, x, y):
				nextHover = "in:accept"
			case g.hasVideoAccept && rectContainsPt(g.acceptNoCamBtn, x, y):
				nextHover = "in:accept_nocam"
			}
		}
		if nextHover != floatingCallUI.hoverKey {
			floatingCallUI.hoverKey = nextHover
			return true
		}
		return false
	}

	// 1. Active drag of 300x200 Minimized Mini-PiP (Main Window only).
	if !detached && floatingCallUI.miniDragging {
		if activeCall == nil || !activeCall.isMinimized() || !dragging {
			floatingCallUI.miniDragging = false
			return false
		}
		g := minimizedCallBarGeometry(activeCall)
		w, h := int(g.card.W), int(g.card.H)
		dx := x - floatingCallUI.miniDragStartX
		dy := y - floatingCallUI.miniDragStartY
		if dx*dx+dy*dy >= 25 {
			floatingCallUI.miniDragMoved = true
		}
		minX := 8
		maxX := max(minX, W-w-8)
		minY := titleH + 8
		maxY := max(minY, H-h-8)
		nx := max(minX, min(maxX, floatingCallUI.miniDragOrigX+dx))
		ny := max(minY, min(maxY, floatingCallUI.miniDragOrigY+dy))
		changed := !floatingCallUI.miniCustomPos || floatingCallUI.miniX != nx || floatingCallUI.miniY != ny
		floatingCallUI.miniCustomPos = true
		floatingCallUI.miniX = nx
		floatingCallUI.miniY = ny
		return changed
	}

	// 2. Active drag of 1-1 Self-PiP tile inside full call window.
	if floatingCallUI.selfPipDragging && (detached || callSubWin == nil) {
		if activeCall == nil || activeCall.isMinimized() || !dragging {
			floatingCallUI.selfPipDragging = false
			return false
		}
		bx, by, bw, bh := activeCall.bounds()
		stageY, stageH := by, bh-callBottomBarH
		_, _, pw, ph := activeCall.selfPipRect(bx, stageY, bw, stageH)
		if pw <= 0 {
			floatingCallUI.selfPipDragging = false
			return false
		}
		dx := x - floatingCallUI.selfPipStartX
		dy := y - floatingCallUI.selfPipStartY
		minX := bx + 8
		if bw >= pw+48 {
			minX = bx + 40
		}
		maxX := max(minX, bx+bw-pw)
		minY := stageY + 8
		maxY := max(minY, stageY+stageH-ph)
		nx := max(minX, min(maxX, floatingCallUI.selfPipOrigX+dx))
		ny := max(minY, min(maxY, floatingCallUI.selfPipOrigY+dy))
		activeCall.mu.Lock()
		changed := !activeCall.selfPipCustom || activeCall.selfPipX != nx || activeCall.selfPipY != ny
		activeCall.selfPipCustom = true
		activeCall.selfPipX = nx
		activeCall.selfPipY = ny
		activeCall.mu.Unlock()
		return changed
	}

	// 2b. Single-window After-Call hover tracking.
	if !detached && afterCall != nil && sheet != nil && sheet == afterCall.screen {
		ax, ay, aw, ah := afterCall.bounds(false)
		return afterCall.motion(ax, ay, aw, ah, x, y)
	}

	// 3. Hover tracking across incoming blue popup, snackbar, Mini-PiP, and active call window.
	nextHover := ""
	if !detached {
		if offer := activeIncomingCallOffer(); offer != nil && (incomingCallSubWin == nil || incomingCallSubWin.closing) {
			g := incomingPopupGeometry(offer)
			switch {
			case rectContainsPt(g.dismissBtn, x, y):
				nextHover = "in:dismiss"
			case rectContainsPt(g.declineBtn, x, y):
				nextHover = "in:decline"
			case rectContainsPt(g.acceptBtn, x, y):
				nextHover = "in:accept"
			case g.hasVideoAccept && rectContainsPt(g.acceptNoCamBtn, x, y):
				nextHover = "in:accept_nocam"
			}
		}
		if nextHover == "" && callRejectSnackbarActive() {
			g := rejectSnackbarGeometry()
			switch {
			case rectContainsPt(g.settingsBtn, x, y):
				nextHover = "snack:settings"
			case rectContainsPt(g.closeBtn, x, y):
				nextHover = "snack:close"
			}
		}
		if nextHover == "" && activeCall != nil && activeCall.isMinimized() {
			g := minimizedCallBarGeometry(activeCall)
			activeCall.mu.Lock()
			showShare := activeCall.video || activeCall.isGroup || activeCall.screenSharing
			activeCall.mu.Unlock()
			switch {
			case rectContainsPt(g.shareBtn, x, y):
				if showShare {
					nextHover = "mini:share"
				} else {
					nextHover = "mini:mute"
				}
			case rectContainsPt(g.restoreBtn, x, y):
				nextHover = "mini:restore"
			case rectContainsPt(g.hangupBtn, x, y):
				nextHover = "mini:hangup"
			}
		}
	}
	if nextHover == "" && activeCall != nil && (detached || (sheet != nil && sheet == activeCall.screen)) {
		bx, by, bw, bh := activeCall.bounds()
		if x >= bx && x < bx+bw && y >= by && y < by+bh {
			// Check open popup menu rows first.
			if activeCall.hasOpenPopup() {
				mr, title, items := activeCall.popupMenuSpec(bx, by, bw, bh)
				if rectContainsPt(mr, x, y) {
					cy := int(mr.Y) + 6
					if title != "" {
						cy += 30
					}
					idx := (y - cy) / 34
					if y >= cy && idx >= 0 && idx < len(items) {
						nextHover = fmt.Sprintf("win:popup:%d", idx)
					}
				}
			}
			// Check overlay corner buttons (single-window fallback only).
			if nextHover == "" && !detached {
				minBtn, closeBtn := activeCall.overlayCornerBtns(bx, by, bw)
				if rectContainsPt(closeBtn, x, y) {
					nextHover = "win:close"
				} else if rectContainsPt(minBtn, x, y) {
					nextHover = "win:min"
				}
			}
			// Check top-left gold shield badge ("Cuộc gọi bảo mật").
			if nextHover == "" {
				activeCall.mu.Lock()
				since := activeCall.since
				warning := activeCall.warning
				pending := activeCall.pendingVideoUpgrade
				isGrp := activeCall.isGroup
				isVid := activeCall.video
				splitOn := activeCall.splitScreen
				activeCall.mu.Unlock()
				if !since.IsZero() {
					timerY := by
					if warning != "" && !pending {
						timerY += 40
					}
					timerStr := clockTime(time.Since(since))
					boxW := max(62, width(timerStr, 12, 1)+18)
					shieldRect := rr(bx+boxW+8, timerY+6, 20, 20)
					if rectContainsPt(shieldRect, x, y) {
						nextHover = "win:shield"
					}
				}
				// Check 50px bottom bar buttons.
				if nextHover == "" {
					bl := activeCall.barLayout(bx, by, bw, bh)
					if rectContainsPt(bl.barRect, x, y) {
						for _, b := range bl.buttons {
							if rectContainsPt(b.rect, x, y) {
								nextHover = "win:bar:" + b.id
								break
							}
						}
					}
				}
				// Check Self-PiP collapse handle & body.
				if nextHover == "" && !isGrp && isVid && !splitOn {
					stageY, stageH := by, bh-callBottomBarH
					if y >= stageY && y < stageY+stageH {
						collapseBtn := activeCall.selfPipCollapseBtnRect(bx, stageY, bw, stageH)
						if rectContainsPt(collapseBtn, x, y) {
							nextHover = "win:pip:collapse"
						} else {
							px, py, pw, ph := activeCall.selfPipRect(bx, stageY, bw, stageH)
							if pw > 0 && x >= px && x < px+pw && y >= py && y < py+ph {
								if rectContainsPt(selfPipSwitchBtnRect(px, py, pw, ph), x, y) {
									nextHover = "win:pip:cam"
								} else {
									nextHover = "win:pip"
								}
							}
						}
					}
				}
			}
		}
	}
	if nextHover != floatingCallUI.hoverKey {
		floatingCallUI.hoverKey = nextHover
		return true
	}
	return false
}

func floatingCallMouseUp() bool {
	if floatingCallUI.miniDragging {
		moved := floatingCallUI.miniDragMoved
		floatingCallUI.miniDragging = false
		floatingCallUI.miniDragMoved = false
		if !moved && activeCall != nil && activeCall.isMinimized() {
			activeCall.show()
		}
		return true
	}
	if floatingCallUI.selfPipDragging {
		floatingCallUI.selfPipDragging = false
		return true
	}
	return false
}

func floatingCallEsc() bool {
	if offer := activeIncomingCallOffer(); offer != nil {
		return online.declineIncomingOffer(offer)
	}
	return false
}

// floatingCallKey handles call keyboard shortcuts while the call window is active,
// including Spacebar Push-to-Talk while muted.
func floatingCallKey(code int) bool {
	if activeCall == nil || activeCall.isMinimized() {
		return false
	}
	if callSubWin != nil && activePaintSub != callSubWin {
		return false
	}
	switch code {
	case 32: // Spacebar Push-to-Talk when muted
		return activeCall.handlePTTDown(false)
	case 'm', 'M':
		activeCall.muteMic()
		return true
	case 'v', 'V':
		activeCall.mu.Lock()
		isVid := activeCall.video
		activeCall.mu.Unlock()
		if isVid {
			activeCall.pauseCamera()
		} else {
			_ = activeCall.upgradeToVideo()
		}
		return true
	case 's', 'S':
		activeCall.muteSpeaker()
		return true
	case 'h', 'H':
		_ = activeCall.toggleHold()
		return true
	case 'r', 'R':
		if activeCall.isGroup {
			go func(cs *callState) { _ = cs.refreshGroupCallInfo() }(activeCall)
			return true
		}
	}
	return false
}

// floatingCallKeyUp releases Spacebar Push-to-Talk when Spacebar is lifted.
func floatingCallKeyUp(code int) bool {
	if code == 32 && activeCall != nil {
		return activeCall.handlePTTUp()
	}
	return false
}

func floatingCallAnimating() bool {
	if activeCall != nil {
		return true
	}
	if activeIncomingCallOffer() != nil || incomingRingtoneActive() {
		return true
	}
	if callRejectSnackbarActive() || micTestActive() || cameraPreviewActive() {
		return true
	}
	return false
}
