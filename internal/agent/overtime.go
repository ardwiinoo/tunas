package agent

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// OvertimeSaved is the server's answer to POST /v1/agent/overtime.
type OvertimeSaved struct {
	ID        int64  `json:"id"`
	Text      string `json:"text"`
	Duplicate bool   `json:"duplicate"`
}

// PostOvertime sends one /lembur command (idempotent on ClientID).
func (c *Client) PostOvertime(ctx context.Context, it OvertimeItem) (OvertimeSaved, error) {
	var out OvertimeSaved
	err := c.do(ctx, http.MethodPost, "/v1/agent/overtime", it, &out)
	return out, err
}

// OvertimeAPI is the part of the client the overtime queue needs.
type OvertimeAPI interface {
	PostOvertime(ctx context.Context, it OvertimeItem) (OvertimeSaved, error)
}

// OvertimeResult is what the bubble shows after a /lembur command.
type OvertimeResult struct {
	Synced bool   // the server applied it
	Queued bool   // kept locally until the server is reachable
	Text   string // the server's answer (when synced)
	Reject string // the server refused it: nothing kept
}

// Show is the one line for the bubble (Bahasa Indonesia).
func (r OvertimeResult) Show() string {
	switch {
	case r.Reject != "":
		return "❌ " + r.Reject
	case r.Queued:
		return "Tersimpan ✓ (menunggu sinkron)"
	case r.Text != "":
		return "✅ " + r.Text
	}
	return "Tersimpan ✓"
}

// WriteOvertime runs a /lembur write command from the laptop: the local queue
// first (so it survives being offline), then it tries to send it. args is what
// followed /lembur. The command carries the local day and moment, so a command
// that waits in the queue still means "today" and "now" as the owner saw them.
func (a *Agent) WriteOvertime(ctx context.Context, args string) (OvertimeResult, error) {
	a.init()
	now := a.Now()
	it := OvertimeItem{ClientID: newClientID(), Text: strings.TrimSpace(args), Date: now.Format(time.DateOnly), At: now}
	if err := a.Buf.QueueOvertime(ctx, it); err != nil {
		return OvertimeResult{}, err
	}
	a.queueChanged(ctx)
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := a.sendOvertime(sctx, it)
	if err != nil {
		a.Log.Info("overtime command queued until the server is reachable", "err", err)
		a.kickWorklog()
		return OvertimeResult{Queued: true}, nil
	}
	return res, nil
}

// sendOvertime posts one queued command and removes it once the server has
// it (or has rejected it for good: a 400 will never succeed).
func (a *Agent) sendOvertime(ctx context.Context, it OvertimeItem) (OvertimeResult, error) {
	api, ok := a.API.(OvertimeAPI)
	if !ok {
		return OvertimeResult{}, errors.New("overtime not supported by this API")
	}
	saved, err := api.PostOvertime(ctx, it)
	var se *StatusError
	if errors.As(err, &se) && se.Code == http.StatusBadRequest {
		a.Log.Warn("overtime command rejected by the server", "reason", se.Reason)
		_ = a.Buf.DoneOvertime(ctx, it.ClientID)
		a.queueChanged(ctx)
		return OvertimeResult{Reject: se.Reason}, nil
	}
	if err != nil {
		return OvertimeResult{}, err
	}
	if err := a.Buf.DoneOvertime(ctx, it.ClientID); err != nil {
		return OvertimeResult{}, err
	}
	a.queueChanged(ctx)
	return OvertimeResult{Synced: true, Text: saved.Text}, nil
}

// flushOvertime sends every queued command, oldest first; it stops at the
// first failure. It returns how many were confirmed.
func (a *Agent) flushOvertime(ctx context.Context) (int, error) {
	items, err := a.Buf.PendingOvertime(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, it := range items {
		if _, err := a.sendOvertime(ctx, it); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (a *Agent) queuedOvertime(ctx context.Context) int {
	items, err := a.Buf.PendingOvertime(ctx)
	if err != nil {
		return 0
	}
	return len(items)
}
