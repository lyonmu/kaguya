import { MEMORY_ENABLED } from '../../app/features'
import { Suspense, lazy, useCallback, useEffect, useRef, useState } from 'react'
import { App, Alert, Button, Drawer, Dropdown, Input, Modal, Popover, Spin, Tooltip } from 'antd'
import { useConversations } from '../../features/chat/useConversations'
import { useConversationActions } from '../../features/chat/useConversationActions'
import { useWorkspaceChat } from '../../features/chat/chatContext'
import { SidebarSearch } from '../../features/chat/components/SidebarSearch'
import { VirtualList } from '../../features/chat/components/VirtualList'
import { ConversationRowMenu } from '../../features/chat/components/ConversationRowMenu'
import { MessageList } from '../../features/chat/components/MessageList'
import { AssistantThread } from '../../features/chat/components/AssistantThread'
import { Composer } from '../../features/chat/components/Composer'
import { ApprovalCard } from '../../features/chat/components/ApprovalCard'
import { GlassTabs } from '../../components/liquid-glass/glass-tabs'
import { CommandBar } from '../../components/layout/CommandBar'
import { ArrowClockwiseIcon, CaretRightIcon, ChatCircleDotsIcon, CodeIcon, DotsThreeIcon, FolderIcon, ListIcon, PencilSimpleIcon, PlusIcon, PuzzlePieceIcon, SidebarSimpleIcon, TrashIcon } from '@phosphor-icons/react'
import { ProjectPanel } from '../../features/project/ProjectPanel'
import type { Project } from '../../features/project/api'
import { fetchProject } from '../../features/project/api'
import type { ConversationTarget, Reference, TitleJobStatus } from '../../features/chat/types'
import { ContextProgress } from '../../features/chat/components/ContextProgress'
import { Moon } from './Moon'
import { Starters } from './Starters'
import './chat.css'
import './workspace.css'

// 代码浏览器连同 diff 视图库只在打开时加载，避免进入主包。
const CodeBrowserDrawer = lazy(() => import('../../features/code/components/CodeBrowserDrawer').then(module => ({ default: module.CodeBrowserDrawer })))
const ProjectSkillsDrawer = lazy(() => import('../../features/skills/ProjectSkillsDrawer').then(module => ({ default: module.ProjectSkillsDrawer })))
const workspaceViews = [{ value: '对话', label: '对话' }, { value: '项目', label: '项目' }] as const
const titleJobLabels: Record<TitleJobStatus, string> = { pending: '标题排队中', running: '正在生成标题', succeeded: '标题已生成', failed: '标题生成失败', canceled: '标题生成已取消' }

