import { MagnifyingGlassIcon } from '@phosphor-icons/react'
import { GlassInput } from '../../../components/liquid-glass/glass-input'

export function SidebarSearch({ scope, value, onChange }: {
  scope: '对话' | '项目'
  value: string
  onChange: (value: string) => void
}) {
  const projects = scope === '项目'
  return <div className="chat-sidebar-search">
    <GlassInput className="w-full" size="lg" aria-label={projects ? '搜索项目' : '搜索对话标题前缀'}
      placeholder={projects ? '搜索项目（名称前缀）' : '搜索对话（标题前缀）'}
      start={<MagnifyingGlassIcon aria-hidden />} clearLabel="清空搜索" maxLength={200}
      value={value} onValueChange={onChange} />
  </div>
}
