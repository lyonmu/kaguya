import { CheckIcon, DesktopIcon, MoonIcon, SunIcon } from '@phosphor-icons/react'
import type { ColorPreference } from '../../app/colorMode'

export interface ColorModeMenuProps {
  colorPreference: ColorPreference
  onColorPreferenceChange: (preference: ColorPreference) => void
}

export const colorModes = {
  system: { label: '跟随系统', icon: <DesktopIcon aria-hidden /> },
  light: { label: '明亮模式', icon: <SunIcon aria-hidden /> },
  dark: { label: '暗黑模式', icon: <MoonIcon aria-hidden /> },
}

export function colorModeItems({ colorPreference, onColorPreferenceChange }: ColorModeMenuProps) {
  return (Object.keys(colorModes) as ColorPreference[]).map(mode => ({
    key: `theme-${mode}`,
    ...colorModes[mode],
    'aria-current': mode === colorPreference,
    extra: mode === colorPreference ? <CheckIcon aria-hidden weight="bold" /> : null,
    onClick: () => onColorPreferenceChange(mode),
  }))
}
