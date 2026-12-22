package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	catalogShareDomain    = "https://catalog.zalo.me"
	catalogShareSource    = "catalog.zalo.me"
	catalogNameMaxLen     = 36
	productNameMaxLen     = 120
	productDescMaxLen     = 3000
	productMaxPriceDigits = 9  // Zalo PC product_catalog.limit_price_num
	productMaxPhotos      = 10 // Business multi-photo cap (free fallback is 1 on server)
	catalogPageLimit      = 20
	productPageLimit      = 100
	defaultCurrencyUnit   = "₫"
)

var productCurrencyUnits = []string{"₫", "VND", "USD", "$"}

type catalogItem struct {
	id, name, photo, path string
	total                 string
	isDefault             bool
}

type catalogProductRow struct {
	id, name, price, currency, photo, path string
	createTime                             int64
}

type catalogProductDetail struct {
	req      zalo.ProductReq
	path     string
	complete bool
}

type catalogPicture struct {
	link string
	file *attachment
}

type productDraft struct {
	req    zalo.ProductReq
	photos []catalogPicture
	back   func()
}

func formatPriceDigits(price string) string {
	price = strings.TrimSpace(price)
	if price == "" || strings.Trim(price, "0123456789") != "" {
		return price
	}
	n := len(price)
	if n <= 3 {
		return price
	}
	var b strings.Builder
	b.Grow(n + (n-1)/3)
	rem := n % 3
	if rem == 0 {
		rem = 3
	}
	b.WriteString(price[:rem])
	for i := rem; i < n; i += 3 {
		b.WriteByte('.')
		b.WriteString(price[i : i+3])
	}
	return b.String()
}

func currencyOrDefault(unit string) string {
	unit = strings.TrimSpace(unit)
	if unit == "" {
		return defaultCurrencyUnit
	}
	return unit
}

func formatProductPrice(price, unit string) string {
	price = strings.TrimSpace(price)
	if price == "" {
		return "Liên hệ"
	}
	return strings.TrimSpace(formatPriceDigits(price) + " " + currencyOrDefault(unit))
}

func productPrice(m object) string {
	return formatProductPrice(field(m, "price"), field(m, "currency_unit", "currencyUnit", "currency"))
}

func productDescription(p zalo.ProductReq) string {
	price := formatProductPrice(p.Price, p.CurrencyUnit)
	return strings.TrimSpace(p.ProductName + "\n" + price + "\n" + p.Description)
}

func productShareLink(productID, sharePath string) string {
	sharePath = strings.TrimSpace(sharePath)
	if sharePath != "" {
		if u, ok := parseWebAddress(sharePath); ok && u.Scheme == "https" {
			return sharePath
		}
		if strings.HasPrefix(sharePath, "?") {
			return catalogShareDomain + "/" + sharePath
		}
		return catalogShareDomain + "/" + strings.TrimLeft(sharePath, "/")
	}
	productID = strings.TrimSpace(productID)
	if productID == "" {
		return ""
	}
	return catalogShareDomain + "/?pid=" + url.QueryEscape(productID)
}

func catalogShareLink(sharePath string) string {
	sharePath = strings.TrimSpace(sharePath)
	if sharePath == "" {
		return ""
	}
	if u, ok := parseWebAddress(sharePath); ok && u.Scheme == "https" {
		return sharePath
	}
	return catalogShareDomain + "/" + strings.TrimLeft(sharePath, "/")
}

func parseCatalogList(raw json.RawMessage) (items []catalogItem, hasMore bool, ok bool) {
	decoded := decodeObject(raw)
	if len(decoded) == 0 {
		return nil, false, false
	}
	root := boardObject(decoded)
	var arr []json.RawMessage
	recognized := false
	if json.Unmarshal(decoded, &arr) == nil {
		recognized = true
	} else if root != nil {
		for _, k := range []string{"items", "catalogs"} {
			if v, exists := root[k]; exists {
				if strings.TrimSpace(string(v)) == "null" {
					recognized = true
					break
				}
				if json.Unmarshal(decodeObject(v), &arr) == nil {
					recognized = true
					break
				}
			}
		}
	}
	if !recognized {
		return nil, false, false
	}
	rows := objects(raw, "items", "catalogs")
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		v := catalogItem{
			id:        field(r, "catalog_id", "id"),
			name:      field(r, "catalog_name", "name"),
			photo:     field(r, "catalog_photo", "catalogPhoto"),
			path:      field(r, "path"),
			total:     field(r, "totalProduct", "total_product", "totalItem", "total_item"),
			isDefault: cloudFlag(r["isDefault"]),
		}
		if v.id == "" || v.name == "" || seen[v.id] {
			continue
		}
		seen[v.id] = true
		items = append(items, v)
	}
	if root != nil {
		hasMore = cloudFlag(root["has_more"]) || cloudFlag(root["hasMore"])
	}
	return items, hasMore, true
}

func parseProductList(raw json.RawMessage) (items []catalogProductRow, hasMore bool, nextCursor int64, ok bool) {
	decoded := decodeObject(raw)
	if len(decoded) == 0 {
		return nil, false, -1, false
	}
	root := boardObject(decoded)
	var arr []json.RawMessage
	recognized := false
	if json.Unmarshal(decoded, &arr) == nil {
		recognized = true
	} else if root != nil {
		for _, k := range []string{"items", "products"} {
			if v, exists := root[k]; exists {
				if strings.TrimSpace(string(v)) == "null" {
					recognized = true
					break
				}
				if json.Unmarshal(decodeObject(v), &arr) == nil {
					recognized = true
					break
				}
			}
		}
	}
	if !recognized {
		return nil, false, -1, false
	}
	rows := objects(raw, "items", "products")
	nextCursor = -1
	if len(rows) > 0 {
		nextCursor = boardNumber(rows[0], "product_id", boardNumber(rows[0], "id", -1))
	}
	seen := make(map[string]bool, len(rows))
	for j := len(rows) - 1; j >= 0; j-- {
		row := rows[j]
		id := field(row, "product_id", "id")
		name := field(row, "product_name", "name")
		if id == "" || name == "" || seen[id] {
			continue
		}
		seen[id] = true
		item := catalogProductRow{
			id:         id,
			name:       name,
			price:      field(row, "price"),
			currency:   field(row, "currency_unit", "currencyUnit", "currency"),
			path:       field(row, "path"),
			createTime: boardNumber(row, "create_time", boardNumber(row, "created_time", boardNumber(row, "createTime", 0))),
		}
		var photos []string
		if json.Unmarshal(decodeObject(row["product_photos"]), &photos) == nil && len(photos) > 0 && mediaURL(photos[0]) {
			item.photo = photos[0]
		}
		items = append(items, item)
	}
	if root != nil {
		hasMore = cloudFlag(root["has_more"]) || cloudFlag(root["hasMore"])
	}
	return items, hasMore, nextCursor, true
}

func parseProductView(raw json.RawMessage, expectedID, expectedCatalogID string) (catalogProductDetail, error) {
	m := boardObject(decodeObject(raw))
	if m == nil {
		return catalogProductDetail{}, errors.New("invalid product response")
	}
	for _, wrapKey := range []string{"product", "item"} {
		if inner := boardObject(m[wrapKey]); inner != nil {
			m = inner
			break
		}
	}
	pid := field(m, "product_id", "id")
	name := field(m, "product_name", "name")
	if (expectedID != "" && pid != expectedID) || pid == "" || name == "" {
		return catalogProductDetail{}, errors.New("missing product identity")
	}
	cid := field(m, "catalog_id", "catalogId")
	if expectedCatalogID != "" && cid != "" && cid != expectedCatalogID {
		return catalogProductDetail{}, errors.New("product moved")
	}
	if cid == "" {
		cid = expectedCatalogID
	}
	createTime := boardNumber(m, "create_time", boardNumber(m, "created_time", boardNumber(m, "createTime", 0)))
	req := zalo.ProductReq{
		ProductID:    pid,
		CatalogID:    cid,
		ProductName:  name,
		Price:        field(m, "price"),
		CurrencyUnit: currencyOrDefault(field(m, "currency_unit", "currencyUnit", "currency")),
		Description:  field(m, "description", "desc"),
		CreateTime:   createTime,
	}
	photosOK := false
	rawPhotos := strings.TrimSpace(string(m["product_photos"]))
	if rawPhotos == "" || rawPhotos == "null" {
		req.Photos = []string{}
		photosOK = true
	} else if json.Unmarshal(decodeObject(m["product_photos"]), &req.Photos) == nil && req.Photos != nil {
		photosOK = true
	}
	complete := photosOK && req.CreateTime > 0 && req.CatalogID != ""
	return catalogProductDetail{
		req:      req,
		path:     field(m, "path"),
		complete: complete,
	}, nil
}

func catalogHome() { catalogPage(0) }

func registerCatalogAction(d *deskSheet, after func()) {
	businessWriteAction(
		d,
		"Kích hoạt Danh mục sản phẩm",
		"Đăng ký bật tính năng Danh mục sản phẩm trên tài khoản Zalo của bạn.",
		"Đã kích hoạt Danh mục sản phẩm",
		"Tính năng hiện đang không khả dụng, vui lòng thử lại sau.",
		func(ctx context.Context, c *zalo.Client) error {
			_, err := c.Catalog.RegisterCatalog(ctx)
			return err
		},
		after,
	)
}

func catalogPage(page int) {
	title := "Danh mục sản phẩm"
	if page > 0 {
		title = fmt.Sprintf("Danh mục sản phẩm · Trang %d", page+1)
	}
	d := newSheet(title, nil)
	d.hint, d.search, d.keepFirst = "Tìm trong trang", true, true
	again := func() { catalogPage(page) }
	d.add("outline-add-list", "Tạo danh mục", "Dành cho tài khoản được hỗ trợ", func() { editCatalog(catalogItem{}, again) })
	if page > 0 {
		d.add("caret-up", "Trang trước", "", func() { catalogPage(page - 1) })
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		raw, err := c.Catalog.ListCatalogs(ctx, zalo.CatalogListReq{Limit: catalogPageLimit, Page: page, LastProduct: -1})
		if err != nil {
			msg := businessErrorMessage(err, "Không tải được danh mục sản phẩm.")
			permErr := isBusinessPermissionError(err)
			return func() {
				if d != sheet {
					return
				}
				d.status = msg
				if permErr {
					d.add("outline-settings", "Kích hoạt Danh mục sản phẩm", "Thử đăng ký tính năng cho tài khoản Zalo Business", func() {
						registerCatalogAction(d, catalogHome)
					})
				}
			}, nil
		}
		items, more, ok := parseCatalogList(raw)
		if !ok {
			return func() {
				if d != sheet {
					return
				}
				d.status = "Dữ liệu danh mục không đúng định dạng."
			}, nil
		}
		return func() {
			if d != sheet {
				return
			}
			for _, v := range items {
				v := v
				sub := ""
				if v.total != "" {
					sub = v.total + " sản phẩm"
				}
				d.add("outline-text-file", v.name, sub, func() { productPage(v, 0, -1, again) })
				if mediaURL(v.photo) {
					d.rows[len(d.rows)-1].image = v.photo
				}
			}
			if more && len(items) > 0 {
				d.add("caret-down", "Trang sau", "", func() { catalogPage(page + 1) })
			}
			if len(items) == 0 {
				d.add("outline-info", "Chưa có danh mục", "Tạo danh mục để quản lý sản phẩm", nil)
				if page == 0 {
					d.add("outline-settings", "Kích hoạt Danh mục sản phẩm", "Đăng ký tính năng nếu tài khoản chưa kích hoạt", func() {
						registerCatalogAction(d, catalogHome)
					})
				}
			}
		}, nil
	})
}

func validateCatalogName(name string) (string, string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || !utf8.ValidString(trimmed) {
		return "", "Nhập tên danh mục"
	}
	if utf8.RuneCountInString(trimmed) > catalogNameMaxLen {
		return "", fmt.Sprintf("Tên danh mục tối đa %d ký tự", catalogNameMaxLen)
	}
	return trimmed, ""
}

func editCatalog(v catalogItem, back func()) {
	title := "Chỉnh sửa danh mục sản phẩm"
	okLabel := "Cập nhật"
	okNotice := "Đã cập nhật thông tin danh mục."
	errFallback := "Cập nhật danh mục không thành công, vui lòng thử lại."
	if v.id == "" {
		title = "Tạo danh mục sản phẩm"
		okLabel = "Tạo danh mục"
		okNotice = "Đã tạo danh mục."
		errFallback = "Tạo danh mục không thành công, vui lòng thử lại."
	}
	form(title, "Nhập tên danh mục", v.name, okLabel, back, func(name string) {
		trimmed, errMsg := validateCatalogName(name)
		if errMsg != "" {
			sheet.status = errMsg
			return
		}
		businessWriteAction(sheet, title, trimmed, okNotice, errFallback, func(ctx context.Context, c *zalo.Client) error {
			if v.id == "" {
				_, e := c.Catalog.CreateCatalog(ctx, trimmed, "")
				return e
			}
			_, e := c.Catalog.UpdateCatalog(ctx, v.id, trimmed, v.photo)
			return e
		}, catalogHome)
	})
}

func productPage(v catalogItem, page int, last int64, back func()) {
	productPageWithHistory(v, page, last, nil, back)
}

func productPageWithHistory(v catalogItem, page int, last int64, cursors []int64, back func()) {
	title := v.name
	if title == "" {
		title = "Sản phẩm của tôi"
	}
	if page > 0 {
		title = fmt.Sprintf("%s · Trang %d", title, page+1)
	}
	d := newSheet(title, back)
	d.hint, d.search, d.keepFirst = "Tìm kiếm", true, true
	again := func() { productPageWithHistory(v, page, last, cursors, back) }
	refresh := func() { productPageWithHistory(v, 0, -1, nil, back) }
	d.add("outline-add-list", "Thêm sản phẩm", "", func() {
		p := &productDraft{
			req:  zalo.ProductReq{CatalogID: v.id, CurrencyUnit: defaultCurrencyUnit},
			back: refresh,
		}
		p.show()
	})
	if page == 0 {
		if link := catalogShareLink(v.path); link != "" {
			d.add("outline-share", "Chia sẻ danh mục", link, func() {
				x := newSheet("Chia sẻ danh mục", again)
				x.add("outline-copy", "Copy link", link, func() {
					if copyText(link) {
						notice("Đã sao chép")
					}
				})
				x.add("outline-share", "Gửi đến bạn bè", v.name, func() {
					shareCatalogToChat(v, link, again)
				})
			})
		}
		d.add("edit-name", "Đổi tên danh mục", "", func() { editCatalog(v, again) })
		d.remove("Xóa danh mục", func() {
			businessWriteAction(
				d,
				"Xóa danh mục",
				fmt.Sprintf("Xóa danh mục %s và các sản phẩm nằm trong danh mục?", v.name),
				"Đã xóa danh mục.",
				"Xóa danh mục không thành công, vui lòng thử lại.",
				func(ctx context.Context, c *zalo.Client) error {
					_, e := c.Catalog.DeleteCatalog(ctx, v.id)
					return e
				},
				back,
			)
		})
	} else {
		if len(cursors) > 0 {
			prevLast := cursors[len(cursors)-1]
			prevHistory := slices.Clone(cursors[:len(cursors)-1])
			d.add("caret-up", "Trang trước", "", func() { productPageWithHistory(v, page-1, prevLast, prevHistory, back) })
		}
		d.add("caret-up", "Trang đầu", "", refresh)
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		raw, err := c.Catalog.ListProducts(ctx, zalo.ProductListReq{CatalogID: v.id, Page: page, LastProduct: last, Limit: productPageLimit})
		if err != nil {
			msg := businessErrorMessage(err, "Không tải được danh sách sản phẩm.")
			return func() {
				if d != sheet {
					return
				}
				d.status = msg
			}, nil
		}
		items, more, next, ok := parseProductList(raw)
		if !ok {
			return func() {
				if d != sheet {
					return
				}
				d.status = "Dữ liệu sản phẩm không đúng định dạng."
			}, nil
		}
		return func() {
			if d != sheet {
				return
			}
			if len(items) > 1 {
				d.add("outline-trash", "Chọn xóa nhiều sản phẩm", fmt.Sprintf("%d sản phẩm trong trang", len(items)), func() {
					multiDeleteProducts(v, items, refresh)
				})
			}
			for _, item := range items {
				item := item
				d.add("outline-text-file", item.name, formatProductPrice(item.price, item.currency), func() {
					viewProduct(v, item.id, again, refresh)
				})
				if mediaURL(item.photo) {
					d.rows[len(d.rows)-1].image = item.photo
				}
			}
			if len(items) == 0 {
				d.add("outline-info", "Hiện chưa có sản phẩm nào", "", nil)
			}
			if more && len(items) > 0 {
				if next > 0 && next != last {
					nextHistory := append(slices.Clone(cursors), last)
					d.add("caret-down", "Xem thêm sản phẩm", "", func() {
						productPageWithHistory(v, page+1, next, nextHistory, back)
					})
				} else {
					d.status = "Không xác định được trang tiếp theo"
				}
			}
		}, nil
	})
}

