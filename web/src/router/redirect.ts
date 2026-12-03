import type { LocationQuery } from 'vue-router'

// 登录成功后的回跳地址仅允许站内路径，排除 //、/\ 协议相对地址与控制字符绕过
export function safeRedirectPath(target: unknown): string {
  if (
    typeof target === 'string' &&
    target.startsWith('/') &&
    !target.startsWith('//') &&
    !target.startsWith('/\\') &&
    !/[\u0000-\u001f\u007f]/.test(target)
  ) {
    try {
      const parsed = new URL(target, 'http://localhost')
      if (parsed.origin === 'http://localhost') {
        return target
      }
    } catch {
      return '/dashboard'
    }
  }
  return '/dashboard'
}

export function redirectTarget(query: LocationQuery): string {
  return safeRedirectPath(query.redirect)
}
