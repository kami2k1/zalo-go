package inbox

import "github.com/kami2k1/zalo-api/model"

// ApplyDocumentDelete consumes a signed-in device's own SendToMe command.
// The archive retains its original rows. Only the display and preview change.
func (s *Store) ApplyDocumentDelete(id model.ID, m model.Message) {
	if m.MsgType != model.MsgTypeDelete || m.IsGroup || m.IsE2EE {
		return
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	src := s.documentSource
	ok := src != nil && s.isSendToMeLocked(id) && (m.UIDFrom == "0" || m.UIDFrom == s.selfID)
	s.mu.Unlock()
	if !ok || !src.RecordDocumentDeletes(id, []model.Message{m}) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.lookup[id]
	if !ok {
		return
	}
	g := &s.groups[i]
	if src.DocumentHidden(id, g.LastID, g.LastClientID, g.LastSenderID.String(), g.LastSelf) {
		s.previousPreview(i)
	}
	g.RecallVersion++
	s.change()
}