func multiDeleteProducts(v catalogItem, items []catalogProductRow, after func()) {
	d := newSheet("Xóa nhiều sản phẩm", after)
	d.hint, d.search, d.keepFirst, d.ok = "Tìm kiếm", true, true, "Xóa"
	d.setDangerPrimary(true)
	picked := make(map[string]bool, len(items))
	var redraw func()
	d.add("outline-add-list", "Chọn tất cả kết quả", "", func() {
		hits := slices.Clone(d.filtered())
		selectAll := slices.ContainsFunc(hits, func(n int) bool { return n > 0 && !picked[items[n-1].id] })
		for _, n := range hits {
			if n > 0 {
				picked[items[n-1].id] = selectAll
			}
		}
		redraw()
	})
	for _, item := range items {
		item := item
		d.addCheckbox("outline-text-file", item.name, formatProductPrice(item.price, item.currency), false, func() {
			picked[item.id] = !picked[item.id]
			redraw()
		})
	}
	redraw = func() {
		n := 0
		for j, item := range items {
			d.rows[j+1].checked = picked[item.id]
			if picked[item.id] {
				n++
			}
		}
		d.rows[0].detail = fmt.Sprintf("Đã chọn %d / %d sản phẩm", n, len(items))
		d.title = fmt.Sprintf("Xóa nhiều sản phẩm (%d)", n)
		d.status = ""
	}
	redraw()
	d.accept = func(string) {
		var ids []string
		for _, item := range items {
			if picked[item.id] {
				ids = append(ids, item.id)
			}
		}
		if len(ids) == 0 {
			d.status = "Chọn ít nhất một sản phẩm"
			return
		}
		businessWriteAction(
			d,
			"Xóa sản phẩm",
			fmt.Sprintf("Xóa %d sản phẩm?", len(ids)),
			fmt.Sprintf("Đã xóa %d sản phẩm.", len(ids)),
			"Xóa sản phẩm không thành công, vui lòng thử lại.",
			func(ctx context.Context, c *zalo.Client) error {
				_, err := c.Catalog.MultiDeleteProducts(ctx, ids, v.id)
				return err
			},
			after,
		)
	}
}

func populateProductDetailSheet(d *deskSheet, v catalogItem, detail catalogProductDetail, back, refresh func()) {
	req := detail.req
	d.title = req.ProductName
	body := productDescription(req)
	shareURL := productShareLink(req.ProductID, detail.path)
	d.add("outline-text-file", formatProductPrice(req.Price, req.CurrencyUnit), req.Description, func() {
		confirm("Chi tiết sản phẩm", body, nil)
	})
	if shareURL != "" {
		d.add("outline-share", "Gửi đến bạn bè", "Gửi thẻ sản phẩm vào cuộc trò chuyện", func() {
			shareProductToChat(req, detail.path, func() {
				viewProduct(v, req.ProductID, back, refresh)
			})
		})
		d.add("outline-copy", "Copy link", shareURL, func() {
			if copyText(shareURL) {
				notice("Đã sao chép")
			}
		})
	}
	d.add("outline-copy", "Sao chép thông tin", "", func() {
		if copyText(body) {
			notice("Đã sao chép")
		}
	})
	var photos []catalogPicture
	for j, link := range req.Photos {
		j, link := j, link
		photos = append(photos, catalogPicture{link: link})
		if !mediaURL(link) {
			continue
		}
		label := fmt.Sprintf("Ảnh %d", j+1)
		badge := ""
		if j == 0 {
			label = "Ảnh 1 · Ảnh bìa"
			badge = "Ảnh bìa"
		}
		d.rows = append(d.rows, sheetRow{
			title: label,
			image: link,
			badge: badge,
			pick:  func() { openPhoto(inbox.Message{Thumb: link, Text: req.ProductName}) },
		})
	}
	if detail.complete && v.id != "" {
		d.add("edit-name", "Chỉnh sửa sản phẩm", "", func() {
			p := &productDraft{req: req, photos: slices.Clone(photos), back: refresh}
			p.show()
		})
		d.remove("Xóa sản phẩm", func() {
			businessWriteAction(
				d,
				"Xóa sản phẩm",
				fmt.Sprintf("Xóa sản phẩm %s?", req.ProductName),
				"Đã xóa 1 sản phẩm.",
				"Xóa sản phẩm không thành công, vui lòng thử lại.",
				func(ctx context.Context, c *zalo.Client) error {
					_, e := c.Catalog.DeleteProduct(ctx, req.ProductID, req.CatalogID)
					return e
				},
				refresh,
			)
		})
	} else {
		d.add("outline-info", "Chỉ xem", "Dữ liệu sản phẩm chưa đầy đủ để chỉnh sửa", nil)
	}
}

func viewProduct(v catalogItem, id string, back, refresh func()) {
	d := newSheet("Chi tiết sản phẩm", back)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		raw, err := c.Catalog.ViewProduct(ctx, id, v.id)
		if err != nil {
			msg := businessErrorMessage(err, "Không tải được thông tin sản phẩm.")
			return func() {
				if d != sheet {
					return
				}
				d.status = msg
			}, nil
		}
		detail, err := parseProductView(raw, id, v.id)
		if err != nil {
			return func() {
				if d != sheet {
					return
				}
				d.status = "Sản phẩm không tồn tại hoặc dữ liệu không hợp lệ."
			}, nil
		}
		return func() {
			if d != sheet {
				return
			}
			populateProductDetailSheet(d, v, detail, back, refresh)
		}, nil
	})
}

// openProductCardFromChat is the F-049/F-111 hook for opening a product card
// clicked inside the chat timeline. It immediately opens the docked 344px
// right-panel PRODUCT_DETAIL view (rpProductDetail) with embedded fallback data,
// and refreshes fresh details from Zalo asynchronously when online.
func openProductCardFromChat(catalogID, productID string, fallback *inbox.ProductCard) {
	dismissSheet()
	req := zalo.ProductReq{
		ProductID:    strings.TrimSpace(productID),
		CatalogID:    strings.TrimSpace(catalogID),
		ProductName:  "Sản phẩm",
		CurrencyUnit: defaultCurrencyUnit,
	}
	sharePath := ""
	if fallback != nil {
		if fallback.ProductID != "" {
			req.ProductID = fallback.ProductID.String()
		}
		if fallback.CatalogID != "" {
			req.CatalogID = fallback.CatalogID.String()
		}
		if fallback.Title != "" {
			req.ProductName = fallback.Title
		}
		req.Price = fallback.Price
		req.CurrencyUnit = currencyOrDefault(fallback.Currency)
		req.Description = fallback.Description
		req.Photos = slices.Clone(fallback.Photos)
		sharePath = fallback.URL
	}
	initial := catalogProductDetail{req: req, path: sharePath, complete: false}
	infoOpen = true
	openRightPanelProductDetail(&initial)
	if online == nil || online.c == nil || strings.TrimSpace(productID) == "" {
		wakeUI()
		return
	}
	ch := make(chan catalogProductDetailResult, 1)
	catalogWS.detailCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	cid := strings.TrimSpace(catalogID)
	pid := strings.TrimSpace(productID)
	wg := online.wg
	if wg != nil {
		wg.Add(1)
	}
	go func() {
		if wg != nil {
			defer wg.Done()
		}
		raw, err := c.Catalog.ViewProduct(ctx, pid, cid)
		if err != nil {
			msg := businessErrorMessage(err, "Không tải được thông tin mới nhất của sản phẩm.")
			ch <- catalogProductDetailResult{fallback: &initial, errMsg: msg}
			wakeUI()
			return
		}
		detail, err := parseProductView(raw, pid, cid)
		if err != nil {
			ch <- catalogProductDetailResult{fallback: &initial, errMsg: "Sản phẩm không tồn tại hoặc đã bị xóa."}
			wakeUI()
			return
		}
		ch <- catalogProductDetailResult{detail: &detail}
		wakeUI()
	}()
	wakeUI()
}

func buildProductCardPayload(req zalo.ProductReq, shareURL string) json.RawMessage {
	photos := make([]string, 0, len(req.Photos))
	for _, p := range req.Photos {
		if mediaURL(p) {
			photos = append(photos, p)
		}
	}
	thumb := ""
	if len(photos) > 0 {
		thumb = photos[0]
	}
	payload := map[string]any{
		"catalog_id":     req.CatalogID,
		"product_id":     req.ProductID,
		"product_name":   req.ProductName,
		"title":          req.ProductName,
		"price":          req.Price,
		"currency_unit":  currencyOrDefault(req.CurrencyUnit),
		"description":    req.Description,
		"product_photos": photos,
		"href":           shareURL,
		"thumb":          thumb,
		"src":            catalogShareSource,
	}
	raw, _ := json.Marshal(payload)
	return raw
}

func buildProductCardMessage(msgID model.ID, clientID string, selfID model.ID, req zalo.ProductReq, shareURL string, atMS int64) model.Message {
	raw := buildProductCardPayload(req, shareURL)
	thumb := ""
	for _, p := range req.Photos {
		if mediaURL(p) {
			thumb = p
			break
		}
	}
	desc := formatProductPrice(req.Price, req.CurrencyUnit)
	if strings.TrimSpace(req.Description) != "" {
		desc += " · " + strings.TrimSpace(req.Description)
	}
	return model.Message{
		MsgID:       msgID,
		CliMsgID:    clientID,
		UIDFrom:     selfID,
		SenderName:  "Bạn",
		MsgType:     inbox.MsgTypeProduct,
		Content:     req.ProductName,
		RawContent:  raw,
		Link:        &model.LinkCard{URL: shareURL, Title: req.ProductName, Description: desc, ThumbURL: thumb, Src: catalogShareSource},
		TimestampMS: atMS,
	}
}

func sendProductCard(ctx context.Context, c *zalo.Client, store *inbox.Store, target inbox.Row, req zalo.ProductReq, sharePath string) (*model.SendResult, error) {
	if c == nil {
		return nil, errors.New("zalo: client is unavailable")
	}
	if strings.TrimSpace(req.ProductID) == "" || strings.TrimSpace(req.ProductName) == "" {
		return nil, errors.New("missing product identity")
	}
	shareURL := productShareLink(req.ProductID, sharePath)
	if _, ok := parseWebAddress(shareURL); !ok {
		return nil, errors.New("invalid product share URL")
	}
	if !target.Direct && store != nil && store.Left(target.ID) {
		return nil, errors.New("left group")
	}
	photos := make([]string, 0, len(req.Photos))
	for _, link := range req.Photos {
		if mediaURL(link) {
			photos = append(photos, link)
		}
	}
	thumb := ""
	if len(photos) > 0 {
		thumb = photos[0]
	}
	desc := formatProductPrice(req.Price, req.CurrencyUnit)
	if d := strings.TrimSpace(req.Description); d != "" {
		desc += " · " + d
	}
	media := map[string]any{
		"catalog_id":     req.CatalogID,
		"product_id":     req.ProductID,
		"product_name":   req.ProductName,
		"price":          req.Price,
		"currency_unit":  currencyOrDefault(req.CurrencyUnit),
		"description":    req.Description,
		"product_photos": photos,
		"src":            catalogShareSource,
		"mediaTitle":     req.ProductName,
	}
	var (
		res *model.SendResult
		err error
	)
	if target.Direct {
		toUID := model.ID(strings.TrimPrefix(target.ID.String(), "u"))
		res, err = c.Message.SendLink(ctx, zalo.SendLinkReq{
			ToUID:       toUID,
			URL:         shareURL,
			Title:       req.ProductName,
			Description: desc,
			Thumbnail:   thumb,
			Text:        shareURL,
			Source:      catalogShareSource,
			Media:       media,
		})
	} else {
		res, err = c.Group.SendLink(ctx, zalo.GroupLinkReq{
			GroupID:     target.ID,
			URL:         shareURL,
			Title:       req.ProductName,
			Description: desc,
			Thumbnail:   thumb,
			Text:        shareURL,
			Source:      catalogShareSource,
			Media:       media,
		})
	}
	if err != nil {
		return nil, err
	}
	if res == nil || res.MsgID.IsEmpty() {
		return nil, errors.New("product card receipt missing")
	}
	if store != nil {
		msg := buildProductCardMessage(res.MsgID, res.ClientID, c.SelfID(), req, shareURL, time.Now().UnixMilli())
		store.Echo(event.GroupMessage{GroupID: target.ID, IsSelf: true, Message: msg})
	}
	return res, nil
}

func shareTargetIndices() []int {
	if groups == nil || len(groups.rows) == 0 {
		return nil
	}
	order := make([]int, 0, len(groups.rows))
	added := make(map[int]bool, len(groups.rows))
	add := func(i int) {
		if i < 0 || i >= len(groups.rows) || added[i] {
			return
		}
		r := groups.rows[i]
		if r.Left || hiddenChat(r.ID) {
			return
		}
		added[i] = true
		order = append(order, i)
	}
	if selected >= 0 && selected < len(groups.rows) {
		add(selected)
	}
	if len(groups.order) > 0 {
		for _, i := range groups.order {
			add(i)
		}
	} else {
		for i := range groups.rows {
			add(i)
		}
	}
	return order
}

func shareProductToChat(req zalo.ProductReq, sharePath string, back func()) {
	d := newSheet("Gửi đến bạn bè", back)
	d.hint, d.search = "Tìm cuộc trò chuyện", true
	targets := shareTargetIndices()
	if len(targets) == 0 {
		d.add("outline-info", "Chưa có cuộc trò chuyện khả dụng", "", nil)
		return
	}
	shareURL := productShareLink(req.ProductID, sharePath)
	priceLine := formatProductPrice(req.Price, req.CurrencyUnit)
	for _, idx := range targets {
		idx := idx
		row := groups.rows[idx]
		name := row.Name
		if idx < len(people) && people[idx].name != "" {
			name = people[idx].name
		}
		sub := "Nhóm"
		if row.Direct {
			sub = "Trò chuyện cá nhân"
		}
		if idx == selected {
			sub += " · Đang mở"
		}
		d.add("tab-msg-act", name, sub, func() {
			body := fmt.Sprintf("Gửi thẻ sản phẩm tới %s?\n%s\n%s\n%s", name, req.ProductName, priceLine, shareURL)
			confirm("Gửi thẻ sản phẩm", body, func() {
				if sheet != d {
					return
				}
				store := groups.store
				d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					if _, err := sendProductCard(ctx, c, store, row, req, sharePath); err != nil {
						msg := businessErrorMessage(err, "Không gửi được thẻ sản phẩm.")
						return func() { d.status = msg }, nil
					}
					return func() {
						dismissSheet()
						if groups != nil && idx >= 0 && idx < len(groups.rows) && groups.rows[idx].ID == row.ID {
							focusConversation(idx)
							groups.latest()
						}
						notice("Đã gửi thẻ sản phẩm")
					}, nil
				})
			})
		})
	}
}

