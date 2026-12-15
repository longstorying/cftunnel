package cmd

import (
	"bytes"
	"testing"

	"github.com/qingchencloud/cftunnel/internal/config"
)

func TestRelayListMixedWidths(t *testing.T) {
	var buf bytes.Buffer
	rules := []config.RelayRule{
		{Name: "接口", Proto: "http", LocalPort: 8080, Domain: "api.example.com"},
		{Name: "SSH", Proto: "tcp", LocalPort: 22, RemotePort: 10022},
	}
	const want = "名称  协议  本地端口  远程端口  域名\n" +
		"接口  http  8080      -         api.example.com\n" +
		"SSH   tcp   22        10022     -\n"
	if err := writeRelayRuleList(&buf, rules); err != nil {
		t.Fatal(err)
	}
	if buf.String() != want {
		t.Fatalf("unexpected table:\n%s\nwant:\n%s", &buf, want)
	}
	buf.Reset()
	if err := writeRelayRuleList(&buf, nil); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "暂无中继规则\n" {
		t.Fatalf("unexpected empty list: %q", &buf)
	}
}
