package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/db"
	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
	"github.com/lyonmu/kaguya/internal/ent"
	"github.com/lyonmu/kaguya/internal/ent/kaguyachatturn"
	"github.com/lyonmu/kaguya/internal/ent/kaguyatitlejob"
	"github.com/lyonmu/kaguya/internal/ent/migrate"
	_ "github.com/lyonmu/kaguya/internal/ent/runtime"
	"github.com/lyonmu/kaguya/internal/global"
	initialize "github.com/lyonmu/kaguya/internal/init"
	"go.uber.org/zap"
)

type chatTestID struct{ value atomic.Int64 }

func (g *chatTestID) GenID() (int64, error) { return g.value.Add(1), nil }

var sqlcipherTests = flag.Bool("sqlcipher", false, "run chat service fixtures with a temporary disk SQLCipher database")

func setupChatTest(t *testing.T) (context.Context, *ent.Client) {
	return setupChatTestWithTimeout(t, 10*time.Second)
}

func setupChatTestWithTimeout(t *testing.T, timeout time.Duration) (context.Context, *ent.Client) {
	t.Helper()
	// 自动发现的 Skill 会改变提示词和工具集，测试不能依赖开发机的用户或共享目录。
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	// 测试库是 shared-cache 的内存 SQLite：表级锁不会等待 busy handler，而是
	// 直接返回 SQLITE_LOCKED。限制单连接串行写入，避免标题任务与聊天事务
	// 并发写同一张表时的随机失败。
	var client *ent.Client
	if *sqlcipherTests {
		client = openDiskChatClient(t)
	} else {
		conn, err := sql.Open(dialect.SQLite, fmt.Sprintf("file:%s?mode=memory&cache=shared&_foreign_keys=on&_busy_timeout=5000", t.Name()))
		if err != nil {
			t.Fatal(err)
		}
		conn.SetMaxOpenConns(1)
		client = ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, conn)))
		t.Cleanup(func() { _ = client.Close() })
		if err := client.Schema.Create(ctx, migrate.WithForeignKeys(false)); err != nil {
			t.Fatal(err)
		}
	}
	oldClient, oldID, oldLogger := db.EntClient, global.Id, global.Logger
	gen := &chatTestID{}
	gen.value.Store(123456789012340)
	db.EntClient, global.Id, global.Logger = client, gen, zap.NewNop()
	t.Cleanup(func() { db.EntClient, global.Id, global.Logger = oldClient, oldID, oldLogger })
	// 标题队列：生产路径入队后由 worker 消费；测试在 cleanup 中先关队列再关数据库。
	queue := NewTitleQueue(ctx, client, zap.NewNop())
	oldQueue := DefaultTitleQueue
	DefaultTitleQueue = queue
	queue.Start()
	t.Cleanup(func() {
		queue.Close()
		<-queue.Done()
		DefaultTitleQueue = oldQueue
	})
	if err := initialize.Run(ctx, client); err != nil {
		t.Fatal(err)
	}
	// Tests must not load the developer machine's global instructions.
	if err := client.KaguyaSystemInfo.UpdateOneID(consts.SystemInfoID).SetGlobalAgentsPaths([]string{}).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx, client
}

