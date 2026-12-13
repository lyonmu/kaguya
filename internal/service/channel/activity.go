package channel

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lyonmu/kaguya/internal/agent/ilink"
	"github.com/lyonmu/kaguya/internal/ent"
	x "github.com/lyonmu/kaguya/internal/ent/kaguyachannelexchange"
	turn "github.com/lyonmu/kaguya/internal/ent/kaguyachatturn"
	wx "github.com/lyonmu/kaguya/internal/ent/kaguyawechatbinding"
	store "github.com/lyonmu/kaguya/internal/service/channelstore"
)

func reason(err error) string {
	switch {
	case errors.Is(err, ErrModel):
		return "model"
	case errors.Is(err, ErrBusy):
		return "queue"
	case errors.Is(err, store.ErrSecret):
		return "secret"
	case errors.Is(err, ilink.ErrHost):
		return "host"
	case errors.Is(err, ilink.ErrExpired):
		return "session_expired"
	case errors.Is(err, ilink.ErrProtocol):
		return "protocol"
	case errors.Is(err, ilink.ErrNetwork):
		return "network"
	}
	return "storage"
}

type Descriptor struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
}
type Catalog struct {
	Items []Descriptor `json:"items"`
}

func Channels() Catalog { return Catalog{[]Descriptor{{"wechat", "微信", "iLink"}}} }

type Binding struct {
	BindingID      string     `json:"binding_id"`
	Kind           string     `json:"kind"`
	Account        string     `json:"account_hint"`
	ModelID        string     `json:"model_record_id"`
	ModelName      string     `json:"model_name"`
	Revision       int64      `json:"revision"`
	AutoConnect    bool       `json:"auto_connect"`
	Permission     string     `json:"permission_mode"`
	ConversationID *string    `json:"conversation_id"`
	State          string     `json:"state"`
	Error          string     `json:"last_error_code,omitempty"`
	Pending        int        `json:"pending_count"`
	LastPoll       *time.Time `json:"last_poll_at"`
}
type Bindings struct {
	Items []Binding `json:"items"`
}

func (m *Manager) Bindings(ctx context.Context, kind string) (Bindings, error) {
	out := Bindings{Items: []Binding{}}
	rows, err := m.db.KaguyaChannelBinding.Query().All(ctx)
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		if kind != "" && row.Kind != kind {
			continue
		}
		item, err := m.describe(ctx, row)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}
func (m *Manager) Binding(ctx context.Context, id string) (Binding, error) {
	row, err := m.db.KaguyaChannelBinding.Get(ctx, id)
	if err != nil {
		return Binding{}, err
	}
	return m.describe(ctx, row)
}
func (m *Manager) describe(ctx context.Context, row *ent.KaguyaChannelBinding) (Binding, error) {
	item := Binding{BindingID: row.ID, Kind: row.Kind, Account: row.AccountHint, ModelID: row.ModelRecordID, Revision: row.Revision, AutoConnect: row.AutoConnect, Permission: "full_access", State: "paused"}
	if row.ConversationID != "" {
		item.ConversationID = &row.ConversationID
	}
	m.mu.Lock()
	if r := m.runs[row.ID]; r != nil {
		item.State = r.state
		item.Error = r.code
	}
	m.mu.Unlock()
	target, err := m.target(ctx, row.ModelRecordID)
	if err == nil {
		item.ModelName = target.ModelName
	} else if errors.Is(err, ErrModel) {
		item.State = "blocked"
		item.Error = "model"
	} else {
		return item, err
	}
	if row.AuthExpired {
		item.State = "session_expired"
		item.Error = "session_expired"
	}
	item.Pending, err = m.db.KaguyaChannelExchange.Query().Where(x.BindingIDEQ(row.ID), x.StatusIn(store.Pending...)).Count(ctx)
	if err != nil {
		return item, err
	}
	if row.Kind == "wechat" {
		w, err := m.db.KaguyaWechatBinding.Query().Where(wx.BindingIDEQ(row.ID)).Select(wx.FieldLastPollAt).Only(ctx)
		if err != nil {
			return item, err
		}
		item.LastPoll = w.LastPollAt
	}
	return item, nil
}