func shareCatalogToChat(v catalogItem, link string, back func()) {
	d := newSheet("Chia sẻ danh mục", back)
	d.hint, d.search = "Tìm cuộc trò chuyện", true
	targets := shareTargetIndices()
	if len(targets) == 0 {
		d.add("outline-info", "Chưa có cuộc trò chuyện khả dụng", "", nil)
		return
	}
	for _, idx := range targets {
		idx := idx
		row := groups.rows[idx]
		name := row.Name
		if idx < len(people) && people[idx].name != "" {
			name = people[idx].name
		}
		d.add("tab-msg-act", name, v.name, func() {
			confirm("Chia sẻ danh mục", fmt.Sprintf("Gửi danh mục %s tới %s?\n%s", v.name, name, link), func() {
				if sheet != d {
					return
				}
				store := groups.store
				d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					var (
						res *model.SendResult
						err error
					)
					if row.Direct {
						res, err = c.Message.SendLink(ctx, zalo.SendLinkReq{
							ToUID:     model.ID(strings.TrimPrefix(row.ID.String(), "u")),
							URL:       link,
							Title:     v.name,
							Thumbnail: v.photo,
							Text:      link,
							Source:    catalogShareSource,
						})
					} else {
						if store != nil && store.Left(row.ID) {
							return func() { d.status = "Bạn đã rời khỏi nhóm này." }, nil
						}
						res, err = c.Group.SendLink(ctx, zalo.GroupLinkReq{
							GroupID:   row.ID,
							URL:       link,
							Title:     v.name,
							Thumbnail: v.photo,
							Text:      link,
							Source:    catalogShareSource,
						})
					}
					if err != nil {
						msg := businessErrorMessage(err, "Không chia sẻ được danh mục.")
						return func() { d.status = msg }, nil
					}
					if res == nil || res.MsgID.IsEmpty() {
						return func() { d.status = "Chưa nhận được xác nhận gửi danh mục." }, nil
					}
					if store != nil {
						store.Echo(event.GroupMessage{
							GroupID: row.ID,
							IsSelf:  true,
							Message: model.Message{
								MsgID:       res.MsgID,
								CliMsgID:    res.ClientID,
								UIDFrom:     c.SelfID(),
								SenderName:  "Bạn",
								MsgType:     model.MsgTypeLink,
								Content:     v.name,
								Link:        &model.LinkCard{URL: link, Title: v.name, ThumbURL: v.photo, Src: catalogShareSource},
								TimestampMS: time.Now().UnixMilli(),
							},
						})
					}
					return func() {
						dismissSheet()
						if groups != nil && idx >= 0 && idx < len(groups.rows) && groups.rows[idx].ID == row.ID {
							focusConversation(idx)
							groups.latest()
						}
						notice("Đã chia sẻ danh mục")
					}, nil
				})
			})
		})
	}
}

func (p *productDraft) addPhoto(pic catalogPicture) error {
	if len(p.photos) >= productMaxPhotos {
		return fmt.Errorf("tối đa %d ảnh cho mỗi sản phẩm", productMaxPhotos)
	}
	if pic.file == nil && !mediaURL(pic.link) {
		return errors.New("ảnh sản phẩm không hợp lệ")
	}
	p.photos = append(p.photos, pic)
	return nil
}

func (p *productDraft) movePhoto(from, to int) bool {
	if from < 0 || from >= len(p.photos) || to < 0 || to >= len(p.photos) || from == to {
		return false
	}
	pic := p.photos[from]
	p.photos = slices.Delete(p.photos, from, from+1)
	p.photos = slices.Insert(p.photos, to, pic)
	return true
}

func (p *productDraft) movePhotoToFront(index int) bool {
	return p.movePhoto(index, 0)
}

func (p *productDraft) removePhoto(index int) bool {
	if index < 0 || index >= len(p.photos) {
		return false
	}
	p.photos = slices.Delete(p.photos, index, index+1)
	return true
}

func (p *productDraft) validate() string {
	p.req.ProductName = strings.TrimSpace(p.req.ProductName)
	if p.req.ProductName == "" || !utf8.ValidString(p.req.ProductName) {
		return "Nhập tên sản phẩm"
	}
	if utf8.RuneCountInString(p.req.ProductName) > productNameMaxLen {
		return fmt.Sprintf("Tên sản phẩm tối đa %d ký tự", productNameMaxLen)
	}
	p.req.Price = strings.TrimSpace(p.req.Price)
	if p.req.Price != "" {
		if strings.Trim(p.req.Price, "0123456789") != "" {
			return "Nhập giá bằng chữ số"
		}
		if len(p.req.Price) > productMaxPriceDigits {
			return fmt.Sprintf("Giá tối đa %d chữ số", productMaxPriceDigits)
		}
		if _, err := strconv.ParseUint(p.req.Price, 10, 63); err != nil {
			return "Giá không hợp lệ"
		}
	}
	p.req.CurrencyUnit = currencyOrDefault(p.req.CurrencyUnit)
	if utf8.RuneCountInString(p.req.CurrencyUnit) > 10 || !utf8.ValidString(p.req.CurrencyUnit) {
		return "Đơn vị tiền tệ không hợp lệ"
	}
	if utf8.RuneCountInString(p.req.Description) > productDescMaxLen {
		return fmt.Sprintf("Mô tả tối đa %d ký tự", productDescMaxLen)
	}
	if len(p.photos) == 0 {
		return "Thêm ít nhất một ảnh"
	}
	if len(p.photos) > productMaxPhotos {
		return fmt.Sprintf("Tối đa %d ảnh cho mỗi sản phẩm", productMaxPhotos)
	}
	return ""
}

func (p *productDraft) uploadAndSave(ctx context.Context, c *zalo.Client) error {
	req := p.req
	req.CurrencyUnit = currencyOrDefault(req.CurrencyUnit)
	photos := slices.Clone(p.photos)
	req.Photos = make([]string, 0, len(photos))
	for _, a := range photos {
		link := a.link
		if a.file != nil {
			var err error
			link, err = uploadCatalogPicture(ctx, c, a.file)
			if err != nil {
				return err
			}
		}
		if !mediaURL(link) {
			return errors.New("missing product photo")
		}
		req.Photos = append(req.Photos, link)
	}
	if req.ProductID == "" {
		_, err := c.Catalog.CreateProduct(ctx, req)
		return err
	}
	_, err := c.Catalog.UpdateProduct(ctx, req)
	return err
}

func (p *productDraft) chooseCurrency() {
	d := newSheet("Đơn vị tiền tệ", p.show)
	cur := currencyOrDefault(p.req.CurrencyUnit)
	for _, unit := range productCurrencyUnits {
		unit := unit
		d.addRadio(unit, "", unit == cur, func() {
			p.req.CurrencyUnit = unit
			p.show()
		})
	}
	d.add("edit-name", "Đơn vị khác…", cur, func() {
		form("Đơn vị tiền tệ", "Ví dụ ₫, VND, USD", cur, "Xong", p.chooseCurrency, func(text string) {
			text = strings.TrimSpace(text)
			if text == "" || utf8.RuneCountInString(text) > 10 || !utf8.ValidString(text) {
				sheet.status = "Nhập đơn vị tiền tệ từ 1 đến 10 ký tự"
				return
			}
			p.req.CurrencyUnit = text
			p.show()
		})
	})
}

func (p *productDraft) show() {
	title := "Tạo sản phẩm"
	okLabel := "Tạo"
	okNotice := "Đã tạo 1 sản phẩm."
	errFallback := "Tạo sản phẩm không thành công, vui lòng thử lại."
	if p.req.ProductID != "" {
		title = "Chỉnh sửa sản phẩm"
		okLabel = "Lưu"
		okNotice = "Đã cập nhật thông tin sản phẩm."
		errFallback = "Cập nhật sản phẩm không thành công, vui lòng thử lại."
	}
	p.req.CurrencyUnit = currencyOrDefault(p.req.CurrencyUnit)
	d := newSheet(title, p.back)
	d.add("edit-name", "Tên sản phẩm", p.req.ProductName, func() {
		form("Tên sản phẩm", "Nhập tên sản phẩm", p.req.ProductName, "Xong", p.show, func(text string) {
			trimmed := strings.TrimSpace(text)
			if trimmed == "" || !utf8.ValidString(trimmed) {
				sheet.status = "Nhập tên sản phẩm"
				return
			}
			if utf8.RuneCountInString(trimmed) > productNameMaxLen {
				sheet.status = fmt.Sprintf("Tên sản phẩm tối đa %d ký tự", productNameMaxLen)
				return
			}
			p.req.ProductName = trimmed
			p.show()
		})
	})
	priceDetail := formatProductPrice(p.req.Price, p.req.CurrencyUnit)
	d.add("edit-name", "Giá", priceDetail, func() {
		form("Giá", "Nhập giá (để trống = Liên hệ)", p.req.Price, "Xong", p.show, func(text string) {
			trimmed := strings.TrimSpace(text)
			if trimmed != "" {
				if strings.Trim(trimmed, "0123456789") != "" {
					sheet.status = "Nhập giá bằng chữ số"
					return
				}
				if len(trimmed) > productMaxPriceDigits {
					sheet.status = fmt.Sprintf("Giá tối đa %d chữ số", productMaxPriceDigits)
					return
				}
				if _, e := strconv.ParseUint(trimmed, 10, 63); e != nil {
					sheet.status = "Giá không hợp lệ"
					return
				}
			}
			p.req.Price = trimmed
			p.show()
		})
	})
	d.add("outline-settings", "Đơn vị tiền tệ", p.req.CurrencyUnit, func() { p.chooseCurrency() })
	d.add("edit-name", "Mô tả", p.req.Description, func() {
		form("Mô tả", "Nhập miêu tả", p.req.Description, "Xong", p.show, func(text string) {
			if utf8.RuneCountInString(text) > productDescMaxLen {
				sheet.status = fmt.Sprintf("Mô tả tối đa %d ký tự", productDescMaxLen)
				return
			}
			p.req.Description = text
			p.show()
		})
	})
	d.add(
		"chatbar-photo",
		fmt.Sprintf("Ảnh sản phẩm (%d/%d)", len(p.photos), productMaxPhotos),
		"Ảnh JPEG hoặc PNG, tối đa 8 MiB mỗi tệp",
		func() {
			if len(p.photos) >= productMaxPhotos {
				d.status = fmt.Sprintf("Tối đa %d ảnh cho mỗi sản phẩm", productMaxPhotos)
				return
			}
			path, e := chooseFile(true)
			if e != nil {
				d.status = "Không mở được hộp chọn tệp"
				return
			}
			if path == "" {
				return
			}
			f, e := inspectAttachment(path, true)
			if e != nil {
				d.status = "Kiểm tra định dạng và dung lượng ảnh"
				return
			}
			data, e := readCatalogPicture(f)
			if e != nil {
				d.status = "Chỉ hỗ trợ ảnh JPEG hoặc PNG hợp lệ"
				return
			}
			clear(data)
			if err := p.addPhoto(catalogPicture{file: f}); err != nil {
				d.status = friendlyErrorVN(err, "Không thể thêm ảnh sản phẩm")
				return
			}
			p.show()
		},
	)
	for j, a := range p.photos {
		j, a := j, a
		label := fmt.Sprintf("Ảnh %d", j+1)
		badge := ""
		if j == 0 {
			label = "Ảnh 1 · Ảnh bìa"
			badge = "Ảnh bìa"
		}
		sub := "Đã lưu trên tài khoản"
		if a.file != nil {
			sub = a.file.info.Name()
		}
		d.add("chatbar-photo", label, sub, func() { p.photo(j) })
		d.rows[len(d.rows)-1].badge = badge
		if mediaURL(a.link) {
			d.rows[len(d.rows)-1].image = a.link
		}
	}
	d.ok = okLabel
	d.accept = func(string) {
		if errMsg := p.validate(); errMsg != "" {
			d.status = errMsg
			return
		}
		var names []string
		for _, pic := range p.photos {
			if pic.file != nil {
				names = append(names, pic.file.info.Name())
			}
		}
		summary := productDescription(p.req) + fmt.Sprintf("\n\n%d ảnh", len(p.photos))
		if len(names) > 0 {
			summary += "\nẢnh mới sẽ được tải lên Zalo khi xác nhận.\n" + strings.Join(names, "\n")
		}
		confirm(title, summary, func() {
			if sheet != d {
				return
			}
			snapshot := &productDraft{
				req:    p.req,
				photos: slices.Clone(p.photos),
				back:   p.back,
			}
			d.asyncFor(true, 3*time.Minute, func(ctx context.Context, c *zalo.Client) (func(), error) {
				if err := snapshot.uploadAndSave(ctx, c); err != nil {
					msg := businessErrorMessage(err, errFallback)
					return func() { d.status = msg }, nil
				}
				return func() {
					if snapshot.back != nil {
						snapshot.back()
					} else {
						dismissSheet()
					}
					notice(okNotice)
				}, nil
			})
		})
	}
}

func (p *productDraft) photo(j int) {
	if j < 0 || j >= len(p.photos) {
		p.show()
		return
	}
	a := p.photos[j]
	title := fmt.Sprintf("Ảnh %d", j+1)
	if j == 0 {
		title = "Ảnh 1 · Ảnh bìa"
	}
	d := newSheet(title, p.show)
	if a.file != nil {
		if data, e := readCatalogPicture(a.file); e == nil {
			d.setImage(decodeViewerImage(data))
			clear(data)
		} else {
			d.status = "Tệp đã thay đổi"
		}
	} else if mediaURL(a.link) {
		d.add("chatbar-photo", "Xem ảnh", "", func() { openPhoto(inbox.Message{Thumb: a.link}) })
	}
	if j > 0 {
		d.add("outline-pin", "Đặt làm ảnh bìa", "Đưa lên vị trí đầu tiên", func() {
			p.movePhotoToFront(j)
			p.show()
		})
		d.add("caret-up", "Chuyển lên trên", "", func() {
			p.movePhoto(j, j-1)
			p.show()
		})
	}
	if j+1 < len(p.photos) {
		d.add("caret-down", "Chuyển xuống dưới", "", func() {
			p.movePhoto(j, j+1)
			p.show()
		})
	}
	d.remove("Bỏ ảnh khỏi sản phẩm", func() {
		p.removePhoto(j)
		p.show()
	})
}

func readCatalogPicture(f *attachment) ([]byte, error) {
	b, e := f.read()
	if e != nil {
		return nil, e
	}
	cfg, kind, e := image.DecodeConfig(bytes.NewReader(b))
	if e != nil || kind != "png" && kind != "jpeg" || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 24_000_000 {
		clear(b)
		return nil, errors.New("unsupported product image")
	}
	return b, nil
}

func extractUploadedPhotoURL(raw json.RawMessage) string {
	m := boardObject(decodeObject(raw))
	if m == nil {
		return ""
	}
	tryObj := func(obj object) string {
		if obj == nil {
			return ""
		}
		link := field(obj, "normalUrl", "normal_url", "url", "photoUrl", "hdUrl", "fileUrl", "link")
		if mediaURL(link) {
			return link
		}
		return ""
	}
	if link := tryObj(m); link != "" {
		return link
	}
	if fa := boardObject(m["fileAsync"]); fa != nil {
		if link := tryObj(fa); link != "" {
			return link
		}
	}
	if ur := boardObject(m["urlRes"]); ur != nil {
		if link := tryObj(ur); link != "" {
			return link
		}
		if fa := boardObject(ur["fileAsync"]); fa != nil {
			if link := tryObj(fa); link != "" {
				return link
			}
		}
	}
	return ""
}

func uploadCatalogPicture(ctx context.Context, c *zalo.Client, f *attachment) (string, error) {
	b, e := readCatalogPicture(f)
	if e != nil {
		return "", e
	}
	defer clear(b)
	raw, e := c.Catalog.UploadProductPhoto(ctx, f.info.Name(), b)
	if e != nil {
		return "", e
	}
	link := extractUploadedPhotoURL(raw)
	if link == "" {
		return "", errors.New("missing product image URL")
	}
	return link, nil
}

// ============================================================================
// Wave 5C: 2-Pane Product Catalog Workspace (CATALOG_TAB 344px +
// SHOW_CATALOG_VIEW 5-Col Sortable Table + Sticky Bulk Bar),
// CREATE_PRODUCT_POPUP Unified Form, 500x660 Composer CATALOG_LIST Picker &
// Unified Share-to-Conversation Modal
// ============================================================================

const (
	catalogSidebarW     = 344
	catalogPickerModalW = 500
	catalogPickerModalH = 660
	createProductModalW = 500
	createProductModalH = 560
	catalogShareModalW  = 440
	catalogShareModalH  = 500
	catalogEditorModalW = 420
	catalogEditorModalH = 220
)

type catalogSortCol int

const (
	catalogSortDate catalogSortCol = iota
	catalogSortName
	catalogSortPrice
)

type catalogHit struct {
	r       shellRect
	id      string
	onClick func(mx, my int)
}

func (h catalogHit) contains(x, y int) bool { return h.r.contains(x, y) }

type catalogListAsyncResult struct {
	items   []catalogItem
	hasMore bool
	permErr bool
	errMsg  string
}

type catalogProductsAsyncResult struct {
	catalogID string
	items     []catalogProductRow
	hasMore   bool
	nextCur   int64
	errMsg    string
}

