package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/lyonmu/kaguya/internal/consts"
	dto "github.com/lyonmu/kaguya/internal/dto/chat"
	"github.com/lyonmu/kaguya/internal/global"
	"github.com/lyonmu/kaguya/internal/secret"
	store "github.com/lyonmu/kaguya/internal/service/channelstore"
)

func TestChannelCommitAndLocalIsolation(t *testing.T) {
	ctx, client := setupChatTest(t)
	key, err := secret.NewKeyCipher(make([]byte, 32))
	if err != nil || secret.Activate(key) != nil {
		t.Fatal("key")
	}
	t.Cleanup(secret.Reset)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Tools json.RawMessage `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		for _, name := range []string{"bash", "read", "write", "edit", "grep", "find", "ls"} {
			if !strings.Contains(string(payload.Tools), fmt.Sprintf("%q", name)) {
				t.Errorf("channel missing %s", name)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"x","object":"chat.completion.chunk","model":"fixture","choices":[{"index":0,"delta":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}

data: [DONE]

`)
	}))
	defer upstream.Close()
	apiKey, err := secret.Encrypt("test")
	if err != nil {
		t.Fatal(err)
	}
	p, err := client.KaguyaProviderInfo.Create().SetProviderName("fixture").SetAPIKey(apiKey).SetBaseURL(upstream.URL).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model, err := client.KaguyaModelsInfo.Create().SetProviderID(p.ID).SetModelName("fixture").SetModelID("fixture").SetAPIProtocol(consts.ProtocolOpenAIChat).SetRequestPath("/chat/completions").SetCapabilityToolUse(consts.IsTrue).SetTokenContextWindow(20000).SetTokenMaxOutputTokens(4096).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := client.KaguyaChannelBinding.Create().SetKind("wechat").SetAccountHint("***").SetModelRecordID(model.ID).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	input, err := store.Seal("hello")
	if err != nil {
		t.Fatal(err)
	}
	e, err := client.KaguyaChannelExchange.Create().SetBindingID(b.ID).SetExternalID("1").SetPeerKey("owner").SetOrdinal(1).SetGeneration(0).SetCredentialRevision(1).SetSessionRevision(1).SetModelRecordID(model.ID).SetInputEnc(input).SetReceivedAt(time.Now()).SetExpiresAt(time.Now().Add(time.Minute)).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	svc := &AgentSvc{}
	if err = svc.RunChannelTurn(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	e = client.KaguyaChannelExchange.GetX(ctx, e.ID)
	answer, err := store.Open(e.OutputEnc)
	if err != nil || answer != "OK" || e.Status != "ready" || e.InputEnc != "" {
		t.Fatalf("delivery %s %q %v", e.Status, answer, err)
	}
	c := client.KaguyaConversation.GetX(ctx, e.ConversationID)
	if c.Source != "channel" || c.ChannelBindingID != b.ID || c.PermissionMode != "full_access" || c.ProjectID != nil {
		t.Fatal("invalid ownership")
	}
	if err = svc.RunChannelTurn(ctx, e.ID); err == nil {
		t.Fatal("duplicate execution")
	}
	frames := make(chan *dto.ChatResp)
	go svc.Chat(ctx, frames, &dto.ChatReq{ID: c.ID, ModelID: model.ID, Messages: "local"})
	rejected := false
	for f := range frames {
		if f.Err != nil {
			rejected = true
		}
	}
	if !rejected || client.KaguyaChatTurn.Query().CountX(ctx) != 1 {
		t.Fatal("local chat accepted channel id")
	}
	prior := global.Cfg
	t.Cleanup(func() { global.Cfg = prior })
	global.Cfg.Web = true
	global.Cfg.WebChannels = false
	if _, err := svc.ConversationDetail(ctx, c.ID); err == nil {
		t.Fatal("private channel detail in default web mode")
	}
	if _, err := svc.ConversationContext(ctx, c.ID); err == nil {
		t.Fatal("private context in default web mode")
	}
	if err = svc.ConversationDelete(ctx, c.ID, false); err == nil {
		t.Fatal("deleted private channel in default web mode")
	}
}

func TestFinalChannelText(t *testing.T) {
	step := func(reason fantasy.FinishReason, parts ...fantasy.Content) fantasy.StepResult {
		return fantasy.StepResult{Response: fantasy.Response{FinishReason: reason, Content: parts}}
	}
	progress := step(fantasy.FinishReasonToolCalls, fantasy.TextContent{Text: "查询中"}, fantasy.ToolCallContent{})
	thought := fantasy.ReasoningContent{Text: "not public"}
	const answer = "上海天气\n\n第二段仍是最终答复的一部分"
	for _, tt := range []struct {
		name string
		last fantasy.StepResult
		want string
	}{
		{"weather", step(fantasy.FinishReasonStop, thought, fantasy.TextContent{Text: "核对中"}, fantasy.TextContent{Text: answer}, thought, fantasy.TextContent{Text: " "}), answer},
		{"reasoning only", step(fantasy.FinishReasonStop, thought), ""},
		{"no final text", step(fantasy.FinishReasonStop, fantasy.TextContent{Text: "查询中"}, fantasy.ToolCallContent{}, thought), ""},
		{"waiting for tool", progress, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := finalChannelText([]fantasy.StepResult{progress, progress, progress, tt.last}); got != tt.want {
				t.Fatalf("reply %q", got)
			}
		})
	}
}
