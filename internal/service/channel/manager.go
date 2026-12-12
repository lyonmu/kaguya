// Package channel coordinates bindings and durable, sequential message processing.
package channel

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/lyonmu/kaguya/internal/agent/ilink"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/ent"
	b "github.com/lyonmu/kaguya/internal/ent/kaguyachannelbinding"
	x "github.com/lyonmu/kaguya/internal/ent/kaguyachannelexchange"
	model "github.com/lyonmu/kaguya/internal/ent/kaguyamodelsinfo"
	provider "github.com/lyonmu/kaguya/internal/ent/kaguyaproviderinfo"
	wx "github.com/lyonmu/kaguya/internal/ent/kaguyawechatbinding"
	store "github.com/lyonmu/kaguya/internal/service/channelstore"
	skills "github.com/lyonmu/kaguya/internal/service/skill"
)

var (
	ErrModel    = errors.New("model unavailable")
	ErrBusy     = errors.New("channel busy")
	ErrIdentity = errors.New("account mismatch")
	ErrSession  = errors.New("binding expired")
)

type Runner interface {
	RunChannelTurn(context.Context, string) error
}
type Wechat interface {
	QR(context.Context) (ilink.QR, error)
	Scan(context.Context, string) (ilink.Scan, error)
	Poll(context.Context, string, int64) (ilink.Batch, error)
	Reply(context.Context, string, string, string) error
}
type sessionSkills struct {
	conversation string
	names        []string
	revision     int64
}
type Manager struct {
	ctx    context.Context
	cancel context.CancelFunc
	db     *ent.Client
	runner Runner
	wechat func(ilink.Credentials) (Wechat, error)
	// Administrative operations serialize instance replacement. Workers never acquire admin.
	admin  sync.Mutex
	mu     sync.Mutex
	runs   map[string]*instance
	prefs  map[string]*sessionSkills
	events []Activity
	qr     *pendingQR
	wg     sync.WaitGroup
}

func New(ctx context.Context, db *ent.Client, runner Runner) *Manager {
	root, cancel := context.WithCancel(ctx)
	return &Manager{ctx: root, cancel: cancel, db: db, runner: runner, runs: map[string]*instance{}, prefs: map[string]*sessionSkills{}, wechat: func(c ilink.Credentials) (Wechat, error) { return ilink.New(c) }}
}

func (m *Manager) Restore() error {
	rows, err := m.db.KaguyaChannelBinding.Query().All(m.ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		m.resetSkills(row.ID, row.ConversationID)
		if err = m.reconcile(m.ctx, row.ID, row.ManualPause || row.AuthExpired); err != nil {
			return err
		}
		if row.AutoConnect && !row.ManualPause && !row.AuthExpired {
			m.launch(row)
		}
	}
	return nil
}

func (m *Manager) Close() {
	m.cancel()
	m.admin.Lock()
	defer m.admin.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	m.qr = nil
	clear(m.prefs)
	clear(m.runs)
	m.mu.Unlock()
}

func (m *Manager) resetSkills(id, conversation string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prefs[id] = &sessionSkills{conversation: conversation, revision: time.Now().UnixMicro()}
}
func (m *Manager) ReadSkills(binding, id string) ([]string, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.prefs[binding]
	if p == nil || p.conversation != id {
		return nil, 0, skills.ErrScope
	}
	return slices.Clone(p.names), p.revision, nil
}
func (m *Manager) WriteSkills(binding, id string, names []string, revision int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.prefs[binding]
	if p == nil || p.conversation != id || p.revision != revision {
		return skills.ErrConflict
	}
	p.names = slices.Clone(names)
	p.revision++
	return nil
}

func (m *Manager) target(ctx context.Context, id string) (*ent.KaguyaModelsInfo, error) {
	row, err := m.db.KaguyaModelsInfo.Query().Where(model.ID(id), model.DeletedAtIsNil(), model.CapabilityToolUseEQ(consts.IsTrue), model.HasProviderWith(provider.DeletedAtIsNil())).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrModel
	}
	return row, err
}

type Change struct {
	Revision    int64  `json:"revision" binding:"required"`
	ModelID     string `json:"model_record_id"`
	Enabled     *bool  `json:"enabled"`
	AutoConnect *bool  `json:"auto_connect"`
}

func (m *Manager) binding(ctx context.Context, id string, revision int64) (*ent.KaguyaChannelBinding, error) {
	r, err := m.db.KaguyaChannelBinding.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Revision != revision {
		return nil, store.ErrStale
	}
	return r, nil
}

