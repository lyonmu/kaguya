// Package chatgpt implements Sign in with ChatGPT for local installations.
package chatgpt

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	BaseURL   = "https://api.openai.com/v1"
	issuer    = "https://auth.openai.com"
	tokenURL  = issuer + "/api/accounts/oauth/token"
	direct    = "chatgpt.tokens.use.direct"
	Ready     = "ready"
	Disabled  = "plan_disabled"
	SignedOut = "signed_out"
	Expired   = "reauth_required"
)

var (
	ErrUnavailable = errors.New("请在桌面端或本机直连 Web 中使用 ChatGPT")
	ErrLogin       = errors.New("请重新登录 ChatGPT")
	ErrPlan        = errors.New("尚未授权使用 ChatGPT 套餐")
	ErrBusy        = errors.New("已有 ChatGPT 登录正在进行")
	ErrMissing     = errors.New("登录请求不存在或已过期")
	ErrModel       = errors.New("当前 ChatGPT 账户不支持此模型或参数，请刷新模型列表")
	ErrRefresh     = errors.New("ChatGPT 登录续期失败，请稍后重试")
	ErrService     = errors.New("ChatGPT 服务暂不可用，请稍后重试")
	ErrLimit       = errors.New("已达到应用或 ChatGPT 套餐用量上限，请在 ChatGPT 设置中管理用量")
	ErrAccess      = errors.New("当前 ChatGPT 账户或工作区未允许此操作")
)

type Account struct {
	ID, ClientID, Subject, Email, Scope, Status string
	Revision                                    int64
	Expires                                     time.Time
	Tokens                                      Tokens `json:"-"`
}
type Tokens struct {
	Access   string      `json:"access_token"`
	Refresh  string      `json:"refresh_token"`
	Earliest refreshTime `json:"earliest_refresh_at,omitempty"`
}
type Store interface {
	SyncModels(context.Context, string, []Model) error
	Load(context.Context, string) (Account, error)
	Save(context.Context, string, Account) (string, error)
}

type Manager struct {
	root     context.Context
	cancel   context.CancelFunc
	store    Store
	hostPath string
	http     *http.Client
	keys     oidc.KeySet
	mu       sync.Mutex
	attempts map[string]*attempt
	sessions map[string]*Session
	wg       sync.WaitGroup
	closed   bool
}

func New(parent context.Context, store Store, hostPath string) *Manager {
	ctx, cancel := context.WithCancel(parent)
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		transport := t.Clone()
		transport.ResponseHeaderTimeout = 2 * time.Minute
		c.Transport = transport
	}
	discovery := *c
	discovery.Timeout = 15 * time.Second
	return &Manager{root: ctx, cancel: cancel, store: store, hostPath: hostPath, http: c, keys: oidc.NewRemoteKeySet(oidc.ClientContext(ctx, &discovery), issuer+"/.well-known/jwks.json"), attempts: map[string]*attempt{}, sessions: map[string]*Session{}}
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	m.http.CloseIdleConnections()
}

func (m *Manager) Session(id string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[id]; s != nil {
		return s
	}
	ctx, cancel := context.WithCancel(m.root)
	s := &Session{manager: m, id: id, ctx: ctx, cancel: cancel, catalog: make(chan struct{}, 1)}
	m.sessions[id] = s
	return s
}

type Session struct {
	manager *Manager
	id      string
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	refresh *refreshCall
	catalog chan struct{}
	models  []Model
	fetched time.Time
	blocked bool
}
type refreshCall struct {
	done chan struct{}
	err  error
}

func (s *Session) reset() {
	s.cancel()
	s.ctx, s.cancel = context.WithCancel(s.manager.root)
	s.models = nil
	s.blocked = false
}

func (s *Session) Account(ctx context.Context) (Account, error) {
	return s.manager.store.Load(ctx, s.id)
}