type catalogProductDetailResult struct {
	detail   *catalogProductDetail
	fallback *catalogProductDetail
	errMsg   string
}

type catalogActionResult struct {
	notice      string
	errMsg      string
	reloadCats  bool
	reloadProds bool
	closeModal  bool
}

type catalogWorkspaceState struct {
	// Left sidebar CATALOG_TAB
	catalogs      []catalogItem
	selectedCatID string
	catsLoading   bool
	catsLoaded    bool
	catPermErr    bool
	catErrMsg     string
	catScrollY    int
	catContentH   int
	catViewH      int

	// Main canvas SHOW_CATALOG_VIEW
	products      []catalogProductRow
	prodsLoading  bool
	prodsErrMsg   string
	searchQuery   string
	searchPreedit string
	searchFocused bool
	searchRect    shellRect
	sortCol       catalogSortCol
	sortAsc       bool
	pickedIDs     map[string]bool
	shareDropOpen bool
	shareBtnRect  shellRect
	prodScrollY   int
	prodContentH  int
	prodViewH     int

	// Geometry & hit-testing
	bounds  shellRect
	hits    []catalogHit
	popHits []catalogHit
	hoverID string

	// Async channels
	catsCh   chan catalogListAsyncResult
	prodsCh  chan catalogProductsAsyncResult
	detailCh chan catalogProductDetailResult
	actionCh chan catalogActionResult
}

type catalogModalKind int

const (
	catModalNone catalogModalKind = iota
	catModalCreateCatalog
	catModalProductForm
	catModalComposerPicker
	catModalShareConv
)

type catalogModalState struct {
	kind       catalogModalKind
	bounds     shellRect
	hits       []catalogHit
	hoverID    string
	scrollY    int
	contentH   int
	viewH      int
	busy       bool
	errMsg     string
	activeFld  string
	preedit    string
	fieldRects map[string]shellRect

	// Create/Edit Catalog
	catEdit catalogItem

	// CREATE_PRODUCT_POPUP
	prodDraft *productDraft

	// 500x660 Composer CATALOG_LIST 2-Step Picker
	pickerStep    int // 0=catalog list, 1=product list
	pickerCat     catalogItem
	pickerProds   []catalogProductRow
	pickerLoading bool
	pickerSearch  string
	pickerPicked  map[string]bool
	pickerCh      chan catalogProductsAsyncResult

	// Share-to-Conversation Modal
	shareTitle   string
	shareIsCat   bool
	shareCat     catalogItem
	shareCatLink string
	shareProdReq zalo.ProductReq
	shareProdPth string
	shareSearch  string
}

var (
	catalogWS = &catalogWorkspaceState{
		sortCol:   catalogSortDate,
		pickedIDs: map[string]bool{},
	}
	catalogMod = &catalogModalState{
		fieldRects:   map[string]shellRect{},
		pickerPicked: map[string]bool{},
	}
)

// ============================================================================
// Cross-Wave Public Entrypoints (Contract with Wave 5A)
// ============================================================================

func openCatalogWorkspace() {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	catalogWS.shareDropOpen = false
	if switchMainNavTab != nil {
		switchMainNavTab("catalog")
	}
	catalogWS.loadCatalogs()
	wakeUI()
}

func openComposerCatalogPicker() {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	bizModals.kind = bizModalNone
	m := catalogMod
	m.kind = catModalComposerPicker
	m.pickerStep = 0
	m.pickerCat = catalogItem{}
	m.pickerProds = nil
	m.pickerSearch = ""
	m.pickerPicked = map[string]bool{}
	m.activeFld = ""
	m.preedit = ""
	m.errMsg = ""
	m.scrollY = 0
	if !catalogWS.catsLoaded || len(catalogWS.catalogs) == 0 {
		catalogWS.loadCatalogs()
	}
	wakeUI()
}

func catalogModalOpen() bool { return catalogMod.kind != catModalNone }

func closeCatalogModals() {
	catalogMod.kind = catModalNone
	catalogMod.hits = nil
	catalogMod.activeFld = ""
	catalogMod.preedit = ""
}

func (ws *catalogWorkspaceState) activeCatalog() (catalogItem, bool) {
	for _, c := range ws.catalogs {
		if c.id == ws.selectedCatID {
			return c, true
		}
	}
	if len(ws.catalogs) > 0 {
		return ws.catalogs[0], true
	}
	return catalogItem{}, false
}

func (ws *catalogWorkspaceState) loadCatalogs() {
	if online == nil || online.c == nil {
		ws.catsLoaded = true
		ws.catsLoading = false
		if len(ws.catalogs) == 0 {
			ws.catErrMsg = "Danh mục sản phẩm cần đăng nhập tài khoản Zalo"
		}
		return
	}
	ws.catsLoading = true
	ws.catErrMsg = ""
	ws.catPermErr = false
	ch := make(chan catalogListAsyncResult, 1)
	ws.catsCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		raw, err := c.Catalog.ListCatalogs(ctx, zalo.CatalogListReq{Limit: catalogPageLimit, Page: 0, LastProduct: -1})
		if err != nil {
			ch <- catalogListAsyncResult{
				permErr: isBusinessPermissionError(err),
				errMsg:  businessErrorMessage(err, "Không tải được danh mục sản phẩm."),
			}
			wakeUI()
			return
		}
		items, more, ok := parseCatalogList(raw)
		if !ok {
			ch <- catalogListAsyncResult{errMsg: "Dữ liệu danh mục không đúng định dạng."}
			wakeUI()
			return
		}
		ch <- catalogListAsyncResult{items: items, hasMore: more}
		wakeUI()
	}()
}

func (ws *catalogWorkspaceState) loadProducts(catalogID string) {
	if catalogID == "" {
		ws.products = nil
		return
	}
	ws.selectedCatID = catalogID
	ws.pickedIDs = map[string]bool{}
	ws.prodScrollY = 0
	if online == nil || online.c == nil {
		return
	}
	ws.prodsLoading = true
	ws.prodsErrMsg = ""
	ch := make(chan catalogProductsAsyncResult, 1)
	ws.prodsCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		raw, err := c.Catalog.ListProducts(ctx, zalo.ProductListReq{CatalogID: catalogID, Page: 0, LastProduct: -1, Limit: productPageLimit})
		if err != nil {
			ch <- catalogProductsAsyncResult{
				catalogID: catalogID,
				errMsg:    businessErrorMessage(err, "Không tải được danh sách sản phẩm."),
			}
			wakeUI()
			return
		}
		items, more, next, ok := parseProductList(raw)
		if !ok {
			ch <- catalogProductsAsyncResult{catalogID: catalogID, errMsg: "Dữ liệu sản phẩm không đúng định dạng."}
			wakeUI()
			return
		}
		ch <- catalogProductsAsyncResult{catalogID: catalogID, items: items, hasMore: more, nextCur: next}
		wakeUI()
	}()
}

func catalogWorkspacePoll() bool {
	changed := false
	ws := catalogWS
	if ws.catsCh != nil {
		select {
		case res := <-ws.catsCh:
			ws.catsCh = nil
			ws.catsLoading = false
			ws.catsLoaded = true
			ws.catPermErr = res.permErr
			ws.catErrMsg = res.errMsg
			if res.errMsg == "" {
				ws.catalogs = res.items
				if len(res.items) > 0 {
					found := slices.ContainsFunc(res.items, func(c catalogItem) bool { return c.id == ws.selectedCatID })
					if !found {
						ws.selectedCatID = res.items[0].id
					}
					ws.loadProducts(ws.selectedCatID)
				} else {
					ws.selectedCatID = ""
					ws.products = nil
				}
			}
			changed = true
		default:
		}
	}
	if ws.prodsCh != nil {
		select {
		case res := <-ws.prodsCh:
			ws.prodsCh = nil
			ws.prodsLoading = false
			if res.catalogID == ws.selectedCatID {
				ws.prodsErrMsg = res.errMsg
				if res.errMsg == "" {
					ws.products = res.items
				}
			}
			changed = true
		default:
		}
	}
	if ws.detailCh != nil {
		select {
		case res := <-ws.detailCh:
			ws.detailCh = nil
			if res.detail != nil {
				openRightPanelProductDetail(res.detail)
			} else if res.fallback != nil {
				openRightPanelProductDetail(res.fallback)
				if res.errMsg != "" {
					notice(res.errMsg)
				}
			} else if res.errMsg != "" {
				notice(res.errMsg)
			}
			changed = true
		default:
		}
	}
	if ws.actionCh != nil {
		select {
		case res := <-ws.actionCh:
			ws.actionCh = nil
			catalogMod.busy = false
			if res.errMsg != "" {
				catalogMod.errMsg = res.errMsg
				notice(res.errMsg)
			} else if res.notice != "" {
				notice(res.notice)
			}
			if res.closeModal {
				closeCatalogModals()
			}
			if res.reloadCats {
				ws.loadCatalogs()
			} else if res.reloadProds && ws.selectedCatID != "" {
				ws.loadProducts(ws.selectedCatID)
			}
			changed = true
		default:
		}
	}
	if catalogMod.pickerCh != nil {
		select {
		case res := <-catalogMod.pickerCh:
			catalogMod.pickerCh = nil
			catalogMod.pickerLoading = false
			if res.errMsg != "" {
				catalogMod.errMsg = res.errMsg
			} else {
				catalogMod.pickerProds = res.items
				catalogMod.errMsg = ""
			}
			changed = true
		default:
		}
	}
	if bizModalPoll() {
		changed = true
	}
	return changed
}

// ============================================================================
// Drawing Full-Width 2-Pane Catalog Workspace (CATALOG_TAB + SHOW_CATALOG_VIEW)
// ============================================================================

func (ws *catalogWorkspaceState) addHit(r shellRect, id string, fn func(mx, my int)) {
	ws.hits = append(ws.hits, catalogHit{r: r, id: id, onClick: fn})
}

