package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charm.land/fantasy"
	"github.com/lyonmu/kaguya/internal/consts"
)

func TestCompletedTaskText(t *testing.T) {
	var step fantasy.StepResult
	step.FinishReason = fantasy.FinishReasonStop
	step.Content = fantasy.ResponseContent{fantasy.TextContent{Text: "a"}, fantasy.ReasoningContent{Text: "hidden"}, fantasy.TextContent{Text: "b"}}
	result := &fantasy.AgentResult{Steps: []fantasy.StepResult{step}}
	if text, err := CompletedTaskText(result); err != nil || text != "ab" {
		t.Fatalf("%q %v", text, err)
	}
	result.Steps = append(result.Steps, fantasy.StepResult{})
	if _, err := CompletedTaskText(result); err == nil {
		t.Fatal("empty final step accepted")
	}
}
func TestRejectNonStreamingAndIncomplete(t *testing.T) {
	for _, protocol := range []consts.ProviderProtocol{consts.ProtocolOpenAIChat, consts.ProtocolOpenAIResponses, consts.ProtocolAnthropic} {
		for _, body := range []string{`{"text":"unexpected JSON"}`, "data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\"}}\n\n"} {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if strings.HasPrefix(body, "data:") {
					w.Header().Set("Content-Type", "text/event-stream")
				} else {
					w.Header().Set("Content-Type", "application/json")
				}
				fmt.Fprint(w, body)
			}))
			a, err := New(WithProvider(ProviderConfig{Protocol: protocol, BaseURL: server.URL, RequestPath: protocol.DefaultRequestPath(), APIKey: "test", ModelID: "test"}))
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			_, err = a.Stream(context.Background(), fantasy.AgentStreamCall{Prompt: "test", MaxRetries: &n})
			server.Close()
			if err == nil || calls != 1 {
				t.Errorf("%s body=%s err=%v calls=%d", protocol, body, err, calls)
			}
		}
	}
}
