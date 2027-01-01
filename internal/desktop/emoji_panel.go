package desktop

import (
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
)

const (
	popoverTabSticker = 0
	popoverTabEmoji   = 1
	popoverTabGIF     = 2

	// Exact Zalo PC .sticker-selector / .media-dock / .popover-v3 metrics
	// (compact-app-pc.*.css & pretty.js:497587-497689, 496675).
	popoverWidth       = pcStickerPopW // 360px
	popoverMaxHeight   = 420
	popoverMinHeight   = 280
	popoverHeaderH     = 47 // .media-dock-tabs { height: 47px }
	popoverSearchPad   = 8  // .sticker-selector__search-wrapper { padding: 8px }
	popoverSearchY     = popoverHeaderH + popoverSearchPad
	popoverSearchH     = 26 // .zl-group-input__sm { --zl-input-height: 26px }
	popoverSearchAreaH = popoverSearchPad + popoverSearchH + popoverSearchPad
	popoverSectionH    = 28
	popoverFooterH     = pcEmojiTabH // 40px (.emoji-tabs)
	stickerFooterH     = 40          // undocked .sticker-selector__menu height (56px when docked)

	emojiCols        = 8
	emojiCellSize    = 36
	emojiPitch       = 40
	emojiRecentLimit = 24
)

var popoverTabLabels = [3]string{"STICKER", "EMOJI", "GIF"}

// Official Zalo PC Vietnamese emoji category names aligned 1:1 with zalo-font glyphs emoji_-1, Star, emoji_0..8.
var emojiTabs = []string{
	"Gần đây",
	"Yêu thích",
	"Biểu cảm Zalo",
	"Cảm xúc & Con người",
	"Tự nhiên",
	"Đồ ăn",
	"Hoạt động",
	"Du lịch",
	"Đồ vật",
	"Biểu tượng",
	"Quốc gia",
}

// Official Zalo PC icon font glyphs from style_gen.go (fa-emoji_-1 .. fa-emoji_8).
var emojiTabFontIcons = []string{
	"emoji_-1",
	"Star_20_Line",
	"emoji_0",
	"emoji_1",
	"emoji_2",
	"emoji_3",
	"emoji_4",
	"emoji_5",
	"emoji_6",
	"emoji_7",
	"emoji_8",
}

var emojiHiddenKeys = map[string]bool{
	":-|":  true,
	":+":   true,
	";8":   true,
	"/-jj": true,
	"/-JJ": true,
}

var emojiDefaultRecents = []string{
	"👍", "❤️", "😂", "👏", "🎉", "🔥", "😄", "😮",
	"🙏", "✅", "/-heart", "😍", "😢", "😘", "😎", "😁",
	"😊", "/-rose", "🎂", "😅", "👌", "💪", "/-thanks", "😱",
}

// Vietnamese + English search keywords for Zalo native shortcodes & classic emoticons.
var emojiCodeKeywords = map[string]string{
	":)":         "cười vui mỉm cười smile happy",
	":~":         "bối rối ngượng ngùng confused",
	":b":         "lè lưỡi trêu ghẹo tongue playful",
	":')":        "cười ra nước mắt vui mừng joy tears",
	"8-)":        "ngầu kính râm chất cool sunglasses",
	":-((":       "khóc lớn buồn thảm cry sob sad",
	":$":         "ngại xấu hổ đỏ mặt shy blush",
	":3":         "mèo dễ thương cute cat",
	":z":         "ngủ buồn ngủ sleep zzz",
	":((":        "khóc buồn sad cry tear",
	"&-(":        "buồn khóc mếu sad",
	":-h":        "vẫy tay xin chào tạm biệt hi wave bye",
	":p":         "lè lưỡi tinh nghịch tongue",
	":d":         "cười lớn vui vẻ haha laugh grin",
	":o":         "ngạc nhiên bất ngờ wow surprised",
	":(":         "buồn thất vọng sad frown",
	";-)":        "nháy mắt tinh nghịch wink",
	"--b":        "tuyệt vời đồng ý tốt ok thumb",
	":))":        "cười lớn haha hihi cười sảng khoái laugh lol",
	":-*":        "hôn thả tim yêu thương kiss love",
	";p":         "nháy mắt lè lưỡi wink tongue",
	";-d":        "cười tinh nghịch grin laugh",
	"/-showlove": "tỏ tình yêu thương tim hôn show love",
	"/-beer":     "bia nhậu cụng ly chúc mừng beer cheers",
	"/-coffee":   "cà phê cafe uống nước sáng coffee",
	"/-rose":     "hoa hồng tặng hoa lãng mạn rose flower",
	"/-fade":     "hoa tàn hoa héo buồn fade wilted rose",
	"/-bd":       "sinh nhật chúc mừng tiệc birthday party",
	"/-bome":     "bom nổ sốc bất ngờ bomb",
	"/-cake":     "bánh kem bánh sinh nhật chúc mừng cake birthday",
	"/-heart":    "tim trái tim yêu thích thương love heart",
	"/-break":    "tan vỡ thất tình đau tim chia tay broken heart",
	"/-shit":     "phân hài hước trêu đùa shit poop",
	"/-li":       "sét điện giật nhanh lightning bolt",
	"/-flag":     "cờ mục tiêu quốc gia flag",
	"/-strong":   "mạnh mẽ tốt đồng ý thích tuyệt vời ok like strong",
	"/-weak":     "tệ không thích chê dở weak dislike",
	"/-ok":       "đồng ý ok được chuẩn nhất trí",
	"/-v":        "chiến thắng hòa bình xin chào peace victory hi",
	"/-thanks":   "cảm ơn cảm tạ biết ơn thanks thank you",
	"/-punch":    "đấm đánh giận tức punch fight",
	"/-share":    "chia sẻ gửi share",
	"_()_":       "cảm ơn xin lỗi chắp tay bow sorry thanks",
	"/-no":       "không từ chối cấm no",
	"/-bad":      "xấu tệ buồn thất vọng bad",
	"/-loveu":    "yêu em yêu anh thả tim thương love you",
}

