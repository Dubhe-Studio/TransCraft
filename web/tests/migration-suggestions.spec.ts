import { test, expect, type Page } from '@playwright/test'

async function login(page: Page, username = 'translator') {
  await page.addInitScript(() => {
    localStorage.setItem('transcraft_i18n', JSON.stringify({ locale: 'zh' }))
  })
  await page.goto('/login')
  await page.getByPlaceholder('用户名或邮箱').fill(username)
  await page.getByPlaceholder('密码', { exact: true }).fill('test-password')
  await page.getByRole('button', { name: '登录', exact: true }).click()
  await expect(page).toHaveURL(/\/dashboard$/)
}

test('Weblate 连接校验、项目选择与迁移进度', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=weblate-migration')

  await page.getByRole('button', { name: '测试连接并扫描' }).click()
  await expect(page.getByText('username 是必填项', { exact: true })).toBeVisible()

  await page.locator('#weblate-username input').fill('weblate')
  await page.locator('#weblate-password input').fill('secret')
  await page.locator('#weblate-data-directory input').fill('C:\\weblate')
  await page.getByRole('button', { name: '测试连接并扫描' }).click()
  await expect(page.getByText('数据目录必须使用以 / 开头的服务器绝对路径', { exact: true })).toBeVisible()

  await page.locator('#weblate-data-directory input').fill('/app/data')
  await page.getByRole('button', { name: '测试连接并扫描' }).click()
  await expect(page.getByText('迁移预览', { exact: true })).toBeVisible()
  await expect(page.getByText('Example Additions', { exact: true })).toBeVisible()
  await expect(page.getByText('语言 eo 未匹配到 Minecraft 语言代码，导入时将记录并跳过 12 个条目', { exact: true })).toBeVisible()

  await page.getByRole('button', { name: '启动迁移', exact: true }).click()
  await expect(page.getByText('迁移任务', { exact: true })).toBeVisible()
  await expect(page.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '0')
  await page.reload()
  await expect(page.getByText('迁移完成', { exact: true }).last()).toBeVisible({ timeout: 10000 })
  await expect(page.getByText(/已导入 .* 项，跳过 .* 项，失败 0 项/)).toBeVisible()
})

test('建议采纳更新译文并保留驳回入口', async ({ page }) => {
  await login(page)
  await page.goto('/projects/create/parts/dev-1.21.1/zh_cn/translate')
  await expect(page.locator('.translate__key').first()).toHaveText('block.create.belt')
  const firstEntry = page.locator('.translate__entry').first()
  await expect(firstEntry.locator('.translate__entry-key')).toHaveText('block.create.belt')

  await page.getByRole('button', { name: '建议（2）', exact: true }).click()
  await expect(page.locator('.arco-modal-title').filter({ hasText: '待处理建议' })).toBeVisible()
  await expect(page.getByText('传送带', { exact: true })).toBeVisible()
  await expect(page.getByText('皮带', { exact: true })).toBeVisible()

  await page.getByRole('button', { name: '采纳', exact: true }).first().click()
  await expect(page.getByText('建议（1）', { exact: true })).toBeVisible()
  await expect(page.locator('textarea[placeholder="输入译文"]')).toHaveValue('传送带')
  await page.getByRole('button', { name: '驳回', exact: true }).click()
  await page.getByRole('button', { name: '确定', exact: true }).click()
  await expect(page.getByText('暂无待处理建议', { exact: true })).toBeVisible()
  await expect(page.getByText('建议（0）', { exact: true })).toBeVisible()

  await page.getByRole('button', { name: 'Close' }).click()
  await page.getByRole('button', { name: '建议', exact: true }).click()
  await page.getByPlaceholder('输入建议内容').fill('传送装置')
  await page.locator('.arco-modal').getByRole('button', { name: '确定', exact: true }).click()
  await expect(page.getByText('建议（1）', { exact: true })).toBeVisible()
})

