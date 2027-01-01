package desktop

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"
)

const (
	pcAssetTexType       = 16
	pcAssetMaxTexEntries = 64
	pcAssetMaxDim        = 1024
)

var (
	pcAssetDocMu    sync.RWMutex
	pcAssetDocCache = make(map[string]*svgDoc)
)

// allEmbeddedPCAssetNames returns all file names embedded under assets/pc/.
func allEmbeddedPCAssetNames() []string {
	entries, err := files.ReadDir("assets/pc")
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func resolvePCAssetPath(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = strings.ReplaceAll(name, "\\", "/")
	if p, ok := pcAssets[name]; ok {
		return p
	}
	base := path.Base(name)
	stem := strings.TrimSuffix(strings.TrimSuffix(base, ".svg"), ".png")
	if p, ok := pcAssets[stem]; ok {
		return p
	}
	candidates := []string{name}
	if !strings.HasPrefix(name, "assets/") {
		candidates = append(candidates,
			"assets/pc/"+name,
			"assets/pc/"+name+".svg",
			"assets/pc/"+name+".png",
			"assets/"+name,
		)
	}
	for _, c := range candidates {
		if f, err := files.Open(c); err == nil {
			_ = f.Close()
			return c
		}
	}
	return ""
}

// loadPCAssetRGBA loads and rasterizes/decodes an embedded assets/pc/* SVG or
// PNG into a premultiplied *image.RGBA of size w x h. If w or h <= 0, the
// intrinsic asset size is used (preserving aspect ratio if one side is > 0).
func loadPCAssetRGBA(name string, w, h int) (*image.RGBA, bool) {
	nrgba, ok := loadPCAssetNRGBA(name, w, h)
	if !ok || nrgba == nil {
		return nil, false
	}
	b := nrgba.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		srcRow := y * nrgba.Stride
		dstRow := y * out.Stride
		for x := 0; x < b.Dx(); x++ {
			si := srcRow + x*4
			di := dstRow + x*4
			a := uint32(nrgba.Pix[si+3])
			out.Pix[di+0] = uint8((uint32(nrgba.Pix[si+0])*a + 127) / 255)
			out.Pix[di+1] = uint8((uint32(nrgba.Pix[si+1])*a + 127) / 255)
			out.Pix[di+2] = uint8((uint32(nrgba.Pix[si+2])*a + 127) / 255)
			out.Pix[di+3] = uint8(a)
		}
	}
	return out, true
}

func loadPCAssetNRGBA(name string, w, h int) (*image.NRGBA, bool) {
	assetPath := resolvePCAssetPath(name)
	if assetPath == "" {
		return nil, false
	}
	data, err := files.ReadFile(assetPath)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	if strings.HasSuffix(strings.ToLower(assetPath), ".svg") {
		doc := getCachedSVGDoc(assetPath, data)
		if doc == nil {
			return nil, false
		}
		rw, rh := resolveAssetDims(w, h, int(math.Round(doc.viewW)), int(math.Round(doc.viewH)))
		return doc.rasterize(rw, rh), true
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || src == nil {
		return nil, false
	}
	sb := src.Bounds()
	if sb.Dx() <= 0 || sb.Dy() <= 0 {
		return nil, false
	}
	rw, rh := resolveAssetDims(w, h, sb.Dx(), sb.Dy())
	dst := image.NewNRGBA(image.Rect(0, 0, rw, rh))
	if rw == sb.Dx() && rh == sb.Dy() {
		xdraw.Copy(dst, image.Point{}, src, sb, xdraw.Src, nil)
	} else {
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, sb, xdraw.Src, nil)
	}
	return dst, true
}

func resolveAssetDims(w, h, defW, defH int) (int, int) {
	if defW <= 0 {
		defW = 24
	}
	if defH <= 0 {
		defH = 24
	}
	switch {
	case w <= 0 && h <= 0:
		w, h = defW, defH
	case w <= 0:
		w = max(1, int(math.Round(float64(h)*float64(defW)/float64(defH))))
	case h <= 0:
		h = max(1, int(math.Round(float64(w)*float64(defH)/float64(defW))))
	}
	return min(pcAssetMaxDim, max(1, w)), min(pcAssetMaxDim, max(1, h))
}

func evictPCAssetTextures(maxEntries int) {
	type entry struct {
		k     key
		frame int
		id    uintptr
	}
	var list []entry
	for k, t := range textures {
		if k.typ != pcAssetTexType {
			continue
		}
		if t == nil {
			delete(textures, k)
			continue
		}
		list = append(list, entry{k: k, frame: t.frame, id: t.id})
	}
	if len(list) <= maxEntries {
		return
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].frame < list[j].frame
	})
	drop := len(list) - maxEntries
	for i := 0; i < drop; i++ {
		if t := textures[list[i].k]; t != nil && !t.packed && t.id != 0 {
			destroyTexture(t.id)
		}
		delete(textures, list[i].k)
	}
}

// drawPCAsset draws an embedded assets/pc/* SVG or PNG at logical rectangle
// (x, y, w, h), cached as an SDL texture (typ=16) with HiDPI rasterization
// and bounded LRU eviction.
func drawPCAsset(name string, x, y, w, h int) bool {
	if w < 1 || h < 1 {
		return false
	}
	assetPath := resolvePCAssetPath(name)
	if assetPath == "" {
		return false
	}
	if renderer == 0 || api.CreateTexture == nil {
		return true
	}
	scale := currentDPIScale()
	pw := min(pcAssetMaxDim, max(1, int(math.Round(float64(w)*scale))))
	ph := min(pcAssetMaxDim, max(1, int(math.Round(float64(h)*scale))))
	k := key{typ: pcAssetTexType, size: (pw << 16) | (ph & 0xffff), mode: (w << 16) | (h & 0xffff), val: assetPath}
	tx := textures[k]
	if tx == nil {
		im, ok := loadPCAssetNRGBA(assetPath, pw, ph)
		if !ok || im == nil {
			return false
		}
		evictPCAssetTextures(pcAssetMaxTexEntries - 1)
		tx = uploadScaled(k, im, w, h, true)
	}
	if tx == nil || tx.id == 0 {
		return false
	}
	tx.draw(x, y, white)
	return true
}

// --- Pure-Go SVG Parser & Antialiased Rasterizer ---

type svgMat [6]float64 // [a, b, c, d, e, f]: x' = a*x + c*y + e, y' = b*x + d*y + f

func svgMatIdentity() svgMat { return svgMat{1, 0, 0, 1, 0, 0} }

func (m svgMat) mul(n svgMat) svgMat {
	return svgMat{
		m[0]*n[0] + m[2]*n[1],
		m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3],
		m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4],
		m[1]*n[4] + m[3]*n[5] + m[5],
	}
}

func (m svgMat) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

func (m svgMat) inv() (svgMat, bool) {
	det := m[0]*m[3] - m[1]*m[2]
	if math.Abs(det) < 1e-12 {
		return svgMatIdentity(), false
	}
	invDet := 1.0 / det
	a := m[3] * invDet
	b := -m[1] * invDet
	c := -m[2] * invDet
	d := m[0] * invDet
	e := -(a*m[4] + c*m[5])
	f := -(b*m[4] + d*m[5])
	return svgMat{a, b, c, d, e, f}, true
}

func (m svgMat) avgScale() float64 {
	sx := math.Hypot(m[0], m[1])
	sy := math.Hypot(m[2], m[3])
	return (sx + sy) * 0.5
}

type svgPoint struct{ x, y float64 }

type svgColor struct {
	r, g, b, a float64
}

type svgStop struct {
	offset float64
	col    svgColor
}

type svgGradient struct {
	radial       bool
	userSpace    bool
	x1, y1       float64
	x2, y2       float64
	cx, cy, r    float64
	fx, fy       float64
	hasFocus     bool
	transform    svgMat
	hasTransform bool
	stops        []svgStop
}