func (ws *catalogWorkspaceState) filteredSortedProducts() []catalogProductRow {
	q := strings.ToLower(strings.TrimSpace(ws.searchQuery))
	out := make([]catalogProductRow, 0, len(ws.products))
	for _, it := range ws.products {
		if q != "" && !strings.Contains(strings.ToLower(it.name+" "+it.price), q) {
			continue
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool {
		var less bool
		switch ws.sortCol {
		case catalogSortName:
			less = strings.ToLower(out[i].name) < strings.ToLower(out[j].name)
		case catalogSortPrice:
			pi, _ := strconv.ParseInt(out[i].price, 10, 64)
			pj, _ := strconv.ParseInt(out[j].price, 10, 64)
			less = pi < pj
		default: // catalogSortDate
			less = out[i].createTime < out[j].createTime
		}
		if ws.sortAsc {
			return less
		}
		return !less
	})
	return out
}

func drawCatalogWorkspace(x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	ws := catalogWS
	ws.bounds = shellRect{X: x, Y: y, W: w, H: h}
	ws.hits = ws.hits[:0]
	ws.popHits = ws.popHits[:0]

	p := theme
	sideW := min(catalogSidebarW, max(220, w*36/100))
	if w >= 720 {
		sideW = catalogSidebarW
	}
	mainX := x + sideW
	mainW := max(0, w-sideW)

	// --- 1. Left 344px CATALOG_TAB Sidebar ---
	tdFill(x, y, sideW, h, p.bg)
	tdFill(x+sideW-1, y, 1, h, p.line)

	hdrH := 64
	tdIco("Catalog_24_Filled", x+24, y+hdrH/2, 22, p.accent)
	tdStr(x+42, y+hdrH/2, pcFont16, "Danh mục sản phẩm", p.fg, 1)

	closeR := shellRect{X: x + sideW - 36, Y: y + (hdrH-28)/2, W: 28, H: 28}
	if ws.hoverID == "cat:close" {
		tdBox(closeR.X, closeR.Y, closeR.W, closeR.H, 14, p.hover)
	}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	ws.addHit(closeR, "cat:close", func(int, int) {
		if switchMainNavTab != nil {
			switchMainNavTab("messages")
		}
	})
	tdFill(x, y+hdrH-1, sideW-1, 1, p.lightLine)

	// Add catalog button row
	addCatR := shellRect{X: x + 12, Y: y + hdrH + 10, W: sideW - 25, H: 36}
	addBg := p.btnTonal
	if ws.hoverID == "cat:add" {
		addBg = p.btnTonalHover
	}
	tdBox(addCatR.X, addCatR.Y, addCatR.W, addCatR.H, 6, addBg)
	tdIco("Plus_24_Line", addCatR.cx()-64, addCatR.cy(), 16, p.btnTonalFG)
	tdCenter(addCatR.cx()+8, addCatR.cy(), pcFontSmall, "Thêm danh mục", p.btnTonalFG, 1)
	ws.addHit(addCatR, "cat:add", func(int, int) {
		openCatalogEditModal(catalogItem{})
	})

	// Catalog list (between addCatR and bottom Hướng dẫn button)
	guideBarH := 52
	catListY := addCatR.bottom() + 10
	catListH := max(40, y+h-guideBarH-catListY)
	ws.catViewH = catListH
	tdClipPush(x, catListY, sideW-1, catListH)
	if len(ws.catalogs) == 0 {
		msg := "Chưa có danh mục"
		if ws.catsLoading {
			msg = "Đang tải danh mục..."
		} else if ws.catErrMsg != "" {
			msg = ws.catErrMsg
		}
		tdCenter(x+(sideW-1)/2, catListY+48, pcFontSmall, tdTrim(msg, sideW-28, pcFontSmall, 0), p.sub, 0)
		if ws.catPermErr {
			regR := shellRect{X: x + 24, Y: catListY + 72, W: sideW - 49, H: 34}
			tdBox(regR.X, regR.Y, regR.W, regR.H, 6, p.btnPrimary)
			tdCenter(regR.cx(), regR.cy(), pcFont12, "Kích hoạt Danh mục sản phẩm", p.btnPrimaryFG, 1)
			ws.addHit(clipRectY(regR, catListY, catListY+catListH), "cat:register", func(int, int) {
				ws.registerCatalog()
			})
		}
		ws.catContentH = 120
	} else {
		iy := catListY - ws.catScrollY
		for idx, cat := range ws.catalogs {
			cat := cat
			rrItem := shellRect{X: x + 8, Y: iy, W: sideW - 17, H: 56}
			id := fmt.Sprintf("cat:item:%d:%s", idx, cat.id)
			active := cat.id == ws.selectedCatID
			hovered := ws.hoverID == id || strings.HasPrefix(ws.hoverID, id+":")
			if rrItem.bottom() >= catListY && rrItem.Y < catListY+catListH {
				if active {
					tdBox(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 6, p.selected)
				} else if hovered {
					tdBox(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 6, p.hover)
				}
				tdBox(rrItem.X+10, rrItem.Y+10, 36, 36, 6, p.infoBg)
				if todoCanDraw() && mediaURL(cat.photo) {
					if tex := previewTexture(cat.photo); tex != nil {
						drawPreview(tex, rrItem.X+10, rrItem.Y+10, 36, 36)
					} else {
						tdIco("outline-product", rrItem.X+28, rrItem.Y+28, 18, p.accent)
					}
				} else {
					tdIco("outline-product", rrItem.X+28, rrItem.Y+28, 18, p.accent)
				}
				nameMaxW := rrItem.W - 64
				if hovered {
					nameMaxW = max(60, rrItem.W-120)
				}
				tdStr(rrItem.X+54, rrItem.Y+20, pcFontBody, tdTrim(cat.name, nameMaxW, pcFontBody, 1), p.fg, 1)
				sub := "0 sản phẩm"
				if cat.total != "" {
					sub = cat.total + " sản phẩm"
				}
				tdStr(rrItem.X+54, rrItem.Y+39, pcFont12, sub, p.sub, 0)

				ws.addHit(clipRectY(rrItem, catListY, catListY+catListH), id, func(int, int) {
					ws.loadProducts(cat.id)
				})
				if hovered {
					edR := shellRect{X: rrItem.right() - 56, Y: rrItem.Y + 16, W: 24, H: 24}
					dlR := shellRect{X: rrItem.right() - 28, Y: rrItem.Y + 16, W: 24, H: 24}
					tdIco("icon-outline-edit", edR.cx(), edR.cy(), 14, p.fg)
					tdIco("outline-trash", dlR.cx(), dlR.cy(), 14, p.err)
					ws.addHit(clipRectY(edR, catListY, catListY+catListH), id+":edit", func(int, int) { openCatalogEditModal(cat) })
					ws.addHit(clipRectY(dlR, catListY, catListY+catListH), id+":del", func(int, int) { ws.deleteCatalogConfirmed(cat) })
				}
			}
			iy += 60
		}
		ws.catContentH = len(ws.catalogs)*60 + 8
	}
	tdClipPop()

	// Bottom "Hướng dẫn" button (.catalog-sidebar-bt-tutorial — P5C-26)
	tdFill(x, y+h-guideBarH, sideW-1, 1, p.lightLine)
	guideR := shellRect{X: x + 12, Y: y + h - guideBarH + 10, W: sideW - 25, H: 32}
	if ws.hoverID == "cat:guide" {
		tdBox(guideR.X, guideR.Y, guideR.W, guideR.H, 6, p.hover)
	}
	tdIco("ChatHelp_24_Line", guideR.X+20, guideR.cy(), 16, p.accent)
	tdStr(guideR.X+36, guideR.cy(), pcFontSmall, "Hướng dẫn sử dụng Danh mục", p.accent, 1)
	ws.addHit(guideR, "cat:guide", func(int, int) {
		confirm("Hướng dẫn Danh mục sản phẩm", "Tạo danh mục để nhóm sản phẩm theo ngành hàng.\nThêm ảnh, giá bán và mô tả chi tiết, sau đó chia sẻ thẻ sản phẩm trực tiếp vào cuộc trò chuyện.", nil)
	})

	// --- 2. Right Main Canvas SHOW_CATALOG_VIEW ---
	tdFill(mainX, y, mainW, h, p.chat)
	tdFill(mainX, y, mainW, hdrH, p.bg)
	tdFill(mainX, y+hdrH-1, mainW, 1, p.line)

	activeCat, hasCat := ws.activeCatalog()
	catTitle := "Sản phẩm của tôi"
	if hasCat && activeCat.name != "" {
		catTitle = activeCat.name
	}
	tdStr(mainX+20, y+hdrH/2, pcFont18, tdTrim(catTitle, max(120, mainW-340), pcFont18, 1), p.fg, 1)

	if hasCat {
		addProdR := shellRect{X: mainX + mainW - 172, Y: y + (hdrH-34)/2, W: 156, H: 34}
		tdBox(addProdR.X, addProdR.Y, addProdR.W, addProdR.H, 6, p.btnPrimary)
		tdIco("Plus_24_Line", addProdR.X+18, addProdR.cy(), 15, p.btnPrimaryFG)
		tdStr(addProdR.X+32, addProdR.cy(), pcFont12, "Thêm sản phẩm mới", p.btnPrimaryFG, 1)
		ws.addHit(addProdR, "cat:addProd", func(int, int) {
			openCreateProductModal(&productDraft{
				req: zalo.ProductReq{CatalogID: activeCat.id, CurrencyUnit: defaultCurrencyUnit},
			})
		})

		shareR := shellRect{X: addProdR.X - 146, Y: y + (hdrH-34)/2, W: 136, H: 34}
		ws.shareBtnRect = shareR
		sBg := p.btnTonal
		if ws.hoverID == "cat:shareCat" || ws.shareDropOpen {
			sBg = p.btnTonalHover
		}
		tdBox(shareR.X, shareR.Y, shareR.W, shareR.H, 6, sBg)
		tdIco("outline-share", shareR.X+16, shareR.cy(), 14, p.btnTonalFG)
		tdStr(shareR.X+30, shareR.cy(), pcFont12, "Chia sẻ danh mục", p.btnTonalFG, 1)
		ws.addHit(shareR, "cat:shareCat", func(int, int) { ws.shareDropOpen = !ws.shareDropOpen })
	}

	// Search bar + 5-column table inside white card
	pad := 16
	cardX := mainX + pad
	cardY := y + hdrH + pad
	cardW := max(260, mainW-2*pad)
	bulkBarH := 0
	if len(ws.pickedIDs) > 0 {
		bulkBarH = 54
	}
	cardH := max(140, h-hdrH-2*pad-bulkBarH)
	tdBox(cardX, cardY, cardW, cardH, 8, p.bg)
	tdStroke(cardX, cardY, cardW, cardH, 8, p.borderSubtle)

	// Rounded search box (.catalog-main-view__search_box)
	sr := shellRect{X: cardX + 16, Y: cardY + 12, W: min(320, cardW-32), H: 34}
	ws.searchRect = sr
	tdBox(sr.X, sr.Y, sr.W, sr.H, 17, p.field)
	if ws.searchFocused {
		tdStroke(sr.X, sr.Y, sr.W, sr.H, 17, p.inputFocusBorder)
	}
	tdIco("Search_24_Line", sr.X+16, sr.cy(), 15, p.sub)
	sDisp := ws.searchQuery + ws.searchPreedit
	if sDisp == "" {
		tdStr(sr.X+32, sr.cy(), pcFontSmall, "Tìm kiếm sản phẩm...", p.soft, 0)
	} else {
		tdStr(sr.X+32, sr.cy(), pcFontSmall, tdTrim(sDisp, sr.W-48, pcFontSmall, 0), p.fg, 0)
	}
	ws.addHit(sr, "cat:search", func(int, int) { ws.searchFocused = true })

	// 5-Column Sortable Table Header
	// Checkbox (44) | Sản phẩm (flex, 56x56 thumb) | Ngày tạo (112) | Giá (130) | Thao tác (132)
	tblHdrY := cardY + 56
	tblHdrH := 40
	tdFill(cardX, tblHdrY, cardW, tblHdrH, p.surfaceOverlay)
	tdFill(cardX, tblHdrY+tblHdrH-1, cardW, 1, p.lightLine)

	prods := ws.filteredSortedProducts()
	colChkW := 42
	colActW := 124
	colPriceW := 122
	colDateW := 104
	colProdW := max(140, cardW-colChkW-colDateW-colPriceW-colActW)

	allChecked := len(prods) > 0 && len(ws.pickedIDs) >= len(prods)
	chkHdrR := shellRect{X: cardX + 8, Y: tblHdrY + 8, W: 28, H: 24}
	chkIc, chkClr := "sq-checkbox-unchecked", p.sub
	if allChecked {
		chkIc, chkClr = "sq-checkbox-checked", p.accent
	}
	tdIco(chkIc, chkHdrR.cx(), chkHdrR.cy(), 16, chkClr)
	ws.addHit(chkHdrR, "cat:selAll", func(int, int) {
		if allChecked {
			ws.pickedIDs = map[string]bool{}
		} else {
			for _, pr := range prods {
				ws.pickedIDs[pr.id] = true
			}
		}
	})

	drawCatSortHdr := func(col catalogSortCol, hx, hw int, label string, rightAlign bool) {
		hr := shellRect{X: hx, Y: tblHdrY, W: hw, H: tblHdrH}
		arr := ""
		clr := p.sub
		if ws.sortCol == col {
			clr = p.accent
			if ws.sortAsc {
				arr = " ▲"
			} else {
				arr = " ▼"
			}
		}
		if rightAlign {
			tdEnd(hr.right()-12, hr.cy(), pcFont12, label+arr, clr, 1)
		} else {
			tdStr(hr.X+8, hr.cy(), pcFont12, label+arr, clr, 1)
		}
		ws.addHit(hr, fmt.Sprintf("cat:sort:%d", col), func(int, int) {
			if ws.sortCol == col {
				ws.sortAsc = !ws.sortAsc
			} else {
				ws.sortCol = col
				ws.sortAsc = false
			}
		})
	}
	xProd := cardX + colChkW
	xDate := xProd + colProdW
	xPrice := xDate + colDateW
	xAct := xPrice + colPriceW
	drawCatSortHdr(catalogSortName, xProd, colProdW, "Sản phẩm", false)
	drawCatSortHdr(catalogSortDate, xDate, colDateW, "Ngày tạo", false)
	drawCatSortHdr(catalogSortPrice, xPrice, colPriceW, "Giá", true)
	tdCenter(xAct+colActW/2, tblHdrY+tblHdrH/2, pcFont12, "Thao tác", p.sub, 1)

	// Scrollable 72px Product Rows
	rowsY := tblHdrY + tblHdrH
	rowsH := max(40, cardY+cardH-rowsY)
	ws.prodViewH = rowsH
	tdClipPush(cardX, rowsY, cardW, rowsH)
	if len(prods) == 0 {
		msg := "Hiện chưa có sản phẩm nào trong danh mục này"
		if ws.prodsLoading {
			msg = "Đang tải sản phẩm..."
		} else if ws.prodsErrMsg != "" {
			msg = ws.prodsErrMsg
		}
		tdCenter(cardX+cardW/2, rowsY+64, pcFontSmall, msg, p.sub, 0)
		ws.prodContentH = 120
	} else {
		iy := rowsY - ws.prodScrollY
		for idx, pr := range prods {
			pr := pr
			rowR := shellRect{X: cardX, Y: iy, W: cardW, H: 72}
			id := fmt.Sprintf("prod:%d:%s", idx, pr.id)
			hovered := ws.hoverID == id || strings.HasPrefix(ws.hoverID, id+":")
			if rowR.bottom() >= rowsY && rowR.Y < rowsY+rowsH {
				bg := p.bg
				if ws.pickedIDs[pr.id] {
					bg = p.selected
				} else if hovered {
					bg = p.hover
				}
				tdFill(rowR.X+1, rowR.Y, rowR.W-2, rowR.H, bg)
				tdFill(rowR.X+12, rowR.bottom()-1, rowR.W-24, 1, p.lightLine)

				// Col 1: Checkbox
				ckR := shellRect{X: cardX + 8, Y: rowR.Y + 24, W: 28, H: 24}
				cIc, cClr := "sq-checkbox-unchecked", p.sub
				if ws.pickedIDs[pr.id] {
					cIc, cClr = "sq-checkbox-checked", p.accent
				}
				tdIco(cIc, ckR.cx(), ckR.cy(), 16, cClr)

				// Col 2: 56x56 square product thumbnail + name
				thR := shellRect{X: xProd + 8, Y: rowR.Y + 8, W: 56, H: 56}
				tdBox(thR.X, thR.Y, thR.W, thR.H, 6, p.tile)
				if todoCanDraw() && mediaURL(pr.photo) {
					if tex := previewTexture(pr.photo); tex != nil {
						drawPreview(tex, thR.X, thR.Y, thR.W, thR.H)
					} else {
						tdIco("outline-product", thR.cx(), thR.cy(), 22, p.sub)
					}
				} else {
					tdIco("outline-product", thR.cx(), thR.cy(), 22, p.sub)
				}
				tdStr(thR.right()+12, rowR.cy(), pcFontBody, tdTrim(pr.name, max(60, colProdW-80), pcFontBody, 1), p.fg, 1)

				// Col 3: Created Date
				dateStr := "—"
				if pr.createTime > 0 {
					dateStr = time.UnixMilli(pr.createTime).In(time.Local).Format("02/01/2006")
				}
				tdStr(xDate+8, rowR.cy(), pcFont12, dateStr, p.sub, 0)

				// Col 4: Price
				tdEnd(xPrice+colPriceW-12, rowR.cy(), pcFontSmall, formatProductPrice(pr.price, pr.currency), p.accent, 1)

				// Col 5: Hover Share / Edit / Delete
				shR := shellRect{X: xAct + 10, Y: rowR.Y + 22, W: 28, H: 28}
				edR := shellRect{X: xAct + 46, Y: rowR.Y + 22, W: 28, H: 28}
				dlR := shellRect{X: xAct + 82, Y: rowR.Y + 22, W: 28, H: 28}
				if hovered || !todoCanDraw() {
					if mHover := ws.hoverID; mHover == id+":share" {
						tdBox(shR.X, shR.Y, shR.W, shR.H, 14, p.btnTonal)
					} else if mHover == id+":edit" {
						tdBox(edR.X, edR.Y, edR.W, edR.H, 14, p.tileHover)
					} else if mHover == id+":del" {
						tdBox(dlR.X, dlR.Y, dlR.W, dlR.H, 14, p.btnDangerTonal)
					}
					tdIco("outline-share", shR.cx(), shR.cy(), 15, p.accent)
					tdIco("icon-outline-edit", edR.cx(), edR.cy(), 15, p.fg)
					tdIco("outline-trash", dlR.cx(), dlR.cy(), 15, p.err)
				}

				// Base row click -> open docked rpProductDetail
				ws.addHit(clipRectY(rowR, rowsY, rowsY+rowsH), id, func(int, int) {
					fb := &inbox.ProductCard{
						CatalogID: model.ID(activeCat.id),
						ProductID: model.ID(pr.id),
						Title:     pr.name,
						Price:     pr.price,
						Currency:  pr.currency,
						URL:       productShareLink(pr.id, pr.path),
					}
					if pr.photo != "" {
						fb.Photos = []string{pr.photo}
					}
					openProductCardFromChat(activeCat.id, pr.id, fb)
				})
				ws.addHit(clipRectY(ckR, rowsY, rowsY+rowsH), id+":chk", func(int, int) {
					if ws.pickedIDs[pr.id] {
						delete(ws.pickedIDs, pr.id)
					} else {
						ws.pickedIDs[pr.id] = true
					}
				})
				ws.addHit(clipRectY(shR, rowsY, rowsY+rowsH), id+":share", func(int, int) {
					req := zalo.ProductReq{
						ProductID:    pr.id,
						CatalogID:    activeCat.id,
						ProductName:  pr.name,
						Price:        pr.price,
						CurrencyUnit: currencyOrDefault(pr.currency),
					}
					if pr.photo != "" {
						req.Photos = []string{pr.photo}
					}
					openShareProductModal(req, pr.path)
				})
				ws.addHit(clipRectY(edR, rowsY, rowsY+rowsH), id+":edit", func(int, int) {
					req := zalo.ProductReq{
						ProductID:    pr.id,
						CatalogID:    activeCat.id,
						ProductName:  pr.name,
						Price:        pr.price,
						CurrencyUnit: currencyOrDefault(pr.currency),
						CreateTime:   pr.createTime,
					}
					var photos []catalogPicture
					if mediaURL(pr.photo) {
						photos = []catalogPicture{{link: pr.photo}}
					}
					openCreateProductModal(&productDraft{req: req, photos: photos})
				})
				ws.addHit(clipRectY(dlR, rowsY, rowsY+rowsH), id+":del", func(int, int) {
					ws.deleteSingleProductConfirmed(activeCat.id, pr)
				})
			}
			iy += 72
		}
		ws.prodContentH = len(prods)*72 + 12
	}
	tdClipPop()
	if ws.prodContentH > ws.prodViewH {
		tdScrollbar(cardX+cardW-7, rowsY+2, max(20, rowsH-4), ws.prodContentH, ws.prodViewH, ws.prodScrollY)
	}

	// Sticky Bulk Selection Bar (when len(pickedIDs) > 0)
	if len(ws.pickedIDs) > 0 {
		by := y + h - bulkBarH
		tdFill(mainX, by, mainW, bulkBarH, p.bg)
		tdFill(mainX, by, mainW, 1, p.line)
		tdStr(mainX+20, by+bulkBarH/2, pcFontBody, fmt.Sprintf("Đã chọn %d sản phẩm", len(ws.pickedIDs)), p.fg, 1)
		clrR := shellRect{X: mainX + mainW - 224, Y: by + 11, W: 84, H: 32}
		delR := shellRect{X: mainX + mainW - 132, Y: by + 11, W: 112, H: 32}
		tdBox(clrR.X, clrR.Y, clrR.W, clrR.H, 6, p.tile)
		tdCenter(clrR.cx(), clrR.cy(), pcFontSmall, "Bỏ chọn", p.fg, 1)
		tdBox(delR.X, delR.Y, delR.W, delR.H, 6, p.btnDanger)
		tdCenter(delR.cx(), delR.cy(), pcFontSmall, fmt.Sprintf("Xóa (%d)", len(ws.pickedIDs)), p.btnDangerFG, 1)
		ws.addHit(clrR, "cat:bulkClr", func(int, int) { ws.pickedIDs = map[string]bool{} })
		ws.addHit(delR, "cat:bulkDel", func(int, int) { ws.multiDeletePickedConfirmed(activeCat.id) })
	}

	// Anchored "Chia sẻ danh mục" Dropdown Popover
	if ws.shareDropOpen && hasCat {
		popW := 188
		popH := 84
		px := max(mainX+8, ws.shareBtnRect.right()-popW)
		py := ws.shareBtnRect.bottom() + 4
		tdShadow(px, py, popW, popH, 8, shadowOverlay)
		tdBox(px, py, popW, popH, 8, p.bg)
		tdStroke(px, py, popW, popH, 8, p.border)
		link := catalogShareLink(activeCat.path)
		r1 := shellRect{X: px + 6, Y: py + 6, W: popW - 12, H: 34}
		r2 := shellRect{X: px + 6, Y: py + 44, W: popW - 12, H: 34}
		if ws.hoverID == "cat:shCopy" {
			tdBox(r1.X, r1.Y, r1.W, r1.H, 4, p.hover)
		}
		if ws.hoverID == "cat:shSend" {
			tdBox(r2.X, r2.Y, r2.W, r2.H, 4, p.hover)
		}
		tdIco("outline-copy", r1.X+18, r1.cy(), 15, p.fg)
		tdStr(r1.X+34, r1.cy(), pcFontSmall, "Sao chép link", p.fg, 0)
		tdIco("outline-share", r2.X+18, r2.cy(), 15, p.accent)
		tdStr(r2.X+34, r2.cy(), pcFontSmall, "Chia sẻ hội thoại", p.fg, 0)
		ws.popHits = append(ws.popHits,
			catalogHit{r: r1, id: "cat:shCopy", onClick: func(int, int) {
				ws.shareDropOpen = false
				if link != "" && copyText(link) {
					notice("Đã sao chép liên kết danh mục")
				}
			}},
			catalogHit{r: r2, id: "cat:shSend", onClick: func(int, int) {
				ws.shareDropOpen = false
				openShareCatalogModal(activeCat, link)
			}},
		)
	}
}

func (ws *catalogWorkspaceState) registerCatalog() {
	if online == nil || online.c == nil {
		return
	}
	ch := make(chan catalogActionResult, 1)
	ws.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		if _, err := c.Catalog.RegisterCatalog(ctx); err != nil {
			ch <- catalogActionResult{errMsg: businessErrorMessage(err, "Tính năng hiện đang không khả dụng.")}
		} else {
			ch <- catalogActionResult{notice: "Đã kích hoạt Danh mục sản phẩm", reloadCats: true}
		}
		wakeUI()
	}()
}

