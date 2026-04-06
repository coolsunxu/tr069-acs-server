package cwmp

import (
	"bytes"
	"encoding/xml"
	"strings"
)

// DefaultCWMPNamespace 为构造下行 SOAP 时使用的默认 CWMP 命名空间（1.0）。
const DefaultCWMPNamespace = "urn:dslforum-org:cwmp-1-0"

// ParseMessage 解析 CPE 上行的 SOAP/CWMP 报文，识别 Body 内方法类型并抽取 Header 中的 cwmp:ID。
// Body 内为 soap-env:Fault 时返回 KindSOAPFault；若 Unmarshal 未填入 Fault 指针，则由 fallbackIsSOAPFault 按正文兜底，避免误判为 KindEmpty。
func ParseMessage(body []byte) (*ParsedMessage, error) {
	trim := bytes.TrimSpace(body)
	if len(trim) == 0 {
		return &ParsedMessage{Kind: KindEmpty, CWMPNS: DefaultCWMPNamespace}, nil
	}
	var doc soapDoc
	if err := xml.Unmarshal(trim, &doc); err != nil {
		return nil, err
	}
	out := &ParsedMessage{
		CPEHeaderID: strings.TrimSpace(doc.Header.ID),
		CWMPNS:      inferCWMPNS(trim),
	}
	switch {
	case doc.Body.Inform != nil:
		out.Kind = KindInform
		out.Inform = doc.Body.Inform
	case doc.Body.GetParameterNamesResponse != nil:
		out.Kind = KindGetParameterNamesResponse
		out.GPNResp = doc.Body.GetParameterNamesResponse
	case doc.Body.GetParameterValuesResponse != nil:
		out.Kind = KindGetParameterValuesResponse
		out.GPVResp = doc.Body.GetParameterValuesResponse
	case doc.Body.SetParameterValuesResponse != nil:
		out.Kind = KindSetParameterValuesResponse
		out.SPVResp = doc.Body.SetParameterValuesResponse
	case doc.Body.GetRPCMethodsResponse != nil:
		out.Kind = KindGetRPCMethodsResponse
	case doc.Body.AddObjectResponse != nil:
		out.Kind = KindAddObjectResponse
		out.AddObjResp = doc.Body.AddObjectResponse
	case doc.Body.DeleteObjectResponse != nil:
		out.Kind = KindDeleteObjectResponse
		out.DelObjResp = doc.Body.DeleteObjectResponse
	case doc.Body.Fault != nil:
		out.Kind = KindSOAPFault
	default:
		if fallbackIsSOAPFault(trim) {
			out.Kind = KindSOAPFault
		} else {
			out.Kind = KindEmpty
		}
	}
	if out.CWMPNS == "" {
		out.CWMPNS = DefaultCWMPNamespace
	}
	return out, nil
}

// inferCWMPNS 从原始 XML 文本中提取首个 urn:dslforum-org:cwmp-* 命名空间 URI。
func inferCWMPNS(body []byte) string {
	s := string(body)
	idx := strings.Index(s, "urn:dslforum-org:cwmp-")
	if idx < 0 {
		return ""
	}
	end := idx
	for end < len(s) && s[end] != '"' && s[end] != '\'' && s[end] != '>' && !isSpace(s[end]) {
		end++
	}
	if end > idx {
		return s[idx:end]
	}
	return ""
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// fallbackIsSOAPFault 在 xml.Unmarshal 未填入 Body.Fault 时，按正文特征识别 SOAP Fault。
// 避免将含 soap-env:Fault 的上行误判为 KindEmpty，从而在 emptyPostSendGetRPCMethods=true 时与 CPE 形成 Fault↔GetRPCMethods 死循环。
func fallbackIsSOAPFault(body []byte) bool {
	s := string(body)
	if !strings.Contains(s, "FaultCode") {
		return false
	}
	if strings.Contains(s, "soap-env:Fault") || strings.Contains(s, "SOAP-ENV:Fault") {
		return true
	}
	return strings.Contains(s, "schemas.xmlsoap.org/soap/envelope/") &&
		strings.Contains(s, ":Fault")
}
