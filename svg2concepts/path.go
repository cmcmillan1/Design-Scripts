package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

type pt = [2]float64

// subpath is a flattened contour in user units (before transform).
type subpath struct {
	pts    []pt
	closed bool
}

// flattenTol is the max deviation (user units) when turning curves into points.
var flattenTol = 0.25

// ---- tokenizer for path data / number lists ----

type numScanner struct {
	s string
	i int
}

func (n *numScanner) skipSep() {
	for n.i < len(n.s) && (n.s[n.i] == ',' || unicode.IsSpace(rune(n.s[n.i]))) {
		n.i++
	}
}

func (n *numScanner) peekCmd() (byte, bool) {
	n.skipSep()
	if n.i >= len(n.s) {
		return 0, false
	}
	c := n.s[n.i]
	if (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') && c != 'e' && c != 'E' {
		return c, true
	}
	return 0, false
}

func (n *numScanner) hasNum() bool {
	n.skipSep()
	if n.i >= len(n.s) {
		return false
	}
	c := n.s[n.i]
	return c == '-' || c == '+' || c == '.' || (c >= '0' && c <= '9')
}

func (n *numScanner) num() (float64, error) {
	n.skipSep()
	start := n.i
	if n.i < len(n.s) && (n.s[n.i] == '-' || n.s[n.i] == '+') {
		n.i++
	}
	dot, exp := false, false
	for n.i < len(n.s) {
		c := n.s[n.i]
		switch {
		case c >= '0' && c <= '9':
		case c == '.' && !dot && !exp:
			dot = true
		case (c == 'e' || c == 'E') && !exp:
			exp = true
			if n.i+1 < len(n.s) && (n.s[n.i+1] == '-' || n.s[n.i+1] == '+') {
				n.i++
			}
		default:
			goto done
		}
		n.i++
	}
done:
	if start == n.i {
		return 0, fmt.Errorf("expected number at %d", start)
	}
	return strconv.ParseFloat(n.s[start:n.i], 64)
}

// arc flags may be written without separators ("a1 1 0 01 5 5").
func (n *numScanner) flag() (bool, error) {
	n.skipSep()
	if n.i >= len(n.s) {
		return false, fmt.Errorf("expected flag")
	}
	c := n.s[n.i]
	n.i++
	if c == '0' {
		return false, nil
	}
	if c == '1' {
		return true, nil
	}
	return false, fmt.Errorf("bad arc flag %q", c)
}

func parseNumberList(s string) []float64 {
	sc := &numScanner{s: s}
	var out []float64
	for sc.hasNum() {
		v, err := sc.num()
		if err != nil {
			break
		}
		out = append(out, v)
	}
	return out
}

// ---- path parsing + flattening ----

func parsePath(d string) ([]subpath, error) {
	sc := &numScanner{s: d}
	var subs []subpath
	var cur *subpath
	var x, y, sx, sy float64
	var lastCtrl pt
	var lastCmd byte

	moveTo := func(nx, ny float64) {
		subs = append(subs, subpath{pts: []pt{{nx, ny}}})
		cur = &subs[len(subs)-1]
		x, y, sx, sy = nx, ny, nx, ny
	}
	lineTo := func(nx, ny float64) {
		if cur == nil {
			moveTo(x, y)
		}
		cur.pts = append(cur.pts, pt{nx, ny})
		x, y = nx, ny
	}

	var cmd byte
	for {
		if c, ok := sc.peekCmd(); ok {
			cmd = c
			sc.i++
		} else if !sc.hasNum() {
			break
		} else if cmd == 0 {
			return nil, fmt.Errorf("path data must start with a command")
		}
		rel := cmd >= 'a'
		up := cmd &^ 0x20
		var ox, oy float64
		if rel {
			ox, oy = x, y
		}
		switch up {
		case 'Z':
			if cur != nil {
				cur.closed = true
				x, y = sx, sy
				cur = nil
			}
			lastCmd = 'Z'
			continue
		case 'M':
			a, err1 := sc.num()
			b, err2 := sc.num()
			if err1 != nil || err2 != nil {
				return subs, fmt.Errorf("bad moveto")
			}
			moveTo(ox+a, oy+b)
			// subsequent pairs are implicit linetos
			if rel {
				cmd = 'l'
			} else {
				cmd = 'L'
			}
		case 'L':
			a, err1 := sc.num()
			b, err2 := sc.num()
			if err1 != nil || err2 != nil {
				return subs, fmt.Errorf("bad lineto")
			}
			lineTo(ox+a, oy+b)
		case 'H':
			a, err := sc.num()
			if err != nil {
				return subs, err
			}
			if rel {
				lineTo(x+a, y)
			} else {
				lineTo(a, y)
			}
		case 'V':
			a, err := sc.num()
			if err != nil {
				return subs, err
			}
			if rel {
				lineTo(x, y+a)
			} else {
				lineTo(x, a)
			}
		case 'C', 'S', 'Q', 'T':
			var c1, c2, e pt
			switch up {
			case 'C':
				v, err := nums(sc, 6)
				if err != nil {
					return subs, err
				}
				c1 = pt{ox + v[0], oy + v[1]}
				c2 = pt{ox + v[2], oy + v[3]}
				e = pt{ox + v[4], oy + v[5]}
			case 'S':
				v, err := nums(sc, 4)
				if err != nil {
					return subs, err
				}
				c1 = pt{x, y}
				if lastCmd == 'C' || lastCmd == 'S' {
					c1 = pt{2*x - lastCtrl[0], 2*y - lastCtrl[1]}
				}
				c2 = pt{ox + v[0], oy + v[1]}
				e = pt{ox + v[2], oy + v[3]}
			case 'Q':
				v, err := nums(sc, 4)
				if err != nil {
					return subs, err
				}
				c1 = pt{ox + v[0], oy + v[1]}
				e = pt{ox + v[2], oy + v[3]}
			case 'T':
				v, err := nums(sc, 2)
				if err != nil {
					return subs, err
				}
				c1 = pt{x, y}
				if lastCmd == 'Q' || lastCmd == 'T' {
					c1 = pt{2*x - lastCtrl[0], 2*y - lastCtrl[1]}
				}
				e = pt{ox + v[0], oy + v[1]}
			}
			if cur == nil {
				moveTo(x, y)
			}
			p0 := pt{x, y}
			if up == 'C' || up == 'S' {
				cur.pts = append(cur.pts, flattenCubic(p0, c1, c2, e)...)
				lastCtrl = c2
			} else {
				cur.pts = append(cur.pts, flattenQuad(p0, c1, e)...)
				lastCtrl = c1
			}
			x, y = e[0], e[1]
			lastCmd = up
			continue
		case 'A':
			rx, e1 := sc.num()
			ry, e2 := sc.num()
			rot, e3 := sc.num()
			large, e4 := sc.flag()
			sweep, e5 := sc.flag()
			ex, e6 := sc.num()
			ey, e7 := sc.num()
			for _, e := range []error{e1, e2, e3, e4, e5, e6, e7} {
				if e != nil {
					return subs, fmt.Errorf("bad arc: %v", e)
				}
			}
			if cur == nil {
				moveTo(x, y)
			}
			cur.pts = append(cur.pts, flattenArc(x, y, rx, ry, rot, large, sweep, ox+ex, oy+ey)...)
			x, y = ox+ex, oy+ey
		default:
			return subs, fmt.Errorf("unknown path command %q", cmd)
		}
		lastCmd = up
	}
	return subs, nil
}

