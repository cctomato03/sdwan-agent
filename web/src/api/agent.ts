import request from '@/utils/http'

/** 设备唯一标识与连接状态 */
export interface AgentStatus {
  deviceId: string
  sn: string
  hostname: string
  controllerUrl: string
  enrollTokenSet: boolean
  phase: string
  message: string
  enrollment: string
  nodeId: string
  nodeStatus: string
  lastHeartbeat: string | null
  networks: AgentNetwork[] | null
  authorization: AgentAuthorization | null
}

export interface AgentNetwork {
  networkId: number | string
  configVersion: number
  virtualIp: string
  role: string
  appliedVersion?: number
  applied: boolean
}

export interface AgentAuthorization {
  registered: boolean
  required: boolean
  deviceId: string
  status: string
  modelCode: string
  modelName: string
  project: string
  customer: string
  warehouse: string
  warrantyUntil?: string
}

export interface AgentDevice {
  hostname: string
  os: string
  arch: string
  kernel: string
  uptime: string
  deviceId: string
  interfaces: AgentInterface[]
}

export interface AgentInterface {
  name: string
  addresses: string[] | null
  up: boolean
  loopback: boolean
}

export interface AgentLogLine {
  time: string
  level: string
  message: string
  attrs?: string
}

export interface AgentVersionInfo {
  agentVersion: string
  nebulaVersion: string
  protocolVersion: number
  goVersion: string
}

export function fetchAgentStatus() {
  return request.get<AgentStatus>({ url: '/api/v1/agent/status' })
}

export function saveAgentConnection(controllerUrl: string, enrollToken: string) {
  return request.post<null>({
    url: '/api/v1/agent/config',
    data: { controllerUrl, enrollToken },
    successMessage: '已保存，Agent 正在重启',
    showSuccessMessage: true
  })
}

export function restartAgent() {
  return request.post<null>({
    url: '/api/v1/agent/restart',
    successMessage: 'Agent 正在重启',
    showSuccessMessage: true
  })
}

export function fetchAgentDevice() {
  return request.get<AgentDevice>({ url: '/api/v1/agent/device' })
}

export function fetchAgentLogs(limit = 200) {
  return request.get<{ lines: AgentLogLine[] }>({
    url: '/api/v1/agent/logs',
    params: { limit }
  })
}

export function fetchAgentVersion() {
  return request.get<AgentVersionInfo>({ url: '/api/v1/agent/version' })
}

export function changeAgentPin(oldPin: string, newPin: string) {
  return request.post<null>({
    url: '/api/v1/agent/pin',
    data: { oldPin, newPin },
    successMessage: '管理口令已修改',
    showSuccessMessage: true
  })
}

/** 现场注册状态（未注册时只显示注册页） */
export interface RegistrationState {
  registered: boolean
  deviceId: string
  hostname: string
  controllerUrl?: string
  registeredAt?: string | null
  tokenHint?: string
}

export function fetchRegistration() {
  return request.get<RegistrationState>({ url: '/api/v1/public/registration' })
}

export function submitRegistration(controllerUrl: string, enrollToken: string) {
  return request.post<{ message: string; registered: boolean }>({
    url: '/api/v1/public/registration',
    data: { controllerUrl, enrollToken }
  })
}

export function rollbackRegistration(password: string) {
  return request.post<{ message: string; registered: boolean }>({
    url: '/api/v1/agent/rollback',
    data: { password, confirm: 'ROLLBACK' }
  })
}
