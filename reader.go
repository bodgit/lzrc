// SPDX-License-Identifier: CC-BY-SA-3.0

// Package lzrc implements reading of LZRC compressed data, the LZ77 and range
// coded format used by the Sony PSP, for example for the blocks of a
// NPUMDIMG disc image.
//
// The format has no checksum, so damaged data isn't always detected.
//
// Uses libLZR by BenHur (http://www.psp-programming.com/benhur).
//
// The decoder is a port to Go of LZRDecompress in libLZR 0.11, changed to
// decompress a stream and to check for invalid data. Like libLZR this package
// is licensed under the Creative Commons Attribution-Share Alike 3.0 License
// (https://creativecommons.org/licenses/by-sa/3.0/).
package lzrc

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ErrCorrupt is returned when reading data that isn't valid LZRC.
var ErrCorrupt = errors.New("lzrc: invalid compressed data")

const (
	headerSize = 5    // type byte and initial buffer
	storedFlag = 0x80 // in the type, the data isn't compressed

	// The probabilities of all of the decisions are kept in one table, with
	// those for each kind of decision starting at these offsets. Those for a
	// single char start at zero.
	offsetBitsTable = 2033 // number of bits of a sequence's offset
	offsetTable     = 2344 // sequence offset
	sequenceTable   = 2488 // single char or sequence, and number of bits of its length
	lengthTable     = 2552 // sequence length
	tableSize       = 2800

	initialProb   = 0x80
	minMask       = 1 << 24
	maxLengthBits = 6
	endOfStream   = 0xff // sequence length marking the end

	// An offset with more bits than maxOffsetBits would use probabilities
	// belonging to sequenceTable, so none is as far back as windowSize.
	maxOffsetBits = 17
	windowSize    = 1 << (maxOffsetBits + 2)

	minFill = 512
	maxFill = 1 << 16
)

// Reader is an io.ReadCloser that decompresses LZRC data.
type Reader struct {
	r   io.ByteReader
	br  *bufio.Reader // reused by Reset, nil if never needed
	err error         // sticky, returned once buf is read

	stored int64 // bytes left if stored uncompressed, or -1

	mask, buffer uint32
	typ          byte
	state        int // 6 or 7 after a sequence, then one less after each char
	pos          int // of the output, of which only the low bits are used
	table        [tableSize]byte

	buf  []byte // output, of which at least the last windowSize is kept
	read int    // how much of buf has been read
}

// NewReader returns a Reader decompressing the data read from r, having read
// its header. If r isn't also an io.ByteReader more data than necessary may
// be read from r.
func NewReader(r io.Reader) (*Reader, error) {
	z := new(Reader)
	if err := z.Reset(r); err != nil {
		return nil, err
	}

	return z, nil
}

// Reset discards the Reader's state and makes it read from r as if returned
// by NewReader, which avoids allocating a new one.
func (z *Reader) Reset(r io.Reader) error {
	if br, ok := r.(io.ByteReader); ok {
		z.r = br
	} else {
		if z.br == nil {
			z.br = bufio.NewReader(r)
		} else {
			z.br.Reset(r)
		}

		z.r = z.br
	}

	z.err = nil
	z.stored = -1
	z.mask = 0xffffffff
	z.state, z.pos = 0, 0
	z.buf, z.read = z.buf[:0], 0

	var hdr [headerSize]byte
	for i := range hdr {
		hdr[i] = z.readByte()
	}

	if z.err != nil {
		return z.err
	}

	z.typ = hdr[0]
	z.buffer = binary.BigEndian.Uint32(hdr[1:])

	if z.typ&storedFlag != 0 {
		z.stored = int64(z.buffer)
	}

	for i := range z.table {
		z.table[i] = initialProb
	}

	return nil
}

// Read implements io.Reader. It returns io.ErrUnexpectedEOF if the data ends
// too soon and ErrCorrupt if it is invalid.
func (z *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	for z.read == len(z.buf) {
		if z.err != nil {
			return 0, z.err
		}

		z.fill(len(p))
	}

	n := copy(p, z.buf[z.read:])
	z.read += n

	return n, nil
}

// Close closes the Reader. It doesn't close the underlying io.Reader.
func (z *Reader) Close() error {
	if z.err == nil || errors.Is(z.err, io.EOF) {
		z.err = errClosed
		z.read = len(z.buf)

		return nil
	}

	if errors.Is(z.err, errClosed) {
		return nil
	}

	return z.err
}

var errClosed = errors.New("lzrc: reader is closed")

// fill adds about n bytes to buf, all of which has been read, or sets err.
func (z *Reader) fill(n int) {
	if len(z.buf) >= windowSize+windowSize/4 {
		z.buf = z.buf[:copy(z.buf, z.buf[len(z.buf)-windowSize:])]
	}

	z.read = len(z.buf)

	// Enough to be worthwhile, but not so much that buf gets too large
	want := len(z.buf) + min(max(n, minFill), maxFill)

	for z.err == nil && len(z.buf) < want {
		if z.stored >= 0 {
			z.copyByte()
		} else {
			z.decode()
		}
	}
}