// Vietnamese + English fallback keywords for Unicode emoji clusters (augmented by upstream sg_emo.json 3,813 entries).
var emojiKeywords = map[string]string{
	"😂🤣😆😁😀😃😄😊😅🙂🙃😉😹":            "vui cười haha hihi hài hước happy laugh smile funny",
	"😘😍🥰😚😙😗😻💏💋💓💕💖💗💘💙💚💛💜❤♥💝💞💟❣": "yêu thích tim trái tim thương hôn lãng mạn love heart kiss crush",
	"💔": "tan vỡ đau tim thất tình buồn broken heart",
	"😢😭😔😞😿😥😓😩😫☹🙁😣😖":      "buồn khóc rơi nước mắt thất vọng sad cry tear",
	"😡😠😤👿💢🤬":             "giận tức điên cáu phẫn nộ angry mad rage",
	"😱😲😮😯😳🙀🤯":            "sốc bất ngờ ngạc nhiên hoảng hốt wow omg shocked",
	"😴💤🌙🛌😪":              "ngủ buồn ngủ chúc ngủ ngon đêm sleep good night",
	"👍👌✅👏🙌💪✌🤝🤟":          "đồng ý thích tốt tuyệt vời ok like vỗ tay chúc mừng agree clap",
	"👎❌🚫🙅":               "không thích từ chối sai hủy dislike no wrong",
	"🙏🙇💐🌹🌺🌸🌻🌷":           "cảm ơn xin lỗi cầu nguyện hoa hồng tặng hoa thanks sorry pray flower rose",
	"🎂🎁🎉🎈🎊🥂🍰🧁🍾":          "sinh nhật chúc mừng tiệc bánh kem quà tặng birthday party gift cake",
	"🤔💭😕🧐🤨":              "nghĩ suy nghĩ suy tư thắc mắc hỏi think wonder",
	"😎🤓🥳🤩😇":              "ngầu chất tuyệt đỉnh vui vẻ cool star party",
	"😳😬🙈🙉🙊😅":             "ngại xấu hổ ngượng e thẹn shy embarrassed",
	"🤒🤕🤢🤮😷🤧":             "ốm bệnh mệt sốt khẩu trang sick ill mask",
	"👻💀☠😈🤡👽":             "ma quỷ đầu lâu hài hước halloween ghost skull devil",
	"🐶🐕🐩🐾":               "chó cún thú cưng dog puppy",
	"🐈😺🐱😸😹😻":             "mèo miu thú cưng cat kitty",
	"🐻🐼🐰🐹🐭🦊🦁🐯🐷🐸🐵🐔🐧🐦":     "động vật gấu thỏ khỉ chim gà lợn animal bear rabbit",
	"☕🍵🧋🥤🥛":              "cà phê trà sữa uống nước coffee tea milk drink",
	"🍺🍻🍷🍸🍹":              "bia rượu cụng ly nhậu tiệc beer wine cheers",
	"🍔🍕🍟🌭🌮🍜🍲🍛🍣🍱🍚🍙🍞🥐🍗🍖":   "đồ ăn ăn uống cơm phở mì bánh thịt food eat meal dinner lunch",
	"🍎🍊🍋🍌🍉🍇🍓🍒🍑🍍🥭🥥":       "trái cây hoa quả táo cam chuối dưa hấu fruit apple",
	"🔥💥⚡✨🌟⭐💫":            "lửa nóng cháy hot sao lấp lánh fire star spark",
	"☀🌤⛅🌧⛈🌩❄☃🌈🌊":         "thời tiết nắng mưa tuyết cầu vồng biển weather sun rain snow",
	"🚘🚙🚗🚕🚌🚎🚑🚒🚚🚲🛵🏍✈🚀⛵🚂":   "xe ô tô xe máy máy bay tàu du lịch đi chơi car bike plane travel",
	"🏠🏡🏢🏫🏥🏦🏨🏖🏔🏝":         "nhà văn phòng trường học du lịch biển núi home office beach",
	"⚽🏀🏈⚾🎾🏐🏓🏸🏊🏃🚴🎯🎮🎲":     "bóng đá thể thao chạy chơi game sport football game",
	"🎵🎶🎤🎧🎸🎹🎬📷":           "nhạc hát nghe nhạc phim ảnh music song photo camera",
	"💰💵💳💎📈💼📱💻⌚💡🔑🔒📌📎📝📚":   "tiền lương công việc điện thoại máy tính đèn khóa sách ghi chú money work phone laptop book",
	"👋🖐✋🤚":               "xin chào tạm biệt vẫy tay hello hi bye wave",
	"🇻🇳":                 "việt nam cờ việt nam vietnam flag vn",
	"🇺🇸🇬🇧🇯🇵🇰🇷🇨🇳🇫🇷🇩🇪🇸🇬🇹🇭": "quốc gia cờ nước ngoài flag country",
}

type emojiMemoryPrefs struct {
	account   string
	recent    []string
	favorites []string
}

var privateEmojiPrefs emojiMemoryPrefs

// emojiVisualRow represents one row inside the continuous virtualized Emoji scroll list.
type emojiVisualRow struct {
	isHeader bool
	tab      int
	title    string
	items    []string
	itemBase int
}

// mediaDockPanel is the single unified 360x420 .media-dock host holding STICKER,
// EMOJI, and GIF tabs without sheet teardown or position jumps.
type mediaDockPanel = emojiPanel

type emojiPanel struct {
	mode      int
	thread    int
	threadID  model.ID
	alignLeft bool
	docked    bool
	tab       int

	// Continuous virtualized emoji state (items is flat item slice for click/keyboard/test compat).
	items          []string
	visualRows     []emojiVisualRow
	sectionRowOf   map[int]int // tab index -> first emoji row index in visualRows
	searchFocused  bool
	hoverX, hoverY int
	hoverHeaderTab int // 0..2 or -1
	hoverExpand    bool
	hoverSearch    bool
	hoverClear     bool
	hoverEmojiTab  int // 0..10 or -1
	hoverEmojiKey  string

	stickers *stickerPanel
	gifs     *gifPanel
	notifyCh chan string
}

func resolveMediaDockThread(threadID model.ID, fallback int) int {
	if groups == nil || len(groups.rows) == 0 {
		if fallback >= 0 && fallback < len(people) {
			return fallback
		}
		return -1
	}
	if threadID != "" {
		for idx, r := range groups.rows {
			if r.ID == threadID {
				return idx
			}
		}
	}
	if fallback >= 0 && fallback < len(groups.rows) {
		return fallback
	}
	return -1
}

func threadIDForIndex(idx int) model.ID {
	if groups != nil && idx >= 0 && idx < len(groups.rows) {
		return groups.rows[idx].ID
	}
	return ""
}

func emojiPrivateMode() bool {
	if live && !remember {
		return true
	}
	if online != nil && online.archive == nil && local == nil {
		return true
	}
	return false
}

func emojiAccountKey() string {
	prefix := "live:"
	if emojiPrivateMode() {
		prefix = "private:"
	}
	if online != nil && online.c != nil && !online.c.SelfID().IsEmpty() {
		return prefix + online.c.SelfID().String()
	}
	if local != nil {
		if emojiPrivateMode() {
			return "private:sample"
		}
		return "sample"
	}
	if emojiPrivateMode() {
		return "private:ephemeral"
	}
	return "ephemeral"
}

func resetPrivateEmojiPrefs() {
	privateEmojiPrefs = emojiMemoryPrefs{}
}

func ensurePrivateEmojiAccount() {
	key := emojiAccountKey()
	if privateEmojiPrefs.account != key {
		privateEmojiPrefs = emojiMemoryPrefs{account: key}
	}
}

func canonicalEmoji(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	ensureIcons()
	if _, ok := emojiIndex[s]; ok {
		if strings.HasPrefix(s, "/") {
			if low := strings.ToLower(s); low != s {
				if _, ok := emojiIndex[low]; ok {
					return low
				}
			}
		}
		return s
	}
	if short := strings.TrimSuffix(s, "\ufe0f"); short != s {
		if _, ok := emojiIndex[short]; ok {
			return short
		}
	}
	if strings.HasPrefix(s, "/") {
		low := strings.ToLower(s)
		if _, ok := emojiIndex[low]; ok {
			return low
		}
	}
	return ""
}

func emojiRecents() []string {
	if emojiPrivateMode() || groups == nil {
		ensurePrivateEmojiAccount()
		return slices.Clone(privateEmojiPrefs.recent)
	}
	return slices.Clone(personal().RecentEmoji)
}

func emojiFavorites() []string {
	if emojiPrivateMode() || groups == nil {
		ensurePrivateEmojiAccount()
		return slices.Clone(privateEmojiPrefs.favorites)
	}
	return slices.Clone(personal().FavoriteEmoji)
}

func isFavoriteEmoji(s string) bool {
	key := canonicalEmoji(s)
	if key == "" {
		return false
	}
	for _, v := range emojiFavorites() {
		if v == key || canonicalEmoji(v) == key {
			return true
		}
	}
	return false
}

