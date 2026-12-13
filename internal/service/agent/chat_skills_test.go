package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/fantasy"
	"charm.land/fantasy/providers/openai"
	discovery "github.com/lyonmu/kaguya/internal/agent/skills"
	"github.com/lyonmu/kaguya/internal/consts"
	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
	dtoskill "github.com/lyonmu/kaguya/internal/dto/skill"
	skillsvc "github.com/lyonmu/kaguya/internal/service/skill"
)

func TestChatLoadsSkillsOnlyForCurrentTurn(t *testing.T) {
	ctx, client := setupChatTest(t)
	const instruction, resource = "PRIVATE_SKILL_BODY", "PRIVATE_RESOURCE_BODY"
	svc := skillsvc.Service{}
	item, err := svc.Create(ctx, dtoskill.CreateReq{Operation: "create", Source: "user", Name: "review", Description: "Check changes", Body: instruction})
	if err != nil {
		t.Fatal(err)
	}
	if !item.Enabled || item.Status != "active" {
		t.Fatalf("new skill not available by default: %+v", item)
	}
	pkg := filepath.Join(os.Getenv("HOME"), ".kaguya/skills/review")
	if err := os.WriteFile(filepath.Join(pkg, "note.md"), []byte(resource), 0600); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages json.RawMessage `json:"messages"`
			Tools    json.RawMessage `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(delta any, reason any) {
			b, _ := json.Marshal(map[string]any{"id": "fixture", "object": "chat.completion.chunk", "model": "fixture", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}}})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		sendTool := func(name, id, args string) {
			emit(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"index": 0, "id": id, "type": "function", "function": map[string]string{"name": name, "arguments": args},
			}}}, nil)
			emit(map[string]any{}, "tool_calls")
		}
		messages := string(body.Messages)
		step := calls.Add(1)
		switch step {
		case 1:
			if strings.Contains(messages, instruction) || !strings.Contains(messages, "Check changes") || !strings.Contains(string(body.Tools), activateSkillTool) {
				t.Error("first call should advertise metadata only")
			}
			sendTool(activateSkillTool, "skill-call", `{"name":"review"}`)
		case 2:
			if strings.Count(messages, instruction) != 1 || strings.Contains(messages, resource) {
				t.Error("activation body missing or leaked before resource read")
			}
			sendTool(readSkillResourceTool, "resource-call", `{"name":"review","path":"note.md"}`)
		default:
			switch step {
			case 3:
				if strings.Count(messages, instruction) != 1 || strings.Count(messages, resource) != 1 {
					t.Error("loaded body and resource must be included exactly once")
				}
			case 4:
				if strings.Contains(messages, instruction) || strings.Contains(messages, resource) || strings.Contains(messages, "Available skills.") || strings.Contains(string(body.Tools), activateSkillTool) {
					t.Error("disabled content leaked into continuation")
				}
			case 5:
				if strings.Count(messages, instruction) != 1 || strings.Contains(messages, resource) || strings.Contains(string(body.Tools), activateSkillTool) {
					t.Error("explicit skill should be available without model tool capability")
				}
			}
			emit(map[string]any{"role": "assistant", "content": "OK"}, nil)
			emit(map[string]any{}, "stop")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	provider, err := client.KaguyaProviderInfo.Create().SetProviderName("fixture").SetAPIKey("test").SetBaseURL(upstream.URL).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model, err := client.KaguyaModelsInfo.Create().SetProviderID(provider.ID).SetModelName("fixture").SetModelID("fixture").
		SetAPIProtocol(consts.ProtocolOpenAIChat).SetRequestPath("/chat/completions").SetCapabilityToolUse(consts.IsTrue).
		SetTokenContextWindow(20000).SetTokenMaxOutputTokens(4096).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := func(req dtochat.ChatReq) (string, []dtochat.SkillSelection, error) {
		t.Helper()
		req.ModelID = model.ID
		ch := make(chan *dtochat.ChatResp)
		go (&AgentSvc{}).Chat(ctx, ch, &req)
		var id string
		var selections []dtochat.SkillSelection
		var failure error
		done := false
		for frame := range ch {
			raw, _ := json.Marshal(frame)
			if strings.Contains(string(raw), instruction) || strings.Contains(string(raw), resource) {
				t.Error("Skill contents in stream")
			}
			if frame.Approval != nil {
				t.Error("auto-approval should allow registered Skill reads")
			}
			if frame.Err != nil {
				failure = frame.Err
			}
			if frame.Chat.Flag == dtochat.ChatFlagStart {
				id, selections = frame.Chat.ID, frame.SkillSelections
			}
			done = done || frame.Chat.Flag == dtochat.ChatFlagDone
		}
		if failure == nil && !done {
			t.Error("no done frame")
		}
		return id, selections, failure
	}
	id, _, err := run(dtochat.ChatReq{Messages: "Review changes", PermissionMode: "auto_approval"})
	if err != nil || calls.Load() != 3 {
		t.Fatalf("automatic calls=%d err=%v", calls.Load(), err)
	}
	if _, err := svc.SetEnabled(ctx, "", item.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err = run(dtochat.ChatReq{ID: id, Messages: "Continue", SkillIDs: []string{item.ID}}); !errors.Is(err, ErrSkillSelection) || calls.Load() != 3 {
		t.Fatalf("disabled explicit selection calls=%d err=%v", calls.Load(), err)
	}
	if _, _, err = run(dtochat.ChatReq{ID: id, Messages: "Continue"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetEnabled(ctx, "", item.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := client.KaguyaModelsInfo.UpdateOneID(model.ID).SetCapabilityToolUse(consts.IsFalse).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, selections, err := run(dtochat.ChatReq{ID: id, Messages: "Use selected skill", SkillIDs: []string{item.ID}}); err != nil || len(selections) != 1 || selections[0].ID != item.ID {
		t.Fatalf("explicit start metadata=%+v err=%v", selections, err)
	}
	page, err := (&AgentSvc{}).ConversationTurns(ctx, id, &dtochat.TurnPageReq{Limit: 10})
	if err != nil || len(page.Items) != 3 || len(page.Items[2].SkillSelections) != 1 {
		t.Fatalf("history selections=%+v err=%v", page, err)
	}
	_, history, err := loadConversationRow(ctx, id)
	raw, _ := json.Marshal(history)
	if err != nil || strings.Contains(string(raw), instruction) || strings.Contains(string(raw), resource) {
		t.Fatalf("Skill bodies in continuation: %v", err)
	}
}

func TestSkillContextExcludedFromCompaction(t *testing.T) {
	ctx := t.Context()
	const marker = "SKILL_CONTEXT_MUST_NOT_REACH_SUMMARIZER"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.Contains(string(body), marker) {
			t.Errorf("invalid summary call or Skill body in summary: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"summary","object":"chat.completion.chunk","model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"Prior task."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":23}}

data: [DONE]

`)
	}))
	defer server.Close()
	provider, err := openai.New(openai.WithBaseURL(server.URL), openai.WithAPIKey("fixture"))
	if err != nil {
		t.Fatal(err)
	}
	model, err := provider.LanguageModel(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	turn := &turnSkills{tokenLimit: maxTurnSkillTokens}
	if err := turn.add(skillContent{Name: "test", Source: discovery.User, Content: marker}); err != nil {
		t.Fatal(err)
	}
	prompt := &chatPrompt{skills: turn}
	c := &contextCompactor{window: 10000, percent: 80}
	_, result, err := prepareChatStep(c, prompt, &chatPreparation{})(ctx, fantasy.PrepareStepFunctionOptions{
		Model: model, Messages: []fantasy.Message{
			fantasy.NewSystemMessage("system"), fantasy.NewUserMessage(strings.Repeat("old ", 10000)),
			testAssistantMessage("old answer"), fantasy.NewUserMessage("new question"),
		},
	})
	if err != nil || c.count == 0 || !c.fingerprint.skillLoaded || !strings.Contains(fmt.Sprint(result.Messages), marker) {
		t.Fatalf("Skill not added after compaction: %v", err)
	}
	snapshot, _ := json.Marshal(c.snapshot(&fantasy.AgentResult{}))
	if strings.Contains(string(snapshot), marker) {
		t.Fatal("Skill body stored in compaction snapshot")
	}
}

