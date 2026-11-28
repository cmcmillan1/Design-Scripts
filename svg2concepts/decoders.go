package main

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"
	"unicode/utf16"
)

// ---------- binary plist (bplist00) → generic Go values ----------
// UIDs (used by NSKeyedArchiver) decode to map{"$uid": n}; data → map{"$data": base64}.

func decodeBPlist(b []byte) (any, error) {
	if len(b) < 40 || string(b[:6]) != "bplist" {
		return nil, errors.New("not a binary plist")
	}
	tr := b[len(b)-32:]
	offSize := int(tr[6])
	refSize := int(tr[7])
	numObj := int(binary.BigEndian.Uint64(tr[8:16]))
	top := int(binary.BigEndian.Uint64(tr[16:24]))
	tableOff := int(binary.BigEndian.Uint64(tr[24:32]))
	readN := func(p []byte) int {
		v := 0
		for _, x := range p {
			v = v<<8 | int(x)
		}
		return v
	}
	if tableOff+numObj*offSize > len(b) {
		return nil, errors.New("corrupt offset table")
	}
	offs := make([]int, numObj)
	for i := range offs {
		offs[i] = readN(b[tableOff+i*offSize : tableOff+(i+1)*offSize])
	}
	var parse func(i, depth int) (any, error)
	parse = func(i, depth int) (any, error) {
		if i >= numObj || depth > 512 {
			return nil, errors.New("bad object ref")
		}
		p := offs[i]
		if p >= len(b) {
			return nil, errors.New("bad offset")
		}
		marker := b[p]
		hi, lo := marker>>4, int(marker&0xf)
		p++
		length := func() (int, int, error) { // len, new pos
			if lo != 0xf {
				return lo, p, nil
			}
			if p >= len(b) {
				return 0, p, errors.New("eof")
			}
			n := 1 << (b[p] & 0xf)
			if p+1+n > len(b) {
				return 0, p, errors.New("eof")
			}
			return readN(b[p+1 : p+1+n]), p + 1 + n, nil
		}
		switch hi {
		case 0x0:
			switch marker {
			case 0x08:
				return false, nil
			case 0x09:
				return true, nil
			}
			return nil, nil
		case 0x1:
			n := 1 << lo
			if p+n > len(b) {
				return nil, errors.New("eof")
			}
			if n == 8 {
				return int64(binary.BigEndian.Uint64(b[p:])), nil
			}
			return int64(readN(b[p : p+n])), nil
		case 0x2:
			if lo == 2 {
				return float64(math.Float32frombits(binary.BigEndian.Uint32(b[p:]))), nil
			}
			return math.Float64frombits(binary.BigEndian.Uint64(b[p:])), nil
		case 0x3:
			sec := math.Float64frombits(binary.BigEndian.Uint64(b[p:]))
			return time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(sec * 1e9)).Format(time.RFC3339), nil
		case 0x4:
			n, q, err := length()
			if err != nil || q+n > len(b) {
				return nil, errors.New("bad data")
			}
			return map[string]any{"$data": base64.StdEncoding.EncodeToString(b[q : q+n]), "$len": n}, nil
		case 0x5:
			n, q, err := length()
			if err != nil || q+n > len(b) {
				return nil, errors.New("bad string")
			}
			return string(b[q : q+n]), nil
		case 0x6:
			n, q, err := length()
			if err != nil || q+2*n > len(b) {
				return nil, errors.New("bad utf16")
			}
			u := make([]uint16, n)
			for k := range u {
				u[k] = binary.BigEndian.Uint16(b[q+2*k:])
			}
			return string(utf16.Decode(u)), nil
		case 0x8:
			return map[string]any{"$uid": readN(b[p : p+lo+1])}, nil
		case 0xA, 0xC:
			n, q, err := length()
			if err != nil {
				return nil, err
			}
			arr := make([]any, n)
			for k := 0; k < n; k++ {
				v, err := parse(readN(b[q+k*refSize:q+(k+1)*refSize]), depth+1)
				if err != nil {
					return nil, err
				}
				arr[k] = v
			}
			return arr, nil
		case 0xD:
			n, q, err := length()
			if err != nil {
				return nil, err
			}
			m := make(map[string]any, n)
			for k := 0; k < n; k++ {
				kv, err := parse(readN(b[q+k*refSize:q+(k+1)*refSize]), depth+1)
				if err != nil {
					return nil, err
				}
				vv, err := parse(readN(b[q+(n+k)*refSize:q+(n+k+1)*refSize]), depth+1)
				if err != nil {
					return nil, err
				}
				m[fmt.Sprint(kv)] = vv
			}
			return m, nil
		}
		return nil, fmt.Errorf("unknown plist marker 0x%02x", marker)
	}
	return parse(top, 0)
}

// ---------- msgpack → generic Go values ----------

type mpReader struct {
	b []byte
	p int
}

func (r *mpReader) need(n int) error {
	if r.p+n > len(r.b) {
		return errors.New("unexpected end of msgpack data")
	}
	return nil
}

