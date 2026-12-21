// Confidential OAuth client for the single-replica Hardcover metadata service.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
)

const (
	hardcoverBatchLimit = 10
	issuer              = "https://api.hardcover.app"
	prefix              = "/hardcover/oauth/"
	cookieName          = "__Host-bookshelf-oauth"
)

var disconnected = errors.New("Hardcover authorization required")

type session struct {
	verifier, browser string
	expires           time.Time
}
type client struct {
	budget  *fieldBudget
	mu      sync.Mutex
	cfg     oauth2.Config
	pending map[string]session
	tok     *oauth2.Token
	save    func(context.Context, *oauth2.Token) error
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
func oauthContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: 20 * time.Second, CheckRedirect: noRedirect})
}

func newClient(ctx context.Context, dsn string) (*client, error) {
	redirect := os.Getenv("HARDCOVER_REDIRECT_URI")
	u, e := url.Parse(redirect)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != prefix+"callback" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid Hardcover redirect URI")
	}
	c := &client{budget: newBudget(), pending: make(map[string]session)}
	c.cfg = oauth2.Config{RedirectURL: redirect, Scopes: []string{"read:catalog", "offline_access"},
		Endpoint: oauth2.Endpoint{AuthURL: "https://hardcover.app/oauth2/authorize", TokenURL: issuer + "/oauth2/token", AuthStyle: oauth2.AuthStyleInHeader}}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, errors.New("cannot configure OAuth storage")
	}
	if _, err = db.Exec(ctx, "CREATE TABLE IF NOT EXISTS homelab_hardcover_oauth (slot int PRIMARY KEY CHECK (slot=1), token jsonb NOT NULL)"); err != nil {
		return nil, errors.New("cannot initialize OAuth storage")
	}
	c.save = func(ctx context.Context, t *oauth2.Token) error {
		b, e := json.Marshal(t)
		if e != nil {
			return e
		}
		_, e = db.Exec(ctx, "INSERT INTO homelab_hardcover_oauth(slot,token) VALUES(1,$1) ON CONFLICT(slot) DO UPDATE SET token=excluded.token", b)
		return e
	}
	var b []byte
	err = db.QueryRow(ctx, "SELECT token FROM homelab_hardcover_oauth WHERE slot=1").Scan(&b)
	if err == nil {
		if json.Unmarshal(b, &c.tok) != nil {
			return nil, errors.New("OAuth record unreadable")
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, errors.New("cannot read OAuth storage")
	}
	return c, nil
}

func (c *client) config() (oauth2.Config, error) {
	// The optional Secret projection can arrive after the pod starts.
	cfg := c.cfg
	if cfg.ClientID != "" && cfg.ClientSecret != "" {
		return cfg, nil
	}
	id, e1 := os.ReadFile("/run/hardcover/client-id")
	secret, e2 := os.ReadFile("/run/hardcover/client-secret")
	cfg.ClientID = strings.TrimSpace(string(id))
	cfg.ClientSecret = strings.TrimSpace(string(secret))
	if e1 != nil || e2 != nil || cfg.ClientID == "" || cfg.ClientSecret == "" {
		return cfg, disconnected
	}
	return cfg, nil
}

func (c *client) persist(ctx context.Context, t *oauth2.Token) error {
	if t == nil || !t.Valid() || !strings.EqualFold(t.Type(), "Bearer") || t.RefreshToken == "" || t.Expiry.IsZero() {
		return disconnected
	}
	if c.save(ctx, t) != nil {
		return errors.New("cannot persist OAuth grant")
	}
	c.tok = t
	return nil
}

func (c *client) current(ctx context.Context) (*oauth2.Token, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tok == nil {
		return nil, disconnected
	}
	if c.tok.Valid() {
		return c.tok, nil
	}
	cfg, err := c.config()
	if err != nil {
		return nil, err
	}
	t, err := cfg.TokenSource(oauthContext(ctx), c.tok).Token()
	if err != nil {
		return nil, disconnected
	}
	if err = c.persist(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

func (c *client) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "api.hardcover.app" || r.URL.Path != "/v1/graphql" || r.Method != http.MethodPost || r.URL.User != nil || (r.Host != "" && r.Host != r.URL.Host) {
		return nil, errors.New("unexpected Hardcover destination")
	}
	t, err := c.current(r.Context())
	if err != nil {
		return nil, err
	}
	req := r.Clone(r.Context())
	t.SetAuthHeader(req)
	return c.budget.send(req, http.DefaultTransport)
}

func (c *client) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	if r.Method != "GET" {
		http.Error(w, "GET required", 405)
		return
	}
	cfg, err := c.config()
	if err != nil {
		http.Error(w, "Waiting for the confidential Hardcover client registration.", 503)
		return
	}
	switch r.URL.Path {
	case prefix + "start":
		browser, state, verifier := oauth2.GenerateVerifier(), oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
		c.mu.Lock()
		for k, s := range c.pending {
			if time.Now().After(s.expires) {
				delete(c.pending, k)
			}
		}
		if len(c.pending) >= 32 {
			c.mu.Unlock()
			http.Error(w, "Too many pending authorizations", 429)
			return
		}
		c.pending[state] = session{verifier, browser, time.Now().Add(10 * time.Minute)}
		c.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: browser, Path: "/", MaxAge: 600, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), 302)
	case prefix + "callback":
		q := r.URL.Query()
		b, e := r.Cookie(cookieName)
		c.mu.Lock()
		s, ok := c.pending[q.Get("state")]
		ok = ok && e == nil && subtle.ConstantTimeCompare([]byte(s.browser), []byte(b.Value)) == 1
		if ok {
			delete(c.pending, q.Get("state"))
		}
		c.mu.Unlock()
		if !ok || time.Now().After(s.expires) || q.Get("code") == "" || q.Get("error") != "" || (q.Has("iss") && q.Get("iss") != issuer) {
			http.Error(w, "Start a new Hardcover authorization.", 400)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		t, e := cfg.Exchange(oauthContext(r.Context()), q.Get("code"), oauth2.VerifierOption(s.verifier))
		if e != nil {
			http.Error(w, "Code exchange failed. Check client registration.", 502)
			return
		}
		c.mu.Lock()
		err = c.persist(r.Context(), t)
		c.mu.Unlock()
		if err != nil {
			http.Error(w, "Unable to save a renewable grant. Check offline access.", 502)
			return
		}
		http.Redirect(w, r, prefix+"status", 303)
	case prefix + "status":
		if _, err := c.current(r.Context()); err != nil {
			http.Error(w, "Sign in at "+prefix+"start", 401)
			return
		}
		fmt.Fprintln(w, "Hardcover is connected. You can close this tab.")
	default:
		http.NotFound(w, r)
	}
}