type svgPattern struct {
	objectBoundingBox bool
	imageID           string
	useTransform      svgMat
	hasUseTransform   bool
}

type svgPaint struct {
	none  bool
	isURL bool
	urlID string
	col   svgColor
}

type svgStyle struct {
	fill          svgPaint
	fillSet       bool
	fillOpacity   float64
	fillEvenOdd   bool
	stroke        svgPaint
	strokeSet     bool
	strokeOpacity float64
	strokeWidth   float64
	lineCap       string
	lineJoin      string
	opacity       float64
	clipID        string
	transform     svgMat
}

type svgNode struct {
	tag      string
	d        string
	x, y     float64
	w, h     float64
	rx, ry   float64
	cx, cy   float64
	r        float64
	points   []svgPoint
	x1, y1   float64
	x2, y2   float64
	attrs    map[string]string
	children []*svgNode
}

type svgDoc struct {
	minX, minY   float64
	viewW, viewH float64
	root         *svgNode
	gradients    map[string]*svgGradient
	clipPaths    map[string][]*svgNode
	patterns     map[string]*svgPattern
	images       map[string]*image.NRGBA
}

func getCachedSVGDoc(assetPath string, data []byte) *svgDoc {
	pcAssetDocMu.RLock()
	doc := pcAssetDocCache[assetPath]
	pcAssetDocMu.RUnlock()
	if doc != nil {
		return doc
	}
	parsed := parseSVGDoc(data)
	if parsed == nil {
		return nil
	}
	pcAssetDocMu.Lock()
	if len(pcAssetDocCache) >= 128 {
		clear(pcAssetDocCache)
	}
	pcAssetDocCache[assetPath] = parsed
	pcAssetDocMu.Unlock()
	return parsed
}

func parseSVGDoc(data []byte) *svgDoc {
	dec := xml.NewDecoder(bytes.NewReader(data))
	doc := &svgDoc{
		gradients: make(map[string]*svgGradient),
		clipPaths: make(map[string][]*svgNode),
		patterns:  make(map[string]*svgPattern),
		images:    make(map[string]*image.NRGBA),
	}
	var stack []*svgNode
	var inDefs int
	var curGrad *svgGradient
	var curClipID string
	var curPattern *svgPattern

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			tag := t.Name.Local
			attrs := make(map[string]string, len(t.Attr))
			for _, a := range t.Attr {
				key := a.Name.Local
				if a.Name.Space != "" && key == "href" {
					attrs["href"] = a.Value
				} else {
					attrs[key] = a.Value
				}
			}
			switch tag {
			case "svg":
				w := parseSVGLen(attrs["width"], 0)
				h := parseSVGLen(attrs["height"], 0)
				if vb := strings.TrimSpace(attrs["viewBox"]); vb != "" {
					nums := parseSVGFloatList(vb)
					if len(nums) >= 4 && nums[2] > 0 && nums[3] > 0 {
						doc.minX, doc.minY, doc.viewW, doc.viewH = nums[0], nums[1], nums[2], nums[3]
					}
				}
				if doc.viewW <= 0 {
					doc.viewW = w
				}
				if doc.viewH <= 0 {
					doc.viewH = h
				}
				if doc.viewW <= 0 {
					doc.viewW = 24
				}
				if doc.viewH <= 0 {
					doc.viewH = 24
				}
				root := &svgNode{tag: "svg", attrs: attrs}
				doc.root = root
				stack = append(stack, root)
			case "defs":
				inDefs++
				stack = append(stack, &svgNode{tag: "defs", attrs: attrs})
			case "linearGradient", "radialGradient":
				g := &svgGradient{
					radial:    tag == "radialGradient",
					userSpace: attrs["gradientUnits"] == "userSpaceOnUse",
					x1:        parseSVGCoord(attrs["x1"], 0),
					y1:        parseSVGCoord(attrs["y1"], 0),
					x2:        parseSVGCoord(attrs["x2"], 1),
					y2:        parseSVGCoord(attrs["y2"], 0),
					cx:        parseSVGCoord(attrs["cx"], 0.5),
					cy:        parseSVGCoord(attrs["cy"], 0.5),
					r:         parseSVGCoord(attrs["r"], 0.5),
					transform: svgMatIdentity(),
				}
				if g.userSpace {
					g.x1 = parseSVGLen(attrs["x1"], 0)
					g.y1 = parseSVGLen(attrs["y1"], 0)
					g.x2 = parseSVGLen(attrs["x2"], 0)
					g.y2 = parseSVGLen(attrs["y2"], 0)
					g.cx = parseSVGLen(attrs["cx"], 0)
					g.cy = parseSVGLen(attrs["cy"], 0)
					g.r = parseSVGLen(attrs["r"], 0)
				}
				if fx, ok := attrs["fx"]; ok {
					g.fx = parseSVGLen(fx, g.cx)
					g.hasFocus = true
				}
				if fy, ok := attrs["fy"]; ok {
					g.fy = parseSVGLen(fy, g.cy)
					g.hasFocus = true
				}
				if gt := strings.TrimSpace(attrs["gradientTransform"]); gt != "" {
					g.transform = parseSVGTransform(gt)
					g.hasTransform = true
				}
				if id := attrs["id"]; id != "" {
					doc.gradients[id] = g
				}
				curGrad = g
				stack = append(stack, &svgNode{tag: tag, attrs: attrs})
			case "stop":
				if curGrad != nil {
					off := parseSVGOffset(attrs["offset"])
					col, ok := parseSVGColor(attrs["stop-color"])
					if !ok {
						col = svgColor{0, 0, 0, 1}
					}
					if so, has := attrs["stop-opacity"]; has {
						col.a *= clamp01(parseSVGLen(so, 1))
					}
					curGrad.stops = append(curGrad.stops, svgStop{offset: off, col: col})
				}
				stack = append(stack, &svgNode{tag: tag, attrs: attrs})
			case "clipPath":
				curClipID = attrs["id"]
				stack = append(stack, &svgNode{tag: tag, attrs: attrs})
			case "pattern":
				pat := &svgPattern{
					objectBoundingBox: attrs["patternContentUnits"] == "objectBoundingBox",
					useTransform:      svgMatIdentity(),
				}
				if id := attrs["id"]; id != "" {
					doc.patterns[id] = pat
				}
				curPattern = pat
				stack = append(stack, &svgNode{tag: tag, attrs: attrs})
			case "use":
				if curPattern != nil {
					href := strings.TrimPrefix(strings.TrimSpace(attrs["href"]), "#")
					if href != "" {
						curPattern.imageID = href
					}
					if tr := strings.TrimSpace(attrs["transform"]); tr != "" {
						curPattern.useTransform = parseSVGTransform(tr)
						curPattern.hasUseTransform = true
					}
				}
				stack = append(stack, &svgNode{tag: tag, attrs: attrs})
			case "image":
				href := strings.TrimSpace(attrs["href"])
				if img := decodeSVGDataImage(href); img != nil {
					if id := attrs["id"]; id != "" {
						doc.images[id] = img
					}
					if curPattern != nil && curPattern.imageID == "" {
						id := attrs["id"]
						if id == "" {
							id = "__inline_pattern_img"
							doc.images[id] = img
						}
						curPattern.imageID = id
					}
				}
				stack = append(stack, &svgNode{tag: tag, attrs: attrs})
			default:
				node := buildSVGNode(tag, attrs)
				if curClipID != "" {
					doc.clipPaths[curClipID] = append(doc.clipPaths[curClipID], node)
				} else if inDefs == 0 && len(stack) > 0 {
					parent := stack[len(stack)-1]
					parent.children = append(parent.children, node)
				}
				stack = append(stack, node)
			}
		case xml.EndElement:
			tag := t.Name.Local
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			switch tag {
			case "defs":
				if inDefs > 0 {
					inDefs--
				}
			case "linearGradient", "radialGradient":
				curGrad = nil
			case "clipPath":
				curClipID = ""
			case "pattern":
				curPattern = nil
			}
		}
	}
	if doc.root == nil {
		return nil
	}
	return doc
}

