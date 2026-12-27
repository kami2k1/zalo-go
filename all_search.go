package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"golang.org/x/text/unicode/norm"
	"zalo-go/internal/inbox"
)

// Store only a short excerpt for the currently visible results. The complete
// body is read again when opening a result, so a recall always wins.
type searchHit struct {
	thread       model.ID
	mid, excerpt string
	at, seq      int64
}

const (
	globalPage              = 50
	recentSearchKey         = "recent-search/v1"
	maxRecentSearchKeywords = 20
	maxRecentSearchEntries  = 20
	maxSearchQueryRunes     = 100
)

type recentSearchEntry struct {
	ID        model.ID        `json:"id"`
	Type      int             `json:"type"` // 0 = direct user, 1 = group
	Name      string          `json:"name"`
	Avatar    string          `json:"avatar,omitempty"`
	UpdatedAt int64           `json:"updatedAt,omitempty"`
	Raw       json.RawMessage `json:"-"`
}

type searchRecentSnapshot struct {
	ListRecent  []json.RawMessage          `json:"list_recent"`
	ListKeyword []string                   `json:"list_keyword"`
	Version     int64                      `json:"version"`
	Extra       map[string]json.RawMessage `json:"extra,omitempty"`
}

// recentSearchStore is the single unified owner of "recent-search/v1" shared
// across the inline #recent-search-list pane, global search, and Settings.
type recentSearchStore struct {
	mu       sync.Mutex
	loaded   bool
	err      error
	snapshot searchRecentSnapshot
}

func cloneRecentSnapshot(snap searchRecentSnapshot) searchRecentSnapshot {
	out := searchRecentSnapshot{
		Version:     snap.Version,
		ListRecent:  make([]json.RawMessage, len(snap.ListRecent)),
		ListKeyword: slices.Clone(snap.ListKeyword),
	}
	for i, item := range snap.ListRecent {
		out.ListRecent[i] = bytes.Clone(item)
	}
	if out.ListKeyword == nil {
		out.ListKeyword = []string{}
	}
	if len(snap.Extra) > 0 {
		out.Extra = make(map[string]json.RawMessage, len(snap.Extra))
		for k, v := range snap.Extra {
			out.Extra[k] = bytes.Clone(v)
		}
	}
	return out
}

func (s *recentSearchStore) reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.snapshot = searchRecentSnapshot{}
	s.loaded = false
	s.err = nil
	s.mu.Unlock()
}

func (s *recentSearchStore) setSnapshot(snap searchRecentSnapshot) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.loaded || snap.Version >= s.snapshot.Version {
		s.snapshot = cloneRecentSnapshot(snap)
		s.loaded = true
		s.err = nil
	}
	s.mu.Unlock()
}

func (s *recentSearchStore) currentVersion() int64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot.Version
}

func (s *recentSearchStore) loadCache(a *archive) error {
	if a == nil {
		return nil
	}
	var snap searchRecentSnapshot
	if err := a.readSetting(recentSearchKey, &snap); err != nil {
		return err
	}
	if snap.Version != 0 || len(snap.ListRecent) > 0 || len(snap.ListKeyword) > 0 {
		s.mu.Lock()
		if !s.loaded || snap.Version >= s.snapshot.Version {
			s.snapshot = cloneRecentSnapshot(snap)
			s.loaded = true
		}
		s.mu.Unlock()
	}
	return nil
}

func (s *recentSearchStore) refresh(ctx context.Context, c *zalo.Client, a *archive) error {
	if c == nil || c.Setting == nil {
		return errors.New("setting client unavailable")
	}
	raw, err := c.Setting.ListRecentSearch(ctx)
	if err != nil {
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		return err
	}
	next, err := decodeRecentSearch(raw)
	if err != nil {
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		return err
	}
	if a != nil {
		if err := a.writeSetting(recentSearchKey, next); err != nil {
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
			return err
		}
	}
	s.mu.Lock()
	s.snapshot = cloneRecentSnapshot(next)
	s.loaded = true
	s.err = nil
	s.mu.Unlock()
	return nil
}

func (s *recentSearchStore) saveKeywords(ctx context.Context, c *zalo.Client, a *archive, keywords []string) error {
	if c == nil || c.Setting == nil {
		return errors.New("setting client unavailable")
	}
	clean := make([]string, 0, min(len(keywords), maxRecentSearchKeywords))
	seen := make(map[string]bool, len(keywords))
	for _, kw := range keywords {
		kw = strings.TrimSpace(kw)
		folded := normalizeSearchQuery(kw)
		if folded == "" || utf8.RuneCountInString(kw) > maxSearchQueryRunes || seen[folded] {
			continue
		}
		seen[folded] = true
		clean = append(clean, kw)
		if len(clean) == maxRecentSearchKeywords {
			break
		}
	}
	s.mu.Lock()
	next := cloneRecentSnapshot(s.snapshot)
	s.mu.Unlock()
	next.ListKeyword = clean
	next.Version = max(1, next.Version+1)
	resp, err := c.Setting.UpdateRecentSearch(ctx, buildRecentSearchPayload(next))
	if err != nil {
		return err
	}
	if ack, decErr := decodeRecentSearch(resp); decErr == nil && ack.Version > next.Version {
		next.Version = ack.Version
	}
	if a != nil {
		if err := a.writeSetting(recentSearchKey, next); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.snapshot = cloneRecentSnapshot(next)
	s.loaded = true
	s.err = nil
	s.mu.Unlock()
	return nil
}

func (s *recentSearchStore) addKeyword(ctx context.Context, c *zalo.Client, a *archive, keyword string) error {
	keyword = strings.TrimSpace(keyword)
	if normalizeSearchQuery(keyword) == "" {
		return errors.New("empty search keyword")
	}
	s.mu.Lock()
	merged := prependRecentKeyword(s.snapshot.ListKeyword, keyword)
	s.mu.Unlock()
	return s.saveKeywords(ctx, c, a, merged)
}

func (s *recentSearchStore) removeKeyword(ctx context.Context, c *zalo.Client, a *archive, keyword string) error {
	folded := normalizeSearchQuery(keyword)
	s.mu.Lock()
	current := slices.Clone(s.snapshot.ListKeyword)
	s.mu.Unlock()
	filtered := make([]string, 0, len(current))
	for _, kw := range current {
		if kw != keyword && normalizeSearchQuery(kw) != folded {
			filtered = append(filtered, kw)
		}
	}
	return s.saveKeywords(ctx, c, a, filtered)
}

func (s *recentSearchStore) keywords() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.snapshot.ListKeyword)
}

func decodeRecentSearchEntry(raw json.RawMessage) (recentSearchEntry, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return recentSearchEntry{}, false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(trimmed, &obj) != nil || obj == nil {
		return recentSearchEntry{}, false
	}
	getStr := func(keys ...string) string {
		for _, k := range keys {
			v, ok := obj[k]
			if !ok || len(v) == 0 {
				continue
			}
			var s string
			if json.Unmarshal(v, &s) == nil && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
			var id model.ID
			if json.Unmarshal(v, &id) == nil && !id.IsEmpty() {
				return strings.TrimSpace(id.String())
			}
		}
		return ""
	}
	rawID := getStr("id", "uid", "userId", "groupId", "threadId", "convId")
	if rawID == "" {
		return recentSearchEntry{}, false
	}
	entryType := 0
	if v, ok := obj["type"]; ok {
		var n int
		if json.Unmarshal(v, &n) == nil {
			entryType = n
		}
	} else if v, ok := obj["isGroup"]; ok {
		var b bool
		if json.Unmarshal(v, &b) == nil && b {
			entryType = 1
		}
	} else if strings.HasPrefix(rawID, "g") {
		entryType = 1
	}
	var tid model.ID
	if entryType == 1 {
		tid = model.ID(model.ID(rawID).StripGroupPrefix())
	} else {
		tid = model.ID("u" + strings.TrimPrefix(rawID, "u"))
	}
	name := getStr("name", "displayName", "dName", "zaloName", "title")
	avatar := getStr("avatar", "avt", "fullAvt")
	var updatedAt int64
	for _, k := range []string{"updatedAt", "ts", "time"} {
		if v, ok := obj[k]; ok {
			if n, ok2 := desktopJSONInt64(v); ok2 {
				updatedAt = n
				break
			}
		}
	}
	return recentSearchEntry{
		ID:        tid,
		Type:      entryType,
		Name:      name,
		Avatar:    avatar,
		UpdatedAt: updatedAt,
		Raw:       bytes.Clone(trimmed),
	}, true
}

func encodeRecentSearchEntry(entry recentSearchEntry) json.RawMessage {
	rawID := entry.ID.String()
	if entry.Type == 0 {
		rawID = strings.TrimPrefix(rawID, "u")
	} else {
		rawID = entry.ID.StripGroupPrefix()
	}
	payload := map[string]any{
		"id":        rawID,
		"type":      entry.Type,
		"name":      entry.Name,
		"avatar":    entry.Avatar,
		"updatedAt": entry.UpdatedAt,
	}
	b, _ := json.Marshal(payload)
	return json.RawMessage(b)
}

func (s *recentSearchStore) recentEntries() []recentSearchEntry {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	rawList := slices.Clone(s.snapshot.ListRecent)
	s.mu.Unlock()
	out := make([]recentSearchEntry, 0, len(rawList))
	seen := make(map[model.ID]bool, len(rawList))
	for _, item := range rawList {
		e, ok := decodeRecentSearchEntry(item)
		if !ok || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		out = append(out, e)
		if len(out) >= maxRecentSearchEntries {
			break
		}
	}
	return out
}

func (s *recentSearchStore) recordLocalKeyword(keyword string) {
	kw := strings.TrimSpace(keyword)
	if normalizeSearchQuery(kw) == "" {
		return
	}
	s.mu.Lock()
	s.snapshot.ListKeyword = prependRecentKeyword(s.snapshot.ListKeyword, kw)
	s.snapshot.Version = max(1, s.snapshot.Version+1)
	s.loaded = true
	snap := cloneRecentSnapshot(s.snapshot)
	s.mu.Unlock()
	if online != nil && online.archive != nil {
		_ = online.archive.writeSetting(recentSearchKey, snap)
	}
	if online != nil && online.c != nil && online.c.Setting != nil && online.wg != nil {
		c, a := online.c, online.archive
		parent := online.ctx
		if parent == nil {
			parent = context.Background()
		}
		online.wg.Go(func() {
			ctx, cancel := context.WithTimeout(parent, 10*time.Second)
			defer cancel()
			_, _ = syncRecentSearchKeyword(ctx, c, a, kw)
		})
	}
}

func (s *recentSearchStore) removeLocalKeyword(keyword string) {
	folded := normalizeSearchQuery(keyword)
	s.mu.Lock()
	filtered := make([]string, 0, len(s.snapshot.ListKeyword))
	for _, kw := range s.snapshot.ListKeyword {
		if kw != keyword && normalizeSearchQuery(kw) != folded {
			filtered = append(filtered, kw)
		}
	}
	s.snapshot.ListKeyword = filtered
	s.snapshot.Version = max(1, s.snapshot.Version+1)
	s.loaded = true
	snap := cloneRecentSnapshot(s.snapshot)
	s.mu.Unlock()
	if online != nil && online.archive != nil {
		_ = online.archive.writeSetting(recentSearchKey, snap)
	}
	if online != nil && online.c != nil && online.c.Setting != nil && online.wg != nil {
		c, a := online.c, online.archive
		parent := online.ctx
		if parent == nil {
			parent = context.Background()
		}
		online.wg.Go(func() {
			ctx, cancel := context.WithTimeout(parent, 10*time.Second)
			defer cancel()
			_ = s.removeKeyword(ctx, c, a, keyword)
		})
	}
}

