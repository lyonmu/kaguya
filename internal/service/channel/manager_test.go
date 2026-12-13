package channel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/lyonmu/kaguya/internal/agent/ilink"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/ent"
	"github.com/lyonmu/kaguya/internal/ent/migrate"
	_ "github.com/lyonmu/kaguya/internal/ent/runtime"
	"github.com/lyonmu/kaguya/internal/global"
	"github.com/lyonmu/kaguya/internal/secret"
	store "github.com/lyonmu/kaguya/internal/service/channelstore"
	_ "github.com/mattn/go-sqlite3"
)

type testID struct{ value atomic.Int64 }

func (i *testID) GenID() (int64, error) { return i.value.Add(1), nil }

type fakeWechat struct {
	db           *ent.Client
	polls        chan ilink.Batch
	calls, sends atomic.Int32
	noReceipt    bool
}

func (f *fakeWechat) QR(context.Context) (ilink.QR, error) {
	return ilink.QR{Code: "private", Payload: "qr"}, nil
}
func (f *fakeWechat) Scan(context.Context, string) (ilink.Scan, error) {
	return ilink.Scan{State: "pending_confirmation", Credentials: ilink.Credentials{Owner: "private-owner", Bot: "private-bot", Token: "private-token"}}, nil
}
func (f *fakeWechat) Poll(ctx context.Context, cursor string, _ int64) (ilink.Batch, error) {
	select {
	case <-ctx.Done():
		return ilink.Batch{}, ctx.Err()
	case batch, ok := <-f.polls:
		if !ok {
			return ilink.Batch{}, ilink.ErrExpired
		}
		return batch, nil
	}
}
func (f *fakeWechat) Reply(ctx context.Context, id, token, text string) error {
	f.sends.Add(1)
	if token != "private-context" || text != "private-answer" {
		return ilink.ErrRejected
	}
	if f.noReceipt {
		return ilink.ErrNoReceipt
	}
	return ilink.ErrUnknown
}
func (f *fakeWechat) RunChannelTurn(ctx context.Context, id string) error {
	f.calls.Add(1)
	out, err := store.Seal("private-answer")
	if err != nil {
		return err
	}
	return f.db.KaguyaChannelExchange.UpdateOneID(id).SetInputEnc("").SetOutputEnc(out).SetClientID("client-" + id).SetStatus("ready").Exec(ctx)
}

func eventually(t *testing.T, check func() bool) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition timed out")
}