func (z *Reader) copyByte() {
	if z.stored == 0 {
		z.err = io.EOF

		return
	}

	if b := z.readByte(); z.err == nil {
		z.buf = append(z.buf, b)
		z.stored--
	}
}

// readByte returns the next byte of input. Once err is set the results of
// decoding are meaningless, and mustn't be added to buf.
func (z *Reader) readByte() byte {
	if z.err != nil {
		return 0
	}

	b, err := z.r.ReadByte()
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}

		z.err = fmt.Errorf("lzrc: %w", err)
	}

	return b
}

// fillBuffer reads another byte into the buffer if necessary.
func (z *Reader) fillBuffer() {
	if z.mask < minMask {
		z.buffer = z.buffer<<8 + uint32(z.readByte())
		z.mask <<= 8
	}
}

// nextBit returns the next bit, whose probability is at i in the table.
func (z *Reader) nextBit(i int) int {
	z.fillBuffer()

	p := &z.table[i]
	value := (z.mask >> 8) * uint32(*p)
	*p -= *p >> 3

	if z.buffer < value {
		z.mask = value
		*p += 31

		return 1
	}

	z.buffer -= value
	z.mask -= value

	return 0
}

// getNumber returns a number made of a one followed by n+1 bits. The
// probabilities of the first two and last three of those start at base, inc
// apart, and any between them don't have one.
func (z *Reader) getNumber(n, base, inc int) int {
	number := 1

	if n >= 3 {
		number = number<<1 + z.nextBit(base+3*inc)
	}

	if n >= 4 {
		number = number<<1 + z.nextBit(base+3*inc)
	}

	if n >= 5 {
		z.fillBuffer()

		for ; n >= 5; n-- {
			number <<= 1
			z.mask >>= 1

			if z.buffer < z.mask {
				number++
			} else {
				z.buffer -= z.mask
			}
		}
	}

	number = number<<1 + z.nextBit(base)

	if n >= 1 {
		number = number<<1 + z.nextBit(base+inc)
	}

	if n >= 2 {
		number = number<<1 + z.nextBit(base+2*inc)
	}

	return number
}

// decode adds a single char or a sequence to buf, or sets err.
func (z *Reader) decode() {
	if z.nextBit(sequenceTable+z.state) == 0 {
		z.char()

		return
	}

	length, offset := z.sequence()

	switch {
	case z.err != nil:
		return
	case length == endOfStream:
		z.err = io.EOF

		return
	case offset > len(z.buf):
		z.err = ErrCorrupt

		return
	}

	// Copied a byte at a time as the sequence can overlap itself
	for range length + 1 {
		z.buf = append(z.buf, z.buf[len(z.buf)-offset])
	}

	z.pos += length + 1
	z.state = (z.pos+1)&0x01 + 6
}

// char adds a single char to buf. Its probabilities are chosen by three bits
// of its position and the char before it, depending on the type of data.
func (z *Reader) char() {
	last := 0
	if len(z.buf) > 0 {
		last = int(z.buf[len(z.buf)-1])
	}

	base := ((z.pos&0x07<<8+last)>>z.typ&0x07)*0xff - 1
	number := 1

	for number <= 0xff {
		number = number<<1 + z.nextBit(base+number)
	}

	if z.err != nil {
		return
	}

	z.buf = append(z.buf, byte(number)) // drops the leading one
	z.pos++
	z.state = max(z.state-1, 0)
}

// sequence returns the length and offset of a sequence of chars to copy from
// earlier in the output. The length is one less than the number of chars, or
// endOfStream.
func (z *Reader) sequence() (int, int) {
	// Find the number of bits of the length
	bits := -1
	for i := sequenceTable + z.state + 8; bits < maxLengthBits && z.nextBit(i) == 1; i += 8 {
		bits++
	}

	length := 1

	if bits >= 0 {
		length = z.getNumber(bits, lengthTable+bits<<5+z.pos<<bits&0x03<<3+z.state, 8)
		if length == endOfStream {
			return length, 0
		}
	}

	return length, z.offset(offsetBitsTable+bits, length > 2)
}

// offset returns how far back a sequence is, or sets err. Long sequences can
// be further back.
func (z *Reader) offset(base int, long bool) int {
	start := 64

	if long {
		base += 56
		start = 352
	}

	// Find the number of bits, times eight
	bits, bit := -1, 0

	for i := 1; bits < 0; i = i<<1 + bit {
		bits = i<<4 - start
		bit = z.nextBit(base + i<<3)
	}

	if bit == 0 {
		if bits == 0 {
			return 1
		}

		bits -= 8
	}

	if bits > maxOffsetBits*8 {
		if z.err == nil {
			z.err = ErrCorrupt
		}

		return 0
	}

	return z.getNumber(bits/8, offsetTable+bits, 1)
}
