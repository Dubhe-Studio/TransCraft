// 语言代码与地址段的互转：存储口径为全小写下划线（如 zh_cn、sr_latn_rs），地址段沿用 BCP 47（如 zh-CN、sr-Latn-RS）。
export function toLangSegment(code: string): string {
  const parts = code.split('_')
  if (parts.length <= 1) {
    return code
  }
  const [primary, ...rest] = parts
  const formatted = rest.map((part, idx) => {
    const isLast = idx === rest.length - 1
    // 地区码（通常 2 位字母或 3 位数字/字母）全大写；中间 4 位脚本码首字母大写
    if (isLast && (part.length === 2 || part.length === 3)) {
      return part.toUpperCase()
    }
    if (part.length === 4) {
      return part.charAt(0).toUpperCase() + part.slice(1).toLowerCase()
    }
    return part.toUpperCase()
  })
  return `${primary.toLowerCase()}-${formatted.join('-')}`
}

export function fromLangSegment(segment: string): string {
  return segment.replaceAll('-', '_').toLowerCase()
}