func TestChatResponsesWithLargeOutputReserve(t *testing.T) {
	ctx, client := setupChatTest(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Model           string `json:"model"`
			Stream          bool   `json:"stream"`
			MaxOutputTokens int    `json:"max_output_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/zen/go/v1/responses" || body.Model != "grok-4.7" || !body.Stream || body.MaxOutputTokens != 250000 {
			t.Errorf("unexpected Responses request: path=%s body=%+v", r.URL.Path, body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"OK"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"OK","annotations":[]}]}}`,
			`{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":30,"output_tokens":1,"total_tokens":31}}}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}))
	defer server.Close()

	provider, err := client.KaguyaProviderInfo.Create().SetProviderName("OpenCode Go").
		SetProviderType(consts.ProviderTypeOpenCodeGo).SetAPIKey("test").SetBaseURL(server.URL + "/zen/go/v1").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model, err := client.KaguyaModelsInfo.Create().SetProviderID(provider.ID).SetModelName("Grok 4.7").SetModelID("grok-4.7").
		SetAPIProtocol(consts.ProtocolOpenAIResponses).SetRequestPath("/responses").
		SetTokenContextWindow(500000).SetTokenMaxOutputTokens(500000).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.KaguyaSystemInfo.UpdateOneID(consts.SystemInfoID).SetContextCompactionPercent(50).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	ch := make(chan *dtochat.ChatResp)
	go (&AgentSvc{}).Chat(ctx, ch, &dtochat.ChatReq{ModelID: model.ID, Messages: "Reply with only OK."})
	var reply strings.Builder
	var done int
	for frame := range ch {
		if frame.Err != nil {
			t.Fatalf("chat failed after %d upstream calls: %v", calls.Load(), frame.Err)
		}
		reply.WriteString(frame.Chat.Content)
		if frame.Chat.Flag == dtochat.ChatFlagDone {
			done++
		}
	}
	if calls.Load() != 1 || done != 1 || reply.String() != "OK" {
		t.Fatalf("calls=%d done=%d reply=%q", calls.Load(), done, reply.String())
	}
	turn, err := client.KaguyaChatTurn.Query().Only(ctx)
	if err != nil || turn.Status != kaguyachatturn.StatusCompleted || turn.CompactionCount != 0 {
		t.Fatalf("expected one completed turn without compaction: turn=%v err=%v", turn, err)
	}
}

// 真正走 Service → Agent → HTTP，验证唯一 done、落库和从数据库恢复历史。
func TestChatConversationAndSingleDone(t *testing.T) {
	ctx, client := setupChatTest(t)
	type request struct {
		id       string
		messages json.RawMessage
	}
	requests := make(chan request, 3)
	titleCalls := make(chan struct{}, 4)
	titleGate := make(chan struct{})
	titleReady := make(chan struct{})
	var titleOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages json.RawMessage `json:"messages"`
			Stream   bool            `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if !body.Stream {
			t.Error("expected stream")
		}
		if strings.Contains(string(body.Messages), conversationTitlePrompt) {
			// 首轮标题只用用户提问，不等助手回答。
			if strings.Contains(string(body.Messages), `"answer"`) {
				t.Errorf("first-turn title must not wait for the answer: %s", body.Messages)
			}
			titleCalls <- struct{}{}
			titleOnce.Do(func() { close(titleReady) })
			select {
			case <-titleGate:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"id":"title","object":"chat.completion.chunk","model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"会话测试标题"},"finish_reason":"stop"}]}

data: [DONE]

`)
			return
		}
		// 正文请求必须与标题任务并行：标题调用先发生，正文才继续。
		select {
		case <-titleReady:
		case <-r.Context().Done():
			t.Error("chat turn did not start the title task")
			return
		}
		requests <- request{r.Header.Get("X-Conversation-ID"), body.Messages}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"answer\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	defer func() {
		select {
		case <-titleGate:
		default:
			close(titleGate)
		}
	}()
	provider, err := client.KaguyaProviderInfo.Create().SetProviderName("test").SetAPIKey("test").SetBaseURL(server.URL).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model, err := client.KaguyaModelsInfo.Create().SetProviderID(provider.ID).SetModelName("test").SetModelID("test").SetRequestPath("/v1/chat/completions").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.KaguyaSystemInfo.UpdateOneID(consts.SystemInfoID).SetDefaultModelID(model.ID).SetTaskModelID(model.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	run := func(id, prompt string) (string, request) {
		t.Helper()
		ch := make(chan *dtochat.ChatResp)
		go (&AgentSvc{}).Chat(ctx, ch, &dtochat.ChatReq{ID: id, Messages: prompt})
		var done, starts int
		var text strings.Builder
		var returnedID string
		var startErr error
		for frame := range ch {
			if frame.Err != nil {
				t.Fatal(frame.Err)
			}
			if returnedID == "" {
				returnedID = frame.Chat.ID
			}
			if frame.Chat.ID != returnedID {
				t.Fatalf("conversation ID changed: %+v", frame.Chat)
			}
			switch frame.Chat.Flag {
			case dtochat.ChatFlagStart:
				starts++
				// 首轮在正文开始生成前已落库，不再等待轮次完成；
				// 记录错误而不是直接终止，避免 Chat goroutine 访问已回收的全局状态。
				if _, err := client.KaguyaConversation.Get(ctx, returnedID); err != nil {
					startErr = fmt.Errorf("conversation missing at start frame: %w", err)
				}
			case dtochat.ChatFlagDone:
				done++
				if frame.Chat.Content != "" || frame.Chat.Block != nil {
					t.Fatalf("done repeated content: %+v", frame.Chat)
				}
			}
			if b := frame.Chat.Block; b != nil && b.Type == dtochat.BlockTypeText {
				text.WriteString(b.Text)
				if b.Phase == dtochat.BlockPhaseEnd && b.Text != "" {
					t.Fatal("block_end repeated text")
				}
			}
		}
		if startErr != nil {
			t.Fatal(startErr)
		}
		if starts != 1 || done != 1 || text.String() != "answer" {
			t.Fatalf("starts=%d done=%d text=%q", starts, done, text.String())
		}
		select {
		case req := <-requests:
			if req.id != returnedID {
				t.Fatalf("upstream ID=%q response ID=%q", req.id, returnedID)
			}
			return returnedID, req
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return "", request{}
		}
	}
	id, _ := run("", "first-question")
	// 首轮开始时就并行生成标题：标题调用早于正文结束。
	select {
	case <-titleCalls:
	case <-ctx.Done():
		t.Fatal("chat turn did not request a title")
	}
	// 标题模型调用仍被测试闸门阻塞，因此此刻仍是默认标题。
	initial, err := client.KaguyaConversation.Get(ctx, id)
	if err != nil || initial.Title != defaultConversationTitle {
		t.Fatalf("initial title: %+v %v", initial, err)
	}
	close(titleGate)
	waitConversationTitle(t, ctx, client, id, "会话测试标题")
	resumed, req := run(id, "second-question")
	count, err := client.KaguyaConversation.Query().Count(ctx)
	if err != nil || resumed != id || count != 1 {
		t.Fatalf("resuming created a new conversation: count=%d err=%v", count, err)
	}
	detail, err := (&AgentSvc{}).ConversationDetail(ctx, id)
	if err != nil || detail.TurnCount != 2 {
		t.Fatalf("missing completed turns: %+v %v", detail, err)
	}
	for _, text := range []string{"first-question", "answer", "second-question"} {
		if !strings.Contains(string(req.messages), text) {
			t.Fatalf("history missing %q: %s", text, req.messages)
		}
	}
	other, req := run("", "independent-question")
	if other == id || strings.Contains(string(req.messages), "first-question") {
		t.Fatal("new conversation reused old history")
	}
	// 续聊不重复生成标题；新会话只生成一次，且不依赖客户端请求。
	select {
	case <-titleCalls:
	case <-ctx.Done():
		t.Fatal("new conversation did not request a title")
	}
	select {
	case <-titleCalls:
		t.Fatal("chat generated titles more than once per conversation")
	case <-time.After(20 * time.Millisecond):
	}
	title, err := (&AgentSvc{}).ConversationTitleGenerate(ctx, other)
	if err != nil || title.Title != "会话测试标题" {
		t.Fatalf("stored title: %+v %v", title, err)
	}
	waitConversationTitle(t, ctx, client, other, "会话测试标题")
}

// 首轮失败时仍保留已创建的会话与生成的标题：会话在正文开始前落库，
// 标题任务只依赖用户提问，不再等待轮次提交。
func TestChatFailureKeepsStartedConversationAndTitle(t *testing.T) {
	ctx, client := setupChatTest(t)
	titleCalled := make(chan struct{})
	var titleOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stream   bool            `json:"stream"`
			Messages json.RawMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if !body.Stream {
			t.Error("expected stream")
		}
		if strings.Contains(string(body.Messages), conversationTitlePrompt) {
			titleOnce.Do(func() { close(titleCalled) })
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"id":"title","object":"chat.completion.chunk","model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"失败会话标题"},"finish_reason":"stop"}]}

data: [DONE]

`)
			return
		}
		// 等标题任务已经调用模型，再让本轮失败。
		select {
		case <-titleCalled:
		case <-r.Context().Done():
			t.Error("chat turn did not start the title task")
			return
		}
		http.Error(w, "chat provider unavailable", http.StatusInternalServerError)
	}))
	defer server.Close()
	provider, err := client.KaguyaProviderInfo.Create().SetProviderName("test").SetAPIKey("test").SetBaseURL(server.URL).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model, err := client.KaguyaModelsInfo.Create().SetProviderID(provider.ID).SetModelName("test").SetModelID("test").SetRequestPath("/v1/chat/completions").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.KaguyaSystemInfo.UpdateOneID(consts.SystemInfoID).SetDefaultModelID(model.ID).SetTaskModelID(model.ID).SetChatMaxRetries(0).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	ch := make(chan *dtochat.ChatResp)
	go (&AgentSvc{}).Chat(ctx, ch, &dtochat.ChatReq{Messages: "失败问题"})
	var convID string
	var failed bool
	for frame := range ch {
		if frame.Chat.ID != "" {
			convID = frame.Chat.ID
		}
		if frame.Chat.Flag == dtochat.ChatFlagDone {
			t.Fatal("failed turn reported done")
		}
		if frame.Err != nil {
			failed = true
		}
	}
	if !failed {
		t.Fatal("expected the turn to fail")
	}
	if convID == "" {
		t.Fatal("failure frame lost the conversation ID")
	}
	// 会话在首轮开始时已落库；标题任务完成后写入标题并终结任务行。
	waitConversationTitle(t, ctx, client, convID, "失败会话标题")
	job, err := client.KaguyaTitleJob.Query().Where(kaguyatitlejob.ConversationIDEQ(convID)).Only(ctx)
	if err != nil || job.Status != kaguyatitlejob.StatusSucceeded {
		t.Fatalf("title job not finalized: %+v %v", job, err)
	}
	row, err := client.KaguyaConversation.Get(ctx, convID)
	if err != nil || row.TurnCount != 0 {
		t.Fatalf("failed turn persisted a turn: %+v %v", row, err)
	}
	if count, err := client.KaguyaConversation.Query().Count(ctx); err != nil || count != 1 {
		t.Fatalf("failed turn conversation count=%d err=%v", count, err)
	}
}

func waitConversationTitle(t *testing.T, ctx context.Context, client *ent.Client, id, want string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		row, err := client.KaguyaConversation.Get(ctx, id)
		if err == nil && row.Title == want {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for title %q: %v", want, ctx.Err())
		case <-ticker.C:
		}
	}
}