func buildSVGNode(tag string, attrs map[string]string) *svgNode {
	n := &svgNode{tag: tag, attrs: attrs}
	switch tag {
	case "path":
		n.d = attrs["d"]
	case "rect":
		n.x = parseSVGLen(attrs["x"], 0)
		n.y = parseSVGLen(attrs["y"], 0)
		n.w = parseSVGLen(attrs["width"], 0)
		n.h = parseSVGLen(attrs["height"], 0)
		rxSet := attrs["rx"] != ""
		rySet := attrs["ry"] != ""
		n.rx = parseSVGLen(attrs["rx"], 0)
		n.ry = parseSVGLen(attrs["ry"], 0)
		if rxSet && !rySet {
			n.ry = n.rx
		} else if rySet && !rxSet {
			n.rx = n.ry
		}
	case "circle":
		n.cx = parseSVGLen(attrs["cx"], 0)
		n.cy = parseSVGLen(attrs["cy"], 0)
		n.r = parseSVGLen(attrs["r"], 0)
	case "ellipse":
		n.cx = parseSVGLen(attrs["cx"], 0)
		n.cy = parseSVGLen(attrs["cy"], 0)
		n.rx = parseSVGLen(attrs["rx"], 0)
		n.ry = parseSVGLen(attrs["ry"], 0)
	case "line":
		n.x1 = parseSVGLen(attrs["x1"], 0)
		n.y1 = parseSVGLen(attrs["y1"], 0)
		n.x2 = parseSVGLen(attrs["x2"], 0)
		n.y2 = parseSVGLen(attrs["y2"], 0)
	case "polygon", "polyline":
		nums := parseSVGFloatList(attrs["points"])
		for i := 0; i+1 < len(nums); i += 2 {
			n.points = append(n.points, svgPoint{nums[i], nums[i+1]})
		}
	}
	return n
}

func decodeSVGDataImage(href string) *image.NRGBA {
	if !strings.HasPrefix(href, "data:") {
		return nil
	}
	idx := strings.Index(href, "base64,")
	if idx < 0 {
		return nil
	}
	b64 := strings.TrimSpace(href[idx+len("base64,"):])
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(b64)
		if err != nil {
			return nil
		}
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || src == nil {
		return nil
	}
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	xdraw.Copy(out, image.Point{}, src, b, xdraw.Src, nil)
	return out
}

func (doc *svgDoc) rasterize(w, h int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	if doc == nil || doc.root == nil || w <= 0 || h <= 0 {
		return dst
	}
	// Map viewBox uniformly into w x h (xMidYMid meet).
	sx := float64(w) / doc.viewW
	sy := float64(h) / doc.viewH
	s := min(sx, sy)
	offX := (float64(w) - doc.viewW*s) * 0.5
	offY := (float64(h) - doc.viewH*s) * 0.5
	viewMat := svgMat{s, 0, 0, s, offX - doc.minX*s, offY - doc.minY*s}

	base := svgStyle{
		fill:          svgPaint{col: svgColor{0, 0, 0, 1}},
		fillSet:       true,
		fillOpacity:   1,
		stroke:        svgPaint{none: true},
		strokeOpacity: 1,
		strokeWidth:   1,
		lineCap:       "butt",
		lineJoin:      "miter",
		opacity:       1,
		transform:     svgMatIdentity(),
	}
	doc.renderNode(dst, doc.root, base, viewMat, nil)
	return dst
}

func (doc *svgDoc) inheritStyle(parent svgStyle, attrs map[string]string) svgStyle {
	st := parent
	st.clipID = ""
	if v, ok := attrs["fill"]; ok {
		st.fill = parseSVGPaint(v)
		st.fillSet = true
	}
	if v, ok := attrs["fill-opacity"]; ok {
		st.fillOpacity *= clamp01(parseSVGLen(v, 1))
	}
	if v, ok := attrs["fill-rule"]; ok {
		st.fillEvenOdd = strings.EqualFold(strings.TrimSpace(v), "evenodd")
	}
	if v, ok := attrs["stroke"]; ok {
		st.stroke = parseSVGPaint(v)
		st.strokeSet = true
	}
	if v, ok := attrs["stroke-opacity"]; ok {
		st.strokeOpacity *= clamp01(parseSVGLen(v, 1))
	}
	if v, ok := attrs["stroke-width"]; ok {
		st.strokeWidth = max(0, parseSVGLen(v, 1))
	}
	if v, ok := attrs["stroke-linecap"]; ok {
		st.lineCap = strings.TrimSpace(v)
	}
	if v, ok := attrs["stroke-linejoin"]; ok {
		st.lineJoin = strings.TrimSpace(v)
	}
	if v, ok := attrs["opacity"]; ok {
		st.opacity *= clamp01(parseSVGLen(v, 1))
	}
	if v, ok := attrs["clip-path"]; ok {
		st.clipID = parseSVGURLID(v)
	}
	if v, ok := attrs["transform"]; ok && strings.TrimSpace(v) != "" {
		st.transform = st.transform.mul(parseSVGTransform(v))
	}
	return st
}

func (doc *svgDoc) renderNode(dst *image.NRGBA, n *svgNode, parent svgStyle, viewMat svgMat, clipMask []float64) {
	if n == nil {
		return
	}
	st := doc.inheritStyle(parent, n.attrs)
	if st.opacity <= 0 {
		return
	}
	w, h := dst.Rect.Dx(), dst.Rect.Dy()

	// If this node defines a clip-path, compute and intersect the clip mask.
	if st.clipID != "" {
		if shapes := doc.clipPaths[st.clipID]; len(shapes) > 0 {
			localMask := make([]float64, w*h)
			for _, cs := range shapes {
				cm := st.transform
				if tr := cs.attrs["transform"]; tr != "" {
					cm = cm.mul(parseSVGTransform(tr))
				}
				screenM := viewMat.mul(cm)
				subpaths := nodeToSubpaths(cs, screenM)
				evenOdd := strings.EqualFold(strings.TrimSpace(cs.attrs["clip-rule"]), "evenodd")
				cov := rasterizeFillCoverage(subpaths, w, h, evenOdd)
				for i := range localMask {
					if cov[i] > localMask[i] {
						localMask[i] = cov[i]
					}
				}
			}
			if clipMask != nil {
				merged := make([]float64, w*h)
				for i := range merged {
					merged[i] = clipMask[i] * localMask[i]
				}
				clipMask = merged
			} else {
				clipMask = localMask
			}
		}
	}

	if n.tag == "svg" || n.tag == "g" {
		// Group opacity: when < 1 on a <g> with children, render into offscreen
		// layer and composite once so overlapping children don't double-blend.
		if n.tag == "g" && n.attrs["opacity"] != "" {
			gOp := clamp01(parseSVGLen(n.attrs["opacity"], 1))
			if gOp < 0.999 && len(n.children) > 0 {
				layer := image.NewNRGBA(image.Rect(0, 0, w, h))
				childBase := st
				childBase.opacity = 1
				for _, ch := range n.children {
					doc.renderNode(layer, ch, childBase, viewMat, clipMask)
				}
				compositeLayer(dst, layer, parent.opacity*gOp)
				return
			}
		}
		for _, ch := range n.children {
			doc.renderNode(dst, ch, st, viewMat, clipMask)
		}
		return
	}

	screenMat := viewMat.mul(st.transform)
	invScreen, hasInv := screenMat.inv()
	userSubpaths := nodeToSubpaths(n, svgMatIdentity())
	if len(userSubpaths) == 0 {
		return
	}
	screenSubpaths := transformSubpaths(userSubpaths, screenMat)

	// Bounding box in user space (needed for objectBoundingBox gradients & patterns).
	bx0, by0, bx1, by1 := subpathsBounds(userSubpaths)

	// Fill pass.
	if st.fillSet && !st.fill.none && st.fillOpacity > 0 {
		cov := rasterizeFillCoverage(screenSubpaths, w, h, st.fillEvenOdd)
		doc.compositePaint(dst, cov, clipMask, st.fill, st.opacity*st.fillOpacity, invScreen, hasInv, bx0, by0, bx1, by1)
	}

	// Stroke pass.
	if st.strokeSet && !st.stroke.none && st.strokeOpacity > 0 && st.strokeWidth > 0 {
		sw := st.strokeWidth * screenMat.avgScale()
		if sw > 0.05 {
			cov := rasterizeStrokeCoverage(screenSubpaths, w, h, sw, st.lineCap)
			doc.compositePaint(dst, cov, clipMask, st.stroke, st.opacity*st.strokeOpacity, invScreen, hasInv, bx0, by0, bx1, by1)
		}
	}
}

