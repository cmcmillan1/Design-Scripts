package main

import (
	"math"
	"testing"
)

func TestCompactPathSyntax(t *testing.T) {
	s, err := parsePath("M10-20L30.5.5h5v-5zm1,1l2 2")
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 2 || !s[0].closed || len(s[0].pts) != 4 {
		t.Fatalf("got %+v", s)
	}
	if s[0].pts[1] != (pt{30.5, 0.5}) || s[0].pts[3] != (pt{35.5, -4.5}) {
		t.Fatalf("bad coords %+v", s[0].pts)
	}
	// relative moveto after Z is relative to the subpath start
	if s[1].pts[0] != (pt{11, -19}) {
		t.Fatalf("bad m after z: %+v", s[1].pts[0])
	}
}

func TestArcSemicircle(t *testing.T) {
	s, _ := parsePath("M0 0 A10 10 0 0 1 20 0")
	pts := s[0].pts
	last := pts[len(pts)-1]
	if last != (pt{20, 0}) {
		t.Fatalf("end %v", last)
	}
	for _, p := range pts {
		if math.Abs(math.Hypot(p[0]-10, p[1])-10) > 1e-6 {
			t.Fatalf("point off circle: %v", p)
		}
		if p[1] > 1e-9 { // sweep=1 in y-down space goes through negative y
			t.Fatalf("wrong sweep direction: %v", p)
		}
	}
	// compact flags "a1 1 0 01 5 5"
	if _, err := parsePath("M0 0a5 5 0 015 5"); err != nil {
		t.Fatal(err)
	}
}

func TestColors(t *testing.T) {
	for in, want := range map[string]string{"#abc": "#aabbcc", "rgb(255, 0, 10)": "#ff000a", "Navy": "#000080", "rgba(0,0,0,0.5)": "#000000"} {
		if got, _, ok := parseColor(in, ""); !ok || got != want {
			t.Errorf("%s → %s", in, got)
		}
	}
	if _, _, ok := parseColor("none", ""); ok {
		t.Error("none should not be a colour")
	}
}
