package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
)

type fakeSubscription func(*http.Request) (*http.Response, error)

func (f fakeSubscription) Do(r *http.Request) (*http.Response, error) { return f(r) }
func subscriptionReply(status int, data string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(data))}
}

func TestSubscriptionToolRoundTrip(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_BASE_URL", "https://example.invalid")
	n, runs := 0, 0
	c := fakeSubscription(func(r *http.Request) (*http.Response, error) {
		n++
		var payload struct {
			Stream bool
			Store  *bool
			Input  []struct {
				Type, Role, Name, Output string
				CallID                   string `json:"call_id"`
				Tools                    []struct{ Name string }
			}
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		if !payload.Stream || payload.Store == nil || *payload.Store || strings.Contains(string(raw), "max_output_tokens") || strings.Contains(string(raw), `"system"`) {
			t.Fatalf("invalid request %s", raw)
		}
		tools, call, output := false, false, false
		for _, v := range payload.Input {
			switch v.Type {
			case "additional_tools":
				tools = v.Role == "developer" && len(v.Tools) == 1 && v.Tools[0].Name == "echo_test"
			case "function_call":
				call = v.CallID == "call_a"
			case "function_call_output":
				output = v.CallID == "call_a" && v.Output == "ok"
			}
		}
		if !tools || n == 2 && (!call || !output) {
			t.Fatalf("step %d missing tools or history: %s", n, raw)
		}
		const done = `data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}

`
		if n == 1 {
			return subscriptionReply(200, `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","name":"echo_test","call_id":"call_a","id":"fc_a"}}

data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","name":"echo_test","call_id":"call_a","id":"fc_a","arguments":"{}"}}

`+done), nil
		}
		return subscriptionReply(200, `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}

data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"ok"}

data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"ok","annotations":[]}]}}

`+done), nil
	})
	lm, e := subscriptionModel(t.Context(), "gpt-5", subscriptionClient{c})
	if e != nil {
		t.Fatal(e)
	}
	tool := fantasy.NewAgentTool("echo_test", "test", func(context.Context, struct{}, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		runs++
		return fantasy.NewTextResponse("ok"), nil
	})
	a := fantasy.NewAgent(lm, fantasy.WithSystemPrompt("Use tools"), fantasy.WithTools(tool))
	limit, retries := int64(100), 0
	result, e := a.Stream(t.Context(), fantasy.AgentStreamCall{Prompt: "test", MaxOutputTokens: &limit, MaxRetries: &retries})
	if e != nil {
		t.Fatal(e)
	}
	if n != 2 || runs != 1 || result.TotalUsage.TotalTokens != 10 || result.Response.Content.Text() != "ok" {
		t.Fatalf("steps=%d runs=%d usage=%v", n, runs, result.TotalUsage)
	}
}
func TestSubscriptionLimitStopsRetries(t *testing.T) {
	for _, status := range []int{429, 200} {
		n := 0
		c := fakeSubscription(func(*http.Request) (*http.Response, error) {
			n++
			const body = `{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"secret"}}`
			if status == 429 {
				return subscriptionReply(status, body), nil
			}
			return subscriptionReply(status, "data: {\"type\":\"response.failed\",\"response\":"+body+"}\n\n"), nil
		})
		lm, e := subscriptionModel(t.Context(), "gpt-5", subscriptionClient{c})
		if e != nil {
			t.Fatal(e)
		}
		retries := 2
		_, err := fantasy.NewAgent(withRetryableStreamErrors(lm)).Stream(t.Context(), fantasy.AgentStreamCall{Prompt: "test", MaxRetries: &retries})
		if !errors.Is(err, chatgpt.ErrLimit) || strings.Contains(err.Error(), "secret") || n != 1 {
			t.Errorf("http %d calls %d error %v", status, n, err)
		}
	}
}

func TestSubscriptionRefreshFailureDoesNotReplayChat(t *testing.T) {
	calls := 0
	c := fakeSubscription(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, chatgpt.ErrRefresh
	})
	lm, err := subscriptionModel(t.Context(), "test", subscriptionClient{c})
	if err != nil {
		t.Fatal(err)
	}
	retries := 5
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err = fantasy.NewAgent(withRetryableStreamErrors(lm)).Stream(ctx, fantasy.AgentStreamCall{Prompt: "test", MaxRetries: &retries})
	if !errors.Is(err, chatgpt.ErrRefresh) || calls != 1 {
		t.Fatalf("renewal failure triggered a chat retry or lost its cause: calls=%d err=%v", calls, err)
	}
}
