// Package webapi talks to the Spotify Web API with a proper developer-app
// OAuth token (Authorization Code + PKCE). The librespot session token is
// blocked by Spotify for api.spotify.com since late 2025, so this is the only
// supported route for search and library data.
package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

var Endpoint = oauth2.Endpoint{
	AuthURL:   "https://accounts.spotify.com/authorize",
	TokenURL:  "https://accounts.spotify.com/api/token",
	AuthStyle: oauth2.AuthStyleInParams,
}

// Scopes requested at login. A token granted before a scope was added here
// keeps working; MissingScopes reports what a fresh login would add.
var Scopes = []string{
	"user-read-private",
	"user-library-read",
	"user-library-modify",
	"playlist-read-private",
	"playlist-read-collaborative",
	"playlist-modify-private",
	"playlist-modify-public",
	"user-follow-read",
	"user-follow-modify",
	"user-read-recently-played",
	"user-read-playback-state",
	"user-top-read",
}

// Auth manages the token for one developer app.
type Auth struct {
	clientID  string
	port      int
	tokenPath string

	mu     sync.Mutex
	tok    *oauth2.Token
	scopes []string // granted with tok; nil when unknown (older token files)
}

// storedToken is the on-disk form of the token plus the scopes Spotify
// granted with it.
type storedToken struct {
	oauth2.Token
	Scopes []string `json:"scopes,omitempty"`
}

// NewAuth creates the token manager. tokenPath stores the refresh token.
func NewAuth(clientID string, port int, tokenPath string) *Auth {
	a := &Auth{clientID: clientID, port: port, tokenPath: tokenPath}
	a.tok, a.scopes, _ = loadToken(tokenPath)
	return a
}

// MissingScopes lists the scopes in Scopes that the stored token was not
// granted, i.e. what logging in again would add. Empty when nothing is
// missing or the granted scopes are unknown.
func (a *Auth) MissingScopes() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tok == nil || a.scopes == nil {
		return nil
	}
	granted := map[string]bool{}
	for _, s := range a.scopes {
		granted[s] = true
	}
	var missing []string
	for _, s := range Scopes {
		if !granted[s] {
			missing = append(missing, s)
		}
	}
	return missing
}

// setToken stores tok and the scopes Spotify reported with it (the previous
// scopes are kept when the response carries none).
func (a *Auth) setToken(tok *oauth2.Token) {
	if s, _ := tok.Extra("scope").(string); s != "" {
		a.scopes = strings.Fields(s)
	}
	a.tok = tok
	_ = saveToken(a.tokenPath, tok, a.scopes)
}

// RedirectURI is what must be registered in the Spotify developer dashboard.
func (a *Auth) RedirectURI() string {
	return fmt.Sprintf("http://127.0.0.1:%d/callback", a.port)
}

func (a *Auth) config() *oauth2.Config {
	return &oauth2.Config{
		ClientID:    a.clientID,
		Endpoint:    Endpoint,
		RedirectURL: a.RedirectURI(),
		Scopes:      Scopes,
	}
}

// HasToken reports whether a stored token exists (it may need refreshing).
func (a *Auth) HasToken() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tok != nil && a.tok.RefreshToken != ""
}

// Token returns a valid access token, refreshing and persisting as needed.
func (a *Auth) Token(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tok == nil || a.tok.RefreshToken == "" {
		return "", ErrNotAuthorized
	}
	if a.tok.Valid() {
		return a.tok.AccessToken, nil
	}
	src := a.config().TokenSource(ctx, a.tok)
	fresh, err := src.Token()
	if err != nil {
		return "", fmt.Errorf("refresh token: %w", err)
	}
	if fresh.RefreshToken == "" {
		fresh.RefreshToken = a.tok.RefreshToken
	}
	a.setToken(fresh)
	return fresh.AccessToken, nil
}

// ErrNotAuthorized means Login must be run first.
var ErrNotAuthorized = errors.New("web api: not authorized")

// Login runs the browser flow. openURL is called with the page to show the
// user; the call blocks until the callback arrives or ctx ends.
func (a *Auth) Login(ctx context.Context, openURL func(string)) error {
	lis, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", a.port))
	if err != nil {
		return fmt.Errorf("listen on callback port %d: %w", a.port, err)
	}
	defer lis.Close()

	cfg := a.config()
	verifier := oauth2.GenerateVerifier()
	state := oauth2.GenerateVerifier()[:16]
	authURL := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))

	type result struct {
		code string
		err  error
	}
	resCh := make(chan result, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			resCh <- result{err: errors.New("oauth state mismatch")}
			return
		}
		if e := q.Get("error"); e != "" {
			http.Error(w, "login failed: "+e, http.StatusBadRequest)
			resCh <- result{err: fmt.Errorf("authorization denied: %s", e)}
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body style='font-family:sans-serif;background:#121212;color:#fff'><h2>spotify-go connected</h2><p>You can close this tab.</p></body></html>"))
		resCh <- result{code: q.Get("code")}
	})}
	go func() { _ = srv.Serve(lis) }()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	openURL(authURL)

	var res result
	select {
	case res = <-resCh:
	case <-ctx.Done():
		return ctx.Err()
	}
	if res.err != nil {
		return res.err
	}

	tok, err := cfg.Exchange(ctx, res.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return fmt.Errorf("token exchange: %w", err)
	}
	a.mu.Lock()
	a.setToken(tok)
	a.mu.Unlock()
	return nil
}

// Logout forgets the stored token.
func (a *Auth) Logout() error {
	a.mu.Lock()
	a.tok, a.scopes = nil, nil
	a.mu.Unlock()
	err := os.Remove(a.tokenPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func loadToken(path string) (*oauth2.Token, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var t storedToken
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, nil, err
	}
	return &t.Token, t.Scopes, nil
}

func saveToken(path string, t *oauth2.Token, scopes []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(storedToken{Token: *t, Scopes: scopes})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
