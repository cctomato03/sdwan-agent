/**
 * 复制文本到剪贴板，兼容非安全上下文（HTTP + IP 访问）。
 *
 * 设备本地平台通常通过 `http://<设备IP>:8181` 访问，属于非安全上下文，
 * `navigator.clipboard` 不可用（仅 HTTPS 或 localhost 可用）。此时依次降级：
 *   1. navigator.clipboard.writeText（安全上下文，最可靠）
 *   2. document.execCommand('copy') + 隐藏 textarea（HTTP 下的传统方案）
 *   3. 全部失败时抛出错误，由调用方提示用户手动选择复制
 *
 * @param text 要复制的文本
 * @returns 是否复制成功
 */
export async function copyText(text: string): Promise<boolean> {
  const value = String(text ?? '')
  if (!value) return false

  // 1) 现代 API（安全上下文）
  if (typeof navigator !== 'undefined' && navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(value)
      return true
    } catch {
      // 继续尝试降级方案
    }
  }

  // 2) 传统 execCommand 方案（HTTP + IP 场景可用）
  try {
    const textarea = document.createElement('textarea')
    textarea.value = value
    // 放到可视区外但仍在文档内，避免 iOS/移动端无法选中
    textarea.setAttribute('readonly', 'readonly')
    textarea.style.position = 'fixed'
    textarea.style.top = '0'
    textarea.style.left = '-9999px'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)

    const selection = document.getSelection()
    const savedRange = selection && selection.rangeCount > 0 ? selection.getRangeAt(0) : null

    textarea.select()
    textarea.setSelectionRange(0, value.length)
    const ok = document.execCommand('copy')

    document.body.removeChild(textarea)
    // 恢复用户原有选区，避免影响页面交互
    if (savedRange && selection) {
      selection.removeAllRanges()
      selection.addRange(savedRange)
    }
    if (ok) return true
  } catch {
    // 继续尝试最后的方案
  }

  // 3) 非安全上下文下部分浏览器仍暴露 clipboard（不做 isSecureContext 判断）
  if (typeof navigator !== 'undefined' && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(value)
      return true
    } catch {
      /* ignore */
    }
  }
  return false
}

/**
 * 选中指定元素内的文本，便于用户直接按 Ctrl+C / ⌘+C。
 *
 * 浏览器在 HTTP 非安全上下文（如 http://<IP>:8181）下会禁用剪贴板 API，
 * 此时自动选中文本是最可靠的兜底：用户只需再按一次复制快捷键。
 *
 * @param el 目标元素（通常是展示 device-id 的节点）
 */
export function selectElementText(el: HTMLElement | null | undefined): boolean {
  if (!el) return false
  try {
    const range = document.createRange()
    range.selectNodeContents(el)
    const selection = document.getSelection()
    if (!selection) return false
    selection.removeAllRanges()
    selection.addRange(range)
    return true
  } catch {
    return false
  }
}