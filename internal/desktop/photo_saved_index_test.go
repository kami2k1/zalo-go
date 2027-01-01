package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const savedPhotoIndexURL = "https://photo.zadn.vn/p/item.jpg?time=1234567891&signed=fixture-only"

func savedPhotoIndexMessage() inbox.Message {
	return inbox.Message{
		ID: "7912", ThreadID: "u107", At: 1700000000000,
		Extra: inbox.Extra{Version: 1, Type: model.MsgTypePhoto, URL: savedPhotoIndexURL}.Encode(),
	}
}

func openSavedPhotoFixture(t *testing.T, root string, owner model.ID) (*archive, context.Context) {
	t.Helper()
	a, err := openArchive(root, owner)
	if err != nil {
		t.Fatal(err)
	}
	ctx := withSavedPhotoSession(t.Context())
	sessionPhotos(ctx).attach(a, nil)
	return a, withSavedPhotoMessage(ctx, "u107", savedPhotoIndexMessage())
}

func savePhotoIndexFixture(t *testing.T, a *archive, ctx context.Context, path string) {
	t.Helper()
	if err := a.writeSetting(hiddenKey, hiddenSnapshot{Threads: map[model.ID]bool{}}); err != nil {
		t.Fatal(err)
	}
	a.Put("u107", savedPhotoIndexMessage())
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	sessionPhotos(ctx).rememberFor(ctx, savedPhotoIndexURL, path)
}

func TestSavedPhotoIndexReopen(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "chosen.jpg")
	want := []byte("private bytes of an explicitly saved photo")
	writeSavedPhotoFixture(t, path, want)
	a, ctx := openSavedPhotoFixture(t, root, "101")
	savePhotoIndexFixture(t, a, ctx, path)
	sessionPhotos(ctx).shutdown(false)
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a, ctx = openSavedPhotoFixture(t, root, "101")
	defer a.close()
	if got := sessionPhotos(ctx).load(ctx, savedPhotoIndexURL); !bytes.Equal(got, want) {
		t.Fatal("saved photo lost across account restart")
	}
	var idx savedPhotoIndex
	if err := a.readSetting(savedPhotoSetting, &idx); err != nil || len(idx.Files) != 1 {
		t.Fatal("missing saved photo index", err)
	}
	raw, err := json.Marshal(idx)
	if err != nil || bytes.Contains(raw, []byte("fixture-only")) || bytes.Contains(raw, []byte("zadn.vn")) || bytes.Contains(raw, want) {
		t.Fatal("index contained a signed URL or image contents")
	}
	var blob []byte
	if err := a.reader().QueryRow("SELECT v FROM preferences WHERE k=?", savedPhotoSetting).Scan(&blob); err != nil ||
		bytes.Contains(blob, []byte("chosen.jpg")) || bytes.Contains(blob, []byte("fixture-only")) {
		t.Fatal("index was not sealed in archive settings")
	}
}

