package system

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/db"
	dtosystem "github.com/lyonmu/kaguya/internal/dto/system"
	"github.com/lyonmu/kaguya/internal/ent"
	"github.com/lyonmu/kaguya/internal/ent/migrate"
	_ "github.com/lyonmu/kaguya/internal/ent/runtime"
	"github.com/lyonmu/kaguya/internal/global"
	initialize "github.com/lyonmu/kaguya/internal/init"
	"go.uber.org/zap"
)

type testIDGenerator struct{ value atomic.Int64 }

func (g *testIDGenerator) GenID() (int64, error) {
	return g.value.Add(1), nil
}

func setupSystemServiceTest(t *testing.T) context.Context {
	t.Helper()
	pool, err := sql.Open(dialect.SQLite, fmt.Sprintf("file:%s?mode=memory&cache=shared&_foreign_keys=on", t.Name()))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// 与生产InitSQLite一致；共享内存的多物理连接读写会返回SQLITE_LOCKED，
	// busy_timeout并不能替代进程内单连接串行化。
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, pool)))
	if err = client.Schema.Create(context.Background(), migrate.WithForeignKeys(false)); err != nil {
		client.Close()
		t.Fatalf("create schema: %v", err)
	}

	oldClient, oldID, oldLogger := db.EntClient, global.Id, global.Logger
	db.EntClient = client
	global.Id = &testIDGenerator{}
	global.Logger = zap.NewNop()
	t.Cleanup(func() {
		_ = client.Close()
		db.EntClient = oldClient
		global.Id = oldID
		global.Logger = oldLogger
	})
	if err := initialize.Run(context.Background(), client); err != nil {
		t.Fatal(err)
	}
	return context.Background()
}

func modelSaveReq(providerID, name, modelID string) *dtosystem.SystemModelSaveReq {
	return &dtosystem.SystemModelSaveReq{
		ProviderID: providerID, ModelName: name, ModelID: modelID, APIProtocol: consts.ProtocolOpenAIChat, RequestPath: "/v1/chat/completions",
		ReasoningEnabled: consts.IsTrue, ReasoningEffort: consts.ReasoningEffortMedium,
		TokenContextWindow: 128000, TokenMaxOutputTokens: 8192,
		CapabilityToolUse: consts.IsTrue, CapabilityVision: consts.IsTrue,
		CapabilityStructuredOutput: consts.IsTrue,
	}
}