func toggleFavoriteEmoji(s string) bool {
	key := canonicalEmoji(s)
	if key == "" {
		return false
	}
	if emojiPrivateMode() || groups == nil {
		ensurePrivateEmojiAccount()
		if idx := slices.IndexFunc(privateEmojiPrefs.favorites, func(v string) bool { return v == key || canonicalEmoji(v) == key }); idx >= 0 {
			privateEmojiPrefs.favorites = slices.Delete(privateEmojiPrefs.favorites, idx, idx+1)
			return false
		}
		privateEmojiPrefs.favorites = append(privateEmojiPrefs.favorites, key)
		return true
	}
	o := personal()
	if idx := slices.IndexFunc(o.FavoriteEmoji, func(v string) bool { return v == key || canonicalEmoji(v) == key }); idx >= 0 {
		o.FavoriteEmoji = slices.Delete(o.FavoriteEmoji, idx, idx+1)
		o.save()
		return false
	}
	o.FavoriteEmoji = append(o.FavoriteEmoji, key)
	o.save()
	return true
}

func recordRecentEmoji(s string) {
	key := canonicalEmoji(s)
	if key == "" {
		return
	}
	if emojiPrivateMode() || groups == nil {
		ensurePrivateEmojiAccount()
		hist := slices.DeleteFunc(privateEmojiPrefs.recent, func(v string) bool { return v == key || canonicalEmoji(v) == key })
		privateEmojiPrefs.recent = append([]string{key}, hist[:min(len(hist), emojiRecentLimit-1)]...)
		return
	}
	o := personal()
	hist := slices.DeleteFunc(o.RecentEmoji, func(v string) bool { return v == key || canonicalEmoji(v) == key })
	o.RecentEmoji = append([]string{key}, hist[:min(len(hist), emojiRecentLimit-1)]...)
	o.save()
}

// emojiGroup classifies an emoji strictly by upstream canonical emoji-pos.json
// section metadata (eliminating heuristic keycap misclassification into Zalo).
func emojiGroup(s string) int {
	ensureIcons()
	if sec, ok := emojiSectionByKey[s]; ok {
		return sec
	}
	if canon := canonicalEmoji(s); canon != "" {
		if sec, ok := emojiSectionByKey[canon]; ok {
			return sec
		}
	}
	if strings.HasPrefix(s, "/-") {
		return 2
	}
	r, _ := utf8.DecodeRuneInString(s)
	if r >= 0x1f1e6 && r <= 0x1f1ff || r >= 0x1f3f3 && r <= 0x1f3f4 {
		return 10
	}
	return 9 // Biểu tượng (Symbols) — never misclassify ASCII keycaps into Zalo!
}

func ensureEmojiKeywordIndex() {
	ensureIcons()
	if emojiKeywordsByKey != nil {
		return
	}
	idx := make(map[string]*strings.Builder, len(emojiPackOrder))
	for kw, ems := range emojiSGIndex {
		if kw == "" {
			continue
		}
		for _, em := range ems {
			b := idx[em]
			if b == nil {
				b = &strings.Builder{}
				idx[em] = b
			} else if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(kw)
		}
	}
	out := make(map[string]string, len(idx))
	for k, b := range idx {
		out[k] = b.String()
	}
	emojiKeywordsByKey = out
}

func emojiSearchKeywords(s string) string {
	ensureEmojiKeywordIndex()
	var out strings.Builder
	if desc := emojiCodeKeywords[s]; desc != "" {
		out.WriteString(desc)
	} else if strings.HasPrefix(s, "/") {
		if desc := emojiCodeKeywords[strings.ToLower(s)]; desc != "" {
			out.WriteString(desc)
		}
	}
	if sg := emojiKeywordsByKey[s]; sg != "" {
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(sg)
	}
	for _, r := range s {
		if r == 0xfe0f || r == 0x200d {
			continue
		}
		for set, desc := range emojiKeywords {
			if strings.ContainsRune(set, r) {
				if out.Len() > 0 {
					out.WriteByte(' ')
				}
				out.WriteString(desc)
			}
		}
	}
	if s == "🇻🇳" {
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString("việt nam vietnam cờ vn")
	}
	return out.String()
}

func matchEmojiTokens(s string, group int, tokens []string) bool {
	if len(tokens) == 0 {
		return true
	}
	haystack := searchFold(s + " " + emojiTabs[group] + " " + emojiSearchKeywords(s))
	for _, tok := range tokens {
		if tok == "" {
			continue
		}
		if !strings.Contains(haystack, tok) && !strings.Contains(s, tok) {
			return false
		}
	}
	return true
}

func searchEmojis(rawQuery string) []string {
	ensureEmojiKeywordIndex()
	q := searchFold(strings.TrimSpace(rawQuery))
	tokens := strings.Fields(q)
	if len(tokens) == 0 {
		return nil
	}
	var out []string
	if len(emojiPackOrder) > 0 {
		for _, s := range emojiPackOrder {
			if emojiHiddenKeys[s] {
				continue
			}
			group := emojiGroup(s)
			if matchEmojiTokens(s, group, tokens) {
				out = append(out, s)
			}
		}
		return out
	}
	for s := range emojiIndex {
		if emojiHiddenKeys[s] {
			continue
		}
		if strings.HasPrefix(s, "/") && s != strings.ToLower(s) {
			continue
		}
		group := emojiGroup(s)
		if matchEmojiTokens(s, group, tokens) {
			out = append(out, s)
		}
	}
	sortEmojiList(out)
	return out
}

func sortEmojiList(list []string) {
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		ra, oka := emojiOrderRank[a]
		rb, okb := emojiOrderRank[b]
		if oka && okb {
			return ra < rb
		}
		if oka != okb {
			return oka
		}
		aZalo, bZalo := strings.HasPrefix(a, "/"), strings.HasPrefix(b, "/")
		if aZalo != bZalo {
			return aZalo
		}
		return a < b
	})
}

func emojiCatalogForSection(tab int) []string {
	ensureIcons()
	if tab < 2 || tab >= len(emojiTabs) {
		return nil
	}
	secIdx := tab - 2
	if len(emojiPackOrder) > 0 && secIdx < len(emojiPackSections) {
		start := emojiPackSections[secIdx]
		end := len(emojiPackOrder)
		if secIdx+1 < len(emojiPackSections) {
			end = emojiPackSections[secIdx+1]
		}
		if start < 0 {
			start = 0
		}
		if end > len(emojiPackOrder) {
			end = len(emojiPackOrder)
		}
		if start < end {
			return emojiPackOrder[start:end]
		}
	}
	var out []string
	for s := range emojiIndex {
		if emojiHiddenKeys[s] {
			continue
		}
		if strings.HasPrefix(s, "/") && s != strings.ToLower(s) {
			continue
		}
		if emojiGroup(s) == tab {
			out = append(out, s)
		}
	}
	sortEmojiList(out)
	return out
}

func openUnifiedPopover(mode, threadIdx int, alignLeft bool, initialQuery string) *deskSheet {
	return openUnifiedPopoverWithGIFQuery(mode, threadIdx, alignLeft, initialQuery, gifQuery{word: initialQuery})
}