func (ws *catalogWorkspaceState) deleteCatalogConfirmed(cat catalogItem) {
	confirm("Xóa danh mục", fmt.Sprintf("Xóa danh mục %s và toàn bộ sản phẩm bên trong?", cat.name), func() {
		if online == nil || online.c == nil {
			ws.catalogs = slices.DeleteFunc(ws.catalogs, func(v catalogItem) bool { return v.id == cat.id })
			notice("Đã xóa danh mục.")
			return
		}
		ch := make(chan catalogActionResult, 1)
		ws.actionCh = ch
		ctx := todoAsyncCtx()
		c := online.c
		go func() {
			if _, err := c.Catalog.DeleteCatalog(ctx, cat.id); err != nil {
				ch <- catalogActionResult{errMsg: businessErrorMessage(err, "Xóa danh mục không thành công.")}
			} else {
				ch <- catalogActionResult{notice: "Đã xóa danh mục.", reloadCats: true}
			}
			wakeUI()
		}()
	})
}

func (ws *catalogWorkspaceState) deleteSingleProductConfirmed(catID string, pr catalogProductRow) {
	confirm("Xóa sản phẩm", fmt.Sprintf("Xóa sản phẩm %s?", pr.name), func() {
		if online == nil || online.c == nil {
			ws.products = slices.DeleteFunc(ws.products, func(v catalogProductRow) bool { return v.id == pr.id })
			notice("Đã xóa 1 sản phẩm.")
			return
		}
		ch := make(chan catalogActionResult, 1)
		ws.actionCh = ch
		ctx := todoAsyncCtx()
		c := online.c
		go func() {
			if _, err := c.Catalog.DeleteProduct(ctx, pr.id, catID); err != nil {
				ch <- catalogActionResult{errMsg: businessErrorMessage(err, "Xóa sản phẩm không thành công.")}
			} else {
				ch <- catalogActionResult{notice: "Đã xóa 1 sản phẩm.", reloadProds: true}
			}
			wakeUI()
		}()
	})
}

func (ws *catalogWorkspaceState) multiDeletePickedConfirmed(catID string) {
	ids := make([]string, 0, len(ws.pickedIDs))
	for _, pr := range ws.products {
		if ws.pickedIDs[pr.id] {
			ids = append(ids, pr.id)
		}
	}
	if len(ids) == 0 {
		return
	}
	confirm("Xóa nhiều sản phẩm", fmt.Sprintf("Xóa %d sản phẩm đã chọn?", len(ids)), func() {
		if online == nil || online.c == nil {
			ws.products = slices.DeleteFunc(ws.products, func(v catalogProductRow) bool { return ws.pickedIDs[v.id] })
			ws.pickedIDs = map[string]bool{}
			notice(fmt.Sprintf("Đã xóa %d sản phẩm.", len(ids)))
			return
		}
		ch := make(chan catalogActionResult, 1)
		ws.actionCh = ch
		ctx := todoAsyncCtx()
		c := online.c
		go func() {
			if _, err := c.Catalog.MultiDeleteProducts(ctx, ids, catID); err != nil {
				ch <- catalogActionResult{errMsg: businessErrorMessage(err, "Xóa sản phẩm không thành công.")}
			} else {
				ch <- catalogActionResult{notice: fmt.Sprintf("Đã xóa %d sản phẩm.", len(ids)), reloadProds: true}
			}
			wakeUI()
		}()
	})
}

// --- Catalog Workspace Input Handlers ---

func catalogWorkspaceClick(x, y int) bool {
	ws := catalogWS
	if ws.shareDropOpen {
		for i := len(ws.popHits) - 1; i >= 0; i-- {
			if ws.popHits[i].contains(x, y) {
				if ws.popHits[i].onClick != nil {
					ws.popHits[i].onClick(x, y)
				}
				return true
			}
		}
		ws.shareDropOpen = false
		if ws.bounds.contains(x, y) {
			return true
		}
		return false
	}
	if !ws.bounds.contains(x, y) {
		ws.searchFocused = false
		return false
	}
	if !ws.searchRect.contains(x, y) {
		ws.searchFocused = false
	}
	for i := len(ws.hits) - 1; i >= 0; i-- {
		if ws.hits[i].contains(x, y) {
			if ws.hits[i].onClick != nil {
				ws.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func catalogWorkspaceWheel(x, y, dy int) bool {
	ws := catalogWS
	if !ws.bounds.contains(x, y) {
		return false
	}
	step := -dy * 36
	sideW := min(catalogSidebarW, max(220, ws.bounds.W*36/100))
	if ws.bounds.W >= 720 {
		sideW = catalogSidebarW
	}
	if x < ws.bounds.X+sideW {
		maxS := max(0, ws.catContentH-ws.catViewH)
		ws.catScrollY = max(0, min(maxS, ws.catScrollY+step))
	} else {
		maxS := max(0, ws.prodContentH-ws.prodViewH)
		ws.prodScrollY = max(0, min(maxS, ws.prodScrollY+step))
	}
	return true
}

func catalogWorkspaceHover(x, y int) bool {
	ws := catalogWS
	prev := ws.hoverID
	ws.hoverID = ""
	if ws.shareDropOpen {
		for i := len(ws.popHits) - 1; i >= 0; i-- {
			if ws.popHits[i].contains(x, y) {
				ws.hoverID = ws.popHits[i].id
				return ws.hoverID != prev
			}
		}
	}
	if ws.bounds.contains(x, y) {
		for i := len(ws.hits) - 1; i >= 0; i-- {
			if ws.hits[i].contains(x, y) {
				ws.hoverID = ws.hits[i].id
				break
			}
		}
	}
	return ws.hoverID != prev
}

func catalogWorkspaceKey(code int, mods uint16) bool {
	ws := catalogWS
	if code == 27 {
		if ws.shareDropOpen {
			ws.shareDropOpen = false
			return true
		}
		if ws.searchPreedit != "" {
			ws.searchPreedit = ""
			return true
		}
		if ws.searchFocused {
			ws.searchFocused = false
			return true
		}
		return false
	}
	if !ws.searchFocused {
		return false
	}
	ctrl := mods&0x00C0 != 0
	if code == 8 {
		ws.searchPreedit = ""
		ws.searchQuery = popLastRune(ws.searchQuery)
		return true
	}
	if ctrl && (code == 'v' || code == 'V') {
		ws.searchQuery += sanitizeSingleLine(clipboard())
		return true
	}
	return false
}

func catalogWorkspaceTextInput(text string) bool {
	if !catalogWS.searchFocused || text == "" {
		return false
	}
	catalogWS.searchPreedit = ""
	catalogWS.searchQuery += sanitizeSingleLine(text)
	return true
}

// ============================================================================
// Catalog Modals: Create/Edit Catalog, CREATE_PRODUCT_POPUP,
// 500x660 Composer CATALOG_LIST Picker & Unified Share-to-Conversation Modal
// ============================================================================

func openCatalogEditModal(cat catalogItem) {
	bizModals.kind = bizModalNone
	m := catalogMod
	m.kind = catModalCreateCatalog
	m.catEdit = cat
	m.activeFld = "catName"
	m.preedit = ""
	m.errMsg = ""
	wakeUI()
}

func openCreateProductModal(draft *productDraft) {
	bizModals.kind = bizModalNone
	if draft == nil {
		draft = &productDraft{req: zalo.ProductReq{CurrencyUnit: defaultCurrencyUnit}}
	}
	draft.req.CurrencyUnit = currencyOrDefault(draft.req.CurrencyUnit)
	m := catalogMod
	m.kind = catModalProductForm
	m.prodDraft = draft
	m.activeFld = "prodName"
	m.preedit = ""
	m.errMsg = ""
	m.scrollY = 0
	wakeUI()
}

func openShareProductModal(req zalo.ProductReq, path string) {
	bizModals.kind = bizModalNone
	m := catalogMod
	m.kind = catModalShareConv
	m.shareTitle = "Chia sẻ sản phẩm"
	m.shareIsCat = false
	m.shareProdReq = req
	m.shareProdPth = path
	m.shareSearch = ""
	m.activeFld = "shareSearch"
	m.preedit = ""
	m.errMsg = ""
	m.scrollY = 0
	wakeUI()
}

func openShareCatalogModal(cat catalogItem, link string) {
	bizModals.kind = bizModalNone
	m := catalogMod
	m.kind = catModalShareConv
	m.shareTitle = "Chia sẻ danh mục"
	m.shareIsCat = true
	m.shareCat = cat
	m.shareCatLink = link
	m.shareSearch = ""
	m.activeFld = "shareSearch"
	m.preedit = ""
	m.errMsg = ""
	m.scrollY = 0
	wakeUI()
}

func (m *catalogModalState) addHit(r shellRect, id string, fn func(mx, my int)) {
	m.hits = append(m.hits, catalogHit{r: r, id: id, onClick: fn})
}

func drawCatalogModals() {
	m := catalogMod
	m.hits = m.hits[:0]
	m.fieldRects = map[string]shellRect{}
	switch m.kind {
	case catModalCreateCatalog:
		drawCreateCatalogModal()
	case catModalProductForm:
		drawCreateProductModal()
	case catModalComposerPicker:
		drawComposerCatalogPickerModal()
	case catModalShareConv:
		drawCatalogShareModal()
	}
}

func drawCreateCatalogModal() {
	p := theme
	m := catalogMod
	mw, mh := min(catalogEditorModalW, W-32), catalogEditorModalH
	mx, my := (W-mw)/2, (H-mh)/2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}
	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	title := "Tạo danh mục sản phẩm"
	okLbl := "Tạo danh mục"
	if m.catEdit.id != "" {
		title = "Chỉnh sửa danh mục sản phẩm"
		okLbl = "Cập nhật"
	}
	tdStr(mx+16, my+24, pcFont16, title, p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "cm:close", func(int, int) { closeCatalogModals() })
	tdFill(mx, my+47, mw, 1, p.line)

	ix, iw := mx+16, mw-32
	tdStr(ix, my+68, pcFont12, "Tên danh mục *", p.sub, 1)
	tdEnd(ix+iw, my+68, 11, fmt.Sprintf("%d/%d", utf8.RuneCountInString(m.catEdit.name), catalogNameMaxLen), p.soft, 0)
	nr := shellRect{X: ix, Y: my + 82, W: iw, H: 36}
	m.fieldRects["catName"] = nr
	tdBox(nr.X, nr.Y, nr.W, nr.H, 4, p.inputOutlineBg)
	tdStroke(nr.X, nr.Y, nr.W, nr.H, 4, p.inputFocusBorder)
	disp := m.catEdit.name + m.preedit
	if disp == "" {
		tdStr(nr.X+10, nr.cy(), pcFontSmall, "Nhập tên danh mục...", p.soft, 0)
	} else {
		tdStr(nr.X+10, nr.cy(), pcFontSmall, disp, p.fg, 0)
	}
	m.addHit(nr, "cm:name", func(int, int) { m.activeFld = "catName" })
	if m.errMsg != "" {
		tdStr(ix, my+132, pcFont12, m.errMsg, p.err, 0)
	}

	fy := my + mh - 56
	tdFill(mx, fy, mw, 1, p.line)
	cancelR := shellRect{X: mx + mw - 210, Y: fy + 12, W: 76, H: 32}
	saveR := shellRect{X: mx + mw - 126, Y: fy + 12, W: 110, H: 32}
	tdBox(cancelR.X, cancelR.Y, cancelR.W, cancelR.H, 4, p.tile)
	tdCenter(cancelR.cx(), cancelR.cy(), pcFontBody, "Hủy", p.fg, 1)
	m.addHit(cancelR, "cm:cancel", func(int, int) { closeCatalogModals() })
	canSave := !m.busy && strings.TrimSpace(m.catEdit.name) != ""
	tdBox(saveR.X, saveR.Y, saveR.W, saveR.H, 4, socialPrimaryBtnBg(canSave))
	tdCenter(saveR.cx(), saveR.cy(), pcFontSmall, okLbl, socialPrimaryBtnFG(), 1)
	m.addHit(saveR, "cm:save", func(int, int) { m.submitCatalogEdit() })
}

func (m *catalogModalState) submitCatalogEdit() {
	trimmed, errMsg := validateCatalogName(m.catEdit.name)
	if errMsg != "" {
		m.errMsg = errMsg
		return
	}
	if online == nil || online.c == nil {
		if m.catEdit.id == "" {
			id := fmt.Sprintf("local-cat-%d", time.Now().UnixNano())
			catalogWS.catalogs = append([]catalogItem{{id: id, name: trimmed, total: "0"}}, catalogWS.catalogs...)
			catalogWS.selectedCatID = id
		} else {
			for i := range catalogWS.catalogs {
				if catalogWS.catalogs[i].id == m.catEdit.id {
					catalogWS.catalogs[i].name = trimmed
				}
			}
		}
		closeCatalogModals()
		notice("Đã lưu danh mục.")
		return
	}
	m.busy = true
	ch := make(chan catalogActionResult, 1)
	catalogWS.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	edit := m.catEdit
	go func() {
		var err error
		if edit.id == "" {
			_, err = c.Catalog.CreateCatalog(ctx, trimmed, "")
		} else {
			_, err = c.Catalog.UpdateCatalog(ctx, edit.id, trimmed, edit.photo)
		}
		if err != nil {
			ch <- catalogActionResult{errMsg: businessErrorMessage(err, "Không lưu được danh mục.")}
		} else {
			ch <- catalogActionResult{notice: "Đã lưu danh mục.", reloadCats: true, closeModal: true}
		}
		wakeUI()
	}()
}

// CREATE_PRODUCT_POPUP Unified Form Modal (name, price, currency pills, description, 5-photo grid)
func drawCreateProductModal() {
	p := theme
	m := catalogMod
	d := m.prodDraft
	if d == nil {
		return
	}
	mw := min(createProductModalW, max(360, W-32))
	mh := min(createProductModalH, max(420, H-32))
	mx, my := (W-mw)/2, (H-mh)/2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}
	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH, footH := 48, 56
	title := "Tạo sản phẩm mới"
	okLbl := "Tạo"
	if d.req.ProductID != "" {
		title = "Chỉnh sửa sản phẩm"
		okLbl = "Lưu"
	}
	tdStr(mx+16, my+hdrH/2, pcFont16, title, p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "cp:close", func(int, int) { closeCatalogModals() })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	bodyY := my + hdrH
	bodyH := mh - hdrH - footH
	m.viewH = bodyH
	tdClipPush(mx, bodyY, mw, bodyH)

	cy := bodyY + 14 - m.scrollY
	ix, iw := mx+16, mw-32
	if m.errMsg != "" {
		tdBox(ix, cy, iw, 28, 4, p.errBg)
		tdStr(ix+10, cy+14, pcFont12, tdTrim(m.errMsg, iw-20, pcFont12, 0), p.err, 0)
		cy += 36
	}

	// Tên sản phẩm
	tdStr(ix, cy+8, pcFont12, "Tên sản phẩm *", p.sub, 1)
	tdEnd(ix+iw, cy+8, 11, fmt.Sprintf("%d/%d", utf8.RuneCountInString(d.req.ProductName), productNameMaxLen), p.soft, 0)
	cy += 20
	nameR := shellRect{X: ix, Y: cy, W: iw, H: 36}
	m.fieldRects["prodName"] = nameR
	tdBox(nameR.X, nameR.Y, nameR.W, nameR.H, 4, p.inputOutlineBg)
	tdStroke(nameR.X, nameR.Y, nameR.W, nameR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.activeFld == "prodName"])
	nDisp := d.req.ProductName
	if m.activeFld == "prodName" {
		nDisp += m.preedit
	}
	if nDisp == "" {
		tdStr(nameR.X+10, nameR.cy(), pcFontSmall, "Nhập tên sản phẩm...", p.soft, 0)
	} else {
		tdStr(nameR.X+10, nameR.cy(), pcFontSmall, tdTrim(nDisp, nameR.W-20, pcFontSmall, 0), p.fg, 0)
	}
	m.addHit(clipRectY(nameR, bodyY, bodyY+bodyH), "cp:name", func(int, int) { m.activeFld = "prodName" })
	cy += 46

	// Giá + Currency pills
	tdStr(ix, cy+8, pcFont12, "Giá bán (để trống = Liên hệ)", p.sub, 1)
	cy += 20
	priceR := shellRect{X: ix, Y: cy, W: iw - 196, H: 36}
	m.fieldRects["prodPrice"] = priceR
	tdBox(priceR.X, priceR.Y, priceR.W, priceR.H, 4, p.inputOutlineBg)
	tdStroke(priceR.X, priceR.Y, priceR.W, priceR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.activeFld == "prodPrice"])
	pDisp := d.req.Price
	if m.activeFld == "prodPrice" {
		pDisp += m.preedit
	}
	if pDisp == "" {
		tdStr(priceR.X+10, priceR.cy(), pcFontSmall, "VD: 250000", p.soft, 0)
	} else {
		tdStr(priceR.X+10, priceR.cy(), pcFontSmall, pDisp, p.fg, 0)
	}
	m.addHit(clipRectY(priceR, bodyY, bodyY+bodyH), "cp:price", func(int, int) { m.activeFld = "prodPrice" })

	ux := priceR.right() + 8
	for _, u := range productCurrencyUnits {
		u := u
		uw := 42
		ur := shellRect{X: ux, Y: cy + 3, W: uw, H: 30}
		active := currencyOrDefault(d.req.CurrencyUnit) == u
		bg, fg := p.subtle, p.sub
		if active {
			bg, fg = p.btnTonal, p.accent
		}
		tdBox(ur.X, ur.Y, ur.W, ur.H, 4, bg)
		tdCenter(ur.cx(), ur.cy(), pcFont12, u, fg, 1)
		m.addHit(clipRectY(ur, bodyY, bodyY+bodyH), "cp:cur:"+u, func(int, int) { d.req.CurrencyUnit = u })
		ux += uw + 4
	}
	cy += 46

	// Mô tả
	tdStr(ix, cy+8, pcFont12, "Mô tả sản phẩm", p.sub, 1)
	tdEnd(ix+iw, cy+8, 11, fmt.Sprintf("%d/%d", utf8.RuneCountInString(d.req.Description), productDescMaxLen), p.soft, 0)
	cy += 20
	descR := shellRect{X: ix, Y: cy, W: iw, H: 84}
	m.fieldRects["prodDesc"] = descR
	tdBox(descR.X, descR.Y, descR.W, descR.H, 4, p.inputOutlineBg)
	tdStroke(descR.X, descR.Y, descR.W, descR.H, 4, map[bool]uint32{true: p.inputFocusBorder, false: p.border}[m.activeFld == "prodDesc"])
	dDisp := d.req.Description
	if m.activeFld == "prodDesc" {
		dDisp += m.preedit
	}
	if dDisp == "" {
		tdStr(descR.X+10, descR.Y+16, pcFontSmall, "Nhập mô tả chi tiết sản phẩm...", p.soft, 0)
	} else {
		lines := tdWrap(dDisp, descR.W-20, pcFontSmall, 0, 4)
		for i, ln := range lines {
			tdStr(descR.X+10, descR.Y+14+i*18, pcFontSmall, ln, p.fg, 0)
		}
	}
	m.addHit(clipRectY(descR, bodyY, bodyY+bodyH), "cp:desc", func(int, int) { m.activeFld = "prodDesc" })
	cy += 96

	// 5-Photo Thumbnail Grid
	tdStr(ix, cy+8, pcFont12, fmt.Sprintf("Ảnh sản phẩm (%d/%d) *", len(d.photos), productMaxPhotos), p.sub, 1)
	cy += 24
	tileSz := 76
	gap := 10
	px := ix
	for j, pic := range d.photos {
		j, pic := j, pic
		if px+tileSz > ix+iw {
			px = ix
			cy += tileSz + gap
		}
		tr := shellRect{X: px, Y: cy, W: tileSz, H: tileSz}
		tdBox(tr.X, tr.Y, tr.W, tr.H, 6, p.tile)
		if todoCanDraw() && mediaURL(pic.link) {
			if tex := previewTexture(pic.link); tex != nil {
				drawPreview(tex, tr.X, tr.Y, tr.W, tr.H)
			} else {
				tdIco("chatbar-photo", tr.cx(), tr.cy(), 22, p.sub)
			}
		} else {
			tdIco("chatbar-photo", tr.cx(), tr.cy(), 22, p.accent)
		}
		if j == 0 {
			tdBox(tr.X+4, tr.bottom()-18, 44, 14, 3, p.btnPrimary)
			tdCenter(tr.X+26, tr.bottom()-11, 9, "Ảnh bìa", white, 1)
		}
		rmR := shellRect{X: tr.right() - 18, Y: tr.Y + 2, W: 16, H: 16}
		tdCircle(rmR.X, rmR.Y, 16, p.toastBg)
		tdIco("Close_24_Line", rmR.cx(), rmR.cy(), 10, white)
		m.addHit(clipRectY(rmR, bodyY, bodyY+bodyH), fmt.Sprintf("cp:rmPh:%d", j), func(int, int) {
			d.removePhoto(j)
		})
		px += tileSz + gap
	}
	if len(d.photos) < productMaxPhotos {
		if px+tileSz > ix+iw {
			px = ix
			cy += tileSz + gap
		}
		addR := shellRect{X: px, Y: cy, W: tileSz, H: tileSz}
		tdBox(addR.X, addR.Y, addR.W, addR.H, 6, p.surfaceOverlay)
		tdStroke(addR.X, addR.Y, addR.W, addR.H, 6, p.border)
		tdIco("Plus_24_Line", addR.cx(), addR.cy()-8, 20, p.accent)
		tdCenter(addR.cx(), addR.cy()+16, 11, "Thêm ảnh", p.sub, 0)
		m.addHit(clipRectY(addR, bodyY, bodyY+bodyH), "cp:addPh", func(int, int) {
			path, err := chooseFile(true)
			if err != nil || path == "" {
				return
			}
			f, err := inspectAttachment(path, true)
			if err != nil {
				m.errMsg = "Kiểm tra định dạng và dung lượng ảnh"
				return
			}
			data, err := readCatalogPicture(f)
			if err != nil {
				m.errMsg = "Chỉ hỗ trợ ảnh JPEG hoặc PNG hợp lệ"
				return
			}
			clear(data)
			if err := d.addPhoto(catalogPicture{file: f}); err != nil {
				m.errMsg = friendlyErrorVN(err, "Không thể thêm ảnh sản phẩm")
			}
		})
	}
	cy += tileSz + 18

	m.contentH = (cy - (bodyY - m.scrollY)) + 10
	tdClipPop()
	if m.contentH > m.viewH {
		tdScrollbar(mx+mw-7, bodyY+4, max(20, bodyH-8), m.contentH, m.viewH, m.scrollY)
	}

	// Footer
	fy := my + mh - footH
	tdFill(mx, fy, mw, 1, p.line)
	cancelR := shellRect{X: mx + mw - 180, Y: fy + 12, W: 76, H: 32}
	saveR := shellRect{X: mx + mw - 96, Y: fy + 12, W: 80, H: 32}
	tdBox(cancelR.X, cancelR.Y, cancelR.W, cancelR.H, 4, p.tile)
	tdCenter(cancelR.cx(), cancelR.cy(), pcFontBody, "Hủy", p.fg, 1)
	m.addHit(cancelR, "cp:cancel", func(int, int) { closeCatalogModals() })
	canSave := !m.busy && strings.TrimSpace(d.req.ProductName) != "" && len(d.photos) > 0
	tdBox(saveR.X, saveR.Y, saveR.W, saveR.H, 4, socialPrimaryBtnBg(canSave))
	tdCenter(saveR.cx(), saveR.cy(), pcFontBody, okLbl, socialPrimaryBtnFG(), 1)
	m.addHit(saveR, "cp:save", func(int, int) { m.submitProductForm() })
}

