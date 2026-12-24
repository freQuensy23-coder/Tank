package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	programmingError fault.Kind = "ProgrammingError"
	databaseError    fault.Kind = "DatabaseError"

	codeQueryCanceled        = "57014"
	codeSerializationFailure = "40001"
	codeDeadlockDetected     = "40P01"
)

var (
	ErrNotOpen   = fault.Runtime("Repository.open() must be called first")
	ErrStoreInTx = fault.Runtime("Store method called inside its own transaction; use the transaction")
)

var stateKinds = map[string]fault.Kind{
	"22001":                  "StringDataRightTruncation",
	"22003":                  "NumericValueOutOfRange",
	"22007":                  "InvalidDatetimeFormat",
	"22P02":                  "InvalidTextRepresentation",
	"22P05":                  "UntranslatableCharacter",
	"23502":                  "NotNullViolation",
	"23503":                  "ForeignKeyViolation",
	"23505":                  "UniqueViolation",
	"23514":                  "CheckViolation",
	"25006":                  "ReadOnlySqlTransaction",
	"25P02":                  "InFailedSqlTransaction",
	codeSerializationFailure: "SerializationFailure",
	codeDeadlockDetected:     "DeadlockDetected",
	"42501":                  "InsufficientPrivilege",
	"42601":                  "SyntaxError",
	"42703":                  "UndefinedColumn",
	"42804":                  "DatatypeMismatch",
	"42883":                  "UndefinedFunction",
	"42P01":                  "UndefinedTable",
	"53300":                  "TooManyConnections",
	"57P01":                  "AdminShutdown",
	"55P03":                  "LockNotAvailable",
	codeQueryCanceled:        "QueryCanceled",
	"P0001":                  "RaiseException",
}

var classKinds = map[string]fault.Kind{
	"08": "OperationalError",
	"22": "DataError",
	"23": "IntegrityError",
	"25": "InternalError",
	"40": "OperationalError",
	"42": "ProgrammingError",
	"53": "OperationalError",
	"55": "OperationalError",
	"57": "OperationalError",
}

type sqlError struct {
	kind  string
	cause error
}

func (e *sqlError) Error() string     { return e.cause.Error() }
func (e *sqlError) Unwrap() error     { return e.cause }
func (e *sqlError) ErrorKind() string { return e.kind }

func stateKind(code string) fault.Kind {
	if kind, ok := stateKinds[code]; ok {
		return kind
	}
	if len(code) >= 2 {
		if kind, ok := classKinds[code[:2]]; ok {
			return kind
		}
	}
	return databaseError
}

func conflicted(err error) bool {
	var state *pgconn.PgError
	return errors.As(err, &state) && (state.Code == codeSerializationFailure || state.Code == codeDeadlockDetected)
}

func Classify(ctx context.Context, err error) error { return translate(ctx, err) }

func translate(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var kinded fault.Kinded
	if errors.As(err, &kinded) {
		return err
	}
	var state *pgconn.PgError
	if errors.As(err, &state) {
		if state.Code == codeQueryCanceled && ctx.Err() != nil {
			return fmt.Errorf("%w: %w", ctx.Err(), err)
		}
		return &sqlError{kind: string(stateKind(state.Code)), cause: err}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %w", ctx.Err(), err)
	}
	var scan pgx.ScanArgError
	if errors.As(err, &scan) {
		return err
	}
	return &sqlError{kind: "OperationalError", cause: err}
}
