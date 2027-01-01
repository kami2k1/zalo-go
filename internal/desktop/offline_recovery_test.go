package desktop

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestOfflineReloadCloseDuringPreviewRecoversGap(t *testing.T) {
	testSocialState(t)
	root := t.TempDir()
	const preview = `{"error_code":0,"data":{"groupMsgs":[{"idTo":"51","msgId":"503","uidFrom":"9","ts":4000,"content":"latest"}]}}`
	var historyCalls int
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return syncP2JSONResp(r, 200, preview), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		case "/api/cm/getrecentv2":
			historyCalls++
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[
                {"idTo":"51","msgId":"503","uidFrom":"9","ts":4000,"content":"latest"},
                {"idTo":"51","msgId":"502","uidFrom":"9","ts":3000,"content":"middle"},
                {"idTo":"51","msgId":"501","uidFrom":"9","ts":2000,"content":"first"}
            ],"hasMore":false}}`), nil
		}
		return nil, fmt.Errorf("unexpected request %s", r.URL.Path)
	})
	for pass := range 2 {
		func() {
			a, err := openArchive(root, "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(a)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			n := &network{ctx: ctx, c: c, archive: a, isE2EEThread: func(model.ID) bool { return false }}
			defer n.close()
			if pass == 0 {
				a.Put("51", inbox.Message{ID: "500", At: 1000, UID: "9", Text: "prior"})
				if err := a.Flush(); err != nil {
					t.Fatal(err)
				}
				// The first preview has been accepted. Close before history can start.
				s.SetWake(cancel)
			} else if err := a.restoreDirectory(ctx, s); err != nil {
				t.Fatal(err)
			}
			ok := n.reloadMessages(s, a, nil)
			if err := a.Flush(); err != nil {
				t.Fatal(err)
			}
			if pass == 0 {
				if ctx.Err() == nil || historyCalls != 0 {
					t.Fatal("expected shutdown before the first history request")
				}
				if ok {
					t.Errorf("interrupted recovery reported as complete: %+v", n.reloadProgress.Load())
				}
				var saved offlineWork
				if err := a.readSetting(offlineWorkKey, &saved); err != nil || saved.Groups["51"].After != "500" {
					t.Errorf("lost pre-preview boundary: work=%+v err=%v", saved, err)
				}
				return
			}
			rows, err := a.page(ctx, "51", inbox.Message{})
			if !ok || historyCalls != 1 || err != nil || len(rows) != 4 || s.Stats().Unread != 3 {
				t.Fatalf("after reopening: ok=%v history=%d messages=%d unread=%d err=%v progress=%+v", ok, historyCalls, len(rows), s.Stats().Unread, err, n.reloadProgress.Load())
			}
		}()
	}
}

// Simulate losing the process between HTTP requests by restoring a copy of
// the encrypted checkpoint rows, before the ordinary end-of-pass cleanup.
func TestOfflineReloadLargeQueueDurableProgress(t *testing.T) {
	testSocialState(t)
	root := t.TempDir()
	const count, completed = 300, 9
	prior := offlineWork{Groups: make(map[model.ID]offlineGroupGap, count)}
	for i := range count {
		prior.Groups[model.ID(fmt.Sprint(1000+i))] = offlineGroupGap{After: "500"}
	}
	seen := make(map[string]int)
	for pass := range 2 {
		func() {
			a, err := openArchive(root, "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			var initial int
			if pass == 0 {
				if err := a.writeSetting(offlineWorkKey, prior); err != nil {
					t.Fatal(err)
				}
				if err := a.db.QueryRow("SELECT length(v) FROM preferences WHERE k=?", offlineWorkKey).Scan(&initial); err != nil {
					t.Fatal(err)
				}
				if _, err := a.db.Exec(`CREATE TEMP TABLE checkpoint_sizes(bytes INTEGER);
                    CREATE TEMP TRIGGER measure_checkpoint AFTER INSERT ON preferences
                    WHEN NEW.k GLOB 'offline-group-recovery/*'
                    BEGIN INSERT INTO checkpoint_sizes VALUES(length(NEW.v)); END;`); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/preloadconvers/get-last-msgs":
					return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
				case "/api/cm/getrecentv2":
					if pass == 0 && calls == completed {
						if _, err := a.db.Exec(`CREATE TEMP TABLE saved_recovery AS SELECT k,v FROM preferences WHERE k GLOB 'offline-group-recovery/*'`); err != nil {
							t.Fatal(err)
						}
					}
					params := decryptSyncP2QueryParams(t, r)
					id := fmt.Sprint(params["groupId"])
					if params["grid"] != nil {
						id = fmt.Sprint(params["grid"])
					}
					if pass == 0 && calls < completed || pass == 1 {
						seen[id]++
					}
					calls++
					return syncP2JSONResp(r, 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"%s","groupMsgs":[],"hasMore":false}}`, id)), nil
				}
				return nil, fmt.Errorf("unexpected request %s", r.URL.Path)
			})
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(a)
			n := &network{ctx: t.Context(), c: c, archive: a, isE2EEThread: func(model.ID) bool { return false }}
			defer n.close()
			if !n.reloadMessages(s, a, nil) || calls != count-pass*completed {
				t.Fatalf("pass %d history=%d progress=%+v", pass, calls, n.reloadProgress.Load())
			}
			if pass == 0 {
				var total int
				if err := a.db.QueryRow("SELECT sum(bytes) FROM checkpoint_sizes").Scan(&total); err != nil {
					t.Fatal(err)
				}
				// Include the full initial snapshot, every durable progress update
				// and final cleanup. Rewriting the whole queue costs ~150 copies.
				if total > initial*250 {
					t.Errorf("wrote %d bytes of checkpoints for a %d-byte queue", total, initial)
				}
				if _, err := a.db.Exec(`DELETE FROM preferences WHERE k GLOB 'offline-group-recovery/*';
                    INSERT INTO preferences(k,v) SELECT k,v FROM saved_recovery;`); err != nil {
					t.Fatal(err)
				}
			}
		}()
	}
	for id := range prior.Groups {
		if seen[id.String()] != 1 {
			t.Fatalf("group %s fetched %d times across interruption", id, seen[id.String()])
		}
	}
}