func (doc *svgDoc) compositePaint(dst *image.NRGBA, cov, clipMask []float64, paint svgPaint, alphaMul float64, invScreen svgMat, hasInv bool, bx0, by0, bx1, by1 float64) {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	var grad *svgGradient
	var pat *svgPattern
	var patImg *image.NRGBA
	var gradInv svgMat
	var patUseInv svgMat
	hasGradInv := false
	hasPatUseInv := false
	if paint.isURL {
		if g, ok := doc.gradients[paint.urlID]; ok {
			grad = g
			if g.hasTransform {
				gradInv, hasGradInv = g.transform.inv()
			}
		} else if p, ok := doc.patterns[paint.urlID]; ok {
			pat = p
			patImg = doc.images[p.imageID]
			if p.hasUseTransform {
				patUseInv, hasPatUseInv = p.useTransform.inv()
			}
		}
	}

	bw := bx1 - bx0
	bh := by1 - by0

	for y := 0; y < h; y++ {
		rowOff := y * w
		pixRow := y * dst.Stride
		py := float64(y) + 0.5
		for x := 0; x < w; x++ {
			c := cov[rowOff+x]
			if c <= 0 {
				continue
			}
			if clipMask != nil {
				c *= clipMask[rowOff+x]
				if c <= 0 {
					continue
				}
			}
			var col svgColor
			switch {
			case !paint.isURL:
				col = paint.col
			case grad != nil && hasInv:
				ux, uy := invScreen.apply(float64(x)+0.5, py)
				col = evalSVGGradient(grad, ux, uy, gradInv, hasGradInv, bx0, by0, bw, bh)
			case pat != nil && patImg != nil && hasInv:
				ux, uy := invScreen.apply(float64(x)+0.5, py)
				col = evalSVGPattern(pat, patImg, ux, uy, patUseInv, hasPatUseInv, bx0, by0, bw, bh)
			default:
				continue
			}
			sa := clamp01(col.a * alphaMul * c)
			if sa <= 0 {
				continue
			}
			blendNRGBAPixel(dst.Pix[pixRow+x*4:pixRow+x*4+4], col.r, col.g, col.b, sa)
		}
	}
}

func compositeLayer(dst, src *image.NRGBA, op float64) {
	if op <= 0 {
		return
	}
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	for y := 0; y < h; y++ {
		sRow := y * src.Stride
		dRow := y * dst.Stride
		for x := 0; x < w; x++ {
			si := sRow + x*4
			sa := (float64(src.Pix[si+3]) / 255.0) * op
			if sa <= 0 {
				continue
			}
			sr := float64(src.Pix[si+0]) / 255.0
			sg := float64(src.Pix[si+1]) / 255.0
			sb := float64(src.Pix[si+2]) / 255.0
			blendNRGBAPixel(dst.Pix[dRow+x*4:dRow+x*4+4], sr, sg, sb, sa)
		}
	}
}

func blendNRGBAPixel(dst []byte, sr, sg, sb, sa float64) {
	da := float64(dst[3]) / 255.0
	outA := sa + da*(1.0-sa)
	if outA <= 1e-6 {
		dst[0], dst[1], dst[2], dst[3] = 0, 0, 0, 0
		return
	}
	dr := float64(dst[0]) / 255.0
	dg := float64(dst[1]) / 255.0
	db := float64(dst[2]) / 255.0
	or := (sr*sa + dr*da*(1.0-sa)) / outA
	og := (sg*sa + dg*da*(1.0-sa)) / outA
	ob := (sb*sa + db*da*(1.0-sa)) / outA
	dst[0] = uint8(math.Round(clamp01(or) * 255.0))
	dst[1] = uint8(math.Round(clamp01(og) * 255.0))
	dst[2] = uint8(math.Round(clamp01(ob) * 255.0))
	dst[3] = uint8(math.Round(clamp01(outA) * 255.0))
}

func evalSVGGradient(g *svgGradient, ux, uy float64, gradInv svgMat, hasGradInv bool, bx0, by0, bw, bh float64) svgColor {
	if len(g.stops) == 0 {
		return svgColor{}
	}
	gx, gy := ux, uy
	if !g.userSpace {
		if bw > 1e-9 {
			gx = (ux - bx0) / bw
		} else {
			gx = 0
		}
		if bh > 1e-9 {
			gy = (uy - by0) / bh
		} else {
			gy = 0
		}
	}
	if hasGradInv {
		gx, gy = gradInv.apply(gx, gy)
	}
	var t float64
	if g.radial {
		r := g.r
		if r <= 1e-9 {
			t = 1
		} else {
			t = math.Hypot(gx-g.cx, gy-g.cy) / r
		}
	} else {
		dx := g.x2 - g.x1
		dy := g.y2 - g.y1
		denom := dx*dx + dy*dy
		if denom <= 1e-12 {
			t = 0
		} else {
			t = ((gx-g.x1)*dx + (gy-g.y1)*dy) / denom
		}
	}
	t = clamp01(t)
	stops := g.stops
	if t <= stops[0].offset {
		return stops[0].col
	}
	last := stops[len(stops)-1]
	if t >= last.offset {
		return last.col
	}
	for i := 0; i+1 < len(stops); i++ {
		s0, s1 := stops[i], stops[i+1]
		if t >= s0.offset && t <= s1.offset {
			span := s1.offset - s0.offset
			f := 0.0
			if span > 1e-9 {
				f = (t - s0.offset) / span
			}
			// Interpolate in premultiplied color space to avoid dark fringes at transparent stops.
			p0a, p1a := s0.col.a, s1.col.a
			oa := p0a + (p1a-p0a)*f
			if oa <= 1e-6 {
				return svgColor{}
			}
			pr := (s0.col.r*p0a + (s1.col.r*p1a-s0.col.r*p0a)*f) / oa
			pg := (s0.col.g*p0a + (s1.col.g*p1a-s0.col.g*p0a)*f) / oa
			pb := (s0.col.b*p0a + (s1.col.b*p1a-s0.col.b*p0a)*f) / oa
			return svgColor{clamp01(pr), clamp01(pg), clamp01(pb), clamp01(oa)}
		}
	}
	return last.col
}

