import request from '@/utils/http'

/* ------------------------------ 主机管理 ------------------------------ */

export interface HostSystemInfo {
  hostname: string
  os: string
  kernel: string
  arch: string
  cpuModel: string
  cpuCores: number
  bootTime: string
  uptime: string
  uptimeSec: number
  memTotal: number
  memAvailable: number
  swapTotal: number
  swapFree: number
  diskTotal: number
  diskFree: number
  diskUsed: number
  time: string
  timezone: string
}

export interface HostSample {
  time: string
  cpuPercent: number
  memPercent: number
  swapPercent: number
  load1: number
  load5: number
  load15: number
  loadPercent: number
  diskPercent: number
  netRxKBps: number
  netTxKBps: number
  diskReadKBps: number
  diskWriteKBps: number
}

export interface MonitorConfig {
  enabled: boolean
  retentionDays: number
  intervalMinutes: number
}

export interface AlertRule {
  enabled: boolean
  threshold: number
}

export interface AlertConfig {
  cpu: AlertRule
  memory: AlertRule
  disk: AlertRule
  network: AlertRule
}

export interface HostOverview {
  info: HostSystemInfo
  current: HostSample
  history: HostSample[]
  monitor: MonitorConfig
  alerts: AlertConfig
}

export interface MonitorPoint extends HostSample {
  load1: number
  diskPercent: number
}

export interface AuditEvent {
  id: string
  time: string
  type: string
  level?: string
  actor?: string
  ip?: string
  method?: string
  path?: string
  status?: number
  latencyMs?: number
  action?: string
  detail?: string
  result?: string
  reason?: string
  message?: string
  source?: string
  interface?: string
  rxKBps?: number
  txKBps?: number
}

export interface AlertRecord {
  id: string
  time: string
  type: string
  level: string
  value: number
  threshold: number
  message: string
}

export function fetchHostOverview() {
  return request.get<HostOverview>({ url: '/api/v1/agent/host/overview' })
}

export function fetchHostHardware(minutes = 10) {
  return request.get<{ history: HostSample[]; current: HostSample }>({
    url: '/api/v1/agent/host/hardware',
    params: { minutes }
  })
}

export function fetchMonitorConfig() {
  return request.get<MonitorConfig>({ url: '/api/v1/agent/host/monitor/config' })
}

export function saveMonitorConfig(data: MonitorConfig) {
  return request.put<MonitorConfig>({
    url: '/api/v1/agent/host/monitor/config',
    data,
    successMessage: '监控参数已保存',
    showSuccessMessage: true
  })
}

export function fetchMonitorData(params: { start?: string; end?: string } = {}) {
  return request.get<{ list: MonitorPoint[] }>({ url: '/api/v1/agent/host/monitor/data', params })
}

export function fetchAudit(params: {
  type?: string
  start?: string
  end?: string
  keyword?: string
  page?: number
  pageSize?: number
}) {
  return request.get<{ list: AuditEvent[]; total: number; page: number; pageSize: number }>({
    url: '/api/v1/agent/host/audit',
    params
  })
}

/* ------------------------------ 本机设置 ------------------------------ */

export interface SystemSettings {
  time: string
  timezone: string
  ntpEnabled: boolean
  ntpServers: string[]
  hostname: string
  dns: string[]
  dnsFile: string
  canSetTime: boolean
}

export function fetchSettings() {
  return request.get<SystemSettings>({ url: '/api/v1/agent/host/settings' })
}

export function setSystemTime(time: string) {
  return request.put<SystemSettings>({
    url: '/api/v1/agent/host/settings/time',
    data: { time },
    successMessage: '系统时间已修改',
    showSuccessMessage: true
  })
}

export function setTimezone(timezone: string) {
  return request.put<SystemSettings>({
    url: '/api/v1/agent/host/settings/timezone',
    data: { timezone },
    successMessage: '时区已修改',
    showSuccessMessage: true
  })
}

export function setNTP(enabled: boolean, servers: string[]) {
  return request.put<SystemSettings>({
    url: '/api/v1/agent/host/settings/ntp',
    data: { enabled, servers },
    successMessage: 'NTP 配置已保存',
    showSuccessMessage: true
  })
}

export function setHostname(hostname: string) {
  return request.put<SystemSettings>({
    url: '/api/v1/agent/host/settings/hostname',
    data: { hostname },
    successMessage: '设备名称已修改',
    showSuccessMessage: true
  })
}

export function setDNS(servers: string[]) {
  return request.put<SystemSettings>({
    url: '/api/v1/agent/host/settings/dns',
    data: { servers },
    successMessage: 'DNS 已保存',
    showSuccessMessage: true
  })
}

/* ------------------------------ 运行告警 ------------------------------ */

export function fetchAlertConfig() {
  return request.get<AlertConfig>({ url: '/api/v1/agent/host/alerts/config' })
}

