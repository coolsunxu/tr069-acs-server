package cwmp

import (
	"strings"
	"testing"
)

// TestParseMessage_GetParameterNamesResponse 验证可识别 CPE 上行的 GetParameterNamesResponse 并解析 ParameterList。
func TestParseMessage_GetParameterNamesResponse(t *testing.T) {
	body := `<?xml version="1.0"?>
<soap-env:Envelope xmlns:soap-env="http://schemas.xmlsoap.org/soap/envelope/" xmlns:cwmp="urn:dslforum-org:cwmp-1-0">
<soap-env:Header><cwmp:ID>gpn-req-1</cwmp:ID></soap-env:Header>
<soap-env:Body>
<cwmp:GetParameterNamesResponse>
<cwmp:ParameterList>
<cwmp:ParameterInfoStruct>
<cwmp:Name>Device.DeviceInfo.</cwmp:Name>
<cwmp:Writable>1</cwmp:Writable>
</cwmp:ParameterInfoStruct>
<cwmp:ParameterInfoStruct>
<cwmp:Name>Device.DeviceInfo.SerialNumber</cwmp:Name>
<cwmp:Writable>0</cwmp:Writable>
</cwmp:ParameterInfoStruct>
</cwmp:ParameterList>
</cwmp:GetParameterNamesResponse>
</soap-env:Body>
</soap-env:Envelope>`
	pm, err := ParseMessage([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if pm.Kind != KindGetParameterNamesResponse {
		t.Fatalf("kind want %v got %v", KindGetParameterNamesResponse, pm.Kind)
	}
	if pm.CPEHeaderID != "gpn-req-1" {
		t.Fatalf("header id want gpn-req-1 got %q", pm.CPEHeaderID)
	}
	if pm.GPNResp == nil || len(pm.GPNResp.ParameterList.Items) != 2 {
		t.Fatalf("want 2 items, gpn=%v", pm.GPNResp)
	}
	if pm.GPNResp.ParameterList.Items[0].Name != "Device.DeviceInfo." {
		t.Fatalf("item0 name: %q", pm.GPNResp.ParameterList.Items[0].Name)
	}
	if pm.GPNResp.ParameterList.Items[0].Writable != "1" {
		t.Fatalf("item0 writable raw: %q", pm.GPNResp.ParameterList.Items[0].Writable)
	}
}

// TestGetParameterNamesFragment 验证下行片段含 ParameterPath 与 NextLevel。
func TestGetParameterNamesFragment(t *testing.T) {
	s := GetParameterNamesFragment(`Device.DeviceInfo.`, true)
	if !strings.Contains(s, "<ParameterPath>Device.DeviceInfo.</ParameterPath>") {
		t.Fatalf("missing path: %s", s)
	}
	if !strings.Contains(s, "<NextLevel>true</NextLevel>") {
		t.Fatalf("missing nextLevel true: %s", s)
	}
	s2 := GetParameterNamesFragment("InternetGatewayDevice.", false)
	if !strings.Contains(s2, "<NextLevel>false</NextLevel>") {
		t.Fatalf("missing nextLevel false: %s", s2)
	}
}
