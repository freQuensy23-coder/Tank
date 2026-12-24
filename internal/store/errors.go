package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	"0A000":                  "FeatureNotSupported",
	"22001":                  "StringDataRightTruncation",
	"22003":                  "NumericValueOutOfRange",
	"22007":                  "InvalidDatetimeFormat",
	"22008":                  "DatetimeFieldOverflow",
	"22012":                  "DivisionByZero",
	"22021":                  "CharacterNotInRepertoire",
	"22P02":                  "InvalidTextRepresentation",
	"22P05":                  "UntranslatableCharacter",
	"23502":                  "NotNullViolation",
	"23503":                  "ForeignKeyViolation",
	"23505":                  "UniqueViolation",
	"23514":                  "CheckViolation",
	"25006":                  "ReadOnlySqlTransaction",
	"25P02":                  "InFailedSqlTransaction",
	"25P03":                  "IdleInTransactionSessionTimeout",
	"28P01":                  "InvalidPassword",
	"3D000":                  "InvalidCatalogName",
	codeSerializationFailure: "SerializationFailure",
	"40003":                  "StatementCompletionUnknown",
	codeDeadlockDetected:     "DeadlockDetected",
	"42501":                  "InsufficientPrivilege",
	"42601":                  "SyntaxError",
	"42703":                  "UndefinedColumn",
	"42804":                  "DatatypeMismatch",
	"42883":                  "UndefinedFunction",
	"42P01":                  "UndefinedTable",
	"42P06":                  "DuplicateSchema",
	"42P07":                  "DuplicateTable",
	"53100":                  "DiskFull",
	"53200":                  "OutOfMemory",
	"53300":                  "TooManyConnections",
	"54000":                  "ProgramLimitExceeded",
	"55P03":                  "LockNotAvailable",
	codeQueryCanceled:        "QueryCanceled",
	"57P01":                  "AdminShutdown",
	"57P02":                  "CrashShutdown",
	"57P03":                  "CannotConnectNow",
	"58030":                  "IoError",
	"P0001":                  "RaiseException",
	"XX000":                  "InternalError_",
	"XX001":                  "DataCorrupted",
	"XX002":                  "IndexCorrupted",
}

var classKinds = map[string]fault.Kind{
	"08": "OperationalError",
	"0A": "NotSupportedError",
	"20": "ProgrammingError",
	"21": "ProgrammingError",
	"22": "DataError",
	"23": "IntegrityError",
	"24": "InternalError",
	"25": "InternalError",
	"26": "ProgrammingError",
	"27": "OperationalError",
	"28": "OperationalError",
	"2B": "InternalError",
	"2D": "InternalError",
	"2F": "OperationalError",
	"34": "ProgrammingError",
	"38": "OperationalError",
	"39": "OperationalError",
	"3B": "OperationalError",
	"3D": "ProgrammingError",
	"3F": "ProgrammingError",
	"40": "OperationalError",
	"42": "ProgrammingError",
	"44": "ProgrammingError",
	"53": "OperationalError",
	"54": "OperationalError",
	"55": "OperationalError",
	"57": "OperationalError",
	"58": "OperationalError",
	"F0": "OperationalError",
	"HV": "OperationalError",
	"P0": "ProgrammingError",
	"XX": "InternalError",
}

var outages = []string{
	"OperationalError", "AdminShutdown", "CrashShutdown", "CannotConnectNow", "TooManyConnections",
	"DiskFull", "OutOfMemory", "IoError",
}

type sqlError struct {
	kind  string
	cause error
}

func (e *sqlError) Error() string     { return e.cause.Error() }
func (e *sqlError) Unwrap() error     { return e.cause }
func (e *sqlError) ErrorKind() string { return e.kind }

func Outage(err error) bool {
	return err != nil && slices.Contains(outages, fault.KindOf(err))
}

func Refused(err error) bool {
	var state *pgconn.PgError
	return errors.As(err, &state) && (strings.HasPrefix(state.Code, "22") || strings.HasPrefix(state.Code, "23"))
}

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
