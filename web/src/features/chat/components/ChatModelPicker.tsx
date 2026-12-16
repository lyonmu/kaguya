import { type CSSProperties, useMemo, useRef, useState } from 'react'
import { CaretDownIcon, CheckIcon, MagnifyingGlassIcon, XIcon } from '@phosphor-icons/react'
import { GlassPopover, GlassPopoverClose, GlassPopoverContent, GlassPopoverTitle, GlassPopoverTrigger } from '../../../components/liquid-glass/glass-popover'
import { groupModelLabels } from '../../providers/modelLabels'
import type { ModelLabelOption } from '../../providers/types'

export function ChatModelPicker({ models, value, onChange, disabled, loading }: {
  models: ModelLabelOption[]
  value: string
  onChange: (value: string) => void
  disabled: boolean
  loading: boolean
}) {
  const [query, setQuery] = useState('')
  const [providerId, setProviderId] = useState<string>()
  const searchInput = useRef<HTMLInputElement>(null)
  const defaultModel = models.find(model => model.is_default)
  const currentModel = value ? models.find(model => model.value === value) : defaultModel
  const groups = useMemo(() => groupModelLabels(models), [models])
  // 弹层从底部展开，按完整列表确定高度，搜索或切换提供商时保持输入框原位。
  const rows = groups.reduce((count, group) => Math.max(count, group.models.length), Math.max(1, groups.length))
  const filter = query.trim().toLowerCase()
  const matches = filter ? groups.map(group => ({
    ...group,
    models: group.name.toLowerCase().includes(filter) ? group.models : group.models.filter(model =>
      `${model.label} ${model.model_id ?? ''}`.toLowerCase().includes(filter)),
  })).filter(group => group.models.length) : groups
  const currentGroup = matches.find(group => group.id === (providerId ?? currentModel?.provider_id)) ?? matches[0]
  const label = currentModel?.label ?? (loading ? '正在加载模型' : value ? '模型不可用' : '未配置默认模型')

  return <GlassPopover from="top" tempo="quick" onOpenChange={open => {
    if (open) { setQuery(''); setProviderId(undefined) }
  }}>
    <GlassPopoverTrigger className="modelpick" aria-label="对话模型" aria-busy={loading} disabled={disabled || loading} title={label}>
      <span className="modeltext cut">{label}</span><CaretDownIcon className="model-caret" aria-hidden />
    </GlassPopoverTrigger>
    <GlassPopoverContent className="chat-model-picker w-[400px]" over="edge" side="top" align="end" sideOffset={8} initialFocus={() => searchInput.current}>
      <div className="chat-model-picker-header">
        <GlassPopoverTitle>对话模型</GlassPopoverTitle>
        <GlassPopoverClose className="chat-model-close" aria-label="关闭模型选择" title="关闭">
          <XIcon aria-hidden />
        </GlassPopoverClose>
      </div>
      <label className="chat-model-search">
        <MagnifyingGlassIcon aria-hidden />
        <input ref={searchInput} value={query} onChange={event => setQuery(event.target.value)} aria-label="搜索对话模型" placeholder="搜索提供商、模型名称或标识" />
      </label>
      <div className="chat-model-results" style={{ '--model-rows': rows } as CSSProperties}>
        {currentGroup ? <div className="chat-model-columns">
          <div className="chat-model-list" role="group" aria-label="提供商">
            {matches.map(group => <button type="button" key={group.id} title={group.name}
              aria-pressed={group.id === currentGroup.id} onClick={() => setProviderId(group.id)}>{group.name}</button>)}
          </div>
          <div key={currentGroup.id} className="chat-model-list" role="group" aria-label={`${currentGroup.name} 的模型`}>
            {currentGroup.models.map(model => <GlassPopoverClose key={model.value} title={model.label}
              aria-current={model.value === currentModel?.value ? 'true' : undefined}
              className="chat-model-option" onClick={event => {
                if (disabled || loading) { event.preventDefault(); return }
                onChange(model.value === defaultModel?.value ? '' : model.value)
              }}>
              <span>{model.label}</span>{model.value === currentModel?.value && <CheckIcon aria-hidden />}
            </GlassPopoverClose>)}
          </div>
        </div> : <p className="chat-muted px-1" role="status">{models.length ? '未找到模型' : '暂无可用模型'}</p>}
      </div>
    </GlassPopoverContent>
  </GlassPopover>
}
