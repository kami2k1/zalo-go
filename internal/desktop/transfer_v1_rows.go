package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kami2k1/zalo-api/model"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
	"zalo-go/internal/inbox"
)

// Inputs here are closed, already exported SQLite databases in the transfer
// staging directory. This reader never opens the original mobile container.
const (
	v1RowsPerBatch = 256
	v1BatchBytes   = 4 << 20
)

var (
	errV1Database = errors.New("invalid or incomplete mobile SQLite database")
	errV1Schema   = errors.New("unrecognized mobile SQLite schema")
	errV1Row      = errors.New("invalid mobile message record")
	errV1BinNet   = errors.New("missing or invalid mobile attachment data")
)

type v1Database struct {
	path  string
	owner model.ID // format 1 only: g<plain group ID> or u<plain peer ID>
}

func v1Owner(name string) (model.ID, bool) {
	base, ok := strings.CutSuffix(name, ".db")
	if !ok {
		return "", false
	}
	raw, group := strings.CutPrefix(base, "group_")
	if !validID(model.ID(raw)) {
		return "", false
	}
	if group {
		return model.ID("g" + raw), true
	}
	return model.ID("u" + raw), true
}

func v1Databases(ctx context.Context, root string, format int) ([]v1Database, error) {
	if ctx == nil || (format != 0 && format != 1) || !filepath.IsAbs(root) || filepath.Clean(root) != root ||
		strings.HasPrefix(root, "\\\\") || strings.HasPrefix(root, "//") {
		return nil, errV1Database
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Do not follow even a parent-directory symlink into a different tree.
	for path := root; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || (path != root && !info.IsDir()) {
			return nil, errV1Database
		}
		if path == filepath.Dir(path) {
			break
		}
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, errV1Database
	}
	if info.Mode().IsRegular() {
		var owner model.ID
		if format == 1 {
			var ok bool
			if owner, ok = v1Owner(info.Name()); !ok {
				return nil, errV1Database
			}
		}
		return []v1Database{{path: root, owner: owner}}, nil
	}
	if !info.IsDir() || format == 0 {
		return nil, errV1Database
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, errV1Database
	}
	defer dir.Close()
	var files []v1Database
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, err := dir.ReadDir(128)
		for _, item := range items {
			if item.Type()&os.ModeSymlink != 0 {
				return nil, errV1Database
			}
			if !strings.HasSuffix(item.Name(), ".db") {
				continue
			}
			id, ok := v1Owner(item.Name())
			if !ok || !item.Type().IsRegular() || len(files) >= inbox.MaxGroups {
				return nil, errV1Database
			}
			files = append(files, v1Database{path: filepath.Join(root, item.Name()), owner: id})
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errV1Database
		}
	}
	if len(files) == 0 {
		return nil, errV1Database
	}
	slices.SortFunc(files, func(a, b v1Database) int { return strings.Compare(a.owner.String(), b.owner.String()) })
	return files, nil
}

func v1DatabaseInfo(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 512 {
		return nil, errV1Database
	}
	// Immutable mode intentionally ignores journals. Never accept an output
	// still awaiting a checkpoint from the exporter.
	for _, suffix := range []string{"-wal", "-journal"} {
		st, e := os.Lstat(path + suffix)
		if e == nil && (!st.Mode().IsRegular() || st.Size() != 0) || e != nil && !os.IsNotExist(e) {
			return nil, errV1Database
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errV1Database
	}
	defer f.Close()
	openInfo, err := f.Stat()
	if err != nil || !os.SameFile(info, openInfo) {
		return nil, errV1Database
	}
	var head [100]byte
	if _, err := io.ReadFull(f, head[:]); err != nil || string(head[:16]) != "SQLite format 3\x00" {
		return nil, errV1Database
	}
	page := int64(binary.BigEndian.Uint16(head[16:]))
	if page == 1 {
		page = 65536
	}
	pages := int64(binary.BigEndian.Uint32(head[28:]))
	if page < 512 || page&(page-1) != 0 || info.Size()%page != 0 ||
		(pages > 0 && bytes.Equal(head[24:28], head[92:96]) && pages != info.Size()/page) {
		return nil, errV1Database
	}
	return openInfo, nil
}

// Table and column names below are fixed by the two desktop import formats.
// Reject views and virtual tables before querying any supplied data.
func v1Table(ctx context.Context, conn *sql.Conn, table string, required ...string) (map[string]bool, error) {
	var ddl string
	if err := conn.QueryRowContext(ctx, "SELECT sql FROM main.sqlite_schema WHERE type='table' AND name=? COLLATE NOCASE", table).Scan(&ddl); err != nil ||
		!strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddl)), "CREATE TABLE") {
		return nil, errV1Schema
	}
	rows, err := conn.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, errV1Schema
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil {
			return nil, errV1Schema
		}
		cols[strings.ToLower(name)] = true
	}
	for _, name := range required {
		if !cols[strings.ToLower(name)] {
			return nil, errV1Schema
		}
	}
	return cols, rows.Err()
}

