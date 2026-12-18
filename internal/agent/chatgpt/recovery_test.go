package chatgpt

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"
)

func TestRefreshRecovery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		valid  bool
		want   error
		calls  int
	}{
		{"not sent", 0, "", false, nil, 2},
		{"sent without response", -1, "", false, ErrLogin, 1},
		{"unavailable", 503, `{"error":"temporarily_unavailable"}`, false, nil, 2},
		{"expired token", 400, `{"error":{"code":"invalid_grant","message":"secret"}}`, false, ErrLogin, 1},
		{"forbidden", 403, `{"error":"secret"}`, false, ErrRefresh, 1},
		{"forbidden temporary", 403, `{"error":"temporarily_unavailable"}`, false, ErrRefresh, 1},
		{"forbidden early", 403, "secret", true, nil, 1},
		{"forbidden invalid grant", 403, `{"error":"invalid_grant"}`, false, ErrLogin, 1},
		{"server failed", 502, "gateway error", false, ErrRefresh, 1},
		{"early refresh", 502, "gateway error", true, nil, 1},
		{"invalid client", 400, `{"error":"invalid_client"}`, false, ErrRefresh, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := Account{ID: "1", Status: Ready, Scope: direct, Tokens: Tokens{Access: "old", Refresh: "old-refresh"}}
			if tc.valid {
				a.Expires = time.Now().Add(time.Minute)
			}
			store := &memoryStore{a: a}
			m := New(t.Context(), store, "")
			defer m.Close()
			calls := 0
			m.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					return reply(`{"access_token":"new","refresh_token":"new-refresh","expires_in":3600}`)
				}
				if tc.status < 1 {
					if tc.status < 0 {
						httptrace.ContextClientTrace(req.Context()).WroteRequest(httptrace.WroteRequestInfo{})
					}
					return nil, io.EOF
				}
				resp, _ := reply(tc.body)
				resp.StatusCode = tc.status
				return resp, nil
			})
			token, _, err := m.Session("1").access(context.Background())
			if !errors.Is(err, tc.want) || calls != tc.calls {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			current, _ := store.Load(t.Context(), "1")
			switch {
			case tc.want == ErrLogin:
				if current.Status != Expired || current.Tokens.Refresh != "" {
					t.Fatal("invalid session retained")
				}
			case tc.valid:
				if token != "old" {
					t.Fatal("valid access token unavailable")
				}
			case tc.want != nil:
				if current.Tokens.Refresh != "old-refresh" || token != "" || strings.Contains(err.Error(), "secret") {
					t.Fatal("temporary failure changed credentials or leaked diagnostics")
				}
			default:
				if token != "new" || current.Tokens.Refresh != "new-refresh" {
					t.Fatal("replacement missing")
				}
			}
		})
	}
}

func TestOnlyRetryTransientCatalogRequests(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		status       int
		retryAfter   string
		want         int
	}{
		{"GET", "/models", 503, "", 2},
		{"GET", "/models", 503, "10", 1},
		{"GET", "/models", 403, "", 1},
		{"GET", "/models", 429, "", 1},
		{"POST", "/responses", 503, "", 1},
	} {
		store := &memoryStore{a: Account{ID: "1", Status: Ready, Scope: direct, Tokens: Tokens{Access: "active"}, Expires: time.Now().Add(time.Hour)}}
		m := New(t.Context(), store, "")
		calls := 0
		m.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
			calls++
			resp, _ := reply(`{"models":[]}`)
			if calls == 1 {
				resp.StatusCode = tc.status
				resp.Header.Set("Retry-After", tc.retryAfter)
			}
			return resp, nil
		})
		r, _ := http.NewRequestWithContext(t.Context(), tc.method, BaseURL+tc.path, nil)
		resp, err := m.Session("1").Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		m.Close()
		if calls != tc.want || tc.want == 2 && resp.StatusCode != 200 {
			t.Fatalf("%+v: %d calls, status %d", tc, calls, resp.StatusCode)
		}
	}
}
