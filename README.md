[![GitHub release](https://img.shields.io/github/v/release/bodgit/lzrc)](https://github.com/bodgit/lzrc/releases)
[![Build Status](https://img.shields.io/github/actions/workflow/status/bodgit/lzrc/build.yml?branch=main)](https://github.com/bodgit/lzrc/actions?query=workflow%3ABuild)
[![Coverage Status](https://coveralls.io/repos/github/bodgit/lzrc/badge.svg?branch=main)](https://coveralls.io/github/bodgit/lzrc?branch=main)
[![GoDoc](https://godoc.org/github.com/bodgit/lzrc?status.svg)](https://godoc.org/github.com/bodgit/lzrc)
![GitHub go.mod Go version](https://img.shields.io/github/go-mod/go-version/bodgit/lzrc)

# lzrc

A Golang library for reading LZRC compressed data, the LZ77 and range coded
format used by the Sony PSP, with an interface like `compress/gzip`.

* Pure Go, with no dependencies outside of the standard library.
* Data is decompressed as a stream from any `io.Reader`, without needing to know how large it will be.
* A `Reader` can be reused with `Reset`, to read many small blocks without allocating a new one for each.
* Only decompression is supported.

```go
r, err := lzrc.NewReader(f)
if err != nil {
	return err
}

if _, err := io.Copy(w, r); err != nil {
	return err
}

return r.Close()
```

The format has no checksum, so damaged data isn't always detected. It also
doesn't record the uncompressed size, so limit how much you read when the data
isn't trusted.

## Licence

Uses libLZR by BenHur.

The decoder is a port to Go of
[libLZR](https://github.com/PSP-Archive/libLZR) 0.11, changed to decompress a
stream and to check for invalid data. Like libLZR, this library is licensed
under the
[Creative Commons Attribution-Share Alike 3.0 License](https://creativecommons.org/licenses/by-sa/3.0/).
