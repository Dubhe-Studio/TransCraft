import type {
  AdminUser,
  MigrationItemResult,
  Part,
  ProgressStats,
  ProjectDetail,
  ProjectMember,
  ProjectSummary,
  TranslationSuggestion,
  WeblateComponentPreview,
  WeblateMigrationInput,
  WeblateMigrationTask,
  WeblateProbeResult,
  WeblateProjectPreview,
} from '../src/api/types.ts'

interface WeblateEntrySeed {
  key: string
  source: string
  zhCn: string
  approved?: boolean
  suggestion?: string
}

interface WeblateComponentSeed extends WeblateComponentPreview {
  namespace: string
  entries: WeblateEntrySeed[]
  extraLanguages: Record<string, number>
}

interface WeblateProjectSeed {
  slug: string
  name: string
  namespace: string
  description: string
  webUrl: string
  referenceLanguage: string
  components: WeblateComponentSeed[]
}

export interface LocalTranslationStore {
  projects: ProjectDetail[]
  followed: ProjectSummary[]
  parts: Part[]
  partStats: Record<number, ProgressStats>
  partLanguagePercents: Record<number, Record<string, number>>
  entries: Record<number, { key: string; source: string; zhCn: string }[]>
  savedTargets: Record<string, string>
  savedApproved: Record<string, boolean>
  suggestionList: Record<string, TranslationSuggestion[]>
  members: Record<number, ProjectMember[]>
  mockUsers: AdminUser[]
  allocateSuggestionId: () => number
  currentUsername: () => string
}

const weblateCatalog: WeblateProjectSeed[] = [
  {
    slug: 'create',
    name: 'Create',
    namespace: 'create',
    description: '机械动力：传动与自动化的美学',
    webUrl: 'https://weblate.example.com/projects/create/',
    referenceLanguage: 'en_us',
    components: [
      {
        slug: 'dev-1.21.1',
        name: 'Create 本体',
        namespace: 'create',
        repoUrl: 'https://github.com/Creators-of-Create/Create',
        branch: 'mc1.21.1/dev',
        fileMask: 'src/main/resources/assets/create/lang/*.json',
        templatePath: 'src/generated/resources/assets/create/lang/en_us.json',
        languageCount: 6,
        stringCount: 16,
        extraLanguages: { ja_jp: 68, de_de: 50, ru_ru: 35, fr_fr: 20 },
        entries: [
          { key: 'block.create.belt', source: 'Belt', zhCn: '动力传送带', approved: true },
          { key: 'block.create.gearbox', source: 'Gearbox', zhCn: '齿轮箱', approved: false, suggestion: '十字齿轮箱' },
          { key: 'block.create.depot', source: 'Depot', zhCn: '置物台', approved: true },
        ],
      },
    ],
  },
  {
    slug: 'mekanism',
    name: 'Mekanism',
    namespace: 'mekanism',
    description: '通用机械：科技、能源与多方块机器系统',
    webUrl: 'https://weblate.example.com/projects/mekanism/',
    referenceLanguage: 'en_us',
    components: [
      {
        slug: 'mekanism-core',
        name: 'Mekanism 本体',
        namespace: 'mekanism',
        repoUrl: 'https://github.com/mekanism/Mekanism',
        branch: '1.21.x',
        fileMask: 'src/main/resources/assets/mekanism/lang/*.json',
        templatePath: 'src/datagen/generated/mekanism/assets/mekanism/lang/en_us.json',
        languageCount: 8,
        stringCount: 6,
        extraLanguages: { ja_jp: 72, ko_kr: 54, ru_ru: 48, de_de: 66 },
        entries: [
          { key: 'item.mekanism.ingot_osmium', source: 'Osmium Ingot', zhCn: '锇锭', approved: true },
          { key: 'item.mekanism.alloy_infused', source: 'Infused Alloy', zhCn: '灌注合金', approved: true },
          { key: 'item.mekanism.atomic_disassembler', source: 'Atomic Disassembler', zhCn: '原子分解机', approved: false, suggestion: '原子拆解机' },
          { key: 'block.mekanism.enrichment_chamber', source: 'Enrichment Chamber', zhCn: '富集仓', approved: true },
          { key: 'block.mekanism.metallurgic_infuser', source: 'Metallurgic Infuser', zhCn: '冶金灌注机', approved: false },
          { key: 'block.mekanism.digital_miner', source: 'Digital Miner', zhCn: '', suggestion: '数字型采矿机' },
        ],
      },
      {
        slug: 'mekanism-generators',
        name: 'Mekanism 发电机',
        namespace: 'mekanismgenerators',
        repoUrl: 'https://github.com/mekanism/Mekanism',
        branch: '1.21.x',
        fileMask: 'src/generators/resources/assets/mekanismgenerators/lang/*.json',
        templatePath: 'src/datagen/generated/mekanismgenerators/assets/mekanismgenerators/lang/en_us.json',
        languageCount: 6,
        stringCount: 4,
        extraLanguages: { ja_jp: 60, de_de: 50 },
        entries: [
          { key: 'block.mekanismgenerators.heat_generator', source: 'Heat Generator', zhCn: '热力发电机', approved: true },
          { key: 'block.mekanismgenerators.wind_generator', source: 'Wind Generator', zhCn: '风力发电机', approved: true },
          { key: 'block.mekanismgenerators.fission_reactor_casing', source: 'Fission Reactor Casing', zhCn: '裂变反应堆外壳', approved: false },
          { key: 'block.mekanismgenerators.turbine_rotor', source: 'Turbine Rotor', zhCn: '', suggestion: '涡轮转子' },
        ],
      },
    ],
  },
  {
    slug: 'twilight-forest',
    name: 'The Twilight Forest',
    namespace: 'twilightforest',
    description: '暮色森林：奇幻维度探索与首领挑战',
    webUrl: 'https://weblate.example.com/projects/twilight-forest/',
    referenceLanguage: 'en_us',
    components: [
      {
        slug: 'main',
        name: 'Twilight Forest 本体',
        namespace: 'twilightforest',
        repoUrl: 'https://github.com/TeamTwilight/twilightforest',
        branch: '1.21.x',
        fileMask: 'src/main/resources/assets/twilightforest/lang/*.json',
        templatePath: 'src/generated/resources/assets/twilightforest/lang/en_us.json',
        languageCount: 10,
        stringCount: 5,
        extraLanguages: { ja_jp: 85, ko_kr: 70, de_de: 78 },
        entries: [
          { key: 'entity.twilightforest.naga', source: 'Naga', zhCn: '娜迦', approved: true },
          { key: 'entity.twilightforest.lich', source: 'Twilight Lich', zhCn: '暮色巫妖', approved: true },
          { key: 'item.twilightforest.twilight_scepter', source: 'Scepter of Twilight', zhCn: '暮色权杖', approved: true },
          { key: 'block.twilightforest.nagastone', source: 'Nagastone', zhCn: '娜迦石', approved: false },
          { key: 'item.twilightforest.uncrafting_table', source: 'Uncrafting Table', zhCn: '', suggestion: '拆解台' },
        ],
      },
    ],
  },
]