// Refresh belongs to the application, not the first waiter. A canceled chat
// must not discard a rotated refresh token needed by concurrent chats.
func (s *Session) access(ctx context.Context) (string, context.Context, error) {
	s.mu.Lock()
	if s.blocked {
		s.mu.Unlock()
		return "", nil, ErrLogin
	}
	a, err := s.Account(ctx)
	if err != nil || a.Status != Ready || !hasPlan(a.Scope) {
		s.mu.Unlock()
		if err != nil {
			return "", nil, err
		}
		if a.Status == Disabled {
			return "", nil, ErrPlan
		}
		return "", nil, ErrLogin
	}
	if time.Now().Unix() < int64(a.Tokens.Earliest) && !time.Now().Before(a.Expires) {
		s.mu.Unlock()
		return "", nil, ErrLogin
	}
	if time.Until(a.Expires) > 2*time.Minute || time.Now().Unix() < int64(a.Tokens.Earliest) {
		root := s.ctx
		s.mu.Unlock()
		return a.Tokens.Access, root, nil
	}
	f := s.refresh
	if f == nil {
		m := s.manager
		m.mu.Lock()
		if m.closed || m.root.Err() != nil {
			m.mu.Unlock()
			s.mu.Unlock()
			return "", nil, context.Canceled
		}
		m.wg.Add(1)
		m.mu.Unlock()
		f = &refreshCall{done: make(chan struct{})}
		s.refresh = f
		go s.rotate(a, f)
	}
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return "", nil, ctx.Err()
	case <-f.done:
		if f.err != nil {
			return "", nil, f.err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		current, err := s.Account(ctx)
		if err != nil || current.Status != Ready || s.blocked || !hasPlan(current.Scope) || !current.Expires.After(time.Now()) {
			return "", nil, ErrLogin
		}
		return current.Tokens.Access, s.ctx, nil
	}
}

func (s *Session) rotate(a Account, f *refreshCall) {
	m := s.manager
	defer m.wg.Done()
	ctx, cancel := context.WithTimeout(m.root, 30*time.Second)
	defer cancel()
	params := url.Values{"grant_type": {"refresh_token"}, "client_id": {a.ClientID}, "refresh_token": {a.Tokens.Refresh}, "resource": {BaseURL}}
	t, err := m.exchange(ctx, params)
	// Retry only a request that was not sent or was explicitly declined as
	// temporarily unavailable. Never replay a possibly consumed refresh token.
	if err == errRefreshRetry {
		m.http.CloseIdleConnections()
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
			t, err = m.exchange(ctx, params)
		}
		if err == errRefreshRetry {
			err = ErrRefresh
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(f.done)
	s.refresh = nil
	f.err = err
	if current, e := s.Account(context.WithoutCancel(ctx)); e != nil || current.Revision != a.Revision {
		f.err = ErrLogin
		return
	}
	if err == nil {
		t.apply(&a)
	} else if errors.Is(err, ErrLogin) {
		a.clear(Expired)
	} else {
		// A failed proactive refresh need not interrupt an unexpired session.
		// access rechecks the stored expiry and revision before returning.
		if err == ErrRefresh && time.Until(a.Expires) > 10*time.Second && a.Tokens.Access != "" {
			f.err = nil
		}
		return
	}
	s.models = nil
	// Retry the database write only. Never exchange the old refresh token twice.
	if _, e := m.store.Save(context.WithoutCancel(ctx), "", a); e != nil {
		if _, retryErr := m.store.Save(context.WithoutCancel(ctx), "", a); retryErr == nil {
			return
		}
		s.blocked = true
		f.err = ErrLogin
	}
}

func (a *Account) clear(status string) {
	a.Status = status
	a.Tokens = Tokens{}
	a.Expires = time.Time{}
	a.Scope = ""
}

func (s *Session) Logout(ctx context.Context) (bool, error) {
	if IsRemote(ctx) {
		return false, ErrUnavailable
	}
	s.mu.Lock()
	s.blocked = true
	s.cancel()
	if f := s.refresh; f != nil {
		s.mu.Unlock()
		<-f.done
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	a, err := s.Account(context.WithoutCancel(ctx))
	if err != nil {
		return false, err
	}
	ok := s.manager.revoke(ctx, a)
	a.clear(SignedOut)
	_, err = s.manager.store.Save(context.WithoutCancel(ctx), "", a)
	s.models = nil
	return ok, err
}

func (m *Manager) revoke(ctx context.Context, a Account) bool {
	if a.Tokens.Refresh == "" {
		return a.Tokens.Access == ""
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for i := 0; i < 2; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, issuer+"/api/accounts/oauth/revoke", strings.NewReader(url.Values{"client_id": {a.ClientID}, "token_type_hint": {"refresh_token"}, "token": {a.Tokens.Refresh}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := m.http.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return resp.StatusCode == http.StatusOK
			}
		}
		if i == 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	return false
}

func hasPlan(scope string) bool { return slices.Contains(strings.Fields(scope), direct) }
