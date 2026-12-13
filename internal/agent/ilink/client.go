// Package ilink adapts the WeChat Bot SDK without exposing protocol secrets to UI code.
package ilink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	sdk "github.com/openilink/openilink-sdk-go"
)

var (
	ErrExpired   = errors.New("ilink session expired")
	ErrHost      = errors.New("untrusted ilink endpoint")
	ErrProtocol  = errors.New("invalid ilink response")
	ErrNetwork   = errors.New("ilink unavailable")
	ErrUnknown   = errors.New("delivery unknown")
	ErrNoReceipt = errors.New("ilink accepted HTTP request without a message receipt")
	ErrUnsent    = errors.New("request not written")
	ErrRejected  = errors.New("delivery rejected")
)

type Credentials struct{ Bot, Owner, Token, Base string }
type QR struct{ Code, Payload string }
type Scan struct {
	State       string
	Credentials Credentials
}
type Message struct {
	ID, Text, Token string
	Created         int64
}
type Batch struct {
	Cursor    string
	Messages  []Message
	Ignored   int
	Timeout   int64
	Synthetic bool
}
type Client struct {
	api   *sdk.Client
	creds Credentials
}

func ValidBase(s string) bool {
	return s == "" || s == sdk.DefaultBaseURL || s == sdk.DefaultBaseURL+"/" || s == sdk.DefaultBaseURL+":443" || s == sdk.DefaultBaseURL+":443/"
}

func New(c Credentials) (*Client, error) {
	if !ValidBase(c.Base) {
		return nil, ErrHost
	}
	if c.Token != "" && (c.Owner == "" || c.Bot == "") {
		return nil, ErrProtocol
	}
	return &Client{sdk.NewClient(c.Token, sdk.WithHTTPClient(transport{client: httpClient})), c}, nil
}

var httpClient = &http.Client{
	Timeout:       70 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport:     &http.Transport{DialContext: publicDial, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: time.Minute, ForceAttemptHTTP2: true},
}

// Dial the validated IP directly to avoid a second DNS resolution.
func publicDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "ilinkai.weixin.qq.com" || port != "443" {
		return nil, ErrHost
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, ErrNetwork
	}
	dialer := net.Dialer{Timeout: 8 * time.Second}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, ErrNetwork
}

type transport struct{ client sdk.HTTPDoer }

func (t transport) Do(req *http.Request) (*http.Response, error) {
	sending := req.URL.Path == "/ilink/bot/sendmessage"
	var connected atomic.Bool
	if sending {
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}))
	}
	res, err := t.client.Do(req)
	if err != nil {
		if sending && !connected.Load() {
			return nil, ErrUnsent
		}
		return nil, err
	}
	defer res.Body.Close()
	const maxBody = 2 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(data) > maxBody {
		return nil, ErrProtocol
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return nil, ErrHost
	}
	if sending {
		if err := checkReceipt(res.StatusCode, data); err != nil {
			return nil, err
		}
	}
	res.Body = io.NopCloser(bytes.NewReader(data))
	return res, nil
}

// SendMessageResp has optional ret and a uint64 message_id. HTTP acceptance
// without either field is distinct from a confirmed send or a lost connection.
func checkReceipt(httpStatus int, data []byte) error {
	success := httpStatus >= 200 && httpStatus < 300
	if success && len(bytes.TrimSpace(data)) == 0 {
		return ErrNoReceipt
	}
	var status struct {
		Ret       *int            `json:"ret"`
		Code      *int            `json:"errcode"`
		MessageID json.RawMessage `json:"message_id"`
		Message   string          `json:"errmsg"`
	}
	if json.Unmarshal(data, &status) != nil {
		return ErrUnknown
	}
	if status.Code != nil && *status.Code == -14 || status.Ret != nil && *status.Ret == -14 {
		return ErrExpired
	}
	if httpStatus >= 500 {
		return ErrUnknown
	}
	if status.Code != nil && *status.Code != 0 || status.Ret != nil && *status.Ret != 0 {
		return ErrRejected
	}
	if !success {
		return ErrUnknown
	}
	if status.Ret != nil {
		return nil
	}
	if status.Message != "" {
		return ErrUnknown
	}
	if len(status.MessageID) > 0 {
		id, err := strconv.ParseUint(strings.Trim(string(status.MessageID), `"`), 10, 64)
		if err != nil || id == 0 {
			return ErrUnknown
		}
		return nil
	}
	if status.Code != nil {
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) == nil && obj != nil && len(obj) == 0 {
		return ErrNoReceipt
	}
	return ErrUnknown
}

