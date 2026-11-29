// Package api implements the HTTP API used by the laptop agent.
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/ardwiinoo/tunas/internal/store"
)

// maxBody is the request body limit (1 MB).
const maxBody = 1 << 20

const errInternal = "internal error"

// Server is the HTTP handler set.
type Server struct {
	log      *slog.Logger
	db       *store.DB
	now      func() time.Time
	mux      *http.ServeMux
	rl       *rateLimiter
	chat     func(ctx context.Context, form, text string, history []ChatTurn) (ChatResult, error)
	confirm  func(ctx context.Context, id string, yes bool) string
	worklog  Worklog
	summary  func(ctx context.Context) (string, error)
	calendar Calendar
	command  CommandFunc
	overtime Overtime
	ambient  func(ctx context.Context) (until *time.Time, level string, err error) // /dnd and /cerewet (optional)
	day      func(ctx context.Context) (any, error)                                // GET /v1/agent/day (optional)
	focus    func(ctx context.Context, r FocusReport) error                        // POST /v1/agent/focus (optional)
	pet      Pet
	jokes    Jokes
	notify   func(ctx context.Context, text string) error // security warnings to the owner (optional)
	watch    authWatch

	statsMu   sync.Mutex
	statsLast map[int64]time.Time // device id → when its last 5-minute sample was stored
}

// Options configures the API.
type Options struct {
	DB  *store.DB // nil: only /healthz is served
	Now func() time.Time
	// RatePerMinute and RateBurst bound requests per client IP on /v1/.
	RatePerMinute, RateBurst int
	// Chat answers overlay chat (form may be "" for the server's active form).
	// An error is an LLM failure, reported to the agent as llm.Kind.
	Chat func(ctx context.Context, form, text string, history []ChatTurn) (ChatResult, error)
	// Confirm resolves a proposal returned by Chat (ChatResult.ConfirmID).
	Confirm func(ctx context.Context, id string, yes bool) string
	// Worklog serves the agent's worklog endpoints (Phase 7). Optional.
	Worklog Worklog
	// StatusSummary is the server part of /status for the laptop (Fase 8g). Optional.
	StatusSummary func(ctx context.Context) (string, error)
	// Calendar serves the laptop calendar endpoints and Command the
	// whitelisted slash commands (Fase 8d). Optional.
	Calendar Calendar
	Command  CommandFunc
	// Notify sends a security warning to the owner (new client address, token
	// expiring, many failed authentications). Optional.
	Notify func(ctx context.Context, text string) error
	// Overtime serves the overtime endpoints (Fase 10). Optional.
	Overtime Overtime
	// Ambient reads the do-not-disturb end and the bubble level for the laptop
	// (Fase 12a). Optional.
	Ambient func(ctx context.Context) (until *time.Time, level string, err error)
	// Day gives the numbers of the morning and end-of-day greetings (Fase 12b). Optional.
	Day func(ctx context.Context) (any, error)
	// Focus stores a focus timer report from the laptop (Fase 12d). Optional.
	Focus func(ctx context.Context, r FocusReport) error
	// Pet serves the watering game (Fase 12f). Optional.
	Pet Pet
	// Jokes serves the daily joke (Fase 14b). Optional.
	Jokes Jokes
}

// New builds the HTTP handler.
func New(log *slog.Logger, o Options) *Server {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.RatePerMinute == 0 {
		o.RatePerMinute, o.RateBurst = 120, 30
	}
	s := &Server{log: log, db: o.DB, now: o.Now, mux: http.NewServeMux(),
		rl: newRateLimiter(o.RatePerMinute, o.RateBurst, o.Now), chat: o.Chat, confirm: o.Confirm, worklog: o.Worklog, summary: o.StatusSummary,
		calendar: o.Calendar, command: o.Command, notify: o.Notify, overtime: o.Overtime, ambient: o.Ambient, day: o.Day, focus: o.Focus, pet: o.Pet, jokes: o.Jokes}
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if v := recover(); v != nil {
			s.log.Error("panic in handler", "path", r.URL.Path, "panic", v)
			writeError(w, http.StatusInternalServerError, errInternal)
		}
	}()
	s.mux.ServeHTTP(w, r)
}

// routes registers /v1/ endpoints (rate-limited).
func (s *Server) routes() {
	v1 := http.NewServeMux()
	s.mux.Handle("/v1/", s.rl.middleware(v1))
	s.registerAgentRoutes(v1)
	s.registerWorklogRoutes(v1)
	s.registerCalendarRoutes(v1)
	s.registerOvertimeRoutes(v1)
}

// healthz reports "ok" when the server (and its database, if configured) works.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if s.db != nil {
		if err := s.db.Healthy(r.Context()); err != nil {
			s.log.Warn("healthz: database unavailable", "err", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("db unavailable"))
			return
		}
	}
	_, _ = w.Write([]byte("ok"))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
