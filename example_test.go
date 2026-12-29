// SPDX-License-Identifier: CC-BY-SA-3.0

package lzrc_test

import (
	"bytes"
	"io"
	"log"
	"os"

	"github.com/bodgit/lzrc"
)

func ExampleNewReader() {
	src := []byte("\xff\x00\x00\x00\x0dhello, world\n")

	r, err := lzrc.NewReader(bytes.NewReader(src))
	if err != nil {
		log.Fatal(err)
	}

	if _, err := io.Copy(os.Stdout, r); err != nil {
		log.Fatal(err)
	}

	if err := r.Close(); err != nil {
		log.Fatal(err)
	}
	// Output: hello, world
}
