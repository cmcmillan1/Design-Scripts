// svg2concepts converts SVG drawings into a layer- and dimension-preserving
// intermediate form for the Concepts app, and inspects real .concept/.concepts
// files so the native writer can be matched against them.
//
//	svg2concepts convert drawing.svg [-o drawing.json] [-tol 0.25px] [-fill-width 1]
//	svg2concepts ipad drawing.svg [more.svg | dir]... [-o out.concepts | -outdir dir] [-template blank.concept]
//	svg2concepts inspect sample.concepts [-o dump/]
package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "convert":
		cmdConvert(os.Args[2:])
	case "ipad":
		cmdIPad(os.Args[2:])
	case "inspect":
		cmdInspect(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  svg2concepts convert <in.svg> [-o out.json] [-tol 0.25] [-fill-width 1] [-skip-fill-only] [-include-hidden]
  svg2concepts ipad <in.svg|dir>... [-o out.concepts | -outdir dir] [-template blank.concept]
                    [-artboard] [-keep-hidden-layers] [-no-thumb] [-tol 0.25] [-fill-width 1] [-skip-fill-only] [-include-hidden]
  svg2concepts inspect <file.concept|file.concepts> [-o dumpdir]`)
	os.Exit(2)
}

// flags may come before or after the positional argument
func splitArgs(args []string) (pos []string, flags []string) {
	boolFlags := map[string]bool{"-skip-fill-only": true, "-include-hidden": true,
		"-artboard": true, "-keep-hidden-layers": true, "-no-thumb": true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if !boolFlags[a] && !strings.Contains(a, "=") && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		} else {
			pos = append(pos, a)
		}
	}
	return
}

func cmdConvert(args []string) {
	pos, fl := splitArgs(args)
	fs := flag.NewFlagSet("convert", flag.ExitOnError)
	out := fs.String("o", "", "output JSON (default: <input>.concepts.json)")
	tol := fs.Float64("tol", 0.25, "max curve-flattening error, in output px")
	fillW := fs.Float64("fill-width", 1, "stroke width (px) for shapes that only have a fill")
	skipFill := fs.Bool("skip-fill-only", false, "drop shapes that have a fill but no stroke")
	incHidden := fs.Bool("include-hidden", false, "also convert individually hidden elements")
	fs.Parse(fl)
	if len(pos) != 1 {
		usage()
	}
	doc, warns, err := ConvertSVG(pos[0], Options{
		FillOutlineWidth: *fillW, TolerancePx: *tol, SkipFillOnly: *skipFill, IncludeHidden: *incHidden,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if *out == "" {
		*out = strings.TrimSuffix(pos[0], filepath.Ext(pos[0])) + ".concepts.json"
	}
	b, _ := json.MarshalIndent(doc, "", " ")
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	cv := doc.Canvas
	fmt.Printf("canvas: %g×%g %s  (%g×%g px, %g×%g pt)\n", cv.Width, cv.Height, cv.Unit, cv.WidthPx, cv.HeightPx, cv.WidthPt, cv.HeightPt)
	total := 0
	for _, l := range doc.Layers {
		vis := ""
		if !l.Visible {
			vis = " [hidden]"
		}
		fmt.Printf("  layer %-30q %5d strokes  opacity %.2f%s\n", l.Name, len(l.Strokes), l.Opacity, vis)
		total += len(l.Strokes)
	}
	fmt.Printf("%d layers, %d strokes → %s\n", len(doc.Layers), total, *out)
	printWarnings(warns)
}

func printWarnings(w map[string]int) {
	if len(w) == 0 {
		return
	}
	keys := make([]string, 0, len(w))
	for k := range w {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Fprintln(os.Stderr, "warnings:")
	for _, k := range keys {
		fmt.Fprintf(os.Stderr, "  %s (×%d)\n", k, w[k])
	}
}

// ---------- inspect ----------

func cmdInspect(args []string) {
	pos, fl := splitArgs(args)
	fs := flag.NewFlagSet("inspect", flag.ExitOnError)
	out := fs.String("o", "", "directory to write decoded JSON for each entry")
	fs.Parse(fl)
	if len(pos) != 1 {
		usage()
	}
	data, err := os.ReadFile(pos[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Printf("%s: %d bytes, magic % x\n", pos[0], len(data), data[:min(8, len(data))])
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		fmt.Println("not a zip; trying the whole file as plist / msgpack")
		report("<file>", data, *out)
		return
	}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			fmt.Printf("  %-40s open error: %v\n", f.Name, err)
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 512<<20))
		rc.Close()
		report(f.Name, b, *out)
	}
}

func report(name string, b []byte, outDir string) {
	kind := "binary"
	var decoded any
	switch {
	case bytes.HasPrefix(b, []byte("bplist")):
		v, err := decodeBPlist(b)
		if err != nil {
			kind = "bplist (decode error: " + err.Error() + ")"
		} else {
			kind, decoded = "binary plist", v
			if m, ok := v.(map[string]any); ok {
				if objs, ok := m["$objects"].([]any); ok {
					kind += fmt.Sprintf(", NSKeyedArchiver, %d objects, classes: %s", len(objs), archiverClasses(objs))
				}
			}
		}
	case bytes.HasPrefix(b, []byte("<?xml")) || bytes.HasPrefix(b, []byte("{")) || bytes.HasPrefix(b, []byte("[")):
		kind = "text"
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		kind = "png"
	case bytes.HasPrefix(b, []byte("\xff\xd8")):
		kind = "jpeg"
	case bytes.HasPrefix(b, []byte("%PDF")):
		kind = "pdf"
	default:
		if vs, err := decodeMsgpackAll(b); err == nil && len(vs) > 0 {
			kind, decoded = fmt.Sprintf("msgpack (%d top-level values, keys: %s)", len(vs), topKeys(vs)), vs
		}
	}
	fmt.Printf("  %-40s %9d  %s\n", name, len(b), kind)
	if outDir != "" && decoded != nil {
		os.MkdirAll(outDir, 0o755)
		safe := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(name)
		j, _ := json.MarshalIndent(decoded, "", " ")
		os.WriteFile(filepath.Join(outDir, safe+".json"), j, 0o644)
	}
}

func archiverClasses(objs []any) string {
	set := map[string]bool{}
	for _, o := range objs {
		if m, ok := o.(map[string]any); ok {
			if cn, ok := m["$classname"].(string); ok {
				set[cn] = true
			}
		}
	}
	var s []string
	for k := range set {
		s = append(s, k)
	}
	sort.Strings(s)
	return strings.Join(s, ", ")
}

func topKeys(vs []any) string {
	set := map[string]bool{}
	for _, v := range vs {
		if m, ok := v.(map[string]any); ok {
			for k := range m {
				set[k] = true
			}
		}
	}
	var s []string
	for k := range set {
		s = append(s, k)
	}
	sort.Strings(s)
	if len(s) > 20 {
		s = append(s[:20], "…")
	}
	return strings.Join(s, ", ")
}
