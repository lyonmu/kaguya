import { useContext } from 'react'
import { GearSixIcon, MoonIcon, SunIcon } from '@phosphor-icons/react'
import { GlassButton } from '../liquid-glass/glass-button'
import { CommandBarContext } from './commandBarContext'

export function CommandBar({ onNavigate }: { onNavigate: () => void }) {
  const navigation = useContext(CommandBarContext)
  if (!navigation) return null
  return <footer className="workspace-footer">
    <button aria-label="偏好与配置" onClick={() => { onNavigate(); navigation.onSettings() }}><GearSixIcon size={19} />偏好设置</button>
    <GlassButton material="tinted" className="w-10 px-0! bg-[var(--soft)] text-[var(--fg)]"
      aria-label="切换颜色模式" title={navigation.isDark ? '切换到亮色模式' : '切换到暗色模式'}
      icon={navigation.isDark ? <SunIcon /> : <MoonIcon />} onClick={navigation.onToggleColorMode} />
  </footer>
}
