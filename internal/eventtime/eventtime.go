package eventtime

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Anchor struct {
	Type string
	TS   timeprec.Timestamp
}

func (a Anchor) Record() record.Record
func EventAnchor(event record.Record, at *time.Time) (Anchor, error)
func T0Pending(event record.Record, at time.Time) (bool, error)
func KnownAt(row record.Record) (time.Time, bool)
