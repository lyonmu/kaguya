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

func (s *memoryStore) SyncModels(context.Context, string, []Model) error { return nil }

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
	var installation string
	for _, mode := range []string{"exchange-rejected", "bad-nonce", "bad-issuer", "expired", "bad-audience", "bad-signature", "ok", "wrong-account", "reauth", "cancel"} {
		name, id, client := "ChatGPT", "", "dynamic_agent_client"
		if mode == "wrong-account" || mode == "reauth" || mode == "cancel" {
			name, id, client = "", "1", "issued"
		}
		l, e := m.Start(ctx, name, id)
		if e != nil {
			t.Fatal(e)
		}
		u, _ := url.Parse(l.URL)
		q := u.Query()
		if installation == "" {
			installation = q.Get("ext_agent_host_id")
		}
		if installation == "" || installation != q.Get("ext_agent_host_id") || (id != "" && q.Has("agent_name_hint")) {
			t.Fatal("incorrect host or reauthorization")
		}
		if q.Get("client_id") != client || q.Get("code_challenge_method") != "S256" || !hasPlan(q.Get("scope")) {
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
		claims := map[string]any{"iss": issuer, "aud": "issued", "sub": "verified", "exp": time.Now().Add(time.Hour).Unix(), "nonce": q.Get("nonce"), "email": "user@example.org"}
		switch mode {
		case "bad-nonce":
			claims["nonce"] = "invalid"
		case "bad-issuer":
			claims["iss"] = "https://example.com"
		case "bad-audience":
			claims["aud"] = "other"
		case "expired":
			claims["exp"] = time.Now().Add(-time.Hour).Unix()
		case "wrong-account":
			claims["sub"] = "other"
		}
		signed, e := jwt.Signed(signer).Claims(claims).Serialize()
		if mode == "bad-signature" {
			signed += "bad"
		}
		if e != nil {
			t.Fatal(e)
		}
		m.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != tokenURL || r.FormValue("client_id") != "issued" || r.FormValue("code_verifier") == "" || r.FormValue("redirect_uri") != q.Get("redirect_uri") {
				t.Error("invalid exchange")
			}
			if mode == "exchange-rejected" {
				resp, _ := reply(`{"error":"invalid_grant","error_description":"private-response"}`)
				resp.StatusCode = http.StatusBadRequest
				return resp, nil
			}
			b, _ := json.Marshal(map[string]any{
				"access_token": "access", "id_token": signed, "refresh_token": "refresh", "scope": direct,
				"expires_in": 3600, "earliest_refresh_at": "2030-01-01T00:00:00Z",
			})
			return reply(string(b))
		})
		for _, state := range []string{"invalid", q.Get("state")} {
			args := url.Values{"code": {"test"}, "state": {state}}
			if id == "" {
				args.Set("client_id", "issued")
			}
			resp, e := http.Get(q.Get("redirect_uri") + "?" + args.Encode())
			if e != nil {
				t.Fatal(e)
			}
			html, e := io.ReadAll(resp.Body)
			resp.Body.Close()
			if e != nil {
				t.Fatal(e)
			}
			if state != "invalid" {
				page := string(html)
				if resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(page, "history.replaceState") || strings.Contains(page, state) || strings.Contains(page, "private-response") || strings.Contains(page, signed) {
					t.Fatal("unsafe callback result")
				}
				if (mode == "ok" || mode == "reauth") != strings.Contains(page, "登录成功") {
					t.Fatal("wrong login result on callback page", mode)
				}
				if mode == "exchange-rejected" && !strings.Contains(page, "invalid_grant") {
					t.Fatal("missing safe error code")
				}
			}
			if (resp.StatusCode == 200) != (state != "invalid") {
				t.Fatal(resp.StatusCode)
			}
		}
		st, e := m.Status(l.ID, false)
		if mode == "exchange-rejected" && (!strings.Contains(st.Reason, "invalid_grant") || strings.Contains(st.Reason, "private-response")) {
			t.Fatal("unsafe login status")
		}
		if e != nil || (st.Status == "succeeded") != (mode == "ok" || mode == "reauth") {
			t.Fatal(mode, st, e)
		}
	}
	if a, _ := store.Load(ctx, "1"); a.Revision != 2 || a.Subject != "verified" || a.Status != Ready {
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

func TestLoginListenerRejectsBusinessRequests(t *testing.T) {
	m := New(t.Context(), new(memoryStore), filepath.Join(t.TempDir(), "host"))
	defer m.Close()
	login, err := m.Start(t.Context(), "ChatGPT", "")
	if err != nil {
		t.Fatal(err)
	}
	auth, err := url.Parse(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := url.Parse(auth.Query().Get("redirect_uri"))
	if err != nil || redirect.Hostname() != "127.0.0.1" || redirect.Port() == "" || redirect.Path != "/auth/callback" {
		t.Fatal("invalid OAuth callback")
	}
	redirect.Path = "/kaguya/api/v1/system/info"
	resp, err := http.Get(redirect.String())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatal("business request accepted on OAuth port")
	}
	if result, err := m.Status(login.ID, true); err != nil || result.Status != "canceled" {
		t.Fatal("invalid callback changed login state")
	}
}

func TestTerminalRefreshAndMissingGrant(t *testing.T) {
	store := &memoryStore{a: Account{ID: "1", Status: Ready, Scope: direct, Tokens: Tokens{Refresh: "old"}}}
	m := New(t.Context(), store, "")
	defer m.Close()
	var n atomic.Int32
	m.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
		n.Add(1)
		return reply(`{"error":"invalid_grant"}`)
	})
	s := m.Session("1")
	for range 2 {
		if _, err := s.Models(t.Context(), true); err != ErrLogin {
			t.Fatal(err)
		}
	}
	a, _ := store.Load(t.Context(), "1")
	if n.Load() != 1 || a.Status != Expired || a.Tokens.Refresh != "" {
		t.Fatal("terminal token was not invalidated")
	}
	tokenReply{Tokens: Tokens{Access: "identity"}, Scope: "openid email", Expires: 3600}.apply(&a)
	if _, err := store.Save(t.Context(), "", a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Models(t.Context(), true); err != ErrPlan || n.Load() != 1 {
		t.Fatal("attempted inference without a plan", err)
	}
}