func evalSVGPattern(pat *svgPattern, img *image.NRGBA, ux, uy float64, useInv svgMat, hasUseInv bool, bx0, by0, bw, bh float64) svgColor {
	px, py := ux, uy
	if pat.objectBoundingBox {
		if bw <= 1e-9 || bh <= 1e-9 {
			return svgColor{}
		}
		px = (ux - bx0) / bw
		py = (uy - by0) / bh
	}
	if hasUseInv {
		px, py = useInv.apply(px, py)
	}
	iw, ih := img.Rect.Dx(), img.Rect.Dy()
	if iw <= 0 || ih <= 0 {
		return svgColor{}
	}
	// Bilinear sample from embedded image.
	fx := px - 0.5
	fy := py - 0.5
	if fx < -1 || fy < -1 || fx > float64(iw) || fy > float64(ih) {
		return svgColor{}
	}
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	sample := func(sx, sy int) (r, g, b, a float64) {
		if sx < 0 {
			sx = 0
		} else if sx >= iw {
			sx = iw - 1
		}
		if sy < 0 {
			sy = 0
		} else if sy >= ih {
			sy = ih - 1
		}
		off := sy*img.Stride + sx*4
		a = float64(img.Pix[off+3]) / 255.0
		r = (float64(img.Pix[off+0]) / 255.0) * a
		g = (float64(img.Pix[off+1]) / 255.0) * a
		b = (float64(img.Pix[off+2]) / 255.0) * a
		return
	}
	r00, g00, b00, a00 := sample(x0, y0)
	r10, g10, b10, a10 := sample(x0+1, y0)
	r01, g01, b01, a01 := sample(x0, y0+1)
	r11, g11, b11, a11 := sample(x0+1, y0+1)
	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty
	a := a00*w00 + a10*w10 + a01*w01 + a11*w11
	if a <= 1e-6 {
		return svgColor{}
	}
	r := (r00*w00 + r10*w10 + r01*w01 + r11*w11) / a
	g := (g00*w00 + g10*w10 + g01*w01 + g11*w11) / a
	b := (b00*w00 + b10*w10 + b01*w01 + b11*w11) / a
	return svgColor{clamp01(r), clamp01(g), clamp01(b), clamp01(a)}
}

// --- Geometry Flattening & 4x4 Antialiased Scanline Rasterizer ---

type svgSubpath struct {
	pts    []svgPoint
	closed bool
}

func nodeToSubpaths(n *svgNode, m svgMat) []svgSubpath {
	var raw []svgSubpath
	switch n.tag {
	case "path":
		raw = parseSVGPathD(n.d)
	case "rect":
		if n.w > 0 && n.h > 0 {
			raw = rectToSubpaths(n.x, n.y, n.w, n.h, n.rx, n.ry)
		}
	case "circle":
		if n.r > 0 {
			raw = ellipseToSubpaths(n.cx, n.cy, n.r, n.r)
		}
	case "ellipse":
		if n.rx > 0 && n.ry > 0 {
			raw = ellipseToSubpaths(n.cx, n.cy, n.rx, n.ry)
		}
	case "line":
		raw = []svgSubpath{{pts: []svgPoint{{n.x1, n.y1}, {n.x2, n.y2}}}}
	case "polygon":
		if len(n.points) >= 2 {
			raw = []svgSubpath{{pts: append([]svgPoint(nil), n.points...), closed: true}}
		}
	case "polyline":
		if len(n.points) >= 2 {
			raw = []svgSubpath{{pts: append([]svgPoint(nil), n.points...), closed: false}}
		}
	}
	if m == svgMatIdentity() {
		return raw
	}
	return transformSubpaths(raw, m)
}

func transformSubpaths(src []svgSubpath, m svgMat) []svgSubpath {
	out := make([]svgSubpath, len(src))
	for i, sp := range src {
		pts := make([]svgPoint, len(sp.pts))
		for j, p := range sp.pts {
			pts[j].x, pts[j].y = m.apply(p.x, p.y)
		}
		out[i] = svgSubpath{pts: pts, closed: sp.closed}
	}
	return out
}

func subpathsBounds(sps []svgSubpath) (x0, y0, x1, y1 float64) {
	first := true
	for _, sp := range sps {
		for _, p := range sp.pts {
			if first {
				x0, y0, x1, y1 = p.x, p.y, p.x, p.y
				first = false
				continue
			}
			if p.x < x0 {
				x0 = p.x
			}
			if p.y < y0 {
				y0 = p.y
			}
			if p.x > x1 {
				x1 = p.x
			}
			if p.y > y1 {
				y1 = p.y
			}
		}
	}
	return
}

func rectToSubpaths(x, y, w, h, rx, ry float64) []svgSubpath {
	rx = min(rx, w*0.5)
	ry = min(ry, h*0.5)
	if rx <= 0 || ry <= 0 {
		return []svgSubpath{{
			pts:    []svgPoint{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}},
			closed: true,
		}}
	}
	const k = 0.5522847498307936
	kx, ky := rx*k, ry*k
	var pts []svgPoint
	pts = append(pts, svgPoint{x + rx, y})
	pts = append(pts, svgPoint{x + w - rx, y})
	pts = flattenCubic(pts, x+w-rx, y, x+w-rx+kx, y, x+w, y+ry-ky, x+w, y+ry)
	pts = append(pts, svgPoint{x + w, y + h - ry})
	pts = flattenCubic(pts, x+w, y+h-ry, x+w, y+h-ry+ky, x+w-rx+kx, y+h, x+w-rx, y+h)
	pts = append(pts, svgPoint{x + rx, y + h})
	pts = flattenCubic(pts, x+rx, y+h, x+rx-kx, y+h, x, y+h-ry+ky, x, y+h-ry)
	pts = append(pts, svgPoint{x, y + ry})
	pts = flattenCubic(pts, x, y+ry, x, y+ry-ky, x+rx-kx, y, x+rx, y)
	return []svgSubpath{{pts: pts, closed: true}}
}

func ellipseToSubpaths(cx, cy, rx, ry float64) []svgSubpath {
	const segs = 48
	pts := make([]svgPoint, 0, segs)
	for i := 0; i < segs; i++ {
		ang := (2 * math.Pi * float64(i)) / float64(segs)
		pts = append(pts, svgPoint{cx + rx*math.Cos(ang), cy + ry*math.Sin(ang)})
	}
	return []svgSubpath{{pts: pts, closed: true}}
}

type rasterEdge struct {
	y0, y1 float64
	x0     float64
	invM   float64
	dir    int
}

func rasterizeFillCoverage(sps []svgSubpath, w, h int, evenOdd bool) []float64 {
	cov := make([]float64, w*h)
	var edges []rasterEdge
	addEdge := func(p0, p1 svgPoint) {
		if math.Abs(p0.y-p1.y) < 1e-9 {
			return
		}
		dir := 1
		if p0.y > p1.y {
			p0, p1 = p1, p0
			dir = -1
		}
		if p1.y <= 0 || p0.y >= float64(h) {
			return
		}
		edges = append(edges, rasterEdge{
			y0:   p0.y,
			y1:   p1.y,
			x0:   p0.x,
			invM: (p1.x - p0.x) / (p1.y - p0.y),
			dir:  dir,
		})
	}
	for _, sp := range sps {
		if len(sp.pts) < 2 {
			continue
		}
		for i := 0; i+1 < len(sp.pts); i++ {
			addEdge(sp.pts[i], sp.pts[i+1])
		}
		// SVG fills implicitly close open subpaths.
		addEdge(sp.pts[len(sp.pts)-1], sp.pts[0])
	}
	if len(edges) == 0 {
		return cov
	}

	const ssY = 4
	const invSSY = 1.0 / float64(ssY)
	type crossing struct {
		x   float64
		dir int
	}
	var xs []crossing

	for y := 0; y < h; y++ {
		rowOff := y * w
		for sy := 0; sy < ssY; sy++ {
			scanY := float64(y) + (float64(sy)+0.5)*invSSY
			xs = xs[:0]
			for i := range edges {
				e := &edges[i]
				if scanY >= e.y0 && scanY < e.y1 {
					x := e.x0 + (scanY-e.y0)*e.invM
					xs = append(xs, crossing{x: x, dir: e.dir})
				}
			}
			if len(xs) < 2 {
				continue
			}
			sort.Slice(xs, func(i, j int) bool { return xs[i].x < xs[j].x })
			winding := 0
			for i := 0; i+1 < len(xs); i++ {
				winding += xs[i].dir
				inside := false
				if evenOdd {
					inside = (winding & 1) != 0
				} else {
					inside = winding != 0
				}
				if !inside {
					continue
				}
				xL := xs[i].x
				xR := xs[i+1].x
				if xR <= 0 || xL >= float64(w) || xR <= xL {
					continue
				}
				if xL < 0 {
					xL = 0
				}
				if xR > float64(w) {
					xR = float64(w)
				}
				ix0 := int(math.Floor(xL))
				ix1 := int(math.Floor(xR))
				if ix0 == ix1 {
					if ix0 >= 0 && ix0 < w {
						cov[rowOff+ix0] += (xR - xL) * invSSY
					}
					continue
				}
				if ix0 >= 0 && ix0 < w {
					cov[rowOff+ix0] += (float64(ix0+1) - xL) * invSSY
				}
				for ix := max(0, ix0+1); ix < min(w, ix1); ix++ {
					cov[rowOff+ix] += invSSY
				}
				if ix1 >= 0 && ix1 < w {
					cov[rowOff+ix1] += (xR - float64(ix1)) * invSSY
				}
			}
		}
	}
	for i := range cov {
		if cov[i] > 1 {
			cov[i] = 1
		}
	}
	return cov
}

