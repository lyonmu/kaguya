import { useMemo } from 'react'
import { App } from 'antd'
import { ChatCircleIcon, FolderIcon } from '@phosphor-icons/react'
import { GlassSearch, type GlassSearchLayer, type GlassSearchItem } from '../../components/liquid-glass/glass-search'
import { fetchConversations, searchProjectConversations } from '../../features/chat/api'
import type { ConversationTarget } from '../../features/chat/types'
import { fetchProjects } from '../../features/project/api'
import type { Project } from '../../features/project/types'

type Result = GlassSearchItem & { project?: Project; projectId?: string }

export function WorkspaceSearch({ onProject, onChat }: {
  onProject: (project: Project) => void
  onChat: (target: ConversationTarget) => void
}) {
  const { message } = App.useApp()
  const layers = useMemo<GlassSearchLayer[]>(() => {
    function search(load: (query: string, signal: AbortSignal) => Promise<Result[]>) {
      return async (query: string, signal: AbortSignal) => {
        if (!query.trim()) return []
        try {
          return await load(query.trim(), signal)
        } catch (error) {
          if (!signal.aborted) void message.error(error instanceof Error ? error.message : '搜索失败')
          return []
        }
      }
    }
    return [
      { value: 'project', label: '项目', icon: <FolderIcon />, search: search(async (query, signal) =>
        (await fetchProjects(query, 1, signal)).items.map(project => ({ value: project.id, label: project.name, project }))) },
      { value: 'chat', label: '普通对话', icon: <ChatCircleIcon />, search: search(async (query, signal) =>
        (await fetchConversations(query, false, 1, signal)).items.map(item => ({ value: item.id, label: item.title, description: item.model_name }))) },
      { value: 'nested', label: '项目对话', icon: <ChatCircleIcon />, search: search(async (query, signal) =>
        (await searchProjectConversations(query, signal)).items.map(item => ({ value: item.id, label: item.title, projectId: item.project_id ?? undefined, description: '项目对话 · ' + item.model_name }))) },
    ]
  }, [message])
  return <GlassSearch label="搜索项目和对话" placeholder="搜索项目和对话" className="w-full!" tempo="quick" tint={0.86}
    empty="没有找到匹配项" layers={layers}
    onAction={(item: Result) => {
      if (item.project) onProject(item.project)
      else onChat({ id: item.value, title: item.label, projectId: item.projectId })
    }} />
}