func nums(sc *numScanner, k int) ([]float64, error) {
	v := make([]float64, k)
	for i := range v {
		f, err := sc.num()
		if err != nil {
			return nil, err
		}
		v[i] = f
	}
	return v, nil
}

func segCount(approxLen float64) int {
	n := int(math.Ceil(math.Sqrt(approxLen / flattenTol)))
	if n < 2 {
		n = 2
	}
	if n > 512 {
		n = 512
	}
	return n
}

func dist(a, b pt) float64 { return math.Hypot(b[0]-a[0], b[1]-a[1]) }

func flattenCubic(p0, p1, p2, p3 pt) []pt {
	n := segCount(dist(p0, p1) + dist(p1, p2) + dist(p2, p3))
	out := make([]pt, 0, n)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		mt := 1 - t
		a, b, c, d := mt*mt*mt, 3*mt*mt*t, 3*mt*t*t, t*t*t
		out = append(out, pt{
			a*p0[0] + b*p1[0] + c*p2[0] + d*p3[0],
			a*p0[1] + b*p1[1] + c*p2[1] + d*p3[1],
		})
	}
	return out
}

func flattenQuad(p0, p1, p2 pt) []pt {
	n := segCount(dist(p0, p1) + dist(p1, p2))
	out := make([]pt, 0, n)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		mt := 1 - t
		out = append(out, pt{
			mt*mt*p0[0] + 2*mt*t*p1[0] + t*t*p2[0],
			mt*mt*p0[1] + 2*mt*t*p1[1] + t*t*p2[1],
		})
	}
	return out
}

// flattenArc implements the SVG 1.1 F.6.5 endpoint-to-center conversion.
func flattenArc(x1, y1, rx, ry, rotDeg float64, large, sweep bool, x2, y2 float64) []pt {
	if x1 == x2 && y1 == y2 {
		return nil
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		return []pt{{x2, y2}}
	}
	phi := rotDeg * math.Pi / 180
	cp, sp := math.Cos(phi), math.Sin(phi)
	dx, dy := (x1-x2)/2, (y1-y2)/2
	x1p := cp*dx + sp*dy
	y1p := -sp*dx + cp*dy
	lam := (x1p*x1p)/(rx*rx) + (y1p*y1p)/(ry*ry)
	if lam > 1 {
		s := math.Sqrt(lam)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1p*y1p - ry*ry*x1p*x1p
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	co := 0.0
	if den != 0 && num > 0 {
		co = math.Sqrt(num / den)
	}
	if large == sweep {
		co = -co
	}
	cxp := co * rx * y1p / ry
	cyp := -co * ry * x1p / rx
	cx := cp*cxp - sp*cyp + (x1+x2)/2
	cy := sp*cxp + cp*cyp + (y1+y2)/2
	ang := func(ux, uy, vx, vy float64) float64 {
		a := math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
		return a
	}
	t1 := ang(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
	dt := ang((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	n := segCount(math.Abs(dt) * math.Max(rx, ry))
	out := make([]pt, 0, n)
	for i := 1; i <= n; i++ {
		t := t1 + dt*float64(i)/float64(n)
		ex, ey := rx*math.Cos(t), ry*math.Sin(t)
		out = append(out, pt{cp*ex - sp*ey + cx, sp*ex + cp*ey + cy})
	}
	out[len(out)-1] = pt{x2, y2}
	return out
}

func ellipsePts(cx, cy, rx, ry float64) []pt {
	n := segCount(2 * math.Pi * math.Max(rx, ry))
	out := make([]pt, 0, n)
	for i := 0; i < n; i++ {
		t := 2 * math.Pi * float64(i) / float64(n)
		out = append(out, pt{cx + rx*math.Cos(t), cy + ry*math.Sin(t)})
	}
	return out
}

func trimLower(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
