import { useCallback, useLayoutEffect, useState, useSyncExternalStore } from 'react'
import { applyLunarPalette, lunarPalettes } from './lunar'

export type ColorMode = 'light' | 'dark'
export type ColorPreference = 'system' | ColorMode

// 与 index.html 的首屏逻辑保持一致。旧版 kaguya-color-mode 仅保存明暗值，升级后默认跟随系统。
const STORAGE_KEY = 'kaguya-color-preference'

function readPreference(): ColorPreference {
  try {
    const stored = window.localStorage.getItem(STORAGE_KEY)
    if (stored === 'light' || stored === 'dark') return stored
  } catch {
    // 存储不可用时仍可在当前会话选择外观。
  }
  return 'system'
}

export function useColorMode() {
  const [colorPreference, setPreference] = useState(readPreference)
  const [media] = useState(() => window.matchMedia('(prefers-color-scheme: dark)'))
  const subscribe = useCallback((notify: () => void) => {
    media.addEventListener('change', notify)
    return () => media.removeEventListener('change', notify)
  }, [media])
  const colorMode = useSyncExternalStore(subscribe, (): ColorMode =>
    colorPreference === 'system' ? (media.matches ? 'dark' : 'light') : colorPreference,
  )

  useLayoutEffect(() => {
    const root = document.documentElement
    applyLunarPalette(colorMode, root)
    root.classList.toggle('dark', colorMode === 'dark')
    root.dataset.theme = colorMode
    root.style.colorScheme = colorMode
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute('content', lunarPalettes[colorMode].canvas)
  }, [colorMode])

  const setColorPreference = (preference: ColorPreference) => {
    setPreference(preference)
    try {
      window.localStorage.setItem(STORAGE_KEY, preference)
    } catch {
      // 存储不可用时仍允许当前会话切换主题。
    }
  }

  return { colorMode, colorPreference, setColorPreference }
}
