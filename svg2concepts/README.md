# svg2concepts

Go, standard library only (Go 1.21+). `go build -o svg2concepts .`

## convert

```
svg2concepts convert drawing.svg [-o drawing.concepts.json] [-tol 0.25] [-fill-width 1] [-skip-fill-only] [-include-hidden]
```

Produces a JSON document with everything a Concepts file needs:

- **Dimensions**: the SVG's declared `width`/`height` in its own unit (mm, in, pt, px…), plus the same size in px (96/in) and pt (72/in), the viewBox, and the user-unit→px scale. `preserveAspectRatio` is honoured.
- **Layers**:
  - Inkscape: every `<g inkscape:groupmode="layer">`, named from `inkscape:label`. Sub-layers are flattened into their own layers, named `Parent / Child`.
  - Illustrator, Figma, Affinity and others: each top-level `<g>`, named from `data-name` or `id`.
  - Elements outside any layer go into `Layer 1`.
  - Layer order is bottom→top, the same as SVG paint order. Hidden layers are kept with `visible: false`, and layer opacity stays on the layer.
- **Strokes**:
  - Supported elements: path (all commands, including arcs), rect (with rounded corners), circle, ellipse, line, polyline, polygon, and `<use>`.
  - Curves are flattened to polylines within `-tol` px.
  - All transforms are applied, and stroke widths are scaled to px.
  - Colour and opacity are worked out from attributes, `style=""` and simple `<style>` class rules.
  - Shapes that only have a fill become outlines, keeping the fill colour.
- **Not converted, with a warning**: text (convert it to paths first), raster images, and gradients (these become gray).

## inspect

```
svg2concepts inspect sample.concepts -o dump/
```

Lists every entry in a Concepts file. It decodes binary plists (iOS `.concept`, NSKeyedArchiver) and msgpack (Windows/Android `.concepts`) to JSON, so the native structure can be read and matched.

## Native writer status

Neither native format is documented. The only public reverse-engineering is read-only (github.com/modulovalue/concepts_reader, iOS `.concept`). It shows that a file is a ZIP holding `Strokes.plist`, `Drawing.plist`, `Resources.plist` and `ImportedImages/`. Inside, strokes store points as little-endian float32 ×4 in `strokePointsNonOptionalAngles`, with `brushProperties` holding `brushWidth`, `brushAlpha` and `brushColor` (`UIRed`/`UIGreen`/`UIBlue`/`UIAlpha`), and a 4×4 float32 `diSavedTransform`. It does not cover layers. The writer needs a real sample file exported from Concepts, run through `inspect`, so the output matches what the app expects.
