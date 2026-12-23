package clickhouse

import (
	"context"
	"iter"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Client struct{ base string }

func New(rawURL string, user, password *string, database string) (*Client, error)
func (c *Client) Database() string
func (c *Client) WithDatabase(name string) *Client
func (c *Client) Rows(ctx context.Context, query string, params Params) ([]record.Record, error)
func (c *Client) Stream(ctx context.Context, query string, params Params) iter.Seq2[[]byte, error]
func (c *Client) Exec(ctx context.Context, query string, params Params) error
func (c *Client) Insert(ctx context.Context, table string, lines [][]byte) error
func (c *Client) NextVersion() uint64
func (c *Client) Close()

type Params map[string]string

type Query struct {
	clauses []string
	params  Params
}

func (q *Query) Param(value any, kind string) string
func (q *Query) Where(clause string)
func (q *Query) Predicate() string
func (q *Query) Params() Params

func Literal(value any, kind string) (string, error)
func Time(t time.Time) string

type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string
func (e *StatusError) ErrorKind() string
