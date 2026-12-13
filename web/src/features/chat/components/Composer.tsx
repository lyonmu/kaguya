import { ManageUsage } from '../../providers/ManageUsage'
import { GlassMenu, GlassMenuTrigger, GlassMenuContent, GlassMenuItem } from '../../../components/liquid-glass/glass-menu'
import { useEffect, useRef, useState } from 'react'
import { Alert, Button, Tag, Tooltip } from 'antd'
import { ChatModelPicker } from './ChatModelPicker'
import { GlassButton } from '../../../components/liquid-glass/glass-button'
import { ArrowUpIcon, CaretDownIcon, CheckIcon, FileTextIcon, FolderOpenIcon, PlusIcon, ShieldCheckIcon, ShieldIcon, StopIcon } from '@phosphor-icons/react'
import { useModelLabels } from '../../providers/useModelLabels'
import { ComposerPrimitive, useAui } from '@assistant-ui/react'
import { activeMention } from '../mentions'
import { useReferences } from '../useReferences'
import { ContextProgress } from './ContextProgress'
import { SkillPicker, SkillSelectionTags } from '../../skills/SkillPicker'
import type { SkillCandidate } from '../../skills/types'
import type { PermissionMode, Reference } from '../types'

interface Props {
  projectId?: string
  conversationId?: string
  placeholder?: string
  modelId: string
  onModelChange: (value: string) => void
  value: string
  onChange: (value: string) => void
  references: Reference[]
  onReferencesChange: (value: Reference[]) => void
  skillSelections?: SkillCandidate[]
  skillSelectionRejected?: boolean
  onSkillSelectionsChange?: (value: SkillCandidate[]) => void
  permissionMode: PermissionMode
  onPermissionChange: (value: PermissionMode) => void
  streaming: boolean
  disabled: boolean
}

const permissionOptions = [
  { value: 'full_approval', label: '完全审批', title: '每个工具调用都需要你逐个批准' },
  { value: 'auto_approval', label: '自主审批', title: '可信只读工具自动放行，写入与命令仍需批准' },
  { value: 'full_access', label: '完全访问', title: '所有工具直接执行，不逐一审批（兼容默认）' },
] as const

