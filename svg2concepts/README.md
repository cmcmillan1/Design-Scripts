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

## ipad

```
svg2concepts ipad drawing.svg [more.svg | folder]... [-o drawing.concepts | -outdir out/]
                  [-template blank.concept] [-artboard] [-keep-hidden-layers] [-no-thumb]
                  [-tol 0.25] [-fill-width 1] [-skip-fill-only] [-include-hidden]
```

Writes `.concepts` files that the Concepts app on iPad (and iPhone) opens: AirDrop them, or save them to Files and open them in Concepts. A folder argument converts every `.svg` directly inside it.

- **Layers**: each SVG layer becomes a named Concepts layer, in the same bottom→top order.
  - Concepts files have no per-layer opacity or hidden flag, so layer opacity is baked into each stroke's opacity.
  - Hidden layers are skipped, with a warning. `-keep-hidden-layers` writes them, but they will be visible.
- **Size**: drawings are placed at true size on the infinite canvas, centred on the origin.
  - SVGs sized in px (or unitless) map 1 px → 1 pt, as iOS and Illustrator do.
  - Physical units keep their real size at 72 pt/in, so an A4 page is 595×842 pt.
  - `-artboard` adds a bottom "Artboard" layer with a thin gray outline of the page.
- **Strokes**:
  - Every path is written as a Pen stroke with smoothing off, so the flattened SVG geometry is kept exactly, with its colour, opacity and width.
  - Shapes that only have a fill become outlines, since Concepts strokes have no fill.
- **Preview**: a `Thumb.jpg` gallery preview is rendered (skip it with `-no-thumb`). The app replaces it the next time it saves.
- **`-template`**: copies the canvas and app settings (`Drawing.plist`, `metadata.plist`) from a `.concept` exported from your own iPad. Without it, a minimal set of settings is written. If a converted file won't open, make a blank drawing in Concepts, share it as a `.concept`, and pass it as the template.

## inspect

```
svg2concepts inspect sample.concepts -o dump/
```

Lists every entry in a Concepts file. It decodes binary plists (iOS `.concept`, NSKeyedArchiver) and msgpack (Windows/Android `.concepts`) to JSON, so the native structure can be read and matched.

## iPad file format notes

Neither native format is documented. The `ipad` writer is built from files saved by Concepts 6.x on iPad, including the samples in github.com/modulovalue/concepts_reader. Each was decoded with `inspect` and matched field by field: names, value types (float32 vs float64, int widths) and class chains.

- **Container**: a ZIP holding `Drawing.plist` (canvas and app settings), `Resources.plist` (imported images), `Strokes.plist` (the drawing), `Thumb.jpg` and `metadata.plist`.
- **Plists**: keyed-archive binary plists. Concepts uses its own encoder (`$archiver` = `THFormatObjCEncoder`) everywhere except `metadata.plist`, which uses standard `NSKeyedArchiver`.
- **Layers**: `Strokes.plist` → `StrokeManager.rootGroupLayers`, an array of `DrawingItemGroup`s (`name`, `groupItems`), bottom→top. `gridIndex`, `measurementIndex` and `activeIndex` index into that stack.
- **Strokes**:
  - Coordinates are in a y-up world with the origin at the view centre.
  - `strokePointsNonOptionalAngles` holds 16 bytes per point: x and y as little-endian float32, then four uint16 values. The last two are altitude (v/65535·π/2) and azimuth. The first two look like pressure-related values; the writer uses typical Pen values for them.
  - `brushProperties` holds `brushWidth`, `brushAlpha`, `brushToolNew` (1 = Pen) and a `UIColor`.
  - Closed strokes have `closed = true` and don't repeat their first point.
- **Not yet confirmed in the app**: the writer has been checked against the app's own files, but not yet by opening its output in Concepts on an iPad. The Windows/Android `.concepts` (msgpack) format is not written.