export function ChatPage() {
  const { message } = App.useApp()
  const [view, setView] = useState<'对话' | '项目'>('对话')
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
  const pendingApprovals = chat.approvals.filter(approval => approval.status === 'pending')
  const { saving, update, remove, upgradeInstructions, generateTitle } = useConversationActions({
    chat, sessions, onProjectsChanged: refreshProjects,
    onRemoved: id => setTarget(current => current?.id === id || (current === target && visibleTarget?.id === id) ? undefined : current),
  })
  const changePermission = (mode: 'full_approval' | 'auto_approval' | 'full_access') => {
    if (chat.conversation) { void update({ permission_mode: mode }); return }
    chat.setPermissionMode(mode)
  }
  const setDraft = (value: string) => chat.setDraft(value, view === '项目' ? project?.id : undefined)
  const setReferences = (value: Reference[]) => chat.setReferences(value, view === '项目' ? project?.id : undefined)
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
    void chat.select(id)
  }
  const selectLocal = (item: typeof chat.localSessions[number]) => {
    if (saving) return
    if (item.projectId !== skillProject) setSkillProject(undefined)
    const id = item.id || item.key
    setView(item.projectId ? '项目' : '对话')
    setProject(current => current?.id === item.projectId ? current : undefined)
    sessions.resetFilters()
    setTarget({ id, title: item.title, projectId: item.projectId })
    setShowSidebar(false)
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
  const send = async (text = draft) => {
    if ((view === '项目' && !project && !chat.projectId && !chat.turns.length) || !text.trim() || chat.streaming || chat.loading || saving || (chat.id && !chat.conversation && !chat.turns.length)) return
    await chat.send(text, modelId, chat.conversation ? chat.conversation.project_id ?? undefined : chat.projectId ?? (view === '项目' ? project?.id : undefined), true)
  }
  const chooseProject = (value?: Project) => {
    if (saving) return
    if (value?.id !== skillProject) setSkillProject(undefined)
    setTarget(undefined)
    setProject(value)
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
  const showConversations = view === '对话' || !!project || !!chat.projectId || !!chat.turns.length
  const activeProjectId = chat.conversation ? chat.conversation.project_id : chat.projectId ?? (view === '项目' ? project?.id : undefined)
  const opening = !chat.id && !chat.streaming && !chat.turns.length
  const [scenery, setScenery] = useState(true)
  const composer = useRef<HTMLDivElement>(null)
  const newChat = <Button size="small" icon={<PlusIcon aria-hidden />} disabled={saving || !showConversations} onClick={() => select('')}>新建对话</Button>
  const sidebar = (mobile: boolean) => <div className="chat-sidebar-inner">
    <div className="chat-sidebar-head">
      {!mobile && <div className="chat-sidebar-title"><h2>对话管理</h2>{newChat}</div>}
      <fieldset className="chat-view-switch" disabled={saving}>
        <GlassTabs aria-label="对话或项目" size="sm" value={view} options={workspaceViews} highlightClassName="bg-k-glass-segment"
          onValueChange={value => { if (!saving) { setView(value); chooseProject(undefined) } }} />
      </fieldset>
    </div>
    {view === '项目' && <ProjectPanel selected={project} disabled={saving} onSelect={chooseProject} activeId={chat.id || chat.sessionKey} reveal={target} localTarget={visibleTarget} refreshVersion={projectVersion} listRefreshRequest={projectListRefresh} onSelectedConversations={trackProjectConversations} onConversationRemove={removeFromList} streamingConversationIds={streamingConversationIds} onConversationSelect={(value, id) => { setProject(value); select(id) }} />}
    {view === '对话' && <>
    <SidebarSearch scope="对话" value={sessions.keyword} onChange={sessions.search} />
    <div className="chat-session-status">
      {sessions.error && <Alert type="error" title={sessions.error} action={<Button size="small" onClick={sessions.refresh}>重试</Button>} />}
      {sessions.titleError && <Alert type="warning" title={sessions.titleError} action={<Button size="small" onClick={sessions.refresh}>重新加载</Button>} />}
      {sessions.loading && !sessions.items.length && <div className="chat-center"><Spin size="small" /></div>}
      {!sessions.loading && !sessions.error && !conversationItems.length && <p className="chat-center chat-muted">暂无对话</p>}
    </div>
    <VirtualList key={`${sessions.keyword}:${project?.id}:${view}`} className="chat-session-list" items={conversationItems} itemKey={item => item.id} estimate={76} onEnd={sessions.loadMore} reveal={target && { key: visibleTarget!.id, request: target }} renderItem={item => <div className="chat-session-row">
      <button className={`chat-session ${(chat.id || chat.sessionKey) === item.id ? 'active' : ''}`} disabled={saving} onClick={() => select(item.id)}><span className="chat-session-title"><ChatCircleDotsIcon className="session-icon" aria-hidden="true" /><span className="chat-session-text">{item.title}</span></span><span className="chat-session-meta"><span>{item.model_name || '默认模型'}</span>{item.last_message_at && <time>{new Date(item.last_message_at).toLocaleDateString()}</time>}</span></button>
      {(item !== extraConversationItem || targetSession?.id) && <ConversationRowMenu title={item.title} disabled={saving || streamingConversationIds.has(item.id)} onRemove={() => removeFromList(item.id, conversationItems)} />}
    </div>} /></>}
    {local.length > 0 && <div className="chat-local-sessions" aria-label="本地会话"><h3>进行中与最近会话</h3>{local.map(item => <div className="chat-session-row" key={item.key}>
      <button className={`chat-session ${item.key === chat.sessionKey ? 'active' : ''}`} disabled={saving} onClick={() => selectLocal(item)}><span className="chat-session-title"><ChatCircleDotsIcon className="session-icon" aria-hidden="true" /><span className="chat-session-text">{item.streaming ? '◌ ' : ''}{item.title}</span></span><span className="chat-session-meta">{item.streaming ? '正在运行' : item.draft ? '草稿' : '查看结果'}{item.projectId ? ' · 项目' : ''}</span></button>
      {item.id && <ConversationRowMenu title={item.title} disabled={saving || item.streaming} onRemove={() => removeFromWorkspace(item.id, item.projectId)} />}
    </div>)}</div>}
  </div>
  return <div className="chat-page">
    <CommandBar onRefresh={view === '项目' ? () => setProjectListRefresh(count => count + 1) : sessions.refresh}
      loading={view === '对话' && sessions.loading} refreshLabel={view === '项目' ? '刷新项目列表' : undefined}>
      <Button className="command-desktop-toggle" type="text" aria-label={sidebarCollapsed ? '展开会话列表' : '收起会话列表'} aria-expanded={!sidebarCollapsed}
        icon={<SidebarSimpleIcon aria-hidden />} onClick={() => setSidebarCollapsed(value => !value)} />
      <Button className="command-mobile-toggle" type="text" aria-label="打开会话列表" aria-expanded={showSidebar}
        icon={<ListIcon aria-hidden />} onClick={() => setShowSidebar(true)} />
    </CommandBar>
    <div className="chat-workspace">
    {!sidebarCollapsed && <aside className="chat-sidebar">{sidebar(false)}</aside>}
    <Drawer title="对话管理" extra={newChat} placement="left" open={showSidebar} onClose={() => setShowSidebar(false)} styles={{ body: { padding: 0 } }}>{sidebar(true)}</Drawer>
    <section className={`chat-main desk ${opening ? 'welcome' : 'reading'}`}>
      {scenery && <div className="scenery" aria-hidden />}
      <div className="veil" aria-hidden />
      <header className="chat-header"><div className="chat-header-title">{project && <span className="chat-project-crumb"><FolderIcon aria-hidden /><span title={project.name}>{project.name}</span><CaretRightIcon aria-hidden /></span>}<h1>{chat.conversation?.title || '新对话'}</h1>{chat.streaming && <span className="chat-pill is-running" role="status">正在生成</span>}{chat.conversation?.title === '新对话' && chat.conversation.title_job_status && <span className="chat-pill" role="status">{titleJobLabels[chat.conversation.title_job_status]}</span>}{MEMORY_ENABLED && (chat.conversation?.memory_refs?.items.length ?? 0) > 0 && <Popover trigger="click" placement="bottom" title="本轮记忆目录" content={<div className="chat-memory-directory"><p>模型获得的标题与说明。正文是否读取，请查看 memory_read 执行记录。</p><ul>{chat.conversation!.memory_refs!.items.map(item => <li key={item.page_id}><strong>{item.deleted ? '已删除的记忆' : item.title}</strong><small>v{item.version}{item.deleted ? ' · 已删除' : ''}</small></li>)}</ul></div>}><Button type="text" className="chat-memory-trigger">本轮提供 {chat.conversation!.memory_refs!.items.length} 条记忆目录</Button></Popover>}</div>
        <div className="chat-header-actions">
          {activeProjectId && <Tooltip title="项目 Skill"><Button type="text" aria-label="项目 Skill" aria-haspopup="dialog"
            icon={<PuzzlePieceIcon aria-hidden />} onClick={() => setSkillProject(activeProjectId)} /></Tooltip>}
          {activeProjectId && <Button type="text" aria-label="查看代码与改动" icon={<CodeIcon aria-hidden />} disabled={!chat.id || chat.streaming || saving || chat.loading} onClick={() => setCodeOpen(true)} />}
          <Dropdown key={chat.sessionKey} menu={{ items: [...(activeProjectId ? [{ key: 'code', label: '查看代码与改动', icon: <CodeIcon aria-hidden /> }] : []), { key: 'scenery', label: scenery ? '隐藏山水背景' : '显示山水背景' }, { key: 'reload', label: '重新加载历史', icon: <ArrowClockwiseIcon aria-hidden /> }, { key: 'generate-title', label: '补生成标题', disabled: chat.conversation?.title !== '新对话' }, { key: 'rename', label: '重命名', icon: <PencilSimpleIcon aria-hidden />, disabled: !chat.conversation }, ...(MEMORY_ENABLED ? [{
            key: 'memory', label: '本会话记忆', disabled: !chat.conversation,
            children: [
              { key: 'memory-inherit', label: '继承全局' },
              { key: 'memory-readonly', label: '只读（不自动学习）' },
              { key: 'memory-off', label: '关闭（本会话不记忆）' },
            ],
          }] : []), { key: 'delete', label: '删除对话', danger: true, icon: <TrashIcon aria-hidden />, disabled: !chat.conversation }], onClick: ({ key }) => {
            if (key === 'code') { setCodeOpen(true); return }
            if (key === 'scenery') setScenery(value => !value)
            if (key === 'reload') void chat.select(chat.id)
            if (key === 'generate-title') { void generateTitle(); return }
            if (key === 'rename') { setTitle(chat.conversation?.title ?? ''); setRenaming(true) }
            if (key === 'delete') { removeFromWorkspace(chat.id, chat.conversation?.project_id); return }
            if (key.startsWith('memory-')) void update({ memory_mode: key.slice('memory-'.length) })
          } }}><Button aria-label="更多会话操作" type="text" icon={<DotsThreeIcon aria-hidden />} disabled={!chat.id || chat.streaming || saving || chat.loading} /></Dropdown>
        </div>
      </header>
      {chat.error && <Alert type="error" title={chat.error} showIcon />}
      {chat.titleError && <Alert type="warning" title={chat.titleError} showIcon />}
      {chat.conversation?.instructions_legacy && <Alert
        type="warning"
        showIcon
        title="该会话仍使用旧指令快照"
        description="旧快照无法自动拆分；升级后归档旧文本并冻结当前项目指令，全局指令从下一轮起动态生效。"
        action={<Button size="small" disabled={chat.streaming || saving} onClick={() => void upgradeInstructions()}>升级指令</Button>}
      />}
      <AssistantThread key={chat.sessionKey} turns={chat.turns} streaming={chat.streaming} disabled={!showConversations || chat.loading || saving} onSend={send} onStop={chat.stop}>
      <div className="core">
      {!opening && <MessageList liveApprovals={chat.approvals} activeApprovalIds={pendingApprovals.map(approval => approval.approval_id)} conversationId={chat.id} canRestoreReferences={!!(chat.conversation ? chat.conversation.project_id : chat.projectId)} onRestoreReferences={async turn => { const count = await chat.restoreReferences(turn); if (count) void message.success(`已恢复 ${count} 项引用选择`) }} onContinue={() => void chat.send("继续上一轮尚未完成的任务，从已保存的工具结果接着执行。", modelId, chat.conversation?.project_id ?? project?.id)} key={chat.viewKey} turns={chat.turns} loading={chat.loading} streaming={chat.streaming} page={chat.page} totalPages={chat.totalPages} onPageChange={chat.goToPage} initialEnd={chat.initialEnd} />}
      {pendingApprovals.length > 0 && <div className="chat-approvals" aria-label="工具审批">
        {pendingApprovals.map(approval => <ApprovalCard key={approval.approval_id} approval={approval} onDecide={chat.decideApproval} />)}
      </div>}
      <div className="launch" ref={composer}>
        {opening && <div className="greeting"><Moon /><h2>{showConversations ? '今天想做些什么？' : '选择一个项目以开始对话'}</h2></div>}
        <Composer projectId={chat.conversation ? chat.conversation.project_id ?? undefined : chat.projectId ?? (view === "项目" ? project?.id : undefined)} conversationId={chat.conversation?.id} modelId={modelId} onModelChange={setModelId} value={draft} onChange={setDraft} references={references} onReferencesChange={setReferences} skillSelections={chat.skillSelections} skillSelectionRejected={chat.skillSelectionRejected}
        placeholder={showConversations ? undefined : '选择一个项目以开始对话'} onSkillSelectionsChange={items => chat.setSkillSelections(items, activeProjectId ?? undefined)} permissionMode={chat.permissionMode} onPermissionChange={changePermission} streaming={chat.streaming} disabled={!showConversations || chat.loading || saving || (!!chat.id && !chat.conversation && !chat.turns.length)} />
        {opening && showConversations && <Starters project={!!activeProjectId} onChoose={prompt => {
          if (saving) return
          setDraft(draft ? draft + '\n' + prompt : prompt)
          composer.current?.querySelector('textarea')?.focus()
        }} />}
        {!opening && <div className="under">
          <span>Enter 发送 · Shift + Enter 换行</span>
          <span>上下文<ContextProgress conversationId={chat.id} turnCount={chat.conversation?.turn_count} /></span>
        </div>}
      </div>
      </div>
      </AssistantThread>
    </section>
    </div>
    <Modal title="重命名对话" open={renaming} confirmLoading={saving} onCancel={() => setRenaming(false)} onOk={() => void update({ title: title.trim() })} okButtonProps={{ disabled: !title.trim() }}><Input aria-label="对话标题" value={title} maxLength={200} onChange={event => setTitle(event.target.value)} /></Modal>
    {skillProject && skillProject === activeProjectId && <Suspense fallback={null}>
      <ProjectSkillsDrawer key={skillProject} projectId={skillProject} projectName={project?.name} onClose={() => setSkillProject(undefined)} />
    </Suspense>}
    {codeOpen && activeProjectId && <Suspense fallback={null}><CodeBrowserDrawer open projectId={activeProjectId} projectName={project?.name ?? chat.conversation?.title} onClose={() => setCodeOpen(false)} /></Suspense>}
  </div>
}