func (c *Client) QR(ctx context.Context) (QR, error) {
	qr, err := c.api.FetchQRCode(ctx)
	if err != nil {
		return QR{}, ErrNetwork
	}
	if qr.QRCode == "" || qr.QRCodeImgContent == "" || len(qr.QRCodeImgContent) > 2048 {
		return QR{}, ErrProtocol
	}
	return QR{qr.QRCode, qr.QRCodeImgContent}, nil
}
func (c *Client) Scan(ctx context.Context, code string) (Scan, error) {
	r, err := c.api.PollQRStatus(ctx, code)
	if err != nil || r.RawResponse() == nil {
		return Scan{}, ErrNetwork
	}
	switch r.Status {
	case "scaned_but_redirect":
		if !ValidBase("https://" + r.RedirectHost) {
			return Scan{}, ErrHost
		}
		return Scan{State: "scanned"}, nil
	case "scaned":
		return Scan{State: "scanned"}, nil
	case "wait":
		return Scan{State: "waiting"}, nil
	case "expired":
		return Scan{State: "expired"}, nil
	case "confirmed":
		if !ValidBase(r.BaseURL) {
			return Scan{}, ErrHost
		}
		if r.ILinkBotID == "" || r.ILinkUserID == "" || strings.TrimSpace(r.BotToken) == "" {
			return Scan{}, ErrProtocol
		}
		return Scan{"pending_confirmation", Credentials{r.ILinkBotID, r.ILinkUserID, r.BotToken, r.BaseURL}}, nil
	}
	return Scan{}, ErrProtocol
}

func (c *Client) Poll(ctx context.Context, cursor string, timeout int64) (Batch, error) {
	r, err := c.api.GetUpdates(ctx, cursor, timeout)
	if err != nil {
		return Batch{}, ErrNetwork
	}
	if r.ErrCode == -14 || r.Ret == -14 {
		return Batch{}, ErrExpired
	}
	if r.ErrCode != 0 || r.Ret != 0 {
		return Batch{}, ErrProtocol
	}
	b := Batch{Cursor: r.GetUpdatesBuf, Synthetic: r.RawResponse() == nil}
	if r.LongPollingTimeoutMs > 0 {
		b.Timeout = min(max(5000, r.LongPollingTimeoutMs), 60000)
	}
	for _, msg := range r.Msgs {
		m, ok := c.inbound(msg)
		if ok {
			b.Messages = append(b.Messages, m)
		} else {
			b.Ignored++
		}
	}
	return b, nil
}
func (c *Client) inbound(m sdk.WeixinMessage) (Message, bool) {
	if c.creds.Owner == "" || m.FromUserID != c.creds.Owner || m.GroupID != "" || m.ToUserID != "" && m.ToUserID != c.creds.Bot ||
		m.MessageType != sdk.MsgTypeUser || m.MessageState != sdk.StateFinish || m.DeleteTimeMs != 0 || m.MessageID <= 0 || m.ContextToken == "" || m.CreateTimeMs <= 0 {
		return Message{}, false
	}
	var text strings.Builder
	for i, it := range m.ItemList {
		if it.Type != sdk.ItemText || it.TextItem == nil {
			return Message{}, false
		}
		if i != 0 {
			text.WriteByte('\n')
		}
		text.WriteString(it.TextItem.Text)
	}
	if text.Len() > 8192 || strings.TrimSpace(text.String()) == "" {
		return Message{}, false
	}
	return Message{strconv.FormatInt(m.MessageID, 10), text.String(), m.ContextToken, m.CreateTimeMs}, true
}

func (c *Client) Reply(ctx context.Context, id, token, text string) error {
	if id == "" || token == "" || text == "" || c.creds.Owner == "" {
		return ErrRejected
	}
	err := c.api.SendMessage(ctx, &sdk.SendMessageReq{Msg: &sdk.WeixinMessage{
		ToUserID: c.creds.Owner, ClientID: id, ContextToken: token, MessageType: sdk.MsgTypeBot, MessageState: sdk.StateFinish,
		ItemList: []sdk.MessageItem{{Type: sdk.ItemText, TextItem: &sdk.TextItem{Text: text}}},
	}})
	if err == nil {
		return nil
	}
	for _, kind := range []error{ErrExpired, ErrRejected, ErrUnsent, ErrNoReceipt} {
		if errors.Is(err, kind) {
			return kind
		}
	}
	return ErrUnknown
}