const migrationUsers: AdminUser[] = [
  {
    id: 101,
    username: 'weblate_mia',
    displayName: 'Mia (Weblate)',
    avatarUrl: '',
    role: 'user',
    primaryLanguage: 'zh_cn',
    secondaryLanguages: ['en_us'],
    email: 'mia@weblate.example.com',
    emailBound: true,
    hasPassword: false,
    github: null,
    disabled: false,
    archived: false,
    archivedAt: '',
    createdAt: '2026-06-15T10:00:00+08:00',
  },
  {
    id: 102,
    username: 'weblate_leo',
    displayName: 'Leo (Weblate)',
    avatarUrl: '',
    role: 'user',
    primaryLanguage: 'ja_jp',
    secondaryLanguages: ['en_us', 'zh_cn'],
    email: 'leo@weblate.example.com',
    emailBound: true,
    hasPassword: false,
    github: null,
    disabled: false,
    archived: false,
    archivedAt: '',
    createdAt: '2026-07-20T14:20:00+08:00',
  },
]

const migrationTasks = new Map<string, WeblateMigrationTask>()
const migrationConfigs = new Map<string, WeblateMigrationInput>()
let latestTaskId = ''
let nextMigrationSeq = 1
const activeTimers = new Map<string, ReturnType<typeof setInterval>>()

export function validWeblateUrl(rawUrl: string): boolean {
  try {
    const parsed = new URL(rawUrl.trim())
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
  } catch {
    return false
  }
}