func (s *recentSearchStore) recordLocalRecent(entry recentSearchEntry) {
	if entry.ID.IsEmpty() {
		return
	}
	if entry.UpdatedAt == 0 {
		entry.UpdatedAt = time.Now().UnixMilli()
	}
	encoded := encodeRecentSearchEntry(entry)
	s.mu.Lock()
	nextList := make([]json.RawMessage, 0, min(len(s.snapshot.ListRecent)+1, maxRecentSearchEntries))
	nextList = append(nextList, encoded)
	for _, raw := range s.snapshot.ListRecent {
		if existing, ok := decodeRecentSearchEntry(raw); ok && existing.ID == entry.ID {
			continue
		}
		nextList = append(nextList, bytes.Clone(raw))
		if len(nextList) >= maxRecentSearchEntries {
			break
		}
	}
	s.snapshot.ListRecent = nextList
	s.snapshot.Version = max(1, s.snapshot.Version+1)
	s.loaded = true
	snap := cloneRecentSnapshot(s.snapshot)
	s.mu.Unlock()
	if online != nil && online.archive != nil {
		_ = online.archive.writeSetting(recentSearchKey, snap)
	}
	if online != nil && online.c != nil && online.c.Setting != nil && online.wg != nil {
		c, a := online.c, online.archive
		parent := online.ctx
		if parent == nil {
			parent = context.Background()
		}
		online.wg.Go(func() {
			ctx, cancel := context.WithTimeout(parent, 10*time.Second)
			defer cancel()
			_, _ = updateRecentSearchWith(ctx, c, a, func(cur *searchRecentSnapshot) bool {
				list := make([]json.RawMessage, 0, min(len(cur.ListRecent)+1, maxRecentSearchEntries))
				list = append(list, encoded)
				for _, raw := range cur.ListRecent {
					if existing, ok := decodeRecentSearchEntry(raw); ok && existing.ID == entry.ID {
						continue
					}
					list = append(list, bytes.Clone(raw))
					if len(list) >= maxRecentSearchEntries {
						break
					}
				}
				cur.ListRecent = list
				return true
			})
		})
	}
}

func (s *recentSearchStore) removeLocalRecent(id model.ID) {
	if id.IsEmpty() {
		return
	}
	s.mu.Lock()
	nextList := make([]json.RawMessage, 0, len(s.snapshot.ListRecent))
	for _, raw := range s.snapshot.ListRecent {
		if existing, ok := decodeRecentSearchEntry(raw); ok && existing.ID == id {
			continue
		}
		nextList = append(nextList, bytes.Clone(raw))
	}
	s.snapshot.ListRecent = nextList
	s.snapshot.Version = max(1, s.snapshot.Version+1)
	s.loaded = true
	snap := cloneRecentSnapshot(s.snapshot)
	s.mu.Unlock()
	if online != nil && online.archive != nil {
		_ = online.archive.writeSetting(recentSearchKey, snap)
	}
	if online != nil && online.c != nil && online.c.Setting != nil && online.wg != nil {
		c, a := online.c, online.archive
		parent := online.ctx
		if parent == nil {
			parent = context.Background()
		}
		online.wg.Go(func() {
			ctx, cancel := context.WithTimeout(parent, 10*time.Second)
			defer cancel()
			_, _ = updateRecentSearchWith(ctx, c, a, func(cur *searchRecentSnapshot) bool {
				list := make([]json.RawMessage, 0, len(cur.ListRecent))
				changed := false
				for _, raw := range cur.ListRecent {
					if existing, ok := decodeRecentSearchEntry(raw); ok && existing.ID == id {
						changed = true
						continue
					}
					list = append(list, bytes.Clone(raw))
				}
				cur.ListRecent = list
				return changed
			})
		})
	}
}

func decodeRecentSearch(raw json.RawMessage) (searchRecentSnapshot, error) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return searchRecentSnapshot{}, errors.New("empty recent search payload")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return searchRecentSnapshot{}, errors.New("invalid recent search payload")
	}
	snap := searchRecentSnapshot{
		ListRecent:  []json.RawMessage{},
		ListKeyword: []string{},
	}
	if v, ok := fields["list_recent"]; ok && len(v) > 0 && string(v) != "null" {
		var list []json.RawMessage
		if err := json.Unmarshal(v, &list); err != nil {
			return searchRecentSnapshot{}, err
		}
		if list != nil {
			snap.ListRecent = list
		}
	}
	if v, ok := fields["list_keyword"]; ok && len(v) > 0 && string(v) != "null" {
		var rawItems []json.RawMessage
		if err := json.Unmarshal(v, &rawItems); err != nil {
			return searchRecentSnapshot{}, err
		}
		seen := make(map[string]bool, len(rawItems))
		for _, item := range rawItems {
			var kw string
			if json.Unmarshal(item, &kw) != nil {
				var obj struct {
					Keyword string `json:"keyword"`
					Kw      string `json:"kw"`
					Text    string `json:"text"`
				}
				if json.Unmarshal(item, &obj) == nil {
					kw = firstSearchString(obj.Keyword, obj.Kw, obj.Text)
				}
			}
			kw = strings.TrimSpace(kw)
			folded := normalizeSearchQuery(kw)
			if folded == "" || seen[folded] {
				continue
			}
			seen[folded] = true
			snap.ListKeyword = append(snap.ListKeyword, kw)
			if len(snap.ListKeyword) >= maxRecentSearchKeywords {
				break
			}
		}
	}
	if v, ok := fields["version"]; ok && len(v) > 0 && string(v) != "null" {
		var num int64
		if json.Unmarshal(v, &num) == nil {
			snap.Version = num
		} else {
			var str string
			if json.Unmarshal(v, &str) == nil {
				if parsed, err := strconv.ParseInt(strings.TrimSpace(str), 10, 64); err == nil {
					snap.Version = parsed
				}
			}
		}
	}
	for k, v := range fields {
		if k == "list_recent" || k == "list_keyword" || k == "version" {
			continue
		}
		if snap.Extra == nil {
			snap.Extra = make(map[string]json.RawMessage)
		}
		snap.Extra[k] = append(json.RawMessage(nil), v...)
	}
	return snap, nil
}
func firstSearchString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
func buildRecentSearchPayload(snap searchRecentSnapshot) map[string]any {
	payload := make(map[string]any, len(snap.Extra)+3)
	for k, v := range snap.Extra {
		payload[k] = v
	}
	recent := snap.ListRecent
	if recent == nil {
		recent = []json.RawMessage{}
	}
	keywords := snap.ListKeyword
	if keywords == nil {
		keywords = []string{}
	}
	payload["list_recent"] = recent
	payload["list_keyword"] = keywords
	payload["version"] = snap.Version
	return payload
}
func prependRecentKeyword(list []string, keyword string) []string {
	kw := strings.TrimSpace(keyword)
	folded := normalizeSearchQuery(kw)
	if folded == "" {
		return list
	}
	out := make([]string, 0, min(len(list)+1, maxRecentSearchKeywords))
	out = append(out, kw)
	for _, existing := range list {
		existing = strings.TrimSpace(existing)
		ef := normalizeSearchQuery(existing)
		if ef == "" || ef == folded {
			continue
		}
		out = append(out, existing)
		if len(out) >= maxRecentSearchKeywords {
			break
		}
	}
	return out
}
func fetchRecentSearch(ctx context.Context, c *zalo.Client, a *archive) (searchRecentSnapshot, error) {
	if c == nil || c.Setting == nil {
		return searchRecentSnapshot{}, errors.New("setting service unavailable")
	}
	raw, err := c.Setting.ListRecentSearch(ctx)
	if err != nil {
		return searchRecentSnapshot{}, err
	}
	snap, err := decodeRecentSearch(raw)
	if err != nil {
		return searchRecentSnapshot{}, err
	}
	if a != nil {
		if err := a.writeSetting(recentSearchKey, snap); err != nil {
			return snap, err
		}
	}
	desktopOS.recentSearch.setSnapshot(snap)
	return snap, nil
}
func updateRecentSearchWith(ctx context.Context, c *zalo.Client, a *archive, mutate func(*searchRecentSnapshot) bool) (searchRecentSnapshot, error) {
	if c == nil || c.Setting == nil {
		return searchRecentSnapshot{}, errors.New("setting service unavailable")
	}
	raw, err := c.Setting.ListRecentSearch(ctx)
	if err != nil {
		return searchRecentSnapshot{}, err
	}
	snap, err := decodeRecentSearch(raw)
	if err != nil {
		return searchRecentSnapshot{}, err
	}
	next := cloneRecentSnapshot(snap)
	if !mutate(&next) {
		desktopOS.recentSearch.setSnapshot(snap)
		return snap, nil
	}
	baseVer := max(snap.Version, desktopOS.recentSearch.currentVersion())
	next.Version = max(1, baseVer+1)
	resp, err := c.Setting.UpdateRecentSearch(ctx, buildRecentSearchPayload(next))
	if err != nil {
		return searchRecentSnapshot{}, err
	}
	if ack, decErr := decodeRecentSearch(resp); decErr == nil && ack.Version > next.Version {
		next.Version = ack.Version
	}
	if a != nil {
		if err := a.writeSetting(recentSearchKey, next); err != nil {
			return next, err
		}
	}
	desktopOS.recentSearch.setSnapshot(next)
	return next, nil
}
func syncRecentSearchKeyword(ctx context.Context, c *zalo.Client, a *archive, keyword string) (searchRecentSnapshot, error) {
	kw := strings.TrimSpace(keyword)
	if normalizeSearchQuery(kw) == "" {
		return searchRecentSnapshot{}, errors.New("empty search keyword")
	}
	return updateRecentSearchWith(ctx, c, a, func(s *searchRecentSnapshot) bool {
		s.ListKeyword = prependRecentKeyword(s.ListKeyword, kw)
		return true
	})
}
func clearRecentSearchKeywords(ctx context.Context, c *zalo.Client, a *archive) (searchRecentSnapshot, error) {
	return updateRecentSearchWith(ctx, c, a, func(s *searchRecentSnapshot) bool {
		s.ListKeyword = []string{}
		return true
	})
}

