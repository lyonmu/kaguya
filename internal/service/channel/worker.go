package channel

import (
	"context"
	"errors"
	"time"

	"github.com/lyonmu/kaguya/internal/agent/ilink"
	"github.com/lyonmu/kaguya/internal/ent"
	b "github.com/lyonmu/kaguya/internal/ent/kaguyachannelbinding"
	x "github.com/lyonmu/kaguya/internal/ent/kaguyachannelexchange"
	wx "github.com/lyonmu/kaguya/internal/ent/kaguyawechatbinding"
	reply "github.com/lyonmu/kaguya/internal/ent/kaguyawechatreply"
	store "github.com/lyonmu/kaguya/internal/service/channelstore"
)

type instance struct {
	*Manager
	ctx                    context.Context
	cancel                 context.CancelFunc
	done                   chan struct{}
	wake                   chan struct{}
	id                     string
	generation, credential int64
	client                 Wechat
	state, code            string
}

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (m *Manager) state(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.runs[id]; r != nil {
		return r.state
	}
	return "paused"
}
func (r *instance) set(state, code string) {
	r.mu.Lock()
	changed := r.state != state || r.code != code
	r.state, r.code = state, code
	r.mu.Unlock()
	if changed {
		r.record(r.id, state, "connection", code)
	}
}
func (m *Manager) stop(id string) {
	m.mu.Lock()
	r := m.runs[id]
	delete(m.runs, id)
	m.mu.Unlock()
	if r != nil {
		r.cancel()
		<-r.done
	}
}
func (m *Manager) launch(row *ent.KaguyaChannelBinding) {
	ctx, cancel := context.WithCancel(m.ctx)
	r := &instance{Manager: m, id: row.ID, ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), generation: row.Generation + 1, credential: row.CredentialRevision}
	m.mu.Lock()
	m.runs[row.ID] = r
	m.mu.Unlock()
	r.set("connecting", "")
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(r.done)
		defer cancel()
		err := r.run(row)
		if err == nil || m.ctx.Err() != nil {
			return
		}
		state, code := "blocked", reason(err)
		expired := errors.Is(err, ilink.ErrExpired)
		if expired {
			state = "session_expired"
		}
		// Old credentials must never claim an outstanding job after a restart.
		if expired {
			if updateErr := store.Changed(m.db.KaguyaChannelBinding.Update().Where(b.ID(r.id), b.GenerationEQ(r.generation)).SetAuthExpired(true).SetLastErrorCode(code).Save(m.ctx)); updateErr != nil {
				code = "storage"
			}
		}
		if cleanupErr := m.reconcile(m.ctx, r.id, expired || errors.Is(err, ErrModel)); cleanupErr != nil {
			code = "storage"
		}
		r.set(state, code)
	}()
}

func (r *instance) run(row *ent.KaguyaChannelBinding) error {
	ctx := r.ctx
	if _, err := r.target(ctx, row.ModelRecordID); err != nil {
		return err
	}
	w, err := r.db.KaguyaWechatBinding.Query().Where(wx.BindingIDEQ(row.ID)).Only(ctx)
	if err != nil {
		return err
	}
	token, err := store.Open(w.BotTokenEnc)
	if err != nil {
		return err
	}
	var cursor string
	if w.CursorEnc != "" {
		cursor, err = store.Open(w.CursorEnc)
		if err != nil {
			return err
		}
	}
	r.client, err = r.wechat(ilink.Credentials{Bot: w.BotID, Owner: w.OwnerID, Token: token, Base: w.BaseURL})
	if err != nil {
		return err
	}
	err = store.Transaction(ctx, r.db, func(tx *ent.Client) error {
		if err := store.Changed(tx.KaguyaChannelBinding.Update().Where(b.ID(row.ID), b.GenerationEQ(row.Generation), b.CredentialRevisionEQ(r.credential), b.ManualPause(false), b.AuthExpired(false)).SetGeneration(r.generation).Save(ctx)); err != nil {
			return err
		}
		_, err := tx.KaguyaChannelExchange.Update().Where(x.BindingIDEQ(row.ID), x.CredentialRevisionEQ(r.credential), x.SessionRevisionEQ(row.SessionRevision), x.StatusIn("accepted", "ready")).SetGeneration(r.generation).Save(ctx)
		return err
	})
	if err != nil {
		return err
	}
	results := make(chan error, 2)
	go func() { results <- r.listen(w, cursor) }()
	go func() { results <- r.consume() }()
	first := <-results
	r.cancel()
	second := <-results
	if errors.Is(second, ilink.ErrExpired) {
		return second
	}
	return first
}

