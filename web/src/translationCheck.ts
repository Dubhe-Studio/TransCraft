export type TranslationWarningKind = 'placeholder' | 'newline' | 'color_code' | 'edge_whitespace'

export interface TranslationWarning {
  kind: TranslationWarningKind
}

// 匹配格式化占位符（如 %s、%1$s、%d、%.2f），同时跳过 %% 转义（不含空格标志，避免把 "100% safe" 误判为占位符）
const PLACEHOLDER_RE = /%%|%(\d+\$)?[+#0\-]*(\d+|\*)?(\.(\d+|\*))?[hlL]?[sdifxXoucpeEgGaA]/g
// 匹配 Minecraft § 颜色/样式控制码
const COLOR_CODE_RE = /§[0-9a-fk-orA-FK-OR]/g

function extractPlaceholders(text: string): string[] {
  return (text.match(PLACEHOLDER_RE) ?? []).filter((token) => token !== '%%').sort()
}

function countNewlines(text: string): number {
  return (text.match(/\r?\n/g) ?? []).length
}

function countColorCodes(text: string): number {
  return (text.match(COLOR_CODE_RE) ?? []).length
}

function hasEdgeWhitespaceDiff(source: string, target: string): boolean {
  const srcLead = /^\s/.test(source)
  const srcTrail = /\s$/.test(source)
  const tgtLead = /^\s/.test(target)
  const tgtTrail = /\s$/.test(target)
  return srcLead !== tgtLead || srcTrail !== tgtTrail
}

/**
 * 检查译文相对原文的格式一致性（仅在译文非空时触发）。
 * 覆盖 Minecraft 模组翻译高频出错项：占位符、换行符、§ 样式码、首尾空白。
 */
export function checkTranslationFormat(source: string, target: string): TranslationWarning[] {
  if (!target) {
    return []
  }
  const warnings: TranslationWarning[] = []

  const srcPlaceholders = extractPlaceholders(source)
  const tgtPlaceholders = extractPlaceholders(target)
  if (
    srcPlaceholders.length !== tgtPlaceholders.length ||
    srcPlaceholders.some((token, idx) => token !== tgtPlaceholders[idx])
  ) {
    warnings.push({ kind: 'placeholder' })
  }

  if (countNewlines(source) !== countNewlines(target)) {
    warnings.push({ kind: 'newline' })
  }

  if (countColorCodes(source) > 0 && countColorCodes(source) !== countColorCodes(target)) {
    warnings.push({ kind: 'color_code' })
  }

  if (hasEdgeWhitespaceDiff(source, target)) {
    warnings.push({ kind: 'edge_whitespace' })
  }

  return warnings
}