export function saveAlertConfig(data: AlertConfig) {
  return request.put<AlertConfig>({
    url: '/api/v1/agent/host/alerts/config',
    data,
    successMessage: '告警配置已保存',
    showSuccessMessage: true
  })
}

export function fetchAlertRecords(params: {
  type?: string
  start?: string
  end?: string
  page?: number
  pageSize?: number
}) {
  return request.get<{ list: AlertRecord[]; total: number; page: number; pageSize: number }>({
    url: '/api/v1/agent/host/alerts/records',
    params
  })
}

/* ------------------------------ 排查工具 ------------------------------ */

export interface ToolResult {
  tool: string
  command: string
  output: string
  exitCode: number
  durationMs: number
  truncated: boolean
  error?: string
}

export function runTool(tool: string, args: string[], timeoutSec = 10) {
  return request.post<ToolResult>({ url: '/api/v1/agent/host/tools/run', data: { tool, args, timeoutSec } })
}

export function fetchNetworkStatus() {
  return request.get<{ command: string; output: string; time: string }>({
    url: '/api/v1/agent/host/network-status'
  })
}

/* ------------------------------ 网络管理 ------------------------------ */

export interface NetInterface {
  name: string
  mac: string
  mtu: number
  state: string
  physical: boolean
  addresses: string[] | null
  gateway: string
  dhcp4: boolean
  config: Record<string, any> | null
  source: string
  hasNetplan: boolean
}

export interface NetplanFile {
  name: string
  content: string
}

export interface NetplanView {
  dir: string
  available: boolean
  version: number
  renderer: string
  files: NetplanFile[]
  ethernets: Array<{ name: string; kind: string; config: Record<string, any>; source: string }>
  bridges: Array<{ name: string; kind: string; config: Record<string, any>; source: string }>
}

export interface RouteRow {
  id: string
  destination: string
  gateway: string
  interface: string
  metric: number
  table: string
  scope: string
  protocol: string
  type: string
  managed: boolean
}

export interface BridgeRow {
  name: string
  addresses: string[] | null
  gateway: string
  state: string
  interfaces: string[] | null
  config: Record<string, any> | null
}

export function fetchInterfaces() {
  return request.get<{ list: NetInterface[] }>({ url: '/api/v1/agent/net/interfaces' })
}

export function fetchNetplan() {
  return request.get<NetplanView>({ url: '/api/v1/agent/net/netplan' })
}

export function saveNetplanFile(name: string, content: string, apply = true) {
  return request.put<{ saved: boolean; applied: boolean; message: string; output?: string }>({
    url: '/api/v1/agent/net/netplan/file',
    data: { name, content, apply }
  })
}

export function deleteNetplanFile(name: string, apply = true) {
  return request.del<{ deleted: boolean; applied: boolean; message?: string }>({
    url: '/api/v1/agent/net/netplan/file',
    data: { name, apply }
  })
}

export function applyNetplan() {
  return request.post<{ applied: boolean; output: string; message: string }>({
    url: '/api/v1/agent/net/netplan/apply'
  })
}

export function saveInterface(kind: string, name: string, config: Record<string, any>, apply = true) {
  return request.put<{ saved: boolean; applied: boolean; message: string; output?: string }>({
    url: '/api/v1/agent/net/interface',
    data: { kind, name, config, apply }
  })
}

export function deleteInterface(kind: string, name: string, apply = true) {
  return request.del<{ deleted: boolean; applied: boolean; message?: string }>({
    url: '/api/v1/agent/net/interface',
    data: { kind, name, apply }
  })
}

export function fetchRoutes() {
  return request.get<{ list: RouteRow[] }>({ url: '/api/v1/agent/net/routes' })
}

export function addRoute(data: Partial<RouteRow> & { onLink?: boolean }) {
  return request.post<null>({
    url: '/api/v1/agent/net/routes',
    data,
    successMessage: '路由已添加',
    showSuccessMessage: true
  })
}

export function updateRoute(data: Partial<RouteRow> & { old: RouteRow }) {
  return request.put<null>({
    url: '/api/v1/agent/net/routes',
    data,
    successMessage: '路由已修改',
    showSuccessMessage: true
  })
}

export function deleteRoute(row: RouteRow) {
  return request.del<null>({
    url: '/api/v1/agent/net/routes',
    data: row,
    successMessage: '路由已删除',
    showSuccessMessage: true
  })
}

export function fetchBridges() {
  return request.get<{ list: BridgeRow[] }>({ url: '/api/v1/agent/net/bridges' })
}

export function saveBridge(name: string, config: Record<string, any>) {
  return request.put<null>({
    url: '/api/v1/agent/net/bridges',
    data: { name, config },
    successMessage: '网桥配置已保存并生效',
    showSuccessMessage: true
  })
}

export function deleteBridge(name: string) {
  return request.del<null>({
    url: '/api/v1/agent/net/bridges',
    data: { name },
    successMessage: '网桥已删除',
    showSuccessMessage: true
  })
}
