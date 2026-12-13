package agent

import (
	"context"
	"strings"
	"time"

	"charm.land/fantasy"
	"github.com/lyonmu/kaguya/internal/db"
	dto "github.com/lyonmu/kaguya/internal/dto/chat"
	"github.com/lyonmu/kaguya/internal/ent"
	b "github.com/lyonmu/kaguya/internal/ent/kaguyachannelbinding"
	x "github.com/lyonmu/kaguya/internal/ent/kaguyachannelexchange"
	conv "github.com/lyonmu/kaguya/internal/ent/kaguyaconversation"
	store "github.com/lyonmu/kaguya/internal/service/channelstore"
)

// Only the final, normally completed model step can produce a channel reply.
// AgentResult.Response may fall back to an earlier step, and Content.Text()
// takes the first text block. Neither is safe for a progress + answer turn.
func finalChannelText(steps []fantasy.StepResult) string {
	if len(steps) == 0 {
		return ""
	}
	last := steps[len(steps)-1]
	if last.FinishReason != fantasy.FinishReasonStop {
		return ""
	}
	for i := len(last.Content) - 1; i >= 0; i-- {
		part := last.Content[i]
		if _, tool := fantasy.AsContentType[fantasy.ToolCallContent](part); tool {
			return ""
		}
		if block, ok := fantasy.AsContentType[fantasy.TextContent](part); ok && strings.TrimSpace(block.Text) != "" {
			return block.Text
		}
	}
	return ""
}

type channelJob struct {
	binding  *ent.KaguyaChannelBinding
	exchange *ent.KaguyaChannelExchange
}

// RunChannelTurn accepts only a server-owned inbox ID. The worker, not an HTTP connection,
// owns cancellation and consumes frames. Delivery reads only the committed final response.
func (s *AgentSvc) RunChannelTurn(ctx context.Context, id string) error {
	e, err := db.EntClient.KaguyaChannelExchange.Query().Where(x.ID(id), x.StatusEQ("accepted")).Only(ctx)
	if err != nil {
		return err
	}
	binding, err := db.EntClient.KaguyaChannelBinding.Query().Where(b.ID(e.BindingID), b.GenerationEQ(e.Generation), b.SessionRevisionEQ(e.SessionRevision), b.CredentialRevisionEQ(e.CredentialRevision), b.ManualPause(false), b.AuthExpired(false)).Only(ctx)
	if err != nil {
		return err
	}
	text, err := store.Open(e.InputEnc)
	if err != nil {
		return err
	}
	frames := make(chan *dto.ChatResp)
	go s.runChat(ctx, frames, &dto.ChatReq{ID: binding.ConversationID, ModelID: e.ModelRecordID, PermissionMode: "full_access", Messages: text}, &channelJob{binding, e})
	var done bool
	for frame := range frames {
		if frame.Err != nil {
			err = frame.Err
		}
		if frame.Chat.Flag == dto.ChatFlagDone {
			done = true
		}
	}
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	return context.Canceled
}

func (job *channelJob) begin(ctx context.Context, start turnStart) (turn *ent.KaguyaChatTurn, err error) {
	if job == nil {
		return beginTurn(ctx, start)
	}
	bind, e := job.binding, job.exchange
	err = store.Transaction(ctx, db.EntClient, func(db *ent.Client) error {
		if bind.ConversationID == "" {
			title := "微信对话 · " + time.Now().Format("01-02 15:04")
			err := db.KaguyaConversation.Create().SetID(start.ConversationID).SetSource(conv.SourceChannel).SetChannelKind(bind.Kind).
				SetChannelBindingID(bind.ID).SetTitle(title).SetPermissionMode(conv.PermissionModeFullAccess).SetInstructionsFormat(conv.InstructionsFormatSplit).
				SetMemoryMode(conv.MemoryModeOff).SetModelID(start.ModelID).SetModelName(start.ModelName).SetLastMessageAt(start.StartedAt).Exec(ctx)
			if err != nil {
				return err
			}
		}
		if err := store.Changed(db.KaguyaChannelBinding.Update().Where(b.ID(bind.ID), b.GenerationEQ(e.Generation), b.SessionRevisionEQ(e.SessionRevision), b.ConversationIDEQ(bind.ConversationID), b.ManualPause(false), b.AuthExpired(false)).SetConversationID(start.ConversationID).Save(ctx)); err != nil {
			return err
		}
		var err error
		turn, err = beginTurnWithClient(ctx, db, start)
		if err != nil {
			return err
		}
		return store.Changed(db.KaguyaChannelExchange.Update().Where(x.ID(e.ID), x.GenerationEQ(e.Generation), x.StatusEQ("accepted")).SetConversationID(start.ConversationID).SetTurnID(turn.ID).SetInputEnc("").SetStatus("generating").Save(ctx))
	})
	return
}
