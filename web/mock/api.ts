// 纯前端开发（pnpm dev）时接管 /api 的模拟接口，让页面无需后端即可完整走通交互。
// 后端接口就绪后设 MOCK_API=false 可停用，改走 vite 代理连接真实后端。
// 数据口径与 src/api 下各模块约定的前后端契约保持一致。
import type { IncomingMessage, ServerResponse } from 'node:http'
import type { Connect, Plugin } from 'vite'
import { SLUG_MAX_LENGTH, SLUG_PATTERN } from '../src/slug.js'
import {
  getLatestMigrationTask,
  getMigrationTaskById,
  probeWeblateSource,
  retryWeblateMigrationTask,
  startWeblateMigrationTask,
  validWeblateUrl,
  type LocalTranslationStore,
} from './weblateMigration.ts'
import {
  completeMockGitHubSignup,
  completeMockOAuthCallback,
  getGitHubAdminConfig,
  getGitHubPublicConfig,
  pollMockBindDeviceFlow,
  pollMockDeviceFlow,
  requestOrigin,
  resolveAvatarUrl,
  startMockBindDeviceFlow,
  startMockBindOAuthAuthorize,
  startMockDeviceFlow,
  startMockOAuthAuthorize,
  updateGitHubAdminConfig,
} from './githubAuth.ts'
import type {
  AdminUser,
  GitAdminConfig,
  ImportResult,
  InviteCode,
  LanguageInfo,
  LanguageMember,
  LanguageProgress,
  LoginResult,
  Part,
  PartDetail,
  PartInput,
  PartMember,
  PartPrForkMode,
  PartProgress,
  PartPushMode,
  PartVcsStatus,
  PartVcsSyncResult,
  ProjectDetail,
  ProjectGroup,
  ProjectMember,
  ProjectProgress,
  ProjectSummary,
  ProgressStats,
  SiteAnnouncements,
  SiteGroup,
  SiteLinks,
  SmtpAdminConfig,
  TranslationEntry,
  TranslationSuggestion,
  UserOption,
  UserProfile,
  UserPublicProfile,
  WeblateMigrationInput,
} from '../src/api/types.ts'

// 使用 admin 角色以便开发时能看到全部菜单项
const demoUser: UserProfile = {
  id: 1,
  username: 'translator',
  email: 'translator@example.com',
  emailBound: true,
  hasPassword: true,
  github: null,
  displayName: '示例译者',
  avatarUrl: '',
  role: 'admin',
  primaryLanguage: 'zh_cn',
  secondaryLanguages: ['en_us', 'ja_jp'],
}

// 模拟环境不做真实口令校验，任意非空账号密码均可登录
const demoToken = 'mock-token'

// 记录最近一次登录/注册的账号，使 /users/me 与会话保持一致
let sessionUser: UserProfile = demoUser

const mockSmtpState: SmtpAdminConfig & { password: string } = {
  enabled: false,
  host: '',
  port: 587,
  username: '',
  hasPassword: false,
  password: '',
  from: '',
  useTls: true,
  source: 'none',
}

const mockGitConfigState: GitAdminConfig & { token: string } = {
  authorName: 'TransCraft Bot',
  authorEmail: 'transcraft@example.com',
  hasToken: true,
  tokenSource: 'file',
  token: 'mock-site-git-token',
  pushMode: 'direct',
  prUseFork: false,
  forkOwner: '',
  prBranchPrefix: 'transcraft',
  source: 'file',
}

const languages: LanguageInfo[] = [
  { code: 'en_us', name: 'English (US)' },
  { code: 'en_gb', name: 'English (UK)' },
  { code: 'zh_cn', name: '简体中文' },
  { code: 'zh_tw', name: '繁體中文（台灣）' },
  { code: 'zh_hk', name: '繁體中文（香港）' },
  { code: 'lzh', name: '文言' },
  { code: 'ja_jp', name: '日本語' },
  { code: 'ko_kr', name: '한국어' },
  { code: 'ru_ru', name: 'Русский' },
  { code: 'de_de', name: 'Deutsch' },
  { code: 'fr_fr', name: 'Français' },
  { code: 'es_es', name: 'Español (España)' },
  { code: 'es_mx', name: 'Español (México)' },
  { code: 'pt_br', name: 'Português (Brasil)' },
  { code: 'pt_pt', name: 'Português (Portugal)' },
  { code: 'it_it', name: 'Italiano' },
  { code: 'nl_nl', name: 'Nederlands' },
  { code: 'pl_pl', name: 'Polski' },
  { code: 'tr_tr', name: 'Türkçe' },
  { code: 'uk_ua', name: 'Українська' },
  { code: 'vi_vn', name: 'Tiếng Việt' },
  { code: 'th_th', name: 'ไทย' },
  { code: 'id_id', name: 'Bahasa Indonesia' },
  { code: 'ms_my', name: 'Bahasa Melayu' },
  { code: 'ar_sa', name: 'العربية' },
  { code: 'he_il', name: 'עברית' },
  { code: 'sv_se', name: 'Svenska' },
  { code: 'fi_fi', name: 'Suomi' },
  { code: 'da_dk', name: 'Dansk' },
  { code: 'nb_no', name: 'Norsk bokmål' },
  { code: 'cs_cz', name: 'Čeština' },
  { code: 'hu_hu', name: 'Magyar' },
  { code: 'el_gr', name: 'Ελληνικά' },
  { code: 'bg_bg', name: 'Български' },
  { code: 'ro_ro', name: 'Română' },
]

const projects: ProjectDetail[] = [
  {
    id: 1,
    slug: 'create',
    name: 'Create',
    namespace: 'create',
    description: '机械动力：传动与自动化的美学',
    createdBy: 'translator',
    lastContributionAt: '2026-10-10T07:20:00.000Z',
    fileMask: 'src/main/resources/assets/create/lang/*.json',
    templatePath: 'src/generated/resources/assets/create/lang/en_us.json',
    referenceLanguage: 'en_us',
    role: 'owner',
  },
  {
    id: 2,
    slug: 'farmers-delight',
    name: "Farmer's Delight",
    namespace: 'farmersdelight',
    description: '农夫乐事：更丰富的农耕与烹饪',
    createdBy: 'translator',
    lastContributionAt: '2026-09-28T01:00:00.000Z',
    fileMask: 'src/main/resources/assets/farmersdelight/lang/*.json',
    templatePath: 'src/main/resources/assets/farmersdelight/lang/en_us.json',
    referenceLanguage: 'en_us',
    role: 'owner',
  },
  {
    id: 3,
    slug: 'ae2',
    name: 'Applied Energistics 2',
    namespace: 'ae2',
    description: '应用能源 2：数字化物品存储网络',
    createdBy: 'carol',
    lastContributionAt: '2026-10-11T13:40:00.000Z',
    fileMask: 'src/main/resources/assets/ae2/lang/*.json',
    templatePath: 'src/main/resources/assets/ae2/lang/en_us.json',
    referenceLanguage: 'en_us',
    role: 'translator',
  },
]

const followed: ProjectSummary[] = projects.map((p) => ({
  id: p.id,
  slug: p.slug,
  name: p.name,
  namespace: p.namespace,
  description: p.description,
  createdBy: p.createdBy,
  lastContributionAt: p.lastContributionAt,
}))

const parts: Part[] = [
  {
    id: 10,
    projectId: 1,
    slug: 'dev-1.21.1',
    name: 'Create 本体',
    namespace: 'create',
    repoUrl: 'https://github.com/Creators-of-Create/Create',
    branch: 'main',
    pushMode: '',
    prForkMode: '',
    forkOwner: '',
    forkBranch: '',
    // 文件掩码与模板文件置空表示从项目同步
    fileMask: '',
    templatePath: '',
  },
  {
    id: 20,
    projectId: 2,
    slug: 'main',
    name: "Farmer's Delight 本体",
    namespace: 'farmersdelight',
    repoUrl: 'https://github.com/vectorwing/FarmersDelight',
    branch: '1.20',
    pushMode: '',
    prForkMode: '',
    forkOwner: '',
    forkBranch: '',
    fileMask: 'src/main/resources/assets/farmersdelight/lang/*.json',
    templatePath: 'src/main/resources/assets/farmersdelight/lang/en_us.json',
  },
  {
    id: 30,
    projectId: 3,
    slug: 'release-2',
    name: 'AE2 本体',
    namespace: 'ae2',
    repoUrl: 'https://github.com/AppliedEnergistics/Applied-Energistics-2',
    branch: 'main',
    pushMode: '',
    prForkMode: '',
    forkOwner: 'translator',
    forkBranch: 'zh_cn-translation',
    fileMask: 'src/main/resources/assets/ae2/lang/*.json',
    templatePath: 'src/main/resources/assets/ae2/lang/en_us.json',
  },
]

// 统计数字是示意数据，与条目数量不追求严格对应；按部件 id 单独存放，部件基础信息始终从 parts 读取
const partStats: Record<number, ProgressStats> = {
  10: {
    translatedPercent: 50,
    incompleteStrings: 32203,
    incompleteWords: 219570,
    incompleteChars: 1383199,
    untranslatedStrings: 28826,
    failingChecks: 14383,
    suggestions: 26112,
    comments: 0,
  },
  20: {
    translatedPercent: 100,
    incompleteStrings: 0,
    incompleteWords: 0,
    incompleteChars: 0,
    untranslatedStrings: 0,
    failingChecks: 0,
    suggestions: 0,
    comments: 0,
  },
  30: {
    translatedPercent: 33,
    incompleteStrings: 1004,
    incompleteWords: 4000,
    incompleteChars: 26028,
    untranslatedStrings: 1004,
    failingChecks: 13,
    suggestions: 946,
    comments: 0,
  },
}

const emptyStats: ProgressStats = {
  translatedPercent: 0,
  incompleteStrings: 0,
  incompleteWords: 0,
  incompleteChars: 0,
  untranslatedStrings: 0,
  failingChecks: 0,
  suggestions: 0,
  comments: 0,
}

// 按语言推导部件的示意进度：当部件已有该语言进度时按真实/预设百分比缩放，保证切换工作语言时仪表盘和项目页数值产生合理变化
function partStatsForLanguage(partId: number, language: string): ProgressStats {
  const base = partStats[partId] ?? emptyStats
  const langRows = languageProgressForPart(partId)
  const matched = langRows.find((r) => r.code === language)
  if (!matched && language) {
    // 部件尚未包含该语言时，视为 0%
    return {
      ...base,
      translatedPercent: 0,
      untranslatedStrings: base.incompleteStrings > 0 ? base.incompleteStrings : 16,
    }
  }
  const percent = matched?.translatedPercent ?? base.translatedPercent
  if (!language || language === 'zh_cn') {
    return { ...base, translatedPercent: percent }
  }
  const scale = base.translatedPercent > 0 && base.translatedPercent < 100
    ? (100 - percent) / (100 - base.translatedPercent)
    : (100 - percent) / 100
  const baseCount = base.untranslatedStrings > 0 ? base.untranslatedStrings : 500
  const untranslated = Math.max(0, Math.round(baseCount * scale))
  const incompleteStrings = Math.max(untranslated, Math.round((base.incompleteStrings || baseCount) * scale))
  return {
    ...base,
    translatedPercent: percent,
    incompleteStrings,
    incompleteWords: Math.max(0, Math.round((base.incompleteWords || baseCount * 6) * scale)),
    incompleteChars: Math.max(0, Math.round((base.incompleteChars || baseCount * 32) * scale)),
    untranslatedStrings: untranslated,
  }
}

// 仪表盘项目进度为关注项目下各部件统计的汇总：条数类字段合计，百分比按部件数平均
function followedProgress(language: string): ProjectProgress[] {
  const followedIds = new Set(followed.map((f) => f.id))
  return projects
    .filter((p) => followedIds.has(p.id))
    .map((p) => {
      const statsList = parts
        .filter((part) => part.projectId === p.id)
        .map((part) => partStatsForLanguage(part.id, language))
      const sum = (pick: (s: ProgressStats) => number) => statsList.reduce((total, s) => total + pick(s), 0)
      return {
        ...p,
        followed: true,
        translatedPercent: statsList.length ? Math.round(sum((s) => s.translatedPercent) / statsList.length) : 0,
        incompleteStrings: sum((s) => s.incompleteStrings),
        incompleteWords: sum((s) => s.incompleteWords),
        incompleteChars: sum((s) => s.incompleteChars),
        untranslatedStrings: sum((s) => s.untranslatedStrings),
        failingChecks: sum((s) => s.failingChecks),
        suggestions: sum((s) => s.suggestions),
        comments: sum((s) => s.comments),
      }
    })
}

// 各语言完成情况的示意百分比，简体中文用条目数据实时计算故不在此列出
const partLanguagePercents: Record<number, Record<string, number>> = {
  10: { ja_jp: 62, de_de: 45, ru_ru: 30, fr_fr: 12 },
  20: { ja_jp: 88, de_de: 100 },
  30: { ja_jp: 40, ko_kr: 25 },
}

const partRemovedLanguages: Record<number, Set<string>> = {}

