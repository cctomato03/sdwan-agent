package agent

import "time"

// AgentStatus 本地管理界面展示的运行状态快照。
type AgentStatus struct {
	Phase         string             `json:"phase"` // starting|enrolling|ready|waiting|blocked|error
	Message       string             `json:"message"`
	Enrollment    string             `json:"enrollment,omitempty"` // pending_approval|claimed|not_enrolled
	NodeID        uint64             `json:"nodeId,omitempty"`
	NodeStatus    string             `json:"nodeStatus,omitempty"`
	DeviceID      string             `json:"deviceId,omitempty"`
	Address       string             `json:"address,omitempty"`
	LastHeartbeat *time.Time         `json:"lastHeartbeat,omitempty"`
	Networks      []NetworkStatus    `json:"networks"`
	Authorization *authorizationInfo `json:"authorization,omitempty"`
}

// NetworkStatus 单个虚拟网络的运行状态。
type NetworkStatus struct {
	NetworkID      uint64 `json:"networkId"`
	VirtualIP      string `json:"virtualIp"`
	Role           string `json:"role"`
	ConfigVersion  int64  `json:"configVersion"`
	AppliedVersion int64  `json:"appliedVersion,omitempty"`
	Applied        bool   `json:"applied"`
}

// setStatus 更新运行状态（本地 Web 并发读取）。
func (a *Agent) setStatus(phase, message string) {
	a.statusMu.Lock()
	defer a.statusMu.Unlock()
	a.status.Phase = phase
	a.status.Message = message
}

func (a *Agent) setEnrollmentStatus(phase, message, enrollment string) {
	a.statusMu.Lock()
	defer a.statusMu.Unlock()
	a.status.Phase = phase
	a.status.Message = message
	a.status.Enrollment = enrollment
}

// Status 返回状态快照并补齐设备标识/运行期信息。
func (a *Agent) Status() AgentStatus {
	a.statusMu.RLock()
	st := a.status
	st.Networks = append([]NetworkStatus(nil), a.status.Networks...)
	a.statusMu.RUnlock()
	st.DeviceID = a.deviceID
	if len(st.Networks) == 0 {
		st.Networks = []NetworkStatus{}
	}
	return st
}

// IsEnrolled reports whether the agent has a control-plane-issued node identity.
// This lets the local UI recognize nodes provisioned through YAML or a bootstrap
// script even when the local registration wizard was never used.
func (a *Agent) IsEnrolled() bool {
	st := a.Status()
	return st.NodeID != 0 && st.Enrollment == "claimed"
}

// updateStatusAfterCycle 心跳成功后刷新节点状态、地址、授权与网络列表。
func (a *Agent) updateStatusAfterCycle(hb *heartbeatResult, reportIP string) {
	a.statusMu.Lock()
	defer a.statusMu.Unlock()
	now := time.Now()
	a.status.Phase = "ready"
	a.status.Message = "运行中"
	a.status.NodeID = hb.NodeID
	a.status.NodeStatus = hb.NodeStatus
	a.status.Address = reportIP
	a.status.LastHeartbeat = &now
	a.status.Authorization = hb.Authorization
	networks := make([]NetworkStatus, 0, len(hb.Networks))
	for _, n := range hb.Networks {
		appliedVersion := a.state.AppliedVersions[versionKey(n.NetworkID)]
		networks = append(networks, NetworkStatus{
			NetworkID: n.NetworkID, VirtualIP: n.VirtualIP, Role: n.Role,
			ConfigVersion: n.ConfigVersion, AppliedVersion: appliedVersion, Applied: appliedVersion > 0,
		})
	}
	a.status.Networks = networks
}
