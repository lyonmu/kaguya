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
