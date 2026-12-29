// SPDX-License-Identifier: CC-BY-SA-3.0

package lzrc_test

import (
	"encoding/binary"
	"math/bits"
)

// encoder is a simple LZRC encoder for making test data. Its model is laid
// out as separate arrays, apart from distBits whose rows overlap.
type encoder struct {
	out      []byte
	low, rng uint32
	lc       byte
	state    int
	src      []byte
	pos      int
	literal  [8][256]byte
	distBits [8*39 + 64]byte
	dist     [19][8]byte
	match    [8][8]byte
	length   [8][31]byte
}

func newEncoder(lc byte, src []byte) *encoder {
	e := &encoder{rng: 0xffffffff, lc: lc, src: src}

	fill := func(b []byte) {
		for i := range b {
			b[i] = 0x80
		}
	}

	for i := range 8 {
		fill(e.literal[i][:])
		fill(e.match[i][:])
		fill(e.length[i][:])
	}

	for i := range e.dist {
		fill(e.dist[i][:])
	}

	fill(e.distBits[:])

	return e
}

func (e *encoder) add(n uint32) {
	low, carry := bits.Add32(e.low, n, 0)
	e.low = low

	for i := len(e.out) - 1; carry != 0; i-- {
		e.out[i]++
		if e.out[i] != 0 {
			carry = 0
		}
	}
}

func (e *encoder) normalize() {
	if e.rng < 1<<24 {
		e.out = append(e.out, byte(e.low>>24))
		e.low <<= 8
		e.rng <<= 8
	}
}

func (e *encoder) bit(p *byte, bit int) {
	e.normalize()

	bound := (e.rng >> 8) * uint32(*p)
	*p -= *p >> 3

	if bit == 1 {
		e.rng = bound
		*p += 31
	} else {
		e.add(bound)
		e.rng -= bound
	}
}

// tree encodes n, which is at least the tree's limit, from its top bit down.
func (e *encoder) tree(p []byte, n int) {
	for i := bits.Len(uint(n)) - 2; i >= 0; i-- {
		e.bit(&p[n>>(i+1)], n>>i&1)
	}
}

func (e *encoder) number(p []byte, number int) {
	n := bits.Len(uint(number)) - 1
	i := n - 1

	for range min(max(n-3, 0), 2) {
		e.bit(&p[3], number>>i&1)
		i--
	}

	if n > 5 {
		e.normalize()

		for range n - 5 {
			e.rng >>= 1
			if number>>i&1 == 0 {
				e.add(e.rng)
			}

			i--
		}
	}

	for j := 0; i >= 0; i, j = i-1, j+1 {
		e.bit(&p[j], number>>i&1)
	}
}

func (e *encoder) putLiteral() {
	last := 0
	if e.pos > 0 {
		last = int(e.src[e.pos-1])
	}

	e.bit(&e.match[e.state][0], 0)
	e.tree(e.literal[(e.pos&7<<8+last)>>e.lc&7][:], 0x100+int(e.src[e.pos]))
	e.pos++
	e.state = max(e.state-1, 0)
}

// putLength encodes a match of length+1 bytes, returning its bits.
func (e *encoder) putLength(length int) int {
	n := bits.Len(uint(length)) - 1

	e.bit(&e.match[e.state][0], 1)

	for i := range n {
		e.bit(&e.match[e.state][i+1], 1)
	}

	if n < 7 {
		e.bit(&e.match[e.state][n+1], 0)
	}

	if n > 0 {
		e.number(e.length[e.state][(n-1)<<2+e.pos<<(n-1)&3:], length)
	}

	return n
}

func (e *encoder) putMatch(length, dist int) {
	n := e.putLength(length)
	base, limit := n*39, 8

	if length > 2 {
		base, limit = base+7, 44
	}

	distBits := bits.Len(uint(dist)) - 1
	e.tree(e.distBits[base:], limit+distBits)
	e.number(e.dist[distBits][:], dist)

	e.pos += length + 1
	e.state = 6 + (e.pos+1)&1
}

func (e *encoder) finish() []byte {
	e.putLength(0xff)

	return append([]byte{e.lc}, binary.BigEndian.AppendUint32(e.out, e.low)...)
}

// compress compresses src, finding matches with a table of the last place
// each four bytes were seen.
func compress(lc byte, src []byte) []byte {
	e := newEncoder(lc, src)
	seen := make(map[string]int)

	for e.pos < len(src) {
		length, dist := 0, 0

		if e.pos+4 <= len(src) {
			if at, ok := seen[string(src[e.pos:e.pos+4])]; ok && e.pos-at < 1<<19 {
				dist = e.pos - at
				for length < 255 && e.pos+length < len(src) && src[at+length] == src[e.pos+length] {
					length++
				}
			}

			seen[string(src[e.pos:e.pos+4])] = e.pos
		}

		// A match of n bytes has length n-1, which can't be 255
		if length >= 4 {
			e.putMatch(length-1, dist)
		} else {
			e.putLiteral()
		}
	}

	return e.finish()
}
