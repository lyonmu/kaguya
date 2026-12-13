package chatgpt

import (
	"context"
	"net"
	"net/http"
	"strings"
)

// LocalRequest checks the actual peer and Host, never a forwarded client IP.
func LocalRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(peer).IsLoopback() &&
		(net.ParseIP(host).IsLoopback() || strings.EqualFold(host, "localhost")) &&
		r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("Forwarded") == ""
}

type remoteRequest struct{}

// RestrictWebRequest propagates the local-only policy through generic model
// test and chat endpoints without changing routing for API-key providers.
func RestrictWebRequest(r *http.Request) *http.Request {
	if LocalRequest(r) {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), remoteRequest{}, true))
}

func IsRemote(ctx context.Context) bool { return ctx.Value(remoteRequest{}) == true }