type v1Tables struct {
	cols   map[string]bool
	owners map[model.ID]bool
}

func readV1Tables(ctx context.Context, conn *sql.Conn, file v1Database) (v1Tables, error) {
	var b v1Tables
	if file.owner != "" {
		cols, err := v1Table(ctx, conn, "ChatContent", "SenderId", "GlbMsgId", "CliMsgId", "MsgContent", "MsgType", "TimeStamp", "TTL", "MsgStatus", "BinNet")
		return v1Tables{cols: cols, owners: map[model.ID]bool{file.owner: true}}, err
	}
	if _, err := v1Table(ctx, conn, "threads", "ownerId", "ownerType", "ts"); err != nil {
		return b, err
	}
	cols, err := v1Table(ctx, conn, "chats", "sequenseId", "ownerId", "fromId", "userId", "globalMsgId", "cliMsgId", "msg", "attach", "type", "ts")
	if err != nil {
		return b, err
	}
	b.cols, b.owners = cols, make(map[model.ID]bool)
	rows, err := conn.QueryContext(ctx, "SELECT CAST(ownerId AS TEXT), ownerType FROM threads")
	if err != nil {
		return b, errV1Schema
	}
	defer rows.Close()
	for rows.Next() {
		var id model.ID
		var group int
		if rows.Scan(&id, &group) != nil || group < 0 || group > 1 {
			return b, errV1Row
		}
		if !validID(id) {
			continue
		}
		if group == 1 {
			id = "g" + id
		} else {
			id = "u" + id
		}
		b.owners[id] = true
		if len(b.owners) > inbox.MaxGroups {
			return b, errV1Database
		}
	}
	return b, rows.Err()
}

func visitV1Database(ctx context.Context, file v1Database, visit func(*sql.Conn, v1Tables) error) error {
	info, err := v1DatabaseInfo(file.path)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", sqliteReadOnlyDSN(file.path)+"&immutable=1&_pragma=trusted_schema(0)")
	if err != nil {
		return errV1Database
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return errV1Database
	}
	defer conn.Close()
	if _, err := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, v1BatchBytes); err != nil {
		return errV1Database
	}
	tables, err := readV1Tables(ctx, conn, file)
	if err != nil {
		return err
	}
	var check string
	if conn.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&check) != nil || check != "ok" {
		return errV1Database
	}
	if err := visit(conn, tables); err != nil {
		return err
	}
	after, err := os.Lstat(file.path)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return errV1Database
	}
	return ctx.Err()
}

func listV1Owners(ctx context.Context, root string, format int) ([]model.ID, error) {
	ids, _, err := inspectV1Owners(ctx, root, format, false)
	return ids, err
}

// An explicit backup_db.msg_total counts raw rows, including rows the PC
// does not display. Validate the complete export before the first commit.
func inspectV1Owners(ctx context.Context, root string, format int, verifyCount bool) (owners []model.ID, rawRows int, err error) {
	files, err := v1Databases(ctx, root, format)
	if err != nil {
		return nil, 0, err
	}
	for _, file := range files {
		err := visitV1Database(ctx, file, func(conn *sql.Conn, tables v1Tables) error {
			if verifyCount {
				query := "SELECT count(*) FROM main.chats NOT INDEXED"
				if format == 1 {
					query = "SELECT count(*) FROM main.ChatContent NOT INDEXED"
				}
				var n int
				if conn.QueryRowContext(ctx, query).Scan(&n) != nil || n < 0 || n > math.MaxInt-rawRows {
					return errV1Database
				}
				rawRows += n
			}
			for id := range tables.owners {
				owners = append(owners, id)
			}
			return nil
		})
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if err != nil {
			return nil, 0, err
		}
	}
	slices.Sort(owners)
	return owners, rawRows, nil
}

