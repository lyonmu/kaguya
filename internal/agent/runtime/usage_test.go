package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charm.land/fantasy"
	token "github.com/lyonmu/kaguya/internal/agent/token"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/global"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// 使用真实 provider 适配器解析 HTTP 响应，避免只验证手工构造的 fantasy.Usage。
func TestProviderUsage(t *testing.T) {
	tests := []struct {
		name     string
		protocol consts.ProviderProtocol
		body     string

		want token.NormalizedUsage
	}{
		{
			name: "responses", protocol: consts.ProtocolOpenAIResponses,
			body: `data: {"type":"response.completed","response":{"id":"resp_test","object":"response","status":"completed","model":"test","output":[{"id":"msg_test","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[]}]}],"usage":{"input_tokens":117,"input_tokens_details":{"cache_write_tokens":0,"cached_tokens":117},"output_tokens":340,"output_tokens_details":{"reasoning_tokens":284},"total_tokens":457}}}

`,
			want: token.NormalizedUsage{OutputTokens: 340, TotalTokens: 457, CacheHitTokens: 117, ReasoningTokens: 284},
		},
		{
			name: "chat", protocol: consts.ProtocolOpenAIChat,
			body: `data: {"id":"chat_test","object":"chat.completion.chunk","model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":91,"completion_tokens":32,"total_tokens":123,"prompt_tokens_details":{"cached_tokens":0},"completion_tokens_details":{"reasoning_tokens":22},"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":91}}

data: [DONE]

`,
			want: token.NormalizedUsage{InputTokens: 91, OutputTokens: 32, TotalTokens: 123, ReasoningTokens: 22},
		},
		{
			name: "anthropic", protocol: consts.ProtocolAnthropic,
			body: `event: message_start
data: {"type":"message_start","message":{"id":"m","role":"assistant","type":"message","content":[],"usage":{"input_tokens":24}}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":146}}

event: message_stop
data: {"type":"message_stop"}

`,
			want: token.NormalizedUsage{InputTokens: 24, OutputTokens: 146, TotalTokens: 170},
		},
		{
			name: "anthropic stream includes both cache counts", protocol: consts.ProtocolAnthropic,
			body: `event: message_start
data: {"type":"message_start","message":{"id":"msg_cache","type":"message","role":"assistant","model":"test","content":[],"usage":{"input_tokens":5,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}

event: message_stop
data: {"type":"message_stop"}

`,
			want: token.NormalizedUsage{InputTokens: 5, OutputTokens: 2, CacheCreationTokens: 100, CacheHitTokens: 1000, TotalTokens: 1107},
		},
		{
			name: "chat stream with cache and reasoning", protocol: consts.ProtocolOpenAIChat,
			body: "data: {\"id\":\"chat_test\",\"object\":\"chat.completion.chunk\",\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"chat_test\",\"object\":\"chat.completion.chunk\",\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":117,\"completion_tokens\":340,\"total_tokens\":457,\"prompt_tokens_details\":{\"cached_tokens\":117},\"completion_tokens_details\":{\"reasoning_tokens\":284}}}\n\ndata: [DONE]\n\n",
			want: token.NormalizedUsage{OutputTokens: 340, TotalTokens: 457, CacheHitTokens: 117, ReasoningTokens: 284},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 最终路径由 BaseURL 与模型的 request_path 拼接得到。
			suffix := "/chat/completions"
			switch tt.protocol {
			case consts.ProtocolOpenAIResponses:
				suffix = "/responses"
			case consts.ProtocolAnthropic:
				suffix = "/messages"
			}
			wantPath := "/v1" + suffix
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("X-Conversation-ID"); got != "123456789012345" {
					t.Errorf("conversation header = %q", got)
				}
				if r.URL.Path != wantPath {
					t.Errorf("request path = %s, want %s", r.URL.Path, wantPath)
				}
				var payload struct {
					Stream bool `json:"stream"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !payload.Stream {
					t.Error("expected streaming request")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()
			recorder := &usageTestRecorder{}
			a, err := New(WithProvider(ProviderConfig{Protocol: tt.protocol, BaseURL: server.URL, RequestPath: wantPath, APIKey: "test", ModelID: "test", ConversationID: "123456789012345"}), WithRecorder(recorder))
			if err != nil {
				t.Fatal(err)
			}
			result, err := a.Stream(context.Background(), fantasy.AgentStreamCall{Prompt: "hello"})
			if err != nil {
				t.Fatal(err)
			}
			if got := token.FromFantasyUsage(result.TotalUsage); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
			if recorder.usage.Total != tt.want {
				t.Fatalf("recorded %+v, want %+v", recorder.usage.Total, tt.want)
			}
			if len(recorder.usage.Steps) != 1 || recorder.usage.Steps[0].Usage != tt.want {
				t.Fatalf("unexpected steps: %+v", recorder.usage.Steps)
			}
		})
	}
}

type usageTestRecorder struct{ usage token.TurnUsage }

func (r *usageTestRecorder) RecordUsage(_ context.Context, usage token.TurnUsage) error {
	r.usage = usage
	return nil
}

type failingUsageRecorder struct{ err error }

func (r failingUsageRecorder) RecordUsage(context.Context, token.TurnUsage) error { return r.err }

// 记录失败保留 warning 和固定原因，不能记录可能携带凭据的 sink error。
func TestRecordUsageFailureIsLogged(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"chat_test","object":"chat.completion.chunk","model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}

data: [DONE]

`)
	}))
	defer server.Close()

	core, logs := observer.New(zap.WarnLevel)
	previous := global.Logger
	global.Logger = zap.New(core)
	t.Cleanup(func() { global.Logger = previous })

	wantErr := errors.New("usage sink unavailable: fake-secret-usage-sink")
	a, err := New(
		WithProvider(ProviderConfig{Protocol: consts.ProtocolOpenAIChat, BaseURL: server.URL, RequestPath: "/v1/chat/completions", APIKey: "test", ModelID: "test"}),
		WithRecorder(failingUsageRecorder{err: wantErr}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Stream(context.Background(), fantasy.AgentStreamCall{Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}

	entries := logs.FilterMessage("record agent usage failed").All()
	if len(entries) != 1 {
		t.Fatalf("warning log entries = %d (%+v)", len(entries), logs.All())
	}
	entry := entries[0]
	if entry.Level != zap.WarnLevel {
		t.Fatalf("log level = %s", entry.Level)
	}
	if got := entry.ContextMap()["reason"]; got != "usage_persist_failed" {
		t.Fatalf("logged reason = %v, want usage_persist_failed", got)
	}
	if _, ok := entry.ContextMap()["error"]; ok || strings.Contains(fmt.Sprint(logs.All()), "fake-secret-usage-sink") {
		t.Fatal("usage sink error leaked to application diagnostics")
	}
}
