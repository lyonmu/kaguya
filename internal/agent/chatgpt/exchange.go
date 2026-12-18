package chatgpt

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// The token endpoint can supply epoch seconds or an ISO date. Persist seconds
// in both cases so previously encrypted token records remain compatible.
type refreshTime int64

var errRefreshTime = errors.New("earliest_refresh_at 格式无效")

func (v *refreshTime) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*v = 0
		return nil
	}
	var seconds json.Number
	if json.Unmarshal(data, &seconds) == nil {
		n, err := seconds.Float64()
		if err != nil || n < 0 || n >= math.MaxInt64 {
			return errRefreshTime
		}
		*v = refreshTime(math.Ceil(n))
		return nil
	}
	var value string
	if json.Unmarshal(data, &value) != nil {
		return errRefreshTime
	}
	instant, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return errRefreshTime
	}
	// Do not rotate before the server's lower bound.
	*v = refreshTime(instant.Unix())
	if instant.Nanosecond() > 0 {
		*v++
	}
	return nil
}

// OAuth errors may be strings or structured API errors. Never use the message
// as a machine-readable code or expose it to callers.
type oauthCode string

func (c *oauthCode) UnmarshalJSON(data []byte) error {
	var code string
	if json.Unmarshal(data, &code) != nil {
		var obj struct{ Code string }
		if err := json.Unmarshal(data, &obj); err != nil {
			return err
		}
		code = obj.Code
	}
	*c = oauthCode(code)
	return nil
}

type tokenReply struct {
	Tokens
	ID      string    `json:"id_token"`
	Scope   string    `json:"scope"`
	Expires int64     `json:"expires_in"`
	Error   oauthCode `json:"error"`
}

func (t tokenReply) apply(a *Account) {
	a.Tokens = t.Tokens
	a.Expires = time.Time{}
	if t.Access != "" {
		a.Expires = time.Now().Add(time.Duration(t.Expires) * time.Second)
	}
	if t.Scope != "" {
		a.Scope = t.Scope
	}
	a.Status = Ready
	if !hasPlan(a.Scope) {
		a.Status = Disabled
	}
}

var errRefreshRetry = errors.New("retryable refresh failure")

// RefreshForbidden keeps the grant intact and carries only local diagnostics
// through the same API error code as other refresh failures.
type RefreshForbidden struct{ reason string }

func (e *RefreshForbidden) Error() string { return "ChatGPT 登录续期失败 · " + e.reason }
func (e *RefreshForbidden) Unwrap() error { return ErrRefresh }

func tokenForbidden(header http.Header, code oauthCode) (string, string) {
	switch code {
	case "unsupported_country_region_territory":
		return string(code), "授权服务不支持当前国家或地区（HTTP 403）"
	case "access_denied", "unauthorized_client", "invalid_client", "invalid_scope", "invalid_target", "invalid_request", "invalid_grant":
		return string(code), loginTokenError(http.StatusForbidden, nil, tokenReply{Error: code}).Error()
	case "subscription_sharing_user_not_eligible", "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context":
		return string(code), "账户或工作区未允许使用 ChatGPT 套餐（HTTP 403），请检查授权设置"
	}
	if header.Get("Cf-Mitigated") == "challenge" {
		return "challenge", "授权服务要求额外的网络验证（HTTP 403），请检查网络或代理设置"
	}
	if strings.HasPrefix(strings.ToLower(header.Get("Content-Type")), "text/html") {
		return "html_forbidden", "收到网页拦截响应（HTTP 403），请检查网络或代理设置"
	}
	return "forbidden", "授权服务拒绝请求（HTTP 403），请检查网络和账户权限"
}