// 部件在单个语言下的完成情况：简体中文与手动保存过译文的语言按条目与已存译文实测，其余语言取预设示意值
function languageProgressForPart(partId: number): LanguageProgress[] {
  const list = entries[partId] ?? []
  const total = list.length
  const nameOf = (code: string) => languages.find((l) => l.code === code)?.name ?? code
  const presetMap = partLanguagePercents[partId] ?? {}
  const removed = partRemovedLanguages[partId] ?? new Set<string>()
  const codes = new Set<string>(['en_us', 'zh_cn', ...Object.keys(presetMap)])
  for (const key of removed) {
    codes.delete(key)
  }
  const rows: LanguageProgress[] = [...codes].map((code) => {
    if (total === 0) {
      return { code, name: nameOf(code), translatedPercent: 0, untranslatedStrings: 0, totalStrings: 0 }
    }
    if (code === 'en_us') {
      return { code, name: nameOf(code), translatedPercent: 100, untranslatedStrings: 0, totalStrings: total }
    }
    const hasSavedForLang = list.some((e) => savedTargets[`${partId}|${code}|${e.key}`] !== undefined)
    if (code === 'zh_cn' || hasSavedForLang) {
      const translated = list.filter(
        (e) => (savedTargets[`${partId}|${code}|${e.key}`] ?? (code === 'zh_cn' ? e.zhCn : '')) !== '',
      ).length
      return {
        code,
        name: nameOf(code),
        translatedPercent: Math.round((translated / total) * 100),
        untranslatedStrings: total - translated,
        totalStrings: total,
      }
    }
    const percent = presetMap[code] ?? 0
    return {
      code,
      name: nameOf(code),
      translatedPercent: percent,
      untranslatedStrings: Math.round((total * (100 - percent)) / 100),
      totalStrings: total,
    }
  })
  return rows.sort((a, b) => b.translatedPercent - a.translatedPercent || a.code.localeCompare(b.code))
}

const members: Record<number, ProjectMember[]> = {
  1: [
    { username: 'translator', displayName: '示例译者', avatarUrl: '', role: 'owner' },
    { username: 'dev-li', displayName: '李开发', avatarUrl: '', role: 'maintainer' },
    { username: 'alice', displayName: 'Alice', avatarUrl: '', role: 'translator' },
  ],
  2: [
    { username: 'translator', displayName: '示例译者', avatarUrl: '', role: 'owner' },
    { username: 'bob', displayName: 'Bob', avatarUrl: '', role: 'translator' },
  ],
  3: [
    { username: 'carol', displayName: 'Carol', avatarUrl: '', role: 'owner' },
    { username: 'translator', displayName: '示例译者', avatarUrl: '', role: 'translator' },
  ],
}

// 部件级成员，键为部件 id；未列出的用户按项目角色参与
const partMembers: Record<number, PartMember[]> = {
  10: [
    { username: 'dev-li', displayName: '李开发', avatarUrl: '', role: 'maintainer' },
    { username: 'alice', displayName: 'Alice', avatarUrl: '', role: 'translator' },
  ],
  30: [{ username: 'translator', displayName: '示例译者', avatarUrl: '', role: 'maintainer' }],
}

// 语言级成员，键为 部件id|语言代码；未配置的语言沿用部件/项目成员
const languageMembers: Record<string, LanguageMember[]> = {
  '10|zh_cn': [
    { username: 'alice', displayName: 'Alice', avatarUrl: '', role: 'proofreader' },
    { username: 'bob', displayName: 'Bob', avatarUrl: '', role: 'translator' },
  ],
  '10|ja_jp': [{ username: 'alice', displayName: 'Alice', avatarUrl: '', role: 'translator' }],
}

// slug 规则与前端 src/slug.ts 共用同一口径，避免规则调整时两边漂移
function validSlug(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0 && value.length <= SLUG_MAX_LENGTH && SLUG_PATTERN.test(value)
}

function hasProjectManageAccess(projectId: number): boolean {
  if (sessionUser.role === 'admin' || sessionUser.role === 'owner') {
    return true
  }
  const role = (members[projectId] ?? []).find((m) => m.username === sessionUser.username)?.role
  return role === 'owner' || role === 'maintainer'
}

// 统一部件管理权限口径：站点管理员/所有者、项目所有者/维护者，或显式任命为该部件的维护者
function hasPartManageAccess(part: Part): boolean {
  if (hasProjectManageAccess(part.projectId)) {
    return true
  }
  const partRole = (partMembers[part.id] ?? []).find((m) => m.username === sessionUser.username)?.role
  return partRole === 'maintainer'
}

// 统一批准权限口径：具备部件管理权、属于含批准权限的项目用户组，或在当前语言下担任校对
function hasApproveAccess(part: Part, language?: string): boolean {
  if (hasPartManageAccess(part)) {
    return true
  }
  const inApproveGroup = (projectGroupData[part.projectId] ?? []).some(
    (g) => g.permissions.includes('approve') && g.members.includes(sessionUser.username),
  )
  if (inApproveGroup) {
    return true
  }
  if (language) {
    const langRole = (languageMembers[`${part.id}|${language}`] ?? []).find(
      (m) => m.username === sessionUser.username,
    )?.role
    if (langRole === 'proofreader') {
      return true
    }
  }
  return false
}

// 项目与部件详情接口同时接受数字 id 与 slug，供前端按地址段解析
function projectByKey(key: string): ProjectDetail | undefined {
  return projects.find((p) => p.slug === key || String(p.id) === key)
}

function partBySlugs(projectSlug: string, partSlug: string): Part | undefined {
  const project = projects.find((p) => p.slug === projectSlug)
  return project ? parts.find((p) => p.projectId === project.id && p.slug === partSlug) : undefined
}

// 条目以英文为参考语言原文，zhCn 为简体中文译文，空串表示该条未翻译
interface MockEntry {
  key: string
  source: string
  zhCn: string
}

const entries: Record<number, MockEntry[]> = {
  10: [
    { key: 'item.create.andesite_alloy', source: 'Andesite Alloy', zhCn: '安山合金' },
    { key: 'item.create.brass_ingot', source: 'Brass Ingot', zhCn: '黄铜锭' },
    { key: 'item.create.copper_sheet', source: 'Copper Sheet', zhCn: '铜板' },
    { key: 'item.create.zinc_ingot', source: 'Zinc Ingot', zhCn: '锌锭' },
    { key: 'block.create.cogwheel', source: 'Cogwheel', zhCn: '齿轮' },
    { key: 'block.create.large_cogwheel', source: 'Large Cogwheel', zhCn: '大齿轮' },
    { key: 'block.create.shaft', source: 'Shaft', zhCn: '传动杆' },
    { key: 'block.create.belt', source: 'Belt', zhCn: '' },
    { key: 'block.create.gearbox', source: 'Gearbox', zhCn: '' },
    { key: 'block.create.mechanical_press', source: 'Mechanical Press', zhCn: '机械压力机' },
    { key: 'block.create.mechanical_mixer', source: 'Mechanical Mixer', zhCn: '' },
    { key: 'block.create.crushing_wheel', source: 'Crushing Wheel', zhCn: '' },
    { key: 'block.create.water_wheel', source: 'Water Wheel', zhCn: '水车' },
    { key: 'item.create.wrench', source: 'Wrench', zhCn: '扳手' },
    { key: 'item.create.goggles', source: "Engineer's Goggles", zhCn: '' },
    { key: 'block.create.depot', source: 'Depot', zhCn: '' },
  ],
  20: [
    { key: 'block.farmersdelight.stove', source: 'Stove', zhCn: '炉灶' },
    { key: 'block.farmersdelight.cooking_pot', source: 'Cooking Pot', zhCn: '烹饪锅' },
    { key: 'block.farmersdelight.skillet', source: 'Skillet', zhCn: '煎锅' },
    { key: 'block.farmersdelight.cutting_board', source: 'Cutting Board', zhCn: '砧板' },
    { key: 'item.farmersdelight.fried_egg', source: 'Fried Egg', zhCn: '煎蛋' },
    { key: 'item.farmersdelight.hamburger', source: 'Hamburger', zhCn: '汉堡' },
    { key: 'item.farmersdelight.dumplings', source: 'Dumplings', zhCn: '饺子' },
    { key: 'item.farmersdelight.cabbage', source: 'Cabbage', zhCn: '卷心菜' },
    { key: 'item.farmersdelight.tomato', source: 'Tomato', zhCn: '番茄' },
    { key: 'item.farmersdelight.onion', source: 'Onion', zhCn: '洋葱' },
    { key: 'item.farmersdelight.rice', source: 'Rice', zhCn: '稻米' },
    { key: 'item.farmersdelight.knife', source: 'Knife', zhCn: '小刀' },
  ],
  30: [
    { key: 'item.ae2.certus_quartz_crystal', source: 'Certus Quartz Crystal', zhCn: '赛特斯石英水晶' },
    { key: 'item.ae2.silicon', source: 'Silicon', zhCn: '硅' },
    { key: 'block.ae2.controller', source: 'ME Controller', zhCn: 'ME 控制器' },
    { key: 'block.ae2.interface', source: 'ME Interface', zhCn: 'ME 接口' },
    { key: 'block.ae2.me_chest', source: 'ME Chest', zhCn: '' },
    { key: 'block.ae2.drive', source: 'ME Drive', zhCn: '' },
    { key: 'block.ae2.cable', source: 'ME Glass Cable', zhCn: '' },
    { key: 'item.ae2.cell_1k', source: '1k ME Storage Cell', zhCn: '' },
    { key: 'item.ae2.cell_4k', source: '4k ME Storage Cell', zhCn: '' },
    { key: 'item.ae2.wireless_terminal', source: 'Wireless Terminal', zhCn: '' },
    { key: 'block.ae2.charger', source: 'Charger', zhCn: '' },
    { key: 'item.ae2.flux_dust', source: 'Flux Dust', zhCn: '' },
  ],
}

// 编辑器保存的译文按 部件|语言|键 存放，覆盖条目初始译文
const savedTargets: Record<string, string> = {}

// 批准状态与建议列表同样按 部件|语言|键 存放
const savedApproved: Record<string, boolean> = {}
let nextSuggestionId = 3
const suggestionList: Record<string, TranslationSuggestion[]> = {
  '10|zh_cn|block.create.belt': [
    {
      id: 1,
      username: 'alice',
      displayName: 'Alice',
      text: '传送带',
      createdAt: '2026-10-10T09:15:00.000Z',
    },
  ],
  '10|zh_cn|block.create.gearbox': [
    {
      id: 2,
      username: 'bob',
      displayName: 'Bob',
      text: '齿轮箱',
      createdAt: '2026-10-10T10:30:00.000Z',
    },
  ],
}

// 项目 3 预置审校组并含当前演示用户，用于演示译者经用户组获得批准权限
const projectGroupData: Record<number, ProjectGroup[]> = {
  3: [{ id: 1, projectId: 3, name: '审校', permissions: ['approve'], members: ['translator'] }],
}

const siteGroupData: SiteGroup[] = [
  { id: 1, name: '站点审校', members: ['translator', 'alice'] },
]

const mockUsers: AdminUser[] = [
  { ...demoUser, disabled: false, archived: false, archivedAt: '', createdAt: '2026-08-01T09:00:00+08:00' },
  { id: 2, username: 'dev-li', displayName: '李开发', avatarUrl: '', role: 'user', primaryLanguage: 'zh_cn', secondaryLanguages: [], email: 'dev-li@example.com', emailBound: true, hasPassword: true, github: null, disabled: false, archived: false, archivedAt: '', createdAt: '2026-08-12T14:30:00+08:00' },
  { id: 3, username: 'alice', displayName: 'Alice', avatarUrl: '', role: 'user', primaryLanguage: 'en_us', secondaryLanguages: ['zh_cn'], email: 'alice@example.com', emailBound: true, hasPassword: true, github: null, disabled: false, archived: false, archivedAt: '', createdAt: '2026-09-02T20:15:00+08:00' },
  { id: 4, username: 'bob', displayName: 'Bob', avatarUrl: '', role: 'user', primaryLanguage: 'en_us', secondaryLanguages: [], email: 'bob@example.com', emailBound: true, hasPassword: true, github: null, disabled: false, archived: false, archivedAt: '', createdAt: '2026-09-20T08:45:00+08:00' },
  { id: 5, username: 'carol', displayName: 'Carol', avatarUrl: '', role: 'user', primaryLanguage: 'ja_jp', secondaryLanguages: ['en_us'], email: 'carol@example.com', emailBound: true, hasPassword: true, github: null, disabled: false, archived: false, archivedAt: '', createdAt: '2026-10-01T11:00:00+08:00' },
]

const mockCustomAvatars = new Map<number, string>()

function withResolvedAvatar<T extends UserProfile>(user: T): T {
  const custom = mockCustomAvatars.get(user.id) ?? user.avatarUrl
  return {
    ...user,
    avatarUrl: resolveAvatarUrl(custom, user.github),
  }
}

function resolvedMemberAvatar(username: string, fallback: string): string {
  const user = username === sessionUser.username ? sessionUser : mockUsers.find((u) => u.username === username)
  if (!user) return fallback
  return withResolvedAvatar(user).avatarUrl
}

function syncSessionUser(next: UserProfile): void {
  sessionUser = withResolvedAvatar(next)
  const target = mockUsers.find((u) => u.id === sessionUser.id)
  if (target) {
    Object.assign(target, sessionUser)
  }
}

const inviteList: InviteCode[] = [
  { code: 'WELCOME-2026', createdAt: '2026-09-01T10:00:00+08:00', usedBy: '' },
  { code: 'BETA-TESTER', createdAt: '2026-09-15T16:00:00+08:00', usedBy: 'alice' },
]

let nextInviteSeq = inviteList.length + 1
let inviteRequired = false

// support 为空串，演示"更多"菜单对未配置项的隐藏
let siteLinkConfig: SiteLinks = {
  contact: 'mailto:admin@transcraft.example.com',
  docs: 'https://github.com/Dubhe-Studio/TransCraft#readme',
  contribute: 'https://github.com/Dubhe-Studio/TransCraft',
  support: '',
}

let siteAnnouncementsConfig: SiteAnnouncements = {
  login: '',
}

function normalizePartPushMode(raw: unknown): PartPushMode {
  return raw === 'direct' || raw === 'pr' ? raw : ''
}

function normalizePartPrForkMode(raw: unknown): PartPrForkMode {
  return raw === 'fork' || raw === 'same_repo' ? raw : ''
}

