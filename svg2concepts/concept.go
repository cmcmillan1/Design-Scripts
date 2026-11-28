package main

// Writer for the iPad/iOS Concepts document format (.concept).
//
// The format is undocumented. Everything here mirrors files saved by the iPad
// app (Concepts 6.x): a ZIP holding keyed-archive binary plists. Layers are
// DrawingItemGroup objects inside a StrokeManager, listed bottom to top; each
// stroke stores its points as 16-byte records. Field names, value types
// (float32 vs float64, int widths) and class chains match the app's own files.

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

type ConceptOptions struct {
	Template           string // optional .concept whose Drawing.plist/metadata.plist are reused
	IncludeHiddenLayer bool   // write hidden layers (they will show, Concepts has no hidden flag we can set)
	Artboard           bool   // add an "Artboard" layer outlining the SVG page
	Thumbnail          bool   // write Thumb.jpg (the gallery preview)
}

const (
	conceptArchiver   = "THFormatObjCEncoder"
	conceptVersion    = 4194 // Drawing/Stroke version written by Concepts 6.x
	conceptAppVersion = "6.26"
	toolPen           = 1 // brushToolNew for the Pen tool
	// per-point extras for strokes without pen data: typical values from Pen
	// strokes in app-saved files, and the app's default altitude (π/3).
	defPointA   = 623
	defPointB   = 7791
	defAltitude = 0xaaaa // altitude = v/65535·π/2
	defAzimuth  = 0x1554
)

var nowFn = time.Now

var appleEpoch = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

// conceptScale converts IR pixels to Concepts canvas points. SVGs sized in
// px (or unitless) map 1 px → 1 pt, as iOS and Illustrator do; physical
// units (mm, in, pt…) keep their real size at 72 pt per inch.
func conceptScale(cv Canvas) float64 {
	switch cv.Unit {
	case "", "px":
		return 1
	}
	return 72.0 / 96.0
}

type wPoint struct{ x, y float32 }

