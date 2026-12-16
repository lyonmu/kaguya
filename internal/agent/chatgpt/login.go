package chatgpt

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

type Login struct {
	ID      string    `json:"login_id"`
	URL     string    `json:"authorize_url"`
	Expires time.Time `json:"expires_at"`
}
type Result struct {
	Status        string `json:"status"`
	ProviderID    string `json:"provider_id,omitempty"`
	AccountStatus string `json:"account_status,omitempty"`
	Reason        string `json:"reason,omitempty"`
}
type attempt struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	result Result
}

func hostID(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		id := uuid.New().URN()
		file, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return "", e
		}
		_, e = file.WriteString(id)
		if err = file.Close(); e != nil {
			return "", e
		}
		if err != nil {
			return "", err
		}
		return id, nil
	}
	if err != nil {
		return "", err
	}
	id, e := uuid.Parse(string(data))
	if e != nil || id.Version() != 4 || string(data) != id.URN() {
		return "", errors.New("invalid ChatGPT installation ID")
	}
	return id.URN(), nil
}

func (m *Manager) Start(ctx context.Context, name, id string) (Login, error) {
	var a Account
	var err error
	if id != "" {
		a, err = m.store.Load(ctx, id)
		if err != nil {
			return Login{}, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.root.Err() != nil {
		return Login{}, context.Canceled
	}
	for _, old := range m.attempts {
		if old.ctx.Err() == nil {
			return Login{}, ErrBusy
		}
	}
	host, err := hostID(m.hostPath)
	if err != nil {
		return Login{}, ErrService
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return Login{}, ErrService
	}
	redirect := "http://" + listener.Addr().String() + "/auth/callback"
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	params := url.Values{
		"client_id": {a.ClientID}, "ext_agent_host_id": {host}, "response_type": {"code"},
		"redirect_uri": {redirect}, "resource": {BaseURL}, "scope": {"openid profile email offline_access resource.invoke " + direct},
		"state": {state}, "nonce": {nonce}, "code_challenge_method": {"S256"}, "code_challenge": {oauth2.S256ChallengeFromVerifier(verifier)},
	}
	if id == "" {
		params.Set("client_id", "dynamic_agent_client")
		params.Set("agent_name_hint", "Kaguya")
	} else if a.Status == Disabled {
		params.Set("prompt", "consent")
	}
	login := Login{rand.Text(), issuer + "/api/accounts/authorize?" + params.Encode(), time.Now().Add(5 * time.Minute)}
	root, cancel := context.WithDeadline(m.root, login.Expires)
	flow := &attempt{ctx: root, cancel: cancel, result: Result{Status: "pending"}}
	m.attempts[login.ID] = flow
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		q, e := url.ParseQuery(r.URL.RawQuery)
		if e != nil || r.Method != "GET" || r.Host != listener.Addr().String() || r.URL.Path != "/auth/callback" || len(q["state"]) != 1 || q.Get("state") != state || len(q["code"]) > 1 || len(q["client_id"]) > 1 || len(q["error"]) > 1 {
			w.WriteHeader(400)
			return
		}
		flow.mu.Lock()
		if flow.result.Status != "pending" || root.Err() != nil {
			flow.mu.Unlock()
			w.WriteHeader(409)
			return
		}
		flow.result.Status = "exchanging"
		flow.mu.Unlock()
		defer cancel()
		if q.Get("error") != "" {
			flow.finish(Result{Status: "denied", Reason: "未完成 ChatGPT 授权"})
		} else {
			m.complete(flow, a, name, q, redirect, nonce, verifier)
		}
		flow.mu.Lock()
		result := flow.result
		flow.mu.Unlock()
		// Clear the single-use authorization code from the visible URL and
		// this history entry without making a second request to the listener.
		pageNonce := rand.Text()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+pageNonce+"'; base-uri 'none'; frame-ancestors 'none'")
		fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>Kaguya · ChatGPT 登录</title>
<script nonce="%s">history.replaceState(null, "", location.pathname)</script>
<main><h1>Kaguya · ChatGPT 登录</h1><p>%s</p></main></html>`, pageNonce, html.EscapeString(callbackMessage(result)))
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 32 << 10, ReadTimeout: 10 * time.Second}
	m.wg.Add(2)
	go func() {
		defer m.wg.Done()
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			flow.finish(Result{Status: "failed", Reason: "登录监听意外关闭"})
			cancel()
		}
	}()
	go func() {
		defer m.wg.Done()
		<-root.Done()
		flow.mu.Lock()
		if flow.result.Status == "pending" || flow.result.Status == "exchanging" {
			flow.result = Result{Status: "expired"}
		}
		flow.mu.Unlock()
		_ = srv.Shutdown(context.Background())
		time.AfterFunc(time.Minute, func() { m.mu.Lock(); delete(m.attempts, login.ID); m.mu.Unlock() })
	}()
	return login, nil
}

func (f *attempt) finish(result Result) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctx.Err() == nil {
		f.result = result
	}
}

func (m *Manager) Status(id string, cancel bool) (Result, error) {
	m.mu.Lock()
	f := m.attempts[id]
	m.mu.Unlock()
	if f == nil {
		return Result{}, ErrMissing
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if cancel && (f.result.Status == "pending" || f.result.Status == "exchanging") {
		f.result = Result{Status: "canceled"}
		f.cancel()
	}
	return f.result, nil
}

func (m *Manager) complete(f *attempt, a Account, name string, q url.Values, redirect, nonce, verifier string) {
	fail := func(reason string) { f.finish(Result{Status: "failed", Reason: reason}) }
	client := q.Get("client_id")
	if a.ID == "" {
		a.ClientID = client
	}
	if a.ClientID == "" || a.ClientID == "dynamic_agent_client" || client != "" && client != a.ClientID || q.Get("code") == "" {
		fail("ChatGPT 注册信息无效")
		return
	}
	ctx, cancel := context.WithTimeout(f.ctx, 40*time.Second)
	defer cancel()
	t, err := m.exchange(ctx, url.Values{"code": {q.Get("code")}, "grant_type": {"authorization_code"}, "client_id": {a.ClientID}, "redirect_uri": {redirect}, "resource": {BaseURL}, "code_verifier": {verifier}})
	if err != nil {
		fail("ChatGPT 换取令牌失败 · " + err.Error())
		return
	}
	token, err := oidc.NewVerifier(issuer, m.keys, &oidc.Config{ClientID: a.ClientID}).Verify(ctx, t.ID)
	var claims struct {
		Email string `json:"email"`
	}
	if err != nil || token.Nonce != nonce || token.Subject == "" || a.ID != "" && a.Subject != token.Subject || token.Claims(&claims) != nil {
		fail("ChatGPT 身份校验失败，请检查账户")
		return
	}
	a.Subject, a.Email, a.Scope = token.Subject, strings.TrimSpace(claims.Email), ""
	t.apply(&a)
	var s *Session
	if a.ID != "" {
		s = m.Session(a.ID)
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	f.mu.Lock()
	if ctx.Err() == nil {
		id, e := m.store.Save(ctx, name, a)
		if e == nil {
			if s != nil {
				s.reset()
			}
			f.result = Result{Status: "succeeded", ProviderID: id, AccountStatus: a.Status}
			f.mu.Unlock()
			return
		}
		f.result = Result{Status: "failed", Reason: "保存失败，请检查提供商名称或重试"}
	}
	f.mu.Unlock()
	m.revoke(m.root, a)
}

func callbackMessage(result Result) string {
	switch result.Status {
	case "succeeded":
		if result.AccountStatus == Disabled {
			return "已登录，尚未授权使用 ChatGPT 套餐。请返回 Kaguya 重新授权。"
		}
		return "ChatGPT 登录成功。请返回 Kaguya 选择模型，可以关闭此页面。"
	case "denied", "failed":
		return result.Reason + "。请返回 Kaguya，勿分享浏览器地址栏。"
	default:
		return "本次登录已结束，请返回 Kaguya 重新发起登录。"
	}
}