function resolveMockPushBehavior(part: Part) {
  const effectivePushMode = part.pushMode || mockGitConfigState.pushMode
  const pushModeSource = part.pushMode ? ('part' as const) : ('site' as const)
  let effectivePrUseFork = mockGitConfigState.prUseFork
  let prForkModeSource: 'part' | 'site' = 'site'
  if (part.prForkMode === 'fork') {
    effectivePrUseFork = true
    prForkModeSource = 'part'
  } else if (part.prForkMode === 'same_repo') {
    effectivePrUseFork = false
    prForkModeSource = 'part'
  }
  const effectiveForkOwner = part.forkOwner || mockGitConfigState.forkOwner
  const prefix = mockGitConfigState.prBranchPrefix || 'transcraft'
  const effectivePrBranch = part.forkBranch || `${prefix}/${part.slug}`
  return {
    effectivePushMode,
    pushModeSource,
    effectivePrUseFork,
    prForkModeSource,
    effectiveForkOwner,
    effectivePrBranch,
  }
}

function sendJson(res: ServerResponse, status: number, data: unknown): void {
  res.statusCode = status
  if (status === 204) {
    res.end()
    return
  }
  res.setHeader('Content-Type', 'application/json; charset=utf-8')
  res.end(JSON.stringify(data))
}

function readBody(req: IncomingMessage): Promise<Record<string, unknown>> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = []
    req.on('data', (chunk: Buffer) => chunks.push(chunk))
    req.on('end', () => {
      const text = Buffer.concat(chunks).toString('utf-8')
      if (!text) {
        resolve({})
        return
      }
      try {
        resolve(JSON.parse(text) as Record<string, unknown>)
      } catch {
        reject(new Error(`请求体不是合法 JSON: ${text.slice(0, 200)}`))
      }
    })
    req.on('error', reject)
  })
}

// 需要登录的接口与真实后端一致地校验令牌
function hasToken(req: IncomingMessage): boolean {
  return req.headers.authorization === `Bearer ${demoToken}`
}

// 模拟接口中按部件保存版本控制同步状态
const mockPartVcsState = new Map<number, PartVcsStatus>()

function getMockPartVcsStatus(part: Part): PartVcsStatus {
  const behavior = resolveMockPushBehavior(part)
  const existing = mockPartVcsState.get(part.id)
  if (existing) {
    return {
      ...existing,
      repoUrl: part.repoUrl,
      branch: part.branch,
      pushMode: part.pushMode,
      prForkMode: part.prForkMode,
      forkOwner: part.forkOwner,
      forkBranch: part.forkBranch,
      ...behavior,
      hasToken: mockGitConfigState.hasToken || existing.tokenSource === 'part',
      tokenSource: existing.tokenSource === 'part' ? 'part' : mockGitConfigState.hasToken ? 'site' : 'none',
    }
  }
  const initial: PartVcsStatus = {
    partId: part.id,
    repoUrl: part.repoUrl,
    branch: part.branch,
    pushMode: part.pushMode,
    prForkMode: part.prForkMode,
    forkOwner: part.forkOwner,
    forkBranch: part.forkBranch,
    ...behavior,
    lastSyncedCommit: 'a1b2c3d4e5f6',
    lastSyncedAt: '2026-12-03T12:00:00Z',
    lastSyncStatus: 'synced',
    lastSyncError: '',
    pullRequestUrl: part.forkOwner ? `https://github.com/Creators-of-Create/Create/pull/${part.id + 10}` : '',
    pullRequestNumber: part.forkOwner ? part.id + 10 : 0,
    pendingTranslations: 2,
    hasToken: mockGitConfigState.hasToken,
    tokenSource: mockGitConfigState.hasToken ? 'site' : 'none',
  }
  mockPartVcsState.set(part.id, initial)
  return initial
}

// 返回 false 表示已响应 401，调用方直接结束
function requireAuth(req: IncomingMessage, res: ServerResponse): boolean {
  if (hasToken(req)) {
    return true
  }
  req.resume()
  sendJson(res, 401, { message: '未登录或会话已过期' })
  return false
}

// 返回 false 表示已响应 401/403，调用方直接结束
function requireAdmin(req: IncomingMessage, res: ServerResponse): boolean {
  if (!requireAuth(req, res)) {
    return false
  }
  if (sessionUser.role !== 'admin' && sessionUser.role !== 'owner') {
    req.resume()
    sendJson(res, 403, { message: '需要管理员权限' })
    return false
  }
  return true
}

function queryParam(req: IncomingMessage, name: string): string {
  const query = (req.url ?? '').split('?')[1] ?? ''
  return new URLSearchParams(query).get(name) ?? ''
}

const handle: Connect.NextHandleFunction = (req, res, next) => {
  void route(req, res, next).catch((error: unknown) => {
    console.error('[mock-api] 处理请求失败:', error)
    sendJson(res, 500, { message: '模拟接口内部错误' })
  })
}