// 扩展后的思考强度都能写入并读回；未设置时数据库默认值仍是 medium。
func TestModelReasoningEffortPersistence(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := &SystemSvc{}
	provider, err := svc.ProviderCreate(ctx, &dtosystem.SystemProviderSaveReq{
		ProviderName: "OpenAI", APIKey: "secret", BaseURL: "https://api.openai.com/v1",
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}

	create := func(name string, effort consts.ReasoningEffort) *ent.KaguyaModelsInfo {
		t.Helper()
		builder := db.EntClient.KaguyaModelsInfo.Create().
			SetProviderID(provider.ID).SetModelName(name).SetModelID(name)
		if effort != "" {
			builder.SetReasoningEffort(effort)
		}
		row, err := builder.Save(ctx)
		if err != nil {
			t.Fatalf("create model %q: %v", name, err)
		}
		return row
	}

	defaultRow, err := db.EntClient.KaguyaModelsInfo.Get(ctx, create("default-effort", "").ID)
	if err != nil {
		t.Fatalf("reload default model: %v", err)
	}
	if defaultRow.ReasoningEffort != consts.ReasoningEffortMedium {
		t.Fatalf("default reasoning effort = %q, want %q", defaultRow.ReasoningEffort, consts.ReasoningEffortMedium)
	}

	for _, effort := range []consts.ReasoningEffort{
		consts.ReasoningEffortMinimal, consts.ReasoningEffortLow, consts.ReasoningEffortMedium,
		consts.ReasoningEffortHigh, consts.ReasoningEffortXHigh, consts.ReasoningEffortMax,
	} {
		created := create(string(effort), effort)
		stored, err := db.EntClient.KaguyaModelsInfo.Get(ctx, created.ID)
		if err != nil {
			t.Fatalf("reload model %q: %v", effort, err)
		}
		if stored.ReasoningEffort != effort {
			t.Fatalf("reasoning effort = %q, want %q", stored.ReasoningEffort, effort)
		}
	}
}

func TestProviderAndModelCRUD(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := &SystemSvc{}

	provider, err := svc.ProviderCreate(ctx, &dtosystem.SystemProviderSaveReq{
		ProviderName: "OpenAI",
		APIKey:       "secret", BaseURL: "https://api.openai.com/v1",
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	provider, err = svc.ProviderUpdate(ctx, provider.ID, &dtosystem.SystemProviderSaveReq{
		ProviderName: "OpenAI Updated",
		APIKey:       "new-secret", BaseURL: "https://api.openai.com/v1",
	})
	if err != nil || provider.ProviderName != "OpenAI Updated" {
		t.Fatalf("update provider: resp=%+v err=%v", provider, err)
	}

	if _, err := svc.ModelCreate(ctx, modelSaveReq(provider.ID, "GPT First", "gpt-first")); err != nil {
		t.Fatalf("create first model: %v", err)
	}
	second, err := svc.ModelCreate(ctx, modelSaveReq(provider.ID, "GPT Second", "gpt-second"))
	if err != nil {
		t.Fatalf("create second model: %v", err)
	}
	info, err := svc.Info(ctx)
	if err != nil || info.DefaultModelID != "" || info.TaskModelID != "" {
		t.Fatalf("creating a model must not change the global selection: info=%+v err=%v", info, err)
	}

	detail, err := svc.ProviderDetail(ctx, provider.ID)
	if err != nil || len(detail.Models) != 2 {
		t.Fatalf("provider relation was not loaded: detail=%+v err=%v", detail, err)
	}
	if detail.Models[0].APIProtocol != consts.ProtocolOpenAIChat {
		t.Fatalf("model protocol not persisted: %+v", detail.Models[0])
	}
	labels, err := svc.ModelLabels(ctx, &dtosystem.SystemModelLabelReq{ProviderID: provider.ID})
	if err != nil || len(labels) != 2 {
		t.Fatalf("query model labels: labels=%+v err=%v", labels, err)
	}

	updatedReq := modelSaveReq(provider.ID, "GPT Second Updated", "gpt-second-updated")
	updated, err := svc.ModelUpdate(ctx, second.ID, updatedReq)
	if err != nil || updated.ModelName != updatedReq.ModelName {
		t.Fatalf("update model: resp=%+v err=%v", updated, err)
	}
	if err = svc.ModelDelete(ctx, second.ID); err != nil {
		t.Fatalf("delete model: %v", err)
	}
	if _, err = svc.ModelDetail(ctx, second.ID); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("deleted model should not be queryable: %v", err)
	}

	if _, err = svc.ProviderDelete(ctx, provider.ID); err != nil {
		t.Fatalf("delete provider: %v", err)
	}
	if _, err = svc.ProviderDetail(ctx, provider.ID); !errors.Is(err, ErrProviderNotFound) {
		t.Fatalf("deleted provider should not be queryable: %v", err)
	}
	modelPage, err := svc.ModelPage(ctx, &dtosystem.SystemModelPageReq{Page: 1, PageSize: 10})
	if err != nil || modelPage.Total != 0 {
		t.Fatalf("provider models should be cascade soft-deleted: page=%+v err=%v", modelPage, err)
	}
}

func TestDefaultModelIsUniqueGlobally(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := &SystemSvc{}

	firstProvider, err := svc.ProviderCreate(ctx, &dtosystem.SystemProviderSaveReq{
		ProviderName: "OpenAI",
	})
	if err != nil {
		t.Fatalf("create first provider: %v", err)
	}
	secondProvider, err := svc.ProviderCreate(ctx, &dtosystem.SystemProviderSaveReq{
		ProviderName: "Anthropic",
	})
	if err != nil {
		t.Fatalf("create second provider: %v", err)
	}

	firstModel, err := svc.ModelCreate(ctx, modelSaveReq(firstProvider.ID, "GPT", "gpt"))
	if err != nil {
		t.Fatalf("create first default model: %v", err)
	}
	secondModel, err := svc.ModelCreate(ctx, modelSaveReq(secondProvider.ID, "Claude", "claude"))
	if err != nil {
		t.Fatalf("create second default model: %v", err)
	}
	for _, id := range []string{firstModel.ID, secondModel.ID, firstModel.ID} {
		if _, err := svc.InfoUpdate(ctx, &dtosystem.SystemInfoSaveReq{DefaultModelID: id}); err != nil {
			t.Fatal(err)
		}
		info, err := svc.Info(ctx)
		if err != nil || info.DefaultModelID != id {
			t.Fatalf("default selection: %+v %v", info, err)
		}
	}
	labels, err := svc.ModelLabels(ctx, &dtosystem.SystemModelLabelReq{})
	if err != nil {
		t.Fatal(err)
	}
	for _, label := range labels {
		if label.IsDefault != (label.Value == firstModel.ID) {
			t.Fatalf("model label default mismatch: label=%+v default_model_id=%s", label, firstModel.ID)
		}
	}
	if count, err := db.EntClient.KaguyaSystemInfo.Query().Count(ctx); err != nil || count != 1 {
		t.Fatalf("system config count=%d err=%v", count, err)
	}
	if _, err := svc.ModelUpdate(ctx, firstModel.ID, modelSaveReq(firstProvider.ID, "GPT Updated", "gpt")); err != nil {
		t.Fatal(err)
	}
	info, err := svc.Info(ctx)
	if err != nil || info.DefaultModelID != firstModel.ID {
		t.Fatalf("model edit changed system config: %+v %v", info, err)
	}
}

func TestProviderAndModelDuplicateValidation(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := &SystemSvc{}
	req := &dtosystem.SystemProviderSaveReq{ProviderName: "Anthropic"}
	provider, err := svc.ProviderCreate(ctx, req)
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if _, err = svc.ProviderCreate(ctx, req); !errors.Is(err, ErrProviderDuplicate) {
		t.Fatalf("expected duplicate provider error, got %v", err)
	}
	modelReq := modelSaveReq(provider.ID, "Claude", "claude")
	if _, err = svc.ModelCreate(ctx, modelReq); err != nil {
		t.Fatalf("create model: %v", err)
	}
	if _, err = svc.ModelCreate(ctx, modelReq); !errors.Is(err, ErrModelDuplicate) {
		t.Fatalf("expected duplicate model error, got %v", err)
	}
}

// TestDeletedProviderDoesNotBlockRecreate 确保软删除提供商释放名称：
// 已删除的提供商不参与重复校验，未删除提供商之间仍然互斥。
func TestDeletedProviderDoesNotBlockRecreate(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := &SystemSvc{}
	req := &dtosystem.SystemProviderSaveReq{ProviderName: "Anthropic"}
	provider, err := svc.ProviderCreate(ctx, req)
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if _, err = svc.ProviderDelete(ctx, provider.ID); err != nil {
		t.Fatalf("delete provider: %v", err)
	}
	recreated, err := svc.ProviderCreate(ctx, req)
	if err != nil {
		t.Fatalf("recreate deleted provider name: %v", err)
	}
	if recreated.ProviderName != req.ProviderName {
		t.Fatalf("provider name=%q", recreated.ProviderName)
	}
	if _, err = svc.ProviderCreate(ctx, req); !errors.Is(err, ErrProviderDuplicate) {
		t.Fatalf("expected duplicate provider error, got %v", err)
	}
}

// TestDeletedModelDoesNotBlockRecreate 确保软删除模型释放唯一标识：
// 已删除的模型不参与重复校验，只保留未删除模型的唯一性。
func TestDeletedModelDoesNotBlockRecreate(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := &SystemSvc{}
	provider, err := svc.ProviderCreate(ctx, &dtosystem.SystemProviderSaveReq{ProviderName: "Anthropic"})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}

	deleted, err := svc.ModelCreate(ctx, modelSaveReq(provider.ID, "Claude", "claude"))
	if err != nil {
		t.Fatalf("create model: %v", err)
	}
	if err = svc.ModelDelete(ctx, deleted.ID); err != nil {
		t.Fatalf("delete model: %v", err)
	}

	// 编辑其他未删除模型到已删除模型的标识应通过。
	live, err := svc.ModelCreate(ctx, modelSaveReq(provider.ID, "Claude Live", "claude-live"))
	if err != nil {
		t.Fatalf("create live model: %v", err)
	}
	renamed, err := svc.ModelUpdate(ctx, live.ID, modelSaveReq(provider.ID, "Claude Renamed", "claude"))
	if err != nil || renamed.ModelID != "claude" {
		t.Fatalf("update model to deleted id: resp=%+v err=%v", renamed, err)
	}

	// 未删除模型之间仍然互斥。
	if _, err = svc.ModelCreate(ctx, modelSaveReq(provider.ID, "Claude Duplicate", "claude")); !errors.Is(err, ErrModelDuplicate) {
		t.Fatalf("expected duplicate model error, got %v", err)
	}

	// 软删除后同一个标识可以重新创建。
	second, err := svc.ModelCreate(ctx, modelSaveReq(provider.ID, "Claude Second", "claude-second"))
	if err != nil {
		t.Fatalf("create second model: %v", err)
	}
	if err = svc.ModelDelete(ctx, second.ID); err != nil {
		t.Fatalf("delete second model: %v", err)
	}
	if _, err = svc.ModelCreate(ctx, modelSaveReq(provider.ID, "Claude Reborn", "claude-second")); err != nil {
		t.Fatalf("recreate deleted model id: %v", err)
	}
}

// request_path 必须能直接拼在 BaseURL 之后：非空、以 / 开头且不含空白、查询与片段。
func TestModelRequestPathValidation(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := &SystemSvc{}
	provider, err := svc.ProviderCreate(ctx, &dtosystem.SystemProviderSaveReq{ProviderName: "path-check", BaseURL: "https://api.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "v1/chat/completions", "/v1/chat completions", "/v1/chat/completions?x=1", "/v1/chat/completions#frag"} {
		req := modelSaveReq(provider.ID, "test", "test")
		req.RequestPath = path
		if _, err := svc.ModelCreate(ctx, req); !errors.Is(err, ErrModelRequestPath) {
			t.Errorf("request path %q: %v", path, err)
		}
	}
	req := modelSaveReq(provider.ID, "test", "test")
	req.RequestPath = "/anthropic/v1/messages"
	created, err := svc.ModelCreate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if created.RequestPath != "/anthropic/v1/messages" {
		t.Fatalf("request path=%q", created.RequestPath)
	}
	req.APIProtocol = consts.ProtocolAnthropic
	if _, err := svc.ModelUpdate(ctx, created.ID, req); err != nil {
		t.Fatal(err)
	}
}
