package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	dtocode "github.com/lyonmu/kaguya/internal/dto/code"
	"github.com/lyonmu/kaguya/pkg"
)

// nativeRequest 构造通过原生通道进入的请求，默认携带受信任窗口与合法来源头。
func nativeRequest(t *testing.T, method, path string, body string, mutate func(*http.Request)) *http.Request {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://localhost"+path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("x-wails-window-id", "7")
	if mutate != nil {
		mutate(req)
	}
	return req
}

func TestNativeMiddlewareRejectsForeignRequests(t *testing.T) {
	newHandler := func() (*assetsHandler, *bool) {
		called := false
		return newAssetsHandler(context.Background(), pkg.NewAdmission(), "/kaguya/api"), &called
	}
	for _, tc := range []struct {
		name   string
		mutate func(*http.Request)
		want   int
	}{
		{"valid native page", nil, http.StatusNoContent},
		{"native origin", func(r *http.Request) { r.Header.Set("Origin", "wails://localhost") }, http.StatusNoContent},
		{"opaque origin", func(r *http.Request) { r.Header.Set("Origin", "null") }, http.StatusNoContent},
		{"fetch metadata none", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "none") }, http.StatusNoContent},
		{"fetch metadata same-origin", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") }, http.StatusNoContent},
		{"untrusted host", func(r *http.Request) { r.Host = "evil.example" }, http.StatusForbidden},
		{"missing window", func(r *http.Request) { r.Header.Del("x-wails-window-id") }, http.StatusForbidden},
		{"wrong window", func(r *http.Request) { r.Header.Set("x-wails-window-id", "8") }, http.StatusForbidden},
		{"http origin", func(r *http.Request) { r.Header.Set("Origin", "http://localhost") }, http.StatusForbidden},
		{"foreign origin", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, http.StatusForbidden},
		{"duplicate origin", func(r *http.Request) {
			r.Header.Add("Origin", "wails://localhost")
			r.Header.Add("Origin", "null")
		}, http.StatusForbidden},
		{"cross site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, http.StatusForbidden},
		{"same site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, http.StatusForbidden},
		{"oversized body", func(r *http.Request) { r.ContentLength = maxRequestBytes + 1 }, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, called := newHandler()
			handler.setWindow(7)
			var next http.HandlerFunc = func(w http.ResponseWriter, r *http.Request) {
				*called = true
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusNoContent)
			}
			req := nativeRequest(t, http.MethodPost, "/kaguya/api/v1/system/info", "", tc.mutate)
			w := httptest.NewRecorder()
			handler.nativeMiddleware(next).ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status=%d body=%s", w.Code, w.Body)
			}
			if tc.want == http.StatusForbidden || tc.want == http.StatusRequestEntityTooLarge {
				if *called {
					t.Fatal("rejected request reached the business handler")
				}
				if w.Header().Get("X-Content-Type-Options") != "nosniff" {
					t.Fatal("security headers missing on rejection")
				}
				wantCode := dtocode.RequestForbidden.Code
				if tc.want == http.StatusRequestEntityTooLarge {
					wantCode = dtocode.RequestTooLarge.Code
				}
				var body dtocode.Response
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != wantCode {
					t.Fatalf("rejection body is not the unified envelope: %s", w.Body)
				}
			}
		})
	}
}

func TestAssetsServeHTTPServesPublishedHandler(t *testing.T) {
	handler := newAssetsHandler(context.Background(), pkg.NewAdmission(), "/kaguya/api")
	handler.setWindow(7)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, nativeRequest(t, http.MethodGet, "/kaguya/api/v1/system/info", "", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unpublished handler status=%d", w.Code)
	}
	var startup dtocode.Response
	if err := json.Unmarshal(w.Body.Bytes(), &startup); err != nil || startup.Code != dtocode.ServiceStarting.Code {
		t.Fatalf("unpublished handler body is not the unified envelope: %s", w.Body)
	}

	published := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	handler.publish(published)
	if !handler.ready() {
		t.Fatal("handler not marked ready after publish")
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, nativeRequest(t, http.MethodGet, "/kaguya/api/v1/system/info", "", nil))
	if w.Code != http.StatusTeapot {
		t.Fatalf("published handler status=%d", w.Code)
	}
}