type v1Row struct {
	thread, sender model.ID
	global, client string
	name, text     string
	kind           model.MsgType
	at, ttl        int64
	meta           json.RawMessage
	e2ee           bool
}

func v1ChatQuery(cols map[string]bool) string {
	field := func(name, otherwise string) string {
		if cols[strings.ToLower(name)] {
			return "COALESCE(" + name + "," + otherwise + ")"
		}
		return otherwise
	}
	return "SELECT CAST(ownerId AS TEXT)," + field("ownerType", "-1") + ",CAST(userId AS TEXT),CAST(fromId AS TEXT)," + field("fromName", "''") +
		",COALESCE(globalMsgId,''),cliMsgId,COALESCE(msg,''),type,ts," + field("ttl", "0") + ",attach," + field("isE2EE", "0") +
		" FROM chats WHERE cliMsgId IS NOT NULL AND type NOT IN ('chat.webcontent','chat.livelocation','chat.video.live.msg')"
}

func (r *v1Row) scanChat(rows *sql.Rows, tables v1Tables, self model.ID) error {
	var owner, user model.ID
	var group, encrypted int
	var data []byte
	if err := rows.Scan(&owner, &group, &user, &r.sender, &r.name, &r.global, &r.client, &r.text,
		&r.kind, &r.at, &r.ttl, &data, &encrypted); err != nil {
		return errV1Row
	}
	if user != self {
		return ErrTransferAccountMismatch
	}
	u, g := model.ID("u"+owner.String()), model.ID("g"+owner.String())
	switch {
	case group == 1 && tables.owners[g], group == -1 && tables.owners[g] && !tables.owners[u]:
		r.thread = g
	case group == 0 && tables.owners[u], group == -1 && tables.owners[u] && !tables.owners[g]:
		r.thread = u
	case !tables.owners[g] && !tables.owners[u]:
		// The desktop imports only conversations present in threads.
		return nil
	default:
		return errV1Row
	}
	r.meta, r.e2ee = data, encrypted != 0
	return nil
}

func v1ContentQuery(cols map[string]bool) string {
	encrypted := "0"
	if cols["ise2ee"] {
		encrypted = "COALESCE(IsE2EE,0)"
	}
	return "SELECT CAST(SenderId AS TEXT),COALESCE(GlbMsgId,''),CliMsgId,COALESCE(MsgContent,''),MsgType,TimeStamp,COALESCE(TTL,0),BinNet," + encrypted +
		" FROM ChatContent WHERE MsgStatus>0 AND CliMsgId IS NOT NULL AND CliMsgId!=0 AND MsgType NOT IN (20,21,25,26,29,32,34,35,45,51,52)"
}

func (r *v1Row) scanContent(rows *sql.Rows, owner model.ID) error {
	var code, encrypted int32
	var data []byte
	if err := rows.Scan(&r.sender, &r.global, &r.client, &r.text, &code, &r.at, &r.ttl, &data, &encrypted); err != nil {
		return errV1Row
	}
	switch code {
	case 0, 2, 3, 4, 6, 10, 12, 15, 18, 19, 22, 23, 24, 31, 33, 36, 53:
		r.kind = Sync2MsgTypeToWire(code)
	default:
		return nil
	}
	r.thread, r.meta, r.e2ee = owner, data, encrypted != 0
	return nil
}

