package testkit

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

func TestAFullServerIsAskedAgainAndOtherErrorsAreNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		full, broken := fmt.Errorf("connect: %w", &pgconn.PgError{Code: tooManyConnections}), &pgconn.PgError{Code: "28P01"}
		answers := []error{full, full, nil}
		tries := 0
		open := func(context.Context) error { tries++; return answers[tries-1] }
		if err := whenThereIsRoom(t.Context(), open); err != nil || tries != 3 {
			t.Fatalf("%v after %d tries", err, tries)
		}
		answers, tries = []error{broken}, 0
		if err := whenThereIsRoom(t.Context(), open); !errors.Is(err, broken) || tries != 1 {
			t.Fatalf("%v after %d tries", err, tries)
		}
		start := clock.System{}.Mono()
		err := whenThereIsRoom(t.Context(), func(context.Context) error { return full })
		if waited := (clock.System{}).Mono() - start; !errors.Is(err, full) || waited != longestRoomWait {
			t.Fatalf("%v after %s", err, waited)
		}
	})
}