export function Composer({ projectId, conversationId, placeholder, modelId, onModelChange, value, onChange, references, onReferencesChange, skillSelections = [], skillSelectionRejected = false, onSkillSelectionsChange, permissionMode, onPermissionChange, streaming, disabled }: Props) {
  const runtime = useAui()
  useEffect(() => { runtime.composer.setText(value) }, [runtime, value])
  const input = useRef<HTMLTextAreaElement>(null)
  const mentionPopover = useRef<HTMLDivElement>(null)
  const retainsMentionFocus = (target: EventTarget | null) => target instanceof Node && (target === input.current || mentionPopover.current?.contains(target))
  const [caret, setCaret] = useState(0)
  const [dismissed, setDismissed] = useState(false)
  const [selected, setSelected] = useState(0)
  const mention = projectId && !dismissed && !streaming && !disabled ? activeMention(value, caret) : undefined
  const query = mention?.query
  useEffect(() => { setDismissed(false); setCaret(0) }, [projectId, conversationId])
  const { items: candidates, loading: filesLoading, loadingMore, error: filesError, truncated, scanIncomplete, nextCursor, loadMore } = useReferences(projectId, query, !!mention)
  useEffect(() => { setSelected(0) }, [query, projectId])
  const choices = candidates.length + (nextCursor ? 1 : 0)
  const selectedIndex = Math.min(selected, Math.max(0, choices - 1))
  const chooseReference = (candidate: { type: 'file' | 'directory'; path: string }) => {
    if (!mention) return
    if (!references.some(item => item.type === candidate.type && item.path === candidate.path)) {
      onReferencesChange([...references, { type: candidate.type, path: candidate.path }])
    }
    const token = `@${candidate.path}`
    const tail = value.slice(mention.end)
    const separator = tail === '' || !/^\s/.test(tail) ? ' ' : ''
    const nextValue = value.slice(0, mention.start) + token + separator + tail
    const nextCaret = mention.start + token.length + separator.length
    onChange(nextValue)
    setDismissed(true)
    requestAnimationFrame(() => {
      const textarea = input.current
      textarea?.focus()
      textarea?.setSelectionRange(nextCaret, nextCaret)
      setCaret(nextCaret)
    })
  }
  const { models, loading, error, retry } = useModelLabels()
  const permission = permissionOptions.find(option => option.value === permissionMode)
  const openReferences = () => {
    const text = value + (value && !/\s$/.test(value) ? ' @' : '@')
    onChange(text)
    setDismissed(false)
    setCaret(text.length)
    requestAnimationFrame(() => {
      input.current?.focus()
      input.current?.setSelectionRange(text.length, text.length)
      setCaret(text.length)
    })
  }
  return (
    <div className="compose-box">
      <ComposerPrimitive.Root className="writer" aria-label="消息编辑器" onSubmit={event => { if (disabled || streaming) event.preventDefault() }}>
        {error && <Alert type="error" title={error} action={<Button size="small" onClick={retry}>重试</Button>} />}
        {references.length > 0 && <div className="chat-reference-chips" aria-label="已选择的引用">
          {references.map(reference => <Tag key={`${reference.type}:${reference.path}`} closable onClose={() => onReferencesChange(references.filter(item => !(item.type === reference.type && item.path === reference.path)))} icon={reference.type === 'directory' ? <FolderOpenIcon aria-hidden /> : <FileTextIcon aria-hidden />}>
            {reference.type === 'directory' ? '目录 · ' : ''}{reference.path}
          </Tag>)}
        </div>}
        {onSkillSelectionsChange && <SkillSelectionTags selected={skillSelections} rejected={skillSelectionRejected} disabled={disabled || streaming} onChange={onSkillSelectionsChange} />}
        {mention && <div className="chat-mention-popover" ref={mentionPopover}>
          <div className="chat-mention-heading"><span>引用项目文件或目录</span><span>↑↓ 选择 · Enter 插入或加载 · Esc 关闭</span></div>
          {filesLoading ? <div className="chat-mention-empty" role="status">正在搜索文件…</div> : !candidates.length ? !filesError && <div className="chat-mention-empty" role="status">没有匹配文件，试试文件名或相对路径</div> : <div role="listbox" id="project-file-mentions" aria-label="项目文件">
            {candidates.map((candidate, index) => <button type="button" role="option" aria-selected={selectedIndex === index} id={`file-mention-${index}`} tabIndex={-1} key={`${candidate.type}:${candidate.path}`} onMouseDown={event => event.preventDefault()} onClick={() => chooseReference(candidate)} className={selectedIndex === index ? 'selected' : ''}>{candidate.type === 'directory' ? <FolderOpenIcon aria-hidden /> : <FileTextIcon aria-hidden />}<span>{candidate.path === '.' && candidate.type === 'directory' ? '项目根目录' : candidate.path}</span></button>)}
          </div>}
          {filesError && <div className="chat-mention-empty" role="alert">{filesError}</div>}
          {nextCursor && !filesLoading && <Button id="mention-load-more" type="text" size="small" loading={loadingMore} disabled={loadingMore} className={selectedIndex === candidates.length ? 'selected' : ''} onMouseDown={event => event.preventDefault()} onClick={loadMore} onBlur={event => { if (!retainsMentionFocus(event.relatedTarget)) setDismissed(true) }}>加载更多</Button>}
          {scanIncomplete && !filesLoading && <div className="chat-mention-footer">扫描未完成，请输入更具体的路径</div>}
          {truncated && !scanIncomplete && !nextCursor && !filesLoading && <div className="chat-mention-footer">结果已限制，请输入更具体的路径</div>}
        </div>}
        <div className="chat-composer-input-area">
          <ComposerPrimitive.Input
            ref={input}
            aria-controls={mention ? 'project-file-mentions' : undefined}
            aria-expanded={!!mention}
            aria-activedescendant={mention && choices ? selectedIndex === candidates.length ? 'mention-load-more' : `file-mention-${selectedIndex}` : undefined}
            aria-label="对话消息"
            className="chat-composer-input"
            placeholder={placeholder ?? (projectId ? '描述任务，输入 @ 引用项目文件或目录…' : '输入问题，与 Kaguya 对话…')}
            value={value}
            onChange={event => {
              const nextValue = event.target.value
              onChange(nextValue)
              const retained = references.filter(reference => nextValue.includes(`@${reference.path}`))
              if (retained.length !== references.length) onReferencesChange(retained)
              setCaret(event.target.selectionStart)
              setDismissed(false)
            }}
            onSelect={event => setCaret(event.currentTarget.selectionStart)}
            onBlur={event => { if (!retainsMentionFocus(event.relatedTarget)) setDismissed(true) }}
            minRows={2}
            maxRows={7}
            disabled={disabled}
            submitMode="none"
            cancelOnEscape={false}
            onKeyDown={event => {
              // WebKit 可能先触发 compositionend，确认上屏的按键仍标记为 229。
              if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return
              if (mention) {
                if (event.key === 'Escape') { event.preventDefault(); setDismissed(true); return }
                if ((event.key === 'ArrowDown' || event.key === 'ArrowUp') && choices) {
                  event.preventDefault()
                  const next = (selectedIndex + (event.key === 'ArrowDown' ? 1 : -1) + choices) % choices
                  setSelected(next)
                  document.getElementById(next === candidates.length ? 'mention-load-more' : `file-mention-${next}`)?.scrollIntoView({ block: 'nearest' })
                  return
                }
                if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); if (selectedIndex === candidates.length && nextCursor) loadMore(); else if (candidates[selectedIndex]) chooseReference(candidates[selectedIndex]); return }
              }
              if (disabled || streaming) return
              if (event.key === 'Enter' && !event.shiftKey) {
                event.preventDefault()
                runtime.composer.send()
              }
            }}
          />
        </div>
        {models.find(m => modelId ? m.value === modelId : m.is_default)?.provider_type === 'chatgpt' &&
          <div className="chat-muted px-2">使用 ChatGPT 套餐 · <ManageUsage /></div>}
        <div className="writerTools">
          {projectId && <GlassButton title="引用项目文件" aria-label="引用项目文件" disabled={disabled || streaming}
            size="lg" className="w-12 px-0!" tint={0.7} icon={<PlusIcon weight="bold" />} onClick={openReferences} />}
          <GlassMenu tempo="quick">
            <GlassMenuTrigger className="px-3! permission chat-access-mode" aria-label="会话权限模式" title={permission?.title} disabled={streaming || disabled}>
              {permissionMode === 'full_access' ? <ShieldCheckIcon weight="duotone" color="var(--gold)" /> : <ShieldIcon />}
              <span className="perm-text">{permission?.label}</span><CaretDownIcon className="perm-text" />
            </GlassMenuTrigger>
            <GlassMenuContent side="top" align="start">
              {permissionOptions.map(option => <GlassMenuItem key={option.value} onSelect={() => onPermissionChange(option.value)}>
                <div className="permission-choice">{option.label}<small>{option.title}</small></div>
                {permissionMode === option.value && <CheckIcon className="ml-auto" />}
              </GlassMenuItem>)}
            </GlassMenuContent>
          </GlassMenu>
          <div className="push" />
          {!conversationId && !streaming && <ContextProgress />}
          {onSkillSelectionsChange && <SkillPicker key={conversationId ?? projectId ?? 'ordinary'} projectId={projectId}
            conversationId={conversationId} selected={skillSelections} disabled={disabled || streaming} onChange={onSkillSelectionsChange} />}
          <ChatModelPicker value={modelId} onChange={onModelChange} disabled={streaming || disabled} loading={loading} models={models} />
          {streaming ? (
            <ComposerPrimitive.Cancel className="chat-stop" title="停止生成"><StopIcon aria-hidden /> 停止</ComposerPrimitive.Cancel>
          ) : (
            <Tooltip title="Enter 发送，Shift + Enter 换行。AI 内容可能有误，请核实重要信息。">
              <span><ComposerPrimitive.Send asChild disabled={!value.trim() || disabled}>
                <GlassButton aria-label="发送消息" material="tinted" size="lg" className="w-12 px-0! bg-[var(--action)] text-[var(--onAction)]"
                  icon={<ArrowUpIcon aria-hidden />} />
              </ComposerPrimitive.Send></span>
            </Tooltip>
          )}
        </div>
      </ComposerPrimitive.Root>
    </div>
  )
}
