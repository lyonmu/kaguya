package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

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

func TestObserveSplitResponsesEvents(t *testing.T) {
	for _, tc := range []struct {
		data      string
		completed bool
		code      string
	}{
		{"data: {\"type\":\"response.completed\",\r\ndata: \"response\":{\"status\":\"completed\"}}\r\n\r\n", true, ""},
		{"data: {\"type\":\"error\",\"error\":{\"code\":\"subscription_sharing_usage_limit_exceeded\"}}\n\n", false, "subscription_sharing_usage_limit_exceeded"},
		{"data: {\"type\":\"response.completed\"}", false, ""},
		{"data: {\"type\":\"response.output_text.delta\",\"delta\":\"" + strings.Repeat("a", 70000) + "\"}\n\ndata: {\"type\":\"response.completed\"}\n\n", true, ""},
	} {
		status := new(responseOutcome)
		reader := &observedStream{ReadCloser: io.NopCloser(iotest.OneByteReader(strings.NewReader(tc.data))), status: status}
		got, err := io.ReadAll(reader)
		if err != nil || string(got) != tc.data || status.completed != tc.completed || status.code != tc.code {
			t.Fatalf("outcome=%+v err=%v", status, err)
		}
	}
}

type silentResponsesModel struct{ fantasy.LanguageModel }

func (silentResponsesModel) Stream(context.Context, fantasy.Call) (fantasy.StreamResponse, error) {
	return func(yield func(fantasy.StreamPart) bool) {}, nil
}

func TestResponsesRejectSilentEOF(t *testing.T) {
	stream, err := (checkedResponses{LanguageModel: silentResponsesModel{}}).Stream(t.Context(), fantasy.Call{})
	if err != nil {
		t.Fatal(err)
	}
	parts := collectParts(stream)
	if len(parts) != 1 || parts[0].Type != fantasy.StreamPartTypeError || parts[0].Error == nil {
		t.Fatal(parts)
	}
}