func searchFold(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 'đ' || r == 'Đ' {
			return 'd'
		}
		if unicode.Is(unicode.Mn, r) && (r >= 0x300 && r <= 0x36f) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(s))
}
func normalizeSearchQuery(q string) string {
	return strings.TrimSpace(searchFold(q))
}
func excerpt(s string) string {
	for i, r := range s {
		if i >= 220 {
			s = s[:i] + "…"
			break
		}
		if r == '\n' && i > 80 {
			s = s[:i]
			break
		}
	}
	return strings.Join(strings.Fields(s), " ")
}
func (a *archive) globalSearch(ctx context.Context, threads []model.ID, q string, before int64) ([]searchHit, error) {
	needle := normalizeSearchQuery(q)
	if needle == "" {
		return nil, nil
	}
	tags := make(map[string]model.ID, len(threads))
	for _, id := range threads {
		if id != "" {
			tags[string(a.tag(id.String())[:12])] = id
		}
	}
	if len(tags) == 0 {
		return nil, nil
	}
	if before <= 0 {
		before = 1<<63 - 1
	}
	now := time.Now().UnixMilli()
	var hits []searchHit
	// Release the single SQLite connection between batches. Do not build a
	// plaintext FTS index of encrypted conversations.
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, err := a.db.QueryContext(ctx, "SELECT seq,thread,mid,body FROM history WHERE hidden=0 AND seq<? ORDER BY seq DESC LIMIT 64", before)
		if err != nil {
			return nil, err
		}
		n := 0
		for rows.Next() {
			var tag, mid, enc []byte
			if e := rows.Scan(&before, &tag, &mid, &enc); e != nil {
				rows.Close()
				return nil, e
			}
			n++
			id, ok := tags[string(tag)]
			if !ok {
				continue
			}
			raw, e := a.aead.Open(nil, nil, enc, append(tag[:len(tag):len(tag)], mid...))
			if e != nil {
				rows.Close()
				return nil, e
			}
			var m inbox.Message
			e = json.Unmarshal(raw, &m)
			clear(raw)
			if e != nil {
				rows.Close()
				return nil, e
			}
			if !m.Recalled && !m.Transient && m.ID != "" && (m.Expires == 0 || m.Expires > now) && strings.Contains(searchFold(m.Text), needle) {
				hits = append(hits, searchHit{id, m.ID, excerpt(m.Text), m.At, before})
				if len(hits) == globalPage {
					break
				}
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if n < 64 || len(hits) == globalPage {
			break
		}
	}
	return hits, nil
}
func (d *sampleDB) globalSearch(q string, before int64) ([]searchHit, error) {
	needle := normalizeSearchQuery(q)
	if needle == "" {
		return nil, nil
	}
	if before <= 0 {
		before = 1<<63 - 1
	}
	rows, err := d.Query("SELECT id,cid,body,at FROM messages WHERE id<? AND body<>'Tin nhắn đã thu hồi' ORDER BY id DESC", before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []searchHit
	for rows.Next() && len(out) < globalPage {
		var id, at int64
		var cid, body string
		if e := rows.Scan(&id, &cid, &body, &at); e != nil {
			return nil, e
		}
		if strings.Contains(searchFold(body), needle) {
			out = append(out, searchHit{model.ID(cid), strconv.FormatInt(id, 10), excerpt(body), at, id})
		}
	}
	return out, rows.Err()
}
func (a *archive) around(ctx context.Context, id model.ID, mid string) (historyMatch, error) {
	if id == "" || mid == "" {
		return historyMatch{}, sql.ErrNoRows
	}
	tag := a.tag(id.String())[:12:12]
	key := a.tag(mid)
	var enc []byte
	if err := a.db.QueryRowContext(ctx, "SELECT body FROM history WHERE thread=? AND mid=? AND hidden=0", tag, key).Scan(&enc); err != nil {
		return historyMatch{}, err
	}
	raw, err := a.aead.Open(nil, nil, enc, append(tag, key...))
	if err != nil {
		return historyMatch{}, err
	}
	var m inbox.Message
	err = json.Unmarshal(raw, &m)
	clear(raw)
	now := time.Now().UnixMilli()
	if err != nil || m.ID != mid || m.Recalled || m.Transient || m.Expire(now) {
		return historyMatch{}, sql.ErrNoRows
	}
	newer, err := a.window(ctx, id, m, true)
	if err != nil {
		return historyMatch{}, err
	}
	older, err := a.page(ctx, id, m)
	if err != nil {
		return historyMatch{}, err
	}
	page := append(append(newer, m), older...)
	if err = a.redact(ctx, id, page); err != nil {
		return historyMatch{}, err
	}
	for j := range page {
		page[j].Expire(now)
	}
	if page[len(newer)].Recalled {
		return historyMatch{}, sql.ErrNoRows
	}
	return historyMatch{page: page, index: len(newer)}, nil
}

func allSearch(q string) {
	if groups == nil || len(groups.rows) == 0 {
		return
	}
	if local == nil && (online == nil || online.archive == nil) {
		notice("Tìm toàn bộ cần bật lưu lịch sử trên máy")
		return
	}
	d := form("Tìm tin nhắn trong mọi hội thoại", "Nhập từ khóa, có thể gõ không dấu", q, "Tìm kiếm", nil, func(text string) {
		if normalizeSearchQuery(text) == "" {
			sheet.status = "Nhập từ khóa"
			return
		}
		if online != nil && online.c != nil && online.c.Setting != nil && online.wg != nil {
			c, a := online.c, online.archive
			parent := online.ctx
			if parent == nil {
				parent = context.Background()
			}
			kw := strings.TrimSpace(text)
			online.wg.Go(func() {
				ctx, cancel := context.WithTimeout(parent, 10*time.Second)
				defer cancel()
				_, _ = syncRecentSearchKeyword(ctx, c, a, kw)
			})
		}
		allResults(text, 0)
	})
	if online != nil && online.archive != nil {
		var cached searchRecentSnapshot
		if online.archive.readSetting(recentSearchKey, &cached) == nil {
			for i, kw := range cached.ListKeyword {
				if i >= 8 {
					break
				}
				keyword := kw
				d.add("outline-search", keyword, "Tìm kiếm gần đây", func() { allResults(keyword, 0) })
			}
		}
		if online.c != nil && online.c.Setting != nil {
			a := online.archive
			d.add("icon-outline-sync", "Đồng bộ tìm kiếm gần đây", "Tải từ khóa gần đây từ tài khoản", func() {
				d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					_, err := fetchRecentSearch(ctx, c, a)
					return func() { allSearch(q) }, err
				})
			})
			if len(cached.ListKeyword) > 0 {
				d.remove("Xóa từ khóa tìm kiếm gần đây", func() {
					d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
						_, err := clearRecentSearchKeywords(ctx, c, a)
						return func() { allSearch(q) }, err
					})
				})
			}
		}
	}
}
func allResults(q string, before int64) {
	if groups == nil {
		return
	}
	d := newSheet("Kết quả tìm kiếm", func() { allSearch(q) })
	d.search, d.hint = true, "Lọc theo tên hội thoại hoặc nội dung"
	threads := make([]model.ID, 0, len(groups.rows))
	slots := make(map[model.ID]int, len(groups.rows))
	for i, r := range groups.rows {
		if !searchableHistory(r) {
			continue
		}
		slots[r.ID] = i
		threads = append(threads, r.ID)
	}
	show := func(list []searchHit) {
		shown := 0
		for _, hit := range list {
			i, ok := slots[hit.thread]
			if !ok || groups == nil || i < 0 || i >= len(groups.rows) || groups.rows[i].ID != hit.thread || !searchableHistory(groups.rows[i]) {
				continue
			}
			title := groups.rows[i].Name
			if i < len(people) && people[i].name != "" {
				title = people[i].name
			}
			d.add("outline-search", title+" · "+time.UnixMilli(hit.at).Format("15:04 02/01/06"), hit.excerpt, func() { jumpMessage(i, hit.thread, hit.mid, "") })
			shown++
		}
		if len(list) == globalPage {
			next := list[len(list)-1].seq
			d.add("icon-outline-sync", "Xem thêm kết quả", "", func() { allResults(q, next) })
		}
		if shown == 0 && len(list) < globalPage {
			if online != nil && !online.hidden.ready {
				d.status = "Chưa tải được trạng thái hội thoại ẩn"
			} else if before > 0 {
				d.add("outline-search", "Không còn kết quả nào khác", q, func() { allSearch(q) })
			} else {
				d.add("outline-search", "Không tìm thấy tin nhắn", q, func() { allSearch(q) })
			}
		}
	}
	if local != nil {
		hits, e := local.globalSearch(q, before)
		if e != nil {
			d.status = "Không đọc được lịch sử"
			return
		}
		show(hits)
		return
	}
	if online == nil || online.archive == nil {
		return
	}
	a := online.archive
	d.asyncFor(false, 30*time.Second, func(ctx context.Context, _ *zalo.Client) (func(), error) {
		hits, err := a.globalSearch(ctx, threads, q, before)
		return func() { show(hits) }, err
	})
}
func jumpMessage(i int, id model.ID, mid, fallback string) {
	if groups == nil || i < 0 || i >= len(groups.rows) || groups.rows[i].ID != id || groups.rows[i].Left || groups.rows[i].Removed {
		notice("Hội thoại đã thay đổi")
		return
	}
	if !chatAccess(id) {
		notice("Mở khóa hội thoại trước khi xem tin nhắn")
		return
	}
	if i == selected {
		now := time.Now().UnixMilli()
		for j, m := range groups.page {
			if m.ID == mid && mid != "" && messageSearchable(m, now) {
				dismissSheet()
				groups.pageOffset = j
				groups.highlight(mid)
				return
			}
		}
	}
	if local != nil {
		var n int
		err := local.QueryRow("SELECT (SELECT count(*) FROM messages WHERE cid=? AND id>?) FROM messages WHERE cid=? AND id=? AND body<>'Tin nhắn đã thu hồi'", i, mid, i, mid).Scan(&n)
		if err != nil {
			notice("Tin nhắn không còn trên máy")
			return
		}
		dismissSheet()
		focusConversation(i)
		groups.dbOffset = n / 64 * 64
		groups.pageOffset = n % 64
		groups.cursors = make([]int64, groups.dbOffset/64)
		local.loadPage()
		groups.highlight(mid)
		return
	}
	if online == nil || online.archive == nil || mid == "" {
		if fallback != "" {
			confirm("Tin nhắn đã ghim", fallback, nil)
		} else {
			notice("Không tìm được tin nhắn trên máy")
		}
		return
	}
	a := online.archive
	d := sheet
	if d == nil {
		d = newSheet("Tìm tin nhắn", nil)
	}
	if hiddenChat(id) {
		d.hidden = true
	}
	canFetch := !groups.rows[i].Direct && !groups.rows[i].Left && validID(model.ID(mid)) && validID(model.ID(id.StripGroupPrefix()))
	store := groups.store
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		r, err := a.around(ctx, id, mid)
		if errors.Is(err, sql.ErrNoRows) && canFetch && store != nil && !store.Left(id) {
			marker := []inbox.Message{{ID: mid}}
			if e := a.redact(ctx, id, marker); e != nil {
				return nil, e
			}
			store.ApplyChanges(i, marker)
			if marker[0].Recalled {
				return func() { d.status = "Tin nhắn đã bị xóa hoặc thu hồi" }, nil
			}
			raw, fetchErr := c.Cloud.RangeGetV2(ctx, map[string]any{"groupId": id.StripGroupPrefix(), "globalMsgId": mid, "count": 50, "msgJump": 1})
			if fetchErr == nil {
				batch, e := parseCloudBatch(raw, id, c.SelfID(), true)
				if e == nil && ctx.Err() == nil && !store.Left(id) {
					store.ApplyChanges(i, batch.messages)
					if e = a.redact(ctx, id, batch.messages); e != nil {
						return nil, e
					}
					if e = a.flush(batch.records(id)); e != nil {
						return nil, e
					}
					for _, removed := range batch.recalls {
						store.Recall(id, model.ID(removed))
						if removed == mid {
							return func() { d.status = "Tin nhắn đã thu hồi" }, nil
						}
					}
					r, err = a.around(ctx, id, mid)
				}
			}
		}
		if errors.Is(err, sql.ErrNoRows) {
			return func() {
				if !chatAccess(id) {
					dismissSheet()
					return
				}
				if fallback != "" {
					dismissSheet()
					confirm("Tin nhắn đã ghim", fallback, nil)
				} else {
					d.status = "Tin nhắn không còn trên máy"
				}
			}, nil
		}
		return func() {
			if groups == nil || i < 0 || i >= len(groups.rows) || groups.rows[i].ID != id {
				d.status = "Hội thoại đã thay đổi"
				return
			}
			if !chatAccess(id) {
				dismissSheet()
				notice("Mở khóa hội thoại trước khi xem tin nhắn")
				return
			}
			if r.index < 0 || r.index >= len(r.page) {
				d.status = "Tin nhắn không còn trên máy"
				return
			}
			if groups.store != nil {
				groups.store.ApplyChanges(i, r.page)
			}
			now := time.Now().UnixMilli()
			for j := range r.page {
				r.page[j].Expire(now)
			}
			if r.page[r.index].Recalled {
				d.status = "Tin nhắn đã thu hồi"
				return
			}
			dismissSheet()
			focusConversation(i)
			groups.page = r.page
			groups.pageOffset = r.index
			groups.highlight(mid)
			groups.noOlder = false
			groups.detached = true
			groups.cursors = nil
		}, err
	})
}

