package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// ---------- generic XML tree ----------

type node struct {
	name     string // local name
	space    string
	attrs    map[string]string // keyed "local" and "prefix:local" (inkscape:label, etc.)
	children []*node
	text     string
}

func parseXML(r io.Reader) (*node, error) {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	var stack []*node
	var root *node
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{name: t.Name.Local, space: t.Name.Space, attrs: map[string]string{}}
			for _, a := range t.Attr {
				key := a.Name.Local
				switch {
				case strings.Contains(a.Name.Space, "inkscape"):
					key = "inkscape:" + a.Name.Local
				case strings.Contains(a.Name.Space, "sodipodi"):
					key = "sodipodi:" + a.Name.Local
				case strings.Contains(a.Name.Space, "xlink"):
					key = "xlink:" + a.Name.Local
				case a.Name.Space == "inkscape" || a.Name.Space == "sodipodi" || a.Name.Space == "xlink":
					key = a.Name.Space + ":" + a.Name.Local
				}
				n.attrs[key] = a.Value
			}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			} else {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += string(t)
			}
		}
	}
	if root == nil || root.name != "svg" {
		return nil, fmt.Errorf("not an SVG document")
	}
	return root, nil
}

// ---------- affine transforms ----------

type mat [6]float64 // a b c d e f  →  x' = a x + c y + e ; y' = b x + d y + f

var identity = mat{1, 0, 0, 1, 0, 0}

func (m mat) mul(n mat) mat { // m · n  (apply n first)
	return mat{
		m[0]*n[0] + m[2]*n[1],
		m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3],
		m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4],
		m[1]*n[4] + m[3]*n[5] + m[5],
	}
}

func (m mat) apply(p pt) pt {
	return pt{m[0]*p[0] + m[2]*p[1] + m[4], m[1]*p[0] + m[3]*p[1] + m[5]}
}

func (m mat) scale() float64 { return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2])) }

var tfRe = regexp.MustCompile(`(matrix|translate|scale|rotate|skewX|skewY)\s*\(([^)]*)\)`)

func parseTransform(s string) mat {
	m := identity
	for _, g := range tfRe.FindAllStringSubmatch(s, -1) {
		v := parseNumberList(g[2])
		var t mat = identity
		switch g[1] {
		case "matrix":
			if len(v) == 6 {
				t = mat{v[0], v[1], v[2], v[3], v[4], v[5]}
			}
		case "translate":
			if len(v) >= 1 {
				t[4] = v[0]
			}
			if len(v) >= 2 {
				t[5] = v[1]
			}
		case "scale":
			if len(v) >= 1 {
				t[0], t[3] = v[0], v[0]
			}
			if len(v) >= 2 {
				t[3] = v[1]
			}
		case "rotate":
			if len(v) >= 1 {
				a := v[0] * math.Pi / 180
				r := mat{math.Cos(a), math.Sin(a), -math.Sin(a), math.Cos(a), 0, 0}
				if len(v) >= 3 {
					t = mat{1, 0, 0, 1, v[1], v[2]}.mul(r).mul(mat{1, 0, 0, 1, -v[1], -v[2]})
				} else {
					t = r
				}
			}
		case "skewX":
			if len(v) >= 1 {
				t[2] = math.Tan(v[0] * math.Pi / 180)
			}
		case "skewY":
			if len(v) >= 1 {
				t[1] = math.Tan(v[0] * math.Pi / 180)
			}
		}
		m = m.mul(t)
	}
	return m
}

// ---------- lengths / units ----------

var unitPx = map[string]float64{
	"": 1, "px": 1, "in": 96, "cm": 96 / 2.54, "mm": 96 / 25.4, "pt": 96.0 / 72, "pc": 16,
	"q": 96 / 101.6,
}

var lenRe = regexp.MustCompile(`^\s*([-+]?[0-9]*\.?[0-9]+(?:[eE][-+]?[0-9]+)?)\s*([a-zA-Z%]*)\s*$`)

