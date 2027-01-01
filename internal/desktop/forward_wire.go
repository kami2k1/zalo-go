package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

// The renderer uses numeric MSGTYPE_FORWARD_* for /forward. The separate
// /mforward endpoint only accepts text, sticker and link, coded as strings.
func multiForwardCode(kind int, info object) (string, error) {
	switch kind {
	case forwardTypeText, 1:
		if len(info["message"]) != 0 {
			return "1", nil
		}
	case forwardTypeSticker, 2:
		if len(info["emoId"]) != 0 {
			return "2", nil
		}
	case forwardTypeLink, 3:
		if len(info["link"]) != 0 {
			return "3", nil
		}
	}
	return "", errors.New("invalid multi-forward payload")
}

func performTypedForward(ctx context.Context, c *zalo.Client, op *operation) (model.ID, error) {
	info := boardObject(json.RawMessage(op.forwardMsgInfo))
	if len(info) == 0 || op.id.IsEmpty() {
		return "", errors.New("missing forward data")
	}
	var raw json.RawMessage
	var err error
	switch {
	case len(op.forwardTargets) > 1:
		code, e := multiForwardCode(op.forwardMsgType, info)
		if e != nil {
			return "", e
		}
		targets := make([]any, 0, len(op.forwardTargets))
		for _, id := range op.forwardTargets {
			if op.direct {
				targets = append(targets, resolveDirectPeer(c, id).String())
			} else {
				targets = append(targets, id.StripGroupPrefix())
			}
		}
		if op.direct {
			raw, err = c.Message.MultiForward(ctx, zalo.MultiForwardReq{ToUIDs: targets, MsgType: code, MsgInfo: op.forwardMsgInfo, TTL: op.ttl})
		} else {
			raw, err = c.Group.MultiForward(ctx, zalo.GroupMultiForwardReq{Grids: targets, MsgType: code, MsgInfo: op.forwardMsgInfo, TTL: op.ttl})
		}
	case op.forwardMsgType == forwardTypeLink:
		return performForwardLink(ctx, c, op)
	case op.forwardMsgType == forwardTypeContact && info["oaShortLink"] != nil:
		uid := model.ID(field(info, "contactUid"))
		qr, short := field(info, "qrCodeUrl"), field(info, "oaShortLink")
		var sent *model.SendResult
		if op.direct {
			sent, err = c.Message.SendContact(ctx, zalo.SendContactReq{ToUID: resolveDirectPeer(c, op.id), ContactUID: uid,
				IsOA: true, OAShortLink: short, QRCodeURL: qr, TTL: op.ttl, ClientID: op.clientID})
		} else {
			sent, err = c.Group.SendContact(ctx, zalo.GroupContactReq{GroupID: op.id, ContactUID: uid,
				IsOA: true, OAShortLink: short, QRCodeURL: qr, TTL: op.ttl, ClientID: op.clientID})
		}
		if err != nil {
			return "", err
		}
		if sent == nil || sent.MsgID.IsEmpty() || sent.MsgID == "0" {
			return "", errors.New("missing OA card receipt")
		}
		op.clientID = sent.ClientID
		return sent.MsgID, nil
	case op.direct:
		raw, err = c.Message.Forward(ctx, zalo.ForwardReq{ToUID: resolveDirectPeer(c, op.id), MsgType: op.forwardMsgType,
			MsgInfo: op.forwardMsgInfo, TTL: op.ttl, ClientID: op.clientID})
	default:
		raw, err = c.Group.Forward(ctx, zalo.GroupForwardReq{GroupID: op.id, MsgType: op.forwardMsgType,
			MsgInfo: op.forwardMsgInfo, TTL: op.ttl, ClientID: op.clientID})
	}
	if err != nil {
		return "", err
	}
	return applyForwardReceiptFor(c, raw, op)
}