func openUnifiedPopoverWithGIFQuery(mode, threadIdx int, alignLeft bool, initialQuery string, gq gifQuery) *deskSheet {
	if groups == nil || threadIdx < 0 || threadIdx >= len(groups.rows) {
		if len(people) == 0 || threadIdx < 0 || threadIdx >= len(people) {
			return nil
		}
	}
	ensureIcons()
	// If unified media dock is already open, switch tabs in-place without sheet teardown!
	if sheet != nil && sheet.emojis != nil {
		p := sheet.emojis
		p.thread = threadIdx
		p.threadID = threadIDForIndex(threadIdx)
		if mode == popoverTabGIF && (gq.category != "" || gq.dictID != "" || gq.word != "") {
			p.switchModeWithGIFQuery(sheet, mode, gq)
		} else {
			p.switchMode(sheet, mode)
		}
		if initialQuery != "" && mode != popoverTabGIF {
			sheet.input = initialQuery
			sheet.entry = draftEditor{}
			p.collect(sheet)
		}
		return sheet
	}

	title := "Biểu cảm"
	hint := "Tìm kiếm biểu cảm"
	switch mode {
	case popoverTabSticker:
		title = "Nhãn dán"
		hint = "Tìm kiếm sticker"
	case popoverTabGIF:
		title = "GIF"
		hint = "Tìm kiếm GIF"
	}
	d := newSheet(title, nil)
	d.hint = hint
	d.input = initialQuery
	ch := make(chan string, 1)
	d.progress = ch
	tid := threadIDForIndex(threadIdx)
	p := &emojiPanel{
		mode:           mode,
		thread:         threadIdx,
		threadID:       tid,
		alignLeft:      alignLeft,
		hoverHeaderTab: -1,
		hoverEmojiTab:  -1,
		searchFocused:  strings.TrimSpace(initialQuery) != "" || strings.TrimSpace(gq.word) != "",
		notifyCh:       ch,
	}
	d.emojis = p
	d.release = p.release
	switch mode {
	case popoverTabSticker:
		p.stickers = newStickerPanelForThread(threadIdx, tid, p.notify)
		p.stickers.bootstrap(d, initialQuery)
	case popoverTabGIF:
		p.gifs = newEmbeddedGIFPanel(threadIdx, tid, gq)
	default:
		p.collect(d)
	}
	return d
}

func emojiPicker(x, y int) {
	if sheet != nil && sheet.emojis != nil {
		if sheet.emojis.mode == popoverTabEmoji {
			sheet.close(false)
			focus = "draft"
			return
		}
		sheet.emojis.switchMode(sheet, popoverTabEmoji)
		return
	}
	if consumeRecentMediaDockDismiss("emoji") {
		return
	}
	openUnifiedPopover(popoverTabEmoji, selected, false, "")
}

func (p *emojiPanel) notify() {
	wakeUI()
	if p == nil || p.notifyCh == nil {
		return
	}
	select {
	case p.notifyCh <- "":
	default:
	}
}

func (p *emojiPanel) release() {
	if p == nil {
		return
	}
	if p.stickers != nil {
		p.stickers.close()
	}
	if p.gifs != nil {
		p.gifs.close()
	}
}

func (p *emojiPanel) acceptsSearchInput() bool {
	if p == nil {
		return false
	}
	if p.mode == popoverTabSticker && p.stickers != nil && p.stickers.view != stickerViewMain {
		return false
	}
	if p.mode == popoverTabGIF && p.gifs != nil && p.gifs.previewItem != nil {
		return false
	}
	return true
}

func (p *emojiPanel) animating() bool {
	if p == nil {
		return false
	}
	switch p.mode {
	case popoverTabSticker:
		return p.stickers != nil && p.stickers.animating()
	case popoverTabGIF:
		return p.gifs != nil && p.gifs.animating()
	default:
		return false
	}
}

func (p *emojiPanel) poll(d *deskSheet) bool {
	if p == nil || d == nil {
		return false
	}
	changed := false
	switch p.mode {
	case popoverTabSticker:
		if p.stickers != nil && p.stickers.poll(d) {
			changed = true
		}
	case popoverTabGIF:
		if p.gifs != nil && p.gifs.poll(d) {
			changed = true
		}
	}
	return changed
}

func (p *emojiPanel) stickerBarHeight() int {
	if p != nil && p.docked {
		return pcStickerTabH // 56px docked
	}
	return stickerFooterH // 40px undocked
}

func (p *emojiPanel) switchMode(d *deskSheet, nextMode int) {
	p.switchModeWithGIFQuery(d, nextMode, gifQuery{})
}

func (p *emojiPanel) switchModeWithGIFQuery(d *deskSheet, nextMode int, gq gifQuery) {
	if p == nil || d == nil {
		return
	}
	if p.mode == nextMode && (nextMode != popoverTabGIF || (gq.word == "" && gq.category == "" && gq.dictID == "")) {
		return
	}
	if p.stickers != nil && nextMode != popoverTabSticker {
		p.stickers.cancelSearch()
		p.stickers.stopHoverAnimation()
	}
	if p.gifs != nil && nextMode != popoverTabGIF {
		p.gifs.freezeOffTab()
	}
	p.mode = nextMode
	p.hoverEmojiTab = -1
	p.hoverEmojiKey = ""
	p.hoverSearch = false
	p.hoverClear = false
	p.searchFocused = strings.TrimSpace(gq.word) != ""
	d.input = strings.TrimSpace(gq.word)
	d.entry = draftEditor{}
	d.entryOffset = 0
	d.at, d.scroll, d.status = 0, 0, ""

	switch nextMode {
	case popoverTabSticker:
		d.title = "Nhãn dán"
		d.hint = "Tìm kiếm sticker"
		if p.stickers == nil {
			p.stickers = newStickerPanelForThread(p.thread, p.threadID, p.notify)
			p.stickers.bootstrap(d, "")
		} else {
			p.stickers.thread = p.thread
			p.stickers.threadID = p.threadID
			p.stickers.onEnterTab(d)
		}
	case popoverTabGIF:
		d.title = "GIF"
		d.hint = "Tìm kiếm GIF"
		if p.gifs == nil {
			p.gifs = newEmbeddedGIFPanel(p.thread, p.threadID, gq)
		} else {
			p.gifs.threadID = p.threadID
			p.gifs.chatIndex = resolveMediaDockThread(p.threadID, p.thread)
			p.gifs.onEnterTab(d, gq)
		}
	default:
		d.title = "Biểu cảm"
		d.hint = "Tìm kiếm biểu cảm"
		p.collect(d)
	}
}

func (p *emojiPanel) popoverRect() (x, y, w, h int) {
	compH := composerHeight()
	if p != nil && p.docked {
		chatX := chatLeft()
		availW := max(260, split()-chatX-16)
		w = min(popoverWidth, availW)
		x = max(8, split()-w)
		y = max(titleH+8, top)
		h = max(popoverMinHeight, H-compH-y)
		return x, y, w, h
	}
	w = min(popoverWidth, max(260, W-16))
	h = min(popoverMaxHeight, max(popoverMinHeight, H-compH-24))
	if p != nil && p.alignLeft {
		x = chatLeft() + 8
		if x+w > split()-8 {
			x = max(8, split()-w-8)
		}
	} else {
		x = max(8, split()-w-12)
	}
	// Exact upstream -4px gap above composer, identical across STICKER | EMOJI | GIF.
	y = max(titleH+8, H-compH-h-4)
	return x, y, w, h
}

func emojiGridLeftPad(w int) int {
	gridW := emojiCols*emojiPitch - (emojiPitch - emojiCellSize)
	return max(8, (w-gridW)/2)
}