export function probeWeblateSource(baseUrl: string, store: LocalTranslationStore): WeblateProbeResult {
  const normalizedBase = baseUrl.trim().replace(/\/+$/, '')
  const projects: WeblateProjectPreview[] = weblateCatalog.map((proj) => ({
    slug: proj.slug,
    name: proj.name,
    webUrl: `${normalizedBase}/projects/${proj.slug}/`,
    referenceLanguage: proj.referenceLanguage,
    existsLocally: store.projects.some((localProj) => localProj.slug === proj.slug),
    components: proj.components.map((comp) => ({
      slug: comp.slug,
      name: comp.name,
      repoUrl: comp.repoUrl,
      branch: comp.branch,
      fileMask: comp.fileMask,
      templatePath: comp.templatePath,
      languageCount: comp.languageCount,
      stringCount: comp.stringCount,
    })),
  }))
  return {
    version: 'Weblate 5.9.2',
    siteTitle: 'Modpack Community Weblate',
    userCount: migrationUsers.length + 12,
    projects,
  }
}

function applyMigratedComponent(
  projSeed: WeblateProjectSeed,
  compSeed: WeblateComponentSeed,
  input: WeblateMigrationInput,
  store: LocalTranslationStore,
  createdProjectsInTask: Set<string>,
): { status: 'done' | 'skipped'; importedStrings: number; importedSuggestions: number; createdProject: boolean; message: string } {
  let localProject = store.projects.find((p) => p.slug === projSeed.slug)
  let createdProject = false

  if (!localProject) {
    const newProjectId = Math.max(0, ...store.projects.map((p) => p.id)) + 1
    localProject = {
      id: newProjectId,
      slug: projSeed.slug,
      name: projSeed.name,
      namespace: projSeed.namespace,
      description: projSeed.description,
      createdBy: store.currentUsername(),
      lastContributionAt: new Date().toISOString(),
      fileMask: compSeed.fileMask,
      templatePath: compSeed.templatePath,
      referenceLanguage: projSeed.referenceLanguage,
      role: 'owner',
      canManage: true,
    }
    store.projects.push(localProject)
    store.members[newProjectId] = [
      { username: store.currentUsername(), displayName: store.currentUsername(), avatarUrl: '', role: 'owner' },
    ]
    store.followed.push({
      id: localProject.id,
      slug: localProject.slug,
      name: localProject.name,
      namespace: localProject.namespace,
      description: localProject.description,
      createdBy: localProject.createdBy,
      lastContributionAt: localProject.lastContributionAt,
    })
    createdProjectsInTask.add(projSeed.slug)
    createdProject = true
  } else if (input.conflictPolicy === 'skip' && !createdProjectsInTask.has(projSeed.slug)) {
    const existingPart = store.parts.find(
      (pt) => pt.projectId === localProject?.id && pt.slug === compSeed.slug,
    )
    if (existingPart) {
      return {
        status: 'skipped',
        importedStrings: 0,
        importedSuggestions: 0,
        createdProject: false,
        message: '本地已存在同标识项目与部件，按冲突策略跳过',
      }
    }
  }

  let localPart = store.parts.find(
    (pt) => pt.projectId === localProject?.id && pt.slug === compSeed.slug,
  )

  if (localPart && input.conflictPolicy === 'skip') {
    return {
      status: 'skipped',
      importedStrings: 0,
      importedSuggestions: 0,
      createdProject,
      message: '本地已存在同标识部件，按冲突策略跳过',
    }
  }

  if (!localPart) {
    const newPartId = Math.max(0, ...store.parts.map((pt) => pt.id)) + 1
    localPart = {
      id: newPartId,
      projectId: localProject.id,
      slug: compSeed.slug,
      name: compSeed.name,
      namespace: compSeed.namespace,
      repoUrl: compSeed.repoUrl,
      branch: compSeed.branch,
      pushMode: '',
      prForkMode: '',
      forkOwner: '',
      forkBranch: '',
      fileMask: compSeed.fileMask,
      templatePath: compSeed.templatePath,
    }
    store.parts.push(localPart)
    store.entries[newPartId] = compSeed.entries.map((item) => ({
      key: item.key,
      source: item.source,
      zhCn: item.zhCn,
    }))
    store.partLanguagePercents[newPartId] = { ...compSeed.extraLanguages }
  } else if (input.conflictPolicy === 'overwrite') {
    localPart.name = compSeed.name
    localPart.repoUrl = compSeed.repoUrl
    localPart.branch = compSeed.branch
    localPart.fileMask = compSeed.fileMask
    localPart.templatePath = compSeed.templatePath
  }

  let importedStrings = 0
  let importedSuggestions = 0
  const localEntryList = store.entries[localPart.id] ?? []

  for (const seedEntry of compSeed.entries) {
    if (!localEntryList.some((e) => e.key === seedEntry.key)) {
      localEntryList.push({ key: seedEntry.key, source: seedEntry.source, zhCn: seedEntry.zhCn })
    }
    const targetKey = `${localPart.id}|zh_cn|${seedEntry.key}`
    const existingLocalTarget =
      store.savedTargets[targetKey] ??
      localEntryList.find((e) => e.key === seedEntry.key)?.zhCn ??
      ''
    const canWriteTarget =
      Boolean(seedEntry.zhCn) && (!existingLocalTarget || input.preferWeblateTranslations)

    if (canWriteTarget) {
      if (store.savedTargets[targetKey] !== seedEntry.zhCn) {
        store.savedTargets[targetKey] = seedEntry.zhCn
        importedStrings += 1
        // 译文变动后先清除旧批准状态，再按本次迁移选项决定是否写入批准
        delete store.savedApproved[targetKey]
      }
    }
    if (input.includeApproved && seedEntry.approved && (store.savedTargets[targetKey] || existingLocalTarget)) {
      store.savedApproved[targetKey] = true
    } else if (!input.includeApproved && canWriteTarget) {
      delete store.savedApproved[targetKey]
    }
    if (input.includeSuggestions && seedEntry.suggestion) {
      const list = store.suggestionList[targetKey] ?? []
      if (!list.some((s) => s.text === seedEntry.suggestion)) {
        list.push({
          id: store.allocateSuggestionId(),
          username: 'weblate_mia',
          displayName: 'Mia (Weblate)',
          text: seedEntry.suggestion,
          createdAt: new Date().toISOString(),
        })
        store.suggestionList[targetKey] = list
        importedSuggestions += 1
      }
    }
  }
  store.entries[localPart.id] = localEntryList
  store.partLanguagePercents[localPart.id] = {
    ...(store.partLanguagePercents[localPart.id] ?? {}),
    ...compSeed.extraLanguages,
  }

  localProject.lastContributionAt = new Date().toISOString()
  const followedProj = store.followed.find((p) => p.id === localProject?.id)
  if (followedProj) {
    followedProj.lastContributionAt = localProject.lastContributionAt
  }
  if (createdProject && input.includeUsers) {
    const projectMembers = store.members[localProject.id] ?? []
    if (!projectMembers.some((m) => m.username === 'weblate_mia')) {
      projectMembers.push({
        username: 'weblate_mia',
        displayName: 'Mia (Weblate)',
        avatarUrl: '',
        role: 'translator',
      })
      store.members[localProject.id] = projectMembers
    }
  }

  const totalSuggestions = localEntryList.reduce(
    (sum, e) => sum + (store.suggestionList[`${localPart?.id}|zh_cn|${e.key}`] ?? []).length,
    0,
  )
  const translatedCount = localEntryList.filter(
    (e) => (store.savedTargets[`${localPart?.id}|zh_cn|${e.key}`] ?? e.zhCn) !== '',
  ).length
  const totalCount = localEntryList.length || 1
  const untranslatedCount = Math.max(0, localEntryList.length - translatedCount)
  store.partStats[localPart.id] = {
    translatedPercent: Math.round((translatedCount / totalCount) * 100),
    incompleteStrings: untranslatedCount,
    incompleteWords: untranslatedCount * 3,
    incompleteChars: untranslatedCount * 16,
    untranslatedStrings: untranslatedCount,
    failingChecks: 0,
    suggestions: totalSuggestions,
    comments: 0,
  }

  return {
    status: 'done',
    importedStrings,
    importedSuggestions,
    createdProject,
    message: input.conflictPolicy === 'overwrite' ? '已迁移并覆盖最新配置与译文' : '已导入项目部件与译文',
  }
}

