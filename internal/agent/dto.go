package agent

// 本文件把 Agent 侧的 wire 类型统一指向 internal/protocol。
// 控制面仓库持有同一份协议副本；两侧字段与 JSON 标签必须逐字节一致。

import "github.com/cctomato03/sdwan-agent/internal/protocol"

type enrollSubmitReq = protocol.EnrollSubmitReq
type enrollClaimReq = protocol.EnrollClaimReq
type enrollClaimResult = protocol.EnrollClaimResult
type nodeCredential = protocol.NodeCredential
type authorizationInfo = protocol.AgentAuthorization

type heartbeatReq = protocol.HeartbeatReq
type heartbeatNetwork = protocol.HeartbeatNetwork
type heartbeatResult = protocol.HeartbeatResult

type agentConfigReq = protocol.AgentConfigReq
type agentConfigResult = protocol.AgentConfigResult
type configAckReq = protocol.ConfigAckReq
type credentialResult = protocol.CredentialResult
