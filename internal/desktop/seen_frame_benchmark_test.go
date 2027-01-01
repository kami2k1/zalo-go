package desktop

import (
	"strconv"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

// Model a rendered frame while the user has many other unread conversations.
// No sockets, archive I/O or display driver are needed for this benchmark.
func BenchmarkReceiptFrame(b *testing.B) {
	oldGroups, oldSelection, wasDown := groups, selected, connectionDown.Swap(false)
	b.Cleanup(func() { groups, selected = oldGroups, oldSelection; connectionDown.Store(wasDown) })
	groups = &groupView{personal: &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true}}}
	selected = -1
	c := newSyncP2Client(b, "100", "999", nil)
	for _, size := range []int{50, 4096} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			n := &network{ctx: b.Context(), c: c, hidden: knownHiddenState()}
			n.sharing.enabled.Store(true)
			n.sharing.incoming = make(chan incomingReceipt, 1)
			base := time.Now()
			n.sharing.next = base.Add(300 * time.Millisecond)
			for i := 0; i < size; i++ {
				mid := strconv.Itoa(i + 2000)
				thread := model.ID(strconv.Itoa(8000 + i%128))
				n.sharing.stageSeen(incomingReceipt{thread: thread, msg: receiptMessage{Client: "c" + mid, Global: model.ID(mid)}})
			}
			for b.Loop() {
				n.drainActivitySafely(base)
				_ = n.hasDrainableActivity()
				_ = n.seenRetryDeadline(base)
			}
		})
	}
}
