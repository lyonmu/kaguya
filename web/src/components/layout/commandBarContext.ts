import { createContext } from 'react'
import type { ColorModeMenuProps } from './colorModeItems'

export const CommandBarContext = createContext<ColorModeMenuProps & {
  isChat: boolean
  collapsed: boolean
  toggleCollapsed: () => void
  onChat: () => void
  onSettings: () => void
} | undefined>(undefined)
