export type SkillSource = 'project' | 'user' | 'shared'

export interface SkillCandidate {
  enabled?: boolean
  effective?: boolean
  id: string
  name: string
  description: string
  source: SkillSource
  relative_dir: string
}

export interface SkillDiagnostic {
  source: SkillSource
  root: string
  code: string
  message: string
}

export interface SkillItem extends SkillCandidate {
  project_id?: string
  enabled: boolean
  status: 'active' | 'disabled' | 'shadowed' | 'invalid'
  diagnostic?: SkillDiagnostic
  shadowed_by?: SkillCandidate
  fallback?: SkillCandidate
  can_delete: boolean
}

export interface SkillDetail extends SkillItem {
  revision: string
  document?: string
}

export interface SkillList<T = SkillItem> {
  revision?: number
  items: T[]
  diagnostics: SkillDiagnostic[]
}

export type SkillCreate = { source: 'project' | 'user'; project_id?: string } & (
  { operation: 'create'; name: string; description: string; body: string }
  | { operation: 'copy'; source_id: string }
)

export const skillSourceLabels: Record<SkillSource, string> = {
  project: '项目',
  user: '用户目录',
  shared: '全局共享',
}

export const skillSourceRoots = { user: '~/.kaguya/skills/', shared: '~/.agents/skills/' }
