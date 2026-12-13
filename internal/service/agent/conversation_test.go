package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	"charm.land/fantasy/providers/anthropic"
	token "github.com/lyonmu/kaguya/internal/agent/token"
	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
	"github.com/lyonmu/kaguya/internal/ent/kaguyachatblock"
	"github.com/lyonmu/kaguya/internal/ent/kaguyachatturn"
)

func testCompletedTurn(id string, version int64) completedTurn {
	at := time.Now()
	return completedTurn{ConversationID: id, Version: version, UserContent: "你好", ProviderName: "test", ModelName: "test", ModelID: "test", APIProtocol: "openai-chat",
		StartedAt: at, FinishedAt: at.Add(time.Second), FinishReason: "stop",
		Usage:    token.NormalizedUsage{InputTokens: 10, OutputTokens: 20, TotalTokens: 35, CacheHitTokens: 5, ReasoningTokens: 7},
		Messages: []fantasy.Message{fantasy.NewUserMessage("你好"), {Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.TextPart{Text: "回答"}}}},
		Blocks: []dtochat.StoredBlock{{Sequence: 1, Type: dtochat.BlockTypeReasoning, Text: "思考", StartedAt: at, FinishedAt: at.Add(time.Millisecond), StartOrder: 1, EndOrder: 2},
			{Sequence: 2, Type: dtochat.BlockTypeToolCall, ToolCallID: "tool", ToolName: "search", Input: `{"q":"go"}`, Output: &dtochat.ToolOutput{Type: dtochat.ToolOutputText, Text: "找到"}, StartedAt: at, FinishedAt: at.Add(2 * time.Millisecond), StartOrder: 3, EndOrder: 4},
			{Sequence: 3, Type: dtochat.BlockTypeText, Text: "回答", StartedAt: at, FinishedAt: at.Add(3 * time.Millisecond), StartOrder: 5, EndOrder: 6}}}
}

