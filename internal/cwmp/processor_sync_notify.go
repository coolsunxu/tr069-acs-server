package cwmp

import (
	"strings"

	"tr069-acs-server/internal/session"
)

// completeSyncGPN 在收到 GetParameterNamesResponse 后，用 CPE 上行 Header 的 ID 唤醒北向同步等待（若有）。
func (p *Processor) completeSyncGPN(parsed *ParsedMessage) {
	if p.Waiter == nil {
		return
	}
	id := strings.TrimSpace(parsed.CPEHeaderID)
	if id == "" {
		return
	}
	var infos []session.ParameterInfoKV
	if parsed.GPNResp != nil {
		for _, it := range parsed.GPNResp.ParameterList.Items {
			infos = append(infos, session.ParameterInfoKV{
				Name:     it.Name,
				Writable: parseCWMPBoolText(it.Writable),
			})
		}
	}
	p.Waiter.Complete(id, session.SyncResult{
		RPC:            session.RPCGetParameterNames,
		OK:             true,
		ParameterInfos: infos,
	})
}

// parseCWMPBoolText 将 CPE 常见 Writable 文本（0/1、true/false 等）解析为 bool。
func parseCWMPBoolText(s string) bool {
	t := strings.TrimSpace(strings.ToLower(s))
	return t == "1" || t == "true" || t == "yes"
}

// completeSyncGPV 在收到 GetParameterValuesResponse 后，用 CPE 上行 Header 的 ID 唤醒北向同步等待（若有）。
// 参数列表取自 ParameterList 或 ParameterValueList 中其一。
func (p *Processor) completeSyncGPV(parsed *ParsedMessage) {
	if p.Waiter == nil {
		return
	}
	id := strings.TrimSpace(parsed.CPEHeaderID)
	if id == "" {
		return
	}
	var params []session.ParamKV
	if parsed.GPVResp != nil {
		items := parsed.GPVResp.ParameterList.Items
		if len(items) == 0 {
			items = parsed.GPVResp.ParameterValueList.Items
		}
		for _, it := range items {
			params = append(params, session.ParamKV{Name: it.Name, Value: it.Value})
		}
	}
	p.Waiter.Complete(id, session.SyncResult{
		RPC:        session.RPCGetParameterValues,
		OK:         true,
		Parameters: params,
	})
}

// completeSyncSPV 在 SetParameterValuesResponse 后投递 Status，供北向 JSON 使用。
func (p *Processor) completeSyncSPV(parsed *ParsedMessage) {
	if p.Waiter == nil || parsed.SPVResp == nil {
		return
	}
	id := strings.TrimSpace(parsed.CPEHeaderID)
	if id == "" {
		return
	}
	p.Waiter.Complete(id, session.SyncResult{
		RPC:    session.RPCSetParameterValues,
		OK:     true,
		Status: parsed.SPVResp.Status,
	})
}

// completeSyncAddObject 在 AddObjectResponse 后投递实例号与 Status。
func (p *Processor) completeSyncAddObject(parsed *ParsedMessage) {
	if p.Waiter == nil || parsed.AddObjResp == nil {
		return
	}
	id := strings.TrimSpace(parsed.CPEHeaderID)
	if id == "" {
		return
	}
	r := parsed.AddObjResp
	p.Waiter.Complete(id, session.SyncResult{
		RPC:            session.RPCAddObject,
		OK:             true,
		Status:         r.Status,
		InstanceNumber: r.InstanceNumber,
	})
}

// completeSyncDeleteObject 在 DeleteObjectResponse 后投递 Status。
func (p *Processor) completeSyncDeleteObject(parsed *ParsedMessage) {
	if p.Waiter == nil || parsed.DelObjResp == nil {
		return
	}
	id := strings.TrimSpace(parsed.CPEHeaderID)
	if id == "" {
		return
	}
	p.Waiter.Complete(id, session.SyncResult{
		RPC:    session.RPCDeleteObject,
		OK:     true,
		Status: parsed.DelObjResp.Status,
	})
}