func readV1Rows(ctx context.Context, root string, format int, rawSelf model.ID,
	parseBinNet func(context.Context, [][]byte) ([]json.RawMessage, error), emit func([]TransferMessageEntry) error) error {
	if !validID(rawSelf) || emit == nil {
		return errV1Row
	}
	files, err := v1Databases(ctx, root, format)
	if err != nil {
		return err
	}
	for _, file := range files {
		err := visitV1Database(ctx, file, func(conn *sql.Conn, tables v1Tables) error {
			query := v1ContentQuery(tables.cols)
			if format == 0 {
				query = v1ChatQuery(tables.cols)
			}
			// Stream the original table. ORDER BY on an unindexed mobile DB
			// would materialize every blob; archive pages order by timestamp.
			rows, err := conn.QueryContext(ctx, query)
			if err != nil {
				return errV1Schema
			}
			defer rows.Close()
			batch := make([]v1Row, 0, v1RowsPerBatch)
			total := 0
			flush := func() error {
				if len(batch) == 0 {
					return ctx.Err()
				}
				err := emitV1Rows(ctx, batch, format, rawSelf, parseBinNet, emit)
				clear(batch)
				batch, total = batch[:0], 0
				return err
			}
			for rows.Next() {
				if err := ctx.Err(); err != nil {
					return err
				}
				var r v1Row
				if format == 0 {
					err = r.scanChat(rows, tables, rawSelf)
				} else {
					err = r.scanContent(rows, file.owner)
				}
				if err != nil {
					return err
				}
				if r.thread == "" || r.client == "" {
					continue
				}
				if r.ttl != 0 || r.e2ee {
					// No private content is needed to report a skipped row.
					r.text, r.name, r.meta = "", "", nil
				}
				if len(r.global) > 128 || len(r.client) > 128 || len(r.text) > inbox.MaxBody ||
					len(r.kind) > 128 || r.at <= 0 || !validID(r.sender) {
					return errV1Row
				}
				size := len(r.meta) + len(r.text) + len(r.name)
				if len(batch) == v1RowsPerBatch || total+size > v1BatchBytes {
					if err = flush(); err != nil {
						return err
					}
				}
				batch = append(batch, r)
				total += size
			}
			if err = rows.Err(); err != nil {
				return err
			}
			return flush()
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func emitV1Rows(ctx context.Context, batch []v1Row, format int, self model.ID,
	parseBinNet func(context.Context, [][]byte) ([]json.RawMessage, error), emit func([]TransferMessageEntry) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if format == 1 {
		var indexes []int
		var blobs [][]byte
		for i, row := range batch {
			if len(row.meta) != 0 && row.ttl == 0 && !row.e2ee {
				indexes = append(indexes, i)
				blobs = append(blobs, row.meta)
			}
			batch[i].meta = nil
		}
		if len(blobs) != 0 {
			if parseBinNet == nil {
				return errV1BinNet
			}
			decoded, err := parseBinNet(ctx, blobs)
			if err != nil {
				return err
			}
			if len(decoded) != len(indexes) {
				return errV1BinNet
			}
			for i, n := range indexes {
				data := bytes.TrimSpace(decoded[i])
				if len(data) == 0 || len(decoded[i]) > v1BatchBytes {
					return errV1BinNet
				}
				batch[n].meta = data
			}
		}
	}
	out := make([]TransferMessageEntry, 0, len(batch))
	for _, row := range batch {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The native reader reserves JSON null for one failed blob. Keep
		// its slot for accounting without forwarding any part of that row.
		if format == 1 && bytes.Equal(row.meta, []byte("null")) {
			out = append(out, TransferMessageEntry{skippedV1: true})
			continue
		}
		entry, err := row.entry(self)
		if err != nil {
			return err
		}
		out = append(out, entry)
	}
	return emit(out)
}

func (r *v1Row) entry(self model.ID) (TransferMessageEntry, error) {
	id := r.global
	if id == "" || id == "0" {
		id = r.client
	}
	if id == "" || id == "0" || r.kind == "" {
		return TransferMessageEntry{}, errV1Row
	}
	entry := TransferMessageEntry{ThreadID: r.thread, TTL: r.ttl, IsE2EE: r.e2ee}
	var m model.Message
	if r.ttl == 0 && !r.e2ee && len(bytes.TrimSpace(r.meta)) > 0 && !bytes.Equal(bytes.TrimSpace(r.meta), []byte("null")) {
		// Reuse the wire decoder for large numeric IDs, string timestamps,
		// mentions and quoted attachments. Keep attachment JSON lossless.
		var meta struct {
			Attach  json.RawMessage
			Attachs []json.RawMessage
			Quote   json.RawMessage
		}
		data := bytes.TrimSpace(r.meta)
		if data[0] == '"' {
			var nested string
			if json.Unmarshal(data, &nested) != nil {
				return entry, errV1BinNet
			}
			data = bytes.TrimSpace([]byte(nested))
		}
		if len(data) == 0 || data[0] != '{' || json.Unmarshal(data, &meta) != nil || json.Unmarshal(data, &m) != nil {
			return entry, errV1BinNet
		}
		if m.TTL != 0 || m.IsE2EE {
			entry.TTL, entry.IsE2EE = m.TTL, m.IsE2EE
		}
		// The wire model omits quote.ttl. Check the original before FromModel
		// builds a durable quote preview, independently of the reply's TTL.
		if m.Quote != nil && !v1PermanentQuote(meta.Quote) {
			m.Quote = nil
		}
		attach := meta.Attach
		if len(meta.Attachs) > 0 {
			switch r.kind {
			case model.MsgTypeOA:
				attach, _ = json.Marshal(meta.Attachs)
			case model.MsgTypeSticker:
				attach = meta.Attachs[0]
			default:
				attach = meta.Attachs[0]
				if bytes.Contains(attach, []byte("\"catId\"")) {
					var fields map[string]json.RawMessage
					if json.Unmarshal(attach, &fields) == nil {
						delete(fields, "catId")
						attach, _ = json.Marshal(fields)
					}
				}
			}
		}
		if r.kind == model.MsgTypeText && len(attach) > 0 {
			var rich struct{ Action string }
			if json.Unmarshal(attach, &rich) != nil || rich.Action != "rtf" {
				attach = nil
			}
		}
		// Only attach/attachs identify the mobile attachment. Any unrelated
		// content in the envelope must not override it in inbox.FromModel.
		m.RawContent, m.Attachment, m.Link = attach, nil, nil
	}
	if entry.TTL != 0 || entry.IsE2EE {
		entry.Message = inbox.Message{ID: id, At: r.at, ThreadID: r.thread.String(), Transient: true}
		return entry, nil
	}
	isSelf := r.sender == self
	m.MsgID, m.GlobalMsgID, m.CliMsgID = model.ID(id), model.ID(r.global), r.client
	m.MsgType, m.UIDFrom, m.SenderName = r.kind, r.sender, r.name
	m.TimestampMS, m.TTL, m.IsE2EE = r.at, entry.TTL, entry.IsE2EE
	m.Content = r.text
	// PC's V1 importer does not copy mobile MsgStatus to a delivery receipt.
	m.Status = 4 // MSG_READ describes this device's copy, not a peer receipt.
	if isSelf {
		m.Status = 2
	}
	msg := inbox.FromModel(m, r.thread, isSelf)
	if r.global != "0" {
		msg.GlobalID = r.global
	} else {
		msg.GlobalID = ""
	}
	if r.kind == model.MsgTypeUndo || r.kind == inbox.MsgTypeDelete || r.kind == inbox.MsgTypeDeleteAll {
		var undo struct{ GlobalMsgID model.ID }
		if json.Unmarshal(m.RawContent, &undo) == nil && undo.GlobalMsgID != "" && undo.GlobalMsgID != "0" && len(undo.GlobalMsgID) <= 128 {
			msg.ID = undo.GlobalMsgID.String()
			msg.GlobalID = msg.ID
		}
		msg.Recall()
	}
	entry.Message = msg
	return entry, nil
}

func v1PermanentQuote(raw json.RawMessage) bool {
	var quote struct{ TTL json.RawMessage }
	if json.Unmarshal(unwrapJSONQuoted(raw), &quote) != nil {
		return false
	}
	// A malformed or overflowing TTL must not make a temporary quote permanent.
	return len(quote.TTL) == 0 || bytes.Equal(quote.TTL, []byte("null")) ||
		bytes.Equal(unwrapJSONQuoted(quote.TTL), []byte("0"))
}