func TestConversationPersistenceAndPages(t *testing.T) {
	ctx, _ := setupChatTest(t)
	if history, version, err := loadConversation(ctx, "unknown"); err != nil || version != 0 || history != nil {
		t.Fatalf("unknown: %+v %d %v", history, version, err)
	}
	svc := &AgentSvc{}
	for i := int64(0); i < 3; i++ {
		if err := saveCompletedTurn(ctx, testCompletedTurn("123", i)); err != nil {
			t.Fatal(err)
		}
	}
	history, version, err := loadConversation(ctx, "123")
	if err != nil || version != 3 || len(history) != 6 {
		t.Fatalf("history=%+v version=%d err=%v", history, version, err)
	}
	history[0].Role = fantasy.MessageRoleAssistant
	again, _, err := loadConversation(ctx, "123")
	if err != nil || again[0].Role != fantasy.MessageRoleUser {
		t.Fatal("external mutation changed persisted history")
	}
	detail, err := svc.ConversationDetail(ctx, "123")
	if err != nil {
		t.Fatal(err)
	}
	if detail.TurnCount != 3 || detail.Usage.TotalTokens != 105 || detail.Usage.CachedTokens != 15 || detail.ToolCalls != 3 {
		t.Fatalf("bad totals: %+v", detail)
	}
	page, err := svc.ConversationTurns(ctx, "123", &dtochat.TurnPageReq{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !page.HasMore || page.NextBefore != 2 || len(page.Items) != 2 || page.Items[0].TurnIndex != 2 || page.Items[1].TurnIndex != 3 {
		t.Fatalf("bad page: %+v", page)
	}
	blocks := page.Items[0].Blocks
	if len(blocks) != 3 || blocks[0].Type != dtochat.BlockTypeReasoning || blocks[1].Input != `{"q":"go"}` || blocks[1].Output.Text != "找到" || blocks[2].Type != dtochat.BlockTypeText {
		t.Fatalf("bad order: %+v", blocks)
	}
	older, err := svc.ConversationTurns(ctx, "123", &dtochat.TurnPageReq{Limit: 2, Before: page.NextBefore})
	if err != nil || older.HasMore || len(older.Items) != 1 || older.Items[0].TurnIndex != 1 {
		t.Fatalf("older=%+v %v", older, err)
	}
	yes, no := true, false
	title := "新的标题"
	if _, err := svc.ConversationUpdate(ctx, "123", &dtochat.ConversationUpdateReq{Title: &title, Favorite: &yes}); err != nil {
		t.Fatal(err)
	}
	list, err := svc.ConversationPage(ctx, &dtochat.ConversationPageReq{Keyword: "新的", Favorite: &yes, Page: 1, PageSize: 20})
	if err != nil || list.Total != 1 || list.Items[0].Title != title {
		t.Fatalf("list=%+v %v", list, err)
	}
	if _, err := svc.ConversationUpdate(ctx, "123", &dtochat.ConversationUpdateReq{Favorite: &no}); err != nil {
		t.Fatal(err)
	}
	list, err = svc.ConversationPage(ctx, &dtochat.ConversationPageReq{Favorite: &yes, Page: 1, PageSize: 20})
	if err != nil || list.Total != 0 {
		t.Fatalf("favorite=false failed: %+v %v", list, err)
	}
	if err := svc.ConversationDelete(ctx, "123", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConversationTurns(ctx, "123", &dtochat.TurnPageReq{Limit: 20}); !errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("deleted history visible: %v", err)
	}
	if _, _, err := loadConversation(ctx, "123"); !errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("deleted conversation resumable: %v", err)
	}
	list, err = svc.ConversationPage(ctx, &dtochat.ConversationPageReq{Page: 1, PageSize: 20})
	if err != nil || list.Total != 0 {
		t.Fatal("deleted conversation listed")
	}
}

func TestConversationTransactionRollback(t *testing.T) {
	ctx, client := setupChatTest(t)
	original := testCompletedTurn("123", 0)
	if err := saveCompletedTurn(ctx, original); err != nil {
		t.Fatal(err)
	}
	bad := testCompletedTurn("123", 1)
	bad.Blocks[2].Sequence = 1 // 写到第三个块时触发唯一索引错误，必须回滚摘要、轮次、此前两个块。
	if err := saveCompletedTurn(ctx, bad); err == nil {
		t.Fatal("expected duplicate sequence error")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := saveCompletedTurn(canceled, testCompletedTurn("123", 1)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error: %v", err)
	}
	if err := saveCompletedTurn(ctx, testCompletedTurn("123", 2)); !errors.Is(err, ErrConversationBusy) {
		t.Fatalf("stale version: %v", err)
	}
	detail, err := (&AgentSvc{}).ConversationDetail(ctx, "123")
	if err != nil || detail.TurnCount != 1 || detail.Usage.TotalTokens != 35 {
		t.Fatalf("rollback summary: %+v %v", detail, err)
	}
	if n, err := client.KaguyaChatTurn.Query().Count(ctx); err != nil || n != 1 {
		t.Fatalf("turns=%d %v", n, err)
	}
	if n, err := client.KaguyaChatBlock.Query().Count(ctx); err != nil || n != 3 {
		t.Fatalf("blocks=%d %v", n, err)
	}
	bad.ConversationID, bad.Version = "new", 0
	if err := saveCompletedTurn(ctx, bad); err == nil {
		t.Fatal("expected failed new conversation")
	}
	if n, err := client.KaguyaConversation.Query().Count(ctx); err != nil || n != 1 {
		t.Fatalf("failed new conversation leaked: %d %v", n, err)
	}
}

func TestConversationConcurrentGuard(t *testing.T) {
	_, _ = setupChatTest(t)
	_, release, err := acquireConversation("123")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan error, 20)
	for i := 0; i < 20; i++ {
		go func() {
			_, unlock, err := acquireConversation("123")
			if unlock != nil {
				unlock()
			}
			done <- err
		}()
	}
	for i := 0; i < 20; i++ {
		if err := <-done; !errors.Is(err, ErrConversationBusy) {
			t.Fatalf("concurrent acquire: %v", err)
		}
	}
	_, unlock, err := acquireConversation("other")
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

// 未完成轮次不进入完整历史，但其用户提问会按轮次顺序拼回下一轮上下文，
// 半截助手内容与工具记录不参与拼接。
func TestLoadConversationCarriesIncompleteUserMessages(t *testing.T) {
	ctx, _ := setupChatTest(t)
	at := time.Now()
	start := func(user string) turnStart {
		return turnStart{ConversationID: "c", UserContent: user, StartedAt: at, ProviderID: "p", ProviderName: "p", ModelID: "m", ModelName: "m", APIProtocol: "openai-chat"}
	}
	first, err := beginTurn(ctx, start("第一轮"))
	if err != nil {
		t.Fatal(err)
	}
	done := testCompletedTurn("c", 0)
	done.TurnID = first.ID
	done.UserContent = "第一轮"
	done.Messages = []fantasy.Message{fantasy.NewUserMessage("第一轮"), {Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.TextPart{Text: "回答一"}}}}
	if err := saveCompletedTurn(ctx, done); err != nil {
		t.Fatal(err)
	}
	interrupted, err := beginTurn(ctx, start("意外中断的提问"))
	if err != nil {
		t.Fatal(err)
	}
	if err := markTurnEnd(interrupted.ID, kaguyachatturn.StatusInterrupted, at); err != nil {
		t.Fatal(err)
	}
	canceled, err := beginTurn(ctx, start("用户取消的提问"))
	if err != nil {
		t.Fatal(err)
	}
	if err := markTurnEnd(canceled.ID, kaguyachatturn.StatusCanceled, at); err != nil {
		t.Fatal(err)
	}
	second, err := beginTurn(ctx, start("第二轮"))
	if err != nil {
		t.Fatal(err)
	}
	next := testCompletedTurn("c", 1)
	next.TurnID = second.ID
	next.UserContent = "第二轮"
	next.Messages = []fantasy.Message{fantasy.NewUserMessage("第二轮"), {Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.TextPart{Text: "回答二"}}}}
	if err := saveCompletedTurn(ctx, next); err != nil {
		t.Fatal(err)
	}
	// 进行中的轮次不进入上下文。
	if _, err := beginTurn(ctx, start("仍在生成")); err != nil {
		t.Fatal(err)
	}

	messages, version, err := loadConversation(ctx, "c")
	if err != nil || version != 2 {
		t.Fatalf("version=%d err=%v", version, err)
	}
	var texts []string
	for _, message := range messages {
		for _, part := range message.Content {
			if textPart, ok := part.(fantasy.TextPart); ok {
				texts = append(texts, textPart.Text)
			}
		}
	}
	want := []string{"第一轮", "回答一", "意外中断的提问", "用户取消的提问", "第二轮", "回答二"}
	if !reflect.DeepEqual(texts, want) {
		t.Fatalf("history texts=%q want=%q", texts, want)
	}
}

