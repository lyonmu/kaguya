import { Activity, useEffect, useState, type ReactNode, type PropsWithChildren } from 'react'
import { ArrowLeftIcon, ChatsCircleIcon, MoonIcon, SunIcon, ChartBarIcon, DatabaseIcon, ListIcon, RobotIcon, SidebarSimpleIcon, SlidersHorizontalIcon } from '@phosphor-icons/react'
import { Button, Drawer, Menu } from 'antd'
import { fetchSystemInfo } from '../../features/system-info/api'
import { MEMORY_ENABLED } from '../../app/features'
import type { ColorMode } from '../../app/colorMode'
import { GlassButton } from '../liquid-glass/glass-button'
import '../../styles/moon.css'
import './preferences.css'
import { CommandBarContext } from './commandBarContext'

const configurationMenu = (channels: boolean) => [
  { key: 'ai-providers', icon: <RobotIcon aria-hidden />, label: 'AI 配置' },
  ...(channels ? [{ key: 'message-channels', icon: <ChatsCircleIcon aria-hidden />, label: '消息渠道' }] : []),
  { key: 'system-info', icon: <SlidersHorizontalIcon aria-hidden />, label: '系统配置' },
  ...(MEMORY_ENABLED ? [{ key: 'memory', icon: <DatabaseIcon aria-hidden />, label: '长期记忆' }] : []),
  { key: 'token-usage', icon: <ChartBarIcon aria-hidden />, label: '用量分析' },
]

export type SystemPage = 'chat' | 'message-channels' | 'ai-providers' | 'system-info' | 'token-usage' | 'memory'

interface AppLayoutProps extends PropsWithChildren {
  workspace?: ReactNode
  colorMode: ColorMode
  currentPage: SystemPage
  onPageChange: (page: SystemPage) => void
  onToggleColorMode: () => void
}

export function AppLayout({ workspace, children, colorMode, currentPage, onPageChange, onToggleColorMode }: AppLayoutProps) {
  const isDark = colorMode === 'dark'
  const isChat = currentPage === 'chat'
  const [channels, setChannels] = useState(false)
  useEffect(() => {
    if (isChat) return
    const controller = new AbortController()
    void fetchSystemInfo(controller.signal).then(info => {
      if (!controller.signal.aborted) setChannels(info.channels_enabled === true)
    }).catch(() => { if (!controller.signal.aborted) setChannels(false) })
    return () => controller.abort()
  }, [isChat])
  const configurationItems = configurationMenu(channels)
  const [actionsCollapsed, setActionsCollapsed] = useState(false)
  const [systemCollapsed, setSystemCollapsed] = useState(false)
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false)

  function selectPage({ key }: { key: string }) {
    setMobileMenuOpen(false)
    onPageChange(key as SystemPage)
  }

  return <CommandBarContext.Provider value={{
    isDark, isChat, collapsed: actionsCollapsed,
    toggleCollapsed: () => setActionsCollapsed(value => !value),
    onChat: () => { setMobileMenuOpen(false); onPageChange('chat') },
    onSettings: () => onPageChange('ai-providers'),
    onToggleColorMode,
  }}>
    <div className="moon-layout">
      {/* 切换偏好设置时保留当前工作区，但暂停隐藏页面的监听和快捷键。 */}
      <Activity mode={isChat ? 'visible' : 'hidden'}>{workspace}</Activity>
      {!isChat && <div className={systemCollapsed ? 'preferences folded' : 'preferences'}>
        <aside className="preferences-sidebar">
          <div className="preferences-actions">
            <GlassButton material="tinted" className="bg-[var(--selection)] text-[var(--accent)]" icon={<ArrowLeftIcon />} iconPosition="start"
              aria-label="对话管理" title="返回对话" onClick={() => onPageChange('chat')}><span className="back-label">返回对话</span></GlassButton>
            <Button type="text" className="mobile-menu" aria-label="打开系统菜单" aria-expanded={mobileMenuOpen}
              icon={<ListIcon />} onClick={() => setMobileMenuOpen(true)} />
            <GlassButton material="tinted" className="w-10 px-0! bg-[var(--soft)] text-[var(--fg)]"
              aria-label="切换颜色模式" title={isDark ? '切换到亮色模式' : '切换到暗色模式'}
              icon={isDark ? <SunIcon /> : <MoonIcon />} onClick={onToggleColorMode} />
          </div>
          <div className="preferences-heading">
            <button onClick={() => onPageChange('ai-providers')}>偏好与配置</button>
            <Button type="text" aria-label={systemCollapsed ? '展开系统菜单' : '收起系统菜单'} aria-expanded={!systemCollapsed}
              icon={<SidebarSimpleIcon size={18} />} onClick={() => setSystemCollapsed(value => !value)} />
          </div>
          <nav aria-label="偏好与配置">
            {configurationItems.map(({ key, icon, label }) => (
              <button key={key} title={label} aria-label={label} aria-current={currentPage === key ? 'page' : undefined}
                onClick={() => selectPage({ key })}>{icon}<span>{label}</span></button>
            ))}
          </nav>
        </aside>
        <Drawer title="偏好与配置" placement="left" open={mobileMenuOpen} onClose={() => setMobileMenuOpen(false)}>
          <Menu selectedKeys={[currentPage]} items={configurationItems} onClick={selectPage} />
        </Drawer>
        <main className="preferences-content" key={currentPage}>{children}</main>
      </div>}
    </div>
  </CommandBarContext.Provider>
}
