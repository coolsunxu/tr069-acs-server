package cwmp

import "encoding/xml"

// ParsedKind 表示 CPE 上行 SOAP Body 中识别出的 CWMP 消息类型。
type ParsedKind int

const (
	// KindUnknown 表示无法识别或非 CWMP 消息。
	KindUnknown ParsedKind = iota
	// KindInform 表示 CPE 上报 Inform。
	KindInform
	// KindGetParameterNamesResponse 表示 CPE 对 GetParameterNames 的响应。
	KindGetParameterNamesResponse
	// KindGetParameterValuesResponse 表示 CPE 对 GetParameterValues 的响应。
	KindGetParameterValuesResponse
	// KindSetParameterValuesResponse 表示 CPE 对 SetParameterValues 的响应。
	KindSetParameterValuesResponse
	// KindGetRPCMethodsResponse 表示 CPE 对 GetRPCMethods 的响应。
	KindGetRPCMethodsResponse
	// KindAddObjectResponse 表示 CPE 对 AddObject 的响应。
	KindAddObjectResponse
	// KindDeleteObjectResponse 表示 CPE 对 DeleteObject 的响应。
	KindDeleteObjectResponse
	// KindSOAPFault 表示 Body 中为 soap-env:Fault（如方法不支持），非 CWMP 方法体。
	KindSOAPFault
	// KindEmpty 表示 Body 中无有效 CWMP 方法元素。
	KindEmpty
)

// ParsedMessage 为一次 CPE HTTP POST 解析后的结构化结果。
type ParsedMessage struct {
	Kind        ParsedKind
	CWMPNS      string
	CPEHeaderID string
	Inform      *InformParsed
	GPNResp     *GPNRespParsed
	GPVResp     *GPVRespParsed
	SPVResp     *SPVRespParsed
	AddObjResp  *AddObjectRespParsed
	DelObjResp  *DeleteObjectRespParsed
}

// InformParsed 为 Inform 中 ACS 关心的子集字段。
type InformParsed struct {
	DeviceId struct {
		Manufacturer string `xml:"Manufacturer"`
		OUI          string `xml:"OUI"`
		ProductClass string `xml:"ProductClass"`
		SerialNumber string `xml:"SerialNumber"`
	} `xml:"DeviceId"`
	MaxEnvelopes int `xml:"MaxEnvelopes"`
	RetryCount   int `xml:"RetryCount"`
}

// ParameterInfoItem 为 GetParameterNamesResponse 中 ParameterInfoStruct（Writable 为 CPE 原文，兼容 0/1/true/false）。
type ParameterInfoItem struct {
	Name     string `xml:"Name"`
	Writable string `xml:"Writable"`
}

// GPNRespParsed 为 GetParameterNamesResponse 解析结果。
type GPNRespParsed struct {
	ParameterList struct {
		Items []ParameterInfoItem `xml:"ParameterInfoStruct"`
	} `xml:"ParameterList"`
}

// GPVItem 为 GetParameterValuesResponse 中单个参数项。
type GPVItem struct {
	Name  string `xml:"Name"`
	Value string `xml:"Value"`
}

// GPVRespParsed 为 GetParameterValuesResponse 解析结果。
// 部分实现使用 ParameterList，部分使用 ParameterValueList；二者任一命中即可填充 Items。
type GPVRespParsed struct {
	ParameterList struct {
		Items []GPVItem `xml:"ParameterValueStruct"`
	} `xml:"ParameterList"`
	ParameterValueList struct {
		Items []GPVItem `xml:"ParameterValueStruct"`
	} `xml:"ParameterValueList"`
	Status int `xml:"Status"`
}

// SPVRespParsed 为 SetParameterValuesResponse 解析结果。
type SPVRespParsed struct {
	Status int `xml:"Status"`
}

// AddObjectRespParsed 为 AddObjectResponse 解析结果（InstanceNumber 为新建实例号）。
type AddObjectRespParsed struct {
	InstanceNumber int `xml:"InstanceNumber"`
	Status         int `xml:"Status"`
}

// DeleteObjectRespParsed 为 DeleteObjectResponse 解析结果。
type DeleteObjectRespParsed struct {
	Status int `xml:"Status"`
}

// soapDoc 为解码 CPE 上行 SOAP 使用的内部结构（仅本地元素名匹配，忽略前缀）。
type soapDoc struct {
	XMLName xml.Name `xml:"Envelope"`
	Header  struct {
		ID string `xml:"ID"`
	} `xml:"Header"`
	Body struct {
		Inform                     *InformParsed           `xml:"Inform"`
		GetParameterNamesResponse  *GPNRespParsed          `xml:"GetParameterNamesResponse"`
		GetParameterValuesResponse *GPVRespParsed          `xml:"GetParameterValuesResponse"`
		SetParameterValuesResponse *SPVRespParsed          `xml:"SetParameterValuesResponse"`
		GetRPCMethodsResponse      *struct{}               `xml:"GetRPCMethodsResponse"`
		AddObjectResponse          *AddObjectRespParsed    `xml:"AddObjectResponse"`
		DeleteObjectResponse       *DeleteObjectRespParsed `xml:"DeleteObjectResponse"`
		// Fault 为 CPE 返回的 SOAP 1.1 Fault（genieacs-sim 等为 soap-env:Fault）。
		// 必须写明信封命名空间 URI，否则 encoding/xml 在部分报文下无法填入指针，会被误判为「空 CWMP」。
		Fault *struct{} `xml:"http://schemas.xmlsoap.org/soap/envelope/ Fault"`
	} `xml:"Body"`
}
