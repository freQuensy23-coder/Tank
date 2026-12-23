package queue

import "github.com/jackc/pgx/v5"

const (
	ClaimSQL   = claimSQL
	RecoverSQL = recoverSQL
)

func ClaimArguments(held []string) pgx.NamedArgs { return claimArguments(held) }

func (q *Queue) Document(r Request) (map[string]any, error) { return q.document(r) }
