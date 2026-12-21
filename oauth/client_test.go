package main

import (
	"context"
	"golang.org/x/oauth2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestConfidentialGrant(t *testing.T) {
	calls := 0
	var saved *oauth2.Token
	var challenge string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, pwd, ok := r.BasicAuth()
		if !ok || id != "client" || pwd != "testonly" {
			t.Error("confidential client authentication missing")
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		switch r.FormValue("grant_type") {
		case "authorization_code":
			if oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != challenge {
				t.Error("PKCE mismatch")
			}
			w.Write([]byte(`{"token_type":"Bearer","access_token":"one","expires_in":3600,"refresh_token":"old"}`))
		case "refresh_token":
			if r.FormValue("refresh_token") != "old" {
				t.Error("wrong refresh token")
			}
			w.Write([]byte(`{"token_type":"Bearer","access_token":"two","expires_in":3600,"refresh_token":"new"}`))
		default:
			t.Error("unexpected token request")
		}
	}))
	defer server.Close()
	c := &client{cfg: oauth2.Config{ClientID: "client", ClientSecret: "testonly", RedirectURL: "https://readarr.test" + prefix + "callback", Endpoint: oauth2.Endpoint{AuthURL: "https://hardcover.app/oauth2/authorize", TokenURL: server.URL, AuthStyle: oauth2.AuthStyleInHeader}}, pending: map[string]session{}, save: func(_ context.Context, t *oauth2.Token) error { saved = t; return nil }}
	request := func(path string, b *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if b != nil {
			r.AddCookie(b)
		}
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		return w
	}
	w := request(prefix+"start", nil)
	dest, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	challenge = dest.Query().Get("code_challenge")
	if challenge == "" || dest.Query().Get("code_challenge_method") != "S256" {
		t.Fatal("missing S256")
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatal("cookie policy")
	}
	path := prefix + "callback?code=x&state=" + dest.Query().Get("state")
	if request(path, nil).Code != 400 || calls != 0 {
		t.Fatal("unbound state")
	}
	if request(path, cookie).Code != 303 || calls != 1 || saved.RefreshToken != "old" {
		t.Fatal("exchange")
	}
	if request(path, cookie).Code != 400 {
		t.Fatal("replay")
	}
	saved.Expiry = time.Now().Add(-time.Minute)
	if _, e := c.current(context.Background()); e != nil || calls != 2 || saved.RefreshToken != "new" {
		t.Fatal("refresh")
	}
	for _, host := range []string{"example.org", "api.hardcover.app.example.org"} {
		if _, e := c.RoundTrip(httptest.NewRequest("POST", "https://"+host+"/v1/graphql", strings.NewReader(""))); e == nil {
			t.Fatal("cross-origin token")
		}
	}
}
