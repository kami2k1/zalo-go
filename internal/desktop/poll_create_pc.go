package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

// PC reports the actual entry point of Create. The board empty state is
// distinct from the plus button above the list.
const (
	pollSourceChatBar   = 1
	pollSourceBoard     = 2
	pollSourceBoardPlus = 3
)

func pollEditorTarget(i int, id model.ID) bool {
	if groups == nil || i < 0 || i >= len(groups.rows) || id == "" {
		return false
	}
	r := groups.rows[i]
	return r.ID == id && !r.Direct && !r.Left && !r.Removed
}

func canPinNewPoll(g *model.GroupInfo, self model.ID, topics bool) bool {
	return g != nil && (pollIsGroupAdmin(g, self) || topics && g.Setting.SetTopicOnly == 0)
}

func startCreatePoll(i int) { startCreatePollFrom(i, pollSourceChatBar) }
func startCreatePollFrom(i, src int) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	id := groups.rows[i].ID
	if !pollEditorTarget(i, id) {
		return
	}
	d := newSheet("Tạo bình chọn", nil)
	open := func(canPin bool) {
		if sheet != d {
			return
		}
		if !pollEditorTarget(i, id) {
			d.close(false)
			return
		}
		p := &pollEditor{owner: d, canPin: canPin, slot: i, hoverX: -1, hoverY: -1,
			req: zalo.CreatePollReq{GroupID: id, Src: src, AllowMultiChoices: true, AllowAddNewOption: true, Options: make([]string, pollMinOptions)}}
		d.panel = p
		d.ok, d.cancelLabel = "Tạo bình chọn", "Hủy"
		d.accept = func(string) { p.submit() }
		p.focus(0)
	}
	if local != nil {
		open(true)
		return
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, err := c.Group.GetInfo(ctx, id)
		if err != nil {
			return nil, err
		}
		if g == nil {
			return nil, errors.New("missing group info")
		}
		if ok, reason := pollCanCreateInGroup(g, c.SelfID()); !ok {
			return func() { d.status = reason }, nil
		}
		allowed := canPinNewPoll(g, c.SelfID(), c.ChatDisplayConfig().GroupTopicsEnabled)
		return func() { open(allowed) }, nil
	})
}

// Question and choices share the sheet's IME and selection editor. Each
// modal owns the draft and its original group, never the chat input.
type pollEditor struct {
	measuredQuestion                    string
	questionWidth                       int
	questionLines                       []draftLine
	owner                               *deskSheet
	req                                 zalo.CreatePollReq
	slot, field, offset, hoverX, hoverY int
	canPin, settings, discard           bool
	calendar                            bool
	month                               time.Time
}

