package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Exercise both envelopes through the real core parser and a closed transport.
// Only the two list and two preview commands are valid in these tests.
func mockScopedMedia(t *testing.T, rows string, cloud bool) *zalo.Client {
	t.Helper()
	return makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		prefix := "/api/mediastore/"
		if cloud {
			prefix = "/api/media/oneone/"
		}
		var body string
		switch r.Method + " " + r.URL.Path {
		case "GET " + prefix + "list":
			body = `{"error_code":0,"data":{"items":` + rows + `,"last_id":"123456","has_more":true}}`
		case "POST " + prefix + "preview":
			body = `{"error_code":0,"data":` + rows + `}`
		default:
			t.Fatal("unexpected request outside the selected media-store route")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
}

func scopedMediaPages(t *testing.T, c *zalo.Client, thread model.ID, direct bool) [2][]inbox.Message {
	t.Helper()
	page, more, next, err := fetchServerMediaStore(t.Context(), c, thread, direct, libraryTabMedia, 50, "")
	if err != nil || !more || next != "123456" {
		t.Fatal("media list cursor changed while scoping rows")
	}
	preview, err := fetchServerMediaPreview(t.Context(), c, thread, direct)
	if err != nil {
		t.Fatal("media preview failed")
	}
	return [2][]inbox.Message{page, preview}
}

func TestLibraryMediaThreadScope(t *testing.T) {
	const gid = "9007199254740993001"
	const data = `[
		{"group_id":9007199254740993001,"user_id":"12","owner_id":9007199254740993002,"id":"9007199254740993003","client_msg_id":9007199254740993004,"global_msg_id":"9007199254740993005","type":"media","sub_type":1},
		{"groupId":"g9007199254740993001","owner_id":"777","global_msg_id":"12","type":"file"},
		{"group_id":"9007199254740993002","user_id":"9007199254740993001","owner_id":"9007199254740993001","global_msg_id":"13","type":"link"},
		{"global_msg_id":"14","type":"media"},
		{"group_id":"","global_msg_id":"15","type":"media"},
		{"group_id":null,"global_msg_id":"16","type":"media"},
		{"group_id":"u9007199254740993001","global_msg_id":"17","type":"media"},
		{"group_id":"9007199254740993001","groupId":"17","global_msg_id":"18","type":"media"},
		{"group_id":true,"global_msg_id":"19","type":"media"}]`
	c := mockScopedMedia(t, data, false)
	for _, target := range []model.ID{gid, "g" + gid} {
		for _, items := range scopedMediaPages(t, c, target, false) {
			if len(items) != 2 {
				t.Fatalf("mixed group response kept %d rows, want 2", len(items))
			}
			m := items[0]
			if !sameViewerThread(m.ThreadID, gid) || m.UID != "9007199254740993002" || m.Details().MediaStoreID != "9007199254740993003" || m.ClientID != "9007199254740993004" || m.GlobalMsgID() != "9007199254740993005" || m.Self {
				t.Fatal("group, sender, media row, client and global ids must be independent")
			}
			if !sameViewerThread(items[1].ThreadID, gid) || !items[1].Self {
				t.Fatal("lost owner or group on self-sent media")
			}
		}
	}
}

func TestLibraryMediaThreadMissingAndForeign(t *testing.T) {
	local, _ := libraryPhotoPair(t)
	const unscoped = `{"id":"203","owner_id":"77","client_msg_id":"91","global_msg_id":9007199254740993021,"type":"media","src_url":"https://photo.zadn.vn/fresh"}`
	const foreign = `{"id":"203","owner_id":"77","client_msg_id":"91","global_msg_id":9007199254740993021,"type":"media","group_id":"89","src_url":"https://photo.zadn.vn/foreign"}`
	for _, tc := range []struct {
		name, rows string
		want       int
	}{
		{"legacy", "[" + unscoped + "]", 1},
		{"wrong-group", "[" + foreign + "]", 0},
		{"mixed-trailing", "[" + unscoped + "," + foreign + "]", 0},
		{"mixed-leading", "[" + foreign + "," + unscoped + "]", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := mockScopedMedia(t, tc.rows, false)
			for _, items := range scopedMediaPages(t, c, "g88", false) {
				if len(items) != tc.want {
					t.Fatalf("got %d rows, want %d", len(items), tc.want)
				}
				merged := mergeLibraryItems([]inbox.Message{local}, items)
				if len(merged) != 1 {
					t.Fatal("incorrect merged count")
				}
				if tc.want == 0 {
					if merged[0] != local {
						t.Fatal("unverified row modified the open attachment")
					}
				} else if !sameViewerThread(items[0].ThreadID, "g88") || merged[0].Card().URL == local.Card().URL {
					t.Fatal("legacy response must bind to the requested group and refresh the photo")
				}
			}
		})
	}
}

func TestLibraryMediaThreadCloudUsesSendToMe(t *testing.T) {
	const data = `[{"id":"110","user_id":"439","owner_id":"777","client_msg_id":"334","group_id":"0","global_msg_id":"991","type":"media"},{"id":"111","owner_id":"12","global_msg_id":"992","type":"media"}]`
	c := mockScopedMedia(t, data, true)
	for _, target := range []model.ID{"u999000", "u777", "u0"} {
		for _, items := range scopedMediaPages(t, c, target, true) {
			if len(items) != 2 || items[0].ThreadID != "u999000" || items[1].ThreadID != "u999000" || !items[0].Self || items[1].Self || items[1].UID != "12" {
				t.Fatal("Cloud rows must use sendToMeId, independent of owner and other row identifiers")
			}
		}
	}
}

func TestLibraryMediaThreadParsedGroupForViewer(t *testing.T) {
	local, _ := libraryPhotoPair(t)
	raw := json.RawMessage(`[{"id":"203","owner_id":"77","client_msg_id":"91","global_msg_id":9007199254740993021,"type":"media","group_id":"89","src_url":"https://photo.zadn.vn/foreign"}]`)
	items, _, _, ok := parseServerMediaItems(raw, "111", libraryTabMedia)
	if !ok || len(items) != 1 || !sameViewerThread(items[0].ThreadID, "g89") {
		t.Fatal("decoded row lost the reported group")
	}
	if sameViewerPhotoRecord(local, items[0]) {
		t.Fatal("viewer accepted a URL from a different group")
	}
	if merged := mergeLibraryItems([]inbox.Message{local}, items); len(merged) != 1 || merged[0] != local {
		t.Fatal("different group replaced local media")
	}
}