func TestSavedPhotoIndexScopes(t *testing.T) {
	root := t.TempDir()
	a, ctx := openSavedPhotoFixture(t, root, "101")
	defer a.close()
	path := filepath.Join(t.TempDir(), "saved.jpg")
	writeSavedPhotoFixture(t, path, []byte("image"))
	savePhotoIndexFixture(t, a, ctx, path)
	c := sessionPhotos(ctx)
	// A bare group ID and a DM with the same numeric portion are separate.
	m := savedPhotoIndexMessage()
	group := m
	group.ThreadID = "107"
	a.Put("107", group)
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	groupCtx := withSavedPhotoMessage(ctx, "107", group)
	if c.load(groupCtx, savedPhotoIndexURL) != nil ||
		c.load(withSavedPhotoMessage(ctx, "g107", m), savedPhotoIndexURL) != nil ||
		c.load(ctx, savedPhotoIndexURL+"&other=1") != nil {
		t.Fatal("crossed a thread or source boundary")
	}
	c.rememberFor(groupCtx, savedPhotoIndexURL, path)
	if got := c.load(withSavedPhotoMessage(ctx, "g107", group), savedPhotoIndexURL); string(got) != "image" {
		t.Fatal("prefixed and bare group IDs did not resolve to the same group")
	}
	for _, mutate := range []func(*inbox.Message){
		func(m *inbox.Message) { m.At++ },
		func(m *inbox.Message) { m.ID = "0008" },
		func(m *inbox.Message) { m.Recalled = true },
		func(m *inbox.Message) { m.DeletedForMe = true },
		func(m *inbox.Message) { m.Expires = m.At + 1 },
		func(m *inbox.Message) { m.Expired = true },
		func(m *inbox.Message) { m.Transient = true },
	} {
		bad := m
		mutate(&bad)
		if c.load(withSavedPhotoMessage(ctx, "u107", bad), savedPhotoIndexURL) != nil {
			t.Fatal("used an invalid message scope")
		}
	}
	c.rememberFor(ctx, savedPhotoIndexURL+"&other=1", path)
	if len(c.entries) != 2 {
		t.Fatal("indexed a source absent from the archived message")
	}
	for _, scope := range []struct {
		root  string
		owner model.ID
	}{{root, "102"}, {t.TempDir(), "101"}} {
		other, otherCtx := openSavedPhotoFixture(t, scope.root, scope.owner)
		if sessionPhotos(otherCtx).load(otherCtx, savedPhotoIndexURL) != nil || c.load(otherCtx, savedPhotoIndexURL) != nil {
			t.Fatal("an unrelated login reused a saved file")
		}
		if err := other.close(); err != nil {
			t.Fatal(err)
		}
	}
	private := withSavedPhotoSession(ctx)
	if sessionPhotos(private).load(private, savedPhotoIndexURL) != nil || c.load(private, savedPhotoIndexURL) != nil {
		t.Fatal("a private login inherited remembered data")
	}
	if c.load(ctx, savedPhotoIndexURL) == nil {
		t.Fatal("a mismatched request removed a valid entry")
	}
}

func TestSavedPhotoIndexRejectsRestoredFileChanges(t *testing.T) {
	for _, tc := range []string{"removed", "replaced", "overwritten"} {
		t.Run(tc, func(t *testing.T) {
			root, dir := t.TempDir(), t.TempDir()
			path := filepath.Join(dir, "saved.jpg")
			writeSavedPhotoFixture(t, path, []byte("abc"))
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			a, ctx := openSavedPhotoFixture(t, root, "101")
			savePhotoIndexFixture(t, a, ctx, path)
			sessionPhotos(ctx).shutdown(false)
			if err := a.close(); err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "removed":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.Rename(path, filepath.Join(dir, "old.jpg")); err != nil {
					t.Fatal(err)
				}
				writeSavedPhotoFixture(t, path, []byte("abc"))
			case "overwritten":
				writeSavedPhotoFixture(t, path, []byte("xyz"))
			}
			if tc != "removed" {
				if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			}
			a, ctx = openSavedPhotoFixture(t, root, "101")
			defer a.close()
			c := sessionPhotos(ctx)
			if len(c.entries) != 1 {
				t.Fatal("index did not restore lazily")
			}
			if c.load(ctx, savedPhotoIndexURL) != nil || len(c.entries) != 0 {
				t.Fatal("changed file reused")
			}
			var idx savedPhotoIndex
			if err := a.readSettingQueued(savedPhotoSetting, &idx); err != nil || len(idx.Files) != 0 {
				t.Fatal("obsolete entry survives the next restart")
			}
		})
	}
}