func TestConversationSkillIsolation(t *testing.T) {
	ctx, client := setupChatTest(t)
	svc := skillsvc.Service{}
	item, err := svc.Create(ctx, dtoskill.CreateReq{Operation: "create", Source: "user", Name: "review", Description: "Review", Body: "Review changes."})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if err := client.KaguyaConversation.Create().SetID(id).SetTitle(id).SetModelID("model").SetModelName("model").SetLastMessageAt(time.Now()).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	revision, off := int64(0), true
	change := &dtoskill.ConversationChange{Revision: &revision, Disabled: &off}
	got, err := svc.Conversation(ctx, "first", item.ID, change)
	if err != nil || got.Revision != 1 || len(got.Items) != 1 || got.Items[0].Effective {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = svc.Conversation(ctx, "first", item.ID, change); !errors.Is(err, skillsvc.ErrConflict) {
		t.Fatal(err)
	}
	for id, n := range map[string]int{"first": 0, "second": 1, "": 1} {
		list, err := svc.Effective(ctx, dtoskill.EffectiveReq{ConversationID: id})
		if err != nil || len(list.Items) != n {
			t.Fatalf("%s %+v %v", id, list, err)
		}
	}
	names, err := skillsvc.TurnDisabled(ctx, nil, "", []string{item.ID})
	if err != nil || len(names) != 1 || names[0] != "review" {
		t.Fatal(names, err)
	}
	if _, err = svc.SetEnabled(ctx, "", item.ID, false); err != nil {
		t.Fatal(err)
	}
	off = false
	revision = 1
	if _, err = svc.Conversation(ctx, "first", item.ID, change); !errors.Is(err, skillsvc.ErrScope) {
		t.Fatal(err)
	}
}
