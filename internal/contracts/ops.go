package contracts

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Review interface {
	List(ctx context.Context, q record.Record) (record.Record, error)
	Show(ctx context.Context, subject string, q record.Record) (record.Record, error)
	Report(ctx context.Context, start, end time.Time, q record.Record) (record.Record, error)
	Label(ctx context.Context, input record.Record) (record.Record, error)
}

type Calibration interface {
	Acquire(ctx context.Context, inputPath, outputPath string) (record.Record, error)
}

type Replay interface {
	Fixture(ctx context.Context, path string, options record.Record) (record.Record, error)
	Reproduce(ctx context.Context, dir, sha, mode string) (record.Record, error)
}
