package channelstore

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReplyText(t *testing.T) {
	text, cut := replyText("# 查询\n```sh\n# 保留注释\n```")
	if cut || text != "查询\n# 保留注释" {
		t.Fatal(text)
	}
	text, cut = replyText(strings.Repeat("答", 1000))
	if !cut || !utf8.ValidString(text) || len(text) > 2000 || !strings.HasSuffix(text, "（完整回答见 Kaguya）") {
		t.Fatal("invalid truncated reply")
	}
}
