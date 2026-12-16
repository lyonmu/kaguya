package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"charm.land/fantasy"
	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
)

type summaryTestModel struct {
	fantasy.LanguageModel
	calls  []string
	failAt int
	finish fantasy.FinishReason
}

func (m *summaryTestModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	m.calls = append(m.calls, fmt.Sprint(call.Prompt))
	if len(m.calls) == m.failAt {
		return nil, &fantasy.ProviderError{StatusCode: 503}
	}
	return func(yield func(fantasy.StreamPart) bool) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(65 * time.Second):
		}
		for _, part := range []fantasy.StreamPart{
			{Type: fantasy.StreamPartTypeTextStart, ID: "summary"},
			{Type: fantasy.StreamPartTypeTextDelta, ID: "summary", Delta: "saved progress"},
			{Type: fantasy.StreamPartTypeTextEnd, ID: "summary"},
			{Type: fantasy.StreamPartTypeFinish, FinishReason: m.finish, Usage: fantasy.Usage{InputTokens: 10, OutputTokens: 5}},
		} {
			if !yield(part) {
				return
			}
		}
	}, nil
}

func TestCompactionLongToolStepRetriesOnlyFailedFragment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := &summaryTestModel{failAt: 2, finish: fantasy.FinishReasonStop}
		var progress []dtochat.ChatProgress
		c := &contextCompactor{window: 10000, maxRetries: 1, progress: func(p dtochat.ChatProgress) { progress = append(progress, p) }}
		messages := []fantasy.Message{fantasy.NewSystemMessage("system"), fantasy.NewUserMessage("inspect"),
			{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.ToolCallPart{ToolCallID: "call", ToolName: "read", Input: "{}"}}},
			{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{fantasy.ToolResultPart{ToolCallID: "call", Output: fantasy.ToolResultOutputContentText{Text: strings.Repeat("长", 14000)}}}},
		}
		started := time.Now()
		_, next, err := c.prepare(t.Context(), fantasy.PrepareStepFunctionOptions{Messages: messages, Model: model})
		if err != nil || time.Since(started) < 2*time.Minute || c.count != 1 || len(next.Messages) != 2 || !strings.Contains(fmt.Sprint(next.Messages), "saved progress") {
			t.Fatalf("long tool step failed: %v count=%d", err, c.count)
		}
		if len(model.calls) < 4 || model.calls[1] != model.calls[2] || model.calls[0] == model.calls[1] || !strings.Contains(model.calls[1], "saved progress") {
			t.Fatal("retried the wrong fragment")
		}
		if len(progress) != len(model.calls)+1 || progress[1].Fragment != 2 || progress[2].Fragment != 2 || progress[2].Retry != 1 || progress[len(progress)-1].Stage != "model" {
			t.Fatalf("progress=%+v", progress)
		}
		audit := c.preparationUsage
		if audit.SummaryCalls != len(model.calls) || audit.UnreportedCalls != 1 || audit.Usage.TotalTokens != int64(15*(len(model.calls)-1)) {
			t.Fatalf("usage: %+v", audit)
		}
		messages = append(messages, testAssistantMessage("done"))
		_, continued, err := c.prepare(t.Context(), fantasy.PrepareStepFunctionOptions{Messages: messages, Model: model})
		if err != nil || len(continued.Messages) != 3 || c.count != 1 {
			t.Fatal("old tool messages returned after compaction")
		}
	})
}

func TestCompactionPartialSummaryNeverPublished(t *testing.T) {
	for _, mode := range []string{"canceled", "backoff", "truncated", "no-retry"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				model := &summaryTestModel{finish: fantasy.FinishReasonLength}
				c := &contextCompactor{window: 10000, maxRetries: 2}
				want := ErrCompactionIncomplete
				switch mode {
				case "canceled", "backoff":
					if mode == "backoff" {
						model.failAt = 1
					}
					time.AfterFunc(time.Second, cancel)
					want = context.Canceled
				case "no-retry":
					c.maxRetries = 0
					model.failAt = 1
					want = ErrCompactionFailed
				}
				messages := []fantasy.Message{fantasy.NewUserMessage(strings.Repeat("history", 6000)), fantasy.NewUserMessage("continue")}
				_, _, err := c.prepare(ctx, fantasy.PrepareStepFunctionOptions{Messages: messages, Model: model})
				if !errors.Is(err, want) || c.count != 0 || len(model.calls) != 1 || c.preparationUsage == nil || c.preparationUsage.SummaryCalls != 1 {
					t.Fatalf("err=%v calls=%d audit=%+v", err, len(model.calls), c.preparationUsage)
				}
			})
		})
	}
}
