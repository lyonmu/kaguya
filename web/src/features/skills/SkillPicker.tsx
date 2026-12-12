import { GlassPopover, GlassPopoverTrigger, GlassPopoverContent, GlassPopoverTitle, GlassPopoverClose } from '../../components/liquid-glass/glass-popover'
import { SquaresFourIcon } from '@phosphor-icons/react'
import { useState } from 'react'
import { Alert, Button, Checkbox, Empty, Skeleton, Tag } from 'antd'
import { skillSourceLabels } from './types'
import type { SkillCandidate } from './types'
import { useSkillCandidates } from './useSkills'

import { toggleConversationSkill } from './api'

export function SkillPicker({ projectId, conversationId, selected, disabled, onChange }: {
  projectId?: string
  conversationId?: string
  selected: SkillCandidate[]
  disabled: boolean
  onChange: (items: SkillCandidate[]) => void
}) {
  const [open, setOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [failure, setFailure] = useState('')
  const visible = open && !disabled
  const { result, error, refresh } = useSkillCandidates(visible, projectId, conversationId)
  const chosen = new Set(selected.map(item => item.id))
  async function toggle(item: SkillCandidate, enabled: boolean) {
    if (!conversationId) {
      onChange(enabled ? selected.filter(value => value.id !== item.id) : [...selected, item])
      return
    }
    if (saving || result?.revision === undefined) return
    setSaving(true)
    setFailure('')
    try {
      await toggleConversationSkill(conversationId, item.id, !enabled, result.revision)
    } catch (err) {
      setFailure(err instanceof Error ? err.message : '更新失败')
    } finally {
      setSaving(false)
      refresh()
    }
  }
  const content = <div className="w-[290px] max-w-[75vw]">
    <p className="text-xs text-k-text-muted">默认按需加载，取消勾选仅影响当前会话。</p>
    {failure && <Alert type="error" title={failure} />}
    {error ? <Alert type="error" title={error} action={<Button size="small" onClick={refresh}>重试</Button>} /> : !result ? <Skeleton active paragraph={{ rows: 2 }} /> : <>
      {result.diagnostics.map(item => <Alert key={item.root} type="warning" title={`${item.root} · ${item.message}`} className="mb-2" />)}
      {result.items.length === 0 ? <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无已启用的 Skill" /> :
        <ul className="m-0 max-h-[min(36dvh,300px)] list-none overflow-auto p-0">
          {result.items.map(item => <li key={item.id} className="py-1">
            <Checkbox checked={item.effective ?? !chosen.has(item.id)} disabled={saving || item.enabled === false}
              onChange={event => void toggle(item, event.target.checked)}>
              <span className="wrap-anywhere">{item.name}</span>
              <span className="ml-2 text-xs text-k-text-muted">{skillSourceLabels[item.source]}{item.enabled === false && ' · 管理页已停用'}</span>
              <div className="wrap-anywhere text-xs text-k-text-muted">{item.description}</div>
            </Checkbox>
          </li>)}
        </ul>}

    </>}
  </div>
  return <GlassPopover tempo="quick" open={visible} onOpenChange={value => {
    if (value && !disabled) refresh()
    setOpen(value && !disabled)
  }}>
    <GlassPopoverTrigger title="本会话 Skill" className="w-12 px-0! skillpick" aria-label="本会话 Skill" disabled={disabled}><SquaresFourIcon weight={selected.length ? 'fill' : 'regular'} /></GlassPopoverTrigger>
    <GlassPopoverContent className="w-84!" over="edge" side="top">
      <GlassPopoverTitle>本会话 Skill</GlassPopoverTitle>
      {content}
      <GlassPopoverClose className="bg-k-glass-action! text-k-text!">完成</GlassPopoverClose>
    </GlassPopoverContent>
  </GlassPopover>
}

export function SkillSelectionTags({ selected, rejected, disabled, onChange }: {
  selected: SkillCandidate[]
  rejected: boolean
  disabled: boolean
  onChange: (items: SkillCandidate[]) => void
}) {
  if (!selected.length) return null
  return <div className="chat-reference-chips" aria-label="本会话已关闭的 Skill">
    {selected.map(item => <Tag key={item.id} color={rejected ? 'warning' : undefined} closable={!disabled}
      onClose={event => { event.preventDefault(); onChange(selected.filter(value => value.id !== item.id)) }}>
      已关闭 {item.name} · {skillSourceLabels[item.source]}
    </Tag>)}
    {rejected && <span className="text-xs text-k-text-muted">请移除不可用的项并重新选择</span>}
  </div>
}
