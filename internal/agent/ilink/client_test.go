package ilink

import (
	"io"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/openilink/openilink-sdk-go"
)

type fixture string

func (f fixture) Do(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(f)))}, nil
}
func fake(body string) *Client {
	return &Client{sdk.NewClient("test", sdk.WithHTTPClient(transport{fixture(body)})), Credentials{Bot: "bot", Owner: "me"}}
}
func TestReplyNeedsBusinessReceipt(t *testing.T) {
	for body, want := range map[string]error{
		`{"ret":0}`: nil, `{"ret":0,"errcode":-14}`: ErrExpired, `{"ret":2}`: ErrRejected,
		`{"message_id":"18446744073709551615"}`: nil, `{"message_id":9007199254740993}`: nil,
		`{"errcode":0}`: nil, `{"message_id":1,"errcode":3}`: ErrRejected,
		`{}`: ErrNoReceipt, "": ErrNoReceipt,
		`null`: ErrUnknown, `{"ret":null}`: ErrUnknown, `{"message_id":"0"}`: ErrUnknown,
		`{"errmsg":"failed"}`: ErrUnknown, `{"unexpected":true}`: ErrUnknown, "bad": ErrUnknown,
	} {
		if err := fake(body).Reply(t.Context(), "stable", "ctx", "hi"); err != want {
			t.Fatalf("%s: %v", body, err)
		}
	}
}
func TestBoundaries(t *testing.T) {
	for _, url := range []string{"http://ilinkai.weixin.qq.com", "https://ilinkai.weixin.qq.com.evil.test", "https://localhost", "https://ilinkai.weixin.qq.com:99"} {
		if _, err := New(Credentials{Base: url}); err != ErrHost {
			t.Fatal(url)
		}
	}
	for _, v := range []string{`{"status":"scaned_but_redirect","redirect_host":"example.org"}`, `{"status":"confirmed","bot_token":"bad"}`} {
		if _, err := fake(v).Scan(t.Context(), "qr"); err == nil {
			t.Fatal(v)
		}
	}
	b, err := fake(`{"ret":0,"get_updates_buf":"next","msgs":[{"message_id":9007199254740993,"message_type":1,"message_state":2,"from_user_id":"me","to_user_id":"bot","create_time_ms":42,"context_token":"abc","item_list":[{"type":1,"text_item":{"text":"hello"}}]}]}`).Poll(t.Context(), "", 0)
	if err != nil || b.Cursor != "next" || len(b.Messages) != 1 || b.Messages[0].ID != "9007199254740993" {
		t.Fatal(b, err)
	}
	c := fake("")
	base := sdk.WeixinMessage{MessageID: 1, MessageType: 1, MessageState: 2, FromUserID: "me", ToUserID: "bot", CreateTimeMs: 1, ContextToken: "a", ItemList: []sdk.MessageItem{{Type: 1, TextItem: &sdk.TextItem{Text: "test"}}}}
	for _, mutate := range []func(*sdk.WeixinMessage){
		func(m *sdk.WeixinMessage) { m.FromUserID = "other" }, func(m *sdk.WeixinMessage) { m.ToUserID = "other" }, func(m *sdk.WeixinMessage) { m.GroupID = "group" }, func(m *sdk.WeixinMessage) { m.ContextToken = "" }, func(m *sdk.WeixinMessage) { m.MessageState = 1 }, func(m *sdk.WeixinMessage) { m.ItemList = append(m.ItemList, sdk.MessageItem{Type: 2}) },
	} {
		m := base
		mutate(&m)
		if _, ok := c.inbound(m); ok {
			t.Fatal("unexpected admission")
		}
	}
}

func TestReceiptDoesNotConfirmHTTPFailures(t *testing.T) {
	for _, code := range []int{400, 500, 502} {
		for _, body := range []string{"", "{}", `{"ret":0}`, `{"message_id":1}`} {
			if err := checkReceipt(code, []byte(body)); err != ErrUnknown {
				t.Fatalf("unexpected receipt: %d %s %v", code, body, err)
			}
		}
	}
}
