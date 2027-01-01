package desktop

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const maxComposerHTML = 512 << 10

var composerHTMLClipboard = func() []byte { return nil }

// CF_HTML offsets address bytes, including the header, not UTF-16 positions.
// Never insert headers, the source URL or content outside the selection.
func composerHTMLFragment(raw []byte) []byte {
	if len(raw) == 0 || len(raw) > maxComposerHTML {
		return nil
	}
	raw = bytes.TrimRight(raw, "\x00")
	head := raw[:min(len(raw), 4096)]
	start, end := -1, -1
	for _, line := range bytes.Split(head, []byte{'\n'}) {
		key, v, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		switch string(key) {
		case "StartFragment", "EndFragment":
			n, err := strconv.Atoi(string(bytes.TrimSpace(v)))
			if err != nil {
				return nil
			}
			if string(key) == "StartFragment" {
				start = n
			} else {
				end = n
			}
		}
		if start >= 0 && end >= 0 {
			break
		}
	}
	if start >= 0 || end >= 0 {
		if start < 0 || end <= start || end > len(raw) {
			return nil
		}
		return raw[start:end]
	}
	open := []byte("<!--StartFragment-->")
	i := bytes.Index(raw, open)
	if i < 0 {
		return nil
	}
	raw = raw[i+len(open):]
	j := bytes.Index(raw, []byte("<!--EndFragment-->"))
	if j <= 0 {
		return nil
	}
	return raw[:j]
}

// The HTML is untrusted. Only the styles of a matching plain-text selection
// are used. Do not import attributes as links, user IDs, URLs or attachments.
func clipboardStyle(tag string, attrs []html.Attribute, cs charStyle) charStyle {
	const (
		bold byte = 1 << iota
		italic
		underline
		strike
	)
	switch tag {
	case "b", "strong":
		cs.bits |= bold
	case "em", "i":
		cs.bits |= italic
	case "ins", "u":
		cs.bits |= underline
	case "s", "del":
		cs.bits |= strike
	}
	for _, attr := range attrs {
		if attr.Key != "style" {
			continue
		}
		for declaration := range strings.SplitSeq(strings.ToLower(attr.Val), ";") {
			k, v, ok := strings.Cut(declaration, ":")
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			switch strings.TrimSpace(k) {
			case "font-weight":
				switch v {
				case "bold", "bolder", "500", "600", "700", "800", "900":
					cs.bits |= bold
				case "normal", "light", "lighter", "100", "200", "300", "400":
					cs.bits &^= bold
				}
			case "font-style":
				switch v {
				case "italic":
					cs.bits |= italic
				case "normal":
					cs.bits &^= italic
				}
			case "text-decoration", "text-decoration-line":
				for _, token := range strings.Fields(v) {
					switch token {
					case "underline":
						cs.bits |= underline
					case "line-through":
						cs.bits |= strike
					case "none":
						cs.bits &^= underline | strike
					}
				}
			case "font-size":
				if !strings.HasSuffix(v, "px") && !strings.HasSuffix(v, "pt") {
					continue
				}
				n, err := strconv.ParseFloat(v[:len(v)-2], 64)
				if err != nil || n <= 0 || n > 1000 {
					continue
				}
				if strings.HasSuffix(v, "pt") {
					n *= 1.3281472327365
				}
				switch {
				case n > 25:
					cs.size = 20
				case n >= 18:
					cs.size = 18
				case n <= 13:
					cs.size = 13
				default:
					cs.size = 0
				}
			}
		}
	}
	return cs
}

func composerHTMLMarks(raw []byte, plain string) []charStyle {
	frag := composerHTMLFragment(raw)
	if len(frag) == 0 || !utf8.Valid(frag) || len(plain) == 0 || len(plain) > draftLimit {
		return nil
	}
	type level struct {
		tag   string
		style charStyle
	}
	stack := []level{{}}
	z := html.NewTokenizer(bytes.NewReader(frag))
	marks := make([]charStyle, 0, len(plain))
	offset := 0
	rich := false
	lineBreak := false
	for tokens := 0; tokens < 8192; tokens++ {
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() == io.EOF && rich && offset == len(plain) && len(stack) == 1 {
				return marks
			}
			return nil
		}
		t := z.Token()
		current := stack[len(stack)-1].style
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			switch t.Data {
			case "br":
				if !strings.HasPrefix(plain[offset:], "\n") {
					return nil
				}
				marks = append(marks, charStyle{})
				offset++
				lineBreak = false
				continue
			case "div", "p", "span", "strong", "em", "b", "i", "u", "ins", "s", "del", "a", "font":
			default:
				return nil
			}
			if kind == html.SelfClosingTagToken {
				continue
			}
			if len(stack) >= 64 {
				return nil
			}
			stack = append(stack, level{t.Data, clipboardStyle(t.Data, t.Attr, current)})
		case html.EndTagToken:
			if len(stack) == 1 || stack[len(stack)-1].tag != t.Data {
				return nil
			}
			stack = stack[:len(stack)-1]
			if t.Data == "p" || t.Data == "div" {
				lineBreak = true
			}
		case html.TextToken:
			if lineBreak && strings.HasPrefix(plain[offset:], "\n") && !strings.HasPrefix(t.Data, "\n") {
				marks = append(marks, charStyle{})
				offset++
			}
			lineBreak = false
			if !strings.HasPrefix(plain[offset:], t.Data) {
				return nil
			}
			offset += len(t.Data)
			for range units(t.Data) {
				marks = append(marks, current)
			}
			rich = rich || current != (charStyle{})
		}
	}
	return nil
}

func pasteFormattedDraft(rawText string) bool {
	if focus != "draft" || !editor.rtfMode || editor.composing() || modalTitle != "" ||
		social != nil || sheet != nil || len(menuItems) > 0 || settingsModalOpen() || bizOverlayOpen() || todoModalOpen() ||
		quickEmojiSettingOpen() || mainPhotoOverlayOpen() || isFullWidthNavTab(currentNavTab()) {
		return false
	}
	text := strings.ReplaceAll(strings.ReplaceAll(rawText, "\r\n", "\n"), "\r", "\n")
	if len(text) == 0 || len(text) > draftLimit || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	e := currentDraft()
	a, b := e.span()
	if len(e.text)-len(e.part(a, b))+len(text) > draftLimit {
		return false
	}
	raw := composerHTMLClipboard()
	defer clear(raw)
	marks := composerHTMLMarks(raw, text)
	if len(marks) == 0 {
		return false
	}
	start := units(e.part(0, a))
	e.insert(text)
	all := e.styleMarks()
	if start+len(marks) > len(all) {
		return true
	}
	copy(all[start:], marks)
	if spans := encodeStyleMarks(all); len(spans) <= 128 {
		e.styles = spans
		e.snapRichToGraphemes()
		e.lines = nil
	}
	return true
}
