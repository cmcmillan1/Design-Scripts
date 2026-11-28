package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"unicode/utf16"
)

// ---------- binary plist (bplist00) writer ----------
//
// Values: bool, int, int64, float32 (written as a 4-byte real), float64,
// string, []byte, plUID, []any and *plDict. Scalars and strings are uniqued,
// as Apple's writer does; arrays, dicts and data are written once per use.

type plUID uint64

// plDict keeps keys in insertion order so output is deterministic.
type plDict struct {
	keys []string
	vals []any
}

func (d *plDict) set(k string, v any) *plDict {
	d.keys = append(d.keys, k)
	d.vals = append(d.vals, v)
	return d
}

type bpNode struct {
	v    any
	refs []int // children (arrays: elements; dicts: keys then values)
}

type bpWriter struct {
	nodes  []bpNode
	unique map[string]int
}

func encodeBPlist(root any) ([]byte, error) {
	w := &bpWriter{unique: map[string]int{}}
	top, err := w.flatten(root)
	if err != nil {
		return nil, err
	}
	n := len(w.nodes)
	refSize := intSize(uint64(n - 1))

	var buf bytes.Buffer
	buf.WriteString("bplist00")
	offsets := make([]uint64, n)
	for i, nd := range w.nodes {
		offsets[i] = uint64(buf.Len())
		w.encode(&buf, nd, refSize)
	}
	tableOff := uint64(buf.Len())
	offSize := intSize(tableOff)
	for _, o := range offsets {
		putUint(&buf, o, offSize)
	}
	tr := make([]byte, 32)
	tr[6], tr[7] = byte(offSize), byte(refSize)
	binary.BigEndian.PutUint64(tr[8:], uint64(n))
	binary.BigEndian.PutUint64(tr[16:], uint64(top))
	binary.BigEndian.PutUint64(tr[24:], tableOff)
	buf.Write(tr)
	return buf.Bytes(), nil
}

func (w *bpWriter) add(nd bpNode) int {
	w.nodes = append(w.nodes, nd)
	return len(w.nodes) - 1
}

func (w *bpWriter) scalar(key string, v any) int {
	if i, ok := w.unique[key]; ok {
		return i
	}
	i := w.add(bpNode{v: v})
	w.unique[key] = i
	return i
}

func (w *bpWriter) flatten(v any) (int, error) {
	switch x := v.(type) {
	case bool:
		return w.scalar(fmt.Sprint("b", x), x), nil
	case int:
		return w.scalar(fmt.Sprint("i", x), int64(x)), nil
	case int64:
		return w.scalar(fmt.Sprint("i", x), x), nil
	case float32:
		return w.scalar(fmt.Sprint("f", math.Float32bits(x)), x), nil
	case float64:
		return w.scalar(fmt.Sprint("d", math.Float64bits(x)), x), nil
	case string:
		return w.scalar("s"+x, x), nil
	case plUID:
		return w.scalar(fmt.Sprint("u", uint64(x)), x), nil
	case []byte:
		return w.add(bpNode{v: x}), nil
	case []any:
		i := w.add(bpNode{v: x})
		refs := make([]int, len(x))
		for j, e := range x {
			r, err := w.flatten(e)
			if err != nil {
				return 0, err
			}
			refs[j] = r
		}
		w.nodes[i].refs = refs
		return i, nil
	case *plDict:
		i := w.add(bpNode{v: x})
		refs := make([]int, 2*len(x.keys))
		for j, k := range x.keys {
			refs[j] = w.scalar("s"+k, k)
		}
		for j, e := range x.vals {
			r, err := w.flatten(e)
			if err != nil {
				return 0, err
			}
			refs[len(x.keys)+j] = r
		}
		w.nodes[i].refs = refs
		return i, nil
	}
	return 0, fmt.Errorf("bplist: unsupported type %T", v)
}

func (w *bpWriter) encode(buf *bytes.Buffer, nd bpNode, refSize int) {
	switch x := nd.v.(type) {
	case bool:
		if x {
			buf.WriteByte(0x09)
		} else {
			buf.WriteByte(0x08)
		}
	case int64:
		writeInt(buf, x)
	case float32:
		buf.WriteByte(0x22)
		binary.Write(buf, binary.BigEndian, math.Float32bits(x))
	case float64:
		buf.WriteByte(0x23)
		binary.Write(buf, binary.BigEndian, math.Float64bits(x))
	case plUID:
		s := intSize(uint64(x))
		buf.WriteByte(0x80 | byte(s-1))
		putUint(buf, uint64(x), s)
	case []byte:
		writeHeader(buf, 0x4, len(x))
		buf.Write(x)
	case string:
		ascii := true
		for i := 0; i < len(x); i++ {
			if x[i] >= 0x80 {
				ascii = false
				break
			}
		}
		if ascii {
			writeHeader(buf, 0x5, len(x))
			buf.WriteString(x)
		} else {
			u := utf16.Encode([]rune(x))
			writeHeader(buf, 0x6, len(u))
			for _, c := range u {
				binary.Write(buf, binary.BigEndian, c)
			}
		}
	case []any:
		writeHeader(buf, 0xa, len(x))
		for _, r := range nd.refs {
			putUint(buf, uint64(r), refSize)
		}
	case *plDict:
		writeHeader(buf, 0xd, len(x.keys))
		for _, r := range nd.refs {
			putUint(buf, uint64(r), refSize)
		}
	}
}

