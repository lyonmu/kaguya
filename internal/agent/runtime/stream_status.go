package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"charm.land/fantasy"
)

// Responses maps incomplete events without a reason to stop. Track the wire
// outcome per HTTP call before allowing Fantasy to dispatch any tools.
type outcomeKey struct{}
type responseOutcome struct {
	subscription bool
	completed    bool
	code         string
	err          error
}

type checkedResponses struct {
	fantasy.LanguageModel
	subscription bool
}

func (m checkedResponses) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	status := &responseOutcome{subscription: m.subscription}
	stream, err := m.LanguageModel.Stream(context.WithValue(ctx, outcomeKey{}, status), call)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, status.failure(err)
	}
	return func(yield func(fantasy.StreamPart) bool) {
		for part := range stream {
			if part.Type == fantasy.StreamPartTypeError && ctx.Err() == nil {
				part.Error = status.failure(part.Error)
			}
			if part.Type == fantasy.StreamPartTypeFinish && (!status.completed || status.err != nil) {
				if status.err == nil {
					status.err = errors.New("missing response.completed")
				}
				yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeError, Error: status.failure(status.err)})
				return
			}
			if !yield(part) {
				return
			}
		}
	}, nil
}

func checkStreamResponse(req *http.Request, resp *http.Response, err error) (*http.Response, error) {
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, err
	}
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		resp.Body.Close()
		return nil, errors.New("provider returned JSON instead of an event stream")
	}
	if status, ok := req.Context().Value(outcomeKey{}).(*responseOutcome); ok {
		resp.Body = &observedStream{ReadCloser: resp.Body, status: status}
	}
	return resp, nil
}

type observedStream struct {
	io.ReadCloser
	status     *responseOutcome
	line, data []byte
}

func (r *observedStream) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	for b := p[:n]; len(b) > 0; {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			r.line = append(r.line, b...)
			break
		}
		line := bytes.TrimSuffix(append(r.line, b[:i]...), []byte("\r"))
		r.line = nil
		b = b[i+1:]
		if len(line) == 0 {
			if len(r.data) > 0 {
				r.consume()
				r.data = nil
			}
		} else if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			r.data = append(r.data, value...)
			r.data = append(r.data, '\n')
		}
	}
	return n, err
}
func (r *observedStream) consume() {
	var event struct {
		Type     string
		Code     string
		Response struct {
			Status string
			Error  struct{ Code string }
		}
	}
	if json.Unmarshal(r.data, &event) != nil {
		return
	}
	switch event.Type {
	case "response.completed":
		r.status.completed = event.Response.Status == "" || event.Response.Status == "completed"
	case "response.incomplete", "response.failed", "error":
		r.status.err = errors.New("unsuccessful Responses stream: " + event.Type)
		r.status.code = event.Response.Error.Code
		if r.status.code == "" {
			r.status.code = event.Code
		}
	}
}
