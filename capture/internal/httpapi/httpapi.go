package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/capture"
	"github.com/freQuensy23-coder/Tank/capture/internal/rest"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	ReasonInvalidRequest = "INVALID_REQUEST"
	ReasonInternalError  = "INTERNAL_ERROR"

	requestLimit = 1 << 20
	flushStale   = 30 * time.Second
)

type Fetcher interface {
	Fetch(ctx context.Context, method, rawURL string, params, headers map[string]string, body any, priority int) (*rest.Fetched, error)
}

type Service interface {
	Repair(ctx context.Context, token string, start, end time.Time, budget time.Duration) (map[string]captureapi.Repaired, error)
	Streams() captureapi.StreamsResponse
	Ready() bool
	Status() capture.Status
	LastFlush() time.Time
}

type Deps struct {
	Fetcher Fetcher
	Service Service
	Leader  *Leader
	Clock   clock.Clock
	Log     *slog.Logger
}

type server struct{ Deps }

func New(d Deps) http.Handler {
	s := server{d}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /fetch", s.fetch)
	mux.HandleFunc("POST /repair", s.repair)
	mux.HandleFunc("GET /streams", s.streams)
	mux.HandleFunc("/healthz", s.healthz)
	mux.HandleFunc("/readyz", s.readyz)
	mux.HandleFunc("/status", s.status)
	return s.guarded(mux)
}

type answer struct {
	http.ResponseWriter
	begun bool
}

func (a *answer) WriteHeader(status int) {
	a.begun = true
	a.ResponseWriter.WriteHeader(status)
}

func (a *answer) Write(data []byte) (int, error) {
	a.begun = true
	return a.ResponseWriter.Write(data)
}

func (s server) guarded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := &answer{ResponseWriter: w}
		err := capture.Guard(func() error {
			next.ServeHTTP(out, r)
			return nil
		})
		if err == nil {
			return
		}
		s.Log.Error("request panicked", "path", r.URL.Path, "class", fault.KindOf(err), "at", capture.Site(err))
		if !out.begun {
			refuse(out, http.StatusInternalServerError, ReasonInternalError)
		}
	})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(body)
}

func refuse(w http.ResponseWriter, status int, reason string) {
	reply(w, status, captureapi.Failure{Reason: reason})
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, requestLimit))
	if err == nil {
		err = json.Unmarshal(data, into)
	}
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		refuse(w, http.StatusRequestEntityTooLarge, ReasonInvalidRequest)
		return false
	}
	refuse(w, http.StatusBadRequest, ReasonInvalidRequest)
	return false
}

func (s server) repair(w http.ResponseWriter, r *http.Request) {
	var request captureapi.RepairRequest
	if !read(w, r, &request) {
		return
	}
	if request.Start.IsZero() || request.End.IsZero() {
		refuse(w, http.StatusBadRequest, ReasonInvalidRequest)
		return
	}
	if !s.Leader.Held() {
		refuse(w, http.StatusServiceUnavailable, captureapi.ReasonNotLeader)
		return
	}
	budget := time.Duration(request.BudgetMS) * time.Millisecond
	repaired, err := s.Service.Repair(r.Context(), request.TokenID, request.Start, request.End, budget)
	switch {
	case r.Context().Err() != nil, errors.Is(err, capture.ErrLockNotHeld), errors.Is(err, capture.ErrStopped):
		refuse(w, http.StatusServiceUnavailable, captureapi.ReasonNotLeader)
	case err == nil:
		reply(w, http.StatusOK, captureapi.RepairResponse{Instruments: repaired})
	default:
		s.Log.Warn("repair request failed", "token", request.TokenID, "class", fault.KindOf(err), "at", capture.Site(err))
		refuse(w, http.StatusInternalServerError, ReasonInternalError)
	}
}

func (s server) streams(w http.ResponseWriter, _ *http.Request) {
	if !s.Leader.Held() {
		refuse(w, http.StatusServiceUnavailable, captureapi.ReasonNotLeader)
		return
	}
	reply(w, http.StatusOK, s.Service.Streams())
}

func (s server) health() (healthy bool, reason string) {
	if missing := s.Leader.missing(); missing != "" {
		return false, missing
	}
	last := s.Service.LastFlush()
	if last.IsZero() || s.Clock.Now().Sub(last) > flushStale {
		return false, "no recent market flush"
	}
	return true, "ok"
}

func say(w http.ResponseWriter, good bool, text string) {
	if !good {
		http.Error(w, text, http.StatusServiceUnavailable)
		return
	}
	_, _ = io.WriteString(w, text+"\n")
}

func (s server) healthz(w http.ResponseWriter, _ *http.Request) {
	healthy, reason := s.health()
	say(w, healthy, reason)
}

func (s server) readyz(w http.ResponseWriter, _ *http.Request) {
	if s.Service.Ready() {
		say(w, true, "ready")
		return
	}
	say(w, false, "streams connecting")
}

func (s server) status(w http.ResponseWriter, _ *http.Request) {
	healthy, reason := s.health()
	reply(w, http.StatusOK, map[string]any{"healthy": healthy, "reason": reason, "capture": s.Service.Status()})
}