func writeHeader(buf *bytes.Buffer, kind byte, n int) {
	if n < 15 {
		buf.WriteByte(kind<<4 | byte(n))
		return
	}
	buf.WriteByte(kind<<4 | 0xf)
	writeInt(buf, int64(n))
}

func writeInt(buf *bytes.Buffer, v int64) {
	switch {
	case v >= 0 && v <= 0xff:
		buf.WriteByte(0x10)
		buf.WriteByte(byte(v))
	case v >= 0 && v <= 0xffff:
		buf.WriteByte(0x11)
		binary.Write(buf, binary.BigEndian, uint16(v))
	case v >= 0 && v <= 0xffffffff:
		buf.WriteByte(0x12)
		binary.Write(buf, binary.BigEndian, uint32(v))
	default:
		buf.WriteByte(0x13)
		binary.Write(buf, binary.BigEndian, v)
	}
}

func intSize(v uint64) int {
	switch {
	case v <= 0xff:
		return 1
	case v <= 0xffff:
		return 2
	case v <= 0xffffffff:
		return 4
	}
	return 8
}

func putUint(buf *bytes.Buffer, v uint64, size int) {
	for i := size - 1; i >= 0; i-- {
		buf.WriteByte(byte(v >> (8 * i)))
	}
}

// ---------- keyed archive builder ----------
//
// Concepts writes its documents with its own keyed encoder
// ("THFormatObjCEncoder") using the NSKeyedArchiver layout: $objects[0] is
// "$null", objects reference each other by UID, and each object's $class
// points at a {$classname, $classes} entry.

type archiver struct {
	name    string
	objs    []any
	classes map[string]plUID
	strs    map[string]plUID
}

func newArchiver(name string) *archiver {
	return &archiver{name: name, objs: []any{"$null"}, classes: map[string]plUID{}, strs: map[string]plUID{}}
}

func (a *archiver) add(v any) plUID {
	a.objs = append(a.objs, v)
	return plUID(len(a.objs) - 1)
}

// str stores a string object once and returns its UID.
func (a *archiver) str(s string) plUID {
	if u, ok := a.strs[s]; ok {
		return u
	}
	u := a.add(s)
	a.strs[s] = u
	return u
}

func (a *archiver) class(chain []string, hints []string) plUID {
	if u, ok := a.classes[chain[0]]; ok {
		return u
	}
	cl := make([]any, len(chain))
	for i, c := range chain {
		cl[i] = c
	}
	d := (&plDict{}).set("$classes", cl)
	if len(hints) > 0 {
		h := make([]any, len(hints))
		for i, c := range hints {
			h[i] = c
		}
		d.set("$classhints", h)
	}
	d.set("$classname", chain[0])
	u := a.add(d)
	a.classes[chain[0]] = u
	return u
}

// object reserves a slot (so a parent comes before its children, as in the
// app's own files) and returns the dict to fill and its UID.
func (a *archiver) object(chain ...string) (*plDict, plUID) {
	return a.objectHinted(nil, chain...)
}

// objectHinted is object with $classhints on the class entry (UIColor → NSColor).
func (a *archiver) objectHinted(hints []string, chain ...string) (*plDict, plUID) {
	d := &plDict{}
	u := a.add(d)
	d.set("$class", a.class(chain, hints))
	return d, u
}

func (a *archiver) array(chain []string, items []plUID) plUID {
	d, u := a.object(chain...)
	l := make([]any, len(items))
	for i, it := range items {
		l[i] = it
	}
	d.set("NS.objects", l)
	return u
}

func (a *archiver) mutableArray(items []plUID) plUID {
	return a.array([]string{"NSMutableArray", "NSArray", "NSObject"}, items)
}

func (a *archiver) mutableSet(items []plUID) plUID {
	return a.array([]string{"NSMutableSet", "NSSet", "NSObject"}, items)
}

func (a *archiver) dictionary(chain []string, keys []string, vals []plUID) plUID {
	d, u := a.object(chain...)
	ks, vs := make([]any, len(keys)), make([]any, len(vals))
	for i, k := range keys {
		ks[i] = a.str(k)
	}
	for i, v := range vals {
		vs[i] = v
	}
	d.set("NS.keys", ks).set("NS.objects", vs)
	return u
}

func (a *archiver) date(secondsSince2001 float64) plUID {
	d, u := a.object("NSDate", "NSObject")
	d.set("NS.time", secondsSince2001)
	return u
}

func (a *archiver) bytes(root plUID) ([]byte, error) {
	top := (&plDict{}).
		set("$version", 100000).
		set("$archiver", a.name).
		set("$top", (&plDict{}).set("root", root)).
		set("$objects", a.objs)
	return encodeBPlist(top)
}