// parseLength returns value, unit, px-equivalent, ok.
func parseLength(s string) (float64, string, float64, bool) {
	m := lenRe.FindStringSubmatch(s)
	if m == nil {
		return 0, "", 0, false
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	u := strings.ToLower(m[2])
	f, ok := unitPx[u]
	if !ok { // %, em, ex: not resolvable at the root
		return v, u, 0, false
	}
	return v, u, v * f, true
}

func attrF(n *node, k string, def float64) float64 {
	if s, ok := n.attrs[k]; ok {
		if _, _, px, ok := parseLength(s); ok {
			return px
		}
	}
	return def
}

// ---------- styles ----------

type style map[string]string

var inheritable = map[string]bool{
	"stroke": true, "stroke-width": true, "stroke-opacity": true,
	"fill": true, "fill-opacity": true, "color": true, "visibility": true,
}

func parseDecls(s string) style {
	st := style{}
	for _, d := range strings.Split(s, ";") {
		kv := strings.SplitN(d, ":", 2)
		if len(kv) == 2 {
			st[trimLower(kv[0])] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(kv[1]), "!important"))
		}
	}
	return st
}

// Very small CSS support: rules of the form ".a, #b, path { decls }" —
// enough for Illustrator/Figma exports that use <style> class rules.
type cssRule struct {
	sel   string
	decls style
}

var cssRuleRe = regexp.MustCompile(`([^{}]+)\{([^}]*)\}`)
var cssCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)

func collectCSS(n *node, out *[]cssRule) {
	if n.name == "style" {
		txt := cssCommentRe.ReplaceAllString(n.text, "")
		for _, m := range cssRuleRe.FindAllStringSubmatch(txt, -1) {
			d := parseDecls(m[2])
			for _, sel := range strings.Split(m[1], ",") {
				*out = append(*out, cssRule{strings.TrimSpace(sel), d})
			}
		}
	}
	for _, c := range n.children {
		collectCSS(c, out)
	}
}

var presentationAttrs = []string{
	"stroke", "stroke-width", "stroke-opacity", "fill", "fill-opacity",
	"opacity", "display", "visibility", "color",
}

// computeStyle: inherited props from parent, then presentation attrs,
// then CSS rules, then style="" (increasing precedence).
func computeStyle(n *node, parent style, css []cssRule) style {
	st := style{}
	for k, v := range parent {
		if inheritable[k] {
			st[k] = v
		}
	}
	for _, k := range presentationAttrs {
		if v, ok := n.attrs[k]; ok {
			st[k] = strings.TrimSpace(v)
		}
	}
	classes := strings.Fields(n.attrs["class"])
	for _, r := range css {
		match := false
		switch {
		case strings.HasPrefix(r.sel, "."):
			for _, c := range classes {
				if "."+c == r.sel {
					match = true
				}
			}
		case strings.HasPrefix(r.sel, "#"):
			match = "#"+n.attrs["id"] == r.sel
		default:
			match = r.sel == n.name
		}
		if match {
			for k, v := range r.decls {
				st[k] = v
			}
		}
	}
	for k, v := range parseDecls(n.attrs["style"]) {
		st[k] = v
	}
	return st
}

func (s style) num(k string, def float64) float64 {
	v, ok := s[k]
	if !ok {
		return def
	}
	if strings.HasSuffix(v, "%") {
		f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
		if err == nil {
			return f / 100
		}
		return def
	}
	if _, _, px, ok := parseLength(v); ok {
		return px
	}
	return def
}

func (s style) hidden() bool {
	return trimLower(s["display"]) == "none" || trimLower(s["visibility"]) == "hidden" ||
		trimLower(s["visibility"]) == "collapse"
}

// ---------- colors ----------

var namedColors = map[string]string{
	"black": "#000000", "white": "#ffffff", "red": "#ff0000", "green": "#008000",
	"blue": "#0000ff", "yellow": "#ffff00", "cyan": "#00ffff", "aqua": "#00ffff",
	"magenta": "#ff00ff", "fuchsia": "#ff00ff", "gray": "#808080", "grey": "#808080",
	"silver": "#c0c0c0", "maroon": "#800000", "olive": "#808000", "lime": "#00ff00",
	"navy": "#000080", "purple": "#800080", "teal": "#008080", "orange": "#ffa500",
	"brown": "#a52a2a", "pink": "#ffc0cb", "gold": "#ffd700", "darkgray": "#a9a9a9",
	"lightgray": "#d3d3d3", "darkgrey": "#a9a9a9", "lightgrey": "#d3d3d3",
}