func TestSavedPhotoIndexVisibility(t *testing.T) {
	for _, tc := range []string{"hidden", "recalled", "deleted", "cleared", "left", "in-memory recall"} {
		t.Run(tc, func(t *testing.T) {
			a, ctx := openSavedPhotoFixture(t, t.TempDir(), "101")
			defer a.close()
			path := filepath.Join(t.TempDir(), "img.jpg")
			writeSavedPhotoFixture(t, path, []byte("img"))
			savePhotoIndexFixture(t, a, ctx, path)
			c := sessionPhotos(ctx)
			m := savedPhotoIndexMessage()
			if len(c.entries) != 1 {
				t.Fatal("fixture not indexed")
			}
			switch tc {
			case "hidden":
				if err := a.writeSetting(hiddenKey, hiddenSnapshot{Threads: map[model.ID]bool{"u107": true}}); err != nil {
					t.Fatal(err)
				}
			case "recalled":
				a.Forget("u107", m.ID)
			case "deleted":
				a.Put("u107", inbox.Message{ID: m.ID, At: m.At, Recalled: true, DeletedForMe: true})
			case "cleared":
				if err := a.ClearHistoryThrough("u107", inbox.DeletionBoundary{At: m.At, ID: m.ID}); err != nil {
					t.Fatal(err)
				}
			case "left":
				a.SaveMembership("u107", true)
			case "in-memory recall":
				c.store = inbox.NewPrivate()
				defer c.store.Close()
				c.store.Recall("u107", model.ID(m.ID))
			}
			if err := a.Flush(); err != nil {
				t.Fatal(err)
			}
			if c.load(ctx, savedPhotoIndexURL) != nil || len(c.entries) != 0 {
				t.Fatal("blocked message reused a saved photo")
			}
		})
	}
}

func TestSavedPhotoIndexUnknownVisibilityAndForget(t *testing.T) {
	root := t.TempDir()
	a, ctx := openSavedPhotoFixture(t, root, "101")
	path := filepath.Join(t.TempDir(), "img.jpg")
	writeSavedPhotoFixture(t, path, []byte("img"))
	savePhotoIndexFixture(t, a, ctx, path)
	c := sessionPhotos(ctx)
	if err := a.writeSetting(hiddenKey, nil); err != nil {
		t.Fatal(err)
	}
	if c.load(ctx, savedPhotoIndexURL) != nil || len(c.entries) != 1 {
		t.Fatal("unknown visibility must defer reads without losing the save")
	}
	if err := a.writeSetting(hiddenKey, hiddenSnapshot{Threads: map[model.ID]bool{}}); err != nil {
		t.Fatal(err)
	}
	if string(c.load(ctx, savedPhotoIndexURL)) != "img" {
		t.Fatal("entry not available after hidden-chat status returned")
	}
	c.shutdown(true)
	c.rememberFor(ctx, savedPhotoIndexURL, path)
	if len(c.entries) != 0 || c.load(ctx, savedPhotoIndexURL) != nil {
		t.Fatal("late worker reused a forgotten session")
	}
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a, ctx = openSavedPhotoFixture(t, root, "101")
	defer a.close()
	if len(sessionPhotos(ctx).entries) != 0 {
		t.Fatal("forgotten index survived login")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "img" {
		t.Fatal("forgetting a session touched the user's file")
	}
}

func TestSavedPhotoIndexLimitAndConcurrentShutdown(t *testing.T) {
	root := t.TempDir()
	a, ctx := openSavedPhotoFixture(t, root, "101")
	path := filepath.Join(t.TempDir(), "img.jpg")
	writeSavedPhotoFixture(t, path, []byte("img"))
	savePhotoIndexFixture(t, a, ctx, path)
	c := sessionPhotos(ctx)
	contexts := make([]context.Context, 128)
	for i := range contexts {
		m := savedPhotoIndexMessage()
		m.ID = fmt.Sprint(8200 + i)
		contexts[i] = withSavedPhotoMessage(ctx, "u107", m)
		a.Put("u107", m)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, req := range contexts {
		c.rememberFor(req, savedPhotoIndexURL, path)
	}
	if len(c.entries) != 128 || c.load(ctx, savedPhotoIndexURL) != nil {
		t.Fatal("oldest entry was not evicted")
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			req := contexts[i]
			c.rememberFor(req, savedPhotoIndexURL, path)
			_ = c.load(req, savedPhotoIndexURL)
		})
	}
	c.shutdown(false)
	wg.Wait()
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a, ctx = openSavedPhotoFixture(t, root, "101")
	defer a.close()
	c = sessionPhotos(ctx)
	if len(c.entries) != 128 || c.load(ctx, savedPhotoIndexURL) != nil {
		t.Fatal("FIFO did not survive shutdown")
	}
	m := savedPhotoIndexMessage()
	m.ID = "8327"
	if got := c.load(withSavedPhotoMessage(ctx, "u107", m), savedPhotoIndexURL); string(got) != "img" {
		t.Fatal("latest reference was lost")
	}
}