// WriteConcept writes doc as an iPad Concepts document (saved as .concepts).
func WriteConcept(doc *Document, out string, opt ConceptOptions) (map[string]int, error) {
	warns := map[string]int{}
	k := conceptScale(doc.Canvas)
	w, h := doc.Canvas.WidthPx, doc.Canvas.HeightPx
	// Concepts world space is y-up with the origin at the centre of the view.
	toWorld := func(p [2]float64) wPoint {
		return wPoint{float32((p[0] - w/2) * k), float32((h/2 - p[1]) * k)}
	}

	type wStroke struct {
		pts     []wPoint
		closed  bool
		color   string
		alpha   float64
		widthPt float64
	}
	type wLayer struct {
		name    string
		strokes []wStroke
	}
	var layers []wLayer

	if opt.Artboard {
		hw, hh := float32(w/2*k), float32(h/2*k)
		layers = append(layers, wLayer{name: "Artboard", strokes: []wStroke{{
			pts:    []wPoint{{-hw, hh}, {hw, hh}, {hw, -hh}, {-hw, -hh}},
			closed: true, color: "#b4b4b4", alpha: 1, widthPt: 1,
		}}})
	}
	for _, l := range doc.Layers {
		if !l.Visible && !opt.IncludeHiddenLayer {
			warns[fmt.Sprintf("hidden layer %q skipped (use -keep-hidden-layers to include it)", l.Name)]++
			continue
		}
		if !l.Visible {
			warns["Concepts layers cannot be hidden from the file: hidden layers are written visible"]++
		}
		wl := wLayer{name: l.Name}
		for _, s := range l.Strokes {
			pts := make([]wPoint, 0, len(s.Points))
			for _, p := range s.Points {
				q := toWorld(p)
				if len(pts) > 0 && pts[len(pts)-1] == q {
					continue
				}
				pts = append(pts, q)
			}
			if s.Closed && len(pts) > 2 && pts[0] == pts[len(pts)-1] {
				pts = pts[:len(pts)-1] // the app does not repeat the start point
			}
			if len(pts) < 2 {
				continue
			}
			// layer opacity has no slot on Concepts layers: bake it into the stroke
			wl.strokes = append(wl.strokes, wStroke{
				pts: pts, closed: s.Closed, color: s.Color,
				alpha: clamp01(s.Opacity * l.Opacity), widthPt: s.Width * k,
			})
		}
		if l.Opacity < 1 {
			warns["layer opacity is baked into stroke opacity (Concepts layers have no opacity setting in the file)"]++
		}
		layers = append(layers, wl)
	}
	if len(layers) == 0 {
		layers = append(layers, wLayer{name: "Layer 1"})
	}

	ts := nowFn().Sub(appleEpoch).Seconds()

	// ----- Strokes.plist -----
	a := newArchiver(conceptArchiver)
	mgr, root := a.object("StrokeManager", "DrawingItemGroup", "DrawingItemLayer", "DrawingItem", "NSObject")
	var groupIDs []plUID
	for _, l := range layers {
		g, gu := a.object("DrawingItemGroup", "DrawingItemLayer", "DrawingItem", "NSObject")
		groupIDs = append(groupIDs, gu)
		g.set("diIdentifier", a.str(newUUID()))
		g.set("diTimeStamp", a.date(ts))
		var items []plUID
		for _, s := range l.strokes {
			items = append(items, writeStroke(a, s.pts, s.closed, s.color, s.alpha, s.widthPt, ts))
		}
		g.set("groupItems", a.mutableArray(items))
		g.set("name", a.str(l.name))
	}
	grid, gridU := a.object("DrawingItemGrid", "DrawingItemLayer", "DrawingItem", "NSObject")
	grid.set("diIdentifier", a.str(newUUID())).set("diTimeStamp", a.date(ts))
	meas, measU := a.object("MeasurementLayerItem", "DrawingItemLayer", "DrawingItem", "NSObject")
	meas.set("diIdentifier", a.str(newUUID())).set("diTimeStamp", a.date(ts)).
		set("dynamicMeasurements", a.mutableArray(nil)).set("measurementItems", a.mutableArray(nil))
	n := len(layers)
	mgr.set("activeIndex", n-1). // top layer active
					set("diIdentifier", a.str(newUUID())).
					set("gridExists", false).
					set("gridIndex", n).
					set("manualGroups", true). // user-named layers, not one-layer-per-tool
					set("measurementExists", false).
					set("measurementIndex", n).
					set("rootGridLayer", gridU).
					set("rootGroupLayers", a.mutableArray(groupIDs)).
					set("rootMeasurementLayer", measU)
	strokesPlist, err := a.bytes(root)
	if err != nil {
		return warns, err
	}

	// ----- Drawing.plist, metadata.plist -----
	var drawingPlist, metaPlist []byte
	if opt.Template != "" {
		drawingPlist, metaPlist, err = readTemplate(opt.Template)
		if err != nil {
			return warns, fmt.Errorf("template: %w", err)
		}
	} else {
		if drawingPlist, err = buildDrawingPlist(w*k, h*k); err != nil {
			return warns, err
		}
		if metaPlist, err = buildMetadataPlist(nowFn()); err != nil {
			return warns, err
		}
	}
	resourcesPlist, err := buildResourcesPlist()
	if err != nil {
		return warns, err
	}

	// ----- ZIP, in the same entry order as the app -----
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	put := func(name string, b []byte) error {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: nowFn()})
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return err
	}
	if err := put("Drawing.plist", drawingPlist); err != nil {
		return warns, err
	}
	if err := put("Resources.plist", resourcesPlist); err != nil {
		return warns, err
	}
	if err := put("Strokes.plist", strokesPlist); err != nil {
		return warns, err
	}
	if opt.Thumbnail {
		var all []thumbStroke
		for _, l := range layers {
			for _, s := range l.strokes {
				all = append(all, thumbStroke{pts: s.pts, closed: s.closed, color: s.color, alpha: s.alpha, width: s.widthPt})
			}
		}
		jpg, err := renderThumb(all, float32(w*k), float32(h*k))
		if err != nil {
			return warns, err
		}
		if err := put("Thumb.jpg", jpg); err != nil {
			return warns, err
		}
	}
	if err := put("metadata.plist", metaPlist); err != nil {
		return warns, err
	}
	if err := zw.Close(); err != nil {
		return warns, err
	}
	return warns, os.WriteFile(out, zbuf.Bytes(), 0o644)
}

