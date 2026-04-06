package session

import (
	"testing"
)

// TestEnqueueRPC_OnlineSessionUsesPendingQueue 验证已绑定 HTTP 会话（SessionID 非空）时入队走 PendingQueue，占位会话走 OfflineQueue。
func TestEnqueueRPC_OnlineSessionUsesPendingQueue(t *testing.T) {
	r := NewRegistry()
	sn := "SN-TEST-001"
	rpc := QueuedRPC{Kind: RPCGetParameterValues, ParameterNames: []string{"Device.X."}}

	if err := r.EnqueueRPC(sn, rpc); err != nil {
		t.Fatal(err)
	}
	ds := r.bySerial[sn]
	ds.Lock()
	off1, pend1 := len(ds.OfflineQueue), len(ds.PendingQueue)
	ds.Unlock()
	if off1 != 1 || pend1 != 0 {
		t.Fatalf("placeholder want offline=1 pending=0, got offline=%d pending=%d", off1, pend1)
	}

	ds.SessionID = "cookie-sid-1"
	if err := r.EnqueueRPC(sn, QueuedRPC{Kind: RPCGetParameterNames, ParameterPath: "Device."}); err != nil {
		t.Fatal(err)
	}
	ds.Lock()
	off2, pend2 := len(ds.OfflineQueue), len(ds.PendingQueue)
	ds.Unlock()
	if off2 != 1 || pend2 != 1 {
		t.Fatalf("online want offline=1 pending=1, got offline=%d pending=%d", off2, pend2)
	}
}
