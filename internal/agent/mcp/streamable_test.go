package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"charm.land/fantasy"
	"github.com/lyonmu/kaguya/internal/global"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// net.Pipe 让真实 HTTP 传输、SDK 心跳和会话关闭都使用同一虚拟时钟。
func TestStreamableHTTPHeartbeat(t *testing.T) {
	for _, mode := range []string{"transient", "unsupported"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkHeartbeat(t, mode == "unsupported") })
		})
	}
}

func checkHeartbeat(t *testing.T, unsupported bool) {
	oldTransport, oldLogger := http.DefaultTransport, global.Logger
	defer func() { http.DefaultTransport, global.Logger = oldTransport, oldLogger }()
	core, logs := observer.New(zap.DebugLevel)
	global.Logger = zap.New(core)
	var pings, open atomic.Int32
	base := &http.Transport{IdleConnTimeout: 90 * time.Second}
	base.DialContext = func(context.Context, string, string) (net.Conn, error) {
		client, peer := net.Pipe()
		open.Add(1)
		go func() {
			defer open.Add(-1)
			defer peer.Close()
			reader := bufio.NewReader(peer)
			for {
				req, err := http.ReadRequest(reader)
				if err != nil {
					return
				}
				var rpc struct {
					ID     json.RawMessage
					Method string
				}
				if req.Method == http.MethodPost {
					if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
						t.Error(err)
						return
					}
				}
				req.Body.Close()
				w := httptest.NewRecorder()
				w.Header().Set("Content-Type", "application/json")
				switch rpc.Method {
				case "server/discover":
					w.WriteHeader(400)
				case "initialize":
					fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"test","version":"1"}}}`, rpc.ID)
				case "notifications/initialized":
					w.WriteHeader(202)
				case "tools/list":
					fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"echo","inputSchema":{"type":"object"}}]}}`, rpc.ID)
				case "ping":
					n := pings.Add(1)
					if unsupported {
						fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"not supported"}}`, rpc.ID)
					} else if n == 2 {
						fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{}}`, rpc.ID)
					} else {
						http.Error(w, "fake-secret", 503)
					}
				default:
					w.WriteHeader(405)
				}
				resp := w.Result()
				resp.ContentLength = int64(w.Body.Len())
				if err := resp.Write(peer); err != nil {
					return
				}
			}
		}()
		return client, nil
	}
	http.DefaultTransport = base
	c, err := Prepare(t.Context(), Config{Name: "test", Transport: "streamable-http", TimeoutSeconds: 3, URL: "http://test.invalid/mcp?token=fake-secret", Headers: map[string]string{"Authorization": "fake-secret"}})
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager()
	manager.Replace("service", c)
	defer manager.Close()
	if c.pool == nil || c.pool == base || c.pool.IdleConnTimeout != 20*time.Second || base.IdleConnTimeout != 90*time.Second {
		t.Fatal("HTTP pool not isolated")
	}
	if unsupported {
		// 第 10 秒对端拒绝 ping 后，SDK 停止心跳。池在第 30 秒回收空闲连接，会话仍可用。
		time.Sleep(29 * time.Second)
		synctest.Wait()
		if open.Load() != 1 || pings.Load() != 1 {
			t.Fatal("expected one idle socket after an unsupported ping")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if open.Load() != 0 || pings.Load() != 1 || c.Err() != nil || len(manager.Tools()) != 1 {
			t.Fatal("idle expiry must release the socket without dropping the session")
		}
		manager.Close()
		synctest.Wait()
		if logs.Len() != 0 {
			t.Fatalf("false positive on idle expiry or intentional close: %v", logs.All())
		}
		return
	}
	time.Sleep(9 * time.Second)
	synctest.Wait()
	if pings.Load() != 0 {
		t.Fatal("early ping")
	}
	time.Sleep(time.Second)
	for i := int32(1); i <= 4; i++ {
		if i > 1 {
			time.Sleep(10 * time.Second)
		}
		synctest.Wait()
		if pings.Load() != i {
			t.Fatalf("expected %d pings, got %d", i, pings.Load())
		}
		if i < 4 && (c.Err() != nil || len(manager.Tools()) != 1) {
			t.Fatalf("lost session on ping %d", i)
		}
	}
	if c.Err() == nil || len(manager.Tools()) != 0 || open.Load() != 0 {
		t.Fatal("consecutive failures did not close session and release pool")
	}
	failed := logs.FilterMessage("MCP ping failed").All()
	if len(failed) != 3 || failed[0].ContextMap()["closing"] != false || failed[2].ContextMap()["closing"] != true || failed[2].ContextMap()["failures"] != int64(2) {
		t.Fatalf("incorrect heartbeat diagnostics: %v", failed)
	}
	if logs.FilterMessage("MCP connection disconnected").Len() != 1 || strings.Contains(fmt.Sprint(logs.All()), "fake-secret") {
		t.Fatalf("unexpected diagnostics: %v", logs.All())
	}
}

func TestStreamableHTTPAuthFailureClassification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		http.Error(w, "fake-secret", 401)
	}))
	defer srv.Close()
	_, err := Prepare(t.Context(), Config{Name: "test", Transport: "streamable-http", URL: srv.URL, TimeoutSeconds: 3})
	if stage, reason := Diagnostic(err); stage != "connect" || reason != "http_401" || strings.Contains(err.Error(), "fake-secret") {
		t.Fatalf("unexpected auth error %s %s %v", stage, reason, err)
	}
}

// 服务端收到调用后连接中断，客户端无法判断副作用是否已发生。
func TestStreamableHTTPDoesNotReplayToolPost(t *testing.T) {
	var calls atomic.Int32
	server := testServer()
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{JSONResponse: true})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			if bytes.Contains(body, []byte(`"method":"tools/call"`)) {
				calls.Add(1)
				panic(http.ErrAbortHandler)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		handler.ServeHTTP(w, r)
	}))
	defer remote.Close()
	c, err := Prepare(t.Context(), Config{Name: "test", Transport: "streamable-http", TimeoutSeconds: 3, URL: remote.URL})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager()
	defer m.Close()
	m.Replace("service", c)
	result, err := m.Tools()[0].Run(t.Context(), fantasy.ToolCall{Input: `{"text":"once"}`})
	if err != nil || !result.IsError || calls.Load() != 1 {
		t.Fatalf("unexpected tool result: %v calls=%d err=%v", result, calls.Load(), err)
	}
}
