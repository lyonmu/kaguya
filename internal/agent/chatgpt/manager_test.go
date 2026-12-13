package chatgpt

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

type memoryStore struct {
	mu sync.Mutex
	a  Account
}

func (s *memoryStore) Load(context.Context, string) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.a, nil
}
func (s *memoryStore) Save(_ context.Context, _ string, a Account) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.Revision != s.a.Revision {
		return "", ErrLogin
	}
	a.ID = "1"
	a.Revision++
	s.a = a
	return a.ID, nil
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(body string) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestBrowserLogin(t *testing.T) {
	ctx := t.Context()
	store := new(memoryStore)
	m := New(ctx, store, filepath.Join(t.TempDir(), "host"))
	defer m.Close()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	m.keys = &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"bad-nonce", "ok", "cancel"} {
		l, e := m.Start(ctx, "ChatGPT", "")
		if e != nil {
			t.Fatal(e)
		}
		u, _ := url.Parse(l.URL)
		q := u.Query()
		if q.Get("client_id") != "dynamic_agent_client" || q.Get("code_challenge_method") != "S256" || !hasPlan(q.Get("scope")) {
			t.Fatal("missing oauth arguments")
		}
		if _, e = m.Start(ctx, "second", ""); e != ErrBusy {
			t.Fatal(e)
		}
		if mode == "cancel" {
			st, e := m.Status(l.ID, true)
			if e != nil || st.Status != "canceled" {
				t.Fatal(st, e)
			}
			break
		}
		nonce := q.Get("nonce")
		if mode == "bad-nonce" {
			nonce = "invalid"
		}
		signed, e := jwt.Signed(signer).Claims(map[string]any{"iss": issuer, "aud": "issued", "sub": "verified", "exp": time.Now().Add(time.Hour).Unix(), "nonce": nonce, "email": "user@example.org"}).Serialize()
		if e != nil {
			t.Fatal(e)
		}
		m.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != tokenURL || r.FormValue("client_id") != "issued" || r.FormValue("code_verifier") == "" || r.FormValue("redirect_uri") != q.Get("redirect_uri") {
				t.Error("invalid exchange")
			}
			b, _ := json.Marshal(tokenReply{ID: signed, Scope: direct, Tokens: Tokens{Access: "access", Refresh: "refresh"}, Expires: 3600})
			return reply(string(b))
		})
		for _, state := range []string{"invalid", q.Get("state")} {
			resp, e := http.Get(q.Get("redirect_uri") + "?client_id=issued&code=test&state=" + state)
			if e != nil {
				t.Fatal(e)
			}
			resp.Body.Close()
			if (resp.StatusCode == 200) != (state != "invalid") {
				t.Fatal(resp.StatusCode)
			}
		}
		st, e := m.Status(l.ID, false)
		if e != nil || (st.Status == "succeeded") != (mode == "ok") {
			t.Fatal(mode, st, e)
		}
	}
	if a, _ := store.Load(ctx, "1"); a.Revision != 1 || a.Subject != "verified" || a.Status != Ready {
		t.Fatal("unexpected saved registration")
	}
}

func TestConcurrentRefreshAndLogout(t *testing.T) {
	store := &memoryStore{a: Account{ID: "1", Status: Ready, Scope: direct, Tokens: Tokens{Refresh: "old"}}}
	m := New(t.Context(), store, "")
	defer m.Close()
	var refresh atomic.Int32
	m.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case tokenURL:
			refresh.Add(1)
			return reply(`{"access_token":"new","refresh_token":"rotated","expires_in":3600}`)
		case BaseURL + "/models":
			if r.Header.Get("Authorization") != "Bearer new" {
				t.Error("wrong token")
			}
			return reply(`{"models":[{"visibility":"list","slug":"test"},{"visibility":"hide","slug":"private"}]}`)
		case issuer + "/api/accounts/oauth/revoke":
			if r.FormValue("token") != "rotated" {
				t.Error("wrong revocation")
			}
			return reply("")
		default:
			return nil, fmt.Errorf("unexpected target")
		}
	})
	s := m.Session("1")
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			models, e := s.Models(t.Context(), true)
			if e != nil || len(models) != 1 {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if refresh.Load() != 1 {
		t.Fatal(refresh.Load())
	}
	if ok, e := s.Logout(t.Context()); !ok || e != nil {
		t.Fatal(ok, e)
	}
	if _, e := s.Models(t.Context(), false); e != ErrLogin {
		t.Fatal(e)
	}
	r, _ := http.NewRequest("GET", "https://example.com/models", nil)
	if _, e := s.Do(r); e != ErrAccess {
		t.Fatal(e)
	}
}
