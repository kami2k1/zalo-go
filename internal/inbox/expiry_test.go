package inbox

import (
	"math"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

type savedMessages []Message

func (m *savedMessages) Put(_ model.ID, v Message) { *m = append(*m, v) }
func (m *savedMessages) Forget(model.ID, string)   {}

func TestEchoConfirmedExactlyOnce(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	var saved savedMessages
	s.SetSink(&saved)
	now := time.Now().UnixMilli()
	msg := message("u44", "98", "optimistic", now)
	msg.IsSelf = true
	s.Echo(msg)
	s.Echo(msg)
	if len(saved) != 0 {
		t.Fatal("persisted provisional message")
	}
	msg.Content = "confirmed"
	msg.TimestampMS--
	s.Backfill(msg)
	s.Add(msg)
	s.Echo(msg)
	page, _, e := s.Page(0, -1, 32)
	if e != nil || len(page) != 1 || page[0].Text != "confirmed" || page[0].Transient || len(saved) != 1 || saved[0].Text != "confirmed" {
		t.Fatal("echo replacement", page, saved, e)
	}
	msg.MsgID = "99"
	s.Echo(msg)
	msg.IsE2EE = true
	s.Add(msg)
	page, _, e = s.Page(0, -1, 32)
	if e != nil || len(saved) != 1 || len(page) != 2 || !page[0].Transient {
		t.Fatal("encrypted persistence", e)
	}
}
func TestExpiryDuringReadingAndAfterBackfill(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	var saved savedMessages
	s.SetSink(&saved)
	now := time.Now().UnixMilli()
	v := message("44", "54", "expiry test", now)
	v.IsSelf = true
	s.Echo(v)
	v.TTL = 60000
	v.Quote = &model.QuoteData{Msg: "sensitive"}
	s.Add(v)
	p, _, e := s.Page(0, -1, 10)
	if e != nil || len(p) != 1 || p[0].Expires != now+60000 || !p[0].Transient || p[0].Recalled || len(saved) != 0 {
		t.Fatal("ttl storage", p, e)
	}
	if s.ExpirePreviews(now+59999) || !s.ExpirePreviews(now+60000) || !p[0].Expire(now+60000) || p[0].Quote != "" || p[0].Text != expiredPreview {
		t.Fatal("expiration")
	}
	r, _, _ := s.Snapshot(nil, nil)
	if r[0].Preview != expiredPreview {
		t.Fatal(r[0].Preview)
	}
	v.GroupID = "45"
	v.IsSelf = false
	v.TimestampMS = 1
	v.TTL = 5
	s.Add(v)
	p, _, e = s.Page(1, -1, 10)
	if len(p) != 1 || p[0].Text != expiredPreview || p[0].Quote != "" || s.Stats().Unread != 0 || len(saved) != 0 {
		t.Fatal("already expired", e)
	}
	if Expiry(now, math.MaxInt64) != 1 || Expiry(0, 3) != 1 || Expiry(0, 0) != 0 {
		t.Fatal("bad expiration arithmetic")
	}
}