var rgbRe = regexp.MustCompile(`rgba?\(\s*([\d.]+%?)[\s,]+([\d.]+%?)[\s,]+([\d.]+%?)(?:[\s,/]+([\d.]+%?))?\s*\)`)

// parseColor returns "#rrggbb", alpha, ok. ok=false for none / url(...) / unknown.
func parseColor(v string, current string) (string, float64, bool) {
	v = trimLower(v)
	if v == "" || v == "none" || v == "transparent" {
		return "", 0, false
	}
	if v == "currentcolor" {
		return parseColor(current, "#000000")
	}
	if strings.HasPrefix(v, "url(") {
		// gradient/pattern: fall back to an explicit fallback colour if given
		if i := strings.Index(v, ")"); i >= 0 && strings.TrimSpace(v[i+1:]) != "" {
			return parseColor(v[i+1:], current)
		}
		return "#808080", 1, true // gradients become mid-gray rather than vanishing
	}
	if c, ok := namedColors[v]; ok {
		return c, 1, true
	}
	if strings.HasPrefix(v, "#") {
		h := v[1:]
		switch len(h) {
		case 3, 4:
			c := "#" + string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
			a := 1.0
			if len(h) == 4 {
				x, _ := strconv.ParseUint(string([]byte{h[3], h[3]}), 16, 8)
				a = float64(x) / 255
			}
			return c, a, true
		case 6, 8:
			a := 1.0
			if len(h) == 8 {
				x, _ := strconv.ParseUint(h[6:], 16, 8)
				a = float64(x) / 255
			}
			return "#" + h[:6], a, true
		}
	}
	if m := rgbRe.FindStringSubmatch(v); m != nil {
		comp := func(s string) int {
			if strings.HasSuffix(s, "%") {
				f, _ := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
				return int(math.Round(f * 2.55))
			}
			f, _ := strconv.ParseFloat(s, 64)
			return int(math.Round(f))
		}
		a := 1.0
		if m[4] != "" {
			if strings.HasSuffix(m[4], "%") {
				f, _ := strconv.ParseFloat(strings.TrimSuffix(m[4], "%"), 64)
				a = f / 100
			} else {
				a, _ = strconv.ParseFloat(m[4], 64)
			}
		}
		return fmt.Sprintf("#%02x%02x%02x", clamp8(comp(m[1])), clamp8(comp(m[2])), clamp8(comp(m[3]))), a, true
	}
	return "", 0, false
}

