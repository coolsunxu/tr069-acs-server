package cwmp

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// BuildSOAPResponse 组装 SOAP 1.1 Envelope：Header 中 cwmp:ID 为 cpeRequestID（或调用方指定），Body 由多个内联片段拼接。
// 前缀使用 soap-env / soap-enc，与常见 CPE（如 Inform 中的命名习惯）一致，避免部分嵌入式栈因前缀不同无法解析下行报文。
func BuildSOAPResponse(cwmpNS, headerID string, bodyParts ...string) []byte {
	ns := cwmpNS
	if ns == "" {
		ns = DefaultCWMPNamespace
	}
	id := strings.TrimSpace(headerID)
	if id == "" {
		id = uuid.NewString()
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	b.WriteString(`<soap-env:Envelope xmlns:soap-env="http://schemas.xmlsoap.org/soap/envelope/" `)
	b.WriteString(`xmlns:soap-enc="http://schemas.xmlsoap.org/soap/encoding/" `)
	b.WriteString(`xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" `)
	b.WriteString(`xmlns:xsd="http://www.w3.org/2001/XMLSchema" `)
	b.WriteString(`xmlns:cwmp="`)
	b.WriteString(ns)
	b.WriteString(`">`)
	b.WriteString(`<soap-env:Header><cwmp:ID soap-env:mustUnderstand="1">`)
	b.WriteString(escapeXMLText(id))
	b.WriteString(`</cwmp:ID></soap-env:Header><soap-env:Body>`)
	for _, p := range bodyParts {
		b.WriteString(p)
	}
	b.WriteString(`</soap-env:Body></soap-env:Envelope>`)
	return []byte(b.String())
}

// InformResponseFragment 生成 InformResponse 的 Body 片段；maxEnvelopes 为 ACS 在单次 CPE 上行请求中可接收的报文条数（至少为 1，见 cwmp.informResponseMaxEnvelopes）。
func InformResponseFragment(maxEnvelopes int) string {
	if maxEnvelopes <= 0 {
		maxEnvelopes = 1
	}
	return fmt.Sprintf(
		`<cwmp:InformResponse><MaxEnvelopes>%d</MaxEnvelopes></cwmp:InformResponse>`,
		maxEnvelopes,
	)
}

// GetParameterNamesFragment 生成 GetParameterNames 的 Body 片段（TR-069 ParameterPath / NextLevel）。
func GetParameterNamesFragment(parameterPath string, nextLevel bool) string {
	nl := "false"
	if nextLevel {
		nl = "true"
	}
	return `<cwmp:GetParameterNames><ParameterPath>` + escapeXMLText(parameterPath) +
		`</ParameterPath><NextLevel>` + nl + `</NextLevel></cwmp:GetParameterNames>`
}

// GetParameterValuesFragment 生成 GetParameterValues 的 Body 片段；names 为空时调用方不应组包。
func GetParameterValuesFragment(names []string) string {
	n := len(names)
	var b strings.Builder
	b.WriteString(`<cwmp:GetParameterValues><ParameterNames `)
	b.WriteString(`soap-enc:arrayType="xsd:string[`)
	b.WriteString(fmt.Sprintf("%d", n))
	b.WriteString(`]">`)
	for _, name := range names {
		b.WriteString(`<string>`)
		b.WriteString(escapeXMLText(name))
		b.WriteString(`</string>`)
	}
	b.WriteString(`</ParameterNames></cwmp:GetParameterValues>`)
	return b.String()
}

// SetParameterValuesFragment 生成 SetParameterValues 的 Body 片段；parameterKey 为空时自动生成。
func SetParameterValuesFragment(pairs []ParameterPair, parameterKey string) string {
	if parameterKey == "" {
		parameterKey = uuid.NewString()
	}
	n := len(pairs)
	var b strings.Builder
	b.WriteString(`<cwmp:SetParameterValues><ParameterList `)
	b.WriteString(`soap-enc:arrayType="cwmp:ParameterValueStruct[`)
	b.WriteString(fmt.Sprintf("%d", n))
	b.WriteString(`]">`)
	for _, p := range pairs {
		b.WriteString(`<ParameterValueStruct><Name>`)
		b.WriteString(escapeXMLText(p.Name))
		b.WriteString(`</Name><Value xsi:type="xsd:string">`)
		b.WriteString(escapeXMLText(p.Value))
		b.WriteString(`</Value></ParameterValueStruct>`)
	}
	b.WriteString(`</ParameterList><ParameterKey>`)
	b.WriteString(escapeXMLText(parameterKey))
	b.WriteString(`</ParameterKey></cwmp:SetParameterValues>`)
	return b.String()
}

// RebootFragment 生成 Reboot 的 Body 片段；commandKey 为空时自动生成唯一键。
func RebootFragment(commandKey string) string {
	if commandKey == "" {
		commandKey = "acs-reboot-" + uuid.NewString()
	}
	return `<cwmp:Reboot><CommandKey>` + escapeXMLText(commandKey) + `</CommandKey></cwmp:Reboot>`
}

// GetRPCMethodsFragment 生成 GetRPCMethods 的 Body 片段，用于 CPE 首包无方法时的探测。
func GetRPCMethodsFragment() string {
	return `<cwmp:GetRPCMethods></cwmp:GetRPCMethods>`
}

// AddObjectFragment 生成 AddObject 的 Body 片段；parameterKey 为空时自动生成。
func AddObjectFragment(objectName, parameterKey string) string {
	if parameterKey == "" {
		parameterKey = uuid.NewString()
	}
	return `<cwmp:AddObject><ObjectName>` + escapeXMLText(objectName) +
		`</ObjectName><ParameterKey>` + escapeXMLText(parameterKey) +
		`</ParameterKey></cwmp:AddObject>`
}

// DeleteObjectFragment 生成 DeleteObject 的 Body 片段（ObjectName 为待删对象完整路径）。
func DeleteObjectFragment(objectName string) string {
	return `<cwmp:DeleteObject><ObjectName>` + escapeXMLText(objectName) +
		`</ObjectName></cwmp:DeleteObject>`
}

// ParameterPair 表示 SetParameterValues 中一对路径与取值。
type ParameterPair struct {
	Name  string
	Value string
}

// escapeXMLText 对文本节点做 XML 转义，防止破坏 Envelope 结构。
func escapeXMLText(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	return s
}
