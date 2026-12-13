package system

import (
	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
	"github.com/lyonmu/kaguya/internal/db"

	"github.com/lyonmu/kaguya/internal/secret"
	"strings"
	"testing"
	"time"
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
}