type Activity struct {
	ID             string    `json:"id"`
	BindingID      string    `json:"binding_id"`
	Kind           string    `json:"kind"`
	Category       string    `json:"category"`
	Status         string    `json:"status"`
	Reason         string    `json:"reason_code,omitempty"`
	Failed         bool      `json:"failed"`
	At             time.Time `json:"at"`
	ConversationID string    `json:"conversation_id,omitempty"`
	TurnID         string    `json:"turn_id,omitempty"`
	ModelName      string    `json:"model_name,omitempty"`
	Duration       int64     `json:"duration_ms"`
	Tools          int64     `json:"tool_calls"`
}
type Filter struct {
	Kind      string `form:"kind"`
	BindingID string `form:"binding_id"`
	Category  string `form:"category" binding:"omitempty,oneof=message connection"`
	Failures  bool   `form:"failures_only"`
	Before    string `form:"before"`
	Limit     int    `form:"limit" binding:"min=0,max=100"`
}
type Activities struct {
	Items []Activity `json:"items"`
	Next  string     `json:"next_cursor,omitempty"`
}

func (m *Manager) record(id, status, category, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, Activity{ID: rand.Text(), BindingID: id, Kind: "wechat", Category: category, Status: status, Reason: code, Failed: code != "", At: time.Now()})
	if len(m.events) > 100 {
		m.events = m.events[1:]
	}
}
func (m *Manager) Activities(ctx context.Context, q Filter) (Activities, error) {
	out := Activities{Items: []Activity{}}
	if q.Kind != "" && q.Kind != "wechat" {
		return out, nil
	}
	m.mu.Lock()
	all := slices.Clone(m.events)
	m.mu.Unlock()
	query := m.db.KaguyaChannelExchange.Query()
	if q.BindingID != "" {
		query.Where(x.BindingIDEQ(q.BindingID))
	}
	rows, err := query.Select(x.FieldID, x.FieldBindingID, x.FieldStatus, x.FieldReasonCode, x.FieldReceivedAt, x.FieldTurnID, x.FieldConversationID).Order(ent.Desc(x.FieldReceivedAt), ent.Desc(x.FieldID)).Limit(100).All(ctx)
	if err != nil {
		return out, err
	}
	for _, e := range rows {
		all = append(all, Activity{ID: e.ID, BindingID: e.BindingID, Kind: "wechat", Category: "message", Status: e.Status, Reason: e.ReasonCode, Failed: slices.Contains([]string{"send_failed", "interrupted", "expired", "failed"}, e.Status), At: e.ReceivedAt, TurnID: e.TurnID, ConversationID: e.ConversationID})
	}
	slices.SortFunc(all, func(a, b Activity) int {
		if c := b.At.Compare(a.At); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	if q.Limit == 0 {
		q.Limit = 20
	}
	ids := []string{}
	for _, a := range all[:min(100, len(all))] {
		if q.Before != "" {
			if a.ID == q.Before {
				q.Before = ""
			}
			continue
		}
		if q.BindingID != "" && q.BindingID != a.BindingID || q.Category != "" && a.Category != q.Category || q.Failures && !a.Failed {
			continue
		}
		if len(out.Items) == q.Limit {
			out.Next = out.Items[q.Limit-1].ID
			break
		}
		out.Items = append(out.Items, a)
		if a.TurnID != "" {
			ids = append(ids, a.TurnID)
		}
	}
	if len(ids) > 0 {
		turns, err := m.db.KaguyaChatTurn.Query().Where(turn.IDIn(ids...)).Select(turn.FieldID, turn.FieldModelName, turn.FieldDurationMs, turn.FieldToolCalls).All(ctx)
		if err != nil {
			return out, err
		}
		for _, t := range turns {
			for i, a := range out.Items {
				if a.TurnID == t.ID {
					out.Items[i].ModelName = t.ModelName
					out.Items[i].Duration = t.DurationMs
					out.Items[i].Tools = t.ToolCalls
				}
			}
		}
	}
	return out, nil
}

// MarkReceived records the owner's observation, not a protocol receipt.
// It never writes sent_at, changes attempts or requeues a message.
func (m *Manager) MarkReceived(ctx context.Context, bindingID, exchangeID string) error {
	return store.Transaction(ctx, m.db, func(tx *ent.Client) error {
		e, err := tx.KaguyaChannelExchange.Query().Where(x.ID(exchangeID), x.BindingIDEQ(bindingID), x.StatusIn("submitted", "unknown", "confirmed")).Only(ctx)
		if err != nil {
			return err
		}
		if e.Status == "confirmed" {
			return nil
		}
		return store.Finish(ctx, tx, e, "confirmed", "user_confirmed")
	})
}