func rasterizeStrokeCoverage(sps []svgSubpath, w, h int, strokeWidth float64, lineCap string) []float64 {
	cov := make([]float64, w*h)
	half := strokeWidth * 0.5
	if half <= 0 {
		return cov
	}
	type seg struct {
		ax, ay, bx, by float64
		dx, dy, lenSq  float64
	}
	var segs []seg
	addSeg := func(a, b svgPoint) {
		dx := b.x - a.x
		dy := b.y - a.y
		segs = append(segs, seg{a.x, a.y, b.x, b.y, dx, dy, dx*dx + dy*dy})
	}
	for _, sp := range sps {
		if len(sp.pts) < 2 {
			continue
		}
		for i := 0; i+1 < len(sp.pts); i++ {
			addSeg(sp.pts[i], sp.pts[i+1])
		}
		if sp.closed {
			addSeg(sp.pts[len(sp.pts)-1], sp.pts[0])
		}
	}
	if len(segs) == 0 {
		return cov
	}
	pad := half + 1.5
	for _, sg := range segs {
		minX := max(0, int(math.Floor(min(sg.ax, sg.bx)-pad)))
		maxX := min(w-1, int(math.Ceil(max(sg.ax, sg.bx)+pad)))
		minY := max(0, int(math.Floor(min(sg.ay, sg.by)-pad)))
		maxY := min(h-1, int(math.Ceil(max(sg.ay, sg.by)+pad)))
		roundCap := lineCap == "" || lineCap == "round"
		for y := minY; y <= maxY; y++ {
			py := float64(y) + 0.5
			rowOff := y * w
			for x := minX; x <= maxX; x++ {
				px := float64(x) + 0.5
				var dist float64
				if sg.lenSq <= 1e-12 {
					dist = math.Hypot(px-sg.ax, py-sg.ay)
				} else {
					t := ((px-sg.ax)*sg.dx + (py-sg.ay)*sg.dy) / sg.lenSq
					if !roundCap && (t < 0 || t > 1) {
						continue
					}
					if t < 0 {
						t = 0
					} else if t > 1 {
						t = 1
					}
					cx := sg.ax + t*sg.dx
					cy := sg.ay + t*sg.dy
					dist = math.Hypot(px-cx, py-cy)
				}
				c := clamp01(half + 0.5 - dist)
				if c > cov[rowOff+x] {
					cov[rowOff+x] = c
				}
			}
		}
	}
	return cov
}

// --- SVG Path `d` Tokenizer & Parser ---

type svgPathScanner struct {
	s string
	i int
}

func (p *svgPathScanner) skipSep() {
	for p.i < len(p.s) {
		ch := p.s[p.i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == ',' {
			p.i++
		} else {
			break
		}
	}
}

func (p *svgPathScanner) hasMore() bool {
	p.skipSep()
	return p.i < len(p.s)
}

func (p *svgPathScanner) peekIsCmd() bool {
	p.skipSep()
	if p.i >= len(p.s) {
		return false
	}
	ch := p.s[p.i]
	return (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')
}

func (p *svgPathScanner) readCmd() byte {
	p.skipSep()
	ch := p.s[p.i]
	p.i++
	return ch
}

func (p *svgPathScanner) readFlag() (int, bool) {
	p.skipSep()
	if p.i >= len(p.s) {
		return 0, false
	}
	ch := p.s[p.i]
	if ch == '0' {
		p.i++
		return 0, true
	}
	if ch == '1' {
		p.i++
		return 1, true
	}
	return 0, false
}

func (p *svgPathScanner) readFloat() (float64, bool) {
	p.skipSep()
	start := p.i
	if p.i >= len(p.s) {
		return 0, false
	}
	if p.s[p.i] == '+' || p.s[p.i] == '-' {
		p.i++
	}
	digits := false
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
		digits = true
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
			digits = true
		}
	}
	if !digits {
		p.i = start
		return 0, false
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		expPos := p.i
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		expDigits := false
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
			expDigits = true
		}
		if !expDigits {
			p.i = expPos
		}
	}
	v, err := strconv.ParseFloat(p.s[start:p.i], 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseSVGPathD(d string) []svgSubpath {
	sc := svgPathScanner{s: d}
	var out []svgSubpath
	var cur []svgPoint
	var cx, cy float64
	var sx, sy float64
	var lastCtrlX, lastCtrlY float64
	var lastCmd byte
	var cmd byte

	flush := func(closed bool) {
		if len(cur) > 0 {
			out = append(out, svgSubpath{pts: cur, closed: closed})
			cur = nil
		}
	}

	ensureStart := func() {
		if len(cur) == 0 {
			cur = append(cur, svgPoint{cx, cy})
		}
	}

	for sc.hasMore() {
		if sc.peekIsCmd() {
			cmd = sc.readCmd()
		} else if cmd == 0 {
			break
		}
		switch cmd {
		case 'M', 'm':
			x, ok1 := sc.readFloat()
			y, ok2 := sc.readFloat()
			if !ok1 || !ok2 {
				return out
			}
			if cmd == 'm' {
				x += cx
				y += cy
			}
			flush(false)
			cx, cy = x, y
			sx, sy = x, y
			cur = append(cur, svgPoint{cx, cy})
			lastCtrlX, lastCtrlY = cx, cy
			lastCmd = cmd
			if cmd == 'M' {
				cmd = 'L'
			} else {
				cmd = 'l'
			}
		case 'L', 'l':
			x, ok1 := sc.readFloat()
			y, ok2 := sc.readFloat()
			if !ok1 || !ok2 {
				return out
			}
			if cmd == 'l' {
				x += cx
				y += cy
			}
			ensureStart()
			cx, cy = x, y
			cur = append(cur, svgPoint{cx, cy})
			lastCtrlX, lastCtrlY = cx, cy
			lastCmd = cmd
		case 'H', 'h':
			x, ok := sc.readFloat()
			if !ok {
				return out
			}
			if cmd == 'h' {
				x += cx
			}
			ensureStart()
			cx = x
			cur = append(cur, svgPoint{cx, cy})
			lastCtrlX, lastCtrlY = cx, cy
			lastCmd = cmd
		case 'V', 'v':
			y, ok := sc.readFloat()
			if !ok {
				return out
			}
			if cmd == 'v' {
				y += cy
			}
			ensureStart()
			cy = y
			cur = append(cur, svgPoint{cx, cy})
			lastCtrlX, lastCtrlY = cx, cy
			lastCmd = cmd
		case 'C', 'c':
			x1, ok1 := sc.readFloat()
			y1, ok2 := sc.readFloat()
			x2, ok3 := sc.readFloat()
			y2, ok4 := sc.readFloat()
			x, ok5 := sc.readFloat()
			y, ok6 := sc.readFloat()
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
				return out
			}
			if cmd == 'c' {
				x1 += cx
				y1 += cy
				x2 += cx
				y2 += cy
				x += cx
				y += cy
			}
			ensureStart()
			cur = flattenCubic(cur, cx, cy, x1, y1, x2, y2, x, y)
			lastCtrlX, lastCtrlY = x2, y2
			cx, cy = x, y
			lastCmd = cmd
		case 'S', 's':
			x2, ok1 := sc.readFloat()
			y2, ok2 := sc.readFloat()
			x, ok3 := sc.readFloat()
			y, ok4 := sc.readFloat()
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return out
			}
			if cmd == 's' {
				x2 += cx
				y2 += cy
				x += cx
				y += cy
			}
			ensureStart()
			x1, y1 := cx, cy
			if lastCmd == 'C' || lastCmd == 'c' || lastCmd == 'S' || lastCmd == 's' {
				x1 = 2*cx - lastCtrlX
				y1 = 2*cy - lastCtrlY
			}
			cur = flattenCubic(cur, cx, cy, x1, y1, x2, y2, x, y)
			lastCtrlX, lastCtrlY = x2, y2
			cx, cy = x, y
			lastCmd = cmd
		case 'Q', 'q':
			x1, ok1 := sc.readFloat()
			y1, ok2 := sc.readFloat()
			x, ok3 := sc.readFloat()
			y, ok4 := sc.readFloat()
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return out
			}
			if cmd == 'q' {
				x1 += cx
				y1 += cy
				x += cx
				y += cy
			}
			ensureStart()
			cur = flattenQuad(cur, cx, cy, x1, y1, x, y)
			lastCtrlX, lastCtrlY = x1, y1
			cx, cy = x, y
			lastCmd = cmd
		case 'T', 't':
			x, ok1 := sc.readFloat()
			y, ok2 := sc.readFloat()
			if !ok1 || !ok2 {
				return out
			}
			if cmd == 't' {
				x += cx
				y += cy
			}
			ensureStart()
			x1, y1 := cx, cy
			if lastCmd == 'Q' || lastCmd == 'q' || lastCmd == 'T' || lastCmd == 't' {
				x1 = 2*cx - lastCtrlX
				y1 = 2*cy - lastCtrlY
			}
			cur = flattenQuad(cur, cx, cy, x1, y1, x, y)
			lastCtrlX, lastCtrlY = x1, y1
			cx, cy = x, y
			lastCmd = cmd
		case 'A', 'a':
			rx, ok1 := sc.readFloat()
			ry, ok2 := sc.readFloat()
			rot, ok3 := sc.readFloat()
			largeArc, ok4 := sc.readFlag()
			sweep, ok5 := sc.readFlag()
			x, ok6 := sc.readFloat()
			y, ok7 := sc.readFloat()
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
				return out
			}
			if cmd == 'a' {
				x += cx
				y += cy
			}
			ensureStart()
			cur = flattenArc(cur, cx, cy, rx, ry, rot, largeArc != 0, sweep != 0, x, y)
			cx, cy = x, y
			lastCtrlX, lastCtrlY = cx, cy
			lastCmd = cmd
		case 'Z', 'z':
			cx, cy = sx, sy
			lastCtrlX, lastCtrlY = cx, cy
			lastCmd = cmd
			flush(true)
			cmd = 0
		default:
			return out
		}
	}
	flush(false)
	return out
}

