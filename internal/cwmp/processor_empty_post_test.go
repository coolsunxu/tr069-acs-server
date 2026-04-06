package cwmp

import (
	"context"
	"strings"
	"testing"

	"tr069-acs-server/configs"
	"tr069-acs-server/internal/session"
)

// emptyParsedMessage 构造 KindEmpty 的上行解析结果，用于测试空 POST 分支。
func emptyParsedMessage() *ParsedMessage {
	return &ParsedMessage{
		Kind:        KindEmpty,
		CWMPNS:      "urn:dslforum-org:cwmp-1-0",
		CPEHeaderID: "cpe-empty-1",
	}
}

// TestHandleEmpty_FirstPostReturns204WhenNoQueueAndNoContentConfig 验证 PendingQueue 已空、
// emptyPostSendGetRPCMethods 为 false 且 emptyPostIdleRespondNoContent 为 true 时，
// Inform 后首次空 POST 即返回 noContent（HTTP 层对应 204、无正文）。
func TestHandleEmpty_FirstPostReturns204WhenNoQueueAndNoContentConfig(t *testing.T) {
	configs.EnsureCwmpConfig()
	prevEmptyRPC := configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods
	prevNC := configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent
	t.Cleanup(func() {
		configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods = prevEmptyRPC
		configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent = prevNC
	})
	configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods = false
	configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent = true

	reg := session.NewRegistry()
	proc := NewProcessor(reg, nil)
	sid, sess := reg.GetOrCreateByCookie("")
	inf := informParsedMessage(1, "SN-204-FIRST")
	if _, _, _, err := proc.handleInform(context.Background(), sess, sid, inf, inf.CWMPNS); err != nil {
		t.Fatal(err)
	}
	body, _, nc, err := proc.handleEmpty(context.Background(), sess, sid, emptyParsedMessage(), inf.CWMPNS)
	if err != nil {
		t.Fatal(err)
	}
	if !nc || len(body) != 0 {
		t.Fatalf("first empty want noContent+empty body, nc=%v len=%d", nc, len(body))
	}
}

// TestHandleEmpty_GetRPCMethodsWhenQueueEmptyAndConfigEnabled 验证队列为空且 emptyPostSendGetRPCMethods 为 true 时，
// 空 POST 上下行 GetRPCMethods（不再存在「空闲探测 GPV」优先于该选项的逻辑）。
func TestHandleEmpty_GetRPCMethodsWhenQueueEmptyAndConfigEnabled(t *testing.T) {
	configs.EnsureCwmpConfig()
	prevEmptyRPC := configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods
	prevNC := configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent
	t.Cleanup(func() {
		configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods = prevEmptyRPC
		configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent = prevNC
	})
	configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods = true
	configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent = false

	reg := session.NewRegistry()
	proc := NewProcessor(reg, nil)
	sid, sess := reg.GetOrCreateByCookie("")
	inf := informParsedMessage(1, "SN-GRM")
	if _, _, _, err := proc.handleInform(context.Background(), sess, sid, inf, inf.CWMPNS); err != nil {
		t.Fatal(err)
	}
	body, _, nc, err := proc.handleEmpty(context.Background(), sess, sid, emptyParsedMessage(), inf.CWMPNS)
	if err != nil {
		t.Fatal(err)
	}
	if nc {
		t.Fatalf("want SOAP GetRPCMethods, got noContent")
	}
	if !strings.Contains(string(body), "<cwmp:GetRPCMethods") {
		t.Fatalf("want GetRPCMethods fragment, body=%s", string(body))
	}
}

// TestHandleEmpty_NoContentVersusSoapMatchesConfig 验证 emptyPostIdleRespondNoContent：
// true 时空 POST 连续得到 noContent；改为 false 后同一会话下一次空 POST 为 SOAP 信封（无 GPV 前置）。
func TestHandleEmpty_NoContentVersusSoapMatchesConfig(t *testing.T) {
	configs.EnsureCwmpConfig()
	prevEmptyRPC := configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods
	prevNC := configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent
	t.Cleanup(func() {
		configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods = prevEmptyRPC
		configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent = prevNC
	})
	configs.GlobalConfig.Cwmp.EmptyPostSendGetRPCMethods = false
	configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent = true

	reg := session.NewRegistry()
	proc := NewProcessor(reg, nil)
	sid, sess := reg.GetOrCreateByCookie("")
	inf := informParsedMessage(1, "SN-NCCFG")
	if _, _, _, err := proc.handleInform(context.Background(), sess, sid, inf, inf.CWMPNS); err != nil {
		t.Fatal(err)
	}
	body1, _, nc1, err := proc.handleEmpty(context.Background(), sess, sid, emptyParsedMessage(), inf.CWMPNS)
	if err != nil {
		t.Fatal(err)
	}
	if !nc1 || len(body1) != 0 {
		t.Fatalf("first empty want noContent, nc=%v len=%d", nc1, len(body1))
	}
	body2, _, nc2, err := proc.handleEmpty(context.Background(), sess, sid, emptyParsedMessage(), inf.CWMPNS)
	if err != nil {
		t.Fatal(err)
	}
	if !nc2 || len(body2) != 0 {
		t.Fatalf("second empty want noContent, nc=%v len=%d", nc2, len(body2))
	}
	configs.GlobalConfig.Cwmp.EmptyPostIdleRespondNoContent = false
	bodySoap, _, ncSoap, err := proc.handleEmpty(context.Background(), sess, sid, emptyParsedMessage(), inf.CWMPNS)
	if err != nil {
		t.Fatal(err)
	}
	if ncSoap || len(bodySoap) == 0 {
		t.Fatalf("want SOAP when flag false, nc=%v len=%d", ncSoap, len(bodySoap))
	}
	if !strings.Contains(string(bodySoap), "soap-env:Envelope") {
		t.Fatalf("want Envelope, got=%s", string(bodySoap))
	}
}