func (m *Manager) Change(ctx context.Context, id, op string, req Change) error {
	m.admin.Lock()
	defer m.admin.Unlock()
	row, err := m.binding(ctx, id, req.Revision)
	if err != nil {
		return err
	}
	update := m.db.KaguyaChannelBinding.UpdateOne(row).Where(b.RevisionEQ(row.Revision)).AddRevision(1)
	switch op {
	case "settings":
		if req.AutoConnect == nil {
			return store.ErrStale
		}
		if _, err = m.target(ctx, req.ModelID); err != nil {
			return err
		}
		updated, err := update.SetModelRecordID(req.ModelID).SetAutoConnect(*req.AutoConnect).Save(ctx)
		if err != nil {
			return err
		}
		if !updated.ManualPause && !updated.AuthExpired && m.state(id) == "blocked" {
			m.stop(id)
			m.launch(updated)
		}
		return nil
	case "state":
		if req.Enabled == nil {
			return store.ErrStale
		}
		if row.AuthExpired {
			return ilink.ErrExpired
		}
		if *req.Enabled {
			if _, err = m.target(ctx, row.ModelRecordID); err != nil {
				return err
			}
			if m.state(id) == "connected" || m.state(id) == "connecting" {
				return nil
			}
		}
		updated, err := update.SetManualPause(!*req.Enabled).Save(ctx)
		if err != nil {
			return err
		}
		m.stop(id)
		if err = m.reconcile(m.ctx, id, !*req.Enabled); err != nil {
			return err
		}
		if *req.Enabled {
			m.launch(updated)
		} else {
			m.record(id, "paused", "connection", "")
		}
		return nil
	case "reset", "reload":
		err = store.Transaction(ctx, m.db, func(tx *ent.Client) error {
			busy, err := tx.KaguyaChannelExchange.Query().Where(x.BindingIDEQ(id), x.StatusIn(store.Pending...)).Exist(ctx)
			if err != nil {
				return err
			}
			if busy {
				return ErrBusy
			}
			u := tx.KaguyaChannelBinding.UpdateOne(row).Where(b.RevisionEQ(row.Revision)).AddRevision(1)
			row.ConversationID, err = tx.KaguyaChannelBinding.Query().Where(b.ID(id)).Select(b.FieldConversationID).String(ctx)
			if err != nil {
				return err
			}
			if op == "reset" {
				u.SetConversationID("").AddSessionRevision(1)
				row.ConversationID = ""
			}
			return u.Exec(ctx)
		})
		if err == nil {
			m.resetSkills(id, row.ConversationID)
			m.record(id, op, "connection", "")
		}
		return err
	case "delete":
		m.stop(id)
		err = store.Transaction(ctx, m.db, func(tx *ent.Client) error {
			if err := reconcileTx(ctx, tx, id, true); err != nil {
				return err
			}
			if _, err := tx.KaguyaChannelExchange.Delete().Where(x.BindingIDEQ(id)).Exec(ctx); err != nil {
				return err
			}
			if _, err := tx.KaguyaWechatBinding.Delete().Where(wx.BindingIDEQ(id)).Exec(ctx); err != nil {
				return err
			}
			return store.Changed(tx.KaguyaChannelBinding.Delete().Where(b.ID(id), b.RevisionEQ(req.Revision)).Exec(ctx))
		})
		if err == nil {
			m.mu.Lock()
			delete(m.prefs, id)
			m.events = slices.DeleteFunc(m.events, func(a Activity) bool { return a.BindingID == id })
			if m.qr != nil && m.qr.bindingID == id {
				m.qr.cancel()
				m.qr = nil
			}
			m.mu.Unlock()
		}
		return err
	}
	return store.ErrStale
}

func (m *Manager) reconcile(ctx context.Context, id string, all bool) error {
	return store.Transaction(ctx, m.db, func(tx *ent.Client) error { return reconcileTx(ctx, tx, id, all) })
}
func reconcileTx(ctx context.Context, tx *ent.Client, id string, all bool) error {
	query := tx.KaguyaChannelExchange.Query().Where(x.BindingIDEQ(id), x.StatusIn(store.Pending...))
	if !all {
		query.Where(x.StatusIn("generating", "sending"))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return err
	}
	for _, e := range rows {
		status := "canceled"
		switch e.Status {
		case "sending":
			status = "unknown"
		case "generating":
			status = "interrupted"
		}
		if err := store.Finish(ctx, tx, e, status, status); err != nil {
			return err
		}
	}
	return nil
}