async function route(
  req: IncomingMessage,
  res: ServerResponse,
  next: Connect.NextFunction,
): Promise<void> {
  const path = (req.url ?? '').split('?')[0]
  if (!path.startsWith('/api/')) {
    next()
    return
  }

  // 公开接口无需令牌；需要登录的接口在各自分支内校验
  if (req.method === 'GET' && path === '/api/auth/register-config') {
    sendJson(res, 200, { inviteRequired })
    return
  }
  if (req.method === 'GET' && path === '/api/languages') {
    sendJson(res, 200, languages)
    return
  }
  if (req.method === 'GET' && path === '/api/site/links') {
    sendJson(res, 200, siteLinkConfig)
    return
  }
  if (req.method === 'GET' && path === '/api/site/announcements') {
    sendJson(res, 200, siteAnnouncementsConfig)
    return
  }
  if (req.method === 'GET' && path === '/api/auth/github/config') {
    sendJson(res, 200, getGitHubPublicConfig())
    return
  }
  if (req.method === 'POST' && path === '/api/auth/github/device/start') {
    const result = startMockDeviceFlow()
    if (result.error || !result.data) {
      sendJson(res, 400, { message: result.error ?? '无法启动 GitHub 设备登录' })
      return
    }
    sendJson(res, 200, result.data)
    return
  }
  if (req.method === 'POST' && path === '/api/auth/github/device/poll') {
    const body = await readBody(req)
    const deviceCode = typeof body.deviceCode === 'string' ? body.deviceCode.trim() : ''
    if (!deviceCode) {
      sendJson(res, 400, { message: '缺少设备授权码' })
      return
    }
    const result = pollMockDeviceFlow(deviceCode, mockUsers, demoToken, inviteRequired, (user) => {
      sessionUser = user
    })
    if (result.error || !result.data) {
      sendJson(res, result.status ?? 400, { message: result.error ?? '查询 GitHub 设备授权失败' })
      return
    }
    sendJson(res, 200, result.data)
    return
  }
  if (req.method === 'POST' && path === '/api/auth/github/oauth/authorize') {
    const body = await readBody(req)
    const result = startMockOAuthAuthorize(requestOrigin(req), body.redirect)
    if (result.error || !result.data) {
      sendJson(res, 400, { message: result.error ?? '无法发起 GitHub OAuth 登录' })
      return
    }
    sendJson(res, 200, result.data)
    return
  }
  if (req.method === 'POST' && path === '/api/auth/github/oauth/callback') {
    const body = await readBody(req)
    const code = typeof body.code === 'string' ? body.code : ''
    const state = typeof body.state === 'string' ? body.state : ''
    const current = hasToken(req) ? sessionUser : null
    const result = completeMockOAuthCallback(
      code,
      state,
      mockUsers,
      demoToken,
      current,
      inviteRequired,
      (user) => {
        sessionUser = user
      },
      (user) => {
        syncSessionUser(user)
      },
    )
    if (result.error || !result.data) {
      sendJson(res, result.status ?? 400, { message: result.error ?? 'GitHub OAuth 授权失败' })
      return
    }
    sendJson(res, 200, result.data)
    return
  }
  if (req.method === 'POST' && path === '/api/auth/github/complete-signup') {
    const body = await readBody(req)
    const inviteToken = typeof body.inviteToken === 'string' ? body.inviteToken.trim() : ''
    const inviteCode = typeof body.inviteCode === 'string' ? body.inviteCode.trim() : ''
    const result = completeMockGitHubSignup(
      inviteToken,
      inviteCode,
      mockUsers,
      demoToken,
      inviteList,
      (user) => {
        sessionUser = user
      },
    )
    if (result.error || !result.data) {
      sendJson(res, result.status ?? 400, { message: result.error ?? '完成 GitHub 注册失败' })
      return
    }
    sendJson(res, 200, result.data)
    return
  }

  if (req.method === 'POST' && path === '/api/auth/login') {
    const body = await readBody(req)
    if (typeof body.account !== 'string' || !body.account || typeof body.password !== 'string' || !body.password) {
      sendJson(res, 400, { message: '账号与密码不能为空' })
      return
    }
    const account = body.account.trim().toLowerCase()
    const matched = mockUsers.find(
      (u) => u.username.toLowerCase() === account || u.email.toLowerCase() === account,
    )
    if (matched) {
      if (matched.archived) {
        sendJson(res, 401, { message: '该账号已被归档，请联系管理员处理' })
        return
      }
      if (matched.disabled) {
        sendJson(res, 401, { message: '该账号已被禁用，请联系管理员处理' })
        return
      }
      if (!matched.hasPassword) {
        sendJson(res, 401, { message: '该账号尚未设置密码，请使用「忘记密码 / 邮箱验证码设密码」或绑定方式登录' })
        return
      }
      sessionUser = withResolvedAvatar(matched)
    } else {
      sessionUser = demoUser
    }
    const result: LoginResult = { token: demoToken, user: sessionUser }
    sendJson(res, 200, result)
    return
  }

  if (req.method === 'POST' && path === '/api/auth/register') {
    const body = await readBody(req)
    if (
      typeof body.username !== 'string' || !body.username ||
      typeof body.email !== 'string' || !body.email ||
      typeof body.password !== 'string' || !body.password ||
      typeof body.emailCode !== 'string' || !body.emailCode
    ) {
      sendJson(res, 400, { message: '请完整填写注册信息' })
      return
    }
    if (inviteRequired) {
      const code = typeof body.inviteCode === 'string' ? body.inviteCode.trim() : ''
      const foundInvite = inviteList.find((item) => item.code === code)
      if (!foundInvite || foundInvite.usedBy) {
        sendJson(res, 400, { message: '邀请码无效或已被使用' })
        return
      }
      foundInvite.usedBy = body.username
    }
    sessionUser = {
      ...demoUser,
      username: body.username,
      email: body.email.trim().toLowerCase(),
      emailBound: true,
      hasPassword: true,
      github: null,
      displayName: body.username,
      role: 'user',
    }
    const result: LoginResult = { token: demoToken, user: sessionUser }
    sendJson(res, 200, result)
    return
  }

  if (req.method === 'POST' && path === '/api/auth/email-code') {
    const body = await readBody(req)
    if (typeof body.email !== 'string' || !body.email.includes('@')) {
      sendJson(res, 400, { message: '邮箱格式不正确' })
      return
    }
    sendJson(res, 204, undefined)
    return
  }

  if (req.method === 'POST' && path === '/api/auth/password-reset/code') {
    const body = await readBody(req)
    const email = typeof body.email === 'string' ? body.email.trim().toLowerCase() : ''
    if (!email.includes('@')) {
      sendJson(res, 400, { message: '邮箱格式不正确' })
      return
    }
    if (email.endsWith('@users.noreply.github.com') || email.endsWith('@migrated.transcraft.local')) {
      sendJson(res, 400, { message: '占位邮箱不支持重置密码，请先登录设置页绑定真实邮箱' })
      return
    }
    sendJson(res, 204, undefined)
    return
  }

  if (req.method === 'POST' && path === '/api/auth/password-reset') {
    const body = await readBody(req)
    const email = typeof body.email === 'string' ? body.email.trim().toLowerCase() : ''
    const emailCode = typeof body.emailCode === 'string' ? body.emailCode.trim() : ''
    const newPassword = typeof body.newPassword === 'string' ? body.newPassword : ''
    if (!email.includes('@') || !emailCode || newPassword.length < 6) {
      sendJson(res, 400, { message: '请填写有效邮箱、验证码与至少 6 位新密码' })
      return
    }
    const matched = mockUsers.find((u) => u.email.toLowerCase() === email && u.emailBound)
    if (matched) {
      if (matched.archived || matched.disabled) {
        sendJson(res, 403, { message: '该账号当前状态不允许重置密码' })
        return
      }
      matched.hasPassword = true
    }
    sendJson(res, 204, undefined)
    return
  }

  if (req.method === 'GET' && path === '/api/users/me') {
    if (!requireAuth(req, res)) return
    sendJson(res, 200, withResolvedAvatar(sessionUser))
    return
  }
  if (req.method === 'PUT' && path === '/api/users/me') {
    if (!requireAuth(req, res)) return
    const body = await readBody(req)
    if (typeof body.displayName !== 'string' || typeof body.avatarUrl !== 'string' ||
        typeof body.primaryLanguage !== 'string' || !Array.isArray(body.secondaryLanguages)) {
      sendJson(res, 400, { message: '资料字段不完整' })
      return
    }
    mockCustomAvatars.set(sessionUser.id, body.avatarUrl.trim())
    syncSessionUser({
      ...sessionUser,
      displayName: body.displayName,
      avatarUrl: body.avatarUrl.trim(),
      primaryLanguage: body.primaryLanguage,
      secondaryLanguages: body.secondaryLanguages as string[],
    })
    sendJson(res, 200, sessionUser)
    return
  }
  if (req.method === 'POST' && path === '/api/users/me/password') {
    if (!requireAuth(req, res)) return
    const body = await readBody(req)
    if (typeof body.newPassword !== 'string' || body.newPassword.length < 6) {
      sendJson(res, 400, { message: '新密码长度至少为 6 位' })
      return
    }
    if (sessionUser.hasPassword && (typeof body.oldPassword !== 'string' || !body.oldPassword)) {
      sendJson(res, 400, { message: '请填写原密码与新密码' })
      return
    }
    syncSessionUser({ ...sessionUser, hasPassword: true })
    sendJson(res, 204, undefined)
    return
  }
  if (req.method === 'POST' && path === '/api/users/me/email-code') {
    if (!requireAuth(req, res)) return
    const body = await readBody(req)
    const email = typeof body.email === 'string' ? body.email.trim().toLowerCase() : ''
    if (!email || !email.includes('@') || email.endsWith('@users.noreply.github.com') || email.endsWith('@migrated.transcraft.local')) {
      sendJson(res, 400, { message: '请输入有效的真实邮箱地址' })
      return
    }
    if (mockUsers.some((u) => u.id !== sessionUser.id && u.email.toLowerCase() === email)) {
      sendJson(res, 409, { message: '该邮箱已被其他账号使用' })
      return
    }
    sendJson(res, 204, undefined)
    return
  }
  if (req.method === 'POST' && path === '/api/users/me/email') {
    if (!requireAuth(req, res)) return
    const body = await readBody(req)
    const email = typeof body.email === 'string' ? body.email.trim().toLowerCase() : ''
    const emailCode = typeof body.emailCode === 'string' ? body.emailCode.trim() : ''
    const password = typeof body.password === 'string' ? body.password : ''
    if (!email || !email.includes('@') || email.endsWith('@users.noreply.github.com') || email.endsWith('@migrated.transcraft.local')) {
      sendJson(res, 400, { message: '请输入有效的真实邮箱地址' })
      return
    }
    if (!emailCode) {
      sendJson(res, 400, { message: '请填写邮箱验证码' })
      return
    }
    if (password && password.length < 6) {
      sendJson(res, 400, { message: '登录密码长度至少为 6 位' })
      return
    }
    if (mockUsers.some((u) => u.id !== sessionUser.id && u.email.toLowerCase() === email)) {
      sendJson(res, 409, { message: '该邮箱已被其他账号使用' })
      return
    }
    syncSessionUser({
      ...sessionUser,
      email,
      emailBound: true,
      hasPassword: sessionUser.hasPassword || Boolean(password),
    })
    sendJson(res, 200, sessionUser)
    return
  }
  if (req.method === 'POST' && path === '/api/users/me/github/device/start') {
    if (!requireAuth(req, res)) return
    const result = startMockBindDeviceFlow(sessionUser)
    if (result.error || !result.data) {
      sendJson(res, result.status ?? 400, { message: result.error ?? '无法启动 GitHub 设备绑定' })
      return
    }
    sendJson(res, 200, result.data)
    return
  }
  if (req.method === 'POST' && path === '/api/users/me/github/device/poll') {
    if (!requireAuth(req, res)) return
    const body = await readBody(req)
    const deviceCode = typeof body.deviceCode === 'string' ? body.deviceCode.trim() : ''
    if (!deviceCode) {
      sendJson(res, 400, { message: '缺少设备授权码' })
      return
    }
    const result = pollMockBindDeviceFlow(deviceCode, sessionUser, mockUsers, (user) => {
      syncSessionUser(user)
    })
    if (result.error || !result.data) {
      sendJson(res, result.status ?? 400, { message: result.error ?? '查询 GitHub 绑定状态失败' })
      return
    }
    sendJson(res, 200, result.data)
    return
  }
  if (req.method === 'POST' && path === '/api/users/me/github/oauth/authorize') {
    if (!requireAuth(req, res)) return
    const body = await readBody(req)
    const result = startMockBindOAuthAuthorize(requestOrigin(req), sessionUser, body.redirect)
    if (result.error || !result.data) {
      sendJson(res, result.status ?? 400, { message: result.error ?? '无法发起 GitHub OAuth 绑定' })
      return
    }
    sendJson(res, 200, result.data)
    return
  }
  if (req.method === 'DELETE' && path === '/api/users/me/github') {
    if (!requireAuth(req, res)) return
    if (!sessionUser.github) {
      sendJson(res, 400, { message: '当前账号尚未绑定 GitHub' })
      return
    }
    if (!sessionUser.emailBound || !sessionUser.hasPassword) {
      sendJson(res, 400, { message: '请先绑定邮箱并设置登录密码后再解绑 GitHub，避免账号无法登录' })
      return
    }
    const customAvatar = mockCustomAvatars.get(sessionUser.id) ?? ''
    syncSessionUser({ ...sessionUser, github: null, avatarUrl: customAvatar })
    sendJson(res, 200, sessionUser)
    return
  }

  if (req.method === 'GET' && path === '/api/users') {
    if (!requireAuth(req, res)) return
    const q = queryParam(req, 'q').trim().toLowerCase()
    const list: UserOption[] = mockUsers
      .filter((u) => !u.archived && !u.disabled)
      .map((u) => withResolvedAvatar(u.username === sessionUser.username ? { ...u, ...sessionUser } : u))
      .filter((u) => !q || u.username.toLowerCase().includes(q) || u.displayName.toLowerCase().includes(q))
      .map((u) => ({
        username: u.username,
        displayName: u.displayName,
        avatarUrl: u.avatarUrl,
      }))
    sendJson(res, 200, list)
    return
  }

  const userHomeMatch = /^\/api\/users\/([^/]+)$/.exec(path)
  if (req.method === 'GET' && userHomeMatch) {
    if (!requireAuth(req, res)) return
    const name = decodeURIComponent(userHomeMatch[1])
    const found = mockUsers.find((u) => u.username === name)
    if (found?.archived) {
      sendJson(res, 404, { message: '用户不存在' })
      return
    }
    const baseRaw = name === sessionUser.username ? sessionUser : found
    if (!baseRaw) {
      sendJson(res, 404, { message: '用户不存在' })
      return
    }
    const base = withResolvedAvatar(baseRaw)
    const profile: UserPublicProfile = {
      username: base.username,
      displayName: base.displayName,
      avatarUrl: base.avatarUrl,
      primaryLanguage: base.primaryLanguage,
      secondaryLanguages: base.secondaryLanguages,
      followed: base.username === 'translator' ? followed : followed.slice(0, 1),
    }
    sendJson(res, 200, profile)
    return
  }

  if (req.method === 'GET' && path === '/api/projects/followed') {
    if (!requireAuth(req, res)) return
    sendJson(res, 200, followed.map((p) => ({ ...p, followed: true })))
    return
  }
  if (req.method === 'GET' && path === '/api/projects/manageable') {
    if (!requireAuth(req, res)) return
    const list = projects
      .filter((p) => p.role === 'owner' || p.role === 'maintainer' || hasProjectManageAccess(p.id))
      .map((p) => ({
        id: p.id,
        slug: p.slug,
        name: p.name,
        namespace: p.namespace,
        description: p.description,
        createdBy: p.createdBy,
        lastContributionAt: p.lastContributionAt,
        followed: followed.some((f) => f.id === p.id),
      }))
    sendJson(res, 200, list)
    return
  }
  if (req.method === 'GET' && path === '/api/projects/followed/progress') {
    if (!requireAuth(req, res)) return
    const lang = queryParam(req, 'lang')
    sendJson(res, 200, followedProgress(lang))
    return
  }
  if (req.method === 'GET' && path === '/api/projects') {
    if (!requireAuth(req, res)) return
    const sort = queryParam(req, 'sort')
    const list = projects.map((p) => ({
      id: p.id,
      slug: p.slug,
      name: p.name,
      namespace: p.namespace,
      description: p.description,
      createdBy: p.createdBy,
      lastContributionAt: p.lastContributionAt,
      followed: followed.some((f) => f.id === p.id),
    }))
    if (sort === 'creator') {
      list.sort((a, b) => a.createdBy.localeCompare(b.createdBy) || a.name.localeCompare(b.name))
    } else if (sort === 'activity') {
      // 时间一律为 UTC ISO 串，用 Date.parse 比较；无贡献记录的项目排在最后
      list.sort((a, b) => {
        if (!a.lastContributionAt) return 1
        if (!b.lastContributionAt) return -1
        return Date.parse(b.lastContributionAt) - Date.parse(a.lastContributionAt)
      })
    } else {
      list.sort((a, b) => a.name.localeCompare(b.name))
    }
    sendJson(res, 200, list)
    return
  }
  if (req.method === 'POST' && path === '/api/projects') {
    if (!requireAuth(req, res)) return
    const body = await readBody(req)
    if (typeof body.name !== 'string' || !body.name ||
        typeof body.namespace !== 'string' || !body.namespace) {
      sendJson(res, 400, { message: '项目名称与命名空间不能为空' })
      return
    }
    if (!validSlug(body.slug)) {
      sendJson(res, 400, { message: '地址标识只能包含小写字母、数字、点与连字符' })
      return
    }
    if (projects.some((p) => p.slug === body.slug)) {
      sendJson(res, 409, { message: '地址标识已被占用' })
      return
    }
    const created: ProjectDetail = {
      id: Math.max(0, ...projects.map((p) => p.id)) + 1,
      slug: body.slug,
      name: body.name,
      namespace: body.namespace,
      description: typeof body.description === 'string' ? body.description : '',
      createdBy: sessionUser.username,
      lastContributionAt: '',
      fileMask: typeof body.fileMask === 'string' ? body.fileMask : '',
      templatePath: typeof body.templatePath === 'string' ? body.templatePath : '',
      referenceLanguage: typeof body.referenceLanguage === 'string' && body.referenceLanguage ? body.referenceLanguage : 'en_us',
      // 创建者即为项目所有者
      role: 'owner',
      canManage: true,
    }
    projects.push(created)
    members[created.id] = [
      { username: sessionUser.username, displayName: sessionUser.displayName, avatarUrl: sessionUser.avatarUrl, role: 'owner' },
    ]
    followed.push({
      id: created.id,
      slug: created.slug,
      name: created.name,
      namespace: created.namespace,
      description: created.description,
      createdBy: created.createdBy,
      lastContributionAt: created.lastContributionAt,
    })
    sendJson(res, 200, created)
    return
  }

  const projectMatch = /^\/api\/projects\/([^/]+)$/.exec(path)
  if (projectMatch && req.method === 'GET') {
    if (!requireAuth(req, res)) return
    const found = projectByKey(projectMatch[1])
    if (!found) {
      sendJson(res, 404, { message: '项目不存在' })
      return
    }
    sendJson(res, 200, {
      ...found,
      followed: followed.some((f) => f.id === found.id),
      canManage: hasProjectManageAccess(found.id),
    })
    return
  }
  const projectFollowMatch = /^\/api\/projects\/(\d+)\/follow$/.exec(path)
  if (projectFollowMatch && req.method === 'POST') {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectFollowMatch[1])
    const found = projects.find((p) => p.id === projectId)
    if (!found) {
      sendJson(res, 404, { message: '项目不存在' })
      return
    }
    if (!followed.some((f) => f.id === projectId)) {
      followed.push({
        id: found.id,
        slug: found.slug,
        name: found.name,
        namespace: found.namespace,
        description: found.description,
        createdBy: found.createdBy,
        lastContributionAt: found.lastContributionAt,
      })
    }
    sendJson(res, 204, undefined)
    return
  }
  if (projectFollowMatch && req.method === 'DELETE') {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectFollowMatch[1])
    const idx = followed.findIndex((f) => f.id === projectId)
    if (idx >= 0) {
      followed.splice(idx, 1)
    }
    sendJson(res, 204, undefined)
    return
  }
  // 变更接口只按数字 id 寻址，slug 仅用于详情查询，与真实接口契约一致
  const projectPutMatch = /^\/api\/projects\/(\d+)$/.exec(path)
  if (projectPutMatch && req.method === 'DELETE') {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectPutMatch[1])
    const idx = projects.findIndex((p) => p.id === projectId)
    if (idx < 0) {
      sendJson(res, 404, { message: '项目不存在' })
      return
    }
    if (!hasProjectManageAccess(projectId)) {
      sendJson(res, 403, { message: '没有管理项目权限' })
      return
    }
    projects.splice(idx, 1)
    const followIdx = followed.findIndex((f) => f.id === projectId)
    if (followIdx >= 0) {
      followed.splice(followIdx, 1)
    }
    for (let i = parts.length - 1; i >= 0; i -= 1) {
      if (parts[i].projectId === projectId) {
        parts.splice(i, 1)
      }
    }
    delete members[projectId]
    delete projectGroupData[projectId]
    sendJson(res, 204, undefined)
    return
  }
  if (projectPutMatch && req.method === 'PUT') {
    if (!requireAuth(req, res)) return
    const found = projects.find((p) => p.id === Number(projectPutMatch[1]))
    if (!found) {
      sendJson(res, 404, { message: '项目不存在' })
      return
    }
    if (!hasProjectManageAccess(found.id)) {
      sendJson(res, 403, { message: '没有管理项目权限' })
      return
    }
    const body = await readBody(req)
    if (typeof body.name !== 'string' || !body.name ||
        typeof body.namespace !== 'string' || !body.namespace) {
      sendJson(res, 400, { message: '项目名称与命名空间不能为空' })
      return
    }
    if (body.slug !== undefined) {
      if (!validSlug(body.slug)) {
        sendJson(res, 400, { message: '地址标识只能包含小写字母、数字、点与连字符' })
        return
      }
      if (projects.some((p) => p.id !== found.id && p.slug === body.slug)) {
        sendJson(res, 409, { message: '地址标识已被占用' })
        return
      }
      found.slug = body.slug
    }
    found.name = body.name
    found.namespace = body.namespace
    found.description = typeof body.description === 'string' ? body.description : ''
    found.fileMask = typeof body.fileMask === 'string' ? body.fileMask : ''
    found.templatePath = typeof body.templatePath === 'string' ? body.templatePath : ''
    found.referenceLanguage = typeof body.referenceLanguage === 'string' && body.referenceLanguage ? body.referenceLanguage : found.referenceLanguage
    const summary = followed.find((p) => p.id === found.id)
    if (summary) {
      summary.slug = found.slug
      summary.name = found.name
      summary.namespace = found.namespace
      summary.description = found.description
    }
    sendJson(res, 200, {
      ...found,
      followed: followed.some((f) => f.id === found.id),
      canManage: hasProjectManageAccess(found.id),
    })
    return
  }

  const projectLanguagesMatch = /^\/api\/projects\/([^/]+)\/languages$/.exec(path)
  if (req.method === 'GET' && projectLanguagesMatch) {
    if (!requireAuth(req, res)) return
    const project = projectByKey(projectLanguagesMatch[1])
    if (!project) {
      sendJson(res, 404, { message: '项目不存在' })
      return
    }
    const projectId = project.id
    // 项目级完成情况为项目下各部件的汇总：百分比取平均，条数取合计
    const merged = new Map<string, { name: string; percentSum: number; partCount: number; untranslated: number; total: number }>()
    for (const part of parts.filter((p) => p.projectId === projectId)) {
      for (const row of languageProgressForPart(part.id)) {
        const slot = merged.get(row.code) ?? { name: row.name, percentSum: 0, partCount: 0, untranslated: 0, total: 0 }
        slot.percentSum += row.translatedPercent
        slot.partCount += 1
        slot.untranslated += row.untranslatedStrings
        slot.total += row.totalStrings
        merged.set(row.code, slot)
      }
    }
    const result: LanguageProgress[] = [...merged.entries()]
      .map(([code, slot]) => ({
        code,
        name: slot.name,
        translatedPercent: Math.round(slot.percentSum / slot.partCount),
        untranslatedStrings: slot.untranslated,
        totalStrings: slot.total,
      }))
      .sort((a, b) => b.translatedPercent - a.translatedPercent || a.code.localeCompare(b.code))
    sendJson(res, 200, result)
    return
  }

  const projectProgressMatch = /^\/api\/projects\/(\d+)\/progress$/.exec(path)
  if (req.method === 'GET' && projectProgressMatch) {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectProgressMatch[1])
    const lang = queryParam(req, 'lang')
    const list: PartProgress[] = parts
      .filter((p) => p.projectId === projectId)
      .map((p) => ({ ...p, ...partStatsForLanguage(p.id, lang) }))
    sendJson(res, 200, list)
    return
  }

  const membersMatch = /^\/api\/projects\/(\d+)\/members$/.exec(path)
  if (req.method === 'GET' && membersMatch) {
    if (!requireAuth(req, res)) return
    const list = (members[Number(membersMatch[1])] ?? []).map((m) => ({
      ...m,
      avatarUrl: resolvedMemberAvatar(m.username, m.avatarUrl),
    }))
    sendJson(res, 200, list)
    return
  }
  if (req.method === 'POST' && membersMatch) {
    if (!requireAuth(req, res)) return
    const projectId = Number(membersMatch[1])
    if (!hasProjectManageAccess(projectId)) {
      sendJson(res, 403, { message: '没有管理项目成员权限' })
      return
    }
    const body = await readBody(req)
    if (typeof body.username !== 'string' || !body.username) {
      sendJson(res, 400, { message: '用户名不能为空' })
      return
    }
    const user = mockUsers.find((u) => u.username === body.username)
    if (!user) {
      sendJson(res, 404, { message: '用户不存在' })
      return
    }
    const role = body.role === 'owner' || body.role === 'maintainer' ? body.role : 'translator'
    const list = members[projectId] ?? []
    if (list.some((m) => m.username === user.username)) {
      sendJson(res, 409, { message: '该用户已是项目成员' })
      return
    }
    list.push({
      username: user.username,
      displayName: user.displayName,
      avatarUrl: resolvedMemberAvatar(user.username, user.avatarUrl),
      role,
    })
    members[projectId] = list
    sendJson(res, 200, list.map((m) => ({ ...m, avatarUrl: resolvedMemberAvatar(m.username, m.avatarUrl) })))
    return
  }

  const projectMemberMatch = /^\/api\/projects\/(\d+)\/members\/([^/]+)$/.exec(path)
  if (req.method === 'PUT' && projectMemberMatch) {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectMemberMatch[1])
    if (!hasProjectManageAccess(projectId)) {
      sendJson(res, 403, { message: '没有管理项目成员权限' })
      return
    }
    const name = decodeURIComponent(projectMemberMatch[2])
    const body = await readBody(req)
    if (body.role !== 'owner' && body.role !== 'maintainer' && body.role !== 'translator') {
      sendJson(res, 400, { message: '项目成员角色不合法' })
      return
    }
    const member = (members[projectId] ?? []).find((m) => m.username === name)
    if (!member) {
      sendJson(res, 404, { message: '成员不存在' })
      return
    }
    member.role = body.role
    sendJson(res, 204, undefined)
    return
  }
  if (req.method === 'DELETE' && projectMemberMatch) {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectMemberMatch[1])
    if (!hasProjectManageAccess(projectId)) {
      sendJson(res, 403, { message: '没有管理项目成员权限' })
      return
    }
    const name = decodeURIComponent(projectMemberMatch[2])
    members[projectId] = (members[projectId] ?? []).filter((m) => m.username !== name)
    sendJson(res, 204, undefined)
    return
  }

  if (req.method === 'POST' && path === '/api/parts') {
    if (!requireAuth(req, res)) return
    const body = await readBody(req)
    if (typeof body.projectId !== 'number' ||
        typeof body.name !== 'string' || !body.name ||
        typeof body.namespace !== 'string' || !body.namespace ||
        typeof body.repoUrl !== 'string' || !body.repoUrl) {
      sendJson(res, 400, { message: '所属项目、部件名称、命名空间与仓库地址不能为空' })
      return
    }
    if (!hasProjectManageAccess(body.projectId)) {
      sendJson(res, 403, { message: '没有在该项目下创建部件的权限' })
      return
    }
    if (!validSlug(body.slug)) {
      sendJson(res, 400, { message: '地址标识只能包含小写字母、数字、点与连字符' })
      return
    }
    if (parts.some((p) => p.projectId === body.projectId && p.slug === body.slug)) {
      sendJson(res, 409, { message: '该项目下地址标识已被占用' })
      return
    }
    const input = body as unknown as PartInput
    const created: Part = {
      id: Math.max(0, ...parts.map((p) => p.id)) + 1,
      projectId: input.projectId,
      slug: input.slug,
      name: input.name,
      namespace: input.namespace,
      repoUrl: input.repoUrl,
      branch: typeof input.branch === 'string' && input.branch ? input.branch : 'main',
      pushMode: normalizePartPushMode(input.pushMode),
      prForkMode: normalizePartPrForkMode(input.prForkMode),
      forkOwner: typeof input.forkOwner === 'string' ? input.forkOwner : '',
      forkBranch: typeof input.forkBranch === 'string' ? input.forkBranch : '',
      fileMask: typeof input.fileMask === 'string' ? input.fileMask : '',
      templatePath: typeof input.templatePath === 'string' ? input.templatePath : '',
    }
    parts.push(created)
    sendJson(res, 200, created)
    return
  }

  const partMatch = /^\/api\/parts\/(\d+)$/.exec(path)
  if (req.method === 'GET' && partMatch) {
    if (!requireAuth(req, res)) return
    const found = parts.find((p) => p.id === Number(partMatch[1]))
    if (!found) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    const lang = queryParam(req, 'lang')
    const detail: PartDetail = {
      ...found,
      projectName: projects.find((p) => p.id === found.projectId)?.name ?? '',
      referenceLanguage: projects.find((p) => p.id === found.projectId)?.referenceLanguage ?? '',
      canManage: hasPartManageAccess(found),
      canApprove: hasApproveAccess(found, lang),
    }
    sendJson(res, 200, detail)
    return
  }
  if (req.method === 'DELETE' && partMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(partMatch[1])
    const idx = parts.findIndex((p) => p.id === partId)
    if (idx < 0) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(parts[idx])) {
      sendJson(res, 403, { message: '没有管理部件权限' })
      return
    }
    parts.splice(idx, 1)
    delete partMembers[partId]
    sendJson(res, 204, undefined)
    return
  }
  if (req.method === 'PUT' && partMatch) {
    if (!requireAuth(req, res)) return
    const found = parts.find((p) => p.id === Number(partMatch[1]))
    if (!found) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(found)) {
      sendJson(res, 403, { message: '没有管理部件权限' })
      return
    }
    const body = await readBody(req)
    if (typeof body.name !== 'string' || !body.name ||
        typeof body.namespace !== 'string' || !body.namespace ||
        typeof body.repoUrl !== 'string' || !body.repoUrl) {
      sendJson(res, 400, { message: '部件名称、命名空间与仓库地址不能为空' })
      return
    }
    if (body.slug !== undefined) {
      if (!validSlug(body.slug)) {
        sendJson(res, 400, { message: '地址标识只能包含小写字母、数字、点与连字符' })
        return
      }
      if (parts.some((p) => p.id !== found.id && p.projectId === found.projectId && p.slug === body.slug)) {
        sendJson(res, 409, { message: '该项目下地址标识已被占用' })
        return
      }
      found.slug = body.slug
    }
    found.name = body.name
    found.namespace = body.namespace
    found.repoUrl = body.repoUrl
    found.branch = typeof body.branch === 'string' && body.branch ? body.branch : 'main'
    found.pushMode = normalizePartPushMode(body.pushMode)
    found.prForkMode = normalizePartPrForkMode(body.prForkMode)
    found.forkOwner = typeof body.forkOwner === 'string' ? body.forkOwner : ''
    found.forkBranch = typeof body.forkBranch === 'string' ? body.forkBranch : ''
    found.fileMask = typeof body.fileMask === 'string' ? body.fileMask : ''
    found.templatePath = typeof body.templatePath === 'string' ? body.templatePath : ''
    sendJson(res, 200, found)
    return
  }

  const partLanguagesMatch = /^\/api\/parts\/(\d+)\/languages$/.exec(path)
  if (req.method === 'GET' && partLanguagesMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(partLanguagesMatch[1])
    if (!parts.some((p) => p.id === partId)) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    sendJson(res, 200, languageProgressForPart(partId))
    return
  }
  if (req.method === 'POST' && partLanguagesMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(partLanguagesMatch[1])
    const found = parts.find((p) => p.id === partId)
    if (!found) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(found)) {
      sendJson(res, 403, { message: '没有管理部件权限' })
      return
    }
    const body = await readBody(req)
    const code = typeof body.code === 'string' ? body.code.trim() : ''
    if (!languages.some((l) => l.code === code)) {
      sendJson(res, 400, { message: '不支持的语言代码' })
      return
    }
    if (languageProgressForPart(partId).some((l) => l.code === code)) {
      sendJson(res, 409, { message: '该语言已存在' })
      return
    }
    partRemovedLanguages[partId]?.delete(code)
    partLanguagePercents[partId] = partLanguagePercents[partId] ?? {}
    partLanguagePercents[partId][code] = 0
    sendJson(res, 200, languageProgressForPart(partId))
    return
  }

  const removePartLanguageMatch = /^\/api\/parts\/(\d+)\/languages\/([^/]+)$/.exec(path)
  if (req.method === 'DELETE' && removePartLanguageMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(removePartLanguageMatch[1])
    const code = decodeURIComponent(removePartLanguageMatch[2])
    const found = parts.find((p) => p.id === partId)
    if (!found) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(found)) {
      sendJson(res, 403, { message: '没有管理部件权限' })
      return
    }
    const refLang = projects.find((p) => p.id === found.projectId)?.referenceLanguage ?? 'en_us'
    if (code === refLang) {
      sendJson(res, 400, { message: '不能移除项目的参考语言' })
      return
    }
    delete partLanguagePercents[partId]?.[code]
    const removed = partRemovedLanguages[partId] ?? new Set<string>()
    removed.add(code)
    partRemovedLanguages[partId] = removed
    sendJson(res, 204, undefined)
    return
  }

  // 按地址段解析部件：详情、语言列表、成员配置都走这条 slug 路径
  const partSlugMatch = /^\/api\/projects\/([^/]+)\/parts\/([^/]+)$/.exec(path)
  if (req.method === 'GET' && partSlugMatch) {
    if (!requireAuth(req, res)) return
    const found = partBySlugs(partSlugMatch[1], partSlugMatch[2])
    if (!found) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    const lang = queryParam(req, 'lang')
    const detail: PartDetail = {
      ...found,
      projectName: projects.find((p) => p.id === found.projectId)?.name ?? '',
      referenceLanguage: projects.find((p) => p.id === found.projectId)?.referenceLanguage ?? '',
      canManage: hasPartManageAccess(found),
      canApprove: hasApproveAccess(found, lang),
    }
    sendJson(res, 200, detail)
    return
  }

  const partSlugLanguagesMatch = /^\/api\/projects\/([^/]+)\/parts\/([^/]+)\/languages$/.exec(path)
  if (req.method === 'GET' && partSlugLanguagesMatch) {
    if (!requireAuth(req, res)) return
    const found = partBySlugs(partSlugLanguagesMatch[1], partSlugLanguagesMatch[2])
    if (!found) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    sendJson(res, 200, languageProgressForPart(found.id))
    return
  }

  const partMembersMatch = /^\/api\/parts\/(\d+)\/members$/.exec(path)
  if (req.method === 'GET' && partMembersMatch) {
    if (!requireAuth(req, res)) return
    if (!parts.some((p) => p.id === Number(partMembersMatch[1]))) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    const list = (partMembers[Number(partMembersMatch[1])] ?? []).map((m) => ({
      ...m,
      avatarUrl: resolvedMemberAvatar(m.username, m.avatarUrl),
    }))
    sendJson(res, 200, list)
    return
  }
  if (req.method === 'POST' && partMembersMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(partMembersMatch[1])
    const ownerPart = parts.find((p) => p.id === partId)
    if (!ownerPart) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(ownerPart)) {
      sendJson(res, 403, { message: '没有管理部件成员权限' })
      return
    }
    const body = await readBody(req)
    const user = typeof body.username === 'string' ? mockUsers.find((u) => u.username === body.username) : undefined
    if (!user) {
      sendJson(res, 404, { message: '用户不存在' })
      return
    }
    if (body.role !== 'maintainer' && body.role !== 'translator') {
      sendJson(res, 400, { message: '部件成员角色只能是 maintainer 或 translator' })
      return
    }
    const role = body.role
    const list = partMembers[partId] ?? []
    if (list.some((m) => m.username === user.username)) {
      sendJson(res, 409, { message: '该用户已是部件成员' })
      return
    }
    list.push({
      username: user.username,
      displayName: user.displayName,
      avatarUrl: resolvedMemberAvatar(user.username, user.avatarUrl),
      role,
    })
    partMembers[partId] = list
    sendJson(res, 200, list.map((m) => ({ ...m, avatarUrl: resolvedMemberAvatar(m.username, m.avatarUrl) })))
    return
  }

  const partMemberItemMatch = /^\/api\/parts\/(\d+)\/members\/([^/]+)$/.exec(path)
  if (req.method === 'PUT' && partMemberItemMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(partMemberItemMatch[1])
    const ownerPart = parts.find((p) => p.id === partId)
    if (!ownerPart) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(ownerPart)) {
      sendJson(res, 403, { message: '没有管理部件成员权限' })
      return
    }
    const name = decodeURIComponent(partMemberItemMatch[2])
    const body = await readBody(req)
    if (body.role !== 'maintainer' && body.role !== 'translator') {
      sendJson(res, 400, { message: '部件成员角色只能是 maintainer 或 translator' })
      return
    }
    const member = (partMembers[partId] ?? []).find((m) => m.username === name)
    if (!member) {
      sendJson(res, 404, { message: '部件成员不存在' })
      return
    }
    member.role = body.role
    sendJson(res, 204, undefined)
    return
  }
  if (req.method === 'DELETE' && partMemberItemMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(partMemberItemMatch[1])
    const ownerPart = parts.find((p) => p.id === partId)
    if (!ownerPart) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(ownerPart)) {
      sendJson(res, 403, { message: '没有管理部件成员权限' })
      return
    }
    const name = decodeURIComponent(partMemberItemMatch[2])
    partMembers[partId] = (partMembers[partId] ?? []).filter((m) => m.username !== name)
    sendJson(res, 204, undefined)
    return
  }

  const langMembersMatch = /^\/api\/parts\/(\d+)\/languages\/([a-z0-9_]+)\/members$/.exec(path)
  if (req.method === 'GET' && langMembersMatch) {
    if (!requireAuth(req, res)) return
    if (!parts.some((p) => p.id === Number(langMembersMatch[1]))) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    const list = (languageMembers[`${langMembersMatch[1]}|${langMembersMatch[2]}`] ?? []).map((m) => ({
      ...m,
      avatarUrl: resolvedMemberAvatar(m.username, m.avatarUrl),
    }))
    sendJson(res, 200, list)
    return
  }
  if (req.method === 'POST' && langMembersMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(langMembersMatch[1])
    const ownerPart = parts.find((p) => p.id === partId)
    if (!ownerPart) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(ownerPart)) {
      sendJson(res, 403, { message: '没有管理语言成员权限' })
      return
    }
    const body = await readBody(req)
    const user = typeof body.username === 'string' ? mockUsers.find((u) => u.username === body.username) : undefined
    if (!user) {
      sendJson(res, 404, { message: '用户不存在' })
      return
    }
    if (body.role !== 'proofreader' && body.role !== 'translator') {
      sendJson(res, 400, { message: '语言成员角色只能是 proofreader 或 translator' })
      return
    }
    const role = body.role
    const slotKey = `${partId}|${langMembersMatch[2]}`
    const list = languageMembers[slotKey] ?? []
    if (list.some((m) => m.username === user.username)) {
      sendJson(res, 409, { message: '该用户已是该语言成员' })
      return
    }
    list.push({
      username: user.username,
      displayName: user.displayName,
      avatarUrl: resolvedMemberAvatar(user.username, user.avatarUrl),
      role,
    })
    languageMembers[slotKey] = list
    sendJson(res, 200, list.map((m) => ({ ...m, avatarUrl: resolvedMemberAvatar(m.username, m.avatarUrl) })))
    return
  }

  const langMemberItemMatch = /^\/api\/parts\/(\d+)\/languages\/([a-z0-9_]+)\/members\/([^/]+)$/.exec(path)
  if (req.method === 'PUT' && langMemberItemMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(langMemberItemMatch[1])
    const ownerPart = parts.find((p) => p.id === partId)
    if (!ownerPart) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(ownerPart)) {
      sendJson(res, 403, { message: '没有管理语言成员权限' })
      return
    }
    const slotKey = `${partId}|${langMemberItemMatch[2]}`
    const name = decodeURIComponent(langMemberItemMatch[3])
    const body = await readBody(req)
    if (body.role !== 'proofreader' && body.role !== 'translator') {
      sendJson(res, 400, { message: '语言成员角色只能是 proofreader 或 translator' })
      return
    }
    const member = (languageMembers[slotKey] ?? []).find((m) => m.username === name)
    if (!member) {
      sendJson(res, 404, { message: '语言成员不存在' })
      return
    }
    member.role = body.role
    sendJson(res, 204, undefined)
    return
  }
  if (req.method === 'DELETE' && langMemberItemMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(langMemberItemMatch[1])
    const ownerPart = parts.find((p) => p.id === partId)
    if (!ownerPart) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(ownerPart)) {
      sendJson(res, 403, { message: '没有管理语言成员权限' })
      return
    }
    const slotKey = `${langMemberItemMatch[1]}|${langMemberItemMatch[2]}`
    const name = decodeURIComponent(langMemberItemMatch[3])
    languageMembers[slotKey] = (languageMembers[slotKey] ?? []).filter((m) => m.username !== name)
    sendJson(res, 204, undefined)
    return
  }

  const entriesMatch = /^\/api\/parts\/(\d+)\/entries$/.exec(path)
  if (req.method === 'GET' && entriesMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(entriesMatch[1])
    const lang = queryParam(req, 'lang')
    const list = entries[partId] ?? []
    // 第一语言对照文本取用户主语言的既有译文，缺省回退到该语言的初始数据
    const primaryLang = sessionUser.primaryLanguage
    const result: TranslationEntry[] = list.map((entry) => ({
      key: entry.key,
      source: entry.source,
      primary: savedTargets[`${partId}|${primaryLang}|${entry.key}`] ?? (primaryLang === 'zh_cn' ? entry.zhCn : ''),
      target: savedTargets[`${partId}|${lang}|${entry.key}`] ?? (lang === 'zh_cn' ? entry.zhCn : ''),
      approved: savedApproved[`${partId}|${lang}|${entry.key}`] ?? false,
      suggestionCount: (suggestionList[`${partId}|${lang}|${entry.key}`] ?? []).length,
    }))
    sendJson(res, 200, result)
    return
  }

  const saveEntryMatch = /^\/api\/parts\/(\d+)\/entries\/([^/]+)$/.exec(path)
  if (req.method === 'PUT' && saveEntryMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(saveEntryMatch[1])
    const key = decodeURIComponent(saveEntryMatch[2])
    const lang = queryParam(req, 'lang')
    const body = await readBody(req)
    if (typeof body.text !== 'string') {
      sendJson(res, 400, { message: '缺少译文内容' })
      return
    }
    if (!(entries[partId] ?? []).some((entry) => entry.key === key)) {
      sendJson(res, 404, { message: '条目不存在' })
      return
    }
    savedTargets[`${partId}|${lang}|${key}`] = body.text
    // 译文被修改后原批准结论不再成立，重新进入待批准状态
    delete savedApproved[`${partId}|${lang}|${key}`]
    // 保存译文视为一次贡献，刷新项目的最后贡献时间供活动排序演示
    const ownerPart = parts.find((p) => p.id === partId)
    const ownerProject = projects.find((p) => p.id === ownerPart?.projectId)
    if (ownerProject) {
      ownerProject.lastContributionAt = new Date().toISOString()
      const followedItem = followed.find((p) => p.id === ownerProject.id)
      if (followedItem) {
        followedItem.lastContributionAt = ownerProject.lastContributionAt
      }
    }
    sendJson(res, 204, undefined)
    return
  }

  const importEntriesMatch = /^\/api\/parts\/(\d+)\/entries\/import$/.exec(path)
  if (req.method === 'POST' && importEntriesMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(importEntriesMatch[1])
    const lang = queryParam(req, 'lang')
    const ownerPart = parts.find((p) => p.id === partId)
    const partEntriesList = entries[partId]
    if (!ownerPart || !partEntriesList) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    const body = await readBody(req)
    const rawEntries = body.entries
    const overwrite = Boolean(body.overwrite)
    if (overwrite && !hasApproveAccess(ownerPart, lang)) {
      sendJson(res, 403, { message: '覆盖已有译文需要批准或管理权限' })
      return
    }
    if (!rawEntries || typeof rawEntries !== 'object' || Array.isArray(rawEntries)) {
      sendJson(res, 400, { message: '请提供平铺键值 JSON 对象' })
      return
    }
    let imported = 0
    let skipped = 0
    const record = rawEntries as Record<string, unknown>
    for (const item of partEntriesList) {
      const incoming = record[item.key]
      if (typeof incoming !== 'string' || !incoming) {
        continue
      }
      const current = savedTargets[`${partId}|${lang}|${item.key}`] ?? (lang === 'zh_cn' ? item.zhCn : '')
      if (current && !overwrite) {
        skipped += 1
        continue
      }
      savedTargets[`${partId}|${lang}|${item.key}`] = incoming
      delete savedApproved[`${partId}|${lang}|${item.key}`]
      imported += 1
    }
    if (imported > 0) {
      const ownerProject = projects.find((p) => p.id === ownerPart.projectId)
      if (ownerProject) {
        ownerProject.lastContributionAt = new Date().toISOString()
        const followedItem = followed.find((p) => p.id === ownerProject.id)
        if (followedItem) {
          followedItem.lastContributionAt = ownerProject.lastContributionAt
        }
      }
    }
    const result: ImportResult = { imported, skipped }
    sendJson(res, 200, result)
    return
  }

  const approveMatch = /^\/api\/parts\/(\d+)\/entries\/([^/]+)\/approve$/.exec(path)
  if (req.method === 'POST' && approveMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(approveMatch[1])
    const key = decodeURIComponent(approveMatch[2])
    const lang = queryParam(req, 'lang')
    const ownerPart = parts.find((p) => p.id === partId)
    const entry = (entries[partId] ?? []).find((item) => item.key === key)
    if (!ownerPart || !entry) {
      sendJson(res, 404, { message: '条目不存在' })
      return
    }
    if (!hasApproveAccess(ownerPart, lang)) {
      sendJson(res, 403, { message: '没有批准权限' })
      return
    }
    const targetText = savedTargets[`${partId}|${lang}|${key}`] ?? (lang === 'zh_cn' ? entry.zhCn : '')
    if (!targetText.trim()) {
      sendJson(res, 400, { message: '译文为空，不能批准' })
      return
    }
    savedApproved[`${partId}|${lang}|${key}`] = true
    sendJson(res, 204, undefined)
    return
  }

  const suggestionMatch = /^\/api\/parts\/(\d+)\/entries\/([^/]+)\/suggestions$/.exec(path)
  if (req.method === 'GET' && suggestionMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(suggestionMatch[1])
    const key = decodeURIComponent(suggestionMatch[2])
    const lang = queryParam(req, 'lang')
    if (!(entries[partId] ?? []).some((entry) => entry.key === key)) {
      sendJson(res, 404, { message: '条目不存在' })
      return
    }
    sendJson(res, 200, suggestionList[`${partId}|${lang}|${key}`] ?? [])
    return
  }
  if (req.method === 'POST' && suggestionMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(suggestionMatch[1])
    const key = decodeURIComponent(suggestionMatch[2])
    const lang = queryParam(req, 'lang')
    const body = await readBody(req)
    if (typeof body.text !== 'string' || !body.text.trim()) {
      sendJson(res, 400, { message: '缺少建议内容' })
      return
    }
    if (!(entries[partId] ?? []).some((entry) => entry.key === key)) {
      sendJson(res, 404, { message: '条目不存在' })
      return
    }
    const storeKey = `${partId}|${lang}|${key}`
    const stored = suggestionList[storeKey] ?? []
    const created: TranslationSuggestion = {
      id: nextSuggestionId++,
      username: sessionUser.username,
      displayName: sessionUser.displayName,
      text: body.text.trim(),
      createdAt: new Date().toISOString(),
    }
    stored.push(created)
    suggestionList[storeKey] = stored
    sendJson(res, 200, created)
    return
  }

  const acceptSuggestionMatch = /^\/api\/parts\/(\d+)\/entries\/([^/]+)\/suggestions\/(\d+)\/accept$/.exec(path)
  if (req.method === 'POST' && acceptSuggestionMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(acceptSuggestionMatch[1])
    const key = decodeURIComponent(acceptSuggestionMatch[2])
    const suggestionId = Number(acceptSuggestionMatch[3])
    const lang = queryParam(req, 'lang')
    const ownerPart = parts.find((p) => p.id === partId)
    if (!ownerPart || !(entries[partId] ?? []).some((entry) => entry.key === key)) {
      sendJson(res, 404, { message: '条目不存在' })
      return
    }
    if (!hasApproveAccess(ownerPart, lang)) {
      sendJson(res, 403, { message: '没有批准权限' })
      return
    }
    const storeKey = `${partId}|${lang}|${key}`
    const stored = suggestionList[storeKey] ?? []
    const item = stored.find((s) => s.id === suggestionId)
    if (!item) {
      sendJson(res, 404, { message: '建议不存在' })
      return
    }
    savedTargets[storeKey] = item.text
    savedApproved[storeKey] = true
    suggestionList[storeKey] = stored.filter((s) => s.id !== suggestionId)
    const ownerProject = projects.find((p) => p.id === ownerPart.projectId)
    if (ownerProject) {
      ownerProject.lastContributionAt = new Date().toISOString()
    }
    sendJson(res, 204, undefined)
    return
  }

  const rejectSuggestionMatch = /^\/api\/parts\/(\d+)\/entries\/([^/]+)\/suggestions\/(\d+)$/.exec(path)
  if (req.method === 'DELETE' && rejectSuggestionMatch) {
    if (!requireAuth(req, res)) return
    const partId = Number(rejectSuggestionMatch[1])
    const key = decodeURIComponent(rejectSuggestionMatch[2])
    const suggestionId = Number(rejectSuggestionMatch[3])
    const lang = queryParam(req, 'lang')
    const ownerPart = parts.find((p) => p.id === partId)
    if (!ownerPart || !(entries[partId] ?? []).some((entry) => entry.key === key)) {
      sendJson(res, 404, { message: '条目不存在' })
      return
    }
    if (!hasApproveAccess(ownerPart, lang)) {
      sendJson(res, 403, { message: '没有批准权限' })
      return
    }
    const storeKey = `${partId}|${lang}|${key}`
    const stored = suggestionList[storeKey] ?? []
    if (!stored.some((s) => s.id === suggestionId)) {
      sendJson(res, 404, { message: '建议不存在' })
      return
    }
    suggestionList[storeKey] = stored.filter((s) => s.id !== suggestionId)
    sendJson(res, 204, undefined)
    return
  }

  const projectGroupsMatch = /^\/api\/projects\/(\d+)\/groups$/.exec(path)
  if (req.method === 'GET' && projectGroupsMatch) {
    if (!requireAuth(req, res)) return
    sendJson(res, 200, projectGroupData[Number(projectGroupsMatch[1])] ?? [])
    return
  }
  if (req.method === 'POST' && projectGroupsMatch) {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectGroupsMatch[1])
    if (!hasProjectManageAccess(projectId)) {
      sendJson(res, 403, { message: '没有管理用户组权限' })
      return
    }
    const body = await readBody(req)
    if (typeof body.name !== 'string' || !body.name || !Array.isArray(body.permissions) || !Array.isArray(body.members)) {
      sendJson(res, 400, { message: '用户组字段不完整' })
      return
    }
    const list = projectGroupData[projectId] ?? []
    const maxId = Math.max(0, ...Object.values(projectGroupData).flat().map((g) => g.id))
    list.push({ id: maxId + 1, projectId, name: body.name, permissions: body.permissions as string[], members: body.members as string[] })
    projectGroupData[projectId] = list
    sendJson(res, 200, list)
    return
  }

  const projectGroupMatch = /^\/api\/projects\/(\d+)\/groups\/(\d+)$/.exec(path)
  if (req.method === 'PUT' && projectGroupMatch) {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectGroupMatch[1])
    if (!hasProjectManageAccess(projectId)) {
      sendJson(res, 403, { message: '没有管理用户组权限' })
      return
    }
    const groupId = Number(projectGroupMatch[2])
    const list = projectGroupData[projectId] ?? []
    const found = list.find((g) => g.id === groupId)
    if (!found) {
      sendJson(res, 404, { message: '用户组不存在' })
      return
    }
    const body = await readBody(req)
    if (typeof body.name !== 'string' || !body.name || !Array.isArray(body.permissions) || !Array.isArray(body.members)) {
      sendJson(res, 400, { message: '用户组字段不完整' })
      return
    }
    found.name = body.name
    found.permissions = body.permissions as string[]
    found.members = body.members as string[]
    sendJson(res, 200, list)
    return
  }
  if (req.method === 'DELETE' && projectGroupMatch) {
    if (!requireAuth(req, res)) return
    const projectId = Number(projectGroupMatch[1])
    if (!hasProjectManageAccess(projectId)) {
      sendJson(res, 403, { message: '没有管理用户组权限' })
      return
    }
    const groupId = Number(projectGroupMatch[2])
    const list = projectGroupData[projectId] ?? []
    if (!list.some((g) => g.id === groupId)) {
      sendJson(res, 404, { message: '用户组不存在' })
      return
    }
    projectGroupData[projectId] = list.filter((g) => g.id !== groupId)
    sendJson(res, 204, undefined)
    return
  }

  if (req.method === 'GET' && path === '/api/admin/users') {
    if (!requireAdmin(req, res)) return
    const statusFilter = queryParam(req, 'status').trim().toLowerCase()
    const list = mockUsers
      .filter((u) => {
        switch (statusFilter) {
          case 'unarchived':
            return !u.archived
          case 'disabled':
            return !u.archived && u.disabled
          case 'archived':
            return u.archived
          default:
            return true
        }
      })
      .map((u) => withResolvedAvatar(u.username === sessionUser.username ? { ...u, ...sessionUser } : u))
    sendJson(res, 200, list)
    return
  }

  const roleMatch = /^\/api\/admin\/users\/([^/]+)\/role$/.exec(path)
  if (req.method === 'PUT' && roleMatch) {
    if (!requireAdmin(req, res)) return
    const name = decodeURIComponent(roleMatch[1])
    const body = await readBody(req)
    if (body.role !== 'admin' && body.role !== 'owner' && body.role !== 'user') {
      sendJson(res, 400, { message: '角色取值不合法' })
      return
    }
    const found = mockUsers.find((u) => u.username === name)
    if (!found) {
      sendJson(res, 404, { message: '用户不存在' })
      return
    }
    found.role = body.role
    if (name === sessionUser.username) {
      sessionUser = { ...sessionUser, role: body.role }
    }
    sendJson(res, 204, undefined)
    return
  }

  const disabledMatch = /^\/api\/admin\/users\/([^/]+)\/disabled$/.exec(path)
  if (req.method === 'PUT' && disabledMatch) {
    if (!requireAdmin(req, res)) return
    const name = decodeURIComponent(disabledMatch[1])
    const body = await readBody(req)
    if (typeof body.disabled !== 'boolean') {
      sendJson(res, 400, { message: '请求参数格式错误' })
      return
    }
    const found = mockUsers.find((u) => u.username === name)
    if (!found) {
      sendJson(res, 404, { message: '用户不存在' })
      return
    }
    if (body.disabled && found.username === sessionUser.username) {
      sendJson(res, 400, { message: '不能禁用当前登录账号' })
      return
    }
    if (found.role === 'owner' && sessionUser.role !== 'owner') {
      sendJson(res, 403, { message: '只有站点所有者可以修改所有者账号状态' })
      return
    }
    found.disabled = body.disabled
    sendJson(res, 200, withResolvedAvatar(found))
    return
  }

  const archivedMatch = /^\/api\/admin\/users\/([^/]+)\/archived$/.exec(path)
  if (req.method === 'PUT' && archivedMatch) {
    if (!requireAdmin(req, res)) return
    const name = decodeURIComponent(archivedMatch[1])
    const body = await readBody(req)
    if (typeof body.archived !== 'boolean') {
      sendJson(res, 400, { message: '请求参数格式错误' })
      return
    }
    const found = mockUsers.find((u) => u.username === name)
    if (!found) {
      sendJson(res, 404, { message: '用户不存在' })
      return
    }
    if (body.archived && found.username === sessionUser.username) {
      sendJson(res, 400, { message: '不能归档当前登录账号' })
      return
    }
    if (found.role === 'owner' && sessionUser.role !== 'owner') {
      sendJson(res, 403, { message: '只有站点所有者可以归档或恢复所有者账号' })
      return
    }
    found.archived = body.archived
    found.archivedAt = body.archived ? new Date().toISOString() : ''
    sendJson(res, 200, withResolvedAvatar(found))
    return
  }

  if (req.method === 'GET' && path === '/api/admin/register-config') {
    if (!requireAdmin(req, res)) return
    sendJson(res, 200, { inviteRequired })
    return
  }
  if (req.method === 'PUT' && path === '/api/admin/register-config') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    if (typeof body.inviteRequired !== 'boolean') {
      sendJson(res, 400, { message: '配置格式错误' })
      return
    }
    inviteRequired = body.inviteRequired
    sendJson(res, 200, { inviteRequired })
    return
  }

  if (req.method === 'GET' && path === '/api/admin/invites') {
    if (!requireAdmin(req, res)) return
    sendJson(res, 200, inviteList)
    return
  }
  if (req.method === 'POST' && path === '/api/admin/invites') {
    if (!requireAdmin(req, res)) return
    const created: InviteCode = {
      code: `INVITE-${String(nextInviteSeq++).padStart(4, '0')}`,
      createdAt: new Date().toISOString(),
      usedBy: '',
    }
    inviteList.push(created)
    sendJson(res, 200, created)
    return
  }

  const inviteMatch = /^\/api\/admin\/invites\/([^/]+)$/.exec(path)
  if (req.method === 'DELETE' && inviteMatch) {
    if (!requireAdmin(req, res)) return
    const code = decodeURIComponent(inviteMatch[1])
    const index = inviteList.findIndex((i) => i.code === code)
    if (index >= 0) {
      inviteList.splice(index, 1)
    }
    sendJson(res, 204, undefined)
    return
  }

  if (req.method === 'GET' && path === '/api/admin/groups') {
    if (!requireAdmin(req, res)) return
    sendJson(res, 200, siteGroupData)
    return
  }
  if (req.method === 'POST' && path === '/api/admin/groups') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    if (typeof body.name !== 'string' || !body.name || !Array.isArray(body.members)) {
      sendJson(res, 400, { message: '用户组字段不完整' })
      return
    }
    const maxId = Math.max(0, ...siteGroupData.map((g) => g.id))
    siteGroupData.push({ id: maxId + 1, name: body.name, members: body.members as string[] })
    sendJson(res, 200, siteGroupData)
    return
  }

  const siteGroupMatch = /^\/api\/admin\/groups\/(\d+)$/.exec(path)
  if (req.method === 'PUT' && siteGroupMatch) {
    if (!requireAdmin(req, res)) return
    const found = siteGroupData.find((g) => g.id === Number(siteGroupMatch[1]))
    if (!found) {
      sendJson(res, 404, { message: '用户组不存在' })
      return
    }
    const body = await readBody(req)
    if (typeof body.name !== 'string' || !body.name || !Array.isArray(body.members)) {
      sendJson(res, 400, { message: '用户组字段不完整' })
      return
    }
    found.name = body.name
    found.members = body.members as string[]
    sendJson(res, 200, siteGroupData)
    return
  }
  if (req.method === 'DELETE' && siteGroupMatch) {
    if (!requireAdmin(req, res)) return
    const index = siteGroupData.findIndex((g) => g.id === Number(siteGroupMatch[1]))
    if (index < 0) {
      sendJson(res, 404, { message: '用户组不存在' })
      return
    }
    siteGroupData.splice(index, 1)
    sendJson(res, 204, undefined)
    return
  }

  if (req.method === 'PUT' && path === '/api/admin/site-links') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    if (typeof body.contact !== 'string' || typeof body.docs !== 'string' ||
        typeof body.contribute !== 'string' || typeof body.support !== 'string') {
      sendJson(res, 400, { message: '链接字段不完整' })
      return
    }
    siteLinkConfig = {
      contact: body.contact,
      docs: body.docs,
      contribute: body.contribute,
      support: body.support,
    }
    sendJson(res, 200, siteLinkConfig)
    return
  }

  if (req.method === 'PUT' && path === '/api/admin/announcements') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    const login = typeof body.login === 'string' ? body.login.trim() : ''
    if ([...login].length > 2000) {
      sendJson(res, 400, { message: '登录界面公告内容不能超过 2000 个字符' })
      return
    }
    siteAnnouncementsConfig = { login }
    sendJson(res, 200, siteAnnouncementsConfig)
    return
  }

  if (req.method === 'GET' && path === '/api/admin/github-auth') {
    if (!requireAdmin(req, res)) return
    sendJson(res, 200, getGitHubAdminConfig(requestOrigin(req)))
    return
  }

  if (req.method === 'PUT' && path === '/api/admin/github-auth') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    const result = updateGitHubAdminConfig(
      {
        enabled: Boolean(body.enabled),
        clientId: typeof body.clientId === 'string' ? body.clientId : '',
        clientSecret: typeof body.clientSecret === 'string' ? body.clientSecret : undefined,
        clearClientSecret: Boolean(body.clearClientSecret),
      },
      requestOrigin(req),
    )
    if (result.error || !result.config) {
      sendJson(res, 400, { message: result.error ?? '保存 GitHub 登录配置失败' })
      return
    }
    sendJson(res, 200, result.config)
    return
  }

  if (req.method === 'GET' && path === '/api/admin/git-config') {
    if (!requireAdmin(req, res)) return
    const { token: _hidden, ...publicView } = mockGitConfigState
    sendJson(res, 200, publicView)
    return
  }

  if (req.method === 'PUT' && path === '/api/admin/git-config') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    const authorName = typeof body.authorName === 'string' && body.authorName.trim() ? body.authorName.trim() : 'TransCraft Bot'
    const authorEmail = typeof body.authorEmail === 'string' && body.authorEmail.trim() ? body.authorEmail.trim() : 'transcraft@example.com'
    if (!authorEmail.includes('@')) {
      sendJson(res, 400, { message: 'Git 提交作者邮箱格式不正确' })
      return
    }
    const pushMode = body.pushMode === 'pr' ? 'pr' : 'direct'
    const prUseFork = Boolean(body.prUseFork)
    const forkOwner = typeof body.forkOwner === 'string' ? body.forkOwner.trim() : ''
    const rawPrefix = typeof body.prBranchPrefix === 'string' ? body.prBranchPrefix.trim().replace(/^\/+|\/+$/g, '') : ''
    const prBranchPrefix = rawPrefix || 'transcraft'

    if (body.clearToken) {
      mockGitConfigState.token = ''
      mockGitConfigState.tokenSource = 'none'
    } else if (typeof body.githubToken === 'string' && body.githubToken.trim() !== '') {
      mockGitConfigState.token = body.githubToken.trim()
      mockGitConfigState.tokenSource = 'database'
    } else if (mockGitConfigState.token !== '') {
      mockGitConfigState.tokenSource = 'database'
    } else {
      mockGitConfigState.tokenSource = 'none'
    }
    mockGitConfigState.authorName = authorName
    mockGitConfigState.authorEmail = authorEmail
    mockGitConfigState.hasToken = mockGitConfigState.token !== ''
    mockGitConfigState.pushMode = pushMode
    mockGitConfigState.prUseFork = prUseFork
    mockGitConfigState.forkOwner = forkOwner
    mockGitConfigState.prBranchPrefix = prBranchPrefix
    mockGitConfigState.source = 'database'
    const { token: _hidden, ...publicView } = mockGitConfigState
    sendJson(res, 200, publicView)
    return
  }

  if (req.method === 'GET' && path === '/api/admin/smtp') {
    if (!requireAdmin(req, res)) return
    const { password: _hidden, ...publicView } = mockSmtpState
    sendJson(res, 200, publicView)
    return
  }

  if (req.method === 'PUT' && path === '/api/admin/smtp') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    const enabled = Boolean(body.enabled)
    const host = typeof body.host === 'string' ? body.host.trim() : ''
    const rawPort = typeof body.port === 'number' && Number.isFinite(body.port) ? Math.trunc(body.port) : 587
    const port = rawPort === 0 ? 587 : rawPort
    const username = typeof body.username === 'string' ? body.username.trim() : ''
    const from = typeof body.from === 'string' ? body.from.trim() : ''
    const useTls = Boolean(body.useTls)
    if (host.length > 255 || username.length > 255 || from.length > 255) {
      sendJson(res, 400, { message: 'SMTP 配置字段长度不能超过 255 字符' })
      return
    }
    if (/[\s/\\@]/.test(host) || (host.includes(':') && !/^(\[[\da-fA-F:]+\]|[\da-fA-F:]+)$/.test(host))) {
      sendJson(res, 400, { message: 'SMTP 服务器地址格式不正确，请仅填写主机名或 IP' })
      return
    }
    if (port < 1 || port > 65535) {
      sendJson(res, 400, { message: 'SMTP 端口必须在 1 到 65535 之间' })
      return
    }
    if (from && !from.includes('@')) {
      sendJson(res, 400, { message: '发件人邮箱格式不正确' })
      return
    }
    if (enabled && !host) {
      sendJson(res, 400, { message: '启用 SMTP 发信时必须填写服务器地址' })
      return
    }
    if (enabled && !(from || username).includes('@')) {
      sendJson(res, 400, { message: '启用 SMTP 发信时必须填写有效的发件人地址或认证用户名' })
      return
    }
    if (body.clearPassword) {
      mockSmtpState.password = ''
    } else if (typeof body.password === 'string' && body.password !== '') {
      mockSmtpState.password = body.password
    } else if (
      mockSmtpState.password !== '' &&
      host !== '' &&
      (host.toLowerCase() !== mockSmtpState.host.toLowerCase() ||
        username !== mockSmtpState.username ||
        port !== mockSmtpState.port ||
        (mockSmtpState.useTls && !useTls))
    ) {
      sendJson(res, 400, { message: '修改服务器地址、端口、认证用户名或关闭 TLS 时，请重新输入 SMTP 密码或先清空旧密码' })
      return
    }
    mockSmtpState.enabled = enabled
    mockSmtpState.host = host
    mockSmtpState.port = port
    mockSmtpState.username = username
    mockSmtpState.from = from
    mockSmtpState.useTls = useTls
    mockSmtpState.hasPassword = mockSmtpState.password !== ''
    mockSmtpState.source = 'database'
    const { password: _hidden, ...publicView } = mockSmtpState
    sendJson(res, 200, publicView)
    return
  }

  if (req.method === 'POST' && path === '/api/admin/smtp/test') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    const to = typeof body.to === 'string' ? body.to.trim() : ''
    if (!to.includes('@')) {
      sendJson(res, 400, { message: '邮箱格式不正确' })
      return
    }
    const host = typeof body.host === 'string' ? body.host.trim() : mockSmtpState.host
    const rawPort = typeof body.port === 'number' && Number.isFinite(body.port) ? Math.trunc(body.port) : mockSmtpState.port
    if (typeof body.port === 'number' && (rawPort < 1 || rawPort > 65535)) {
      sendJson(res, 400, { message: 'SMTP 端口必须在 1 到 65535 之间' })
      return
    }
    const port = rawPort === 0 ? 587 : rawPort
    const username = typeof body.username === 'string' ? body.username.trim() : mockSmtpState.username
    const from = typeof body.from === 'string' ? body.from.trim() : mockSmtpState.from
    const useTls = typeof body.useTls === 'boolean' ? body.useTls : mockSmtpState.useTls
    if (port < 1 || port > 65535 || !host || !(from || username).includes('@')) {
      sendJson(res, 400, { message: '测试邮件所需的 SMTP 参数不完整或格式不正确' })
      return
    }
    const hasNewPass = typeof body.password === 'string' && body.password !== ''
    if (
      !body.clearPassword &&
      !hasNewPass &&
      mockSmtpState.password &&
      (host.toLowerCase() !== mockSmtpState.host.toLowerCase() ||
        username !== mockSmtpState.username ||
        port !== mockSmtpState.port ||
        (mockSmtpState.useTls && !useTls))
    ) {
      sendJson(res, 400, { message: '修改服务器地址、端口、认证用户名或关闭 TLS 测试时，请重新输入 SMTP 密码' })
      return
    }
    sendJson(res, 204, undefined)
    return
  }

  const migrationStore: LocalTranslationStore = {
    projects,
    followed,
    parts,
    partStats,
    partLanguagePercents,
    entries,
    savedTargets,
    savedApproved,
    suggestionList,
    members,
    mockUsers,
    allocateSuggestionId: () => nextSuggestionId++,
    currentUsername: () => sessionUser.username,
  }

  if (req.method === 'POST' && path === '/api/admin/migrations/weblate/probe') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    const baseUrl = typeof body.baseUrl === 'string' ? body.baseUrl.trim() : ''
    const apiToken = typeof body.apiToken === 'string' ? body.apiToken.trim() : ''
    if (!validWeblateUrl(baseUrl)) {
      sendJson(res, 400, { message: '请输入以 http:// 或 https:// 开头的合法 Weblate 地址' })
      return
    }
    if (!apiToken) {
      sendJson(res, 400, { message: '请输入 Weblate 管理员 API 令牌' })
      return
    }
    sendJson(res, 200, probeWeblateSource(baseUrl, migrationStore))
    return
  }

  if (req.method === 'GET' && path === '/api/admin/migrations/weblate/latest') {
    if (!requireAdmin(req, res)) return
    sendJson(res, 200, getLatestMigrationTask())
    return
  }

  if (req.method === 'POST' && path === '/api/admin/migrations/weblate') {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    const baseUrl = typeof body.baseUrl === 'string' ? body.baseUrl.trim() : ''
    const apiToken = typeof body.apiToken === 'string' ? body.apiToken.trim() : ''
    const components = Array.isArray(body.components)
      ? body.components.filter((c): c is string => typeof c === 'string')
      : []
    if (!validWeblateUrl(baseUrl) || !apiToken) {
      sendJson(res, 400, { message: '请提供合法的 Weblate 地址与 API 令牌' })
      return
    }
    if (components.length === 0) {
      sendJson(res, 400, { message: '请至少选择一个要迁移的部件' })
      return
    }
    const input: WeblateMigrationInput = {
      baseUrl,
      apiToken,
      components,
      includeApproved: Boolean(body.includeApproved),
      includeSuggestions: Boolean(body.includeSuggestions),
      includeUsers: Boolean(body.includeUsers),
      preferWeblateTranslations: Boolean(body.preferWeblateTranslations),
      conflictPolicy: body.conflictPolicy === 'overwrite' ? 'overwrite' : 'skip',
    }
    const task = startWeblateMigrationTask(input, migrationStore)
    if (!task) {
      sendJson(res, 400, { message: '选中的部件在 Weblate 实例中不存在' })
      return
    }
    sendJson(res, 200, task)
    return
  }

  const migrationRetryMatch = /^\/api\/admin\/migrations\/weblate\/([^/]+)\/retry$/.exec(path)
  if (req.method === 'POST' && migrationRetryMatch) {
    if (!requireAdmin(req, res)) return
    const body = await readBody(req)
    const apiToken = typeof body.apiToken === 'string' ? body.apiToken.trim() : ''
    if (!apiToken) {
      sendJson(res, 400, { message: '重试迁移需要重新提供 API 令牌' })
      return
    }
    const result = retryWeblateMigrationTask(decodeURIComponent(migrationRetryMatch[1]), migrationStore)
    if (!result.task) {
      sendJson(res, 404, { message: '迁移任务不存在' })
      return
    }
    if (result.alreadyRunning) {
      sendJson(res, 409, { message: '迁移任务仍在运行中' })
      return
    }
    sendJson(res, 200, result.task)
    return
  }

  const migrationDetailMatch = /^\/api\/admin\/migrations\/weblate\/([^/]+)$/.exec(path)
  if (req.method === 'GET' && migrationDetailMatch) {
    if (!requireAdmin(req, res)) return
    const task = getMigrationTaskById(decodeURIComponent(migrationDetailMatch[1]))
    if (!task) {
      sendJson(res, 404, { message: '迁移任务不存在' })
      return
    }
    sendJson(res, 200, task)
    return
  }

  const partVcsStatusMatch = /^\/api\/parts\/(\d+)\/vcs\/status$/.exec(path)
  if (req.method === 'GET' && partVcsStatusMatch) {
    if (!requireAuth(req, res)) return
    const part = parts.find((p) => p.id === Number(partVcsStatusMatch[1]))
    if (!part) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    sendJson(res, 200, getMockPartVcsStatus(part))
    return
  }

  const partVcsPullMatch = /^\/api\/parts\/(\d+)\/vcs\/pull$/.exec(path)
  if (req.method === 'POST' && partVcsPullMatch) {
    if (!requireAuth(req, res)) return
    const part = parts.find((p) => p.id === Number(partVcsPullMatch[1]))
    if (!part) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(part)) {
      sendJson(res, 403, { message: '没有版本控制权限' })
      return
    }
    const st = getMockPartVcsStatus(part)
    st.lastSyncedCommit = `pull${Date.now().toString(16).slice(-8)}`
    st.lastSyncedAt = new Date().toISOString()
    st.lastSyncStatus = 'synced'
    st.lastSyncError = ''
    const result: PartVcsSyncResult = {
      commit: st.lastSyncedCommit,
      languages: Object.keys(partLanguagePercents[part.id] ?? {}).length,
      entries: (entries[part.id] ?? []).length,
      importedStrings: 4,
      pushedFiles: 0,
      pullRequestUrl: st.pullRequestUrl,
      pullRequestNumber: st.pullRequestNumber,
      status: st,
    }
    sendJson(res, 200, result)
    return
  }

  const partVcsPushMatch = /^\/api\/parts\/(\d+)\/vcs\/push$/.exec(path)
  if (req.method === 'POST' && partVcsPushMatch) {
    if (!requireAuth(req, res)) return
    const part = parts.find((p) => p.id === Number(partVcsPushMatch[1]))
    if (!part) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(part)) {
      sendJson(res, 403, { message: '没有版本控制权限' })
      return
    }
    const st = getMockPartVcsStatus(part)
    st.lastSyncedCommit = `push${Date.now().toString(16).slice(-8)}`
    st.lastSyncedAt = new Date().toISOString()
    st.lastSyncStatus = 'synced'
    st.lastSyncError = ''
    st.pendingTranslations = 0
    const result: PartVcsSyncResult = {
      commit: st.lastSyncedCommit,
      languages: 1,
      entries: (entries[part.id] ?? []).length,
      importedStrings: 0,
      pushedFiles: 1,
      pullRequestUrl: st.pullRequestUrl,
      pullRequestNumber: st.pullRequestNumber,
      status: st,
    }
    sendJson(res, 200, result)
    return
  }

  const partVcsTokenMatch = /^\/api\/parts\/(\d+)\/vcs\/token$/.exec(path)
  if (req.method === 'PUT' && partVcsTokenMatch) {
    if (!requireAuth(req, res)) return
    const part = parts.find((p) => p.id === Number(partVcsTokenMatch[1]))
    if (!part) {
      sendJson(res, 404, { message: '部件不存在' })
      return
    }
    if (!hasPartManageAccess(part)) {
      sendJson(res, 403, { message: '没有版本控制权限' })
      return
    }
    const body = await readBody(req)
    const st = getMockPartVcsStatus(part)
    if (body.clear) {
      st.tokenSource = 'site'
      st.hasToken = true
    } else if (typeof body.token === 'string' && body.token.trim()) {
      st.tokenSource = 'part'
      st.hasToken = true
    }
    sendJson(res, 200, st)
    return
  }

  req.resume()
  sendJson(res, 404, { message: `模拟接口未实现 ${req.method} ${path}` })
}

export function mockApi(): Plugin {
  return {
    name: 'transcraft-mock-api',
    configureServer(server) {
      server.middlewares.use(handle)
    },
  }
}
