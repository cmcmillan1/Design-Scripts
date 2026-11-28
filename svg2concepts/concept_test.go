package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"math"
	"path/filepath"
	"testing"
)

func TestBPlistRoundTrip(t *testing.T) {
	long := string(bytes.Repeat([]byte("x"), 300))
	in := (&plDict{}).
		set("t", true).set("f", false).
		set("small", 7).set("mid", 4194).set("big", 100000).set("neg", -3).
		set("f32", float32(1.5)).set("f64", 776694096.4692271).
		set("ascii", "hello").set("utf", "Ébène ✏️").set("long", long).
		set("data", []byte{1, 2, 3}).set("uid", plUID(300)).
		set("arr", []any{"hello", 7, (&plDict{}).set("k", "v")})
	b, err := encodeBPlist(in)
	if err != nil {
		t.Fatal(err)
	}
	v, err := decodeBPlist(b)
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	num := func(k string) float64 {
		switch x := m[k].(type) {
		case int64:
			return float64(x)
		case uint64:
			return float64(x)
		case float64:
			return x
		}
		t.Fatalf("%s: unexpected %T", k, m[k])
		return 0
	}
	if m["t"] != true || m["f"] != false {
		t.Error("bools", m["t"], m["f"])
	}
	for k, want := range map[string]float64{"small": 7, "mid": 4194, "big": 100000, "neg": -3, "f32": 1.5, "f64": 776694096.4692271} {
		if got := num(k); got != want {
			t.Errorf("%s = %v, want %v", k, got, want)
		}
	}
	for k, want := range map[string]string{"ascii": "hello", "utf": "Ébène ✏️", "long": long} {
		if m[k] != want {
			t.Errorf("%s = %q", k, m[k])
		}
	}
	if d, _ := m["data"].(map[string]any); d["$data"] != base64.StdEncoding.EncodeToString([]byte{1, 2, 3}) {
		t.Errorf("data = %v", m["data"])
	}
	if u, _ := m["uid"].(map[string]any); u["$uid"] != uint64(300) && u["$uid"] != int64(300) && u["$uid"] != 300 {
		t.Errorf("uid = %#v", m["uid"])
	}
	// float32 must be stored as a 4-byte real (marker 0x22), as Concepts does
	if !bytes.Contains(b, []byte{0x22, 0x3f, 0xc0, 0, 0}) {
		t.Error("float32 not written as 4-byte real")
	}
}

func TestWriteConceptRoundTrip(t *testing.T) {
	doc, _, err := ConvertSVG("test/inkscape.svg", Options{FillOutlineWidth: 1, TolerancePx: 0.25})
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "t.concepts")
	warns, err := WriteConcept(doc, out, ConceptOptions{Thumbnail: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) == 0 {
		t.Error("expected a warning for the hidden layer")
	}

	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	files := map[string][]byte{}
	var order []string
	for _, f := range zr.File {
		rc, _ := f.Open()
		files[f.Name], _ = io.ReadAll(rc)
		rc.Close()
		order = append(order, f.Name)
	}
	want := []string{"Drawing.plist", "Resources.plist", "Strokes.plist", "Thumb.jpg", "metadata.plist"}
	if len(order) != len(want) {
		t.Fatalf("entries %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("entries %v, want %v", order, want)
		}
	}

	v, err := decodeBPlist(files["Strokes.plist"])
	if err != nil {
		t.Fatal(err)
	}
	top := v.(map[string]any)
	if top["$archiver"] != "THFormatObjCEncoder" {
		t.Errorf("archiver %v", top["$archiver"])
	}
	objs := top["$objects"].([]any)
	get := func(r any) any { return objs[uidOf(t, r)] }
	root := get(top["$top"].(map[string]any)["root"]).(map[string]any)

	groups := get(root["rootGroupLayers"]).(map[string]any)["NS.objects"].([]any)
	var names []string
	strokes := map[string][]map[string]any{}
	for _, g := range groups {
		gm := get(g).(map[string]any)
		name := get(gm["name"]).(string)
		names = append(names, name)
		for _, it := range get(gm["groupItems"]).(map[string]any)["NS.objects"].([]any) {
			strokes[name] = append(strokes[name], get(it).(map[string]any))
		}
	}
	// bottom → top, hidden "Ink" layer skipped by default
	if len(names) != 2 || names[0] != "Sketch" || names[1] != "Sketch / Details" {
		t.Fatalf("layers %v", names)
	}
	if n := root["activeIndex"]; toF(n) != 1 || toF(root["gridIndex"]) != 2 || toF(root["measurementIndex"]) != 2 {
		t.Errorf("indexes active=%v grid=%v meas=%v", n, root["gridIndex"], root["measurementIndex"])
	}

	// the circle (r=10 mm at 100,100 on an A4 page) → centre in pt, y-up, origin at page centre
	circ := strokes["Sketch / Details"][0]
	if circ["closed"] != true {
		t.Error("circle should be closed")
	}
	raw, _ := base64.StdEncoding.DecodeString(get(circ["strokePointsNonOptionalAngles"]).(map[string]any)["$data"].(string))
	if len(raw)%16 != 0 || len(raw) < 16*8 {
		t.Fatalf("points data %d bytes", len(raw))
	}
	const mm = 72 / 25.4
	cx, cy := (100-105)*mm, (148.5-100)*mm
	for i := 0; i < len(raw); i += 16 {
		x := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i:])))
		y := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i+4:])))
		if r := math.Hypot(x-cx, y-cy); math.Abs(r-10*mm) > 0.5 {
			t.Fatalf("point (%.2f,%.2f) is %.2f pt from centre, want %.2f", x, y, r, 10*mm)
		}
	}
	bp := get(circ["brushProperties"]).(map[string]any)
	col := get(bp["brushColor"]).(map[string]any)
	if math.Abs(toF(col["UIGreen"])-128.0/255) > 1e-3 || toF(col["UIRed"]) != 0 {
		t.Errorf("colour %v", col)
	}
	// layer opacity 0.5 baked into the stroke; 1 user unit (mm) stroke → 2.83 pt
	if math.Abs(toF(bp["brushAlpha"])-0.5) > 1e-6 || math.Abs(toF(bp["brushWidth"])-mm) > 1e-3 {
		t.Errorf("alpha %v width %v", bp["brushAlpha"], bp["brushWidth"])
	}

	for _, name := range []string{"Drawing.plist", "Resources.plist", "metadata.plist"} {
		if _, err := decodeBPlist(files[name]); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if !bytes.HasPrefix(files["Thumb.jpg"], []byte{0xff, 0xd8}) {
		t.Error("Thumb.jpg is not a JPEG")
	}
}

func uidOf(t *testing.T, r any) int {
	m, ok := r.(map[string]any)
	if !ok {
		t.Fatalf("not a UID: %#v", r)
	}
	return int(toF(m["$uid"]))
}

func toF(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case uint64:
		return float64(x)
	case float64:
		return x
	case float32:
		return float64(x)
	}
	return math.NaN()
}
