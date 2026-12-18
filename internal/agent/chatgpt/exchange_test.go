package chatgpt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTokenExchangeCompatibility(t *testing.T) {
	m := New(t.Context(), new(memoryStore), "")
	defer m.Close()
	for _, tc := range []struct {
		name, raw string
		seconds   int64
	}{
		{"timestamp", "1893456000", 1893456000},
		{"seconds with fraction", "1893456000.25", 1893456001},
		{"quoted seconds", `"1893456000"`, 1893456000},
		{"date", `"2030-01-01T08:00:00+08:00"`, 1893456000},
		{"fractional date", `"2030-01-01T00:00:00.123Z"`, 1893456001},
		{"null", "null", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Accept") != "application/json" {
					t.Error("missing JSON accept header")
				}
				return reply(fmt.Sprintf(`{"access_token":"access","refresh_token":"refresh","expires_in":3600,"scope":"openid offline_access chatgpt.tokens.use.direct","id_token":"id","earliest_refresh_at":%s}`, tc.raw))
			})
			for _, grant := range []string{"authorization_code", "refresh_token"} {
				got, err := m.exchange(t.Context(), url.Values{"grant_type": {grant}})
				if err != nil || int64(got.Earliest) != tc.seconds {
					t.Errorf("%s: earliest=%d err=%v", grant, got.Earliest, err)
				}
			}
		})
	}
}

func TestIdentityOnlyAndConsent(t *testing.T) {
	store := new(memoryStore)
	m := New(t.Context(), store, t.TempDir()+"/host")
	defer m.Close()
	m.http.Transport = transport(func(*http.Request) (*http.Response, error) {
		return reply(`{"id_token":"id","scope":"openid email profile"}`)
	})
	got, err := m.exchange(t.Context(), url.Values{"grant_type": {"authorization_code"}})
	if err != nil {
		t.Fatal(err)
	}
	a := Account{ClientID: "issued", Subject: "verified"}
	got.apply(&a)
	if a.Status != Disabled || a.Tokens.Access != "" || !a.Expires.IsZero() {
		t.Fatal("identity-only login should not grant model access")
	}
	id, err := store.Save(t.Context(), "test", a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Session(id).Models(t.Context(), true); !errors.Is(err, ErrPlan) {
		t.Fatal(err)
	}
	login, err := m.Start(t.Context(), "", id)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(login.URL)
	if u.Query().Get("prompt") != "consent" || u.Query().Get("client_id") != "issued" {
		t.Fatal("missing reconsent")
	}
}

func TestExchangeFailuresAreSafe(t *testing.T) {
	m := New(t.Context(), new(memoryStore), "")
	defer m.Close()
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{400, `{"error":"invalid_grant","error_description":"private"}`, "invalid_grant"},
		{403, `{"error":{"code":"private","message":"private"}}`, "403"},
		{502, "private", "502"},
		{200, `{"id_token":"private","scope":"openid chatgpt.tokens.use.direct"}`, "access_token"},
		{200, `{"access_token":"private","expires_in":3600,"scope":"offline_access"}`, "refresh_token"},
		{200, `{"access_token":"private","expires_in":3600,"earliest_refresh_at":"private"}`, "earliest_refresh_at"},
		{200, `{"error":"private"`, "JSON"},
	} {
		m.http.Transport = transport(func(*http.Request) (*http.Response, error) {
			r, _ := reply(tc.body)
			r.StatusCode = tc.status
			return r, nil
		})
		_, err := m.exchange(t.Context(), url.Values{"grant_type": {"authorization_code"}})
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
			t.Errorf("wanted %q, got %v", tc.want, err)
		}
	}
	m.http.Transport = transport(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("private: %w", context.DeadlineExceeded)
	})
	_, err := m.exchange(t.Context(), url.Values{"grant_type": {"authorization_code"}})
	if err == nil || !strings.Contains(err.Error(), "超时") || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}

func TestRefreshDatePreventsPrematureRotation(t *testing.T) {
	m := New(t.Context(), new(memoryStore), "")
	defer m.Close()
	calls := 0
	m.http.Transport = transport(func(*http.Request) (*http.Response, error) {
		calls++
		return reply(fmt.Sprintf(`{"access_token":"new","refresh_token":"rotated","scope":"chatgpt.tokens.use.direct","expires_in":90,"earliest_refresh_at":%q}`, time.Now().Add(time.Minute).UTC().Format(time.RFC3339)))
	})
	_, err := m.store.Save(t.Context(), "test", Account{Status: Ready, Scope: direct, Tokens: Tokens{Refresh: "old"}})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		token, _, err := m.Session("1").access(t.Context())
		if err != nil || token != "new" {
			t.Fatal("rotation failed", err)
		}
	}
	if calls != 1 {
		t.Fatal("repeated rotation before earliest_refresh_at")
	}
}

func TestTokenForbidden(t *testing.T) {
	m := New(t.Context(), new(memoryStore), "")
	defer m.Close()
	for _, tc := range []struct {
		body, contentType, mitigation, want string
	}{
		{`{"error":{"code":"unsupported_country_region_territory","message":"private"}}`, "application/json", "", "国家或地区"},
		{`{"error":"subscription_sharing_user_not_eligible"}`, "application/json", "", "工作区"},
		{`{"error":"access_denied","error_description":"private"}`, "application/json", "", "access_denied"},
		{"private", "text/html", "challenge", "网络验证"},
		{"private", "text/html; charset=UTF-8", "", "网页拦截"},
		{`{"error":"private"}`, "application/json", "", "网络和账户权限"},
	} {
		m.http.Transport = transport(func(*http.Request) (*http.Response, error) {
			r, _ := reply(tc.body)
			r.StatusCode = http.StatusForbidden
			r.Header.Set("Content-Type", tc.contentType)
			r.Header.Set("Cf-Mitigated", tc.mitigation)
			return r, nil
		})
		for _, grant := range []string{"authorization_code", "refresh_token"} {
			_, err := m.exchange(t.Context(), url.Values{"grant_type": {grant}})
			if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Errorf("%s: want %q, got %v", grant, tc.want, err)
			}
			if errors.Is(err, ErrRefresh) != (grant == "refresh_token") {
				t.Errorf("%s: wrong error class: %v", grant, err)
			}
		}
	}
}