func flattenCubic(dst []svgPoint, x0, y0, x1, y1, x2, y2, x3, y3 float64) []svgPoint {
	const tol = 0.08
	var rec func(ax, ay, bx, by, cx, cy, dx, dy float64, depth int)
	rec = func(ax, ay, bx, by, cx, cy, dx, dy float64, depth int) {
		if depth >= 10 {
			dst = append(dst, svgPoint{dx, dy})
			return
		}
		// Flatness check: distance of control points to chord.
		ux := 3*bx - 2*ax - dx
		uy := 3*by - 2*ay - dy
		vx := 3*cx - 2*dx - ax
		vy := 3*cy - 2*dy - ay
		ux *= ux
		uy *= uy
		vx *= vx
		vy *= vy
		if ux < vx {
			ux = vx
		}
		if uy < vy {
			uy = vy
		}
		if ux+uy <= 16*tol*tol {
			dst = append(dst, svgPoint{dx, dy})
			return
		}
		abx, aby := (ax+bx)*0.5, (ay+by)*0.5
		bcx, bcy := (bx+cx)*0.5, (by+cy)*0.5
		cdx, cdy := (cx+dx)*0.5, (cy+dy)*0.5
		abcx, abcy := (abx+bcx)*0.5, (aby+bcy)*0.5
		bcdx, bcdy := (bcx+cdx)*0.5, (bcy+cdy)*0.5
		midx, midy := (abcx+bcdx)*0.5, (abcy+bcdy)*0.5
		rec(ax, ay, abx, aby, abcx, abcy, midx, midy, depth+1)
		rec(midx, midy, bcdx, bcdy, cdx, cdy, dx, dy, depth+1)
	}
	rec(x0, y0, x1, y1, x2, y2, x3, y3, 0)
	return dst
}

func flattenQuad(dst []svgPoint, x0, y0, x1, y1, x2, y2 float64) []svgPoint {
	c1x := x0 + (2.0/3.0)*(x1-x0)
	c1y := y0 + (2.0/3.0)*(y1-y0)
	c2x := x2 + (2.0/3.0)*(x1-x2)
	c2y := y2 + (2.0/3.0)*(y1-y2)
	return flattenCubic(dst, x0, y0, c1x, c1y, c2x, c2y, x2, y2)
}

// flattenArc converts an SVG elliptical arc (W3C F.6.5/F.6.6) into line segments.
func flattenArc(dst []svgPoint, x1, y1, rx, ry, phiDeg float64, largeArc, sweep bool, x2, y2 float64) []svgPoint {
	if math.Hypot(x2-x1, y2-y1) < 1e-9 {
		return dst
	}
	rx = math.Abs(rx)
	ry = math.Abs(ry)
	if rx < 1e-9 || ry < 1e-9 {
		return append(dst, svgPoint{x2, y2})
	}
	phi := phiDeg * math.Pi / 180.0
	cosPhi, sinPhi := math.Cos(phi), math.Sin(phi)
	dx2 := (x1 - x2) * 0.5
	dy2 := (y1 - y2) * 0.5
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2

	rxSq := rx * rx
	rySq := ry * ry
	x1pSq := x1p * x1p
	y1pSq := y1p * y1p

	lambda := x1pSq/rxSq + y1pSq/rySq
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx *= s
		ry *= s
		rxSq = rx * rx
		rySq = ry * ry
	}
	num := rxSq*rySq - rxSq*y1pSq - rySq*x1pSq
	den := rxSq*y1pSq + rySq*x1pSq
	if num < 0 {
		num = 0
	}
	coef := 0.0
	if den > 1e-12 {
		coef = math.Sqrt(num / den)
	}
	if largeArc == sweep {
		coef = -coef
	}
	cxp := coef * (rx * y1p / ry)
	cyp := coef * (-ry * x1p / rx)

	cx := cosPhi*cxp - sinPhi*cyp + (x1+x2)*0.5
	cy := sinPhi*cxp + cosPhi*cyp + (y1+y2)*0.5

	vecAngle := func(ux, uy, vx, vy float64) float64 {
		dot := ux*vx + uy*vy
		lenProd := math.Hypot(ux, uy) * math.Hypot(vx, vy)
		if lenProd < 1e-12 {
			return 0
		}
		v := dot / lenProd
		if v < -1 {
			v = -1
		} else if v > 1 {
			v = 1
		}
		ang := math.Acos(v)
		if ux*vy-uy*vx < 0 {
			ang = -ang
		}
		return ang
	}

	ux := (x1p - cxp) / rx
	uy := (y1p - cyp) / ry
	vx := (-x1p - cxp) / rx
	vy := (-y1p - cyp) / ry
	theta1 := vecAngle(1, 0, ux, uy)
	dTheta := vecAngle(ux, uy, vx, vy)
	if !sweep && dTheta > 0 {
		dTheta -= 2 * math.Pi
	} else if sweep && dTheta < 0 {
		dTheta += 2 * math.Pi
	}

	steps := max(4, int(math.Ceil(math.Abs(dTheta)/(math.Pi/16.0))))
	for i := 1; i <= steps; i++ {
		ang := theta1 + dTheta*float64(i)/float64(steps)
		ca, sa := math.Cos(ang), math.Sin(ang)
		px := cosPhi*rx*ca - sinPhi*ry*sa + cx
		py := sinPhi*rx*ca + cosPhi*ry*sa + cy
		dst = append(dst, svgPoint{px, py})
	}
	return dst
}

