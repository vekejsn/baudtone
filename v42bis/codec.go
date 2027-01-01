// Package v42bis implements the streaming ITU-T V.42bis dictionary codec.
// Each direction has its own dictionary. Apply it only to an ordered,
// error-corrected stream, never to individual retransmitted frames.
package v42bis

import "errors"

const (
	MaxCodes  = 2048
	MaxString = 32
	first     = 259 // three controls followed by the 256 single-octet roots
)

var (
	ErrParameters = errors.New("v42bis: unsupported dictionary parameters")
	ErrData       = errors.New("v42bis: invalid compressed stream")
)

type node struct {
	parent, child, sibling uint16
	value, length          byte
}

type dictionary struct {
	nodes                    []node
	size, limit, next, width int
	match, previous, added   uint16
	escape                   byte
	compressed               bool
	bits                     uint32
	nbits                    int
}

func (d *dictionary) reset(size, limit int) error {
	if size < 512 || size > MaxCodes || limit < 6 || limit > MaxString {
		return ErrParameters
	}
	nodes := d.nodes
	if len(nodes) == size {
		clear(nodes)
	} else {
		nodes = make([]node, size)
	}
	*d = dictionary{nodes: nodes, size: size, limit: limit, next: first, width: 9}
	for i := 0; i < 256; i++ {
		d.nodes[i+3] = node{value: byte(i), length: 1}
	}
	return nil
}

func (d *dictionary) find(code uint16, b byte) uint16 {
	for i := d.nodes[code].child; i != 0; i = d.nodes[i].sibling {
		if d.nodes[i].value == b {
			return i
		}
	}
	return 0
}

// V.42bis §§6.4-6.5. Reserve the next unused code by pruning the first
// leaf in cyclic order. Internal nodes must keep their code indefinitely.
func (d *dictionary) add(code uint16, b byte) uint16 {
	p := &d.nodes[code]
	if code == 0 || int(p.length) >= d.limit || d.find(code, b) != 0 {
		return 0
	}
	i := uint16(d.next)
	d.nodes[i] = node{parent: code, sibling: p.child, value: b, length: p.length + 1}
	p.child = i
	for {
		d.next++
		if d.next == d.size {
			d.next = first
		}
		n := &d.nodes[d.next]
		if n.child != 0 {
			continue
		}
		if n.parent != 0 {
			link := &d.nodes[n.parent].child
			for int(*link) != d.next {
				link = &d.nodes[*link].sibling
			}
			*link = n.sibling
			*n = node{}
		}
		return i
	}
}

// matchByte advances the greedy match. A new entry cannot itself be
// matched by the immediately following string (§6.3).
func (d *dictionary) matchByte(b byte) uint16 {
	old := d.match
	if old != 0 {
		if child := d.find(old, b); child != 0 && child != d.added {
			d.match = child
			return 0
		}
		d.previous = old
	}
	d.added = d.add(d.previous, b)
	d.previous = 0
	d.match = uint16(b) + 3
	return old
}

// Encoder starts in transparent mode. Reset once per negotiated connection.
// Do not copy an Encoder after its first Reset.
type Encoder struct {
	dictionary
	chars, cost int
}

// Reset initializes the negotiated P1 code count and P2 string length.
func (e *Encoder) Reset(codes, length int) error {
	e.chars, e.cost = 0, 0
	return e.reset(codes, length)
}

func (e *Encoder) put(dst []byte, code uint16) []byte {
	e.bits |= uint32(code) << e.nbits
	e.nbits += e.width
	for e.nbits >= 8 {
		dst = append(dst, byte(e.bits))
		e.bits >>= 8
		e.nbits -= 8
	}
	return dst
}

func (e *Encoder) align(dst []byte, control uint16) []byte {
	dst = e.put(dst, control)
	if e.nbits > 0 {
		dst = append(dst, byte(e.bits))
	}
	e.bits, e.nbits = 0, 0
	return dst
}

func (e *Encoder) emit(dst []byte, code uint16) []byte {
	e.chars += int(e.nodes[code].length)
	e.cost += e.width
	if !e.compressed {
		return dst
	}
	for int(code) >= 1<<e.width {
		dst = e.put(dst, 2) // STEPUP
		e.width++
	}
	return e.put(dst, code)
}

// Encode appends encoded octets to dst. Set flush when the peer must
// receive even the last partial match. Flushing does not reset the dictionary.
func (e *Encoder) Encode(dst, src []byte, flush bool) []byte {
	for _, b := range src {
		if code := e.matchByte(b); code != 0 {
			dst = e.emit(dst, code)
			// Compare actual match lengths to their packed cost, with
			// hysteresis so mixed binary/text traffic does not oscillate.
			if e.chars >= 64 {
				if !e.compressed && e.cost < 7*e.chars {
					dst = append(dst, e.escape, 0) // ECM
					e.compressed = true
				} else if e.compressed && e.cost > 8*e.chars {
					dst = e.align(dst, 0) // ETM
					e.compressed = false
				}
				e.chars, e.cost = 0, 0
			}
		}
		if !e.compressed {
			dst = append(dst, b)
			if b == e.escape {
				dst = append(dst, 1) // EID
			}
		}
		if b == e.escape {
			e.escape += 51
		}
	}
	if flush && e.compressed {
		if e.match != 0 {
			dst = e.emit(dst, e.match)
			e.previous, e.match = e.match, 0
		}
		if e.nbits != 0 {
			dst = e.align(dst, 1) // FLUSH
		}
	}
	return dst
}

// Decoder accepts arbitrary fragments, including split escapes and codewords.
// Do not copy a Decoder after its first Reset.
type Decoder struct {
	dictionary
	escaped bool
}

func (d *Decoder) Reset(codes, length int) error {
	d.escaped = false
	return d.reset(codes, length)
}

// Decode appends recovered octets to dst. An error requires reinitializing
// the connection. For bounded input reserve (len(src)+1)*MaxString bytes.
func (d *Decoder) Decode(dst, src []byte) ([]byte, error) {
	for _, b := range src {
		if !d.compressed {
			if d.escaped {
				d.escaped = false
				switch b {
				case 0:
					d.previous, d.match = d.match, 0
					d.compressed = true
					continue
				case 1:
					b = d.escape
					d.escape += 51
				case 2:
					d.Reset(d.size, d.limit)
					continue
				default:
					return dst, ErrData
				}
			} else if b == d.escape {
				d.escaped = true
				continue
			}
			d.matchByte(b)
			dst = append(dst, b)
			continue
		}
		d.bits |= uint32(b) << d.nbits
		d.nbits += 8
		if d.nbits < d.width {
			continue
		}
		code := uint16(d.bits & ((1 << d.width) - 1))
		d.bits >>= d.width
		d.nbits -= d.width
		switch code {
		case 0, 1:
			if d.bits != 0 {
				return dst, ErrData
			}
			d.nbits = 0
			d.compressed = code == 1
		case 2:
			if 1<<d.width >= d.size {
				return dst, ErrData
			}
			d.width++
		default:
			if int(code) >= d.size || d.nodes[code].length == 0 {
				return dst, ErrData
			}
			var str [MaxString]byte
			n := len(str)
			for i := code; i != 0; i = d.nodes[i].parent {
				n--
				str[n] = d.nodes[i].value
			}
			d.add(d.previous, str[n])
			if d.nodes[code].length == 0 {
				return dst, ErrData
			}
			d.previous = code
			for _, c := range str[n:] {
				if c == d.escape {
					d.escape += 51
				}
			}
			dst = append(dst, str[n:]...)
		}
	}
	return dst, nil
}
