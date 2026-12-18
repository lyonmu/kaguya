package system

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	"github.com/gin-gonic/gin"
	"github.com/lyonmu/kaguya/internal/db"
	"github.com/lyonmu/kaguya/internal/ent"
	"github.com/lyonmu/kaguya/internal/ent/migrate"
	"github.com/lyonmu/kaguya/internal/global"
	servicesystem "github.com/lyonmu/kaguya/internal/service/system"
)

func TestChatGPTLocalAuthorization(t *testing.T) {
	client, err := ent.Open(dialect.SQLite, "file:chatgpt-login?mode=memory&cache=shared&_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = client.Schema.Create(t.Context(), migrate.WithForeignKeys(false)); err != nil {
		t.Fatal(err)
	}
	oldClient := db.EntClient
	db.EntClient = client
	defer func() { db.EntClient = oldClient }()
	old, svc := global.Cfg, systemsvc
	defer func() { global.Cfg = old; systemsvc = svc }()
	global.Cfg.DB.Path = filepath.Join(t.TempDir(), "test.db")
	systemsvc = servicesystem.NewSystemSvc(t.Context())
	router := gin.New()
	handlers := &SystemApiV1Group{}
	router.POST("/login", handlers.ChatGPTLogin)
	router.DELETE("/login/:login_id", handlers.ChatGPTLoginStatus)
	request := func(method, path string) string {
		req := httptest.NewRequest(method, path, strings.NewReader(`{"provider_name":"ChatGPT"}`))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Error("missing no-store")
		}
		return w.Body.String()
	}
	if !strings.Contains(request("POST", "/login"), "106007") {
		t.Fatal("login accepted before manager initialization")
	}
	systemsvc.StartChatGPT(t.Context())
	defer systemsvc.CloseChatGPT()
	raw := request("POST", "/login")
	var r struct {
		Data struct {
			ID string `json:"login_id"`
		}
	}
	if json.Unmarshal([]byte(raw), &r) != nil || r.Data.ID == "" || strings.Contains(raw, "code_verifier") {
		t.Fatal("invalid login response")
	}
	if !strings.Contains(request("DELETE", "/login/"+r.Data.ID), "canceled") {
		t.Fatal("cancel failed")
	}
}
