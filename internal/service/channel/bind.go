package channel

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"github.com/lyonmu/kaguya/internal/agent/ilink"
	"github.com/lyonmu/kaguya/internal/ent"
	b "github.com/lyonmu/kaguya/internal/ent/kaguyachannelbinding"
	wx "github.com/lyonmu/kaguya/internal/ent/kaguyawechatbinding"
	"github.com/lyonmu/kaguya/internal/secret"
	store "github.com/lyonmu/kaguya/internal/service/channelstore"
)

type QRRequest struct {
	Purpose   string `json:"purpose" binding:"required,oneof=bind reauth"`
	BindingID string `json:"binding_id"`
	Revision  int64  `json:"revision"`
}
type ConfirmRequest struct {
	ModelID     string `json:"model_record_id" binding:"required"`
	AutoConnect *bool  `json:"auto_connect" binding:"required"`
}
type QRState struct {
	SID     string    `json:"session_id"`
	Payload string    `json:"qr_payload,omitempty"`
	Expires time.Time `json:"expires_at"`
	State   string    `json:"state"`
	Hint    string    `json:"account_hint,omitempty"`
	Code    string    `json:"error_code,omitempty"`
}
type pendingQR struct {
	view      QRState
	bindingID string
	revision  int64
	cancel    context.CancelFunc
	creds     ilink.Credentials
}

func (m *Manager) StartQR(ctx context.Context, req QRRequest) (QRState, error) {
	m.admin.Lock()
	defer m.admin.Unlock()
	if !secret.Enabled() {
		return QRState{}, store.ErrSecret
	}
	if req.Purpose == "reauth" {
		if _, err := m.binding(ctx, req.BindingID, req.Revision); err != nil {
			return QRState{}, err
		}
	} else {
		exists, err := m.db.KaguyaWechatBinding.Query().Exist(ctx)
		if err != nil {
			return QRState{}, err
		}
		if exists || req.BindingID != "" || req.Purpose != "bind" {
			return QRState{}, ErrBusy
		}
	}
	m.mu.Lock()
	if m.qr != nil {
		m.qr.cancel()
		m.qr = nil
	}
	m.mu.Unlock()
	client, err := m.wechat(ilink.Credentials{})
	if err != nil {
		return QRState{}, err
	}
	fetch, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	qr, err := client.QR(fetch)
	if err != nil {
		return QRState{}, err
	}
	view := QRState{SID: rand.Text(), Expires: time.Now().Add(8 * time.Minute), State: "waiting", Payload: qr.Payload}
	scan, stop := context.WithDeadline(m.ctx, view.Expires)
	p := &pendingQR{view: view, bindingID: req.BindingID, revision: req.Revision, cancel: stop}
	p.view.Payload = ""
	m.mu.Lock()
	m.qr = p
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer stop()
		for scan.Err() == nil {
			result, err := client.Scan(scan, qr.Code)
			if scan.Err() != nil {
				break
			}
			if errors.Is(err, ilink.ErrNetwork) {
				wait(scan, 2*time.Second)
				continue
			}
			m.mu.Lock()
			if m.qr != p {
				m.mu.Unlock()
				return
			}
			if err != nil {
				p.view.State = "failed"
				p.view.Code = reason(err)
				m.mu.Unlock()
				return
			}
			p.view.State = result.State
			switch result.State {
			case "expired":
				m.mu.Unlock()
				return
			case "pending_confirmation":
				p.creds = result.Credentials
				owner, _, _ := strings.Cut(result.Credentials.Owner, "@")
				hint := "****"
				if len(owner) > 4 {
					hint += owner[len(owner)-4:]
				}
				p.view.Hint = hint
				m.mu.Unlock()
				<-scan.Done()
			default:
				m.mu.Unlock()
				wait(scan, time.Second)
			}
		}
		m.mu.Lock()
		if m.qr == p && p.view.State != "committed" {
			p.view.State = "expired"
			p.creds = ilink.Credentials{}
		}
		m.mu.Unlock()
	}()
	return view, nil
}

func (m *Manager) QR(sid string) (QRState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.qr == nil || m.qr.view.SID != sid {
		return QRState{}, ErrSession
	}
	return m.qr.view, nil
}
func (m *Manager) CancelQR(sid string) {
	m.admin.Lock()
	defer m.admin.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.qr; p != nil && p.view.SID == sid && p.view.State != "committed" {
		p.cancel()
		m.qr = nil
	}
}

func (m *Manager) Confirm(ctx context.Context, sid string, req ConfirmRequest) (string, error) {
	m.admin.Lock()
	defer m.admin.Unlock()
	m.mu.Lock()
	p := m.qr
	if p == nil || p.view.SID != sid || time.Now().After(p.view.Expires) {
		m.mu.Unlock()
		return "", ErrSession
	}
	if p.view.State == "committed" {
		m.mu.Unlock()
		return p.bindingID, nil
	}
	if p.view.State != "pending_confirmation" || req.AutoConnect == nil {
		m.mu.Unlock()
		return "", ErrSession
	}
	creds, hint := p.creds, p.view.Hint
	m.mu.Unlock()
	if _, err := m.target(ctx, req.ModelID); err != nil {
		return "", err
	}
	token, err := store.Seal(creds.Token)
	if err != nil {
		return "", err
	}
	if p.bindingID != "" {
		if _, err = m.binding(ctx, p.bindingID, p.revision); err != nil {
			return "", err
		}
		old, err := m.db.KaguyaWechatBinding.Query().Where(wx.BindingIDEQ(p.bindingID)).Only(ctx)
		if err != nil {
			return "", err
		}
		if old.BotID != creds.Bot || old.OwnerID != creds.Owner {
			return "", ErrIdentity
		}
		m.stop(p.bindingID)
	}
	var row *ent.KaguyaChannelBinding
	err = store.Transaction(ctx, m.db, func(tx *ent.Client) error {
		if time.Now().After(p.view.Expires) {
			return ErrSession
		}
		if p.bindingID == "" {
			row, err = tx.KaguyaChannelBinding.Create().SetKind("wechat").SetAccountHint(hint).SetModelRecordID(req.ModelID).SetAutoConnect(*req.AutoConnect).Save(ctx)
			if err != nil {
				return err
			}
			return tx.KaguyaWechatBinding.Create().SetBindingID(row.ID).SetSlot(1).SetBotID(creds.Bot).SetOwnerID(creds.Owner).SetBotTokenEnc(token).SetBaseURL(creds.Base).SetAuthorizedAt(time.Now()).Exec(ctx)
		}
		if err := reconcileTx(ctx, tx, p.bindingID, true); err != nil {
			return err
		}
		row, err = tx.KaguyaChannelBinding.UpdateOneID(p.bindingID).Where(b.RevisionEQ(p.revision)).AddRevision(1).AddCredentialRevision(1).SetModelRecordID(req.ModelID).SetAutoConnect(*req.AutoConnect).SetManualPause(false).SetAuthExpired(false).SetLastErrorCode("").Save(ctx)
		if err != nil {
			return err
		}
		return store.Changed(tx.KaguyaWechatBinding.Update().Where(wx.BindingIDEQ(row.ID)).SetBotTokenEnc(token).SetBaseURL(creds.Base).SetAuthorizedAt(time.Now()).SetCursorEnc("").AddCursorVersion(1).ClearLastPollAt().Save(ctx))
	})
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	p.view.State = "committed"
	p.bindingID = row.ID
	p.creds = ilink.Credentials{}
	p.cancel()
	m.mu.Unlock()
	m.resetSkills(row.ID, row.ConversationID)
	m.launch(row)
	return row.ID, nil
}
