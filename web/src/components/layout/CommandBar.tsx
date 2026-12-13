import { useContext } from 'react'
import { GearSixIcon } from '@phosphor-icons/react'
import { Dropdown } from 'antd'
import { colorModeItems, colorModes, type ColorModeMenuProps } from './colorModeItems'
import { GlassButton } from '../liquid-glass/glass-button'
import { CommandBarContext } from './commandBarContext'

export function CommandBar({ onNavigate }: { onNavigate: () => void }) {
  const navigation = useContext(CommandBarContext)
  if (!navigation) return null
  return <footer className="workspace-footer">
    <button aria-label="偏好与配置" onClick={() => { onNavigate(); navigation.onSettings() }}><GearSixIcon size={19} />偏好设置</button>
    <ColorModeMenu colorPreference={navigation.colorPreference} onColorPreferenceChange={navigation.onColorPreferenceChange} />
  </footer>
}

export function ColorModeMenu(props: ColorModeMenuProps) {
  const current = colorModes[props.colorPreference]
  return <Dropdown trigger={['click']} destroyOnHidden menu={{ items: colorModeItems(props) }}>
    <GlassButton material="tinted" className="w-10 px-0! bg-[var(--soft)] text-[var(--fg)]"
      aria-label="切换颜色模式" title={`切换颜色模式（当前为${current.label}）`} icon={current.icon} />
  </Dropdown>
}
