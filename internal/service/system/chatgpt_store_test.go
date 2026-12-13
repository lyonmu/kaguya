package system

import (
	"strings"
	"testing"
	"time"

	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
	"github.com/lyonmu/kaguya/internal/db"
	"github.com/lyonmu/kaguya/internal/secret"
)

func TestChatGPTStorage(t *testing.T) {
	ctx := setupSystemServiceTest(t)
	svc := &SystemSvc{}
	key := testSQLCipherKey(3)
	if err := svc.InitSecret(ctx, "", key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(secret.Reset)
	store := chatGPTStore{db.EntClient}
	id, err := store.Save(ctx, "account", chatgpt.Account{ClientID: "issued", Subject: "sub", Status: chatgpt.Ready, Expires: time.Now().Add(time.Hour), Tokens: chatgpt.Tokens{Access: "access-test", Refresh: "refresh-test"}})
	if err != nil {
		t.Fatal(err)
	}
	row, err := db.EntClient.KaguyaChatGPTAccount.Get(ctx, id)
	if err != nil || !secret.IsEncrypted(row.CredentialsEnc) || strings.Contains(row.CredentialsEnc, "refresh-test") {
		t.Fatal("invalid encryption", err)
	}
	if err = svc.InitSecret(ctx, "", testSQLCipherKey(5)); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err = svc.ProviderAPIKey(ctx, id); err == nil {
		t.Fatal("key reveal accepted")
	}
	if _, err = svc.ProviderUpdate(ctx, id, providerSaveReq("changed", "api")); err == nil {
		t.Fatal("converted OAuth provider")
	}
	a, err := store.Load(ctx, id)
	if err != nil || a.Tokens.Refresh != "refresh-test" {
		t.Fatal(err)
	}
	if _, err = store.Save(ctx, "", a); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Save(ctx, "", a); err == nil {
		t.Fatal("stale revision accepted")
	}
	if err = svc.CheckChatGPTName(ctx, "account"); err != ErrProviderDuplicate {
		t.Fatal(err)
	}
	// An identity-only grant may have no refresh token. Deletion still
	// clears its local record and reports unconfirmed remote revocation.
	a, err = store.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	a.Tokens.Refresh = ""
	a.Status = chatgpt.Disabled
	if _, err = store.Save(ctx, "", a); err != nil {
		t.Fatal(err)
	}
	svc.chatgpt = chatgpt.New(ctx, store, "")
	defer svc.CloseChatGPT()
	result, err := svc.ProviderDelete(ctx, id)
	if err != nil || result == nil || result.RevocationConfirmed {
		t.Fatal(result, err)
	}
	if _, err = store.Load(ctx, id); err != ErrProviderNotFound {
		t.Fatal("account retained", err)
	}
	if err = svc.CheckChatGPTName(ctx, "account"); err != nil {
		t.Fatal(err)
	}
}