func TestAssetsServeHTTPCancelsWithRootContext(t *testing.T) {
	root, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()
	handler := newAssetsHandler(root, pkg.NewAdmission(), "/kaguya/api")
	handler.setWindow(7)

	seen := make(chan error, 1)
	handler.publish(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			seen <- r.Context().Err()
		case <-time.After(2 * time.Second):
			seen <- nil
		}
	}))
	go func() {
		handler.ServeHTTP(httptest.NewRecorder(), nativeRequest(t, http.MethodGet, "/kaguya/api/v1/chat/sse", "", nil))
	}()
	time.Sleep(20 * time.Millisecond)
	cancelRoot()
	select {
	case err := <-seen:
		if err == nil {
			t.Fatal("root cancellation did not reach the business request")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("business request did not finish")
	}
}

func TestAssetsServeHTTPRejectsAfterAdmissionStops(t *testing.T) {
	admission := pkg.NewAdmission()
	handler := newAssetsHandler(context.Background(), admission, "/kaguya/api")
	handler.setWindow(7)
	published := false
	handler.publish(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { published = true }))

	admission.Stop()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, nativeRequest(t, http.MethodGet, "/kaguya/api/v1/system/info", "", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d", w.Code)
	}
	if published {
		t.Fatal("request served after admission stopped")
	}
}

func TestNativeAgentsPathsBodyLimit(t *testing.T) {
	paths := make([]string, 18000)
	for i := range paths {
		paths[i] = fmt.Sprintf("/home/test/%06d/long-project-name/another-directory/instructions/AGENTS.md", i)
	}
	data, err := json.Marshal(map[string]any{"paths": paths})
	if err != nil || len(data) <= int(maxRequestBytes) {
		t.Fatal("invalid large body fixture")
	}
	for _, prefix := range []string{"/kaguya/api", "/custom/v1"} {
		endpoint := prefix + "/v1/system/info/agents-paths"
		engine, err := pkg.NewDesktopGin(false, prefix)
		if err != nil {
			t.Fatal(err)
		}
		read := false
		engine.NoRoute(func(c *gin.Context) {
			var body struct {
				Paths []string `json:"paths"`
			}
			if err := c.ShouldBindJSON(&body); err != nil {
				c.Status(http.StatusBadRequest)
				return
			}
			read = len(body.Paths) == len(paths) && body.Paths[len(paths)-1] == paths[len(paths)-1]
			c.Status(http.StatusNoContent)
		})
		assets := newAssetsHandler(t.Context(), pkg.NewAdmission(), prefix)
		assets.setWindow(7)
		assets.publish(engine)
		handler := assets.nativeMiddleware(assets)
		for _, tc := range []struct {
			method, path, window, origin string
			status                       int
		}{
			{"PUT", endpoint, "7", "null", 204},
			{"POST", endpoint, "7", "null", 413},
			{"PUT", endpoint + "-other", "7", "null", 413},
			{"PUT", "/other" + endpoint, "7", "null", 413},
			{"PUT", prefix + "/v1/system/info", "7", "null", 413},
			{"PUT", endpoint, "8", "null", 403},
			{"PUT", endpoint, "7", "https://other.invalid", 403},
		} {
			for _, chunked := range []bool{false, true} {
				read = false
				req := nativeRequest(t, tc.method, tc.path, string(data), nil)
				req.Header.Set("x-wails-window-id", tc.window)
				req.Header.Set("Origin", tc.origin)
				want := tc.status
				if chunked {
					req.ContentLength = -1
					if want == 413 {
						want = 400
					}
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Code != want || read != (want == 204) {
					t.Fatalf("%s %s chunked=%v status=%d read=%v want=%d", tc.method, tc.path, chunked, w.Code, read, want)
				}
				if want == 403 || want == 413 {
					code := 100002
					if want == 413 {
						code = 100003
					}
					var envelope struct {
						Code int `json:"code"`
					}
					if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || envelope.Code != code {
						t.Fatalf("bad rejection: %s", w.Body)
					}
				}
			}
		}
	}
}

func TestForeignWindowCannotStartChatGPTLogin(t *testing.T) {
	assets := newAssetsHandler(t.Context(), pkg.NewAdmission(), "/kaguya/api")
	assets.setWindow(7)
	assets.publish(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("foreign window reached ChatGPT login")
	}))
	request := nativeRequest(t, http.MethodPost, "/kaguya/api/v1/system/chatgpt/login", "{}", func(r *http.Request) {
		r.Header.Set("x-wails-window-id", "8")
	})
	w := httptest.NewRecorder()
	assets.nativeMiddleware(assets).ServeHTTP(w, request)
	if w.Code != http.StatusForbidden {
		t.Fatalf("login status %d", w.Code)
	}
}
