import { get, post } from './client'
import type {
  WeblateMigrationInput,
  WeblateMigrationTask,
  WeblateProbeResult,
} from './types'

export function probeWeblate(baseUrl: string, apiToken: string): Promise<WeblateProbeResult> {
  return post<WeblateProbeResult>('/admin/migrations/weblate/probe', { baseUrl, apiToken })
}

export function startWeblateMigration(input: WeblateMigrationInput): Promise<WeblateMigrationTask> {
  return post<WeblateMigrationTask>('/admin/migrations/weblate', input)
}

export function latestWeblateMigration(): Promise<WeblateMigrationTask | null> {
  return get<WeblateMigrationTask | null>('/admin/migrations/weblate/latest')
}

export function weblateMigrationTask(id: string): Promise<WeblateMigrationTask> {
  return get<WeblateMigrationTask>(`/admin/migrations/weblate/${encodeURIComponent(id)}`)
}

export function retryWeblateMigration(id: string, apiToken: string): Promise<WeblateMigrationTask> {
  return post<WeblateMigrationTask>(
    `/admin/migrations/weblate/${encodeURIComponent(id)}/retry`,
    { apiToken },
  )
}
