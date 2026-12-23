package httpx

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const decodingError = fault.Kind("DecodingError")

func decode(resp *http.Response, method string) {
	if method == http.MethodHead || resp.StatusCode == http.StatusSwitchingProtocols {
		return
	}
	var encodings []string
	for _, value := range resp.Header.Values("Content-Encoding") {
		for _, name := range strings.Split(value, ",") {
			encodings = append(encodings, strings.ToLower(strings.TrimSpace(name)))
		}
	}
	slices.Reverse(encodings)
	decoded := false
	for _, name := range encodings {
		open := decoders(name)
		if open == nil {
			continue
		}
		resp.Body = &decodedBody{raw: resp.Body, open: open}
		decoded = true
	}
	if decoded {
		resp.Header.Del("Content-Encoding")
		resp.Header.Del("Content-Length")
		resp.ContentLength = -1
		resp.Uncompressed = true
	}
}

func decoders(name string) func(r *bufio.Reader) (io.Reader, error) {
	switch name {
	case "gzip":
		return func(r *bufio.Reader) (io.Reader, error) { return gzip.NewReader(r) }
	case "deflate":
		return openDeflate
	case "zstd":
		return func(r *bufio.Reader) (io.Reader, error) {
			decoder, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1))
			if err != nil {
				return nil, err
			}
			return decoder.IOReadCloser(), nil
		}
	}
	return nil
}

func openDeflate(r *bufio.Reader) (io.Reader, error) {
	head, err := r.Peek(2)
	if err == nil && head[0]&0x0f == 8 && (int(head[0])<<8|int(head[1]))%31 == 0 {
		return zlib.NewReader(r)
	}
	return flate.NewReader(r), nil
}

type decodedBody struct {
	raw     io.ReadCloser
	open    func(r *bufio.Reader) (io.Reader, error)
	decoder io.Reader
	source  *sourceErrors
	err     error
}

type sourceErrors struct {
	io.Reader
	err error
}

func (s *sourceErrors) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

func (b *decodedBody) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if b.decoder == nil {
		b.source = &sourceErrors{Reader: b.raw}
		buffered := bufio.NewReader(b.source)
		if _, err := buffered.Peek(1); err != nil {
			b.err = b.explain(err)
			return 0, b.err
		}
		decoder, err := b.open(buffered)
		if err != nil {
			b.err = b.explain(err)
			return 0, b.err
		}
		b.decoder = decoder
	}
	n, err := b.decoder.Read(p)
	if err != nil {
		b.err = b.explain(err)
	}
	return n, b.err
}

func (b *decodedBody) explain(err error) error {
	switch {
	case b.source.err != nil:
		return b.source.err
	case errors.Is(err, io.EOF):
		return io.EOF
	}
	return fault.Wrap(decodingError, err, "%s", err.Error())
}

func (b *decodedBody) Close() error {
	if closer, ok := b.decoder.(io.Closer); ok {
		_ = closer.Close()
	}
	return b.raw.Close()
}
