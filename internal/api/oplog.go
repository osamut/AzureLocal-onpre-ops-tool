package api

import (
	"context"
	"net/http"
	"os/user"
	"time"

	"hvcm/internal/backend"
)

var osUser = func() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return "unknown"
}()

// audited wraps a change operation so it is recorded in the operation log with the PowerShell it ran.
func (s *Server) audited(r *http.Request, desc string, fn func(context.Context) error) func(context.Context) error {
	if s.OpLog == nil {
		return fn
	}
	client := r.RemoteAddr
	return func(ctx context.Context) error {
		ctx, calls := backend.WithOpCollector(ctx)
		start := time.Now()
		err := fn(ctx)
		rec := backend.OpRecord{Time: start, Operator: osUser, Client: client, Op: desc, Result: "ok",
			DurationMs: time.Since(start).Milliseconds(), Scripts: calls()}
		if err != nil {
			rec.Result, rec.Error = "error", backend.RedactText(err.Error())
		}
		s.OpLog.Add(rec)
		return err
	}
}

func (s *Server) opLogList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.OpLog.List())
}