func (p *pollEditor) close() {}
func (p *pollEditor) poll(d *deskSheet) bool {
	if d.pending == nil && !pollEditorTarget(p.slot, p.req.GroupID) {
		d.close(false)
		return true
	}
	return false
}
func (p *pollEditor) hover(_ *deskSheet, x, y int) bool {
	if p.hoverX == x && p.hoverY == y {
		return false
	}
	p.hoverX, p.hoverY = x, y
	return true
}
func (p *pollEditor) focusedText() (string, string) {
	if p.field == 0 {
		return p.req.Question, "Đặt câu hỏi bình chọn"
	}
	return p.req.Options[p.field-1], fmt.Sprintf("Lựa chọn %d", p.field)
}
func (p *pollEditor) focus(index int) {
	d := p.owner
	d.entry.cancelComposition()
	p.field = max(0, min(index, len(p.req.Options)))
	d.input, d.hint = p.focusedText()
	d.entry, d.entryOffset, d.inputBlur = draftEditor{}, 0, false
	d.entryEditor()
	l := p.layout()
	r := l.field(p.field)
	if int(r.Y) < l.top {
		p.offset = max(0, p.offset+int(r.Y)-l.top-8)
	}
	if int(r.Y+r.H) > l.bottom {
		p.offset = min(l.maxScroll, p.offset+int(r.Y+r.H)-l.bottom+8)
	}
}
func (p *pollEditor) onInput(d *deskSheet) {
	if p.field == 0 {
		p.req.Question = d.input
	} else {
		p.req.Options[p.field-1] = d.input
	}
}
func (p *pollEditor) typeText(s string) bool {
	d := p.owner
	if p.discard || p.calendar || d.pending != nil || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return true
	}
	e := d.entryEditor()
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ").Replace(s)
	limit := pollMaxQuestionRunes
	if p.field != 0 {
		limit = pollMaxOptionRunes
		s = strings.ReplaceAll(s, "\n", " ")
	}
	a, b := e.span()
	limit -= utf8.RuneCountInString(d.entryPart(0, a)) + utf8.RuneCountInString(d.entryPart(b, e.end()))
	if limit <= 0 {
		return true
	}
	for i := range s {
		if limit == 0 {
			s = s[:i]
			break
		}
		limit--
	}
	if s != "" {
		e.insert(s)
		d.applyEntry()
	}
	return true
}
func (p *pollEditor) duplicate(i int) bool {
	v := strings.TrimSpace(p.req.Options[i])
	if v == "" {
		return false
	}
	for j := 0; j < i; j++ {
		if strings.TrimSpace(p.req.Options[j]) == v {
			return true
		}
	}
	return false
}
func (p *pollEditor) allowAdd() bool {
	if len(p.req.Options) >= pollMaxOptions {
		return false
	}
	for i := range p.req.Options {
		if p.duplicate(i) {
			return false
		}
	}
	return true
}
func (p *pollEditor) appendOption() {
	if !p.allowAdd() {
		return
	}
	p.req.Options = append(p.req.Options, "")
	p.focus(len(p.req.Options))
}
func (p *pollEditor) removeOption(i int) {
	if i < pollMinOptions || i >= len(p.req.Options) {
		return
	}
	p.req.Options = slices.Delete(p.req.Options, i, i+1)
	index := p.field
	if index > i+1 {
		index--
	}
	p.focus(index)
}
func (p *pollEditor) submit() {
	if p.owner != sheet || p.owner.pending != nil || p.calendar || p.discard || p.owner.entry.composing() {
		return
	}
	validated, msg := validateCreatePollReq(p.req, pollNowMS())
	if msg != "" {
		p.owner.status = msg
		return
	}
	if !p.canPin && validated.PinAct {
		return
	}
	sendCreatedPoll(p.owner, p.slot, validated)
}
func (p *pollEditor) cancel() {
	if p.owner.pending != nil {
		return
	}
	if p.calendar {
		p.calendar = false
		return
	}
	if p.discard {
		p.discard = false
		return
	}
	if strings.TrimSpace(p.req.Question) != "" || slices.ContainsFunc(p.req.Options, func(s string) bool { return strings.TrimSpace(s) != "" }) {
		p.discard = true
		return
	}
	p.owner.close(false)
}
func (p *pollEditor) key(d *deskSheet, k int, ctrl bool) bool { return p.keyMods(d, k, ctrl, false) }
func (p *pollEditor) keyMods(d *deskSheet, k int, ctrl, shift bool) bool {
	switch {
	case k == 27:
		p.cancel()
	case d.pending != nil:
		return true
	case p.discard:
		if k == 13 {
			d.close(false)
		}
	case p.calendar:
		return p.calendarKey(k)
	case d.entry.composing():
		return true
	case k == 13 && p.field == 0:
		p.typeText("\n")
	case (k == 9 && !shift || k == 13) && p.field == len(p.req.Options) && strings.TrimSpace(d.input) != "":
		p.appendOption()
	case k == 9:
		delta := 1
		if shift {
			delta = -1
		}
		p.focus((p.field + delta + len(p.req.Options) + 1) % (len(p.req.Options) + 1))
	case k == 13:
		return true
	default:
		return false
	}
	return true
}
func (p *pollEditor) scroll(_ *deskSheet, delta int) {
	if p.discard || p.calendar {
		return
	}
	l := p.layout()
	p.offset = max(0, min(l.maxScroll, p.offset+delta*38))
}
