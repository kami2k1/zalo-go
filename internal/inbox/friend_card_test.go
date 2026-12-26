package inbox

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestFriendCardIsPrivateAndRevocable(t *testing.T) {
	for _, mode := range []string{"remove", "block", "peer-block", "oa", "peer-oa", "close"} {
		t.Run(mode, func(t *testing.T) {
			s := NewPrivate()
			defer s.Close()
			s.DescribeFriend("82", "Local alias", "")
			s.SetFriendCard("82", "Public name", "+84900000000")
			rows, _, _ := s.Snapshot(nil, nil)
			data, err := json.Marshal(rows)
			if err != nil || len(rows) != 1 || rows[0].Name != "Local alias" || bytes.Contains(data, []byte("Public name")) || bytes.Contains(data, []byte("900000000")) {
				t.Fatal("directory details entered the persisted sidebar")
			}
			if name, phone := s.FriendCard("82"); name != "Public name" || phone != "+84900000000" {
				t.Fatal("alias replaced shareable fields")
			}
			s.SetFriendCard("82", "Public name", "")
			if _, phone := s.FriendCard("82"); phone != "" {
				t.Fatal("hidden number retained")
			}
			s.SetFriendCard("82", "Public name", "+84900000000")
			switch mode {
			case "remove":
				s.RemoveFriend("82")
				s.DescribeFriend("82", "Alias", "")
			case "block":
				s.SetBlocked("u82", true)
				s.SetBlocked("u82", false)
			case "peer-block":
				s.SetPeerFlags("u82", false, false, true, false, false)
			case "oa":
				s.SetOAFlags("u82", true, true)
			case "peer-oa":
				s.SetPeerFlags("u82", true, false, false, false, false)
			case "close":
				_ = s.Close()
			}
			s.SetPeerFlags("u82", false, false, false, false, false)
			if name, phone := s.FriendCard("82"); name != "" || phone != "" {
				t.Error("revoked details reappeared")
			}
		})
	}
}
