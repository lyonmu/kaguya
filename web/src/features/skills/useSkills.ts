import { useEffect, useState } from 'react'
import { conversationSkills, fetchEffectiveSkills, fetchSkills } from './api'
import type { SkillCandidate, SkillList } from './types'

export function useSkills(projectId?: string) {
  const [revision, setRevision] = useState(0)
  const [state, setState] = useState<{ projectId?: string; revision: number; data?: SkillList; error?: string }>()
  useEffect(() => {
    const controller = new AbortController()
    void fetchSkills(projectId, controller.signal).then(data => {
      if (!controller.signal.aborted) setState({ projectId, revision, data })
    }).catch(err => {
      if (!controller.signal.aborted) {
        const error = err instanceof Error ? err.message : 'Skill 列表加载失败'
        setState(previous => ({ projectId, revision, data: previous?.projectId === projectId ? previous?.data : undefined, error }))
      }
    })
    return () => controller.abort()
  }, [projectId, revision])
  const current = state?.projectId === projectId ? state : undefined
  const loading = current?.revision !== revision
  return { data: current?.data, error: loading ? undefined : current?.error, loading, refresh: () => setRevision(value => value + 1) }
}

export function useSkillCandidates(open: boolean, projectId?: string, conversationId?: string) {
  const [revision, setRevision] = useState(0)
  const [state, setState] = useState<{ key: string; result?: SkillList<SkillCandidate>; error?: string }>()
  const key = JSON.stringify([conversationId, projectId, revision])
  useEffect(() => {
    if (!open) return
    const controller = new AbortController()
    void (conversationId ? conversationSkills(conversationId, controller.signal) : fetchEffectiveSkills({ projectId }, controller.signal)).then(result => {
      if (!controller.signal.aborted) setState({ key, result })
    }).catch(err => {
      if (!controller.signal.aborted) setState({ key, error: err instanceof Error ? err.message : '可用 Skill 加载失败' })
    })
    return () => controller.abort()
  }, [open, projectId, conversationId, key])
  const current = state?.key === key ? state : undefined
  return { result: current?.result, error: current?.error, refresh: () => setRevision(value => value + 1) }
}
