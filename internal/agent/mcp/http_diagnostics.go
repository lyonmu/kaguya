package mcp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
)

// SDK 的错误、消息和属性可能含 URL、凭据、会话 ID 或远端内容。
// 只识别固定心跳事件，绝不转发原始记录。
type pingLogHandler struct {
	slog.Handler
	connection *Connection
}

func (h pingLogHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

func (h pingLogHandler) Handle(_ context.Context, record slog.Record) error {
	switch record.Message {
	case "keepalive ping failed; tolerating below threshold", "keepalive ping failed; closing session":
		closing := record.Message == "keepalive ping failed; closing session"
		fields := []zap.Field{zap.Bool("closing", closing)}
		record.Attrs(func(a slog.Attr) bool {
			if (a.Key == "consecutiveFailures" || a.Key == "failureThreshold") && a.Value.Kind() == slog.KindInt64 {
				key := "failures"
				if a.Key == "failureThreshold" {
					key = "threshold"
				}
				fields = append(fields, zap.Int64(key, a.Value.Int64()))
			}
			return true
		})
		h.connection.warn("MCP ping failed", fields...)
	}
	return nil
}

func (c *Connection) warn(message string, fields ...zap.Field) {
	c.mu.Lock()
	logger, closing := c.logger, c.closing
	c.mu.Unlock()
	if logger != nil && !closing && c.ctx.Err() == nil {
		logger.Warn(message, fields...)
	}
}

// 只跟踪连接元数据，避免读取请求体。GotConn 可能在其他 goroutine 中运行。
func (c *Connection) roundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	var reused atomic.Bool
	var idle atomic.Int64
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		reused.Store(info.Reused)
		idle.Store(info.IdleTime.Milliseconds())
	}}
	resp, err := c.pool.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	if req.Method == http.MethodPost {
		// 初始化前的协议探测可能返回 400，后续握手结果应覆盖它。
		c.lastHTTPStatus.Store(int32(status))
	}
	if errors.Is(err, context.Canceled) || req.Method == http.MethodDelete {
		return resp, err
	}
	if err != nil || (status >= 300 && !(req.Method == http.MethodGet && status == http.StatusMethodNotAllowed)) {
		reason := "http_status"
		if err != nil {
			reason = classifyReason(err)
		}
		c.warn("MCP HTTP request failed", zap.String("method", req.Method), zap.Int("status", status),
			zap.String("reason", reason), zap.Bool("reused", reused.Load()), zap.Int64("idle_ms", idle.Load()),
			zap.Int64("elapsed_ms", time.Since(start).Milliseconds()))
	} else if req.Method == http.MethodGet && status == http.StatusOK {
		resp.Body = &streamBody{ReadCloser: resp.Body, connection: c, ctx: req.Context(), start: start}
	}
	return resp, err
}

// GET 结束可能只触发流续接；只有 session.Wait 结束才算会话断开。
type streamBody struct {
	io.ReadCloser
	connection *Connection
	ctx        context.Context
	start      time.Time
	ended      bool
}

func (b *streamBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !b.ended && b.ctx.Err() == nil {
		b.ended = true
		b.connection.warn("MCP HTTP stream ended", zap.String("reason", classifyReason(err)),
			zap.Int64("elapsed_ms", time.Since(b.start).Milliseconds()))
	}
	return n, err
}
