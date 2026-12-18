package pkg

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	dtocode "github.com/lyonmu/kaguya/internal/dto/code"
)

func TestRequestBodyLimit(t *testing.T) {
	r, _ := NewDesktopGin(false, "/kaguya/api")
	called := false
	r.POST("/", func(c *gin.Context) {
		if _, err := io.ReadAll(c.Request.Body); err != nil {
			c.Status(413)
			return
		}
		called = true
		c.Status(204)
	})
	for _, chunked := range []bool{false, true} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", int(maxRequestBytes)+1)))
		if chunked {
			req.ContentLength = -1
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != 413 || called {
			t.Fatalf("chunked=%v status=%d called=%v", chunked, w.Code, called)
		}
		// 已知长度由中间件直接拒绝并返回统一 envelope；chunked 由读取方处置。
		if !chunked {
			var body dtocode.Response
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != dtocode.RequestTooLarge.Code {
				t.Fatalf("oversized body is not the unified envelope: %s", w.Body)
			}
		}
	}
}

func TestDesktopGinSecurityHeaders(t *testing.T) {
	r, err := NewDesktopGin(false, "/kaguya/api")
	if err != nil {
		t.Fatal(err)
	}
	r.Any("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("Origin", "null")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("desktop engine must keep the shared security headers")
	}

	oversized := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
	oversized.ContentLength = maxRequestBytes + 1
	w = httptest.NewRecorder()
	r.ServeHTTP(w, oversized)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status=%d", w.Code)
	}
}
