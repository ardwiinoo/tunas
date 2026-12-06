package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/ardwiinoo/tunas/internal/jokes"
)

// Jokes is what the joke endpoint needs (PRD Fase 14b): the mode, and a joke
// under it. Nothing about a joke is stored.
type Jokes interface {
	Mode(ctx context.Context) string
	State(ctx context.Context) jokes.State
	Joke(ctx context.Context, kind string) (jokes.Result, bool)
}

// getJoke is GET /v1/agent/joke?type=teks|gambar. A text joke is JSON
// {"kind":"teks","text":...}; a picture is the picture itself (image/jpeg or
// image/png). Anything else - the mode does not allow that kind, the source
// failed, the picture was bad - is 204 with no body: the laptop then says a
// default sentence, and nobody sees an error. The joke is not logged here.
func (s *Server) getJoke(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("type")
	if kind != jokes.KindText && kind != jokes.KindPhoto {
		writeError(w, http.StatusBadRequest, "type must be teks or gambar")
		return
	}
	res, ok := s.jokes.Joke(r.Context(), kind)
	if !ok {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if kind == jokes.KindPhoto {
		if len(res.Image.Data) == 0 || (res.Image.Type != "image/jpeg" && res.Image.Type != "image/png") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", res.Image.Type)
		w.Header().Set("Content-Length", strconv.Itoa(len(res.Image.Data)))
		_, _ = w.Write(res.Image.Data)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"kind": jokes.KindText, "text": res.Text})
}
