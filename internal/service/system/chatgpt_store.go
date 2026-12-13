package system

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync/atomic"

	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/db"
	"github.com/lyonmu/kaguya/internal/ent"
	account "github.com/lyonmu/kaguya/internal/ent/kaguyachatgptaccount"
	"github.com/lyonmu/kaguya/internal/ent/kaguyaproviderinfo"
	"github.com/lyonmu/kaguya/internal/global"
	"github.com/lyonmu/kaguya/internal/secret"
)

// 与本进程唯一 appRuntime 同生命周期。后台标题与聊天使用同一份轮换锁。
var localChatGPT atomic.Pointer[chatgpt.Manager]

func (s *SystemSvc) StartChatGPT(ctx context.Context) {
	cfg := global.Cfg
	if cfg.Web && (!net.ParseIP(cfg.Host).IsLoopback() || len(cfg.TrustedHosts) != 0) {
		return
	}
	s.chatgpt = chatgpt.New(ctx, chatGPTStore{db.EntClient}, filepath.Join(filepath.Dir(cfg.DB.Path), "chatgpt-host-id"))
	localChatGPT.Store(s.chatgpt)
}
func (s *SystemSvc) CloseChatGPT() {
	if s.chatgpt != nil {
		localChatGPT.CompareAndSwap(s.chatgpt, nil)
		s.chatgpt.Close()
	}
}
func (s *SystemSvc) ChatGPT() *chatgpt.Manager { return s.chatgpt }

// CheckChatGPTName avoids opening a browser for an existing provider. The
// unique index still protects concurrent registration at commit time.
func (s *SystemSvc) CheckChatGPTName(ctx context.Context, name string) error {
	exists, err := providerQuery(db.EntClient).Where(kaguyaproviderinfo.ProviderNameEQ(name)).Exist(ctx)
	if exists {
		return ErrProviderDuplicate
	}
	return err
}

type chatGPTStore struct{ client *ent.Client }

func decodeTokens(ciphertext string, decrypt func(string) (string, error)) (chatgpt.Tokens, error) {
	var t chatgpt.Tokens
	if !secret.IsEncrypted(ciphertext) {
		return t, ErrProviderSecret
	}
	plain, err := decrypt(ciphertext)
	if err != nil || json.Unmarshal([]byte(plain), &t) != nil || t.Access == "" {
		return t, ErrProviderSecret
	}
	return t, nil
}
func (store chatGPTStore) Load(ctx context.Context, id string) (chatgpt.Account, error) {
	r, e := store.client.KaguyaChatGPTAccount.Get(ctx, id)
	if e != nil {
		return chatgpt.Account{}, ErrProviderNotFound
	}
	a := chatgpt.Account{ID: id, Subject: r.Subject, ClientID: r.ClientID, Email: r.Email, Revision: r.Revision, Scope: r.Scope, Status: r.Status, Expires: r.ExpiresAt}
	if r.CredentialsEnc != "" {
		a.Tokens, e = decodeTokens(r.CredentialsEnc, secret.Decrypt)
	}
	return a, e
}
func (store chatGPTStore) Save(ctx context.Context, name string, a chatgpt.Account) (string, error) {
	var enc string
	if a.Tokens.Access != "" {
		raw, err := json.Marshal(a.Tokens)
		if err != nil {
			return "", ErrProviderSecret
		}
		enc, err = secret.Encrypt(string(raw))
		if err != nil || !secret.IsEncrypted(enc) {
			return "", ErrProviderSecret
		}
	}
	if a.ID != "" {
		u := store.client.KaguyaChatGPTAccount.UpdateOneID(a.ID).Where(account.RevisionEQ(a.Revision), account.SubjectEQ(a.Subject), account.ClientIDEQ(a.ClientID)).
			SetEmail(a.Email).SetScope(a.Scope).SetStatus(a.Status).AddRevision(1)
		if enc == "" {
			u.ClearCredentialsEnc().ClearExpiresAt()
		} else {
			u.SetCredentialsEnc(enc).SetExpiresAt(a.Expires)
		}
		if err := u.Exec(ctx); err != nil {
			return "", err
		}
		return a.ID, nil
	}
	tx, err := store.client.Tx(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	p, err := tx.KaguyaProviderInfo.Create().SetProviderType(consts.ProviderTypeChatGPT).SetProviderName(name).SetBaseURL(chatgpt.BaseURL).SetAPIKey("").Save(ctx)
	if err != nil {
		return "", err
	}
	err = tx.KaguyaChatGPTAccount.Create().SetID(p.ID).SetClientID(a.ClientID).SetSubject(a.Subject).SetEmail(a.Email).SetScope(a.Scope).SetStatus(a.Status).SetCredentialsEnc(enc).SetExpiresAt(a.Expires).Exec(ctx)
	if err != nil {
		return "", err
	}
	return p.ID, tx.Commit()
}