func emojiBounds() (int, int, int, int) {
	var p *emojiPanel
	if sheet != nil {
		p = sheet.emojis
	}
	x, y, w, h := p.popoverRect()
	gridTop := popoverSearchY + popoverSearchH + popoverSectionH
	gridH := max(emojiPitch*2, h-popoverFooterH-4-gridTop)
	rows := max(2, gridH/emojiPitch)
	return x, y, w, rows
}

func (p *emojiPanel) buildEmojiVisualRows(d *deskSheet) {
	if p == nil {
		return
	}
	p.items = p.items[:0]
	p.visualRows = p.visualRows[:0]
	if p.sectionRowOf == nil {
		p.sectionRowOf = make(map[int]int, len(emojiTabs))
	} else {
		clear(p.sectionRowOf)
	}
	q := ""
	if d != nil {
		q = strings.TrimSpace(d.input)
	}
	appendItemRows := func(tab int, title string, list []string, withInlineHeader bool) {
		if withInlineHeader {
			p.visualRows = append(p.visualRows, emojiVisualRow{
				isHeader: true,
				tab:      tab,
				title:    title,
			})
		}
		p.sectionRowOf[tab] = len(p.visualRows)
		for i := 0; i < len(list); i += emojiCols {
			endIdx := min(len(list), i+emojiCols)
			chunk := list[i:endIdx]
			base := len(p.items)
			p.items = append(p.items, chunk...)
			p.visualRows = append(p.visualRows, emojiVisualRow{
				tab:      tab,
				title:    title,
				items:    chunk,
				itemBase: base,
			})
		}
	}

	if q != "" {
		found := searchEmojis(q)
		appendItemRows(p.tab, "Kết quả tìm kiếm", found, false)
		return
	}

	if p.tab == 1 {
		favs := emojiFavorites()
		seen := make(map[string]bool, len(favs))
		clean := make([]string, 0, len(favs))
		for _, s := range favs {
			key := canonicalEmoji(s)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			clean = append(clean, key)
		}
		appendItemRows(1, emojiTabs[1], clean, false)
		return
	}

	// Continuous multi-section list: Recent -> 86 Zalo emoticons -> People -> ... -> Flags.
	recSrc := emojiRecents()
	if len(recSrc) == 0 {
		recSrc = emojiDefaultRecents
	}
	seenRec := make(map[string]bool, len(recSrc))
	recClean := make([]string, 0, len(recSrc))
	for _, s := range recSrc {
		key := canonicalEmoji(s)
		if key == "" || seenRec[key] {
			continue
		}
		seenRec[key] = true
		recClean = append(recClean, key)
	}
	firstSection := true
	if len(recClean) > 0 {
		appendItemRows(0, emojiTabs[0], recClean, false)
		firstSection = false
	}
	for tab := 2; tab < len(emojiTabs); tab++ {
		secItems := emojiCatalogForSection(tab)
		if len(secItems) == 0 {
			continue
		}
		appendItemRows(tab, emojiTabs[tab], secItems, !firstSection)
		firstSection = false
	}
}

func (p *emojiPanel) jumpToEmojiTab(d *deskSheet, tab int) {
	if p == nil || d == nil {
		return
	}
	prevTab := p.tab
	p.tab = tab
	if prevTab == 1 || tab == 1 || len(p.visualRows) == 0 || strings.TrimSpace(d.input) != "" {
		d.input = ""
		d.entry = draftEditor{}
		d.entryOffset = 0
		p.buildEmojiVisualRows(d)
	}
	if rowIdx, ok := p.sectionRowOf[tab]; ok {
		d.scroll = rowIdx
		if rowIdx < len(p.visualRows) && !p.visualRows[rowIdx].isHeader && len(p.visualRows[rowIdx].items) > 0 {
			d.at = p.visualRows[rowIdx].itemBase
		} else {
			d.at = 0
		}
	} else {
		d.scroll = 0
		d.at = 0
	}
	p.clampEmojiScroll(d)
}

func (p *emojiPanel) clampEmojiScroll(d *deskSheet) {
	if p == nil || d == nil {
		return
	}
	_, _, _, rows := emojiBounds()
	totalRows := len(p.visualRows)
	maxScroll := max(0, totalRows-rows)
	d.scroll = max(0, min(maxScroll, d.scroll))
	// Sync bottom active category tab with topmost visible visual row during continuous scroll.
	if strings.TrimSpace(d.input) == "" && p.tab != 1 && d.scroll < len(p.visualRows) {
		p.tab = p.visualRows[d.scroll].tab
	}
}

func (p *emojiPanel) collect(d *deskSheet) {
	if p == nil || d == nil {
		return
	}
	switch p.mode {
	case popoverTabSticker:
		if p.stickers != nil {
			p.stickers.onSearchInput(d)
		}
		return
	case popoverTabGIF:
		if p.gifs != nil {
			p.gifs.onInput(d)
		}
		return
	}
	ensureIcons()
	d.at, d.scroll = 0, 0
	p.buildEmojiVisualRows(d)
	if strings.TrimSpace(d.input) == "" && p.tab != 0 && p.tab != 1 {
		if rowIdx, ok := p.sectionRowOf[p.tab]; ok {
			d.scroll = rowIdx
			if rowIdx < len(p.visualRows) && len(p.visualRows[rowIdx].items) > 0 {
				d.at = p.visualRows[rowIdx].itemBase
			}
		}
	}
	p.clampEmojiScroll(d)
}

func (p *emojiPanel) scroll(d *deskSheet, delta int) {
	if p == nil || d == nil {
		return
	}
	switch p.mode {
	case popoverTabSticker:
		if p.stickers != nil {
			p.stickers.scroll(d, p, delta)
		}
		return
	case popoverTabGIF:
		if p.gifs != nil {
			p.gifs.scroll(d, delta)
		}
		return
	}
	if len(p.visualRows) == 0 {
		p.buildEmojiVisualRows(d)
	}
	d.scroll += delta
	p.clampEmojiScroll(d)
}

func drawPopoverChrome(x, y, w, h, activeTab int) {
	var p *emojiPanel
	if sheet != nil {
		p = sheet.emojis
	}
	drawMediaDockChrome(p, x, y, w, h, activeTab)
}

func drawMediaDockChrome(p *emojiPanel, x, y, w, h, activeTab int) {
	c := theme
	// Zalo PC --shadow-overlay + 8px radius popover-v3 container.
	drawOverlayShadow(x, y, w, h, cardR)
	box(x-1, y-1, w+2, h+2, cardR+1, c.border)
	box(x, y, w, h, cardR, c.bg)

	// Top tab bar (.media-dock-tabs, height 47px): STICKER | EMOJI | GIF + Expand/Dock button.
	tabAreaW := w - 38
	tabW := tabAreaW / 3
	for j, label := range popoverTabLabels {
		tx0 := x + 6 + j*tabW
		cx := tx0 + tabW/2
		col := c.tabText
		if j == activeTab {
			col = c.accent
		} else if p != nil && p.hoverHeaderTab == j {
			box(tx0+6, y+8, tabW-12, popoverHeaderH-16, 6, c.hover)
			col = c.fg
		}
		center(cx, y+popoverHeaderH/2, pcFontBody, label, col, 1)
	}
	// Top-right Expand / Dock toggle button (.media-span-button: icon-expand / icon-collapse).
	expX, expY := x+w-34, y+(popoverHeaderH-28)/2
	expCol := c.sub
	if p != nil && p.hoverExpand {
		box(expX, expY, 28, 28, 14, c.hover)
		expCol = c.fg
	}
	expIcon := "icon-expand"
	if p != nil && p.docked {
		expIcon = "icon-collapse"
	}
	ico(expIcon, expX+14, expY+14, 16, expCol)

	fill(x, y+popoverHeaderH-1, w, 1, c.line)
	indX := x + 6 + activeTab*tabW + 14
	indW := max(24, tabW-28)
	fill(indX, y+popoverHeaderH-pcTabIndicatorH, indW, pcTabIndicatorH, c.borderFocus)
}

