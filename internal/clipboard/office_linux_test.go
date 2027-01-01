package clipboard

import "testing"

func TestOfficeClipboardTypeGuards(t *testing.T) {
	for s, want := range map[string]bool{"image/png text/rtf": true, "text/rtf\nimage/png\ntext/plain": true, "image/png text/html": false, "image/png text/rtf text/uri-list": false, "text/rtf": false, "text/plain": false} {
		if officeTypes(s) != want {
			t.Fatal("incorrect selection type", s)
		}
	}
}
