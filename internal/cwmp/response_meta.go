package cwmp

import "bytes"

// ResponseCarriesDownstreamRPC 判断下行 XML 是否含有 ACS 发往 CPE 的 RPC（与纯 InformResponse/空 Body 区分）。
// 用于可选地对该类响应使用 Connection: close，以兼容部分在 keep-alive 上无法继续发 POST 的嵌入式客户端。
func ResponseCarriesDownstreamRPC(resp []byte) bool {
	if len(resp) == 0 {
		return false
	}
	return bytes.Contains(resp, []byte("<cwmp:GetParameterNames>")) ||
		bytes.Contains(resp, []byte("<cwmp:GetParameterValues")) ||
		bytes.Contains(resp, []byte("<cwmp:SetParameterValues")) ||
		bytes.Contains(resp, []byte("<cwmp:AddObject")) ||
		bytes.Contains(resp, []byte("<cwmp:DeleteObject")) ||
		bytes.Contains(resp, []byte("<cwmp:Reboot")) ||
		bytes.Contains(resp, []byte("<cwmp:GetRPCMethods"))
}