func setup(t *testing.T) (*Manager, *fakeWechat, string) {
	t.Helper()
	ctx := t.Context()
	conn, err := sql.Open(dialect.SQLite, "file::memory:?_fk=1")
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	db := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, conn)))
	t.Cleanup(func() { db.Close() })
	if err = db.Schema.Create(ctx, migrate.WithForeignKeys(false)); err != nil {
		t.Fatal(err)
	}
	old := global.Id
	global.Id = &testID{}
	t.Cleanup(func() { global.Id = old })
	key, err := secret.NewKeyCipher(make([]byte, 32))
	if err != nil || secret.Activate(key) != nil {
		t.Fatal("key")
	}
	t.Cleanup(secret.Reset)
	p := db.KaguyaProviderInfo.Create().SetProviderName("model").SetAPIKey("test").SetBaseURL("https://example.com").SaveX(ctx)
	model := db.KaguyaModelsInfo.Create().SetProviderID(p.ID).SetModelName("test").SetModelID("test").SetAPIProtocol(consts.ProtocolOpenAIChat).SetRequestPath("/chat/completions").SetCapabilityToolUse(consts.IsTrue).SaveX(ctx)
	f := &fakeWechat{db: db, polls: make(chan ilink.Batch, 3)}
	m := New(ctx, db, f)
	t.Cleanup(m.Close)
	m.wechat = func(ilink.Credentials) (Wechat, error) { return f, nil }
	return m, f, model.ID
}
func bind(t *testing.T, m *Manager, model string) string {
	t.Helper()
	ctx := t.Context()
	qr, err := m.StartQR(ctx, QRRequest{Purpose: "bind"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { v, _ := m.QR(qr.SID); return v.State == "pending_confirmation" })
	auto := true
	req := ConfirmRequest{ModelID: model, AutoConnect: &auto}
	id, err := m.Confirm(ctx, qr.SID, req)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := m.Confirm(ctx, qr.SID, req); err != nil || again != id {
		t.Fatal("confirm replay", err)
	}
	return id
}

func TestReceiveOnceAndUnknownDelivery(t *testing.T) {
	m, f, model := setup(t)
	ctx := t.Context()
	id := bind(t, m, model)
	msg := ilink.Message{ID: "private-id", Token: "private-context", Text: "private-in", Created: time.Now().UnixMilli()}
	batch := ilink.Batch{Cursor: "private-cursor", Messages: []ilink.Message{msg, msg}}
	f.polls <- batch
	f.polls <- batch
	eventually(t, func() bool {
		w := m.db.KaguyaWechatBinding.Query().OnlyX(ctx)
		return w.CursorVersion == 2 && m.db.KaguyaChannelExchange.Query().OnlyX(ctx).Status == "unknown"
	})
	if f.calls.Load() != 1 || f.sends.Load() != 1 {
		t.Fatal("duplicate generation or delivery")
	}
	e := m.db.KaguyaChannelExchange.Query().OnlyX(ctx)
	if e.InputEnc != "" || e.OutputEnc != "" || m.db.KaguyaWechatReply.Query().ExistX(ctx) {
		t.Fatal("temporary data retained")
	}
	w := m.db.KaguyaWechatBinding.Query().OnlyX(ctx)
	if !secret.IsEncrypted(w.BotTokenEnc) || !secret.IsEncrypted(w.CursorEnc) {
		t.Fatal("plaintext credentials")
	}
	close(f.polls)
	eventually(t, func() bool { return m.state(id) == "session_expired" })
	status, err := m.Binding(ctx, id)
	if err != nil || status.State != "session_expired" {
		t.Fatal(status, err)
	}
	events, err := m.Activities(ctx, Filter{Failures: true})
	if err != nil || len(events.Items) != 1 || events.Items[0].Status != "session_expired" {
		t.Fatal(events, err)
	}
	uncertain, err := m.Activities(ctx, Filter{Category: "message"})
	if err != nil || len(uncertain.Items) != 1 || uncertain.Items[0].Status != "unknown" || uncertain.Items[0].Failed {
		t.Fatal(uncertain, err)
	}
	if err = m.MarkReceived(ctx, "another-binding", e.ID); err == nil {
		t.Fatal("cross-binding confirmation accepted")
	}
	for range 2 {
		if err = m.MarkReceived(ctx, id, e.ID); err != nil {
			t.Fatal(err)
		}
	}
	if updated := m.db.KaguyaChannelExchange.GetX(ctx, e.ID); updated.Status != "confirmed" || updated.SentAt != nil || updated.Attempts != 1 || f.sends.Load() != 1 || f.calls.Load() != 1 {
		t.Fatal("manual confirmation changed delivery or repeated work")
	}
	events.Items = append(events.Items, uncertain.Items...)
	raw, _ := json.Marshal([]any{status, events})
	if strings.Contains(string(raw), "private-") {
		t.Fatal("sensitive response")
	}
	if err = m.Change(ctx, id, "delete", Change{Revision: status.Revision}); err != nil {
		t.Fatal(err)
	}
	if m.db.KaguyaChannelExchange.Query().ExistX(ctx) || m.db.KaguyaWechatBinding.Query().ExistX(ctx) {
		t.Fatal("unbind retained records")
	}
}

func TestReloadResetsOnlySessionAndPauseSurvivesRestart(t *testing.T) {
	m, f, model := setup(t)
	ctx := t.Context()
	id := bind(t, m, model)
	f.polls <- ilink.Batch{Cursor: "a"}
	eventually(t, func() bool { return m.state(id) == "connected" })
	m.db.KaguyaChannelBinding.UpdateOneID(id).SetConversationID("current").ExecX(ctx)
	m.resetSkills(id, "current")
	_, rev, _ := m.ReadSkills(id, "current")
	if err := m.WriteSkills(id, "current", []string{"review"}, rev); err != nil {
		t.Fatal(err)
	}
	off := false
	if err := m.Change(ctx, id, "state", Change{Revision: 1, Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	names, old, _ := m.ReadSkills(id, "current")
	if len(names) != 1 {
		t.Fatal("pause reset preferences")
	}
	if err := m.Change(ctx, id, "reload", Change{Revision: 2}); err != nil {
		t.Fatal(err)
	}
	names, _, err := m.ReadSkills(id, "current")
	if err != nil || len(names) != 0 || m.WriteSkills(id, "current", []string{"review"}, old) == nil {
		t.Fatal("reload failed")
	}
	if err = m.Change(ctx, id, "reset", Change{Revision: 2}); !errors.Is(err, store.ErrStale) {
		t.Fatal("stale request")
	}
	if err = m.Change(ctx, id, "reset", Change{Revision: 3}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = m.ReadSkills(id, "current"); err == nil {
		t.Fatal("old session retained")
	}
	m.Close()
	next := New(ctx, m.db, f)
	defer next.Close()
	if err = next.Restore(); err != nil || next.state(id) != "paused" {
		t.Fatal("restarted paused binding")
	}
}

func TestCursorConflictRollsBackReceiptAndRestartNeverReplays(t *testing.T) {
	m, f, model := setup(t)
	ctx := t.Context()
	id := bind(t, m, model)
	f.polls <- ilink.Batch{Cursor: "one"}
	eventually(t, func() bool { return m.state(id) == "connected" })
	m.stop(id)
	row := m.db.KaguyaChannelBinding.GetX(ctx, id)
	w := m.db.KaguyaWechatBinding.Query().OnlyX(ctx)
	r := &instance{Manager: m, id: id, ctx: ctx, generation: row.Generation, credential: row.CredentialRevision}
	msg := ilink.Message{ID: "first", Token: "token", Text: "body", Created: time.Now().UnixMilli()}
	batch := ilink.Batch{Cursor: "two", Messages: []ilink.Message{msg}}
	w.CursorVersion--
	if err := r.accept(w, batch, row.SessionRevision); !errors.Is(err, store.ErrStale) {
		t.Fatal("old cursor accepted", err)
	}
	if m.db.KaguyaChannelExchange.Query().ExistX(ctx) || m.db.KaguyaWechatReply.Query().ExistX(ctx) {
		t.Fatal("partial receipt")
	}
	w.CursorVersion++
	if err := r.accept(w, batch, row.SessionRevision); err != nil {
		t.Fatal(err)
	}
	if err := m.MarkReceived(ctx, id, m.db.KaguyaChannelExchange.Query().OnlyX(ctx).ID); err == nil {
		t.Fatal("pending message marked received")
	}
	if err := m.Change(ctx, id, "reset", Change{Revision: row.Revision}); !errors.Is(err, ErrBusy) {
		t.Fatal("reset with pending message", err)
	}
	e := m.db.KaguyaChannelExchange.Query().OnlyX(ctx)
	m.db.KaguyaChannelExchange.UpdateOne(e).SetStatus("sending").ExecX(ctx)
	m.db.KaguyaChannelBinding.UpdateOne(row).SetAutoConnect(false).ExecX(ctx)
	next := New(ctx, m.db, f)
	defer next.Close()
	if err := next.Restore(); err != nil {
		t.Fatal(err)
	}
	if m.db.KaguyaChannelExchange.GetX(ctx, e.ID).Status != "unknown" || m.db.KaguyaWechatReply.Query().ExistX(ctx) || f.calls.Load() != 0 || f.sends.Load() != 0 {
		t.Fatal("replayed ambiguous delivery")
	}
}

func TestCancelQRAndReauthIdentity(t *testing.T) {
	m, _, model := setup(t)
	ctx := t.Context()
	qr, err := m.StartQR(ctx, QRRequest{Purpose: "bind"})
	if err != nil {
		t.Fatal(err)
	}
	m.CancelQR(qr.SID)
	auto := true
	req := ConfirmRequest{ModelID: model, AutoConnect: &auto}
	if _, err = m.Confirm(ctx, qr.SID, req); !errors.Is(err, ErrSession) {
		t.Fatal("canceled QR accepted", err)
	}
	id := bind(t, m, model)
	qr, err = m.StartQR(ctx, QRRequest{Purpose: "reauth", BindingID: id, Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { v, _ := m.QR(qr.SID); return v.State == "pending_confirmation" })
	m.mu.Lock()
	m.qr.creds.Owner = "somebody-else"
	m.mu.Unlock()
	if _, err = m.Confirm(ctx, qr.SID, req); !errors.Is(err, ErrIdentity) {
		t.Fatal("account changed", err)
	}
	if m.db.KaguyaWechatBinding.Query().OnlyX(ctx).OwnerID != "private-owner" {
		t.Fatal("prior credentials overwritten")
	}
}

func TestNoReceiptNeverResends(t *testing.T) {
	m, f, model := setup(t)
	f.noReceipt = true
	id := bind(t, m, model)
	msg := ilink.Message{ID: "weather", Token: "private-context", Text: "weather", Created: time.Now().UnixMilli()}
	f.polls <- ilink.Batch{Cursor: "one", Messages: []ilink.Message{msg}}
	f.polls <- ilink.Batch{Cursor: "two", Messages: []ilink.Message{msg}}
	ctx := t.Context()
	eventually(t, func() bool {
		return m.db.KaguyaWechatBinding.Query().OnlyX(ctx).CursorVersion == 2 && m.db.KaguyaChannelExchange.Query().OnlyX(ctx).Status == "submitted"
	})
	m.stop(id)
	e := m.db.KaguyaChannelExchange.Query().OnlyX(ctx)
	if f.calls.Load() != 1 || f.sends.Load() != 1 || e.Attempts != 1 || e.OutputEnc != "" || m.db.KaguyaWechatReply.Query().ExistX(ctx) {
		t.Fatal("missing receipt retried or retained transient reply")
	}
	events, err := m.Activities(ctx, Filter{Category: "message"})
	if err != nil || len(events.Items) != 1 || events.Items[0].Failed || events.Items[0].Status != "submitted" {
		t.Fatal(events, err)
	}
}
