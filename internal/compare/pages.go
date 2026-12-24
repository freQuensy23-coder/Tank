package compare

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type answer struct {
	URL     string            `json:"url"`
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"`
}

type web map[string]answer

func pagesOf(raw []byte) (web, error) {
	var given struct {
		Pages []answer `json:"pages"`
	}
	if err := json.Unmarshal(raw, &given); err != nil {
		return nil, fault.Value("The pages of the case cannot be read")
	}
	found := web{}
	for _, page := range given.Pages {
		if page.Status == 0 {
			page.Status = http.StatusOK
		}
		found[page.URL] = page
	}
	return found, nil
}

func (w web) RoundTrip(r *http.Request) (*http.Response, error) {
	page, ok := w[r.URL.String()]
	if !ok {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("the comparison has no network")}
	}
	answer := &http.Response{
		StatusCode: page.Status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{}, Request: r,
		Body: io.NopCloser(bytes.NewReader(page.Body)), ContentLength: int64(len(page.Body)),
	}
	for name, value := range page.Headers {
		answer.Header.Set(name, value)
	}
	return answer, nil
}
