import { MEMORY_ENABLED } from '../../app/features'
import { Suspense, lazy, useContext, useCallback, useEffect, useEffectEvent, useRef, useState } from 'react'
import { App, Alert, Button, Drawer, Dropdown, Input, Modal, Popover, Spin } from 'antd'
import { useConversations } from '../../features/chat/useConversations'
import { useConversationActions } from '../../features/chat/useConversationActions'
import { useWorkspaceChat } from '../../features/chat/chatContext'
import { isRunningStatus } from '../../features/chat/status'
import { usePolling } from '../../features/channels/usePolling'
import { SidebarSearch } from '../../features/chat/components/SidebarSearch'
import { VirtualList } from '../../features/chat/components/VirtualList'
import { ConversationRowMenu } from '../../features/chat/components/ConversationRowMenu'
import { MessageList } from '../../features/chat/components/MessageList'
import { AssistantThread } from '../../features/chat/components/AssistantThread'
import { Composer } from '../../features/chat/components/Composer'
import { ApprovalCard } from '../../features/chat/components/ApprovalCard'
import { GlassTabs } from '../../components/liquid-glass/glass-tabs'
import { GlassButton } from '../../components/liquid-glass/glass-button'
import { GlassButtonGroup, GlassButtonGroupItem, GlassButtonGroupSeparator } from '../../components/liquid-glass/glass-button-group'
import { KaguyaAvatar } from '../../components/KaguyaAvatar'
import { colorModeItems, colorModes } from '../../components/layout/colorModeItems'
import { CommandBarContext } from '../../components/layout/commandBarContext'
import { WorkspacePicker } from './WorkspacePicker'
import { WorkspaceSearch } from './WorkspaceSearch'
import { CommandBar } from '../../components/layout/CommandBar'
import {
  ArrowClockwiseIcon, ArrowsClockwiseIcon, ArrowsInLineHorizontalIcon, ArrowsOutLineHorizontalIcon,
  BrainIcon, CaretRightIcon, ChatCircleDotsIcon, CodeIcon, DotsThreeIcon, EyeIcon, FolderIcon,
  GearSixIcon, ListIcon, MagicWandIcon, NotePencilIcon, PencilSimpleIcon, PlusIcon, ProhibitIcon,
  PuzzlePieceIcon, SidebarSimpleIcon, StarIcon, TrashIcon, TreeStructureIcon,
} from '@phosphor-icons/react'
import { ProjectPanel } from '../../features/project/ProjectPanel'
import type { Project } from '../../features/project/api'
import { fetchProject } from '../../features/project/api'
import type { ConversationTarget, Reference, TitleJobStatus } from '../../features/chat/types'
import { ContextProgress } from '../../features/chat/components/ContextProgress'
import { Starters } from './Starters'
import './chat.css'
import './workspace.css'
import './navigation.css'

// 代码浏览器连同 diff 视图库只在打开时加载，避免进入主包。
const CodeBrowserDrawer = lazy(() => import('../../features/code/components/CodeBrowserDrawer').then(module => ({ default: module.CodeBrowserDrawer })))
const ProjectSkillsDrawer = lazy(() => import('../../features/skills/ProjectSkillsDrawer').then(module => ({ default: module.ProjectSkillsDrawer })))
const workspaceViews = [{ value: '全部', label: '全部' }, { value: '项目', label: '项目' }, { value: '对话', label: '对话' }] as const
const titleJobLabels: Record<TitleJobStatus, string> = { pending: '标题排队中', running: '正在生成标题', succeeded: '标题已生成', failed: '标题生成失败', canceled: '标题生成已取消' }

