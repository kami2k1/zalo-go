package inbox

import "github.com/kami2k1/zalo-api/model"

// RestorePreview seeds only the sidebar. Cached messages must not trigger
// alerts, read receipts or a second write to the history sink.
func (s *Store) RestorePreview(id model.ID, name string, left bool, m Message) {
	if id.IsEmpty() || m.ID == "" || m.Recalled || m.Transient || m.Expires != 0 || m.At <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, known := s.lookup[id]
	i := s.register(id)
	if i < 0 {
		return
	}
	g := &s.groups[i]
	if s.messageDeleted(i, m) {
		return
	}
	g.rememberDurable(m)
	// Network previews can arrive before the local directory. Timestamp
	// precedence protects message state, but must not discard a missing name.
	metadataChanged := false
	if g.Name == "" {
		if name == "" && g.Direct && !m.Self {
			name = m.Sender
		}
		g.Name = short(name)
		metadataChanged = g.Name != ""
	}
	if !known && !g.Direct {
		metadataChanged = metadataChanged || g.Left != left
		g.Left = left
	}
	if g.At >= m.At {
		if metadataChanged {
			s.change()
		}
		return
	}
	if s.recalledMessage(i, m) {
		if metadataChanged {
			s.change()
		}
		return
	}
	preview := SanitizeRestoredPreview(m)
	g.Removed = false
	g.At, g.LastID, g.Preview = m.At, m.ID, short(preview)
	applyRestoredMessageMeta(g, m)
	if g.Direct && g.LastMsgType == string(MsgTypeOA) {
		g.IsOA = true
		g.cardName, g.cardPhone = "", ""
	}
	g.Received++
	g.previewEnd = 0
	s.outOfOrder = true
	s.change()
}
