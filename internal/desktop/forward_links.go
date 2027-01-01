package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The PC catalog creates link cards and opens SHARE_MSG_COMPOSE even when
// no chat is selected (compact-app-pc.pretty.js:636532-636581). Build the
// preview from the current product data without a request to a recipient.
func composedLink(raw, title, desc, thumb string, params map[string]any) (inbox.Message, bool) {
	u, ok := parseWebAddress(raw)
	if !ok || u.Scheme != "https" {
		return inbox.Message{}, false
	}
	if params == nil {
		params = make(map[string]any)
	}
	params["src"], params["mediaTitle"] = u.Hostname(), title
	media, err := json.Marshal(params)
	if err != nil {
		return inbox.Message{}, false
	}
	card, err := json.Marshal(map[string]any{"action": "recommened.link", "href": raw, "title": title,
		"description": desc, "thumb": sanitizePreviewThumb(thumb), "params": string(media)})
	if err != nil {
		return inbox.Message{}, false
	}
	m := inbox.Message{Text: raw, Extra: inbox.Extra{Type: model.MsgTypeLink, URL: raw, Payload: card}.Encode()}
	if m.Extra == "" || m.Details().PayloadOmitted {
		return inbox.Message{Plain: true, Text: raw}, true
	}
	return m, true
}

func openGroupLinkShare(row inbox.Row, raw string, back func()) {
	link, _, ok := parseZaloGroupInviteLink(raw)
	if !ok || row.ID == "" || row.Direct || row.Left {
		notice("Liên kết tham gia nhóm không còn khả dụng")
		return
	}
	title := "Chia sẻ link nhóm"
	if row.IsCommunity {
		title = "Chia sẻ link cộng đồng"
	}
	m, ok := composedLink(link, row.Name, "Mời bạn tham gia "+row.Name, row.Avatar, nil)
	if !ok {
		notice("Liên kết tham gia nhóm không hợp lệ")
		return
	}
	(&forwardDialog{src: row.ID, title: title, items: []inbox.Message{m}, kind: shareInvitation, back: back}).open()
}

func productShareMessage(req zalo.ProductReq, path string) (inbox.Message, bool) {
	if strings.TrimSpace(req.ProductID) == "" || strings.TrimSpace(req.ProductName) == "" {
		return inbox.Message{}, false
	}
	raw := productShareLink(req.ProductID, path)
	var params map[string]any
	if json.Unmarshal(buildProductCardPayload(req, raw), &params) != nil {
		return inbox.Message{}, false
	}
	thumb, _ := params["thumb"].(string)
	desc := formatProductPrice(req.Price, req.CurrencyUnit)
	if details := strings.TrimSpace(req.Description); details != "" {
		desc += " · " + details
	}
	return composedLink(raw, req.ProductName, desc, thumb, params)
}

func shareProductFrom(src model.ID, req zalo.ProductReq, path string, back func()) {
	m, ok := productShareMessage(req, path)
	if !ok {
		notice("Không tạo được liên kết sản phẩm")
		return
	}
	(&forwardDialog{src: src, kind: shareProduct, title: "Chia sẻ sản phẩm", items: []inbox.Message{m}, back: back}).open()
}

func shareProductToChat(req zalo.ProductReq, path string, back func()) {
	shareProductFrom("", req, path, back)
}

func shareCatalogToChat(cat catalogItem, link string, back func()) {
	m, ok := composedLink(link, cat.name, "", cat.photo, nil)
	if !ok {
		notice("Danh mục chưa có liên kết chia sẻ")
		return
	}
	(&forwardDialog{kind: shareCatalog, title: "Chia sẻ danh mục", items: []inbox.Message{m}, back: back}).open()
}

func (ws *catalogWorkspaceState) sharePickedProducts(catID string) {
	// A search can hide already checked products. Keep the same sort order
	// across the whole selection, including rows outside the current filter.
	view := *ws
	view.searchQuery = ""
	items := make([]inbox.Message, 0, len(ws.pickedIDs))
	ids := make(map[string]bool, len(ws.pickedIDs))
	for _, pr := range view.filteredSortedProducts() {
		if !ws.pickedIDs[pr.id] || ids[pr.id] {
			continue
		}
		req := zalo.ProductReq{ProductID: pr.id, CatalogID: catID, ProductName: pr.name, Price: pr.price, CurrencyUnit: pr.currency, Photos: []string{pr.photo}}
		m, ok := productShareMessage(req, pr.path)
		if !ok {
			notice("Không tạo được liên kết cho sản phẩm đã chọn")
			return
		}
		ids[pr.id] = true
		items = append(items, m)
	}
	if len(items) == 0 || len(items) != len(ws.pickedIDs) {
		notice("Danh sách sản phẩm đã thay đổi. Hãy chọn lại.")
		return
	}
	(&forwardDialog{kind: shareProduct, title: "Chia sẻ sản phẩm", items: items, onSuccess: func() {
		if cat, ok := ws.activeCatalog(); ok && cat.id == catID {
			for id := range ids {
				delete(ws.pickedIDs, id)
			}
		}
	}}).open()
}

// Preserve link metadata for retries in the same serialized field as other
// forwards. Single recipients use SendLink, as in the PC sendLinkMessage
// path. A multi-forward request uses the link fields directly.
type forwardLinkInfo struct {
	URL         string `json:"link"`
	Title       string `json:"linkTitle"`
	Description string `json:"linkDesc"`
	Thumbnail   string `json:"linkThumb"`
	Media       string `json:"extData,omitempty"`
	Message     string `json:"message"`
	Type        int    `json:"linkType"`
}

func forwardLinkMedia(raw json.RawMessage) string {
	var card struct {
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(raw, &card) != nil || len(card.Params) == 0 {
		return ""
	}
	if card.Params[0] == '"' {
		var text string
		if json.Unmarshal(card.Params, &text) != nil {
			return ""
		}
		card.Params = []byte(text)
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(card.Params, &meta) != nil || meta == nil {
		return ""
	}
	// Only link presentation fields belong on a forwarded card.
	for key := range meta {
		switch key {
		case "src", "mediaTitle", "type", "tWidth", "tHeight", "tType", "product_id", "catalog_id",
			"product_name", "price", "description", "currency_unit", "product_photos":
		default:
			delete(meta, key)
		}
	}
	if len(meta) == 0 {
		return ""
	}
	b, _ := json.Marshal(meta)
	return string(b)
}

func performForwardLink(ctx context.Context, c *zalo.Client, op *operation) (model.ID, error) {
	var info forwardLinkInfo
	if json.Unmarshal([]byte(op.forwardMsgInfo), &info) != nil || info.URL == "" {
		return "", errors.New("invalid link card")
	}
	id := op.id
	if op.direct {
		id = resolveDirectPeer(c, id)
	}
	meta := boardObject([]byte(info.Media))
	title := field(meta, "mediaTitle")
	if title == "" {
		title = info.Title
	}
	text := op.text
	if text == "" {
		text = info.Message
	}
	res, err := sendLinkWithText(ctx, zaloLinkService{c: c}, id, op.direct, outgoingLink{
		url: info.URL, title: title, description: info.Description, thumbnail: info.Thumbnail,
		source: field(meta, "src"), media: info.Media, text: text, clientID: op.clientID,
		ttl: op.ttl, linkType: int(boardNumber(meta, "type", int64(info.Type))),
	})
	if err != nil {
		return "", err
	}
	if res.ClientID != "" {
		op.clientID = res.ClientID
	}
	return res.MsgID, nil
}
