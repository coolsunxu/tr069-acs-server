package cwmp

import (
	"context"
	"os"
	"strings"
	"testing"

	"tr069-acs-server/configs"
	logger "tr069-acs-server/internal/log"
	"tr069-acs-server/internal/session"
)

// TestMain 初始化日志，避免 Processor 内 Infof 在 logger 未初始化时空指针。
func TestMain(m *testing.M) {
	logger.InitLogger()
	os.Exit(m.Run())
}

// TestHandleInform_InformResponseUsesAcsMaxEnvelopes 验证 InformResponse.MaxEnvelopes 取自配置，
// 与 Inform 中 CPE 声明的 MaxEnvelopes 解耦（TR-069 两字段语义相反方向）。
func TestHandleInform_InformResponseUsesAcsMaxEnvelopes(t *testing.T) {
	configs.EnsureCwmpConfig()
	prev := configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes
	t.Cleanup(func() { configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes = prev })
	configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes = 7

	reg := session.NewRegistry()
	proc := NewProcessor(reg, nil)
	sid, sess := reg.GetOrCreateByCookie("")
	parsed := informParsedMessage(99, "SN-ACS-MAX")
	body, _, _, err := proc.handleInform(context.Background(), sess, sid, parsed, parsed.CWMPNS)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "<MaxEnvelopes>7</MaxEnvelopes>") {
		t.Fatalf("InformResponse MaxEnvelopes want 7 from config, body=%s", string(body))
	}
	if strings.Contains(string(body), "<MaxEnvelopes>99</MaxEnvelopes>") {
		t.Fatal("must not echo CPE Inform MaxEnvelopes (99) in InformResponse")
	}
}

// TestHandleInform_InformResponseDefaultMaxEnvelopes 未配置或非法值时 InformResponse 至少为 1。
func TestHandleInform_InformResponseDefaultMaxEnvelopes(t *testing.T) {
	configs.EnsureCwmpConfig()
	prev := configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes
	t.Cleanup(func() { configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes = prev })
	configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes = 0

	reg := session.NewRegistry()
	proc := NewProcessor(reg, nil)
	sid, sess := reg.GetOrCreateByCookie("")
	parsed := informParsedMessage(50, "SN-DEFAULT")
	body, _, _, err := proc.handleInform(context.Background(), sess, sid, parsed, parsed.CWMPNS)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "<MaxEnvelopes>1</MaxEnvelopes>") {
		t.Fatalf("want default MaxEnvelopes 1, body=%s", string(body))
	}
}

// TestHandleInform_CpeMaxEnvelopesControlsSamePacketRPC CPE MaxEnvelopes>1 时才与 Inform 同包下发队列 RPC；
// InformResponse 仍用 ACS 配置值。
func TestHandleInform_CpeMaxEnvelopesControlsSamePacketRPC(t *testing.T) {
	configs.EnsureCwmpConfig()
	prev := configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes
	t.Cleanup(func() { configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes = prev })
	configs.GlobalConfig.Cwmp.InformResponseMaxEnvelopes = 3

	reg := session.NewRegistry()
	_ = reg.EnqueueRPC("SN-BUNDLE", session.QueuedRPC{
		Kind:           session.RPCGetParameterValues,
		ParameterNames: []string{"Device.DeviceInfo.SerialNumber"},
	})
	proc := NewProcessor(reg, nil)
	sid, sess := reg.GetOrCreateByCookie("")
	parsed := informParsedMessage(2, "SN-BUNDLE")
	body, _, _, err := proc.handleInform(context.Background(), sess, sid, parsed, parsed.CWMPNS)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "<cwmp:GetParameterValues") {
		t.Fatalf("cpeMaxEnv=2 should allow GPV in same response, body=%s", string(body))
	}
	if !strings.Contains(string(body), "<MaxEnvelopes>3</MaxEnvelopes>") {
		t.Fatalf("InformResponse should use acs max=3, body=%s", string(body))
	}
}

func informParsedMessage(cpeMaxEnvelopes int, serial string) *ParsedMessage {
	inf := &InformParsed{MaxEnvelopes: cpeMaxEnvelopes}
	inf.DeviceId.SerialNumber = serial
	inf.DeviceId.OUI = "000000"
	return &ParsedMessage{
		Kind:        KindInform,
		CWMPNS:      "urn:dslforum-org:cwmp-1-0",
		CPEHeaderID: "cpe-msg-1",
		Inform:      inf,
	}
}
