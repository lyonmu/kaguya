// Package channelstore owns transactional transitions shared by the chat and channel workers.
package channelstore

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lyonmu/kaguya/internal/ent"
	b "github.com/lyonmu/kaguya/internal/ent/kaguyachannelbinding"
	x "github.com/lyonmu/kaguya/internal/ent/kaguyachannelexchange"
	reply "github.com/lyonmu/kaguya/internal/ent/kaguyawechatreply"
	"github.com/lyonmu/kaguya/internal/secret"
)

var ErrStale = errors.New("channel state changed")
var ErrSecret = errors.New("channel encryption unavailable")
var Pending = []string{"accepted", "generating", "ready", "sending"}

func Seal(value string) (string, error) {
	if value == "" || !secret.Enabled() {
		return "", ErrSecret
	}
	out, err := secret.Encrypt("channel:" + value)
	if err != nil || !secret.IsEncrypted(out) {
		return "", ErrSecret
	}
	return out, nil
}
func Open(value string) (string, error) {
	if !secret.Enabled() || !secret.IsEncrypted(value) {
		return "", ErrSecret
	}
	out, err := secret.Decrypt(value)
	if err != nil || !strings.HasPrefix(out, "channel:") {
		return "", ErrSecret
	}
	return strings.TrimPrefix(out, "channel:"), nil
}

func Transaction(ctx context.Context, client *ent.Client, fn func(*ent.Client) error) error {
	tx, err := client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx.Client()); err != nil {
		return err
	}
	return tx.Commit()
}

func Changed(n int, err error) error {
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrStale
	}
	return nil
}

// Finish is always called within a transaction. Keep only metadata and the deduplication key.
func Finish(ctx context.Context, db *ent.Client, e *ent.KaguyaChannelExchange, status, reason string) error {
	update := db.KaguyaChannelExchange.Update().Where(x.ID(e.ID), x.StatusEQ(e.Status), x.GenerationEQ(e.Generation)).
		SetStatus(status).SetReasonCode(reason).SetOutputEnc("").SetInputEnc("")
	if status == "sent" {
		update.SetSentAt(time.Now())
	}
	if err := Changed(update.Save(ctx)); err != nil {
		return err
	}
	if _, err := db.KaguyaWechatReply.Delete().Where(reply.ExchangeIDEQ(e.ID)).Exec(ctx); err != nil {
		return err
	}
	if e.TurnID != "" {
		return db.KaguyaChatTurn.UpdateOneID(e.TurnID).SetChannelDelivery(status).Exec(ctx)
	}
	return nil
}

func Ready(ctx context.Context, db *ent.Client, id, turnID, text string) error {
	e, err := db.KaguyaChannelExchange.Query().Where(x.ID(id), x.TurnIDEQ(turnID), x.StatusEQ("generating")).Only(ctx)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return Finish(ctx, db, e, "send_failed", "empty_answer")
	}
	if time.Now().After(e.ExpiresAt) {
		return Finish(ctx, db, e, "expired", "expired")
	}
	const suffix = "…（完整回答见 Kaguya）"
	if len(text) > 2000 {
		end := 2000 - len(suffix)
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end] + suffix
	}
	enc, err := Seal(text)
	if err != nil {
		return err
	}
	if err = Changed(db.KaguyaChannelExchange.Update().Where(x.ID(id), x.StatusEQ("generating"), x.GenerationEQ(e.Generation)).SetStatus("ready").SetClientID("kaguya-" + e.ID).SetOutputEnc(enc).Save(ctx)); err != nil {
		return err
	}
	return db.KaguyaChatTurn.UpdateOneID(turnID).SetChannelDelivery("ready").Exec(ctx)
}

func Detach(ctx context.Context, db *ent.Client, id string) error {
	binding, err := db.KaguyaChannelBinding.Query().Where(b.ConversationIDEQ(id)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	busy, err := db.KaguyaChannelExchange.Query().Where(x.BindingIDEQ(binding.ID), x.StatusIn(Pending...)).Exist(ctx)
	if err != nil {
		return err
	}
	if busy {
		return ErrStale
	}
	return db.KaguyaChannelBinding.UpdateOne(binding).SetConversationID("").AddSessionRevision(1).AddRevision(1).Exec(ctx)
}
