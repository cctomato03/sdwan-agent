/** 本地管理页面通用格式化工具 */

export function num(v: unknown, digits = 1): number {
  const n = Number(v)
  if (!Number.isFinite(n)) return 0
  return Number(n.toFixed(digits))
}

export function fmt(v: unknown, digits = 1): string {
  if (v === null || v === undefined || v === '') return '-'
  const n = Number(v)
  if (!Number.isFinite(n)) return '-'
  return n.toFixed(digits)
}

export function bytesText(v: unknown): string {
  const n = Number(v)
  if (!Number.isFinite(n) || n <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let i = 0
  let x = n
  while (x >= 1024 && i < units.length - 1) {
    x /= 1024
    i++
  }
  return `${x.toFixed(x >= 100 ? 0 : x >= 10 ? 1 : 2)} ${units[i]}`
}

export function gaugeColor(v: number): string {
  if (v >= 90) return '#ef4444'
  if (v >= 70) return '#f59e0b'
  return '#10b981'
}

export function formatTime(v?: string | null): string {
  if (!v) return '-'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export function shortTime(v?: string | null): string {
  if (!v) return ''
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export function toDateParams(range?: [Date, Date] | null): { start?: string; end?: string } {
  if (!range || range.length !== 2) return {}
  return { start: range[0].toISOString(), end: range[1].toISOString() }
}