func writeStroke(a *archiver, pts []wPoint, closed bool, color string, alpha, width float64, ts float64) plUID {
	s, su := a.object("Stroke", "DrawingItem", "NSObject")

	bp, bpu := a.object("BrushProperties", "VisualProperties", "ToolProperties", "NSObject")
	bp.set("brushAlpha", float32(alpha)).
		set("brushColor", uiColor(a, color, 1)).
		set("brushSmoothness", float32(0)).
		set("brushToolNew", toolPen).
		set("brushWidth", float32(width))

	data := make([]byte, 16*len(pts))
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for i, p := range pts {
		o := data[16*i:]
		binary.LittleEndian.PutUint32(o[0:], math.Float32bits(p.x))
		binary.LittleEndian.PutUint32(o[4:], math.Float32bits(p.y))
		binary.LittleEndian.PutUint16(o[8:], defPointA)
		binary.LittleEndian.PutUint16(o[10:], defPointB)
		binary.LittleEndian.PutUint16(o[12:], defAltitude)
		binary.LittleEndian.PutUint16(o[14:], defAzimuth)
		minX, minY = min(minX, p.x), min(minY, p.y)
		maxX, maxY = max(maxX, p.x), max(maxY, p.y)
	}
	// one key point at the centre of the stroke's bounds, as the app writes
	kp, kpu := a.object("KeyPoint", "NSObject")
	gl := make([]byte, 8)
	binary.LittleEndian.PutUint32(gl[0:], math.Float32bits((minX+maxX)/2))
	binary.LittleEndian.PutUint32(gl[4:], math.Float32bits((minY+maxY)/2))
	kp.set("glPosition", gl).set("type", 1)

	s.set("altitudeAngleAvailable", true).
		set("azimuthAngleAvailable", true).
		set("brushProperties", bpu)
	if closed {
		s.set("closed", true)
	}
	s.set("containsPressure", true).
		set("diIdentifier", a.str(newUUID())).
		set("diSavedTransform", identity4x4()).
		set("diTimeStamp", a.date(ts)).
		set("endTaper", float32(0)).
		set("initialAltitudeAngle", float32(math.Pi/3)).
		set("keyPoints", a.mutableSet([]plUID{kpu})).
		set("scale", float32(1)).
		set("smoothing", 0). // no smoothing: keep the flattened SVG geometry exact
		set("smoothingAlgorithm", 2).
		set("startTaper", float32(0)).
		set("strokePointsNonOptionalAngles", a.add(data)).
		set("useEndpointMidpointSmoothingNonZeroSmoothness", true).
		set("useEndpointMidpointSmoothingZeroSmoothness", true).
		set("useSymmetricSmoothing", true).
		set("version", conceptVersion)
	return su
}

func uiColor(a *archiver, hex string, alpha float64) plUID {
	r, g, b := hexRGB(hex)
	c, cu := a.objectHinted([]string{"NSColor"}, "UIColor", "NSObject")
	rgb := strings.Join([]string{fmtComp(r), fmtComp(g), fmtComp(b)}, " ")
	c.set("NSColorSpace", 2).
		set("NSRGB", []byte(rgb)).
		set("UIAlpha", float32(alpha)).
		set("UIBlue", float32(b)).
		set("UIColorComponentCount", 4).
		set("UIGreen", float32(g)).
		set("UIRed", float32(r))
	return cu
}

// fmtComp formats a colour component the way UIColor archives NSRGB: up to
// three significant digits ("0", "1", "0.98", "0.757").
func fmtComp(v float64) string { return strconv.FormatFloat(v, 'g', 3, 64) }

func hexRGB(s string) (float64, float64, float64) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return 0, 0, 0
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0
	}
	return float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255
}