func (m *catalogModalState) submitProductForm() {
	if m.busy || m.prodDraft == nil {
		return
	}
	if errMsg := m.prodDraft.validate(); errMsg != "" {
		m.errMsg = errMsg
		return
	}
	m.errMsg = ""
	if online == nil || online.c == nil {
		d := m.prodDraft
		pid := d.req.ProductID
		if pid == "" {
			pid = fmt.Sprintf("local-prod-%d", time.Now().UnixNano())
		}
		photo := ""
		if len(d.photos) > 0 {
			photo = d.photos[0].link
		}
		row := catalogProductRow{
			id:         pid,
			name:       d.req.ProductName,
			price:      d.req.Price,
			currency:   d.req.CurrencyUnit,
			photo:      photo,
			createTime: time.Now().UnixMilli(),
		}
		if d.req.ProductID == "" {
			catalogWS.products = append([]catalogProductRow{row}, catalogWS.products...)
		} else {
			for i := range catalogWS.products {
				if catalogWS.products[i].id == pid {
					catalogWS.products[i] = row
				}
			}
		}
		closeCatalogModals()
		notice("Đã lưu sản phẩm.")
		return
	}
	m.busy = true
	snap := &productDraft{req: m.prodDraft.req, photos: slices.Clone(m.prodDraft.photos)}
	ch := make(chan catalogActionResult, 1)
	catalogWS.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		if err := snap.uploadAndSave(ctx, c); err != nil {
			ch <- catalogActionResult{errMsg: businessErrorMessage(err, "Không lưu được sản phẩm.")}
		} else {
			ch <- catalogActionResult{notice: "Đã lưu sản phẩm.", reloadProds: true, closeModal: true}
		}
		wakeUI()
	}()
}

// 500x660 Composer CATALOG_LIST 2-Step Picker Modal (P5C-16)
func drawComposerCatalogPickerModal() {
	p := theme
	m := catalogMod
	mw := min(catalogPickerModalW, max(360, W-32))
	mh := min(catalogPickerModalH, max(420, H-32))
	mx, my := (W-mw)/2, (H-mh)/2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}
	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH, footH := 48, 56
	if m.pickerStep == 1 {
		backR := shellRect{X: mx + 10, Y: my + 10, W: 28, H: 28}
		tdIco("Chevron_Left_24_Line", backR.cx(), backR.cy(), 18, p.fg)
		m.addHit(backR, "pk:back", func(int, int) {
			m.pickerStep = 0
			m.pickerPicked = map[string]bool{}
			m.scrollY = 0
		})
		tdStr(mx+42, my+hdrH/2, pcFont16, tdTrim(m.pickerCat.name, mw-96, pcFont16, 1), p.fg, 1)
	} else {
		tdStr(mx+16, my+hdrH/2, pcFont16, "Chọn sản phẩm", p.fg, 1)
	}
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "pk:close", func(int, int) { closeCatalogModals() })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	bodyY := my + hdrH
	bodyH := mh - hdrH - footH
	if m.pickerStep == 0 {
		// Page 0: Catalog list (72px rows with cover thumb + product count)
		m.viewH = bodyH
		tdClipPush(mx, bodyY, mw, bodyH)
		if len(catalogWS.catalogs) == 0 {
			tdCenter(mx+mw/2, bodyY+90, pcFontBody, "Chưa có danh mục sản phẩm", p.sub, 0)
			m.contentH = 140
		} else {
			iy := bodyY + 8 - m.scrollY
			for idx, cat := range catalogWS.catalogs {
				cat := cat
				rrItem := shellRect{X: mx + 12, Y: iy, W: mw - 24, H: 72}
				id := fmt.Sprintf("pk:cat:%d:%s", idx, cat.id)
				if rrItem.bottom() >= bodyY && rrItem.Y < bodyY+bodyH {
					if m.hoverID == id {
						tdBox(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 6, p.hover)
					}
					tdBox(rrItem.X+10, rrItem.Y+8, 56, 56, 6, p.infoBg)
					if todoCanDraw() && mediaURL(cat.photo) {
						if tex := previewTexture(cat.photo); tex != nil {
							drawPreview(tex, rrItem.X+10, rrItem.Y+8, 56, 56)
						} else {
							tdIco("outline-product", rrItem.X+38, rrItem.Y+36, 22, p.accent)
						}
					} else {
						tdIco("outline-product", rrItem.X+38, rrItem.Y+36, 22, p.accent)
					}
					tdStr(rrItem.X+76, rrItem.Y+26, pcFontBody, tdTrim(cat.name, rrItem.W-116, pcFontBody, 1), p.fg, 1)
					sub := "0 sản phẩm"
					if cat.total != "" {
						sub = cat.total + " sản phẩm"
					}
					tdStr(rrItem.X+76, rrItem.Y+48, pcFont12, sub, p.sub, 0)
					tdIco("Chevron_Right_24_Line", rrItem.right()-20, rrItem.cy(), 16, p.sub)
					m.addHit(clipRectY(rrItem, bodyY, bodyY+bodyH), id, func(int, int) {
						m.openPickerCatalog(cat)
					})
				}
				iy += 76
			}
			m.contentH = len(catalogWS.catalogs)*76 + 16
		}
		tdClipPop()
	} else {
		// Page 1: Searchable product list with Select-All bar & 56x56 thumbnails
		sr := shellRect{X: mx + 16, Y: bodyY + 10, W: mw - 32, H: 34}
		m.fieldRects["pkSearch"] = sr
		tdBox(sr.X, sr.Y, sr.W, sr.H, 17, p.field)
		tdIco("Search_24_Line", sr.X+16, sr.cy(), 15, p.sub)
		sDisp := m.pickerSearch
		if m.activeFld == "pkSearch" {
			sDisp += m.preedit
		}
		if sDisp == "" {
			tdStr(sr.X+32, sr.cy(), pcFontSmall, "Tìm sản phẩm...", p.soft, 0)
		} else {
			tdStr(sr.X+32, sr.cy(), pcFontSmall, sDisp, p.fg, 0)
		}
		m.addHit(sr, "pk:search", func(int, int) { m.activeFld = "pkSearch" })

		// Select-All bar
		q := strings.ToLower(strings.TrimSpace(m.pickerSearch))
		vis := make([]catalogProductRow, 0, len(m.pickerProds))
		for _, pr := range m.pickerProds {
			if q != "" && !strings.Contains(strings.ToLower(pr.name), q) {
				continue
			}
			vis = append(vis, pr)
		}
		allSel := len(vis) > 0 && len(m.pickerPicked) >= len(vis)
		selBarY := bodyY + 52
		selAllR := shellRect{X: mx + 16, Y: selBarY, W: 140, H: 28}
		ic, icC := "sq-checkbox-unchecked", p.sub
		if allSel {
			ic, icC = "sq-checkbox-checked", p.accent
		}
		tdIco(ic, selAllR.X+12, selAllR.cy(), 16, icC)
		tdStr(selAllR.X+28, selAllR.cy(), pcFontSmall, "Chọn tất cả", p.fg, 0)
		m.addHit(selAllR, "pk:selAll", func(int, int) {
			if allSel {
				m.pickerPicked = map[string]bool{}
			} else {
				for _, pr := range vis {
					m.pickerPicked[pr.id] = true
				}
			}
		})
		tdEnd(mx+mw-16, selBarY+14, pcFont12, fmt.Sprintf("Đã chọn %d", len(m.pickerPicked)), p.accent, 1)

		listY := selBarY + 34
		listH := max(40, bodyY+bodyH-listY)
		m.viewH = listH
		tdClipPush(mx, listY, mw, listH)
		if len(vis) == 0 {
			msg := "Chưa có sản phẩm trong danh mục"
			if m.pickerLoading {
				msg = "Đang tải sản phẩm..."
			}
			tdCenter(mx+mw/2, listY+60, pcFontSmall, msg, p.sub, 0)
			m.contentH = 100
		} else {
			iy := listY - m.scrollY
			for idx, pr := range vis {
				pr := pr
				rowR := shellRect{X: mx + 12, Y: iy, W: mw - 24, H: 72}
				id := fmt.Sprintf("pk:pr:%d:%s", idx, pr.id)
				if rowR.bottom() >= listY && rowR.Y < listY+listH {
					picked := m.pickerPicked[pr.id]
					if picked {
						tdBox(rowR.X, rowR.Y, rowR.W, rowR.H, 6, p.selected)
					} else if m.hoverID == id {
						tdBox(rowR.X, rowR.Y, rowR.W, rowR.H, 6, p.hover)
					}
					cIc, cClr := "sq-checkbox-unchecked", p.sub
					if picked {
						cIc, cClr = "sq-checkbox-checked", p.accent
					}
					tdIco(cIc, rowR.X+16, rowR.cy(), 16, cClr)
					tdBox(rowR.X+34, rowR.Y+8, 56, 56, 6, p.tile)
					if todoCanDraw() && mediaURL(pr.photo) {
						if tex := previewTexture(pr.photo); tex != nil {
							drawPreview(tex, rowR.X+34, rowR.Y+8, 56, 56)
						} else {
							tdIco("outline-product", rowR.X+62, rowR.Y+36, 20, p.sub)
						}
					} else {
						tdIco("outline-product", rowR.X+62, rowR.Y+36, 20, p.sub)
					}
					tdStr(rowR.X+100, rowR.Y+26, pcFontBody, tdTrim(pr.name, rowR.W-116, pcFontBody, 1), p.fg, 1)
					tdStr(rowR.X+100, rowR.Y+48, pcFontSmall, formatProductPrice(pr.price, pr.currency), p.accent, 1)
					m.addHit(clipRectY(rowR, listY, listY+listH), id, func(int, int) {
						if m.pickerPicked[pr.id] {
							delete(m.pickerPicked, pr.id)
						} else {
							m.pickerPicked[pr.id] = true
						}
					})
				}
				iy += 76
			}
			m.contentH = len(vis)*76 + 12
		}
		tdClipPop()
	}

	// Footer
	fy := my + mh - footH
	tdFill(mx, fy, mw, 1, p.line)
	cancelR := shellRect{X: mx + mw - 196, Y: fy + 12, W: 76, H: 32}
	sendR := shellRect{X: mx + mw - 112, Y: fy + 12, W: 96, H: 32}
	tdBox(cancelR.X, cancelR.Y, cancelR.W, cancelR.H, 4, p.tile)
	tdCenter(cancelR.cx(), cancelR.cy(), pcFontBody, "Đóng", p.fg, 1)
	m.addHit(cancelR, "pk:cancel", func(int, int) { closeCatalogModals() })

	selCount := len(m.pickerPicked)
	canSend := !m.busy && m.pickerStep == 1 && selCount > 0
	sendLbl := "Gửi"
	if selCount > 0 {
		sendLbl = fmt.Sprintf("Gửi (%d)", selCount)
	}
	tdBox(sendR.X, sendR.Y, sendR.W, sendR.H, 4, socialPrimaryBtnBg(canSend))
	tdCenter(sendR.cx(), sendR.cy(), pcFontBody, sendLbl, socialPrimaryBtnFG(), 1)
	m.addHit(sendR, "pk:send", func(int, int) { m.sendPickedProductsToActiveChat() })
}