func clamp8(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

// ---------- converter ----------

type Options struct {
	FillOutlineWidth float64 // px width used when a shape has fill but no stroke
	TolerancePx      float64 // max curve-flattening error in output px
	SkipFillOnly     bool
	IncludeHidden    bool
}

type converter struct {
	opt      Options
	css      []cssRule
	ids      map[string]*node
	warnings map[string]int
}

func (c *converter) warn(s string) { c.warnings[s]++ }

func indexIDs(n *node, m map[string]*node) {
	if id := n.attrs["id"]; id != "" {
		m[id] = n
	}
	for _, ch := range n.children {
		indexIDs(ch, m)
	}
}

func isInkscapeLayer(n *node) bool {
	return n.name == "g" && n.attrs["inkscape:groupmode"] == "layer"
}

func layerName(n *node, fallback string) string {
	for _, k := range []string{"inkscape:label", "data-name", "id"} {
		if v := strings.TrimSpace(n.attrs[k]); v != "" {
			return v
		}
	}
	return fallback
}

func hasInkscapeLayers(n *node) bool {
	if isInkscapeLayer(n) {
		return true
	}
	for _, c := range n.children {
		if hasInkscapeLayers(c) {
			return true
		}
	}
	return false
}

var skipContainers = map[string]bool{
	"defs": true, "style": true, "metadata": true, "title": true, "desc": true,
	"clipPath": true, "mask": true, "marker": true, "pattern": true, "symbol": true,
	"linearGradient": true, "radialGradient": true, "filter": true, "namedview": true,
	"script": true,
}

func ConvertSVG(path string, opt Options) (*Document, map[string]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	root, err := parseXML(f)
	if err != nil {
		return nil, nil, err
	}
	c := &converter{opt: opt, ids: map[string]*node{}, warnings: map[string]int{}}
	collectCSS(root, &c.css)
	indexIDs(root, c.ids)

	doc := &Document{Source: path}
	rootM := c.setupCanvas(root, &doc.Canvas)
	if opt.TolerancePx > 0 && doc.Canvas.UserToPx > 0 {
		flattenTol = opt.TolerancePx / doc.Canvas.UserToPx
	}
	rootStyle := computeStyle(root, style{"fill": "black", "stroke": "none", "stroke-width": "1"}, c.css)

	inkscape := hasInkscapeLayers(root)

	type pending struct {
		n      *node
		name   string
		m      mat
		st     style
		parent float64
	}
	var layers []pending
	var looseNodes []*node

	var findLayers func(n *node, m mat, st style, prefix string, op float64)
	findLayers = func(n *node, m mat, st style, prefix string, op float64) {
		for _, ch := range n.children {
			if skipContainers[ch.name] {
				continue
			}
			cm := m.mul(parseTransform(ch.attrs["transform"]))
			cs := computeStyle(ch, st, c.css)
			switch {
			case inkscape && isInkscapeLayer(ch):
				name := layerName(ch, fmt.Sprintf("Layer %d", len(layers)+1))
				if prefix != "" {
					name = prefix + " / " + name
				}
				layers = append(layers, pending{ch, name, cm, cs, op})
				// sub-layers become their own (flattened) layers, named "Parent / Child"
				findLayers(ch, cm, cs, name, op*cs.num("opacity", 1))
			case !inkscape && n == root && ch.name == "g":
				layers = append(layers, pending{ch, layerName(ch, fmt.Sprintf("Layer %d", len(layers)+1)), cm, cs, 1})
			case n == root:
				looseNodes = append(looseNodes, ch)
			}
		}
	}
	findLayers(root, rootM, rootStyle, "", 1)

	if len(looseNodes) > 0 || len(layers) == 0 {
		l := Layer{Name: "Layer 1", Visible: true, Opacity: 1}
		for _, ch := range looseNodes {
			c.walk(ch, rootM, rootStyle, &l, inkscape)
		}
		if len(l.Strokes) > 0 || len(layers) == 0 {
			doc.Layers = append(doc.Layers, l)
		}
	}
	for _, p := range layers {
		l := Layer{Name: p.name, Visible: !p.st.hidden(), Opacity: round(p.parent*p.st.num("opacity", 1), 4)}
		st := p.st
		if !l.Visible { // keep hidden layers, but walk their content as visible
			st = style{}
			for k, v := range p.st {
				st[k] = v
			}
			delete(st, "display")
			delete(st, "visibility")
		}
		delete(st, "opacity") // layer opacity lives on the layer, not on each stroke
		for _, ch := range p.n.children {
			c.walk(ch, p.m, st, &l, inkscape)
		}
		doc.Layers = append(doc.Layers, l)
	}
	return doc, c.warnings, nil
}

// setupCanvas reads width/height/viewBox and returns the user-unit → px matrix.
func (c *converter) setupCanvas(root *node, cv *Canvas) mat {
	vb := parseNumberList(root.attrs["viewBox"])
	hasVB := len(vb) == 4 && vb[2] > 0 && vb[3] > 0

	wv, wu, wpx, wok := parseLength(root.attrs["width"])
	hv, hu, hpx, hok := parseLength(root.attrs["height"])

	switch {
	case wok && hok:
	case hasVB && wok: // keep aspect ratio from viewBox
		hpx, hv, hu = wpx*vb[3]/vb[2], wv*vb[3]/vb[2], wu
		hok = true
	case hasVB && hok:
		wpx, wv, wu = hpx*vb[2]/vb[3], hv*vb[2]/vb[3], hu
		wok = true
	case hasVB:
		wpx, hpx, wv, hv, wu, hu = vb[2], vb[3], vb[2], vb[3], "px", "px"
	default:
		wpx, hpx, wv, hv, wu, hu = 300, 150, 300, 150, "px", "px" // SVG default size
		c.warn("no width/height/viewBox: using the SVG default 300×150")
	}
	if !hasVB {
		vb = []float64{0, 0, wpx, hpx}
		// without a viewBox, user units are px; physical units still scale.
		if wv != 0 {
			vb[2], vb[3] = wpx, hpx
		}
	}
	if wu == "" {
		wu = "px"
	}
	_ = hu
	cv.Width, cv.Height, cv.Unit = round(wv, 4), round(hv, 4), wu
	cv.WidthPx, cv.HeightPx = round(wpx, 4), round(hpx, 4)
	cv.WidthPt, cv.HeightPt = round(wpx*72/96, 4), round(hpx*72/96, 4)
	cv.ViewBox = [4]float64{vb[0], vb[1], vb[2], vb[3]}

	sx, sy := wpx/vb[2], hpx/vb[3]
	par := trimLower(root.attrs["preserveAspectRatio"])
	var m mat
	if strings.HasPrefix(par, "none") {
		m = mat{sx, 0, 0, sy, -vb[0] * sx, -vb[1] * sy}
		if math.Abs(sx-sy) > 1e-9 {
			c.warn("preserveAspectRatio=none with non-uniform scale: stroke widths use the average scale")
		}
	} else { // default xMidYMid meet
		s := math.Min(sx, sy)
		if strings.Contains(par, "slice") {
			s = math.Max(sx, sy)
		}
		tx := (wpx - vb[2]*s) / 2
		ty := (hpx - vb[3]*s) / 2
		if strings.Contains(par, "xmin") {
			tx = 0
		} else if strings.Contains(par, "xmax") {
			tx = wpx - vb[2]*s
		}
		if strings.Contains(par, "ymin") {
			ty = 0
		} else if strings.Contains(par, "ymax") {
			ty = hpx - vb[3]*s
		}
		m = mat{s, 0, 0, s, tx - vb[0]*s, ty - vb[1]*s}
	}
	cv.UserToPx = round(m.scale(), 6)

	// Inkscape page colour, if present
	for _, ch := range root.children {
		if ch.name == "namedview" {
			if col, _, ok := parseColor(ch.attrs["pagecolor"], ""); ok {
				cv.Background = col
			}
		}
	}
	return m
}

func (c *converter) walk(n *node, parentM mat, parentSt style, layer *Layer, inkscape bool) {
	if skipContainers[n.name] {
		return
	}
	if inkscape && isInkscapeLayer(n) {
		return // handled as its own layer
	}
	m := parentM.mul(parseTransform(n.attrs["transform"]))
	st := computeStyle(n, parentSt, c.css)
	if st.hidden() && !c.opt.IncludeHidden {
		return
	}
	// group opacity is multiplied into children
	if n.name == "g" || n.name == "a" || n.name == "switch" {
		if op := st.num("opacity", 1); op != 1 {
			st["--group-opacity"] = strconv.FormatFloat(parentSt.num("--group-opacity", 1)*op, 'f', -1, 64)
			delete(st, "opacity")
		} else if g, ok := parentSt["--group-opacity"]; ok {
			st["--group-opacity"] = g
		}
		for _, ch := range n.children {
			c.walk(ch, m, st, layer, inkscape)
		}
		return
	}
	if g, ok := parentSt["--group-opacity"]; ok {
		st["--group-opacity"] = g
	}

	var subs []subpath
	switch n.name {
	case "path":
		var err error
		subs, err = parsePath(n.attrs["d"])
		if err != nil {
			c.warn("path parse error (partial geometry kept): " + err.Error())
		}
	case "rect":
		subs = rectSubpaths(n)
	case "circle":
		r := attrF(n, "r", 0)
		if r > 0 {
			subs = []subpath{{ellipsePts(attrF(n, "cx", 0), attrF(n, "cy", 0), r, r), true}}
		}
	case "ellipse":
		rx, ry := attrF(n, "rx", 0), attrF(n, "ry", 0)
		if rx > 0 && ry > 0 {
			subs = []subpath{{ellipsePts(attrF(n, "cx", 0), attrF(n, "cy", 0), rx, ry), true}}
		}
	case "line":
		subs = []subpath{{[]pt{{attrF(n, "x1", 0), attrF(n, "y1", 0)}, {attrF(n, "x2", 0), attrF(n, "y2", 0)}}, false}}
	case "polyline", "polygon":
		v := parseNumberList(n.attrs["points"])
		var ps []pt
		for i := 0; i+1 < len(v); i += 2 {
			ps = append(ps, pt{v[i], v[i+1]})
		}
		subs = []subpath{{ps, n.name == "polygon"}}
	case "use":
		href := n.attrs["xlink:href"]
		if href == "" {
			href = n.attrs["href"]
		}
		if t, ok := c.ids[strings.TrimPrefix(href, "#")]; ok && strings.HasPrefix(href, "#") {
			um := m.mul(mat{1, 0, 0, 1, attrF(n, "x", 0), attrF(n, "y", 0)})
			if t.name == "symbol" {
				for _, ch := range t.children {
					c.walk(ch, um, st, layer, inkscape)
				}
			} else {
				c.walk(t, um, st, layer, inkscape)
			}
		} else {
			c.warn("unresolved <use> reference")
		}
		return
	case "text", "tspan", "textPath":
		c.warn("text is not converted (convert text to paths first)")
		return
	case "image":
		c.warn("embedded raster images are not converted")
		return
	default:
		c.warn("unsupported element <" + n.name + ">")
		return
	}
	c.emit(n, subs, m, st, layer)
}

func rectSubpaths(n *node) []subpath {
	x, y := attrF(n, "x", 0), attrF(n, "y", 0)
	w, h := attrF(n, "width", 0), attrF(n, "height", 0)
	if w <= 0 || h <= 0 {
		return nil
	}
	rx, rxok := n.attrs["rx"]
	ry, ryok := n.attrs["ry"]
	var rxv, ryv float64
	if rxok {
		rxv = attrF(n, "rx", 0)
	}
	if ryok {
		ryv = attrF(n, "ry", 0)
	}
	_, _ = rx, ry
	if rxok && !ryok {
		ryv = rxv
	} else if ryok && !rxok {
		rxv = ryv
	}
	rxv, ryv = math.Min(rxv, w/2), math.Min(ryv, h/2)
	if rxv <= 0 || ryv <= 0 {
		return []subpath{{[]pt{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}, true}}
	}
	d := fmt.Sprintf("M%g %g H%g A%g %g 0 0 1 %g %g V%g A%g %g 0 0 1 %g %g H%g A%g %g 0 0 1 %g %g V%g A%g %g 0 0 1 %g %g Z",
		x+rxv, y, x+w-rxv, rxv, ryv, x+w, y+ryv, y+h-ryv, rxv, ryv, x+w-rxv, y+h,
		x+rxv, rxv, ryv, x, y+h-ryv, y+ryv, rxv, ryv, x+rxv, y)
	s, _ := parsePath(d)
	return s
}

func (c *converter) emit(n *node, subs []subpath, m mat, st style, layer *Layer) {
	cur := st["color"]
	strokeCol, strokeA, hasStroke := parseColor(st["stroke"], cur)
	fillCol, fillA, hasFill := parseColor(st["fill"], cur)
	if n.name == "line" || n.name == "polyline" {
		hasFill = hasFill && n.name == "polyline"
	}
	if !hasStroke && !hasFill {
		return
	}
	op := st.num("opacity", 1) * st.num("--group-opacity", 1)

	s := Stroke{ID: n.attrs["id"]}
	if hasStroke {
		s.Color = strokeCol
		s.Opacity = round(op*strokeA*st.num("stroke-opacity", 1), 4)
		s.Width = round(st.num("stroke-width", 1)*m.scale(), 4)
		if hasFill {
			s.Fill = fillCol
			s.FillOpacity = round(op*fillA*st.num("fill-opacity", 1), 4)
		}
	} else {
		if c.opt.SkipFillOnly {
			return
		}
		s.Color = fillCol
		s.Opacity = round(op*fillA*st.num("fill-opacity", 1), 4)
		s.Width = c.opt.FillOutlineWidth
		s.Fill = fillCol
		s.FillOpacity = s.Opacity
	}
	if s.Width <= 0 {
		return
	}
	for i, sp := range subs {
		if len(sp.pts) < 2 && !(len(sp.pts) == 1 && sp.closed) {
			continue
		}
		out := s
		if len(subs) > 1 && s.ID != "" {
			out.ID = fmt.Sprintf("%s#%d", s.ID, i)
		}
		out.Closed = sp.closed
		out.Points = make([][2]float64, 0, len(sp.pts))
		var last pt
		for j, p := range sp.pts {
			q := m.apply(p)
			q = pt{round(q[0], 3), round(q[1], 3)}
			if j > 0 && q == last {
				continue // drop duplicate points
			}
			out.Points = append(out.Points, q)
			last = q
		}
		if len(out.Points) >= 2 {
			layer.Strokes = append(layer.Strokes, out)
		}
	}
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}