func identity4x4() []byte {
	b := make([]byte, 64)
	for i := 0; i < 4; i++ {
		binary.LittleEndian.PutUint32(b[(i*4+i)*4:], math.Float32bits(1))
	}
	return b
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// buildDrawingPlist writes the document/canvas settings: infinite canvas, no
// grid, white background, and a view zoomed to fit the drawing.
func buildDrawingPlist(wPt, hPt float64) ([]byte, error) {
	a := newArchiver(conceptArchiver)
	d, root := a.object("Drawing", "NSObject")

	cs, csu := a.object("CanvasState", "NSObject")
	bg, bgu := a.object("BackgroundSettings", "NSObject")
	bg.set("drawingBackground", 0).
		set("drawingBackgroundColor", uiColor(a, "#ffffff", 1)).
		set("drawingBackgroundReconciled", true)
	zoom := 1.0
	if wPt > 0 && hPt > 0 { // fit the page in an iPad view (1024×768 pt) with a margin
		zoom = math.Min(1024*0.9/wPt, 768*0.9/hPt)
		zoom = math.Max(0.05, math.Min(zoom, 4))
	}
	ct, ctu := a.object("CanvasTransform", "NSObject")
	ct.set("creationInterfaceAngle", float32(2*math.Pi)).
		set("minimumZoomScale", float32(math.Min(0.1, zoom))).
		set("savedTransform", a.str(fmt.Sprintf("[%s, 0, 0, %s, 0, 0]", fmtF(zoom), fmtF(zoom)))).
		set("worldOriginAtCenter", true)
	cs.set("backgroundSettings", bgu).set("transform", ctu)

	grid, gridU := a.object("GridConfig", "NSObject")
	grid.set("constrainToArtboard", false).set("enabled", false).set("preset", 0)
	paper, paperU := a.object("Paper", "NSObject")
	paper.set("codingKeyPaperCenter", make([]byte, 8)).
		set("codingKeyPaperPreset", 0). // infinite canvas
		set("codingKeyPaperSwitched", false)

	d.set("canvasState", csu).
		set("centeredForNewCanvas", true).
		set("enableMicrophone", false).
		set("grid", gridU).
		set("needsBackgroundImageConversion", false).
		set("needsBackgroundImageUpgrade", false).
		set("paper", paperU).
		set("pendingImportOnLoad", plUID(0)). // $null
		set("region", 0).
		set("scale", float32(2)).
		set("version", conceptVersion)
	return a.bytes(root)
}

func fmtF(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func buildResourcesPlist() ([]byte, error) {
	a := newArchiver(conceptArchiver)
	r, root := a.object("DrawingResources", "NSObject")
	r.set("importedResourceMap", a.dictionary([]string{"NSMutableDictionary", "NSDictionary", "NSObject"}, nil, nil))
	return a.bytes(root)
}

// metadata.plist is a plain NSKeyedArchiver dictionary in the app's files.
func buildMetadataPlist(now time.Time) ([]byte, error) {
	a := newArchiver("NSKeyedArchiver")
	d, root := a.object("NSDictionary", "NSObject")
	keys := []string{"creationDate", "placeholderColor", "majorMinorVersion", "bundleIdentifier"}
	ks := make([]any, len(keys))
	for i, k := range keys {
		ks[i] = a.str(k)
	}
	vals := []any{
		a.str(now.UTC().Format("2006-01-02T15:04:05Z")),
		uiColor(a, "#abb1b1", 1),
		a.str(conceptAppVersion),
		a.str("com.tophatch.Concepts"),
	}
	d.set("NS.keys", ks).set("NS.objects", vals)
	return a.bytes(root)
}

func readTemplate(path string) (drawing, meta []byte, err error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != "Drawing.plist" && f.Name != "metadata.plist" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, nil, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		rc.Close()
		if err != nil {
			return nil, nil, err
		}
		if f.Name == "Drawing.plist" {
			drawing = b
		} else {
			meta = b
		}
	}
	if drawing == nil || meta == nil {
		return nil, nil, fmt.Errorf("%s has no Drawing.plist/metadata.plist (is it an iPad .concept file?)", path)
	}
	return drawing, meta, nil
}
