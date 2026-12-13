package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
)

// Keep the subscription route isolated from configurable provider URLs and
// request headers. Only the bound session can attach a bearer token.
type subscriptionClient struct {
	session interface {
		Do(*http.Request) (*http.Response, error)
	}
}

func (c subscriptionClient) Do(req *http.Request) (*http.Response, error) {
	status, ok := req.Context().Value(outcomeKey{}).(*responseOutcome)
	if !ok || req.URL.String() != chatgpt.BaseURL+"/responses" || req.Method != "POST" {
		return nil, chatgpt.ErrAccess
	}
	defer req.Body.Close()
	data, err := subscriptionBody(req.Body)
	if err != nil {
		status.err = err
		return nil, err
	}
	request := req.Clone(req.Context())
	request.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }
	request.Body, _ = request.GetBody()
	request.ContentLength = int64(len(data))
	resp, err := c.session.Do(request)
	if err != nil {
		status.err = err
		return nil, err
	}
	if resp.StatusCode != 200 {
		defer resp.Body.Close()
		status.err = chatgpt.HTTPError(resp)
		return nil, status.err
	}
	return checkStreamResponse(req, resp, nil)
}

func subscriptionBody(reader io.Reader) ([]byte, error) {
	type object = map[string]json.RawMessage
	var source object
	if json.NewDecoder(reader).Decode(&source) != nil || string(source["stream"]) != "true" {
		return nil, chatgpt.ErrModel
	}
	var input []object
	if json.Unmarshal(source["input"], &input) != nil || len(input) == 0 {
		return nil, chatgpt.ErrModel
	}
	pos := 0
	for i, item := range input {
		if string(item["role"]) == `"system"` {
			item["role"] = json.RawMessage(`"developer"`)
		}
		if i == pos && string(item["role"]) == `"developer"` {
			pos++
		}
	}
	if raw := source["tools"]; len(raw) > 0 {
		var tools []struct{ Type string }
		if json.Unmarshal(raw, &tools) != nil {
			return nil, chatgpt.ErrModel
		}
		for _, t := range tools {
			if t.Type != "function" {
				return nil, chatgpt.ErrModel
			}
		}
		if len(tools) > 0 {
			addition := object{"type": json.RawMessage(`"additional_tools"`), "role": json.RawMessage(`"developer"`), "tools": raw}
			input = append(input, nil)
			copy(input[pos+1:], input[pos:])
			input[pos] = addition
		}
	}
	body := map[string]any{"stream": true, "store": false, "input": input}
	for _, key := range []string{"model", "instructions", "include", "reasoning", "parallel_tool_calls", "tool_choice", "text", "prompt_cache_key"} {
		if v, ok := source[key]; ok {
			body[key] = v
		}
	}
	return json.Marshal(body)
}

type subscriptionError struct{ cause error }

func (e subscriptionError) Error() string     { return e.cause.Error() }
func (e subscriptionError) Unwrap() error     { return e.cause }
func (e subscriptionError) IsRetryable() bool { return errors.Is(e.cause, chatgpt.ErrService) }
func (o *responseOutcome) failure(err error) error {
	if !o.subscription {
		return err
	}
	if o.code != "" {
		return subscriptionError{chatgpt.RequestError(0, o.code)}
	}
	if o.err != nil {
		return subscriptionError{o.err}
	}
	// Do not surface upstream response bodies, model inputs or SDK diagnostics.
	return subscriptionError{chatgpt.ErrService}
}
