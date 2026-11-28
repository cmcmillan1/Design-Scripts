package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// cmdIPad converts one or more SVGs (or folders of SVGs) to iPad Concepts files (.concepts).
func cmdIPad(args []string) {
	pos, fl := splitArgs(args)
	fs := flag.NewFlagSet("ipad", flag.ExitOnError)
	out := fs.String("o", "", "output file (single input only; default: <input>.concepts)")
	outDir := fs.String("outdir", "", "directory for the .concepts files (default: next to each SVG)")
	tmpl := fs.String("template", "", "blank .concept exported from your iPad; its canvas settings are reused")
	artboard := fs.Bool("artboard", false, "add an \"Artboard\" layer outlining the SVG page size")
	keepHidden := fs.Bool("keep-hidden-layers", false, "write hidden SVG layers too (they will be visible)")
	noThumb := fs.Bool("no-thumb", false, "skip the gallery preview image")
	tol := fs.Float64("tol", 0.25, "max curve-flattening error, in output px")
	fillW := fs.Float64("fill-width", 1, "stroke width (px) for shapes that only have a fill")
	skipFill := fs.Bool("skip-fill-only", false, "drop shapes that have a fill but no stroke")
	incHidden := fs.Bool("include-hidden", false, "also convert individually hidden elements")
	fs.Parse(fl)
	if len(pos) == 0 {
		usage()
	}

	inputs, err := expandSVGs(pos)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if *out != "" && len(inputs) != 1 {
		fmt.Fprintln(os.Stderr, "error: -o needs exactly one input; use -outdir for several")
		os.Exit(2)
	}
	if *outDir != "" {
		if err := os.MkdirAll(*outDir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	}

	failed := 0
	for _, in := range inputs {
		dst := *out
		if dst == "" {
			base := strings.TrimSuffix(filepath.Base(in), filepath.Ext(in)) + ".concepts"
			dir := filepath.Dir(in)
			if *outDir != "" {
				dir = *outDir
			}
			dst = filepath.Join(dir, base)
		}
		doc, warns, err := ConvertSVG(in, Options{
			FillOutlineWidth: *fillW, TolerancePx: *tol, SkipFillOnly: *skipFill, IncludeHidden: *incHidden,
		})
		if err == nil {
			var w2 map[string]int
			w2, err = WriteConcept(doc, dst, ConceptOptions{
				Template: *tmpl, IncludeHiddenLayer: *keepHidden, Artboard: *artboard, Thumbnail: !*noThumb,
			})
			for k, v := range w2 {
				warns[k] += v
			}
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: error: %v\n", in, err)
			failed++
			continue
		}
		total := 0
		for _, l := range doc.Layers {
			total += len(l.Strokes)
		}
		cv := doc.Canvas
		k := conceptScale(cv)
		fmt.Printf("%s → %s  (%g×%g %s = %g×%g pt, %d layers, %d strokes)\n",
			in, dst, cv.Width, cv.Height, cv.Unit, round(cv.WidthPx*k, 2), round(cv.HeightPx*k, 2), len(doc.Layers), total)
		printWarnings(warns)
	}
	if failed > 0 {
		os.Exit(1)
	}
}

// expandSVGs turns the arguments into a list of SVG files; a directory
// contributes the .svg files directly inside it.
func expandSVGs(args []string) ([]string, error) {
	var out []string
	for _, a := range args {
		st, err := os.Stat(a)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			out = append(out, a)
			continue
		}
		ents, err := os.ReadDir(a)
		if err != nil {
			return nil, err
		}
		var found []string
		for _, e := range ents {
			if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".svg") {
				found = append(found, filepath.Join(a, e.Name()))
			}
		}
		if len(found) == 0 {
			return nil, fmt.Errorf("%s: no .svg files", a)
		}
		sort.Strings(found)
		out = append(out, found...)
	}
	return out, nil
}