func (m *Manager) exchange(ctx context.Context, params url.Values) (tokenReply, error) {
	var t tokenReply
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(params.Encode()))
	if err != nil {
		return t, ErrService
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var sent atomic.Bool
	rotating := params.Get("grant_type") == "refresh_token"
	if rotating {
		req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { sent.Store(true) }}))
	}
	resp, err := m.http.Do(req)
	if err != nil {
		if !rotating {
			return t, exchangeNetworkError(err)
		}
		logFailure("refresh", 0, exchangeNetworkError(err).Error())
		if sent.Load() {
			return t, ErrLogin
		}
		return t, errRefreshRetry
	}
	defer resp.Body.Close()
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t)
	if rotating && decodeErr == nil {
		switch t.Error {
		case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused":
			logFailure("refresh", resp.StatusCode, string(t.Error))
			return t, ErrLogin
		}
	}
	if resp.StatusCode == http.StatusForbidden {
		category, reason := tokenForbidden(resp.Header, t.Error)
		if rotating {
			logFailure("refresh", resp.StatusCode, category)
			return t, &RefreshForbidden{reason}
		}
		logFailure("login", resp.StatusCode, category)
		return t, errors.New(reason)
	}
	if !rotating {
		return t, loginTokenError(resp.StatusCode, decodeErr, t)
	}
	// A failed decode after rotation may mean the server consumed the old
	// refresh token. Never replay it or overwrite a valid grant on HTTP 5xx.
	if resp.StatusCode == http.StatusOK {
		if decodeErr == nil && t.Error == "" && t.Access != "" && t.Refresh != "" && t.Expires > 0 {
			return t, nil
		}
		logFailure("refresh", resp.StatusCode, "invalid_token_response")
		return t, ErrLogin
	}
	if decodeErr == nil && t.Error == "temporarily_unavailable" {
		logFailure("refresh", resp.StatusCode, "temporarily_unavailable")
		if resp.Header.Get("Retry-After") == "" && resp.StatusCode != http.StatusTooManyRequests {
			return t, errRefreshRetry
		}
		return t, ErrRefresh
	}
	logFailure("refresh", resp.StatusCode, "refresh_rejected")
	return t, ErrRefresh
}

// Only local, allow-listed diagnostics reach the browser and polling API.
// The upstream response and transport errors can contain credentials.
func loginTokenError(status int, decodeErr error, t tokenReply) error {
	if status != http.StatusOK || t.Error != "" {
		switch t.Error {
		case "invalid_grant":
			return fmt.Errorf("HTTP %d，授权码已失效（invalid_grant），请重新发起登录", status)
		case "invalid_request", "invalid_client", "invalid_scope", "invalid_target", "access_denied", "unauthorized_client", "unsupported_grant_type", "server_error", "temporarily_unavailable":
			return fmt.Errorf("HTTP %d，%s", status, t.Error)
		}
		return fmt.Errorf("授权服务拒绝请求（HTTP %d）", status)
	}
	if decodeErr != nil {
		if errors.Is(decodeErr, errRefreshTime) {
			return errRefreshTime
		}
		return errors.New("授权服务返回的 JSON 格式无效")
	}
	scopes := strings.Fields(t.Scope)
	if t.Access == "" {
		// An identity-only grant can contain just an ID token and identity
		// scopes. The caller still verifies the ID token before saving anything.
		if hasPlan(t.Scope) || slices.Contains(scopes, "offline_access") || !slices.Contains(scopes, "openid") {
			return errors.New("缺少 access_token")
		}
	} else {
		if t.Expires <= 0 {
			return errors.New("expires_in 无效")
		}
		if t.Refresh == "" && (hasPlan(t.Scope) || slices.Contains(scopes, "offline_access")) {
			return errors.New("缺少 refresh_token")
		}
	}
	if t.ID == "" {
		return errors.New("缺少 id_token")
	}
	if len(scopes) == 0 {
		return errors.New("缺少授权范围 scope")
	}
	return nil
}

func exchangeNetworkError(err error) error {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return errors.New("连接授权服务超时，请检查网络或代理")
	case errors.As(err, &dns):
		return errors.New("无法解析授权服务地址，请检查 DNS")
	case errors.As(err, &cert):
		return errors.New("授权服务 TLS 证书验证失败")
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("授权服务连接提前关闭（EOF），请检查网络或代理")
	default:
		return errors.New("无法连接授权服务，请检查网络或代理")
	}
}
