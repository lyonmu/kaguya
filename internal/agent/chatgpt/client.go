package chatgpt

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lyonmu/kaguya/internal/global"
	"go.uber.org/zap"
)

// Only local categories and numeric statuses belong here. The provider body,
// URL, transport error and credentials must never reach the log.
func logFailure(stage string, status int, category string) {
	if global.Logger != nil {
		global.Logger.Warn("ChatGPT request failed", zap.String("stage", stage), zap.Int("http_status", status), zap.String("category", category))
	}
}

type Model struct {
	Slug            string   `json:"slug"`
	DisplayName     string   `json:"display_name"`
	Visibility      string   `json:"visibility"`
	ContextWindow   int      `json:"context_window,omitempty"`
	InputModalities []string `json:"input_modalities,omitempty"`
	Reasoning       []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels,omitempty"`
}

func (s *Session) Models(ctx context.Context, force bool) ([]Model, error) {
	if IsRemote(ctx) {
		return nil, ErrUnavailable
	}
	// 按账户串行拉取，防止较早发起的慢请求覆盖刷新结果。
	select {
	case s.catalog <- struct{}{}:
		defer func() { <-s.catalog }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.mu.Lock()
	if !force && s.models != nil && !s.blocked && time.Since(s.fetched) < 5*time.Minute {
		models := s.models
		s.mu.Unlock()
		return models, nil
	}
	root := s.ctx
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL+"/models", nil)
	resp, err := s.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, HTTPError(resp)
	}
	var list struct {
		Models []Model `json:"models"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list) != nil || list.Models == nil {
		logFailure("models", resp.StatusCode, "invalid_catalog")
		return nil, ErrService
	}
	models := make([]Model, 0, len(list.Models))
	seen := make(map[string]bool)
	for _, model := range list.Models {
		if model.Visibility != "list" {
			continue
		}
		model.Slug = strings.TrimSpace(model.Slug)
		if model.Slug == "" {
			return nil, ErrService
		}
		if !seen[model.Slug] {
			models = append(models, model)
			seen[model.Slug] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if root.Err() != nil {
		return nil, ErrLogin
	}
	if err := s.manager.store.SyncModels(ctx, s.id, models); err != nil {
		return nil, err
	}
	s.models, s.fetched = models, time.Now()
	return models, nil
}

type responseBody struct {
	io.ReadCloser
	stop func()
}

func (b *responseBody) Close() error { b.stop(); return b.ReadCloser.Close() }

// Do only accepts inference and account catalog requests. Recreate headers
// after the SDK so environment credentials cannot affect routing or billing.
func (s *Session) Do(r *http.Request) (*http.Response, error) {
	if IsRemote(r.Context()) {
		return nil, ErrUnavailable
	}
	target := r.URL.String()
	if r.Host != "" && r.Host != "api.openai.com" || !(r.Method == "GET" && target == BaseURL+"/models" || r.Method == "POST" && target == BaseURL+"/responses") {
		return nil, ErrAccess
	}
	access, root, err := s.access(r.Context())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(root, cancel)
	cleanup := func() { stop(); cancel() }
	req := r.Clone(ctx)
	req.Header = http.Header{}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Accept", "application/json")
	stage := "models"
	if req.Method == http.MethodPost {
		stage = "responses"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
	}
	resp, err := s.manager.http.Do(req)
	// Only the read-only catalog request is safe to replay here. Keep the
	// same token and deadline; the streaming caller owns Responses retries.
	if req.Method == http.MethodGet && ctx.Err() == nil && (err != nil || transientCatalogResponse(resp)) {
		if err == nil {
			logFailure(stage, resp.StatusCode, "retry_catalog")
			resp.Body.Close()
		} else {
			logFailure(stage, 0, exchangeNetworkError(err).Error())
		}
		s.manager.http.CloseIdleConnections()
		select {
		case <-ctx.Done():
			cleanup()
			if root.Err() != nil {
				return nil, ErrLogin
			}
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
			resp, err = s.manager.http.Do(req.Clone(ctx))
		}
	}
	if err != nil {
		cleanup()
		if ctxErr := r.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if root.Err() != nil {
			return nil, ErrLogin
		}
		logFailure(stage, 0, exchangeNetworkError(err).Error())
		return nil, ErrService
	}
	if resp.StatusCode != http.StatusOK {
		logFailure(stage, resp.StatusCode, "http_error")
	}
	resp.Body = &responseBody{resp.Body, cleanup}
	return resp, nil
}

func transientCatalogResponse(resp *http.Response) bool {
	if resp.Header.Get("Retry-After") != "" {
		return false
	}
	switch resp.StatusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

func HTTPError(resp *http.Response) error {
	var d struct{ Error struct{ Code string } }
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d)
	return RequestError(resp.StatusCode, d.Error.Code)
}
func RequestError(status int, code string) error {
	switch code {
	case "subscription_sharing_usage_limit_exceeded", "subscription_sharing_workplace_individual_usage_limit_exceeded":
		return ErrLimit
	case "subscription_sharing_unsupported_capability", "subscription_sharing_route_not_supported":
		return ErrModel
	case "subscription_sharing_usage_unavailable", "subscription_sharing_user_unavailable":
		return ErrService
	case "subscription_sharing_user_not_eligible", "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context":
		return ErrAccess
	case "subscription_sharing_invalid_user":
		return ErrLogin
	}
	switch status {
	case 401:
		return ErrLogin
	case 403:
		return ErrAccess
	case 400, 404, 422:
		return ErrModel
	}
	return ErrService
}