func (r *instance) listen(w *ent.KaguyaWechatBinding, cursor string) error {
	var timeout int64 = 35000
	delay := time.Second
	last := time.Now()
	for r.ctx.Err() == nil {
		snapshot, err := r.db.KaguyaChannelBinding.Get(r.ctx, r.id)
		if err != nil {
			return err
		}
		batch, err := r.client.Poll(r.ctx, cursor, timeout)
		if r.ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ilink.ErrExpired) || errors.Is(err, ilink.ErrHost) {
			return err
		}
		if err != nil || batch.Synthetic {
			if err != nil || time.Since(last) > 2*time.Duration(timeout)*time.Millisecond {
				r.set("reconnecting", "network")
			}
			wait(r.ctx, delay)
			delay = min(delay*2, 30*time.Second)
			continue
		}
		row, err := r.db.KaguyaChannelBinding.Get(r.ctx, r.id)
		if err != nil {
			return err
		}
		if _, err = r.target(r.ctx, row.ModelRecordID); err != nil {
			return err
		}
		if row.SessionRevision != snapshot.SessionRevision {
			continue
		}
		if len(batch.Messages) > 100 {
			return ErrBusy
		}
		if err = r.accept(w, batch, row.SessionRevision); err != nil {
			if errors.Is(err, store.ErrSecret) || errors.Is(err, ErrModel) {
				return err
			}
			r.set("reconnecting", reason(err))
			wait(r.ctx, delay)
			delay = min(delay*2, 30*time.Second)
			continue
		}
		w.CursorVersion++
		if batch.Cursor != "" {
			cursor = batch.Cursor
		}
		if batch.Timeout > 0 {
			timeout = batch.Timeout
		}
		delay = time.Second
		last = time.Now()
		if batch.Ignored > 0 {
			r.record(r.id, "ignored", "message", "")
		}
		if len(batch.Messages) > 0 {
			select {
			case r.wake <- struct{}{}:
			default:
			}
		}
		if batch.Cursor == "" && len(batch.Messages)+batch.Ignored > 0 {
			r.set("reconnecting", "missing_cursor")
			wait(r.ctx, 3*time.Second)
		} else {
			r.set("connected", "")
			wait(r.ctx, 150*time.Millisecond)
		}
	}
	return nil
}

func (r *instance) accept(w *ent.KaguyaWechatBinding, batch ilink.Batch, session int64) error {
	ctx := r.ctx
	return store.Transaction(ctx, r.db, func(tx *ent.Client) error {
		row, err := tx.KaguyaChannelBinding.Query().Where(b.ID(r.id), b.GenerationEQ(r.generation), b.CredentialRevisionEQ(r.credential), b.SessionRevisionEQ(session), b.ManualPause(false), b.AuthExpired(false)).Only(ctx)
		if err != nil {
			return err
		}
		now := time.Now()
		if len(batch.Messages) > 0 {
			n, err := tx.KaguyaChannelExchange.Query().Where(x.BindingIDEQ(r.id), x.StatusIn(store.Pending...)).Count(ctx)
			if err != nil {
				return err
			}
			for _, msg := range batch.Messages {
				seen, err := tx.KaguyaChannelExchange.Query().Where(x.BindingIDEQ(r.id), x.PeerKeyEQ("owner"), x.ExternalIDEQ(msg.ID)).Exist(ctx)
				if err != nil {
					return err
				}
				if seen {
					continue
				}
				row.NextOrdinal++
				created := time.UnixMilli(msg.Created)
				create := tx.KaguyaChannelExchange.Create().SetBindingID(r.id).SetPeerKey("owner").SetExternalID(msg.ID).SetOrdinal(row.NextOrdinal).SetGeneration(r.generation).SetCredentialRevision(r.credential).SetSessionRevision(row.SessionRevision).SetModelRecordID(row.ModelRecordID).SetReceivedAt(now).SetExpiresAt(created.Add(10 * time.Minute))
				if msg.Created < w.AuthorizedAt.UnixMilli() || created.Before(now.Add(-10*time.Minute)) || created.After(now.Add(time.Minute)) {
					if err = create.SetStatus("expired").SetReasonCode("expired").Exec(ctx); err != nil {
						return err
					}
					continue
				}
				n++
				if n > 100 {
					return ErrBusy
				}
				input, err := store.Seal(msg.Text)
				if err != nil {
					return err
				}
				token, err := store.Seal(msg.Token)
				if err != nil {
					return err
				}
				e, err := create.SetInputEnc(input).Save(ctx)
				if err != nil {
					return err
				}
				if err = tx.KaguyaWechatReply.Create().SetExchangeID(e.ID).SetContextTokenEnc(token).Exec(ctx); err != nil {
					return err
				}
			}
			if err = tx.KaguyaChannelBinding.UpdateOne(row).SetNextOrdinal(row.NextOrdinal).Exec(ctx); err != nil {
				return err
			}
		}
		u := tx.KaguyaWechatBinding.Update().Where(wx.ID(w.ID), wx.CursorVersionEQ(w.CursorVersion)).AddCursorVersion(1).SetLastPollAt(now)
		if batch.Cursor != "" {
			enc, err := store.Seal(batch.Cursor)
			if err != nil {
				return err
			}
			u.SetCursorEnc(enc)
		}
		return store.Changed(u.Save(ctx))
	})
}

