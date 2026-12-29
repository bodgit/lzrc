// SPDX-License-Identifier: CC-BY-SA-3.0

package lzrc_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"testing"
	"testing/iotest"

	"github.com/bodgit/lzrc"
)

func stored(data []byte) []byte {
	return append(binary.BigEndian.AppendUint32([]byte{0xff}, uint32(len(data))), data...) //nolint:gosec
}

// samples returns data exercising each part of the format. The largest is
// bigger than the Reader's buffer, with matches across all of its window.
func samples() map[string][]byte {
	rnd := rand.New(rand.NewSource(1)) //nolint:gosec

	noise := make([]byte, 500000)
	_, _ = rnd.Read(noise)

	var text []byte
	for i := range 2000 {
		text = fmt.Appendf(text, "%d green bottles hanging on the wall\n", 2000-i)
	}

	return map[string][]byte{
		"empty": {},
		"byte":  {0x55},
		"zeros": make([]byte, 100000),
		"text":  text,
		"noise": noise[:5000],
		"far":   bytes.Repeat(noise, 3),
	}
}

func TestReader(t *testing.T) {
	t.Parallel()

	for name, want := range samples() {
		for _, lc := range []byte{0, 5, 6, 7, 8} {
			if name == "far" && lc != 5 {
				continue // slow, and the type makes no difference to offsets
			}

			t.Run(fmt.Sprintf("%s lc %d", name, lc), func(t *testing.T) {
				t.Parallel()

				comp := compress(lc, want)

				r, err := lzrc.NewReader(bytes.NewReader(comp))
				if err != nil {
					t.Fatal(err)
				}

				got, err := io.ReadAll(r)
				if err != nil {
					t.Fatal(err)
				}

				if !bytes.Equal(got, want) {
					t.Fatalf("got %d bytes that differ from the %d compressed", len(got), len(want))
				}

				if err := r.Close(); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

func TestReaderInterface(t *testing.T) {
	t.Parallel()

	text := samples()["text"]

	for name, src := range map[string][]byte{"compressed": compress(5, text), "stored": stored(text)} {
		// Not an io.ByteReader, and returning a byte at a time
		r, err := lzrc.NewReader(iotest.OneByteReader(bytes.NewReader(src)))
		if err != nil {
			t.Fatal(err)
		}

		if err := iotest.TestReader(r, text); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReaderReset(t *testing.T) {
	t.Parallel()

	r := new(lzrc.Reader)

	for name, want := range samples() {
		for _, src := range [][]byte{compress(5, want), stored(want)} {
			// Abandoning one part way through mustn't affect the next
			if err := r.Reset(bytes.NewReader(src)); err != nil {
				t.Fatal(err)
			}

			_, _ = r.Read(make([]byte, 10))
			_ = r.Close()

			if err := r.Reset(struct{ io.Reader }{bytes.NewReader(src)}); err != nil {
				t.Fatal(err)
			}

			if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, want) {
				t.Errorf("%s: got %d bytes, %v, want %d", name, len(got), err, len(want))
			}
		}
	}
}

// TestReaderExact checks an io.ByteReader isn't read past the end.
func TestReaderExact(t *testing.T) {
	t.Parallel()

	src := bytes.NewReader(append(stored([]byte("data")), "rest"...))

	r, err := lzrc.NewReader(src)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Fatal(err)
	}

	if src.Len() != len("rest") {
		t.Errorf("%d bytes left, want %d", src.Len(), len("rest"))
	}
}

func TestReaderErrors(t *testing.T) {
	t.Parallel()

	text := samples()["text"][:200]
	comp := compress(5, text)

	far := newEncoder(5, []byte("abcdefgh"))
	far.putLiteral()
	far.putMatch(3, 2)

	tests := map[string]struct {
		src  []byte
		want error
	}{
		"empty":              {nil, io.ErrUnexpectedEOF},
		"short header":       {comp[:4], io.ErrUnexpectedEOF},
		"truncated":          {comp[:len(comp)/2], io.ErrUnexpectedEOF},
		"truncated stored":   {stored(text)[:100], io.ErrUnexpectedEOF},
		"match before start": {far.finish(), lzrc.ErrCorrupt},
		"input runs out":     {make([]byte, 5), io.ErrUnexpectedEOF},
	}

	for name, tt := range tests {
		r, err := lzrc.NewReader(bytes.NewReader(tt.src))
		if err == nil {
			_, err = io.Copy(io.Discard, r)
		}

		if !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}
	}

	r, err := lzrc.NewReader(iotest.TimeoutReader(iotest.OneByteReader(bytes.NewReader(comp))))
	if err == nil {
		_, err = io.Copy(io.Discard, r)
	}

	if !errors.Is(err, iotest.ErrTimeout) {
		t.Errorf("failing reader: got %v, want ErrTimeout", err)
	}
}

func TestReaderClosed(t *testing.T) {
	t.Parallel()

	r, err := lzrc.NewReader(bytes.NewReader(stored([]byte("data"))))
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if n, err := r.Read(make([]byte, 1)); n != 0 || err == nil || errors.Is(err, io.EOF) {
		t.Errorf("read after Close: got %d, %v", n, err)
	}
}

// FuzzReader checks arbitrary input never panics.
func FuzzReader(f *testing.F) {
	f.Add([]byte{0x05, 0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0, 0x11, 0x22})
	f.Add(stored([]byte("seed")))
	f.Add(compress(5, []byte("abcabcabcabcabcabcabcabc")))

	f.Fuzz(func(t *testing.T, src []byte) {
		r, err := lzrc.NewReader(bytes.NewReader(src))
		if err == nil {
			_, err = io.CopyN(io.Discard, r, 1<<20)
		}

		if err != nil && !errors.Is(err, lzrc.ErrCorrupt) &&
			!errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			t.Fatalf("unexpected error %v", err)
		}
	})
}

func BenchmarkReader(b *testing.B) {
	text := samples()["text"]
	comp := compress(5, text)
	r := new(lzrc.Reader)

	b.SetBytes(int64(len(text)))

	for b.Loop() {
		if err := r.Reset(bytes.NewReader(comp)); err != nil {
			b.Fatal(err)
		}

		if _, err := io.Copy(io.Discard, r); err != nil {
			b.Fatal(err)
		}
	}
}
