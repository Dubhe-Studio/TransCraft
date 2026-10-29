import { post } from './client.js'

export type WeblateSslMode = 'disable' | 'prefer' | 'require' | 'verify-ca' | 'verify-full'

export interface WeblateConnectionInput {
  dataDirectory: string
  host: string
  port: number
  database: string
  username: string
  password: string
  schema: string
  sslMode: WeblateSslMode
}

export interface WeblateCheck {
  level: 'info' | 'warning' | 'error'
  message: string
}

export interface WeblateProjectPreview {
  externalId: string
  name: string
  slug: string
  parts: number
  languages: number
  strings: number
  conflict: boolean
}

export interface WeblatePreview {
  weblateVersion: string
  projectCount: number
  partCount: number
  userCount: number
  projects: WeblateProjectPreview[]
  checks: WeblateCheck[]
}

export type WeblateMigrationContent = 'translations' | 'suggestions' | 'comments' | 'reviews' | 'glossary' | 'memory' | 'members'

export interface WeblateMigrationInput {
  projectIds: string[]
  contents: WeblateMigrationContent[]
  conflictStrategy: 'skip' | 'merge'
}

export interface WeblateMigrationJob {
  id: string
  status: 'queued' | 'running' | 'completed' | 'failed'
  stage: string
  progress: number
  processed: number
  total: number
  imported: number
  skipped: number
  failed: number
  error: string
  createdAt: string
}

export function checkWeblateConnection(input: WeblateConnectionInput): Promise<WeblatePreview> {
  return post<WeblatePreview>('/admin/migrations/weblate/check', input)
}

export function startWeblateMigration(input: WeblateMigrationInput): Promise<WeblateMigrationJob> {
  return post<WeblateMigrationJob>('/admin/migrations/weblate/jobs', input)
}