func (m *Manager) ensureSkills(row *ent.KaguyaChannelBinding) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.prefs[row.ID]; p == nil || p.conversation != row.ConversationID {
		m.prefs[row.ID] = &sessionSkills{conversation: row.ConversationID, revision: time.Now().UnixMicro()}
	}
}

func (r *instance) finish(e *ent.KaguyaChannelExchange, status, code string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), 5*time.Second)
	defer cancel()
	// A transient storage failure may retry the receipt, never the network send.
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			wait(ctx, time.Duration(attempt)*100*time.Millisecond)
		}
		err = store.Transaction(ctx, r.db, func(tx *ent.Client) error { return store.Finish(ctx, tx, e, status, code) })
		if err == nil || errors.Is(err, store.ErrStale) || ctx.Err() != nil {
			break
		}
	}
	return err
}

func (r *instance) consume() error {
	ctx := r.ctx
	for ctx.Err() == nil {
		e, err := r.db.KaguyaChannelExchange.Query().Where(x.BindingIDEQ(r.id), x.GenerationEQ(r.generation), x.CredentialRevisionEQ(r.credential), x.StatusIn("accepted", "ready")).Order(ent.Asc(x.FieldOrdinal)).First(ctx)
		if ent.IsNotFound(err) {
			select {
			case <-ctx.Done():
				return nil
			case <-r.wake:
			case <-time.After(3 * time.Second):
			}
			continue
		}
		if err != nil {
			return err
		}
		if time.Now().After(e.ExpiresAt) {
			if err = r.finish(e, "expired", "expired"); err != nil {
				return err
			}
			continue
		}
		if e.Status == "ready" {
			if err = r.send(e); err != nil {
				return err
			}
			continue
		}
		row, err := r.db.KaguyaChannelBinding.Get(ctx, r.id)
		if err != nil {
			return err
		}
		if row.ManualPause || row.AuthExpired || row.Generation != r.generation || row.SessionRevision != e.SessionRevision {
			return store.ErrStale
		}
		r.ensureSkills(row)
		if _, err = r.target(ctx, e.ModelRecordID); err != nil {
			if !errors.Is(err, ErrModel) {
				return err
			}
			if err = r.finish(e, "failed", "model"); err != nil {
				return err
			}
			if e.ModelRecordID == row.ModelRecordID {
				return ErrModel
			}
			continue
		}
		runErr := r.runner.RunChannelTurn(ctx, e.ID)
		if ctx.Err() != nil {
			return nil
		}
		current, err := r.db.KaguyaChannelExchange.Get(ctx, e.ID)
		if err != nil {
			return err
		}
		if current.ConversationID != "" && row.ConversationID == "" {
			row.ConversationID = current.ConversationID
			r.ensureSkills(row)
		}
		if current.Status == "generating" || current.Status == "accepted" {
			if err = r.finish(current, "failed", "generation"); err != nil {
				return err
			}
			if errors.Is(runErr, store.ErrSecret) {
				return runErr
			}
		}
	}
	return nil
}

func (r *instance) send(e *ent.KaguyaChannelExchange) error {
	ctx := r.ctx
	dest, err := r.db.KaguyaWechatReply.Query().Where(reply.ExchangeIDEQ(e.ID)).Only(ctx)
	if err != nil {
		return err
	}
	token, err := store.Open(dest.ContextTokenEnc)
	if err != nil {
		return err
	}
	text, err := store.Open(e.OutputEnc)
	if err != nil {
		return err
	}
	if e.PeerKey != "owner" {
		return ErrIdentity
	}
	for e.Attempts < 3 {
		if time.Now().After(e.ExpiresAt) {
			return r.finish(e, "expired", "expired")
		}
		if err = store.Changed(r.db.KaguyaChannelExchange.Update().Where(x.ID(e.ID), x.StatusEQ(e.Status), x.GenerationEQ(r.generation), x.AttemptsEQ(e.Attempts)).SetStatus("sending").AddAttempts(1).Save(ctx)); err != nil {
			return err
		}
		e.Attempts++
		e.Status = "sending"
		err = r.client.Reply(ctx, e.ClientID, token, text)
		switch {
		case err == nil:
			return r.finish(e, "sent", "")
		case errors.Is(err, ilink.ErrNoReceipt):
			return r.finish(e, "submitted", "no_receipt")
		case errors.Is(err, ilink.ErrExpired):
			if finishErr := r.finish(e, "send_failed", "session_expired"); finishErr != nil {
				return errors.Join(err, finishErr)
			}
			return err
		case errors.Is(err, ilink.ErrUnsent):
			if e.Attempts < 3 && ctx.Err() == nil {
				wait(ctx, time.Duration(e.Attempts)*time.Second)
				continue
			}
			return r.finish(e, "send_failed", "network")
		case errors.Is(err, ilink.ErrRejected):
			return r.finish(e, "send_failed", "rejected")
		default:
			return r.finish(e, "unknown", "unknown")
		}
	}
	return store.ErrStale
}