test('建议处理结果不会覆盖另一条目的未保存草稿', async ({ page }) => {
  await login(page)
  await page.goto('/projects/create/parts/dev-1.21.1/zh_cn/translate')
  await page.locator('.translate__entry-key').filter({ hasText: 'block.create.belt' }).click()
  await expect(page.getByRole('button', { name: /建议（\d+）/ })).toBeVisible()
  await page.getByRole('button', { name: '建议', exact: true }).click()
  await page.getByPlaceholder('输入建议内容').fill('竞态建议')
  await page.locator('.arco-modal').getByRole('button', { name: '确定', exact: true }).click()
  await page.getByRole('button', { name: /建议（\d+）/ }).click()
  await expect(page.locator('.translate__suggestion-text').filter({ hasText: '竞态建议' })).toBeVisible()
  let releaseSuggestion: () => void = () => {}
  const responseReady = new Promise<void>((resolve) => { releaseSuggestion = resolve })
  await page.route('**/suggestions/*/accept?*', async (route) => {
    await responseReady
    await route.fulfill({ status: 204, body: '' })
  })
  await page.locator('.translate__suggestion').filter({ hasText: '竞态建议' }).getByRole('button', { name: '采纳', exact: true }).click()
  await page.getByRole('button', { name: 'Close' }).click()
  await page.locator('.translate__entry-key').filter({ hasText: 'block.create.gearbox' }).click()
  const confirm = page.getByRole('button', { name: '确定', exact: true })
  if (await confirm.isVisible()) {
    await confirm.click()
  }
  await page.locator('textarea[placeholder="输入译文"]').fill('变速箱草稿')
  releaseSuggestion()
  await expect(page.locator('textarea[placeholder="输入译文"]')).toHaveValue('变速箱草稿')
})

test('站点所有者可使用迁移接口', async ({ page }) => {
  await login(page)
  await page.goto('/admin')
  const row = page.getByRole('row').filter({ hasText: 'dev-li' })
  await row.locator('.arco-select').click()
  await page.locator('.arco-select-dropdown:visible .arco-select-option').filter({ hasText: '站点所有者' }).click()
  const status = await page.evaluate(async () => {
    const auth = JSON.parse(localStorage.getItem('transcraft_auth') ?? '{}') as { token?: string }
    const headers = { Authorization: `Bearer ${auth.token ?? ''}`, 'Content-Type': 'application/json' }
    await fetch('/api/admin/users/translator/role', {
      method: 'PUT',
      headers,
      body: JSON.stringify({ role: 'owner' }),
    })
    const response = await fetch('/api/admin/migrations/weblate/jobs/latest', { headers })
    return response.status
  })
  expect(status).toBe(200)
})

test('普通用户不能采纳或驳回建议', async ({ page }) => {
  await login(page, 'carol')
  const status = await page.evaluate(async () => {
    const auth = JSON.parse(localStorage.getItem('transcraft_auth') ?? '{}') as { token?: string }
    const headers = { Authorization: `Bearer ${auth.token ?? ''}`, 'Content-Type': 'application/json' }
    await fetch('/api/parts/10/entries/block.create.belt/suggestions?lang=zh_cn', {
      method: 'POST',
      headers,
      body: JSON.stringify({ text: '权限测试建议' }),
    })
    const response = await fetch('/api/parts/10/entries/block.create.belt/suggestions/1/accept?lang=zh_cn', {
      method: 'POST',
      headers,
    })
    return response.status
  })
  expect(status).toBe(403)
  await page.goto('/projects/create/parts/dev-1.21.1/zh_cn/translate')
  await page.locator('.translate__entry-key').filter({ hasText: 'block.create.belt' }).click()
  await page.getByRole('button', { name: /建议（\d+）/ }).click()
  await expect(page.getByRole('button', { name: '采纳', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '驳回', exact: true })).toHaveCount(0)
  await expect(page.locator('.translate__suggestion').first()).toBeVisible()
})
