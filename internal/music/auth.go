package music

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ardwiinoo/tunas/internal/secret"
)

// Only the five scopes of Fase 22. The dashboard offers more; the code never asks for them.
var scopes = []string{"streaming", "user-read-email", "user-read-private", "user-read-playback-state", "user-modify-playback-state"}

const (
	authURL  = "https://accounts.spotify.com/authorize"
	tokenURL = "https://accounts.spotify.com/api/token"
)

// pkcePair makes a code verifier (43..128 chars) and its S256 challenge.
func pkcePair() (verifier, challenge string, err error) {
	b := make([]byte, 64)
	if _, err = rand.Read(b); err != nil {
		return
	}
	verifier = base64.RawURLEncoding.EncodeToString(b) // 86 chars
	return verifier, challengeOf(verifier), nil
}

func challengeOf(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// tokens are what is kept (encrypted with DPAPI) between runs. They are never logged.
type tokens struct {
	Access     string    `json:"access"`
	Refresh    string    `json:"refresh"`
	Expires    time.Time `json:"expires"`
	Authorized time.Time `json:"authorized"` // when the owner approved: the 180 days count from here
}

// ErrReauth means the refresh token is no good any more: the owner must log in again.
var ErrReauth = errors.New("spotify: login again")

// auth keeps the tokens fresh. The clock and the HTTP client are replaceable for tests.
type auth struct {
	clientID    string
	redirectURI string
	store       secret.Store
	client      *http.Client
	now         func() time.Time
	endpoint    string // token endpoint

	refreshMu sync.Mutex // one refresh at a time: a second caller uses the token the first one got
	mu        sync.Mutex
	tok       tokens
	verifier  string
	state     string
	refreshes int // calls of the token endpoint (counted apart from the Web API)
}

func newAuth(clientID, redirectURI string, st secret.Store) *auth {
	return &auth{clientID: clientID, redirectURI: redirectURI, store: st, client: &http.Client{Timeout: 20 * time.Second}, now: time.Now, endpoint: tokenURL}
}

// load reads the stored tokens (false: none, or unreadable).
func (a *auth) load() bool {
	b, err := a.store.Load()
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return json.Unmarshal(b, &a.tok) == nil && a.tok.Refresh != ""
}

func (a *auth) save() error {
	a.mu.Lock()
	t := a.tok
	a.mu.Unlock()
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return a.store.Save(b)
}

// loginURL starts a login: a new verifier and state, and the address to open in the browser.
func (a *auth) loginURL() (string, error) {
	v, c, err := pkcePair()
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	a.verifier, a.state = v, randomString(16)
	st := a.state
	a.mu.Unlock()
	q := url.Values{
		"client_id": {a.clientID}, "response_type": {"code"}, "redirect_uri": {a.redirectURI},
		"state": {st}, "scope": {strings.Join(scopes, " ")}, "code_challenge_method": {"S256"}, "code_challenge": {c},
	}
	return authURL + "?" + q.Encode(), nil
}

// pending says that a login is waiting and this is its state.
func (a *auth) pending(state string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state != "" && state == a.state
}

// finish handles the callback: it checks the state and trades the code for tokens.
func (a *auth) finish(ctx context.Context, code, state string) error {
	a.mu.Lock()
	v, want := a.verifier, a.state
	a.verifier, a.state = "", "" // one use
	a.mu.Unlock()
	if want == "" || state != want {
		return errors.New("state does not match")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {a.redirectURI}, "client_id": {a.clientID}, "code_verifier": {v}}
	t, err := a.post(ctx, form)
	if err != nil {
		return err
	}
	t.Authorized = a.now()
	a.mu.Lock()
	a.tok = t
	a.mu.Unlock()
	return a.save()
}

type tokenResp struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
	Err     string `json:"error"`
}

// post calls the token endpoint. Errors carry the status and the error code, never a token.
func (a *auth) post(ctx context.Context, form url.Values) (tokens, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	a.mu.Lock()
	a.refreshes++
	a.mu.Unlock()
	resp, err := a.client.Do(req)
	if err != nil {
		return tokens{}, fmt.Errorf("token endpoint: %w", errors.Unwrap(err))
	}
	defer resp.Body.Close()
	var r tokenResp
	_ = json.NewDecoder(resp.Body).Decode(&r)
	if resp.StatusCode != http.StatusOK {
		if r.Err == "invalid_grant" || r.Err == "invalid_client" {
			return tokens{}, fmt.Errorf("%w (%s)", ErrReauth, r.Err)
		}
		return tokens{}, fmt.Errorf("token endpoint: status %d %s", resp.StatusCode, r.Err)
	}
	return tokens{Access: r.Access, Refresh: r.Refresh, Expires: a.now().Add(time.Duration(r.Expires) * time.Second)}, nil
}

// Token gives an access token, refreshing it when it has less than a minute left.
// A rotated refresh token is stored; an invalid one clears the store (ErrReauth).
func (a *auth) Token(ctx context.Context) (string, error) {
	a.mu.Lock()
	t := a.tok
	a.mu.Unlock()
	if t.Access != "" && a.now().Add(time.Minute).Before(t.Expires) {
		return t.Access, nil
	}
	if t.Refresh == "" {
		return "", ErrReauth
	}
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	a.mu.Lock() // another caller may have refreshed while this one waited: use that token, do not spend the refresh token twice
	t = a.tok
	a.mu.Unlock()
	if t.Access != "" && a.now().Add(time.Minute).Before(t.Expires) {
		return t.Access, nil
	}
	if t.Refresh == "" {
		return "", ErrReauth
	}
	n, err := a.post(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}, "client_id": {a.clientID}})
	if err != nil {
		if errors.Is(err, ErrReauth) {
			a.mu.Lock()
			a.tok = tokens{}
			a.mu.Unlock()
			_ = a.store.Save([]byte("{}"))
		}
		return "", err
	}
	if n.Refresh == "" { // not always sent: the old one stays
		n.Refresh = t.Refresh
	}
	n.Authorized = t.Authorized
	a.mu.Lock()
	a.tok = n
	a.mu.Unlock()
	return n.Access, a.save()
}

// Status says what is known of the tokens without showing them.
func (a *auth) Status() (loggedIn bool, expiresIn time.Duration, authorizedAgo time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tok.Refresh == "" {
		return false, 0, 0
	}
	return true, a.tok.Expires.Sub(a.now()), a.now().Sub(a.tok.Authorized)
}

func isReauth(err error) bool { return errors.Is(err, ErrReauth) }

// NewAuth makes the login helper for a Client ID. The tokens are kept in store (DPAPI).
func NewAuth(clientID string, st secret.Store) *auth {
	return newAuth(clientID, "http://"+Addr+"/callback", st)
}

// apiStats is in service.go.