func popoverSearchMetrics(x, y, w int) (sx, sy, sw, sh, textX, textMaxW int) {
	sx, sy, sw, sh = x+popoverSearchPad, y+popoverSearchY, w-popoverSearchPad*2, popoverSearchH
	textX = sx + 28
	textMaxW = max(16, sw-52)
	return
}

func (p *emojiPanel) placeSearch(d *deskSheet, mx int, extend bool) {
	if p == nil || d == nil || !p.acceptsSearchInput() {
		return
	}
	x, y, w, _ := p.popoverRect()
	_, _, _, _, textX, _ := popoverSearchMetrics(x, y, w)
	e := d.entryEditor()
	relX := mx - textX + d.entryOffset
	n := sort.Search(e.end(), func(j int) bool {
		return width(d.entryPart(0, j), pcFontSmall, 0)+width(d.entryPart(0, j+1), pcFontSmall, 0) > 2*relX
	})
	e.move(n, extend)
	p.searchFocused = true
}

func (p *emojiPanel) textInputRect(d *deskSheet) (rect, bool) {
	if p == nil || d == nil || !p.acceptsSearchInput() {
		return rect{}, false
	}
	x, y, w, _ := p.popoverRect()
	_, sy, _, sh, textX, textMaxW := popoverSearchMetrics(x, y, w)
	e := d.entryEditor()
	headW := width(d.entryPart(0, e.head), pcFontSmall, 0)
	preW := 0
	if e.composing() {
		preW = width(e.preedit, pcFontSmall, 0)
	}
	cx := textX + min(textMaxW, max(0, headW+preW-d.entryOffset))
	return rr(cx, sy+5, 2, max(14, sh-10)), true
}

func drawPopoverSearch(d *deskSheet, x, y, w int, placeholder string, loading bool) {
	var p *emojiPanel
	if sheet != nil {
		p = sheet.emojis
	}
	drawMediaDockSearch(p, d, x, y, w, placeholder, loading)
}

func drawMediaDockSearch(p *emojiPanel, d *deskSheet, x, y, w int, placeholder string, loading bool) {
	c := theme
	ct := chromeTokens()
	sx, sy, sw, sh, textX, textMaxW := popoverSearchMetrics(x, y, w)
	e := d.entryEditor()
	composing := e.composing()
	focused := p != nil && p.searchFocused
	radius := sh / 2 // capsule pill matching Real Zalo PC border-radius: 20px on 26px input
	if focused || composing {
		box(sx, sy, sw, sh, radius, c.inputOutlineBg)
		strokeBox(sx, sy, sw, sh, radius, c.inputFocusBorder)
	} else {
		bg := c.inputOutlineBg
		if p != nil && p.hoverSearch {
			bg = c.hover
			if theme == night {
				bg = c.fieldHover
			}
		}
		box(sx, sy, sw, sh, radius, bg)
		strokeBoxAlpha(sx, sy, sw, sh, radius, ct.borderSubtleRGB, ct.borderSubtleA)
	}
	ico("outline-search", sx+14, sy+sh/2, 14, c.sub)

	cy := sy + sh/2

	if d.input == "" && !composing {
		str(textX, cy, pcFontSmall, trim(placeholder, textMaxW, pcFontSmall, 0), c.soft, 0)
		if focused {
			fill(textX, cy-7, 1, 14, c.fg)
		}
	} else {
		clipPush(textX, sy+2, textMaxW+3, sh-4)
		headW := width(d.entryPart(0, e.head), pcFontSmall, 0)
		preW := 0
		if composing {
			preW = width(e.preedit, pcFontSmall, 0)
		}
		totalW := width(d.entryPart(0, e.end()), pcFontSmall, 0) + preW
		d.entryOffset = min(max(0, totalW-textMaxW), max(headW+preW-textMaxW, min(d.entryOffset, headW)))
		dx := textX - d.entryOffset
		if a, endPos := e.span(); a != endPos {
			sl := width(d.entryPart(0, a), pcFontSmall, 0)
			sr := width(d.entryPart(0, endPos), pcFontSmall, 0)
			fill(dx+sl, cy-8, max(1, sr-sl), 16, ct.selectionBG)
		}
		if composing {
			prefix := d.entryPart(0, e.head)
			suffix := d.entryPart(e.head, e.end())
			str(dx, cy, pcFontSmall, prefix, c.fg, 0)
			px := dx + headW
			str(px, cy, pcFontSmall, e.preedit, c.fg, 0)
			fill(px, cy+7, max(1, preW), 1, c.accent)
			if suffix != "" {
				str(px+preW, cy, pcFontSmall, suffix, c.fg, 0)
			}
			if focused {
				fill(px+preW, cy-7, 1, 14, c.fg)
			}
		} else {
			str(dx, cy, pcFontSmall, d.entryPart(0, e.end()), c.fg, 0)
			if focused {
				fill(dx+headW, cy-7, 1, 14, c.fg)
			}
		}
		clipPop()
	}

	if loading {
		ico("icon-outline-sync", sx+sw-14, cy, 13, c.accent)
	} else if d.input != "" {
		clrCol := c.sub
		if p != nil && p.hoverClear {
			box(sx+sw-23, cy-9, 18, 18, 9, c.hover)
			clrCol = c.fg
		}
		ico("close_18", sx+sw-14, cy, 12, clrCol)
	}
}

