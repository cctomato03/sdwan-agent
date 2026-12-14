import axios from 'axios'

export const http = axios.create({
  baseURL: '',
  timeout: 15000,
  withCredentials: true,
})

http.interceptors.response.use(
  (resp) => resp,
  (err) => {
    if (err?.response?.status === 401 && !location.hash.includes('/login')) {
      location.hash = '#/login'
    }
    return Promise.reject(err)
  },
)

export interface Authorization {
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

export interface NetworkState {
  networkId: string
  configVersion: number
  virtualIp: string
  role: string
  appliedVersion?: number
  state?: string
}

export interface Status {
  code: string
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
  networks: NetworkState[] | null
  authorization: Authorization | null
}

export interface DeviceInfo {
  code: string
  hostname: string
  os: string
  arch: string
  kernel: string
  uptime: string
  deviceId: string
  interfaces: {
    name: string
    addresses: string[]
    up: boolean
    loopback: boolean
  }[]
}

export interface LogLine {
  time: string
  level: string
  message: string
  attrs?: string
}

export interface VersionInfo {
  code: string
  agentVersion: string
  nebulaVersion: string
  protocolVersion: number
  goVersion: string
}

export const api = {
  status: () => http.get<Status>('/api/status').then((r) => r.data),
  device: () => http.get<DeviceInfo>('/api/device').then((r) => r.data),
  logs: (limit = 200) =>
    http.get<{ code: string; lines: LogLine[] }>('/api/logs', { params: { limit } }).then((r) => r.data),
  version: () => http.get<VersionInfo>('/api/version').then((r) => r.data),
  login: (pin: string) => http.post('/api/login', { pin }),
  logout: () => http.post('/api/logout'),
  saveConfig: (controllerUrl: string, enrollToken: string) =>
    http.post('/api/config', { controllerUrl, enrollToken }),
  restart: () => http.post('/api/restart'),
  changePin: (oldPin: string, newPin: string) =>
    http.post('/api/pin', { oldPin, newPin }),
}