function scheduleTaskExecution(
  task: WeblateMigrationTask,
  input: WeblateMigrationInput,
  store: LocalTranslationStore,
): void {
  const createdProjectsInTask = new Set<string>()
  const existingTimer = activeTimers.get(task.id)
  if (existingTimer) {
    clearInterval(existingTimer)
  }

  const timer = setInterval(() => {
    const nextItem = task.items.find((item) => item.status === 'pending' || item.status === 'running')
    if (!nextItem) {
      let importedUsers = 0
      if (input.includeUsers) {
        for (const userSeed of migrationUsers) {
          if (!store.mockUsers.some((u) => u.username === userSeed.username)) {
            const nextId = Math.max(0, ...store.mockUsers.map((u) => u.id)) + 1
            store.mockUsers.push({ ...userSeed, id: nextId })
            importedUsers += 1
          }
        }
      }
      task.importedUsers += importedUsers
      const hasFailed = task.items.some((item) => item.status === 'failed')
      task.status = hasFailed ? 'completed_with_errors' : 'completed'
      task.finishedAt = new Date().toISOString()
      clearInterval(timer)
      activeTimers.delete(task.id)
      return
    }

    if (nextItem.status === 'pending') {
      nextItem.status = 'running'
      return
    }

    const projSeed = weblateCatalog.find((p) => p.slug === nextItem.projectSlug)
    const compSeed = projSeed?.components.find((c) => c.slug === nextItem.componentSlug)
    if (!projSeed || !compSeed) {
      nextItem.status = 'failed'
      nextItem.message = '源实例中未找到对应部件'
      task.completedItems += 1
      return
    }

    const outcome = applyMigratedComponent(projSeed, compSeed, input, store, createdProjectsInTask)
    nextItem.status = outcome.status
    nextItem.importedStrings = outcome.importedStrings
    nextItem.importedSuggestions = outcome.importedSuggestions
    nextItem.message = outcome.message
    task.completedItems += 1
    if (outcome.createdProject) {
      task.importedProjects += 1
    }
    if (outcome.status === 'done') {
      task.importedParts += 1
      task.importedStrings += outcome.importedStrings
      task.importedSuggestions += outcome.importedSuggestions
    }
  }, 350)

  activeTimers.set(task.id, timer)
}

