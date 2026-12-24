package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strings"
	"time"

	"github.com/mymmrac/telego"
	ta "github.com/mymmrac/telego/telegoapi"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
)

const (
	server          = "https://api.telegram.org"
	unusedToken     = "0:00000000000000000000000000000000000"
	jsonType        = "application/json"
	binaryType      = "application/octet-stream"
	invalidURL      = "InvalidURL"
	wrongAnswerType = "AttributeError"
)

type caller struct {
	bot   *telego.Bot
	http  *http.Client
	token string
}

var _ ta.Caller = (*caller)(nil)

func newCaller(token string, wait time.Duration, transport http.RoundTripper) (*caller, error) {
	c := &caller{token: token, http: httpx.NewClient(httpx.Options{
		Connect: wait, Read: wait, UseProxyEnv: true, Transport: transport,
	})}
	bot, err := telego.NewBot(unusedToken,
		telego.WithDiscardLogger(), telego.WithAPICaller(c), telego.WithRequestConstructor(constructor{}))
	c.bot = bot
	return c, err
}

type capturedKey struct{}

type captured struct {
	result json.RawMessage
	err    error
}

func (c *caller) typed(ctx context.Context, call func(ctx context.Context) error) (json.RawMessage, error) {
	answer := &captured{}
	err := call(context.WithValue(ctx, capturedKey{}, answer))
	if answer.err != nil {
		return nil, answer.err
	}
	if err != nil {
		return nil, fault.Wrap(fault.RuntimeError, err, "Telegram request could not be built")
	}
	return answer.result, nil
}

func (c *caller) raw(ctx context.Context, method string, parameters any) (json.RawMessage, error) {
	data, err := constructor{}.JSONRequest(parameters)
	if err != nil {
		return nil, err
	}
	return c.post(ctx, method, data)
}

func (c *caller) Call(ctx context.Context, url string, data *ta.RequestData) (*ta.Response, error) {
	result, err := c.post(ctx, url[strings.LastIndexByte(url, '/')+1:], data)
	if answer, ok := ctx.Value(capturedKey{}).(*captured); ok {
		answer.result, answer.err = result, err
	}
	if err != nil {
		return nil, err
	}
	return &ta.Response{Ok: true}, nil
}

func (c *caller) post(ctx context.Context, method string, data *ta.RequestData) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/bot"+c.token+"/"+method, bytes.NewReader(data.BodyRaw))
	if err != nil {
		return nil, &contracts.TelegramTransportError{Kind: invalidURL, NotSent: true}
	}
	req.Header.Set("Content-Type", data.ContentType)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(err)
	}
	body, err := httpx.ReadLimited(resp, math.MaxInt64)
	if err != nil {
		return nil, &contracts.TelegramTransportError{Kind: fault.KindOf(httpx.Classify(err))}
	}
	return parse(method, resp.StatusCode, body)
}

func transportError(err error) error {
	return &contracts.TelegramTransportError{Kind: fault.KindOf(httpx.Classify(err)), NotSent: httpx.NotSent(err)}
}

func parse(method string, status int, body []byte) (json.RawMessage, error) {
	if !json.Valid(body) {
		return nil, &contracts.TelegramTransportError{Kind: string(fault.JSONDecodeError)}
	}
	var answer struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter float64 `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, &contracts.TelegramTransportError{Kind: wrongAnswerType}
	}
	if status != http.StatusOK || !answer.OK {
		return nil, &contracts.TelegramAPIError{
			Method: method, HTTPStatus: status, Description: answer.Description,
			After: time.Duration(answer.Parameters.RetryAfter * float64(time.Second)),
		}
	}
	return answer.Result, nil
}

func decode(result json.RawMessage, into any) error {
	if json.Unmarshal(result, into) != nil {
		return &contracts.TelegramTransportError{Kind: string(fault.TypeError)}
	}
	return nil
}

type constructor struct{}

func (constructor) JSONRequest(parameters any) (*ta.RequestData, error) {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(parameters); err != nil {
		return nil, fault.Wrap(fault.ValueError, err, "Telegram request could not be built")
	}
	return &ta.RequestData{ContentType: jsonType, BodyRaw: body.Bytes()}, nil
}

type upload struct {
	*bytes.Reader
	name, contentType string
	content           []byte
}

func (u *upload) Name() string { return u.name }

func newUpload(m contracts.FileMessage) *upload {
	contentType := m.ContentType
	if contentType == "" {
		contentType = binaryType
	}
	return &upload{Reader: bytes.NewReader(m.Content), name: m.Filename, contentType: contentType, content: m.Content}
}

func (constructor) MultipartRequest(fields map[string]string, files map[string]ta.NamedReader) (*ta.RequestData, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, name := range sorted(fields) {
		if err := form.WriteField(name, fields[name]); err != nil {
			return nil, err
		}
	}
	for _, name := range sorted(files) {
		file, ok := files[name].(*upload)
		if !ok {
			return nil, fault.Type("Telegram file %s has an unknown form", name)
		}
		part, err := form.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {fmt.Sprintf(`form-data; name="%s"; filename="%s"`, name, headerName(file.name))},
			"Content-Type":        {file.contentType},
		})
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(file.content); err != nil {
			return nil, err
		}
	}
	if err := form.Close(); err != nil {
		return nil, err
	}
	return &ta.RequestData{
		ContentType: mime.FormatMediaType("multipart/form-data", map[string]string{"boundary": form.Boundary()}),
		BodyRaw:     body.Bytes(),
	}, nil
}

func headerName(name string) string {
	var clean strings.Builder
	for _, r := range name {
		switch {
		case r == '\\':
			clean.WriteString(`\\`)
		case r == '"', r < ' ' && r != '\x1b':
			fmt.Fprintf(&clean, "%%%02X", r)
		default:
			clean.WriteRune(r)
		}
	}
	return clean.String()
}

func sorted[V any](values map[string]V) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