// --- Attribute Parsers ---

func parseSVGLen(s string, def float64) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return def
	}
	s = strings.TrimSuffix(s, "px")
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil {
			return def
		}
		return v / 100.0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return def
	}
	return v
}

func parseSVGCoord(s string, def float64) float64 { return parseSVGLen(s, def) }

func parseSVGOffset(s string) float64 {
	return clamp01(parseSVGLen(s, 0))
}

func parseSVGFloatList(s string) []float64 {
	sc := svgPathScanner{s: s}
	var out []float64
	for sc.hasMore() {
		v, ok := sc.readFloat()
		if !ok {
			sc.i++
			continue
		}
		out = append(out, v)
	}
	return out
}

func parseSVGURLID(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "url(") {
		return ""
	}
	end := strings.IndexByte(s, ')')
	if end < 0 {
		return ""
	}
	inner := strings.TrimSpace(s[4:end])
	inner = strings.Trim(inner, `"'`)
	return strings.TrimPrefix(inner, "#")
}

func parseSVGPaint(s string) svgPaint {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "none") || strings.EqualFold(s, "transparent") {
		return svgPaint{none: true}
	}
	if id := parseSVGURLID(s); id != "" {
		return svgPaint{isURL: true, urlID: id}
	}
	if col, ok := parseSVGColor(s); ok {
		return svgPaint{col: col}
	}
	return svgPaint{none: true}
}

func parseSVGColor(s string) (svgColor, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "", "none", "transparent":
		return svgColor{}, false
	case "white":
		return svgColor{1, 1, 1, 1}, true
	case "black":
		return svgColor{0, 0, 0, 1}, true
	case "red":
		return svgColor{1, 0, 0, 1}, true
	case "green":
		return svgColor{0, 0.502, 0, 1}, true
	case "blue":
		return svgColor{0, 0, 1, 1}, true
	case "yellow":
		return svgColor{1, 1, 0, 1}, true
	case "orange":
		return svgColor{1, 0.647, 0, 1}, true
	case "gray", "grey":
		return svgColor{0.502, 0.502, 0.502, 1}, true
	}
	if strings.HasPrefix(s, "#") {
		hex := s[1:]
		switch len(hex) {
		case 3:
			r, e1 := strconv.ParseUint(hex[0:1]+hex[0:1], 16, 8)
			g, e2 := strconv.ParseUint(hex[1:2]+hex[1:2], 16, 8)
			b, e3 := strconv.ParseUint(hex[2:3]+hex[2:3], 16, 8)
			if e1 == nil && e2 == nil && e3 == nil {
				return svgColor{float64(r) / 255, float64(g) / 255, float64(b) / 255, 1}, true
			}
		case 4:
			r, e1 := strconv.ParseUint(hex[0:1]+hex[0:1], 16, 8)
			g, e2 := strconv.ParseUint(hex[1:2]+hex[1:2], 16, 8)
			b, e3 := strconv.ParseUint(hex[2:3]+hex[2:3], 16, 8)
			a, e4 := strconv.ParseUint(hex[3:4]+hex[3:4], 16, 8)
			if e1 == nil && e2 == nil && e3 == nil && e4 == nil {
				return svgColor{float64(r) / 255, float64(g) / 255, float64(b) / 255, float64(a) / 255}, true
			}
		case 6:
			v, err := strconv.ParseUint(hex, 16, 32)
			if err == nil {
				c := color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
				return svgColor{float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255, 1}, true
			}
		case 8:
			v, err := strconv.ParseUint(hex, 16, 32)
			if err == nil {
				return svgColor{float64(uint8(v>>24)) / 255, float64(uint8(v>>16)) / 255, float64(uint8(v>>8)) / 255, float64(uint8(v)) / 255}, true
			}
		}
		return svgColor{}, false
	}
	if strings.HasPrefix(s, "rgb(") || strings.HasPrefix(s, "rgba(") {
		open := strings.IndexByte(s, '(')
		close := strings.LastIndexByte(s, ')')
		if open >= 0 && close > open {
			nums := parseSVGFloatList(s[open+1 : close])
			if len(nums) >= 3 {
				a := 1.0
				if len(nums) >= 4 {
					a = clamp01(nums[3])
				}
				return svgColor{clamp01(nums[0] / 255), clamp01(nums[1] / 255), clamp01(nums[2] / 255), a}, true
			}
		}
	}
	return svgColor{}, false
}

func parseSVGTransform(s string) svgMat {
	cur := svgMatIdentity()
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == ',') {
			i++
		}
		if i >= len(s) {
			break
		}
		open := strings.IndexByte(s[i:], '(')
		if open < 0 {
			break
		}
		name := strings.TrimSpace(s[i : i+open])
		rest := s[i+open+1:]
		close := strings.IndexByte(rest, ')')
		if close < 0 {
			break
		}
		args := parseSVGFloatList(rest[:close])
		i = i + open + 1 + close + 1
		var t svgMat
		switch name {
		case "matrix":
			if len(args) >= 6 {
				t = svgMat{args[0], args[1], args[2], args[3], args[4], args[5]}
			} else {
				continue
			}
		case "translate":
			if len(args) >= 1 {
				ty := 0.0
				if len(args) >= 2 {
					ty = args[1]
				}
				t = svgMat{1, 0, 0, 1, args[0], ty}
			} else {
				continue
			}
		case "scale":
			if len(args) >= 1 {
				sy := args[0]
				if len(args) >= 2 {
					sy = args[1]
				}
				t = svgMat{args[0], 0, 0, sy, 0, 0}
			} else {
				continue
			}
		case "rotate":
			if len(args) >= 1 {
				rad := args[0] * math.Pi / 180.0
				cs, sn := math.Cos(rad), math.Sin(rad)
				rot := svgMat{cs, sn, -sn, cs, 0, 0}
				if len(args) >= 3 {
					cx, cy := args[1], args[2]
					t = svgMat{1, 0, 0, 1, cx, cy}.mul(rot).mul(svgMat{1, 0, 0, 1, -cx, -cy})
				} else {
					t = rot
				}
			} else {
				continue
			}
		case "skewX":
			if len(args) >= 1 {
				t = svgMat{1, 0, math.Tan(args[0] * math.Pi / 180.0), 1, 0, 0}
			} else {
				continue
			}
		case "skewY":
			if len(args) >= 1 {
				t = svgMat{1, math.Tan(args[0] * math.Pi / 180.0), 0, 1, 0, 0}
			} else {
				continue
			}
		default:
			continue
		}
		cur = cur.mul(t)
	}
	return cur
}
