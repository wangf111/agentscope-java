package product

import (
	"bytes"
	"io"
)

func ioNopCloser(raw []byte) io.ReadCloser {
	return io.NopCloser(bytes.NewReader(raw))
}
