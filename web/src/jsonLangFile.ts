import type { TranslationEntry } from './api/types'

/**
 * 将已翻译条目序列化为平铺 JSON 并触发浏览器下载。
 */
export function downloadTranslationJson(filename: string, entries: TranslationEntry[]): void {
  const payload: Record<string, string> = {}
  for (const entry of entries) {
    if (entry.target) {
      payload[entry.key] = entry.target
    }
  }
  const blob = new Blob([`${JSON.stringify(payload, null, 2)}\n`], {
    type: 'application/json;charset=utf-8',
  })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

/**
 * 解析上传的 Minecraft 平铺 JSON 语言文件，校验其为单层键值字符串映射。
 */
export function parseFlatTranslationJson(rawText: string): Record<string, string> {
  const parsed: unknown = JSON.parse(rawText)
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('INVALID_ROOT')
  }
  const result: Record<string, string> = {}
  for (const [key, value] of Object.entries(parsed)) {
    if (key === '__proto__' || key === 'constructor' || key === 'prototype') {
      continue
    }
    if (typeof value !== 'string') {
      throw new Error('NON_STRING_VALUE')
    }
    Object.defineProperty(result, key, {
      value,
      enumerable: true,
      writable: true,
      configurable: true,
    })
  }
  return result
}