func (p *emojiPanel) draw(d *deskSheet) {
	if p == nil || d == nil {
		return
	}
	switch p.mode {
	case popoverTabSticker:
		if p.stickers == nil {
			p.stickers = newStickerPanelForThread(p.thread, p.threadID, p.notify)
			p.stickers.bootstrap(d, d.input)
		}
		p.stickers.draw(d, p)
		return
	case popoverTabGIF:
		if p.gifs == nil {
			p.gifs = newEmbeddedGIFPanel(p.thread, p.threadID, gifQuery{word: d.input})
		}
		p.gifs.drawInDock(d, p)
		return
	}

	if len(p.visualRows) == 0 && len(p.items) == 0 {
		p.buildEmojiVisualRows(d)
	}
	x, y, w, h := p.popoverRect()
	c := theme
	p.clampEmojiScroll(d)
	drawMediaDockChrome(p, x, y, w, h, popoverTabEmoji)
	drawMediaDockSearch(p, d, x, y, w, d.hint, false)

	// Sticky active section header (.emoji-separator)
	secY := y + popoverSearchY + popoverSearchH + popoverSectionH/2 + 1
	label := emojiTabs[p.tab]
	if strings.TrimSpace(d.input) != "" {
		label = "Kết quả tìm kiếm"
	} else if d.scroll < len(p.visualRows) {
		label = p.visualRows[d.scroll].title
	}
	str(x+16, secY, 13, label, c.fg, 1)

	hint := "Chuột phải: ★"
	if p.hoverEmojiKey != "" {
		if isASCIIString(p.hoverEmojiKey) {
			hint = p.hoverEmojiKey + " · Chuột phải: ★"
		} else if kw := emojiSearchKeywords(p.hoverEmojiKey); kw != "" {
			if first := strings.Fields(kw); len(first) > 0 {
				hint = first[0] + " · ★"
			}
		}
	} else if p.hoverEmojiTab >= 0 && p.hoverEmojiTab < len(emojiTabs) {
		hint = emojiTabs[p.hoverEmojiTab]
	} else if emojiPrivateMode() {
		hint = "Riêng tư · Chuột phải: ★"
	}
	end(x+w-14, secY, 11, trim(hint, w-150, 11, 0), c.sub, 0)

	// Scrollable 8-column continuous emoji grid (26x26px crisp from native 32x32 PNGs).
	gridTop := y + popoverSearchY + popoverSearchH + popoverSectionH
	gridH := max(emojiPitch*2, h-popoverFooterH-4-(popoverSearchY+popoverSearchH+popoverSectionH))
	rows := max(2, gridH/emojiPitch)
	leftPad := emojiGridLeftPad(w)
	favs := emojiFavorites()
	favSet := make(map[string]bool, len(favs))
	for _, f := range favs {
		favSet[canonicalEmoji(f)] = true
	}

	clipPush(x+4, gridTop, w-8, rows*emojiPitch)
	stopRow := min(len(p.visualRows), d.scroll+rows)
	for vr := d.scroll; vr < stopRow; vr++ {
		row := p.visualRows[vr]
		yy := gridTop + (vr-d.scroll)*emojiPitch
		if row.isHeader {
			str(x+16, yy+emojiPitch/2, 13, row.title, c.sub, 1)
			continue
		}
		for col, key := range row.items {
			flatIdx := row.itemBase + col
			xx := x + leftPad + col*emojiPitch
			if flatIdx == d.at {
				box(xx, yy, emojiCellSize, emojiCellSize, 5, c.hover)
			}
			if pos, ok := emojiIndex[key]; ok {
				drawEmoji(pos, xx+5, yy+emojiCellSize/2, 26)
			}
			if favSet[key] {
				ico("Star_16_Filled", xx+emojiCellSize-5, yy+6, 9, c.accent)
			}
		}
	}
	clipPop()

	if len(p.items) == 0 {
		emptyMsg := "Chưa có biểu tượng"
		if strings.TrimSpace(d.input) != "" {
			emptyMsg = "Không tìm thấy kết quả"
		} else if p.tab == 1 {
			emptyMsg = "Chuột phải vào biểu tượng để thêm yêu thích"
		}
		center(x+w/2, gridTop+rows*emojiPitch/2, 13, emptyMsg, c.sub, 0)
	}

	// Thin scrollbar
	if totalRows := len(p.visualRows); totalRows > rows {
		drawScrollbar(x+w-6, gridTop, rows*emojiPitch, totalRows, rows, d.scroll)
	}

	// Bottom category icon bar (.emoji-tabs, height 40px, official Zalo PC font icons)
	barY := y + h - popoverFooterH
	fill(x, barY, w, 1, c.line)
	slotW := (w - 10) / len(emojiTabs)
	searching := strings.TrimSpace(d.input) != ""
	for j, iconName := range emojiTabFontIcons {
		sx := x + 5 + j*slotW
		cx := sx + slotW/2
		cy := barY + popoverFooterH/2
		active := !searching && p.tab == j
		hovered := p.hoverEmojiTab == j
		if hovered && !active {
			box(sx+2, barY+5, slotW-4, popoverFooterH-10, 5, c.hover)
		}
		ink := c.sub
		if active {
			ink = c.accent
			if j == 1 {
				iconName = "Star_20_Filled"
			}
			fill(sx+4, y+h-pcTabIndicatorH, slotW-8, pcTabIndicatorH, c.borderFocus)
		} else if hovered {
			ink = c.fg
		}
		ico(iconName, cx, cy, 18, ink)
	}
}

func (p *emojiPanel) hover(d *deskSheet, mx, my int) bool {
	if p == nil || d == nil {
		return false
	}
	p.hoverX, p.hoverY = mx, my
	// Support mouse-drag text selection inside the shared search bar.
	if d.entry.selecting && p.acceptsSearchInput() && mx >= 0 {
		p.placeSearch(d, mx, true)
		return true
	}

	prevHeaderTab := p.hoverHeaderTab
	prevExpand := p.hoverExpand
	prevSearch := p.hoverSearch
	prevClear := p.hoverClear
	prevEmojiTab := p.hoverEmojiTab
	prevEmojiKey := p.hoverEmojiKey
	prevAt := d.at

	p.hoverHeaderTab = -1
	p.hoverExpand = false
	p.hoverSearch = false
	p.hoverClear = false
	p.hoverEmojiTab = -1
	p.hoverEmojiKey = ""

	l, t, w, h := p.popoverRect()
	x, y := mx-l, my-t
	inside := mx >= 0 && my >= 0 && x >= 0 && x < w && y >= 0 && y < h

	inStickerTool := p.mode == popoverTabSticker && p.stickers != nil && p.stickers.view != stickerViewMain
	if inside && !inStickerTool {
		if y < popoverHeaderH {
			if x >= w-38 {
				p.hoverExpand = true
			} else {
				tabAreaW := w - 38
				tabW := max(1, tabAreaW/3)
				if x >= 6 && x < 6+tabW*3 {
					p.hoverHeaderTab = (x - 6) / tabW
				}
			}
		} else if y >= popoverSearchY && y < popoverSearchY+popoverSearchH && x >= popoverSearchPad && x < w-popoverSearchPad {
			p.hoverSearch = true
			if d.input != "" && x >= w-36 && x <= w-popoverSearchPad {
				p.hoverClear = true
			}
		}
	}

	subChanged := false
	switch p.mode {
	case popoverTabSticker:
		if p.stickers != nil {
			subChanged = p.stickers.hover(d, p, mx, my)
		}
	case popoverTabGIF:
		if p.gifs != nil {
			subChanged = p.gifs.hover(d, mx, my)
		}
	default:
		j := p.cell(d, mx, my)
		d.at = j
		if j >= 0 && j < len(p.items) {
			p.hoverEmojiKey = p.items[j]
		}
		if inside && y >= h-popoverFooterH && x >= 5 && x < w-5 {
			slotW := max(1, (w-10)/len(emojiTabs))
			tab := (x - 5) / slotW
			if tab >= 0 && tab < len(emojiTabs) {
				p.hoverEmojiTab = tab
			}
		}
	}

	return subChanged ||
		prevHeaderTab != p.hoverHeaderTab ||
		prevExpand != p.hoverExpand ||
		prevSearch != p.hoverSearch ||
		prevClear != p.hoverClear ||
		prevEmojiTab != p.hoverEmojiTab ||
		prevEmojiKey != p.hoverEmojiKey ||
		prevAt != d.at
}

