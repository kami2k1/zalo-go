package desktop

import nativeclip "zalo-go/internal/clipboard"

func init() {
	composerHTMLClipboard = func() []byte { return nativeclip.ReadHTML(maxComposerHTML) }
}