export function ChatPage({ channelHistory, onOpened }: { channelHistory?: string; onOpened?: () => void } = {}) {
  const { message } = App.useApp()
  const navigation = useContext(CommandBarContext)
  const newChatShortcut = navigator.platform?.startsWith('Mac') ? '⇧⌘O' : 'Ctrl+Shift+O'
  const [view, setView] = useState<'全部' | '对话' | '项目'>('全部')
  const [hideChats, setHideChats] = useState(false)
  const [editRequest, setEditRequest] = useState<{ project?: Project }>()
  const [project, setProject] = useState<Project>()
  const [target, setTarget] = useState<ConversationTarget>()
  const projectConversations = useRef<{ projectId: string; items: readonly ConversationTarget[] }>(undefined)
  const trackProjectConversations = useCallback((projectId: string, items: readonly ConversationTarget[]) => {
    projectConversations.current = { projectId, items }
  }, [])
  const sessions = useConversations(view === '项目' ? project?.id : undefined)
  const [projectVersion, setProjectVersion] = useState(0)
  const [projectListRefresh, setProjectListRefresh] = useState(0)
  const refreshProjects = () => setProjectVersion(value => value + 1)
  const chat = useWorkspaceChat(async () => { await sessions.refreshQuietly(); refreshProjects() }, title => { sessions.updateTitle(title); refreshProjects() })
  const { draft, references, modelId, setModelId } = chat
  const channel = chat.conversation?.source === 'channel'
  const { refreshChannel } = chat
  const { refreshQuietly } = sessions
  const pollChannel = useCallback(async (signal: AbortSignal) => {
    if (await refreshChannel(signal) && !signal.aborted) await refreshQuietly()
  }, [refreshChannel, refreshQuietly])
  // 工作区隐藏时 React Activity 会清理此轮询，ChatProvider 仍保留对话。
  const channelKey = channel && !chat.loading ? chat.id : ''
  const { error: channelError } = usePolling(pollChannel, channelKey, isRunningStatus(chat.turns.at(-1)?.status) ? 1000 : 3000, false)
  const pendingApprovals = chat.approvals.filter(approval => approval.status === 'pending')
  const { saving, update, remove, upgradeInstructions, generateTitle } = useConversationActions({
    chat, sessions, onProjectsChanged: refreshProjects,
    onRemoved: id => setTarget(current => current?.id === id || (current === target && visibleTarget?.id === id) ? undefined : current),
  })
  const changePermission = (mode: 'full_approval' | 'auto_approval' | 'full_access') => {
    if (chat.conversation) { void update({ permission_mode: mode }); return }
    chat.setPermissionMode(mode)
  }
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false)
  const [codeOpen, setCodeOpen] = useState(false)
  const [skillProject, setSkillProject] = useState<string>()
  const [showSidebar, setShowSidebar] = useState(false)
  const [renaming, setRenaming] = useState(false)
  const [title, setTitle] = useState('')
  const select = (id: string) => {
    if (saving) return
    setTarget(undefined)
    setShowSidebar(false)
    setCodeOpen(false)
    void chat.select(id)
  }
  const selectLocal = (item: Omit<ConversationTarget, 'id'> & { id?: string; key?: string }) => {
    if (saving) return
    if (item.projectId !== skillProject) setSkillProject(undefined)
    const id = item.id || item.key
    if (!id) return
    setHideChats(false)
    setView(item.projectId ? '项目' : '对话')
    setProject(current => current?.id === item.projectId ? current : undefined)
    sessions.resetFilters()
    setTarget({ id, title: item.title, projectId: item.projectId })
    setShowSidebar(false)
    setCodeOpen(false)
    void chat.select(id)
  }
  useEffect(() => {
    if (!target?.projectId) return
    let active = true
    void fetchProject(target.projectId).then(value => {
      if (active) setProject(value)
    }).catch(error => { if (active) void message.error(error instanceof Error ? error.message : '加载项目失败') })
    return () => { active = false }
  }, [target, message])
  const showChannel = useEffectEvent((id: string) => {
    selectLocal({ id, title: '微信对话' })
    onOpened?.()
  })
  useEffect(() => {
    if (!channelHistory || saving) return
    const frame = requestAnimationFrame(() => showChannel(channelHistory))
    return () => cancelAnimationFrame(frame)
  }, [channelHistory, saving])
  const send = async (text = draft) => {
    if ((view === '项目' && !project && !chat.projectId && !chat.turns.length) || !text.trim() || chat.streaming || chat.loading || saving || (chat.id && !chat.conversation && !chat.turns.length)) return
    await chat.send(text, modelId, chat.conversation ? chat.conversation.project_id ?? undefined : chat.projectId ?? project?.id, true)
  }
  const chooseProject = (value?: Project) => {
    if (saving) return
    if (value?.id !== skillProject) setSkillProject(undefined)
    setTarget(undefined)
    setProject(value)
    if (value && view === '对话') setView('全部')
    if (value) setShowSidebar(false)
    setCodeOpen(false)
    void chat.select('')
    sessions.search('')
    sessions.refresh()
  }
  const local = chat.localSessions.filter(item => item.streaming || !sessions.items.some(saved => saved.id === item.id))
  const streamingConversationIds = new Set(chat.localSessions.filter(item => item.streaming).map(item => item.id))
  if (chat.streaming) streamingConversationIds.add(chat.id)
  const targetSession = target && chat.localSessions.find(item => item.id === target.id || item.key === target.id)
  const visibleTarget = targetSession ? { ...target, id: targetSession.id || targetSession.key, title: targetSession.title } : target
  const extraConversationItem = visibleTarget && !visibleTarget.projectId && !sessions.items.some(item => item.id === visibleTarget.id)
    ? { id: visibleTarget.id, title: visibleTarget.title, model_name: '', last_message_at: '' } : undefined
  const conversationItems = extraConversationItem ? [extraConversationItem, ...sessions.items] : sessions.items
  const removeFromList = (id: string, items: readonly ConversationTarget[]) => {
    const index = items.findIndex(item => item.id === id)
    const next = index < 0 ? items[0] : items[index + 1] ?? items[index - 1]
    remove(id, next?.id ?? '')
  }
  const removeFromWorkspace = (id: string, projectId?: string | null) => {
    const projectList = projectConversations.current
    const items = projectId
      ? (projectList?.projectId === projectId && projectList.items.length ? projectList.items : sessions.items.filter(item => item.project_id === projectId))
      : conversationItems
    removeFromList(id, items)
  }
  const showConversations = view !== '项目' || !!project || !!chat.projectId || !!chat.turns.length
  const activeProjectId = (chat.conversation ? chat.conversation.project_id : chat.projectId ?? project?.id) ?? undefined
  const setDraft = (value: string) => chat.setDraft(value, activeProjectId)
  const setReferences = (value: Reference[]) => chat.setReferences(value, activeProjectId)
  const busy = saving || chat.loading || chat.streaming
  const opening = !chat.id && !chat.streaming && !chat.turns.length
  const composer = useRef<HTMLDivElement>(null)
  const newOrdinary = () => {
    if (saving) return
    if (view === '项目') setView('对话')
    setHideChats(false)
    setShowSidebar(false)
    chooseProject()
  }
  const editProject = (value?: Project) => {
    if (view === '对话') setView('全部')
    setSidebarCollapsed(false)
    if (window.matchMedia('(max-width: 800px)').matches) setShowSidebar(true)
    setEditRequest({ project: value })
  }
  const refresh = () => {
    if (view !== '对话') setProjectListRefresh(count => count + 1)
    if (view !== '项目') sessions.refresh()
  }
  const shortcut = useEffectEvent((event: KeyboardEvent) => {
    if (event.defaultPrevented || event.isComposing || !(event.metaKey || event.ctrlKey) || saving || renaming || codeOpen || skillProject) return
    if (document.querySelector('.ant-modal-wrap:not([style*="display: none"]), [role="menu"]:not([aria-hidden="true"])')) return
    const key = event.key.toLowerCase()
    const mobile = window.matchMedia('(max-width: 800px)').matches
    if (key === 'k') {
      event.preventDefault()
      if (mobile) setShowSidebar(true)
      else setSidebarCollapsed(false)
      requestAnimationFrame(() => document.querySelector<HTMLInputElement>(mobile ? '.ant-drawer .chat-sidebar-inner input' : '.chat-sidebar-inner input')?.focus())
    } else if (key === 'o' && event.shiftKey) {
      event.preventDefault()
      newOrdinary()
      requestAnimationFrame(() => composer.current?.querySelector('textarea')?.focus())
    } else if (key === 'b') {
      event.preventDefault()
      if (mobile) setShowSidebar(value => !value)
      else setSidebarCollapsed(value => !value)
    }
  })
  useEffect(() => {
    const handle = (event: KeyboardEvent) => shortcut(event)
    window.addEventListener('keydown', handle)
    return () => window.removeEventListener('keydown', handle)
  }, [])
  const sidebar = (mobile: boolean) => <div className={`chat-sidebar-inner moon-layout ${view === '全部' ? 'combined' : ''}`}>
    <div className="chat-sidebar-head">
      <div className="workspace-brand">
        <button aria-label="Kaguya · 返回对话" onClick={() => { navigation?.onChat(); setShowSidebar(false); composer.current?.querySelector('textarea')?.focus() }}>
          <KaguyaAvatar alt="" /><strong>Kaguya</strong>
        </button>
        <Button type="text" aria-label="收起会话列表" onClick={() => mobile ? setShowSidebar(false) : setSidebarCollapsed(true)} icon={<SidebarSimpleIcon size={20} />} />
      </div>
      <GlassButton className="w-full bg-[var(--action)] text-[var(--onAction)]" icon={<NotePencilIcon weight="bold" />} material="tinted" iconPosition="start"
        disabled={saving || !showConversations} title={view === '项目' ? '新建项目对话' : `新建普通对话  ${newChatShortcut}`} onClick={view === '项目' ? () => select('') : newOrdinary}>
        {view === '项目' ? '新建项目对话' : '新建普通对话'}
      </GlassButton>
      {view === '全部' && <WorkspaceSearch onProject={chooseProject} onChat={selectLocal} />}
      <fieldset className="chat-view-switch" disabled={saving}>
        <GlassTabs aria-label="对话或项目" size="sm" value={view} options={workspaceViews} highlightClassName="bg-white dark:bg-slate-600"
          onValueChange={value => {
            if (saving) return
            setView(value)
            sessions.resetFilters()
            setHideChats(false)
            if (value !== '全部') chooseProject()
          }} />
      </fieldset>
    </div>
    {view === '对话' && <SidebarSearch scope="对话" value={sessions.keyword} onChange={value => { setHideChats(false); sessions.search(value) }} />}
    <div className="workspace-lists">
    {view !== '对话' && <ProjectPanel key={view} combined={view === '全部'} editRequest={editRequest} onEdited={() => setEditRequest(undefined)}
      onRemoved={() => sessions.refresh()} selected={project} disabled={saving} onSelect={chooseProject} activeId={chat.id || chat.sessionKey}
      reveal={target} localTarget={visibleTarget} refreshVersion={projectVersion} listRefreshRequest={projectListRefresh}
      onSelectedConversations={trackProjectConversations} onConversationRemove={removeFromList} streamingConversationIds={streamingConversationIds}
      onConversationSelect={(value, id) => { setProject(value); select(id) }} />}
    {view !== '项目' && <>
    <div className="section-actions ordinary-actions">
      <button aria-expanded={!hideChats} onClick={() => setHideChats(value => !value)}>普通对话<CaretRightIcon /></button>
      <Button type="text" title="刷新对话列表" aria-label="刷新对话列表" disabled={sessions.loading} icon={<ArrowClockwiseIcon />} onClick={sessions.refresh} />
    </div>
    {!hideChats && <>
    <div className="chat-session-status">
      {sessions.error && <Alert type="error" title={sessions.error} action={<Button size="small" onClick={sessions.refresh}>重试</Button>} />}
      {sessions.titleError && <Alert type="warning" title={sessions.titleError} action={<Button size="small" onClick={sessions.refresh}>重新加载</Button>} />}
      {sessions.loading && !sessions.items.length && <div className="chat-center"><Spin size="small" /></div>}
      {!sessions.loading && !sessions.error && !conversationItems.length && <p className="chat-center chat-muted">暂无对话</p>}
    </div>
    <VirtualList key={`${sessions.keyword}:${project?.id}:${view}`} className="chat-session-list" items={conversationItems} itemKey={item => item.id} estimate={view === '全部' ? 39 : 54} onEnd={sessions.loadMore} reveal={target && { key: visibleTarget!.id, request: target }} renderItem={item => <div className="chat-session-row">
      <button className={`chat-session ${(chat.id || chat.sessionKey) === item.id ? 'active' : ''}`} disabled={saving} onClick={() => { setProject(undefined); setSkillProject(undefined); select(item.id) }} title={item.title + ' · ' + (item.model_name || '默认模型')}><span className="chat-session-title"><ChatCircleDotsIcon className="session-icon" aria-hidden="true" /><span className="chat-session-text">{item.title}</span>{'favorite' in item && item.favorite === true && <StarIcon size={12} weight="fill" color="var(--gold)" aria-hidden />}</span><span className="chat-session-meta"><span>{item.model_name || '默认模型'}</span>{item.last_message_at && <time>{new Date(item.last_message_at).toLocaleDateString()}</time>}</span></button>
      {(item !== extraConversationItem || targetSession?.id) && <ConversationRowMenu title={item.title} disabled={saving || streamingConversationIds.has(item.id)} onRemove={() => removeFromList(item.id, conversationItems)} />}
    </div>} /></>}</>}
    </div>
    {local.length > 0 && <div className="chat-local-sessions" aria-label="本地会话"><h3>进行中与最近会话</h3>{local.map(item => <div className="chat-session-row" key={item.key}>
      <button className={`chat-session ${item.key === chat.sessionKey ? 'active' : ''}`} disabled={saving} onClick={() => selectLocal(item)}><span className="chat-session-title"><ChatCircleDotsIcon className="session-icon" aria-hidden="true" /><span className="chat-session-text">{item.streaming ? '◌ ' : ''}{item.title}</span></span><span className="chat-session-meta">{item.streaming ? '正在运行' : item.draft ? '草稿' : '查看结果'}{item.projectId ? ' · 项目' : ''}</span></button>
      {item.id && <ConversationRowMenu title={item.title} disabled={saving || item.streaming} onRemove={() => removeFromWorkspace(item.id, item.projectId)} />}
    </div>)}</div>}
    <CommandBar onNavigate={() => setShowSidebar(false)} />
  </div>
  return <div className="chat-page">
    <div className="chat-workspace">
    {!sidebarCollapsed && !showSidebar && <aside className="chat-sidebar">{sidebar(false)}</aside>}
    <Drawer title={null} aria-label="对话管理" closable={false} placement="left" open={showSidebar} onClose={() => setShowSidebar(false)}
      styles={{ body: { padding: 0 }, section: { maxWidth: '88vw' } }} size={306}>{showSidebar && sidebar(true)}</Drawer>
    <section className={`chat-main desk ${opening ? 'welcome' : 'reading'}`}>
      <header className="workspace-top">
        <Button type="text" className="open-mobile" aria-label="打开会话列表" onClick={() => setShowSidebar(true)} icon={<ListIcon size={20} />} />
        {sidebarCollapsed && <Button type="text" className="open-desktop" aria-label="展开会话列表" onClick={() => setSidebarCollapsed(false)} icon={<SidebarSimpleIcon size={20} />} />}
        <div className="workspace-crumb">
          <WorkspacePicker project={project} disabled={saving} awaitingChoice={!showConversations}
            onSelect={value => value ? chooseProject(value) : newOrdinary()} onCreate={() => editProject()} />
          {chat.conversation && <><span className="slash">/</span><h1>{chat.conversation.title}</h1></>}
          {chat.streaming && <span className="chat-pill is-running" role="status">正在生成</span>}{chat.conversation?.title === '新对话' && chat.conversation.title_job_status && <span className="chat-pill" role="status">{titleJobLabels[chat.conversation.title_job_status]}</span>}{MEMORY_ENABLED && (chat.conversation?.memory_refs?.items.length ?? 0) > 0 && <Popover trigger="click" placement="bottom" title="本轮记忆目录" content={<div className="chat-memory-directory"><p>模型获得的标题与说明。正文是否读取，请查看 memory_read 执行记录。</p><ul>{chat.conversation!.memory_refs!.items.map(item => <li key={item.page_id}><strong>{item.deleted ? '已删除的记忆' : item.title}</strong><small>v{item.version}{item.deleted ? ' · 已删除' : ''}</small></li>)}</ul></div>}><Button type="text" className="chat-memory-trigger">本轮提供 {chat.conversation!.memory_refs!.items.length} 条记忆目录</Button></Popover>}</div>
        <GlassButtonGroup aria-label="快捷操作" material="tinted" size="md" className="workspace-tools bg-[var(--soft)] text-[var(--fg)]">
          {activeProjectId && !navigation?.collapsed && <GlassButtonGroupItem aria-label="项目 Skill" title="项目 Skill" aria-haspopup="dialog"
            onClick={() => setSkillProject(activeProjectId)}><PuzzlePieceIcon /></GlassButtonGroupItem>}
          {activeProjectId && !navigation?.collapsed && <GlassButtonGroupItem aria-label="查看代码与改动" title="查看代码与改动" disabled={chat.streaming || saving || chat.loading}
            onClick={() => setCodeOpen(true)}><CodeIcon /></GlassButtonGroupItem>}
          {activeProjectId && !navigation?.collapsed && <GlassButtonGroupSeparator />}
          <Dropdown destroyOnHidden key={`${chat.sessionKey}-${navigation?.collapsed}`} trigger={['hover', 'click']} menu={{ expandIcon: <CaretRightIcon aria-hidden size={12} />, items: [
            ...(chat.id ? [
              { key: 'new', label: '新建对话', icon: <PlusIcon />, disabled: saving },
              { key: 'reload', label: '重新加载历史', icon: <ArrowClockwiseIcon />, disabled: busy },
              ...(!channel ? [
              { key: 'generate-title', label: '补生成标题', icon: <MagicWandIcon aria-hidden />, disabled: busy || chat.conversation?.title !== '新对话' },
              { key: 'rename', label: '重命名', icon: <PencilSimpleIcon />, disabled: busy || !chat.conversation },
              { key: 'favorite', label: chat.conversation?.favorite ? '取消收藏' : '收藏对话', icon: <StarIcon />, disabled: busy || !chat.conversation },
              ] : []),
            ] : []),
            ...(activeProjectId ? [
              { key: 'code', label: '查看代码与改动', icon: <CodeIcon />, disabled: busy },
              { key: 'edit', label: '编辑项目', icon: <FolderIcon />, disabled: !project || saving },
              ...(navigation?.collapsed ? [{ key: 'skills', label: '项目 Skill', icon: <PuzzlePieceIcon /> }] : []),
            ] : []),
            ...(MEMORY_ENABLED ? [{ key: 'memory', label: '本会话记忆', icon: <BrainIcon aria-hidden />, disabled: !chat.conversation || busy,
              children: [
                { key: 'memory-inherit', label: '继承全局', icon: <TreeStructureIcon aria-hidden /> },
                { key: 'memory-readonly', label: '只读（不自动学习）', icon: <EyeIcon aria-hidden /> },
                { key: 'memory-off', label: '关闭（本会话不记忆）', icon: <ProhibitIcon aria-hidden /> },
              ],
            }] : []),
            { key: 'refresh', label: '刷新列表', icon: <ArrowsClockwiseIcon aria-hidden /> },
            ...(navigation ? [
              { key: 'collapse', label: navigation.collapsed ? '展开快捷操作' : '收起快捷操作',
                icon: navigation.collapsed ? <ArrowsOutLineHorizontalIcon aria-hidden /> : <ArrowsInLineHorizontalIcon aria-hidden /> },
              { key: 'theme', label: '切换颜色模式', icon: colorModes[navigation.colorPreference].icon, children: colorModeItems(navigation) },
              { key: 'settings', label: '偏好与配置', icon: <GearSixIcon aria-hidden /> },
            ] : []),
            ...(chat.id ? [{ key: 'delete', label: '删除对话', danger: true, icon: <TrashIcon />, disabled: !chat.conversation || busy }] : []),
          ], onClick: ({ key }) => {
            if (key === 'new') select('')
            if (key === 'refresh') refresh()
            if (key === 'edit') editProject(project)
            if (key === 'skills') setSkillProject(activeProjectId ?? undefined)
            if (key === 'collapse') navigation?.toggleCollapsed()
            if (key === 'settings') navigation?.onSettings()
            if (key === 'favorite') void update({ favorite: !chat.conversation?.favorite })
            if (key === 'code') setCodeOpen(true)
            if (key === 'reload') void chat.select(chat.id)
            if (key === 'generate-title') void generateTitle()
            if (key === 'rename') { setTitle(chat.conversation?.title ?? ''); setRenaming(true) }
            if (key === 'delete') removeFromWorkspace(chat.id, chat.conversation?.project_id)
            if (key.startsWith('memory-')) void update({ memory_mode: key.slice('memory-'.length) })
          } }}>
            <GlassButtonGroupItem aria-label="更多会话操作" title="更多操作"><DotsThreeIcon weight="bold" /></GlassButtonGroupItem>
          </Dropdown>
        </GlassButtonGroup>
      </header>
      {chat.error && <Alert type="error" title={chat.error} showIcon />}
      {channelKey && channelError && <Alert type="warning" title={`微信对话刷新失败，将自动重试：${channelError}`} showIcon />}
      {chat.titleError && <Alert type="warning" title={chat.titleError} showIcon />}
      {chat.conversation?.instructions_legacy && <Alert
        type="warning"
        showIcon
        title="该会话仍使用旧指令快照"
        description="旧快照无法自动拆分；升级后归档旧文本并冻结当前项目指令，全局指令从下一轮起动态生效。"
        action={<Button size="small" disabled={chat.streaming || saving} onClick={() => void upgradeInstructions()}>升级指令</Button>}
      />}
      <AssistantThread key={chat.sessionKey} turns={chat.turns} streaming={chat.streaming} disabled={channel || !showConversations || chat.loading || saving} onSend={send} onStop={chat.stop}>
      <div className="core">
      {!opening && <MessageList liveApprovals={chat.approvals} activeApprovalIds={pendingApprovals.map(approval => approval.approval_id)} conversationId={chat.id} canRestoreReferences={!!(chat.conversation ? chat.conversation.project_id : chat.projectId)} onRestoreReferences={async turn => { const count = await chat.restoreReferences(turn); if (count) void message.success(`已恢复 ${count} 项引用选择`) }} onContinue={channel ? undefined : () => void chat.send("继续上一轮尚未完成的任务，从已保存的工具结果接着执行。", modelId, chat.conversation?.project_id ?? project?.id)} key={chat.viewKey} turns={chat.turns} loading={chat.loading} streaming={chat.streaming} page={chat.page} totalPages={chat.totalPages} onPageChange={chat.goToPage} initialEnd={chat.initialEnd} />}
      {pendingApprovals.length > 0 && <div className="chat-approvals" aria-label="工具审批">
        {pendingApprovals.map(approval => <ApprovalCard key={approval.approval_id} approval={approval} onDecide={chat.decideApproval} />)}
      </div>}
      {channel ? <div className="py-4 text-center text-sm text-k-text-muted">微信会话 · 只读，请在微信中继续对话</div> : <div className="launch" ref={composer}>
        {opening && <div className="greeting"><KaguyaAvatar /><h2>{showConversations ? '今天想做些什么？' : '选择一个项目以开始对话'}</h2></div>}
        <Composer projectId={activeProjectId ?? undefined} conversationId={chat.conversation?.id} modelId={modelId} onModelChange={setModelId} value={draft} onChange={setDraft} references={references} onReferencesChange={setReferences} skillSelections={chat.skillSelections} skillSelectionRejected={chat.skillSelectionRejected}
        placeholder={showConversations ? undefined : '选择一个项目以开始对话'} onSkillSelectionsChange={items => chat.setSkillSelections(items, activeProjectId ?? undefined)} permissionMode={chat.permissionMode} onPermissionChange={changePermission} streaming={chat.streaming} disabled={!showConversations || chat.loading || saving || (!!chat.id && !chat.conversation && !chat.turns.length)} />
        {opening && showConversations && <Starters project={!!activeProjectId} onChoose={prompt => {
          if (saving) return
          setDraft(draft ? draft + '\n' + prompt : prompt)
          composer.current?.querySelector('textarea')?.focus()
        }} />}
        {!opening && <div className="under">
          <span>Enter 发送 · Shift + Enter 换行</span>
          {chat.conversation && <span>上下文<ContextProgress conversationId={chat.conversation.id} turnCount={chat.conversation.turn_count} /></span>}
        </div>}
      </div>}
      </div>
      </AssistantThread>
    </section>
    </div>
    <Modal title="重命名对话" open={renaming} confirmLoading={saving} onCancel={() => setRenaming(false)} onOk={() => void update({ title: title.trim() })} okButtonProps={{ disabled: !title.trim() }}><Input aria-label="对话标题" value={title} maxLength={200} onChange={event => setTitle(event.target.value)} /></Modal>
    {skillProject && skillProject === activeProjectId && <Suspense fallback={null}>
      <ProjectSkillsDrawer key={skillProject} projectId={skillProject} projectName={project?.name} onClose={() => setSkillProject(undefined)} />
    </Suspense>}
    {codeOpen && activeProjectId && <Suspense fallback={null}>
      <CodeBrowserDrawer open projectId={activeProjectId} projectName={project?.name ?? chat.conversation?.title}
        onClose={() => setCodeOpen(false)} onQuote={path => {
          if (busy) return
          if (!references.some(item => item.type === 'file' && item.path === path)) {
            setReferences([...references, { type: 'file', path }])
            setDraft(draft + (draft && !/\s$/.test(draft) ? ' ' : '') + '@' + path + ' ')
          }
          setCodeOpen(false)
          requestAnimationFrame(() => composer.current?.querySelector('textarea')?.focus())
        }} />
    </Suspense>}
  </div>
}