export function startWeblateMigrationTask(
  input: WeblateMigrationInput,
  store: LocalTranslationStore,
): WeblateMigrationTask | null {
  const items: MigrationItemResult[] = []
  const uniqueTargets = new Set(input.components)
  for (const target of uniqueTargets) {
    const [projectSlug, componentSlug] = target.split('/')
    const projSeed = weblateCatalog.find((p) => p.slug === projectSlug)
    const compSeed = projSeed?.components.find((c) => c.slug === componentSlug)
    if (!projSeed || !compSeed) continue
    items.push({
      target,
      projectSlug,
      componentSlug,
      name: `${projSeed.name} / ${compSeed.name}`,
      status: 'pending',
      importedStrings: 0,
      importedSuggestions: 0,
      message: '',
    })
  }
  if (items.length === 0) {
    return null
  }

  const id = `mig-${nextMigrationSeq++}`
  const task: WeblateMigrationTask = {
    id,
    sourceUrl: input.baseUrl.trim().replace(/\/+$/, ''),
    status: 'running',
    totalItems: items.length,
    completedItems: 0,
    importedProjects: 0,
    importedParts: 0,
    importedStrings: 0,
    importedSuggestions: 0,
    importedUsers: 0,
    startedAt: new Date().toISOString(),
    finishedAt: '',
    items,
  }
  migrationTasks.set(id, task)
  migrationConfigs.set(id, { ...input, apiToken: '' })
  latestTaskId = id
  scheduleTaskExecution(task, input, store)
  return task
}

export function getLatestMigrationTask(): WeblateMigrationTask | null {
  if (!latestTaskId) return null
  return migrationTasks.get(latestTaskId) ?? null
}

export function getMigrationTaskById(id: string): WeblateMigrationTask | undefined {
  return migrationTasks.get(id)
}

export function retryWeblateMigrationTask(
  id: string,
  store: LocalTranslationStore,
): { task?: WeblateMigrationTask; alreadyRunning?: boolean } {
  const task = migrationTasks.get(id)
  if (!task) return {}
  if (task.status === 'running') {
    return { task, alreadyRunning: true }
  }
  let resetCount = 0
  for (const item of task.items) {
    if (item.status === 'failed') {
      item.status = 'pending'
      item.message = ''
      resetCount += 1
    }
  }
  if (resetCount > 0) {
    task.completedItems = Math.max(0, task.completedItems - resetCount)
    task.status = 'running'
    task.finishedAt = ''
    const savedConfig = migrationConfigs.get(id)
    scheduleTaskExecution(
      task,
      savedConfig ?? {
        baseUrl: task.sourceUrl,
        apiToken: '',
        components: task.items.map((i) => i.target),
        includeApproved: true,
        includeSuggestions: true,
        includeUsers: false,
        preferWeblateTranslations: true,
        conflictPolicy: 'skip',
      },
      store,
    )
  }
  return { task }
}