func (m *catalogModalState) openPickerCatalog(cat catalogItem) {
	m.pickerStep = 1
	m.pickerCat = cat
	m.pickerPicked = map[string]bool{}
	m.pickerSearch = ""
	m.scrollY = 0
	if cat.id == catalogWS.selectedCatID && len(catalogWS.products) > 0 {
		m.pickerProds = slices.Clone(catalogWS.products)
		return
	}
	if online == nil || online.c == nil {
		m.pickerProds = slices.Clone(catalogWS.products)
		return
	}
	m.pickerLoading = true
	ch := make(chan catalogProductsAsyncResult, 1)
	m.pickerCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		raw, err := c.Catalog.ListProducts(ctx, zalo.ProductListReq{CatalogID: cat.id, Page: 0, LastProduct: -1, Limit: productPageLimit})
		if err != nil {
			ch <- catalogProductsAsyncResult{catalogID: cat.id, errMsg: businessErrorMessage(err, "Không tải được sản phẩm.")}
			wakeUI()
			return
		}
		items, _, _, ok := parseProductList(raw)
		if !ok {
			ch <- catalogProductsAsyncResult{catalogID: cat.id, errMsg: "Dữ liệu sản phẩm không hợp lệ."}
		} else {
			ch <- catalogProductsAsyncResult{catalogID: cat.id, items: items}
		}
		wakeUI()
	}()
}

func (m *catalogModalState) sendPickedProductsToActiveChat() {
	if m.busy || len(m.pickerPicked) == 0 || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	row := groups.rows[selected]
	var chosen []catalogProductRow
	for _, pr := range m.pickerProds {
		if m.pickerPicked[pr.id] {
			chosen = append(chosen, pr)
		}
	}
	if len(chosen) == 0 {
		return
	}
	if local != nil {
		for _, pr := range chosen {
			local.post(selected, fmt.Sprintf("[Sản phẩm] %s · %s", pr.name, formatProductPrice(pr.price, pr.currency)), "", -1)
		}
		closeCatalogModals()
		notice(fmt.Sprintf("Đã gửi %d sản phẩm", len(chosen)))
		return
	}
	if online == nil || online.c == nil {
		return
	}
	m.busy = true
	ch := make(chan catalogActionResult, 1)
	catalogWS.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	store := groups.store
	catID := m.pickerCat.id
	go func() {
		sent := 0
		var lastErr error
		for _, pr := range chosen {
			req := zalo.ProductReq{
				ProductID:    pr.id,
				CatalogID:    catID,
				ProductName:  pr.name,
				Price:        pr.price,
				CurrencyUnit: currencyOrDefault(pr.currency),
			}
			if pr.photo != "" {
				req.Photos = []string{pr.photo}
			}
			if _, err := sendProductCard(ctx, c, store, row, req, pr.path); err != nil {
				lastErr = err
			} else {
				sent++
			}
		}
		if lastErr != nil && sent == 0 {
			ch <- catalogActionResult{errMsg: businessErrorMessage(lastErr, "Không gửi được sản phẩm.")}
		} else {
			ch <- catalogActionResult{notice: fmt.Sprintf("Đã gửi %d sản phẩm", sent), closeModal: true}
		}
		wakeUI()
	}()
}

// Unified Share-to-Conversation Modal (P5C-17)
func drawCatalogShareModal() {
	p := theme
	m := catalogMod
	mw := min(catalogShareModalW, max(340, W-32))
	mh := min(catalogShareModalH, max(360, H-32))
	mx, my := (W-mw)/2, (H-mh)/2
	m.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}
	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH := 48
	tdStr(mx+16, my+hdrH/2, pcFont16, m.shareTitle, p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	m.addHit(closeR, "sh:close", func(int, int) { closeCatalogModals() })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	sr := shellRect{X: mx + 16, Y: my + hdrH + 10, W: mw - 32, H: 34}
	m.fieldRects["shareSearch"] = sr
	tdBox(sr.X, sr.Y, sr.W, sr.H, 17, p.field)
	tdIco("Search_24_Line", sr.X+16, sr.cy(), 15, p.sub)
	sDisp := m.shareSearch + m.preedit
	if sDisp == "" {
		tdStr(sr.X+32, sr.cy(), pcFontSmall, "Tìm cuộc trò chuyện...", p.soft, 0)
	} else {
		tdStr(sr.X+32, sr.cy(), pcFontSmall, sDisp, p.fg, 0)
	}
	m.addHit(sr, "sh:search", func(int, int) { m.activeFld = "shareSearch" })

	listY := sr.bottom() + 10
	listH := max(60, my+mh-listY-12)
	m.viewH = listH
	q := strings.ToLower(strings.TrimSpace(m.shareSearch))
	targets := shareTargetIndices()

	tdClipPush(mx, listY, mw, listH)
	iy := listY - m.scrollY
	shown := 0
	for _, idx := range targets {
		idx := idx
		row := groups.rows[idx]
		name := row.Name
		if idx < len(people) && people[idx].name != "" {
			name = people[idx].name
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		shown++
		rrItem := shellRect{X: mx + 12, Y: iy, W: mw - 24, H: 52}
		id := fmt.Sprintf("sh:t:%d", idx)
		if rrItem.bottom() >= listY && rrItem.Y < listY+listH {
			if m.hoverID == id {
				tdBox(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 6, p.hover)
			}
			if todoCanDraw() {
				drawMemberAvatar(idx, row.ID.String(), name, row.Avatar, rrItem.X+8, rrItem.Y+8, 36)
			}
			tdStr(rrItem.X+52, rrItem.cy(), pcFontBody, tdTrim(name, rrItem.W-128, pcFontBody, 0), p.fg, 0)
			sendBtn := shellRect{X: rrItem.right() - 64, Y: rrItem.Y + 12, W: 56, H: 28}
			tdBox(sendBtn.X, sendBtn.Y, sendBtn.W, sendBtn.H, 4, p.btnTonal)
			tdCenter(sendBtn.cx(), sendBtn.cy(), pcFont12, "Gửi", p.btnTonalFG, 1)
			m.addHit(clipRectY(sendBtn, listY, listY+listH), id, func(int, int) {
				m.shareToThread(idx, row)
			})
		}
		iy += 56
	}
	if shown == 0 {
		tdCenter(mx+mw/2, listY+48, pcFontSmall, "Chưa có cuộc trò chuyện khả dụng", p.sub, 0)
	}
	m.contentH = shown*56 + 12
	tdClipPop()
}

func (m *catalogModalState) shareToThread(slot int, row inbox.Row) {
	if local != nil {
		txt := m.shareCat.name + " " + m.shareCatLink
		if !m.shareIsCat {
			txt = fmt.Sprintf("[Sản phẩm] %s · %s", m.shareProdReq.ProductName, formatProductPrice(m.shareProdReq.Price, m.shareProdReq.CurrencyUnit))
		}
		local.post(slot, txt, "", -1)
		closeCatalogModals()
		notice("Đã chia sẻ")
		return
	}
	if online == nil || online.c == nil {
		return
	}
	m.busy = true
	ch := make(chan catalogActionResult, 1)
	catalogWS.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	store := groups.store
	isCat := m.shareIsCat
	cat := m.shareCat
	link := m.shareCatLink
	prodReq := m.shareProdReq
	prodPath := m.shareProdPth
	go func() {
		var err error
		if isCat {
			if row.Direct {
				_, err = c.Message.SendLink(ctx, zalo.SendLinkReq{ToUID: model.ID(strings.TrimPrefix(row.ID.String(), "u")), URL: link, Title: cat.name, Thumbnail: cat.photo, Text: link, Source: catalogShareSource})
			} else {
				_, err = c.Group.SendLink(ctx, zalo.GroupLinkReq{GroupID: row.ID, URL: link, Title: cat.name, Thumbnail: cat.photo, Text: link, Source: catalogShareSource})
			}
		} else {
			_, err = sendProductCard(ctx, c, store, row, prodReq, prodPath)
		}
		if err != nil {
			ch <- catalogActionResult{errMsg: businessErrorMessage(err, "Không chia sẻ được.")}
		} else {
			ch <- catalogActionResult{notice: "Đã chia sẻ", closeModal: true}
		}
		wakeUI()
	}()
}

// --- Catalog Modal Input Handlers (invoked by biz_popovers.go) ---

func catalogModalClick(x, y int) bool {
	if !catalogModalOpen() {
		return false
	}
	if !catalogMod.bounds.contains(x, y) {
		if !catalogMod.busy {
			closeCatalogModals()
		}
		return true
	}
	for i := len(catalogMod.hits) - 1; i >= 0; i-- {
		if catalogMod.hits[i].contains(x, y) {
			if catalogMod.hits[i].onClick != nil {
				catalogMod.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func catalogModalWheel(x, y, dy int) bool {
	if !catalogModalOpen() {
		return false
	}
	maxS := max(0, catalogMod.contentH-catalogMod.viewH)
	catalogMod.scrollY = max(0, min(maxS, catalogMod.scrollY-dy*32))
	return true
}

func catalogModalHover(x, y int) bool {
	if !catalogModalOpen() {
		return false
	}
	prev := catalogMod.hoverID
	catalogMod.hoverID = ""
	if catalogMod.bounds.contains(x, y) {
		for i := len(catalogMod.hits) - 1; i >= 0; i-- {
			if catalogMod.hits[i].contains(x, y) {
				catalogMod.hoverID = catalogMod.hits[i].id
				break
			}
		}
	}
	return catalogMod.hoverID != prev
}

func (m *catalogModalState) activeFieldPtr() (*string, bool) {
	switch m.activeFld {
	case "catName":
		return &m.catEdit.name, false
	case "prodName":
		if m.prodDraft != nil {
			return &m.prodDraft.req.ProductName, false
		}
	case "prodPrice":
		if m.prodDraft != nil {
			return &m.prodDraft.req.Price, false
		}
	case "prodDesc":
		if m.prodDraft != nil {
			return &m.prodDraft.req.Description, true
		}
	case "pkSearch":
		return &m.pickerSearch, false
	case "shareSearch":
		return &m.shareSearch, false
	}
	return nil, false
}

func catalogModalKey(code int, mods uint16) bool {
	if !catalogModalOpen() {
		return false
	}
	m := catalogMod
	ctrl := mods&0x00C0 != 0
	if code == 27 {
		if m.preedit != "" {
			m.preedit = ""
			return true
		}
		if m.kind == catModalComposerPicker && m.pickerStep == 1 {
			m.pickerStep = 0
			return true
		}
		if !m.busy {
			closeCatalogModals()
		}
		return true
	}
	dst, multiline := m.activeFieldPtr()
	if dst == nil {
		return true
	}
	if code == 13 && multiline && !ctrl {
		*dst += "\n"
		return true
	}
	if code == 8 {
		m.preedit = ""
		*dst = popLastRune(*dst)
		return true
	}
	if ctrl && (code == 'v' || code == 'V') {
		v := clipboard()
		if !multiline {
			v = sanitizeSingleLine(v)
		}
		*dst += v
		return true
	}
	return true
}

func catalogModalTextInput(text string) bool {
	if !catalogModalOpen() || text == "" {
		return false
	}
	dst, multiline := catalogMod.activeFieldPtr()
	if dst == nil {
		return true
	}
	catalogMod.preedit = ""
	if !multiline {
		text = sanitizeSingleLine(text)
	}
	if catalogMod.activeFld == "prodPrice" {
		filtered := make([]byte, 0, len(text))
		for i := 0; i < len(text); i++ {
			if text[i] >= '0' && text[i] <= '9' {
				filtered = append(filtered, text[i])
			}
		}
		text = string(filtered)
	}
	*dst += text
	return true
}

func catalogModalSetComposition(text string) bool {
	if !catalogModalOpen() {
		return false
	}
	if dst, _ := catalogMod.activeFieldPtr(); dst == nil {
		return false
	}
	return setPlainComposition(&catalogMod.preedit, text)
}

func catalogModalActiveTextRect() (rect, bool) {
	if !catalogModalOpen() || catalogMod.activeFld == "" {
		return rect{}, false
	}
	if r, ok := catalogMod.fieldRects[catalogMod.activeFld]; ok && r.W > 0 {
		return rr(r.X+10, r.Y+8, max(2, r.W-20), 20), true
	}
	return rect{}, false
}
