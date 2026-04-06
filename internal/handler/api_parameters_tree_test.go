package handler

import (
	"reflect"
	"testing"

	"tr069-acs-server/internal/session"
)

// TestParentObjectPathAndShortName 验证叶子全路径到父对象路径与短名的拆分。
func TestParentObjectPathAndShortName(t *testing.T) {
	tests := []struct {
		leaf   string
		parent string
		short  string
		ok     bool
	}{
		{"Device.WiFi.AccessPoint.1.Enable", "Device.WiFi.AccessPoint.1.", "Enable", true},
		{"InternetGatewayDevice.DeviceInfo.SerialNumber", "InternetGatewayDevice.DeviceInfo.", "SerialNumber", true},
		{"Enable", "", "", false},
		{".Enable", ".", "Enable", true},
	}
	for _, tc := range tests {
		p, s, ok := parentObjectPathAndShortName(tc.leaf)
		if ok != tc.ok || p != tc.parent || s != tc.short {
			t.Fatalf("leaf=%q want parent=%q short=%q ok=%v; got parent=%q short=%q ok=%v",
				tc.leaf, tc.parent, tc.short, tc.ok, p, s, ok)
		}
	}
}

// TestShortParamNameUnderObject 验证相对对象前缀的短名或回退最后一段。
func TestShortParamNameUnderObject(t *testing.T) {
	if got := shortParamNameUnderObject("Device.WiFi.AP.1.Enable", "Device.WiFi.AP.1."); got != "Enable" {
		t.Fatalf("want Enable, got %q", got)
	}
	if got := shortParamNameUnderObject("X.Y.Z", "Other."); got != "Z" {
		t.Fatalf("fallback want Z, got %q", got)
	}
}

// TestSplitGPNParameterInfos 验证 GPN 返回项按尾点分为子对象与叶子（与 walkObject 分类一致）。
func TestSplitGPNParameterInfos(t *testing.T) {
	infos := []session.ParameterInfoKV{
		{Name: "Device.WiFi.AccessPoint.1.Enable"},
		{Name: "Device.WiFi.AccessPoint.1.AssociationCount."},
		{Name: "  "},
		{Name: "Device.WiFi.AccessPoint.1.Status"},
	}
	sub, leaf := splitGPNParameterInfos(infos)
	wantSub := []string{"Device.WiFi.AccessPoint.1.AssociationCount."}
	wantLeaf := []string{"Device.WiFi.AccessPoint.1.Enable", "Device.WiFi.AccessPoint.1.Status"}
	if !reflect.DeepEqual(sub, wantSub) {
		t.Fatalf("subObjs want %#v got %#v", wantSub, sub)
	}
	if !reflect.DeepEqual(leaf, wantLeaf) {
		t.Fatalf("leafFull want %#v got %#v", wantLeaf, leaf)
	}
}

// TestNormalizeInputPaths 验证 paths 去空白与去空串。
func TestNormalizeInputPaths(t *testing.T) {
	got := normalizeInputPaths([]string{"  A. ", "", "B.", "\t"})
	want := []string{"A.", "B."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("want %#v got %#v", want, got)
	}
}
