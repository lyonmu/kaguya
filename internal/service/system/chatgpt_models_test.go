package system

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/db"
	dtosystem "github.com/lyonmu/kaguya/internal/dto/system"
	"github.com/lyonmu/kaguya/internal/ent"
	"github.com/lyonmu/kaguya/internal/secret"
)

func TestOrderChatGPTLabelsKeepsOtherProvidersAndFilteredResults(t *testing.T) {
	luna := &ent.KaguyaModelsInfo{ProviderID: "p", ModelID: "gpt-6-luna"}
	sol := &ent.KaguyaModelsInfo{ProviderID: "p", ModelID: "gpt-6-sol"}
	other := &ent.KaguyaModelsInfo{ProviderID: "other", ModelID: "gpt-6-sol"}
	rows := []*ent.KaguyaModelsInfo{luna, other, sol}
	orderChatGPTLabels(rows, "p", []chatgpt.Model{{Slug: "gpt-6-astra"}, {Slug: sol.ModelID}, {Slug: luna.ModelID}})
	if rows[0] != sol || rows[1] != other || rows[2] != luna {
		t.Fatal("only matching models of the selected account should follow catalog order")
	}
}

func TestChatGPTAutomaticModels(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := NewSystemSvc(ctx)
	if err := svc.InitSecret(ctx, "", testSQLCipherKey(3)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(secret.Reset)
	store := chatGPTStore{db.EntClient}
	id, err := store.Save(ctx, "subscription", chatgpt.Account{ClientID: "registered", Subject: "user", Status: chatgpt.Ready, Scope: "chatgpt.tokens.use.direct", Expires: time.Now().Add(time.Hour), Tokens: chatgpt.Tokens{Access: "test", Refresh: "refresh"}})
	if err != nil {
		t.Fatal(err)
	}
	const list = `{"models":[{"visibility":"list","slug":"a","display_name":"Alpha","context_window":12345,"supported_reasoning_levels":[{"effort":"low"}]},{"visibility":"list","slug":"a"},{"visibility":"hide","slug":"private"},{"visibility":"list","slug":"b","input_modalities":["image"]}]}`
	body := list
	calls := 0
	prev := http.DefaultTransport
	http.DefaultTransport = catalogTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.String() != chatgpt.BaseURL+"/models" || r.Header.Get("Authorization") != "Bearer test" {
			t.Fatalf("unexpected model request %s %s", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	defer func() { http.DefaultTransport = prev }()
	svc.chatgpt = chatgpt.New(ctx, store, "")
	defer svc.CloseChatGPT()
	labels := func(count int) []*dtosystem.SystemModelLabelResp {
		t.Helper()
		items, err := svc.ModelLabels(ctx, &dtosystem.SystemModelLabelReq{ProviderID: id})
		if err != nil || len(items) != count {
			t.Fatalf("labels=%d err=%v", len(items), err)
		}
		return items
	}
	first := labels(2)
	if calls != 1 || first[0].Label != "Alpha" || first[1].Label != "b" {
		t.Fatal("missing or duplicate catalog entries")
	}
	localID := first[0].Value
	model, err := svc.ModelDetail(ctx, localID)
	if err != nil || model.ModelID != "a" || model.APIProtocol != consts.ProtocolOpenAIResponses || model.RequestPath != "/responses" || model.ReasoningEffort != consts.ReasoningEffortLow || model.TokenContextWindow != 12345 || model.CapabilityVision != consts.IsFalse || model.CapabilityToolUse != consts.IsTrue || model.CapabilityStructuredOutput != consts.IsFalse {
		t.Fatal("invalid automatic model", model, err)
	}
	if err := db.EntClient.KaguyaSystemInfo.UpdateOneID(consts.SystemInfoID).SetDefaultModelID(localID).SetTaskModelID(localID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if !labels(2)[0].IsDefault || calls != 1 {
		t.Fatal("labels did not reuse directory")
	}
	session := svc.chatgpt.Session(id)
	sync := func(raw string) {
		t.Helper()
		body = raw
		if _, err := session.Models(ctx, true); err != nil {
			t.Fatal(err)
		}
	}
	sync(`{"models":[{"visibility":"list","slug":"b"},{"visibility":"list","slug":"a","display_name":"Alpha"}]}`)
	if reordered := labels(2); reordered[0].ModelID != "b" || reordered[1].Value != localID || !reordered[1].IsDefault {
		t.Fatal("selector must follow refreshed catalog order without changing the default model")
	}
	sync(list)
	if labels(2)[0].Value != localID {
		t.Fatal("changed local ID")
	}
	body = `{"error":"invalid directory"}`
	if _, err = session.Models(ctx, true); !errors.Is(err, chatgpt.ErrService) {
		t.Fatal("accepted invalid catalog")
	}
	labels(2)
	sync(`{"models":[]}`)
	labels(0)
	sync(strings.Replace(list, "12345", "67890", 1))
	if item := labels(2)[0]; item.Value != localID || !item.IsDefault {
		t.Fatal("lost default selection")
	}
	task, err := db.EntClient.KaguyaSystemInfo.Get(ctx, consts.SystemInfoID)
	if err != nil || task.TaskModelID != localID {
		t.Fatal("lost task selection")
	}
	model, err = svc.ModelDetail(ctx, localID)
	if err != nil || model.TokenContextWindow != 67890 {
		t.Fatal("capability refresh failed")
	}
	a, err := store.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	a.Status = chatgpt.SignedOut
	if _, err = store.Save(ctx, "", a); err != nil {
		t.Fatal(err)
	}
	labels(0)
	if _, err = svc.ModelDetail(ctx, localID); err != nil {
		t.Fatal("sign out lost records")
	}
}