// --- Inline Global Search & Recent Search Pane (Wave 4A: P4A-07, P4A-19, P4A-21) ---

const (
	searchTabAll = iota
	searchTabContacts
	searchTabMessages
	searchTabFiles
)

type searchFileHit struct {
	thread model.ID
	mid    string
	name   string
	sender string
	ext    string
	url    string
	size   int64
	at     int64
	seq    int64
}

func fileExtFilterMatch(name, filter string) bool {
	if filter == "" {
		return true
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(name)), "."))
	switch filter {
	case "pdf":
		return ext == "pdf"
	case "doc":
		return ext == "doc" || ext == "docx" || ext == "rtf" || ext == "txt"
	case "ppt":
		return ext == "ppt" || ext == "pptx" || ext == "key"
	case "xls":
		return ext == "xls" || ext == "xlsx" || ext == "csv"
	default:
		return true
	}
}

func fileAssetIconName(name string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(name)), "."))
	switch ext {
	case "pdf":
		return "File_Pdf_48_Colored.svg"
	case "doc", "docx", "rtf":
		return "File_Word_48_Colored.svg"
	case "ppt", "pptx", "key":
		return "File_Powerpoint_48_Colored.svg"
	case "xls", "xlsx", "csv":
		return "File_Excel_48_Colored.svg"
	case "zip", "rar", "7z", "tar", "gz":
		return "File_Zip_48_Colored.svg"
	case "txt", "md", "log":
		return "File_Txt_48_Colored.svg"
	case "png", "jpg", "jpeg", "gif", "webp", "bmp":
		return "File_Image_48_Colored.svg"
	case "mp4", "mov", "mkv", "avi", "webm":
		return "File_Mov_48_Colored.svg"
	case "mp3", "wav", "m4a", "flac", "ogg":
		return "File_Music_48_Colored.svg"
	case "go", "js", "ts", "py", "java", "c", "cpp", "h", "html", "css", "json":
		return "File_Code_48_Colored.svg"
	case "xml":
		return "File_Xml_48_Colored.svg"
	default:
		return "File_Attachment_48_Colored.svg"
	}
}

func (a *archive) searchFiles(ctx context.Context, threads []model.ID, q, extFilter string, sinceMS int64) ([]searchFileHit, error) {
	needle := normalizeSearchQuery(q)
	if needle == "" || a == nil || a.reader() == nil {
		return nil, nil
	}
	tags := make(map[string]model.ID, len(threads))
	for _, id := range threads {
		if id != "" {
			tags[string(a.tag(id.String())[:12])] = id
		}
	}
	if len(tags) == 0 {
		return nil, nil
	}
	before := int64(1<<63 - 1)
	now := time.Now().UnixMilli()
	var hits []searchFileHit
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, err := a.reader().QueryContext(ctx, "SELECT seq,thread,mid,body FROM history WHERE hidden=0 AND seq<? ORDER BY seq DESC LIMIT 64", before)
		if err != nil {
			return nil, err
		}
		n := 0
		for rows.Next() {
			var tag, mid, enc []byte
			if e := rows.Scan(&before, &tag, &mid, &enc); e != nil {
				rows.Close()
				return nil, e
			}
			n++
			id, ok := tags[string(tag)]
			if !ok {
				continue
			}
			raw, e := a.aead.Open(nil, nil, enc, append(tag[:len(tag):len(tag)], mid...))
			if e != nil {
				rows.Close()
				return nil, e
			}
			var m inbox.Message
			e = json.Unmarshal(raw, &m)
			clear(raw)
			if e != nil {
				rows.Close()
				return nil, e
			}
			if m.Recalled || m.Transient || m.ID == "" || (m.Expires > 0 && m.Expires <= now) {
				continue
			}
			if sinceMS > 0 && m.At > 0 && m.At < sinceMS {
				continue
			}
			c := m.Card()
			fname := ""
			var fsize int64
			var furl string
			if c.Type == model.MsgTypeFile && c.FileName != "" {
				fname = c.FileName
				fsize = c.Size
				furl = c.URL
			} else if strings.HasPrefix(m.Text, "[Tệp] ") {
				fname = strings.TrimSpace(strings.TrimPrefix(m.Text, "[Tệp] "))
			}
			if fname == "" {
				continue
			}
			if !fileExtFilterMatch(fname, extFilter) {
				continue
			}
			if strings.Contains(searchFold(fname), needle) {
				hits = append(hits, searchFileHit{
					thread: id,
					mid:    m.ID,
					name:   fname,
					sender: m.Sender,
					ext:    strings.ToLower(strings.TrimPrefix(filepath.Ext(fname), ".")),
					url:    furl,
					size:   fsize,
					at:     m.At,
					seq:    before,
				})
				if len(hits) >= globalPage {
					break
				}
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if n < 64 || len(hits) >= globalPage {
			break
		}
	}
	return hits, nil
}

func (d *sampleDB) searchFiles(q, extFilter string, sinceMS int64) ([]searchFileHit, error) {
	needle := normalizeSearchQuery(q)
	if needle == "" || d == nil {
		return nil, nil
	}
	rows, err := d.Query("SELECT id,cid,sender,body,at,coalesce((SELECT data FROM message_extras WHERE mid=messages.id),'') FROM messages WHERE body<>'Tin nhắn đã thu hồi' ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []searchFileHit
	for rows.Next() && len(out) < globalPage {
		var id, at int64
		var cid, sender, body, extra string
		if e := rows.Scan(&id, &cid, &sender, &body, &at, &extra); e != nil {
			return nil, e
		}
		if sinceMS > 0 && at > 0 && at < sinceMS {
			continue
		}
		m := inbox.Message{ID: strconv.FormatInt(id, 10), Sender: sender, Text: body, At: at, Extra: extra}
		c := m.Card()
		fname := ""
		var fsize int64
		if c.Type == model.MsgTypeFile && c.FileName != "" {
			fname = c.FileName
			fsize = c.Size
		} else if strings.HasPrefix(body, "[Tệp] ") {
			fname = strings.TrimSpace(strings.TrimPrefix(body, "[Tệp] "))
		}
		if fname == "" || !fileExtFilterMatch(fname, extFilter) {
			continue
		}
		if strings.Contains(searchFold(fname), needle) {
			out = append(out, searchFileHit{
				thread: model.ID(cid),
				mid:    strconv.FormatInt(id, 10),
				name:   fname,
				sender: sender,
				ext:    strings.ToLower(strings.TrimPrefix(filepath.Ext(fname), ".")),
				size:   fsize,
				at:     at,
				seq:    id,
			})
		}
	}
	return out, rows.Err()
}

// strHighlight draws text left-aligned at (x, cy), highlighting the first
// accent-insensitive substring match of needle in hiColor weight 1 (.txt-highlight).
func strHighlight(x, cy, sz int, text, needle string, baseColor, hiColor uint32, baseStyle int) {
	if text == "" {
		return
	}
	foldedNeedle := normalizeSearchQuery(needle)
	if foldedNeedle == "" {
		str(x, cy, sz, text, baseColor, baseStyle)
		return
	}
	runes := []rune(text)
	// Map each original rune index to its folded string so diacritic offsets align accurately.
	var folded strings.Builder
	runeStarts := make([]int, len(runes)+1)
	for i, r := range runes {
		runeStarts[i] = folded.Len()
		folded.WriteString(searchFold(string(r)))
	}
	runeStarts[len(runes)] = folded.Len()
	idx := strings.Index(folded.String(), foldedNeedle)
	if idx < 0 {
		str(x, cy, sz, text, baseColor, baseStyle)
		return
	}
	endByte := idx + len(foldedNeedle)
	startRune, endRune := 0, len(runes)
	for i := 0; i < len(runes); i++ {
		if runeStarts[i] <= idx && idx < runeStarts[i+1] {
			startRune = i
			break
		}
	}
	for i := startRune; i < len(runes); i++ {
		if runeStarts[i+1] >= endByte {
			endRune = i + 1
			break
		}
	}
	prefix := string(runes[:startRune])
	match := string(runes[startRune:endRune])
	suffix := string(runes[endRune:])
	curX := x
	if prefix != "" {
		str(curX, cy, sz, prefix, baseColor, baseStyle)
		curX += width(prefix, sz, baseStyle)
	}
	if match != "" {
		str(curX, cy, sz, match, hiColor, 1)
		curX += width(match, sz, 1)
	}
	if suffix != "" {
		str(curX, cy, sz, suffix, baseColor, baseStyle)
	}
}

type globalSearchContact struct {
	slot     int
	id       model.ID
	name     string
	subtitle string
	avatar   string
	direct   bool
	friend   bool
	isOA     bool
	hidden   bool
}

type globalSearchMsg struct {
	slot    int
	thread  model.ID
	title   string
	excerpt string
	mid     string
	at      int64
}

type globalSearchAsyncResult struct {
	query    string
	gen      uint64
	messages []globalSearchMsg
	files    []searchFileHit
}

type globalSearchHit struct {
	rect     shellRect
	key      string
	idx      int
	isAction bool
	onClick  func()
}

type globalSearchState struct {
	active        bool
	tab           int
	selIdx        int
	scrollOff     int
	lastQuery     string
	lastRev       uint64
	lastFilterSig string
	contactFilter int      // 0=Tất cả, 1=Bạn bè, 2=Nhóm, 3=OA
	msgConvFilter model.ID // empty = all threads
	msgDateDays   int      // 0=Tất cả, 7, 30, 90
	fileExtFilter string   // "", "pdf", "doc", "ppt", "xls"
	fileDateDays  int      // 0=Tất cả, 7, 30, 90

	phoneQuery    string
	hiddenMatches []globalSearchContact
	contacts      []globalSearchContact
	messages      []globalSearchMsg
	files         []searchFileHit

	asyncGen     uint64
	asyncRunning bool
	asyncCh      chan globalSearchAsyncResult
	asyncCancel  context.CancelFunc
	asyncOwner   *network

	hits      []globalSearchHit
	navigable []func()
	hoverKey  string
	totalH    int
	viewH     int
}

var globalSearch globalSearchState

func searchActive() bool {
	return globalSearch.active || focus == "search" || query != ""
}

func openGlobalSearch() {
	globalSearch.active = true
	focus = "search"
	searchPreedit = ""
	convMoreMenuOpen = false
	filter = false
	settings = false
	globalSearch.selIdx = 0
	globalSearch.scrollOff = 0
	if online != nil && online.archive != nil {
		_ = desktopOS.recentSearch.loadCache(online.archive)
	}
	if strings.TrimSpace(query) != "" {
		globalSearch.recompute(true)
	}
}

func closeGlobalSearch() {
	globalSearch.stopLookup()
	globalSearch.messages, globalSearch.files = nil, nil
	globalSearch.lastQuery = ""
	globalSearch.active = false
	globalSearch.tab = searchTabAll
	globalSearch.selIdx = 0
	globalSearch.scrollOff = 0
	globalSearch.hoverKey = ""
	globalSearch.hits = nil
	globalSearch.navigable = nil
	globalSearch.contactFilter = 0
	globalSearch.msgConvFilter = ""
	globalSearch.msgDateDays = 0
	globalSearch.fileExtFilter = ""
	globalSearch.fileDateDays = 0
	if focus == "search" {
		focus = ""
	}
	query = ""
	searchPreedit = ""
	offset = 0
	if groups != nil {
		groups.filter()
	}
}

func appendSearchInput(s string) bool {
	s = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(s)
	if s == "" || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return false
	}
	searchPreedit = ""
	curRunes := utf8.RuneCountInString(query)
	addRunes := utf8.RuneCountInString(s)
	if curRunes+addRunes > maxSearchQueryRunes {
		rem := maxSearchQueryRunes - curRunes
		if rem <= 0 {
			notice("Nội dung tìm kiếm tối đa 100 ký tự")
			return false
		}
		rs := []rune(s)
		s = string(rs[:rem])
	}
	query += s
	offset = 0
	if !globalSearch.active {
		globalSearch.active = true
	}
	globalSearch.selIdx = 0
	globalSearch.scrollOff = 0
	globalSearch.recompute(true)
	return true
}

func pasteSearchClipboard() bool {
	if api.GetClipboardText == nil {
		return false
	}
	raw := clipboard()
	if raw == "" {
		return false
	}
	return appendSearchInput(raw)
}

func extractPhoneLookupCandidate(q string) string {
	trimmed := strings.TrimSpace(q)
	if trimmed == "" {
		return ""
	}
	var digits strings.Builder
	for i, r := range trimmed {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case r == '+' && i == 0:
			// allow leading +84
		case r == ' ' || r == '-' || r == '.' || r == '(' || r == ')':
			// allow phone separators
		default:
			return ""
		}
	}
	d := digits.String()
	if strings.HasPrefix(d, "84") && len(d) >= 10 && len(d) <= 12 {
		d = "0" + d[2:]
	}
	if len(d) < 9 || len(d) > 11 {
		return ""
	}
	return d
}

