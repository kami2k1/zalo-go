package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestTransferredHistoryAppearsInSidebarWithoutRestart(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.close() })
	// The transfer has committed its data already. Exercise only the final
	// archive-to-sidebar/UI step, independently of the transport or codec.
	const tid model.ID = "u88"
	if err := a.flush([]record{{id: tid, msg: inbox.Message{
		ID: "10001", UID: "88", Sender: "Bạn 88", Plain: true,
		At: 1700004000000, Text: "Đồng bộ chạy ngầm",
	}}}); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	t.Cleanup(func() { s.Close() })
	installGroups(s, 0)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	t.Cleanup(func() { cancel(); wg.Wait() })
	n := &network{ctx: ctx, archive: a, wg: &wg, bgSyncActions: make(chan func(), 16), hidden: knownHiddenState()}
	online = n
	apply := func() {
		t.Helper()
		n.refreshTransferredHistory()
		select {
		case fn := <-n.bgSyncActions:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("missing sidebar completion callback")
		}
	}
	apply()
	if len(groups.rows) != 1 || groups.rows[0].ID != tid || groups.rows[0].Preview != "Đồng bộ chạy ngầm" || groups.rows[0].Name != "Bạn 88" {
		t.Fatalf("imported DM not available without restart: rows=%+v", groups.rows)
	}
	if groups.rows[0].Unread != 0 {
		t.Fatal("historical import generated an unread notification")
	}
	apply()
	if len(groups.rows) != 1 || groups.rows[0].Received != 1 {
		t.Fatalf("repeated completion duplicated sidebar history: rows=%+v", groups.rows)
	}
}

func TestTransferCompletionWaitsForBusyUIQueue(t *testing.T) {
	testSocialState(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := &network{ctx: ctx, bgSyncActions: make(chan func(), 1)}
	online = n
	n.bgSyncActions <- func() {}
	queued := make(chan bool, 1)
	called := false
	go func() { queued <- n.postTransferCompletion(func() { called = true }) }()
	select {
	case <-queued:
		t.Fatal("completion was dropped while progress update occupied the UI queue")
	case <-time.After(30 * time.Millisecond):
	}
	(<-n.bgSyncActions)()
	select {
	case ok := <-queued:
		if !ok {
			t.Fatal("completion was not queued after capacity became available")
		}
	case <-time.After(time.Second):
		t.Fatal("completion worker remained blocked after UI queue drained")
	}
	(<-n.bgSyncActions)()
	if !called {
		t.Fatal("queued completion did not run")
	}
}

func TestTransferCompletionIgnoresReplacedAccount(t *testing.T) {
	testSocialState(t)
	n := &network{ctx: t.Context(), bgSyncActions: make(chan func(), 1)}
	online = n
	called := false
	if !n.postTransferCompletion(func() { called = true }) {
		t.Fatal("completion not queued")
	}
	online = &network{}
	(<-n.bgSyncActions)()
	if called {
		t.Fatal("completion from previous account changed the new account's UI")
	}
}

func TestTransferCompletionCancelsWhileQueueIsFull(t *testing.T) {
	testSocialState(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := &network{ctx: ctx, bgSyncActions: make(chan func(), 1)}
	online = n
	n.bgSyncActions <- func() {}
	queued := make(chan bool, 1)
	go func() { queued <- n.postTransferCompletion(func() { t.Error("cancelled completion ran") }) }()
	cancel()
	select {
	case ok := <-queued:
		if ok {
			t.Fatal("cancelled completion was queued")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled session stranded completion worker")
	}
}
