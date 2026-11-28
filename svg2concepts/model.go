package main

// Intermediate representation: everything the Concepts writer needs,
// independent of either native format.

type Document struct {
	Source string  `json:"source"`
	Canvas Canvas  `json:"canvas"`
	Layers []Layer `json:"layers"`
}

// Canvas keeps the SVG's declared size, and the same size in pixels (96/in)
// and points (72/in), so either can be used when writing the native file.
type Canvas struct {
	Width      float64    `json:"width"`
	Height     float64    `json:"height"`
	Unit       string     `json:"unit"` // unit as declared in the SVG: px, mm, in, pt...
	WidthPx    float64    `json:"widthPx"`
	HeightPx   float64    `json:"heightPx"`
	WidthPt    float64    `json:"widthPt"`
	HeightPt   float64    `json:"heightPt"`
	ViewBox    [4]float64 `json:"viewBox"`
	UserToPx   float64    `json:"userUnitToPx"` // 1 user unit = this many px (uniform)
	Background string     `json:"background,omitempty"`
}

type Layer struct {
	Name    string   `json:"name"`
	Visible bool     `json:"visible"`
	Opacity float64  `json:"opacity"`
	Strokes []Stroke `json:"strokes"`
}

// Stroke is a polyline in canvas pixels (viewBox already applied).
type Stroke struct {
	ID          string       `json:"id,omitempty"`
	Points      [][2]float64 `json:"points"`
	Closed      bool         `json:"closed"`
	Color       string       `json:"color"` // #rrggbb
	Opacity     float64      `json:"opacity"`
	Width       float64      `json:"width"` // px
	Fill        string       `json:"fill,omitempty"`
	FillOpacity float64      `json:"fillOpacity,omitempty"`
}