type forwardReceipt struct {
	MsgID    model.ID `json:"msgId"`
	ClientID model.ID `json:"clientId"`
	ToUID    model.ID `json:"toUid"`
	ToID     model.ID `json:"toId"`
	Grid     model.ID `json:"grid"`
}

func applyForwardReceipt(raw json.RawMessage, op *operation) (model.ID, error) {
	return applyForwardReceiptFor(nil, raw, op)
}

func applyForwardReceiptFor(c *zalo.Client, raw json.RawMessage, op *operation) (model.ID, error) {
	var res struct {
		forwardReceipt
		Success []forwardReceipt  `json:"success"`
		Failed  []json.RawMessage `json:"failed"`
	}
	if json.Unmarshal(decodeObject(raw), &res) != nil || len(res.Failed) > 0 {
		return "", errors.New("forward not fully acknowledged")
	}
	targets := op.forwardTargets
	if len(targets) == 0 {
		targets = []model.ID{op.id}
	}
	if res.Success == nil && len(targets) == 1 {
		res.Success = []forwardReceipt{res.forwardReceipt}
	}
	if len(res.Success) != len(targets) {
		return "", errors.New("incomplete forward receipt")
	}
	canonical := func(id model.ID) model.ID {
		if op.direct {
			return resolveDirectPeer(c, id)
		}
		return model.ID(id.StripGroupPrefix())
	}
	primary := canonical(op.id)
	expected := make(map[model.ID]bool, len(targets))
	for _, id := range targets {
		id = canonical(id)
		if id == "" || expected[id] {
			return "", errors.New("invalid forward recipients")
		}
		expected[id] = true
	}
	var sent forwardReceipt
	for _, r := range res.Success {
		if r.MsgID.IsEmpty() || r.MsgID == "0" {
			return "", errors.New("missing forward receipt")
		}
		if r.ToUID != "" && r.ToID != "" && canonical(r.ToUID) != canonical(r.ToID) {
			return "", errors.New("conflicting forward receipt")
		}
		to := r.ToUID
		if to == "" {
			to = r.ToID
		}
		if op.direct && r.Grid != "" || !op.direct && to != "" {
			return "", errors.New("wrong conversation type in forward receipt")
		}
		if !op.direct {
			to = r.Grid
		}
		if len(targets) == 1 && to == "" {
			to = primary
		}
		to = canonical(to)
		if !expected[to] {
			return "", errors.New("missing, duplicate or unexpected forward recipient")
		}
		delete(expected, to)
		if to == primary {
			sent = r
		}
	}
	if sent.MsgID.IsEmpty() || sent.MsgID == "0" {
		return "", errors.New("missing forward receipt")
	}
	if !sent.ClientID.IsEmpty() {
		op.clientID = sent.ClientID.String()
	}
	return sent.MsgID, nil
}

// Revalidate every destination at the queue boundary, including secondary
// recipients in a prepared multi-forward and retries from the outbox.
func (n *network) forwardDestinationsAllowed(op operation) bool {
	ids := op.forwardTargets
	if len(ids) == 0 {
		ids = []model.ID{op.id}
	}
	if len(ids) > n.c.ForwardConfig().MaxRecipients || ids[0] != op.id || groups == nil || n != online {
		return false
	}
	seen := make(map[model.ID]bool, len(ids))
	for _, id := range ids {
		i := callSlot(id)
		// The account's own cloud can be addressed before the directory
		// page that contains it has arrived. No other absent row is valid.
		if i < 0 {
			if id == "" || !op.direct || id != cloudOfMeThreadID(n.c) || hiddenChat(id) || n.isE2EE(id) {
				return false
			}
		} else if groups.rows[i].Direct != op.direct || !forwardRecipientAllowed(groups.rows[i]) || !sharingPeerAllowed(groups.rows[i], n.c.ForwardConfig()) {
			return false
		}
		key := model.ID(id.StripGroupPrefix())
		if op.direct {
			key = resolveDirectPeer(n.c, id)
		}
		if strings.TrimSpace(key.String()) == "" || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}