func (p *emojiPanel) cell(d *deskSheet, mx, my int) int {
	if p == nil || d == nil {
		return -1
	}
	p.hoverX, p.hoverY = mx, my
	if p.mode == popoverTabSticker {
		if p.stickers != nil {
			return p.stickers.hoverCell(d, p, mx, my)
		}
		return -1
	}
	if p.mode == popoverTabGIF {
		return -1
	}
	if len(p.visualRows) == 0 && len(p.items) > 0 {
		p.buildEmojiVisualRows(d)
	}
	x, y, w, h := p.popoverRect()
	gridTop := y + popoverSearchY + popoverSearchH + popoverSectionH
	gridH := max(emojiPitch*2, h-popoverFooterH-4-(popoverSearchY+popoverSearchH+popoverSectionH))
	rows := max(2, gridH/emojiPitch)
	leftPad := emojiGridLeftPad(w)
	rx := mx - (x + leftPad)
	ry := my - gridTop
	if rx < 0 || rx >= emojiCols*emojiPitch || ry < 0 || ry >= rows*emojiPitch {
		return -1
	}
	vr := d.scroll + ry/emojiPitch
	col := rx / emojiPitch
	if vr < 0 || vr >= len(p.visualRows) {
		return -1
	}
	row := p.visualRows[vr]
	if row.isHeader || col < 0 || col >= len(row.items) {
		return -1
	}
	j := row.itemBase + col
	if j < 0 || j >= len(p.items) {
		return -1
	}
	return j
}

func (p *emojiPanel) pick(d *deskSheet, j int, fav bool) {
	if j < 0 || j >= len(p.items) {
		return
	}
	s := p.items[j]
	if fav {
		toggleFavoriteEmoji(s)
		if p.tab == 1 {
			p.collect(d)
		}
		return
	}
	recordRecentEmoji(s)
	// Keep .media-dock open on emoji click for seamless multi-emoji entry (P6B-11).
	insertDraftKeepOpen(s)
	if strings.TrimSpace(d.input) == "" && p.tab != 1 {
		prevRows := len(p.visualRows)
		savedScroll := d.scroll
		savedAt := d.at
		p.buildEmojiVisualRows(d)
		if savedScroll > 0 && len(p.visualRows) > prevRows {
			savedScroll += len(p.visualRows) - prevRows
		}
		d.scroll = savedScroll
		d.at = min(savedAt, max(0, len(p.items)-1))
		p.clampEmojiScroll(d)
	}
}

func (p *emojiPanel) click(d *deskSheet, mx, my int, right bool) {
	if p == nil || d == nil {
		return
	}
	l, t, w, h := p.popoverRect()
	x, y := mx-l, my-t

	// Outside click (left OR right, matching upstream mousedown outside) dismisses popover cleanly.
	if x < 0 || x >= w || y < 0 || y >= h {
		d.close(false)
		focus = "draft"
		return
	}

	// Shared top tab header (STICKER | EMOJI | GIF + Expand/Dock) when not in Sticker Store/Manager header.
	inStickerTool := p.mode == popoverTabSticker && p.stickers != nil && p.stickers.view != stickerViewMain
	if !right && !inStickerTool && y < popoverHeaderH {
		p.searchFocused = false
		if x >= w-38 {
			p.docked = !p.docked
			return
		}
		tabAreaW := w - 38
		tabW := max(1, tabAreaW/3)
		if x >= 6 && x < 6+tabW*3 {
			tab := (x - 6) / tabW
			switch tab {
			case popoverTabSticker:
				p.switchMode(d, popoverTabSticker)
			case popoverTabEmoji:
				p.switchMode(d, popoverTabEmoji)
			case popoverTabGIF:
				p.switchMode(d, popoverTabGIF)
			}
		}
		return
	}

	// Shared search bar interaction (clear X + click-to-place caret).
	if !right && p.acceptsSearchInput() && y >= popoverSearchY && y < popoverSearchY+popoverSearchH && x >= popoverSearchPad && x < w-popoverSearchPad {
		if d.input != "" && x >= w-36 && x <= w-popoverSearchPad {
			d.input = ""
			d.entry = draftEditor{}
			d.entryOffset = 0
			d.at, d.scroll, d.status = 0, 0, ""
			p.searchFocused = true
			p.collect(d)
			return
		}
		p.placeSearch(d, mx, false)
		d.entry.selecting = true
		return
	}

	// Clicking anywhere outside the search input clears focus (no sticky blue border).
	p.searchFocused = false

	switch p.mode {
	case popoverTabSticker:
		if p.stickers != nil {
			p.stickers.click(d, p, mx, my, right)
		}
		return
	case popoverTabGIF:
		if p.gifs != nil {
			p.gifs.clickInDock(d, p, mx, my, right)
		}
		return
	}

	// Emoji grid cell click (left = insert + keep open, right = toggle favorite).
	if j := p.cell(d, mx, my); j >= 0 {
		p.searchFocused = false
		p.pick(d, j, right)
		return
	}
	if right {
		return
	}

	// Bottom category icon strip (.emoji-tabs).
	if y >= h-popoverFooterH && x >= 5 && x < w-5 {
		slotW := max(1, (w-10)/len(emojiTabs))
		tab := (x - 5) / slotW
		if tab >= 0 && tab < len(emojiTabs) {
			p.jumpToEmojiTab(d, tab)
		}
	}
}

func (p *emojiPanel) key(d *deskSheet, k int, ctrl bool) bool {
	return p.keyMods(d, k, ctrl, false)
}

func (p *emojiPanel) keyMods(d *deskSheet, k int, ctrl, shift bool) bool {
	if p == nil || d == nil {
		return false
	}
	if k == 27 && d.hint != "" && d.entry.composing() {
		d.entry.cancelComposition()
		return true
	}
	switch p.mode {
	case popoverTabSticker:
		if p.stickers != nil {
			return p.stickers.keyMods(d, p, k, ctrl, shift)
		}
		return false
	case popoverTabGIF:
		if p.gifs != nil {
			return p.gifs.keyInDock(d, p, k, ctrl, shift)
		}
		return false
	}

	// When search input is focused, allow Left/Right/Home/End/Ctrl+A/C/V/Z/Backspace/Delete
	// to edit the search input directly via sheet.go's entryEditor!
	if p.searchFocused {
		switch k {
		case 27:
			d.close(false)
			focus = "draft"
			return true
		case 13:
			if len(p.items) > 0 {
				idx := max(0, min(d.at, len(p.items)-1))
				p.pick(d, idx, ctrl)
			}
			return true
		case 9:
			p.jumpToEmojiTab(d, (p.tab+1)%len(emojiTabs))
			return true
		case keyDownArrow:
			if len(p.items) > 0 {
				p.searchFocused = false
				if d.at < 0 {
					d.at = 0
				}
				return true
			}
		case keyLeft, keyRight, keyHome, keyEnd:
			return false
		default:
			return false
		}
	}

	switch k {
	case 27:
		d.close(false)
		focus = "draft"
		return true
	case 13:
		p.pick(d, d.at, ctrl)
		return true
	case 9:
		p.jumpToEmojiTab(d, (p.tab+1)%len(emojiTabs))
		return true
	case keyLeft:
		d.at--
	case keyRight:
		d.at++
	case keyUpArrow:
		if d.at < emojiCols {
			p.searchFocused = true
			return true
		}
		d.at -= emojiCols
	case keyDownArrow:
		d.at += emojiCols
	case keyHome:
		d.at = 0
	case keyEnd:
		d.at = len(p.items) - 1
	default:
		return false
	}
	_, _, _, rows := emojiBounds()
	if len(p.items) == 0 {
		d.at, d.scroll = 0, 0
		return true
	}
	d.at = max(0, min(d.at, len(p.items)-1))
	for vr, row := range p.visualRows {
		if !row.isHeader && d.at >= row.itemBase && d.at < row.itemBase+len(row.items) {
			if vr < d.scroll {
				d.scroll = vr
			} else if vr >= d.scroll+rows {
				d.scroll = max(0, vr-rows+1)
			}
			break
		}
	}
	p.clampEmojiScroll(d)
	return true
}

// Keep time imported if used for future debounce/animation helpers.
var _ = time.Now