func TestConversationContextRoundTrip(t *testing.T) {
	ctx, _ := setupChatTest(t)
	turn := testCompletedTurn("123", 0)
	// 包括推理元数据、工具参数与错误输出，不允许用展示块拼接替代模型上下文。
	turn.Messages = append(turn.Messages,
		fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
			fantasy.ReasoningPart{Text: "reasoning", ProviderOptions: fantasy.ProviderOptions{anthropic.Name: &anthropic.ReasoningOptionMetadata{Signature: "private-signature"}}},
			fantasy.ToolCallPart{ToolCallID: "tool", ToolName: "search", Input: `{"q":"go"}`},
		}},
		fantasy.Message{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{ToolCallID: "tool", Output: fantasy.ToolResultOutputContentError{Error: errors.New("failed")}},
		}})
	if err := saveCompletedTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	history, _, err := loadConversation(ctx, "123")
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(turn.Messages)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("context changed:\nwant %s\ngot %s", want, got)
	}
}

func TestCompactHistoryDefersLargeBlocksAndPreservesPaging(t *testing.T) {
	ctx, _ := setupChatTest(t)
	svc := &AgentSvc{}
	large := strings.Repeat("large-payload-", 40000)
	for i := int64(0); i < 7; i++ {
		turn := testCompletedTurn("compact-history", i)
		turn.Blocks[0].Text = large
		turn.Blocks[1].Input = large
		turn.Blocks[1].Output.Text = large
		turn.ContextMessages = []fantasy.Message{fantasy.NewUserMessage(large)}
		if err := saveCompletedTurn(ctx, turn); err != nil {
			t.Fatal(err)
		}
	}
	page, err := svc.ConversationTurns(ctx, "compact-history", &dtochat.TurnPageReq{Limit: 5, Page: 1, Compact: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 5 || page.TotalPages != 2 || page.Items[4].TurnIndex != 5 {
		t.Fatalf("page=%+v", page)
	}
	data, err := json.Marshal(page)
	if err != nil || len(data) > 12000 || strings.Contains(string(data), "large-payload-") {
		t.Fatalf("folded payload leaked: bytes=%d err=%v", len(data), err)
	}
	for _, turn := range page.Items {
		if !turn.Blocks[0].DetailsDeferred || !turn.Blocks[1].DetailsDeferred || !turn.Blocks[1].HasOutput || turn.Blocks[2].Text != "回答" || turn.Blocks[2].DetailsDeferred {
			t.Fatalf("preview lost state: %+v", turn.Blocks)
		}
	}
	last, err := svc.ConversationTurns(ctx, "compact-history", &dtochat.TurnPageReq{Limit: 5, Page: 1000000, Compact: true})
	if err != nil || last.Page != 2 || len(last.Items) != 2 || last.Items[0].TurnIndex != 6 {
		t.Fatalf("last=%+v %v", last, err)
	}
	older, err := svc.ConversationTurns(ctx, "compact-history", &dtochat.TurnPageReq{Limit: 5, Before: last.NextBefore, Compact: true})
	if err != nil || older.HasMore || len(older.Items) != 5 || older.Items[0].TurnIndex != 1 {
		t.Fatalf("older=%+v %v", older, err)
	}
	request := &dtochat.BlockDetailReq{ID: "compact-history", TurnIndex: 2, Sequence: 2}
	block, err := svc.ConversationBlock(ctx, request)
	if err != nil || block.Input != large || block.Output == nil || block.Output.Text != large || block.DetailsDeferred {
		t.Fatalf("full tool block unavailable: %v", err)
	}
	request.ID = "another-conversation"
	if _, err := svc.ConversationBlock(ctx, request); !errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("cross-conversation lookup: %v", err)
	}
	request.ID = "compact-history"
	if err := svc.ConversationDelete(ctx, request.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConversationBlock(ctx, request); !errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("deleted history exposed: %v", err)
	}
}

// 最后一次压缩快照之前的原始消息不再参与续聊拼接。
func TestLoadConversationUsesLatestSnapshot(t *testing.T) {
	ctx, _ := setupChatTest(t)
	if err := saveCompletedTurn(ctx, testCompletedTurn("snapshot", 0)); err != nil {
		t.Fatal(err)
	}
	second := testCompletedTurn("snapshot", 1)
	second.ContextMessages = []fantasy.Message{fantasy.NewUserMessage("第一次快照")}
	second.CompactionCount = 1
	if err := saveCompletedTurn(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := saveCompletedTurn(ctx, testCompletedTurn("snapshot", 2)); err != nil {
		t.Fatal(err)
	}
	fourth := testCompletedTurn("snapshot", 3)
	fourth.ContextMessages = []fantasy.Message{fantasy.NewUserMessage("第二次快照")}
	fourth.CompactionCount = 1
	if err := saveCompletedTurn(ctx, fourth); err != nil {
		t.Fatal(err)
	}
	fifth := testCompletedTurn("snapshot", 4)
	if err := saveCompletedTurn(ctx, fifth); err != nil {
		t.Fatal(err)
	}
	page, err := (&AgentSvc{}).ConversationTurns(ctx, "snapshot", &dtochat.TurnPageReq{Limit: 5, Compact: true})
	if err != nil || len(page.Items) != 5 {
		t.Fatalf("load compact history: %v", err)
	}
	for i, count := range []int{0, 1, 0, 1, 0} {
		if page.Items[i].CompactionCount != count {
			t.Fatalf("turn %d: expected %d compactions, got %d", i+1, count, page.Items[i].CompactionCount)
		}
	}
	frame := doneFrame(chatExecution{target: fingerprintExecution().target}, &chatOutcome{compactor: &contextCompactor{count: 2}})
	if frame.CompactionCount != 2 {
		t.Fatalf("done compactions = %d", frame.CompactionCount)
	}
	history, version, err := loadConversation(ctx, "snapshot")
	if err != nil || version != 5 {
		t.Fatalf("version=%d err=%v", version, err)
	}
	want := append([]fantasy.Message{fantasy.NewUserMessage("第二次快照")}, fifth.Messages...)
	gotJSON, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("history=%s want=%s", gotJSON, wantJSON)
	}
	if strings.Contains(string(gotJSON), "第一次快照") {
		t.Fatal("earlier snapshot leaked into continuation")
	}
}

// block 超过单批上限时仍按顺序完整落库。
func TestSaveCompletedTurnPersistsManyBlocks(t *testing.T) {
	ctx, client := setupChatTest(t)
	turn := testCompletedTurn("many-blocks", 0)
	turn.Blocks = make([]dtochat.StoredBlock, 501)
	for i := range turn.Blocks {
		turn.Blocks[i] = dtochat.StoredBlock{Sequence: int64(i + 1), Type: dtochat.BlockTypeText, Text: fmt.Sprintf("block-%d", i+1),
			StartedAt: turn.StartedAt, FinishedAt: turn.FinishedAt, StartOrder: int64(i + 1), EndOrder: int64(i + 2)}
	}
	if err := saveCompletedTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	rows, err := client.KaguyaChatBlock.Query().Order(kaguyachatblock.BySequence()).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(turn.Blocks) {
		t.Fatalf("blocks=%d want %d", len(rows), len(turn.Blocks))
	}
	for i, row := range rows {
		if row.Sequence != int64(i+1) || row.Text != fmt.Sprintf("block-%d", i+1) {
			t.Fatalf("block %d: %+v", i, row)
		}
	}
}

// 会话详情返回最近一轮使用的本地模型记录 ID，供前端续聊时默认选中；
// 无轮次、模型或提供商已删除时为空。
func TestConversationDetailLastModelID(t *testing.T) {
	ctx, client := setupChatTest(t)
	provider, err := client.KaguyaProviderInfo.Create().SetProviderName("provider").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model, err := client.KaguyaModelsInfo.Create().SetProviderID(provider.ID).SetModelName("model").SetModelID("api-model").SetRequestPath("/v1/chat/completions").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	turn := testCompletedTurn("123", 0)
	turn.ProviderID, turn.ModelID, turn.ModelName = provider.ID, model.ModelID, model.ModelName
	if err := saveCompletedTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	detail, err := (&AgentSvc{}).ConversationDetail(ctx, "123")
	if err != nil || detail.LastModelID != model.ID {
		t.Fatalf("last model: %+v %v", detail, err)
	}
	// 没有轮次的会话没有可沿用的模型。
	if _, err := client.KaguyaConversation.Create().SetID("empty").SetTitle("新对话").SetModelID(model.ModelID).SetModelName(model.ModelName).SetLastMessageAt(time.Now()).Save(ctx); err != nil {
		t.Fatal(err)
	}
	detail, err = (&AgentSvc{}).ConversationDetail(ctx, "empty")
	if err != nil || detail.LastModelID != "" {
		t.Fatalf("empty conversation: %+v %v", detail, err)
	}
	// 模型软删除后不再返回，前端回落到全局默认模型。
	if err := client.KaguyaModelsInfo.UpdateOneID(model.ID).SetDeletedAt(time.Now()).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	detail, err = (&AgentSvc{}).ConversationDetail(ctx, "123")
	if err != nil || detail.LastModelID != "" {
		t.Fatalf("deleted model: %+v %v", detail, err)
	}
}