func matchesHiddenSearchPIN(q string) bool {
	pin := strings.TrimSpace(q)
	if !validHiddenPINCode(pin) || online == nil || !online.hidden.hasPIN() {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(online.hidden.snapshot.PIN))
	got := hashHiddenPIN(pin)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (gs *globalSearchState) filterSig() string {
	return fmt.Sprintf("%d|%d|%s|%d|%s|%d", gs.tab, gs.contactFilter, gs.msgConvFilter, gs.msgDateDays, gs.fileExtFilter, gs.fileDateDays)
}

func searchableHistory(r inbox.Row) bool {
	return !r.Left && !r.Removed && !hiddenChat(r.ID)
}

func (gs *globalSearchState) stopLookup() {
	if gs.asyncCancel != nil {
		gs.asyncCancel()
	}
	gs.asyncCancel, gs.asyncCh, gs.asyncOwner = nil, nil, nil
	gs.asyncRunning = false
	gs.asyncGen++
}

// A membership or visibility change can happen after SQLite has already read
// a page. Check the current view on the SDL thread before exposing excerpts.
func (gs *globalSearchState) filterHistoryResults() {
	if groups == nil || len(gs.messages)+len(gs.files) == 0 {
		return
	}
	allowed := make(map[model.ID]int, len(groups.rows))
	for i, r := range groups.rows {
		if searchableHistory(r) {
			allowed[r.ID] = i
		}
	}
	deleted := func(id model.ID, at int64, mid string) bool {
		if online == nil || online.archive == nil {
			return false
		}
		b, ok := online.archive.deletion(id)
		return ok && b.Covers(at, mid)
	}
	gs.messages = slices.DeleteFunc(gs.messages, func(h globalSearchMsg) bool {
		slot, ok := allowed[h.thread]
		return !ok || slot != h.slot || deleted(h.thread, h.at, h.mid)
	})
	gs.files = slices.DeleteFunc(gs.files, func(h searchFileHit) bool {
		_, ok := allowed[h.thread]
		return !ok || deleted(h.thread, h.at, h.mid)
	})
}

func (gs *globalSearchState) recompute(force bool) {
	rev := uint64(0)
	if groups != nil {
		rev = groups.rev
	}
	sig := gs.filterSig()
	if !force && gs.lastQuery == query && gs.lastRev == rev && gs.lastFilterSig == sig {
		return
	}
	changed := gs.lastQuery != query || gs.lastFilterSig != sig || gs.asyncRunning && gs.asyncOwner != online
	if changed || force {
		gs.stopLookup()
		gs.messages, gs.files = nil, nil
	} else {
		gs.filterHistoryResults()
	}
	gs.lastQuery = query
	gs.lastRev = rev
	gs.lastFilterSig = sig
	gs.contacts = gs.contacts[:0]
	gs.hiddenMatches = gs.hiddenMatches[:0]
	gs.phoneQuery = ""

	trimmed := strings.TrimSpace(query)
	needle := normalizeSearchQuery(trimmed)
	if needle == "" {
		gs.messages = nil
		gs.files = nil
		gs.asyncRunning = false
		return
	}

	gs.phoneQuery = extractPhoneLookupCandidate(trimmed)

	// 1. Hidden-chat PIN reveal (inline in Tất cả tab).
	if matchesHiddenSearchPIN(trimmed) && groups != nil {
		for i, r := range groups.rows {
			if r.Left || r.Removed || !hiddenChat(r.ID) {
				continue
			}
			name := r.Name
			if i < len(people) && people[i].name != "" {
				name = people[i].name
			}
			gs.hiddenMatches = append(gs.hiddenMatches, globalSearchContact{
				slot:     i,
				id:       r.ID,
				name:     name,
				subtitle: "Hội thoại ẩn",
				avatar:   r.Avatar,
				direct:   r.Direct,
				friend:   r.Friend,
				isOA:     r.IsOA,
				hidden:   true,
			})
		}
	}

	// 2. Contacts / Groups / OA matches.
	if groups != nil {
		for _, i := range groups.order {
			if i < 0 || i >= len(groups.rows) || i >= len(people) {
				continue
			}
			r := groups.rows[i]
			if r.Left || hiddenChat(r.ID) {
				continue
			}
			switch gs.contactFilter {
			case 1: // Bạn bè
				if !r.Direct || (live && !r.Friend) || r.IsOA {
					continue
				}
			case 2: // Nhóm
				if r.Direct {
					continue
				}
			case 3: // OA
				if !r.IsOA {
					continue
				}
			}
			name := people[i].name
			if name == "" {
				name = r.Name
			}
			if !strings.Contains(searchFold(name), needle) {
				continue
			}
			sub := ""
			if r.IsOA {
				sub = "Official Account"
			} else if !r.Direct {
				if r.Members > 0 {
					sub = fmt.Sprintf("%d thành viên", r.Members)
				} else {
					sub = "Nhóm"
				}
			} else if r.Friend {
				sub = "Bạn bè"
			} else {
				sub = "Người lạ"
			}
			gs.contacts = append(gs.contacts, globalSearchContact{
				slot:     i,
				id:       r.ID,
				name:     name,
				subtitle: sub,
				avatar:   r.Avatar,
				direct:   r.Direct,
				friend:   r.Friend,
				isOA:     r.IsOA,
			})
		}
	} else {
		for i, p := range people {
			isGroup := p.count > 0
			switch gs.contactFilter {
			case 1:
				if isGroup {
					continue
				}
			case 2:
				if !isGroup {
					continue
				}
			case 3:
				continue
			}
			if !strings.Contains(searchFold(p.name), needle) {
				continue
			}
			sub := "Bạn bè"
			if isGroup {
				sub = fmt.Sprintf("%d thành viên", p.count)
			}
			gs.contacts = append(gs.contacts, globalSearchContact{
				slot:     i,
				id:       model.ID(strconv.Itoa(i)),
				name:     p.name,
				subtitle: sub,
				direct:   !isGroup,
				friend:   !isGroup,
			})
		}
	}

	// 3. Messages & Files search (sync for local/sample, async for encrypted archive).
	var msgSinceMS, fileSinceMS int64
	if gs.msgDateDays > 0 {
		msgSinceMS = time.Now().AddDate(0, 0, -gs.msgDateDays).UnixMilli()
	}
	if gs.fileDateDays > 0 {
		fileSinceMS = time.Now().AddDate(0, 0, -gs.fileDateDays).UnixMilli()
	}

	if local != nil && groups != nil {
		gs.messages = gs.messages[:0]
		if hits, err := local.globalSearch(trimmed, 0); err == nil {
			for _, h := range hits {
				slot, err := strconv.Atoi(h.thread.String())
				if err != nil || slot < 0 || slot >= len(groups.rows) {
					continue
				}
				tid := groups.rows[slot].ID
				if !searchableHistory(groups.rows[slot]) {
					continue
				}
				if gs.msgConvFilter != "" && tid != gs.msgConvFilter {
					continue
				}
				if msgSinceMS > 0 && h.at > 0 && h.at < msgSinceMS {
					continue
				}
				title := people[slot].name
				gs.messages = append(gs.messages, globalSearchMsg{
					slot:    slot,
					thread:  tid,
					title:   title,
					excerpt: h.excerpt,
					mid:     h.mid,
					at:      h.at,
				})
			}
		}
		gs.files = gs.files[:0]
		if fhits, err := local.searchFiles(trimmed, gs.fileExtFilter, fileSinceMS); err == nil {
			for _, fh := range fhits {
				slot, err := strconv.Atoi(fh.thread.String())
				if err != nil || slot < 0 || slot >= len(groups.rows) || !searchableHistory(groups.rows[slot]) {
					continue
				}
				fh.thread = groups.rows[slot].ID
				gs.files = append(gs.files, fh)
			}
		}
		gs.asyncRunning = false
		return
	}

	if online != nil && online.archive != nil && groups != nil {
		// F5 changes the revision repeatedly. Let the current scan finish.
		if gs.asyncRunning && gs.asyncOwner == online {
			return
		}
		threads := make([]model.ID, 0, len(groups.rows))
		slots := make(map[model.ID]int, len(groups.rows))
		titles := make(map[model.ID]string, len(groups.rows))
		for i, r := range groups.rows {
			if !searchableHistory(r) {
				continue
			}
			slots[r.ID] = i
			t := r.Name
			if i < len(people) && people[i].name != "" {
				t = people[i].name
			}
			titles[r.ID] = t
			threads = append(threads, r.ID)
		}
		gs.asyncGen++
		gen := gs.asyncGen
		a := online.archive
		ch := make(chan globalSearchAsyncResult, 1)
		gs.asyncCh = ch
		gs.asyncRunning = true
		convFilter := gs.msgConvFilter
		extFilter := gs.fileExtFilter
		ctx, cancel := context.WithTimeout(online.backgroundSyncContext(), 6*time.Second)
		gs.asyncOwner, gs.asyncCancel = online, cancel
		worker := func() {
			defer cancel()
			// Never scan the archive for intermediate keystrokes.
			timer := time.NewTimer(150 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			msgThreads := threads
			if convFilter != "" {
				msgThreads = nil
				if _, ok := slots[convFilter]; ok {
					msgThreads = []model.ID{convFilter}
				}
			}
			rawMsgs, _ := a.globalSearch(ctx, msgThreads, trimmed, 0)
			msgs := make([]globalSearchMsg, 0, len(rawMsgs))
			for _, h := range rawMsgs {
				if msgSinceMS > 0 && h.at > 0 && h.at < msgSinceMS {
					continue
				}
				slot, ok := slots[h.thread]
				if !ok {
					continue
				}
				msgs = append(msgs, globalSearchMsg{
					slot:    slot,
					thread:  h.thread,
					title:   titles[h.thread],
					excerpt: h.excerpt,
					mid:     h.mid,
					at:      h.at,
				})
			}
			fhits, _ := a.searchFiles(ctx, threads, trimmed, extFilter, fileSinceMS)
			ch <- globalSearchAsyncResult{
				query:    trimmed,
				gen:      gen,
				messages: msgs,
				files:    fhits,
			}
			wakeUI()
		}
		if online.wg != nil {
			online.wg.Go(worker)
		} else {
			go worker()
		}
		return
	}

	// Static/in-memory fallback: match visible previews.
	gs.messages = gs.messages[:0]
	gs.files = gs.files[:0]
	for i, p := range people {
		if strings.Contains(searchFold(p.preview), needle) {
			tid := model.ID(strconv.Itoa(i))
			if groups != nil && i < len(groups.rows) {
				if !searchableHistory(groups.rows[i]) {
					continue
				}
				tid = groups.rows[i].ID
			}
			if gs.msgConvFilter != "" && tid != gs.msgConvFilter {
				continue
			}
			gs.messages = append(gs.messages, globalSearchMsg{
				slot:    i,
				thread:  tid,
				title:   p.name,
				excerpt: p.preview,
			})
		}
	}
}

func (gs *globalSearchState) poll() bool {
	if gs.asyncCh == nil {
		return false
	}
	select {
	case res := <-gs.asyncCh:
		valid := res.gen == gs.asyncGen && gs.asyncOwner == online && res.query == strings.TrimSpace(query)
		gs.stopLookup()
		if !valid {
			return false
		}
		gs.messages = res.messages
		gs.files = res.files
		gs.filterHistoryResults()
		return true
	default:
		return false
	}
}

func (gs *globalSearchState) openContact(c globalSearchContact) {
	if groups != nil && (c.slot < 0 || c.slot >= len(groups.rows) || groups.rows[c.slot].ID != c.id || groups.rows[c.slot].Left) {
		return
	}
	if c.hidden && online != nil {
		online.hidden.unlockedUntil = hiddenNow().Add(hiddenUnlockDuration)
	}
	if strings.TrimSpace(query) != "" {
		desktopOS.recentSearch.recordLocalKeyword(query)
	}
	entryType := 0
	if !c.direct {
		entryType = 1
	}
	desktopOS.recentSearch.recordLocalRecent(recentSearchEntry{
		ID:        c.id,
		Type:      entryType,
		Name:      c.name,
		Avatar:    c.avatar,
		UpdatedAt: time.Now().UnixMilli(),
	})
	closeGlobalSearch()
	if c.slot >= 0 && c.slot < len(people) {
		choose(c.slot)
		if isCompactLayout(W) {
			compactShowChat = true
		}
	}
}

func (gs *globalSearchState) openMessage(m globalSearchMsg) {
	if strings.TrimSpace(query) != "" {
		desktopOS.recentSearch.recordLocalKeyword(query)
	}
	closeGlobalSearch()
	if groups != nil && m.mid != "" {
		jumpMessage(m.slot, m.thread, m.mid, m.excerpt)
	} else if m.slot >= 0 && m.slot < len(people) {
		choose(m.slot)
	}
	if isCompactLayout(W) {
		compactShowChat = true
	}
}

func (gs *globalSearchState) openFile(f searchFileHit) {
	if strings.TrimSpace(query) != "" {
		desktopOS.recentSearch.recordLocalKeyword(query)
	}
	slot := -1
	if groups != nil {
		for i, r := range groups.rows {
			if r.ID == f.thread {
				slot = i
				break
			}
		}
	}
	closeGlobalSearch()
	if slot >= 0 && f.mid != "" {
		jumpMessage(slot, f.thread, f.mid, f.name)
		if isCompactLayout(W) {
			compactShowChat = true
		}
	}
}

func (gs *globalSearchState) openPhoneLookup(phone string) {
	desktopOS.recentSearch.recordLocalKeyword(phone)
	closeGlobalSearch()
	openSocial("lookup", -1)
	if social != nil {
		social.query = phone
		social.filter()
	}
}

func (gs *globalSearchState) cycleMsgDateFilter() {
	switch gs.msgDateDays {
	case 0:
		gs.msgDateDays = 7
	case 7:
		gs.msgDateDays = 30
	case 30:
		gs.msgDateDays = 90
	default:
		gs.msgDateDays = 0
	}
	gs.recompute(true)
}

func (gs *globalSearchState) cycleFileDateFilter() {
	switch gs.fileDateDays {
	case 0:
		gs.fileDateDays = 7
	case 7:
		gs.fileDateDays = 30
	case 30:
		gs.fileDateDays = 90
	default:
		gs.fileDateDays = 0
	}
	gs.recompute(true)
}

func (gs *globalSearchState) cycleMsgConvFilter() {
	if groups == nil || len(groups.rows) == 0 {
		gs.msgConvFilter = ""
		return
	}
	if gs.msgConvFilter == "" && selected >= 0 && selected < len(groups.rows) {
		gs.msgConvFilter = groups.rows[selected].ID
	} else {
		gs.msgConvFilter = ""
	}
	gs.recompute(true)
}

func dateFilterLabel(days int) string {
	switch days {
	case 7:
		return "7 ngày"
	case 30:
		return "30 ngày"
	case 90:
		return "3 tháng"
	default:
		return "Ngày gửi"
	}
}

func (gs *globalSearchState) click(x, y int) bool {
	if !gs.active {
		return false
	}
	// Check reverse order so inner hover buttons (e.g. remove ×) win over full-row hits.
	for i := len(gs.hits) - 1; i >= 0; i-- {
		if gs.hits[i].rect.contains(x, y) {
			fn := gs.hits[i].onClick
			if fn != nil {
				fn()
			}
			return true
		}
	}
	return false
}

func (gs *globalSearchState) hover(x, y int) bool {
	if !gs.active {
		if gs.hoverKey != "" {
			gs.hoverKey = ""
			return true
		}
		return false
	}
	next := ""
	for i := len(gs.hits) - 1; i >= 0; i-- {
		if gs.hits[i].rect.contains(x, y) {
			next = gs.hits[i].key
			break
		}
	}
	if next != gs.hoverKey {
		gs.hoverKey = next
		return true
	}
	return false
}

func (gs *globalSearchState) wheel(dy int) bool {
	if !gs.active {
		return false
	}
	maxOff := max(0, gs.totalH-gs.viewH)
	next := min(maxOff, max(0, gs.scrollOff-dy*40))
	if next == gs.scrollOff {
		return false
	}
	gs.scrollOff = next
	return true
}

func (gs *globalSearchState) key(code int, ctrl bool) bool {
	if !gs.active {
		return false
	}
	switch {
	case code == 27: // Esc
		if searchPreedit != "" {
			searchPreedit = ""
			return true
		}
		closeGlobalSearch()
		return true
	case ctrl && code == 'a':
		if query != "" {
			query = ""
			searchPreedit = ""
			gs.selIdx = 0
			gs.scrollOff = 0
			gs.recompute(true)
		}
		return true
	case ctrl && code == 8: // Ctrl+Backspace
		query = ""
		searchPreedit = ""
		gs.selIdx = 0
		gs.scrollOff = 0
		gs.recompute(true)
		return true
	case code == 8: // Backspace
		searchPreedit = ""
		deleteLast(&query)
		gs.selIdx = 0
		gs.scrollOff = 0
		gs.recompute(true)
		return true
	case code == keyUpArrow:
		if len(gs.navigable) > 0 {
			gs.selIdx = max(0, gs.selIdx-1)
			gs.scrollOff = max(0, min(gs.scrollOff, gs.selIdx*48))
		}
		return true
	case code == keyDownArrow:
		if len(gs.navigable) > 0 {
			gs.selIdx = min(len(gs.navigable)-1, gs.selIdx+1)
		}
		return true
	case code == keyHome:
		gs.selIdx = 0
		gs.scrollOff = 0
		return true
	case code == keyEnd:
		if len(gs.navigable) > 0 {
			gs.selIdx = len(gs.navigable) - 1
		}
		return true
	case code == 1073741899: // PgUp
		gs.selIdx = max(0, gs.selIdx-5)
		gs.scrollOff = max(0, gs.scrollOff-200)
		return true
	case code == 1073741902: // PgDn
		if len(gs.navigable) > 0 {
			gs.selIdx = min(len(gs.navigable)-1, gs.selIdx+5)
		}
		gs.scrollOff = min(max(0, gs.totalH-gs.viewH), gs.scrollOff+200)
		return true
	case code == 13: // Enter
		searchPreedit = ""
		gs.recompute(false)
		if gs.selIdx >= 0 && gs.selIdx < len(gs.navigable) && gs.navigable[gs.selIdx] != nil {
			gs.navigable[gs.selIdx]()
			return true
		}
		if len(gs.contacts) > 0 {
			gs.openContact(gs.contacts[0])
			return true
		}
		if len(gs.messages) > 0 {
			gs.openMessage(gs.messages[0])
			return true
		}
		if strings.TrimSpace(query) != "" {
			desktopOS.recentSearch.recordLocalKeyword(query)
		}
		return true
	}
	return false
}

func drawInlineSearchPane(x, y, w, h int) {
	gs := &globalSearch
	gs.hits = gs.hits[:0]
	gs.navigable = gs.navigable[:0]
	if strings.TrimSpace(query) == "" {
		drawRecentSearchPane(x, y, w, h)
		return
	}
	gs.recompute(false)
	drawGlobalSearchResultsPane(x, y, w, h)
}

func drawRecentSearchPane(x, y, w, h int) {
	p := theme
	gs := &globalSearch
	fill(x, y, w, h, p.bg)
	str(x+16, y+16, pcFontBody, "Tìm gần đây", p.fg, 1)
	bodyY := y + 32
	viewH := max(0, h-32)
	gs.viewH = viewH

	keywords := desktopOS.recentSearch.keywords()
	recents := desktopOS.recentSearch.recentEntries()
	if len(keywords) == 0 && len(recents) == 0 {
		center(x+w/2, bodyY+48, pcFontBody, "Không có tìm kiếm nào gần đây", p.sub, 0)
		gs.totalH = 0
		return
	}

	clipPush(x, bodyY, w, viewH)
	defer clipPop()
	curY := bodyY - gs.scrollOff
	startY := curY
	navIdx := 0

	for idx, kw := range keywords {
		keyword := kw
		rowRect := shellRect{x, curY, w, 40}
		rowKey := fmt.Sprintf("rkw:%d", idx)
		delKey := fmt.Sprintf("rkw-del:%d", idx)
		delRect := shellRect{x + w - 36, curY + 8, 24, 24}
		isSel := navIdx == gs.selIdx
		isHov := gs.hoverKey == rowKey || gs.hoverKey == delKey
		if curY+40 > bodyY && curY < y+h {
			if isSel {
				box(x+8, curY+2, w-16, 36, rowR, p.selected)
			} else if isHov {
				box(x+8, curY+2, w-16, 36, rowR, p.hover)
			}
			ico("time-reminder-icon", x+26, curY+20, 18, p.label)
			str(x+44, curY+20, pcFontBody, trim(keyword, w-88, pcFontBody, 0), p.fg, 0)
			if isHov {
				delInk := p.label
				if gs.hoverKey == delKey {
					delInk = p.accent
				}
				ico("solid-close", delRect.cx(), delRect.cy(), 13, delInk)
			}
		}
		activate := func() {
			query = keyword
			gs.selIdx = 0
			gs.scrollOff = 0
			gs.recompute(true)
		}
		gs.navigable = append(gs.navigable, activate)
		if curY+40 > bodyY && curY < y+h {
			gs.hits = append(gs.hits,
				globalSearchHit{rect: rowRect, key: rowKey, idx: navIdx, onClick: activate},
				globalSearchHit{rect: delRect, key: delKey, idx: navIdx, isAction: true, onClick: func() {
					desktopOS.recentSearch.removeLocalKeyword(keyword)
				}},
			)
		}
		navIdx++
		curY += 40
	}

	if len(keywords) > 0 && len(recents) > 0 {
		if curY >= bodyY && curY < y+h {
			fill(x+16, curY+4, w-32, 1, p.dividerBold)
		}
		curY += 9
	}

	for idx, entry := range recents {
		item := entry
		rowRect := shellRect{x, curY, w, pcSearchRowH}
		rowKey := fmt.Sprintf("rconv:%d", idx)
		delKey := fmt.Sprintf("rconv-del:%d", idx)
		delRect := shellRect{x + w - 36, curY + (pcSearchRowH-24)/2, 24, 24}
		isSel := navIdx == gs.selIdx
		isHov := gs.hoverKey == rowKey || gs.hoverKey == delKey

		slot := -1
		name := item.Name
		if groups != nil {
			for si, r := range groups.rows {
				if r.ID == item.ID {
					slot = si
					if si < len(people) && people[si].name != "" {
						name = people[si].name
					} else if r.Name != "" {
						name = r.Name
					}
					break
				}
			}
		}
		if name == "" {
			name = item.ID.String()
		}
		if curY+pcSearchRowH > bodyY && curY < y+h {
			if isSel {
				box(x+8, curY+4, w-16, pcSearchRowH-8, rowR, p.selected)
			} else if isHov {
				box(x+8, curY+4, w-16, pcSearchRowH-8, rowR, p.hover)
			}
			if slot >= 0 {
				user(slot, x+16, curY+(pcSearchRowH-avaL)/2, avaL)
			} else if live && photos != nil && item.Avatar != "" && photos.showOwner(item.ID.String(), item.Avatar, x+16, curY+(pcSearchRowH-avaL)/2, avaL) {
				circleStroke(x+16, curY+(pcSearchRowH-avaL)/2, avaL, p.borderAlpha.rgb, p.borderAlpha.a)
			} else {
				drawFallbackAvatar(item.ID.String(), name, x+16, curY+(pcSearchRowH-avaL)/2, avaL)
			}
			str(x+76, curY+pcSearchRowH/2, pcFontChatTitle, trim(name, w-118, pcFontChatTitle, 0), p.fg, 0)
			if isHov {
				delInk := p.label
				if gs.hoverKey == delKey {
					delInk = p.accent
				}
				ico("solid-close", delRect.cx(), delRect.cy(), 13, delInk)
			}
		}
		activate := func() {
			closeGlobalSearch()
			if slot >= 0 {
				choose(slot)
				if isCompactLayout(W) {
					compactShowChat = true
				}
			} else {
				openConversationByID(item.ID)
			}
		}
		gs.navigable = append(gs.navigable, activate)
		if curY+pcSearchRowH > bodyY && curY < y+h {
			gs.hits = append(gs.hits,
				globalSearchHit{rect: rowRect, key: rowKey, idx: navIdx, onClick: activate},
				globalSearchHit{rect: delRect, key: delKey, idx: navIdx, isAction: true, onClick: func() {
					desktopOS.recentSearch.removeLocalRecent(item.ID)
				}},
			)
		}
		navIdx++
		curY += pcSearchRowH
	}
	gs.totalH = curY - startY
	gs.scrollOff = min(gs.scrollOff, max(0, gs.totalH-viewH))
	drawScrollbar(x+w-6, bodyY+2, viewH-4, gs.totalH, viewH, gs.scrollOff)
}

func drawGlobalSearchResultsPane(x, y, w, h int) {
	p := theme
	gs := &globalSearch
	fill(x, y, w, h, p.bg)

	// 4-tab bar: Tất cả | Liên hệ | Tin nhắn | File (height 32px).
	tabs := [4]string{"Tất cả", "Liên hệ", "Tin nhắn", "File"}
	tabY := y + pcFilterBarH/2
	tx := x + 16
	for idx, label := range tabs {
		tIdx := idx
		tw := width(label, pcFontBody, 1)
		ink := p.sub
		if gs.tab == idx {
			ink = p.accent
		}
		str(tx, tabY, pcFontBody, label, ink, 1)
		if gs.tab == idx {
			fill(tx, y+pcFilterBarH-1-pcTabIndicatorH, tw, pcTabIndicatorH, p.borderFocus)
		}
		gs.hits = append(gs.hits, globalSearchHit{
			rect: shellRect{tx - 6, y, tw + 12, pcFilterBarH},
			key:  fmt.Sprintf("stab:%d", idx),
			onClick: func() {
				gs.tab = tIdx
				gs.selIdx = 0
				gs.scrollOff = 0
				gs.recompute(true)
			},
		})
		tx += tw + 20
	}
	fill(x, y+pcFilterBarH-1, w, 1, p.dividerBold)

	bodyY := y + pcFilterBarH

	// Optional sub-filter strip on Liên hệ / Tin nhắn / File tabs.
	switch gs.tab {
	case searchTabContacts:
		chips := []struct {
			id    int
			label string
		}{{0, "Tất cả"}, {1, "Bạn bè"}, {2, "Nhóm"}, {3, "OA"}}
		cx := x + 12
		cy := bodyY + 18
		for _, ch := range chips {
			cid := ch.id
			cw := width(ch.label, pcFontFootnote, 1) + 16
			bg, fg := p.subtle, p.fg
			if gs.contactFilter == cid {
				bg, fg = p.infoBg, p.accent
			}
			box(cx, cy-11, cw, 22, 11, bg)
			center(cx+cw/2, cy, pcFontFootnote, ch.label, fg, 1)
			gs.hits = append(gs.hits, globalSearchHit{
				rect: shellRect{cx, cy - 11, cw, 22},
				key:  fmt.Sprintf("cchip:%d", cid),
				onClick: func() {
					gs.contactFilter = cid
					gs.selIdx = 0
					gs.scrollOff = 0
					gs.recompute(true)
				},
			})
			cx += cw + 6
		}
		fill(x, bodyY+35, w, 1, p.line)
		bodyY += 36
	case searchTabMessages:
		cy := bodyY + 18
		convLabel := "Hội thoại"
		convActive := gs.msgConvFilter != ""
		if convActive && groups != nil {
			for i, r := range groups.rows {
				if r.ID == gs.msgConvFilter && i < len(people) {
					convLabel = trim(people[i].name, 100, pcFontFootnote, 1)
					break
				}
			}
		}
		cx := x + 12
		cw1 := width(convLabel, pcFontFootnote, 1) + 24
		bg1, fg1 := p.subtle, p.fg
		if convActive {
			bg1, fg1 = p.infoBg, p.accent
		}
		box(cx, cy-11, cw1, 22, 11, bg1)
		str(cx+8, cy, pcFontFootnote, convLabel, fg1, 1)
		ico("caret-down", cx+cw1-10, cy, 7, fg1)
		gs.hits = append(gs.hits, globalSearchHit{
			rect:    shellRect{cx, cy - 11, cw1, 22},
			key:     "mfilter:conv",
			onClick: gs.cycleMsgConvFilter,
		})
		cx += cw1 + 8
		dLabel := dateFilterLabel(gs.msgDateDays)
		cw2 := width(dLabel, pcFontFootnote, 1) + 24
		bg2, fg2 := p.subtle, p.fg
		if gs.msgDateDays > 0 {
			bg2, fg2 = p.infoBg, p.accent
		}
		box(cx, cy-11, cw2, 22, 11, bg2)
		str(cx+8, cy, pcFontFootnote, dLabel, fg2, 1)
		ico("caret-down", cx+cw2-10, cy, 7, fg2)
		gs.hits = append(gs.hits, globalSearchHit{
			rect:    shellRect{cx, cy - 11, cw2, 22},
			key:     "mfilter:date",
			onClick: gs.cycleMsgDateFilter,
		})
		fill(x, bodyY+35, w, 1, p.line)
		bodyY += 36
	case searchTabFiles:
		chips := []struct {
			ext   string
			label string
		}{{"", "Tất cả"}, {"pdf", "PDF"}, {"doc", "Word"}, {"ppt", "PPT"}, {"xls", "Excel"}}
		cx := x + 10
		cy := bodyY + 18
		for _, ch := range chips {
			ext := ch.ext
			cw := width(ch.label, pcFontFootnote, 1) + 12
			bg, fg := p.subtle, p.fg
			if gs.fileExtFilter == ext {
				bg, fg = p.infoBg, p.accent
			}
			box(cx, cy-11, cw, 22, 11, bg)
			center(cx+cw/2, cy, pcFontFootnote, ch.label, fg, 1)
			gs.hits = append(gs.hits, globalSearchHit{
				rect: shellRect{cx, cy - 11, cw, 22},
				key:  "fchip:" + ext,
				onClick: func() {
					gs.fileExtFilter = ext
					gs.selIdx = 0
					gs.scrollOff = 0
					gs.recompute(true)
				},
			})
			cx += cw + 4
		}
		dLabel := dateFilterLabel(gs.fileDateDays)
		dw := width(dLabel, pcFontFootnote, 1) + 18
		if cx+dw <= x+w-6 {
			bg, fg := p.subtle, p.fg
			if gs.fileDateDays > 0 {
				bg, fg = p.infoBg, p.accent
			}
			box(cx, cy-11, dw, 22, 11, bg)
			str(cx+6, cy, pcFontFootnote, dLabel, fg, 1)
			ico("caret-down", cx+dw-8, cy, 6, fg)
			gs.hits = append(gs.hits, globalSearchHit{
				rect:    shellRect{cx, cy - 11, dw, 22},
				key:     "ffilter:date",
				onClick: gs.cycleFileDateFilter,
			})
		}
		fill(x, bodyY+35, w, 1, p.line)
		bodyY += 36
	}

	viewH := max(0, y+h-bodyY)
	gs.viewH = viewH
	clipPush(x, bodyY, w, viewH)
	defer clipPop()

	curY := bodyY - gs.scrollOff
	startY := curY
	navIdx := 0

	drawSectionTitle := func(title string) {
		if curY+28 > bodyY && curY < y+h {
			str(x+16, curY+14, pcFontSmall, title, p.fg, 1)
		}
		curY += 28
	}
	drawContactRow := func(c globalSearchContact, keyPrefix string, idx int) {
		contact := c
		rowKey := fmt.Sprintf("%s:%d", keyPrefix, idx)
		rowRect := shellRect{x, curY, w, pcSearchRowH}
		isSel := navIdx == gs.selIdx
		isHov := gs.hoverKey == rowKey
		if curY+pcSearchRowH > bodyY && curY < y+h {
			if isSel {
				box(x+8, curY+4, w-16, pcSearchRowH-8, rowR, p.selected)
			} else if isHov {
				box(x+8, curY+4, w-16, pcSearchRowH-8, rowR, p.hover)
			}
			if contact.slot >= 0 && contact.slot < len(people) {
				user(contact.slot, x+16, curY+(pcSearchRowH-avaL)/2, avaL)
			} else {
				drawFallbackAvatar(contact.id.String(), contact.name, x+16, curY+(pcSearchRowH-avaL)/2, avaL)
			}
			strHighlight(x+76, curY+24, pcFontChatTitle, trim(contact.name, w-94, pcFontChatTitle, 0), query, p.fg, p.accent, 0)
			if contact.subtitle != "" {
				str(x+76, curY+48, pcFontSmall, trim(contact.subtitle, w-94, pcFontSmall, 0), p.sub, 0)
			}
		}
		activate := func() { gs.openContact(contact) }
		gs.navigable = append(gs.navigable, activate)
		if curY+pcSearchRowH > bodyY && curY < y+h {
			gs.hits = append(gs.hits, globalSearchHit{rect: rowRect, key: rowKey, idx: navIdx, onClick: activate})
		}
		navIdx++
		curY += pcSearchRowH
	}
	drawMsgRow := func(m globalSearchMsg, idx int) {
		msg := m
		rowKey := fmt.Sprintf("smsg:%d", idx)
		rowRect := shellRect{x, curY, w, pcSearchRowH}
		isSel := navIdx == gs.selIdx
		isHov := gs.hoverKey == rowKey
		if curY+pcSearchRowH > bodyY && curY < y+h {
			if isSel {
				box(x+8, curY+4, w-16, pcSearchRowH-8, rowR, p.selected)
			} else if isHov {
				box(x+8, curY+4, w-16, pcSearchRowH-8, rowR, p.hover)
			}
			if msg.slot >= 0 && msg.slot < len(people) {
				user(msg.slot, x+16, curY+(pcSearchRowH-avaL)/2, avaL)
			} else {
				drawFallbackAvatar(msg.thread.String(), msg.title, x+16, curY+(pcSearchRowH-avaL)/2, avaL)
			}
			when := ""
			if msg.at > 0 {
				when = clockLabel(msg.at)
			}
			whenW := 0
			if when != "" {
				end(x+w-16, curY+24, pcFontFootnote, when, p.label, 0)
				whenW = width(when, pcFontFootnote, 0) + 10
			}
			str(x+76, curY+24, pcFontChatTitle, trim(msg.title, max(40, w-96-whenW), pcFontChatTitle, 1), p.fg, 1)
			strHighlight(x+76, curY+48, pcFontBody, trim(msg.excerpt, w-94, pcFontBody, 0), query, p.sub, p.accent, 0)
		}
		activate := func() { gs.openMessage(msg) }
		gs.navigable = append(gs.navigable, activate)
		if curY+pcSearchRowH > bodyY && curY < y+h {
			gs.hits = append(gs.hits, globalSearchHit{rect: rowRect, key: rowKey, idx: navIdx, onClick: activate})
		}
		navIdx++
		curY += pcSearchRowH
	}
	drawFileRow := func(f searchFileHit, idx int) {
		fh := f
		rowKey := fmt.Sprintf("sfile:%d", idx)
		rowRect := shellRect{x, curY, w, 64}
		isSel := navIdx == gs.selIdx
		isHov := gs.hoverKey == rowKey
		if curY+64 > bodyY && curY < y+h {
			if isSel {
				box(x+8, curY+4, w-16, 56, rowR, p.selected)
			} else if isHov {
				box(x+8, curY+4, w-16, 56, rowR, p.hover)
			}
			if !drawPCAsset(fileAssetIconName(fh.name), x+16, curY+10, 44, 44) {
				box(x+16, curY+10, 44, 44, 6, p.subtle)
				ico("icon-outline-file", x+38, curY+32, 22, p.accent)
			}
			strHighlight(x+70, curY+22, pcFontBody, trim(fh.name, w-88, pcFontBody, 1), query, p.fg, p.accent, 1)
			meta := fh.sender
			if fh.at > 0 {
				if meta != "" {
					meta += " · "
				}
				meta += clockLabel(fh.at)
			}
			str(x+70, curY+44, pcFontFootnote, trim(meta, w-88, pcFontFootnote, 0), p.sub, 0)
		}
		activate := func() { gs.openFile(fh) }
		gs.navigable = append(gs.navigable, activate)
		if curY+64 > bodyY && curY < y+h {
			gs.hits = append(gs.hits, globalSearchHit{rect: rowRect, key: rowKey, idx: navIdx, onClick: activate})
		}
		navIdx++
		curY += 64
	}
	drawSeeMore := func(label string, targetTab int) {
		rowKey := fmt.Sprintf("smore:%d", targetTab)
		rowRect := shellRect{x + 16, curY + 2, w - 32, 30}
		if curY+34 > bodyY && curY < y+h {
			bg := p.tile
			if gs.hoverKey == rowKey {
				bg = p.tileHover
			}
			box(rowRect.X, rowRect.Y, rowRect.W, rowRect.H, 4, bg)
			center(rowRect.cx(), rowRect.cy(), pcFontSmall, label, p.fg, 1)
			gs.hits = append(gs.hits, globalSearchHit{
				rect: rowRect,
				key:  rowKey,
				onClick: func() {
					gs.tab = targetTab
					gs.selIdx = 0
					gs.scrollOff = 0
					gs.recompute(true)
				},
			})
		}
		curY += 36
	}

	switch gs.tab {
	case searchTabAll:
		if gs.phoneQuery != "" {
			phone := gs.phoneQuery
			rowKey := "sphone"
			rowRect := shellRect{x, curY, w, 56}
			isSel := navIdx == gs.selIdx
			isHov := gs.hoverKey == rowKey
			if curY+56 > bodyY && curY < y+h {
				if isSel {
					box(x+8, curY+4, w-16, 48, rowR, p.selected)
				} else if isHov {
					box(x+8, curY+4, w-16, 48, rowR, p.hover)
				}
				circle(x+16, curY+10, 36, p.infoBg)
				ico("outline-search", x+34, curY+28, 16, p.accent)
				str(x+62, curY+20, pcFontBody, "Tìm số điện thoại", p.sub, 0)
				str(x+62, curY+40, pcFontBody, phone, p.accent, 1)
			}
			activate := func() { gs.openPhoneLookup(phone) }
			gs.navigable = append(gs.navigable, activate)
			if curY+56 > bodyY && curY < y+h {
				gs.hits = append(gs.hits, globalSearchHit{rect: rowRect, key: rowKey, idx: navIdx, onClick: activate})
			}
			navIdx++
			curY += 56
		}
		if len(gs.hiddenMatches) > 0 {
			drawSectionTitle("Hội thoại ẩn")
			for i, c := range gs.hiddenMatches {
				drawContactRow(c, "shid", i)
			}
		}
		if len(gs.contacts) > 0 {
			drawSectionTitle(fmt.Sprintf("Liên hệ (%d)", len(gs.contacts)))
			limit := min(4, len(gs.contacts))
			for i := 0; i < limit; i++ {
				drawContactRow(gs.contacts[i], "scontact", i)
			}
			if len(gs.contacts) > limit {
				drawSeeMore("Xem thêm", searchTabContacts)
			}
		}
		if len(gs.messages) > 0 {
			drawSectionTitle(fmt.Sprintf("Tin nhắn (%d)", len(gs.messages)))
			limit := min(3, len(gs.messages))
			for i := 0; i < limit; i++ {
				drawMsgRow(gs.messages[i], i)
			}
			if len(gs.messages) > limit {
				drawSeeMore("Xem tất cả tin nhắn", searchTabMessages)
			}
		}
		if len(gs.files) > 0 {
			drawSectionTitle(fmt.Sprintf("File (%d)", len(gs.files)))
			limit := min(3, len(gs.files))
			for i := 0; i < limit; i++ {
				drawFileRow(gs.files[i], i)
			}
			if len(gs.files) > limit {
				drawSeeMore("Xem tất cả files", searchTabFiles)
			}
		}
	case searchTabContacts:
		for i, c := range gs.contacts {
			drawContactRow(c, "scontact", i)
		}
	case searchTabMessages:
		for i, m := range gs.messages {
			drawMsgRow(m, i)
		}
	case searchTabFiles:
		for i, f := range gs.files {
			drawFileRow(f, i)
		}
	}

	if navIdx == 0 {
		msg := "Không tìm thấy kết quả"
		if gs.asyncRunning {
			msg = "Đang tìm kiếm…"
		}
		center(x+w/2, bodyY+48, pcFontBody, msg, p.sub, 0)
	}

	gs.totalH = curY - startY
	gs.scrollOff = min(gs.scrollOff, max(0, gs.totalH-viewH))
	drawScrollbar(x+w-6, bodyY+2, viewH-4, gs.totalH, viewH, gs.scrollOff)
}
