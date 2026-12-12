import { useState } from 'react'
import { CaretDownIcon, ChatCircleIcon, CheckIcon, FolderIcon, FolderOpenIcon, FolderPlusIcon } from '@phosphor-icons/react'
import { GlassDropdownMenu, GlassDropdownMenuTrigger, GlassDropdownMenuContent, GlassDropdownMenuItem, GlassDropdownMenuSeparator } from '../../components/liquid-glass/glass-dropdown-menu'
import { useProjects } from '../../features/project/useProjects'
import type { Project } from '../../features/project/types'

interface Props {
  project?: Project
  disabled: boolean
  awaitingChoice: boolean
  onSelect: (project?: Project) => void
  onCreate: () => void
}

function ProjectOptions({ project, onSelect }: Pick<Props, 'project' | 'onSelect'>) {
  const { items, loading, loadingMore, error, refresh, hasMore, loadMore } = useProjects()
  return <>
    {items.map(item => <GlassDropdownMenuItem key={item.id} onSelect={() => onSelect(item)}>
      <FolderIcon /><span className="max-w-48 truncate">{item.name}</span>
      {item.id === project?.id && <CheckIcon className="ml-auto" />}
    </GlassDropdownMenuItem>)}
    {loading && <GlassDropdownMenuItem disabled>正在加载项目…</GlassDropdownMenuItem>}
    {error ? <GlassDropdownMenuItem onSelect={event => { event.preventDefault(); refresh() }}>加载失败，重试</GlassDropdownMenuItem>
      : hasMore && <GlassDropdownMenuItem disabled={loadingMore} onSelect={event => { event.preventDefault(); loadMore() }}>加载更多</GlassDropdownMenuItem>}
  </>
}

export function WorkspacePicker({ project, disabled, awaitingChoice, onSelect, onCreate }: Props) {
  const [open, setOpen] = useState(false)
  const name = project?.name ?? (awaitingChoice ? '选择项目' : '普通对话')
  return <GlassDropdownMenu tempo="quick" open={open} onOpenChange={setOpen}>
    <GlassDropdownMenuTrigger className="scopepick" aria-label={'切换工作区，当前为' + name} disabled={disabled}>
      {project ? <FolderOpenIcon weight="duotone" /> : <ChatCircleIcon />}
      <span className="scope-name">{name}</span><CaretDownIcon />
    </GlassDropdownMenuTrigger>
    <GlassDropdownMenuContent align="start" className="max-h-[55dvh] overflow-y-auto">
      <GlassDropdownMenuItem onSelect={() => onSelect()}><ChatCircleIcon />普通对话{!project && !awaitingChoice && <CheckIcon className="ml-auto" />}</GlassDropdownMenuItem>
      <GlassDropdownMenuSeparator />
      {open && <ProjectOptions project={project} onSelect={onSelect} />}
      <GlassDropdownMenuSeparator />
      <GlassDropdownMenuItem onSelect={onCreate}><FolderPlusIcon />新建项目</GlassDropdownMenuItem>
    </GlassDropdownMenuContent>
  </GlassDropdownMenu>
}