func (r *mpReader) uint(n int) (uint64, error) {
	if err := r.need(n); err != nil {
		return 0, err
	}
	var v uint64
	for i := 0; i < n; i++ {
		v = v<<8 | uint64(r.b[r.p+i])
	}
	r.p += n
	return v, nil
}

func (r *mpReader) bytes(n int) ([]byte, error) {
	if err := r.need(n); err != nil {
		return nil, err
	}
	v := r.b[r.p : r.p+n]
	r.p += n
	return v, nil
}

func (r *mpReader) value(depth int) (any, error) {
	if depth > 512 {
		return nil, errors.New("msgpack nesting too deep")
	}
	if err := r.need(1); err != nil {
		return nil, err
	}
	c := r.b[r.p]
	r.p++
	switch {
	case c <= 0x7f:
		return int64(c), nil
	case c >= 0xe0:
		return int64(int8(c)), nil
	case c&0xf0 == 0x80:
		return r.mapN(int(c&0x0f), depth)
	case c&0xf0 == 0x90:
		return r.arrN(int(c&0x0f), depth)
	case c&0xe0 == 0xa0:
		s, err := r.bytes(int(c & 0x1f))
		return string(s), err
	}
	sized := func(n int) (int, error) { v, err := r.uint(n); return int(v), err }
	switch c {
	case 0xc0:
		return nil, nil
	case 0xc2:
		return false, nil
	case 0xc3:
		return true, nil
	case 0xc4, 0xc5, 0xc6:
		n, err := sized(1 << (c - 0xc4))
		if err != nil {
			return nil, err
		}
		d, err := r.bytes(n)
		return map[string]any{"$bin": base64.StdEncoding.EncodeToString(d), "$len": n}, err
	case 0xc7, 0xc8, 0xc9:
		n, err := sized(1 << (c - 0xc7))
		if err != nil {
			return nil, err
		}
		t, err := r.uint(1)
		if err != nil {
			return nil, err
		}
		d, err := r.bytes(n)
		return map[string]any{"$ext": int8(t), "$bin": base64.StdEncoding.EncodeToString(d)}, err
	case 0xca:
		v, err := r.uint(4)
		return float64(math.Float32frombits(uint32(v))), err
	case 0xcb:
		v, err := r.uint(8)
		return math.Float64frombits(v), err
	case 0xcc, 0xcd, 0xce, 0xcf:
		v, err := r.uint(1 << (c - 0xcc))
		return v, err
	case 0xd0:
		v, err := r.uint(1)
		return int64(int8(v)), err
	case 0xd1:
		v, err := r.uint(2)
		return int64(int16(v)), err
	case 0xd2:
		v, err := r.uint(4)
		return int64(int32(v)), err
	case 0xd3:
		v, err := r.uint(8)
		return int64(v), err
	case 0xd4, 0xd5, 0xd6, 0xd7, 0xd8:
		t, err := r.uint(1)
		if err != nil {
			return nil, err
		}
		d, err := r.bytes(1 << (c - 0xd4))
		return map[string]any{"$ext": int8(t), "$bin": base64.StdEncoding.EncodeToString(d)}, err
	case 0xd9, 0xda, 0xdb:
		n, err := sized(1 << (c - 0xd9))
		if err != nil {
			return nil, err
		}
		s, err := r.bytes(n)
		return string(s), err
	case 0xdc, 0xdd:
		n, err := sized(2 << (c - 0xdc))
		if err != nil {
			return nil, err
		}
		return r.arrN(n, depth)
	case 0xde, 0xdf:
		n, err := sized(2 << (c - 0xde))
		if err != nil {
			return nil, err
		}
		return r.mapN(n, depth)
	}
	return nil, fmt.Errorf("unknown msgpack byte 0x%02x at %d", c, r.p-1)
}

func (r *mpReader) arrN(n, depth int) (any, error) {
	if n > len(r.b) {
		return nil, errors.New("array length exceeds data")
	}
	a := make([]any, n)
	for i := range a {
		v, err := r.value(depth + 1)
		if err != nil {
			return a[:i], err
		}
		a[i] = v
	}
	return a, nil
}

func (r *mpReader) mapN(n, depth int) (any, error) {
	if n > len(r.b) {
		return nil, errors.New("map length exceeds data")
	}
	m := make(map[string]any, n)
	for i := 0; i < n; i++ {
		k, err := r.value(depth + 1)
		if err != nil {
			return m, err
		}
		v, err := r.value(depth + 1)
		if err != nil {
			return m, err
		}
		m[fmt.Sprint(k)] = v
	}
	return m, nil
}

// decodeMsgpackAll decodes a stream of concatenated msgpack values.
func decodeMsgpackAll(b []byte) ([]any, error) {
	r := &mpReader{b: b}
	var out []any
	for r.p < len(b) {
		v, err := r.value(0)
		if err != nil {
			return out, err
		}
		out = append(out, v)
	}
	return out, nil
}
