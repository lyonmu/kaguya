// Lunar UI 的颜色单一来源：Ant Design、CSS 与图表共用，不改变用户的主题偏好。
export const lunarPalettes = {
  light: {
    canvas: '#faf9f3', panel: '#f2f1eb', rail: '#f2f1eb',
    surface: '#fffefa', elevated: '#ffffff', hover: '#f2f1eb', selected: '#e1e6f0',
    border: '#e3e2dc', borderSoft: '#e9e8e1', borderStrong: '#cacbc7',
    text: '#242733', textMuted: '#646975', textSubtle: '#646975',
    primary: '#445888', onPrimary: '#ffffff', context: '#176f80', contextSoft: '#eaf5f7',
    success: '#247547', successSoft: '#e9f2ec', warning: '#875811', warningSoft: '#faf4e9',
    danger: '#b62e44', dangerSoft: '#f7ebed',
    commandBase: '#f8faff', commandColor: '#dce8fc', commandTint: '#f1f5ff',
    glassAction: '#435681', glassModel: '#e9eef9', composerWash: '#edf1fa',
    shadow: '0 4px 16px rgb(11 14 20 / 4%)', shadowElevated: '0 12px 36px rgb(11 14 20 / 12%)',
  },
  dark: {
    canvas: '#0e1420', panel: '#111927', rail: '#111927',
    surface: '#192232', elevated: '#1e293b', hover: '#202c40', selected: '#23324c',
    border: '#303b50', borderSoft: '#253045', borderStrong: '#434d64',
    text: '#e9edf6', textMuted: '#9faabf', textSubtle: '#9faabf',
    primary: '#b2c6f3', onPrimary: '#142039', context: '#68d5e8', contextSoft: '#142830',
    success: '#63c995', successSoft: '#1c3026', warning: '#e8b86a', warningSoft: '#2a241b',
    danger: '#ff6b7a', dangerSoft: '#35212a',
    commandBase: '#202638', commandColor: '#2c3d63', commandTint: '#253149',
    glassAction: '#455d99', glassModel: '#2a364e', composerWash: '#20283b',
    shadow: '0 4px 16px rgb(0 0 0 / 8%)', shadowElevated: '0 12px 36px rgb(0 0 0 / 24%)',
  },
} as const

export const lunarTypography = {
  ui: '-apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Segoe UI", sans-serif',
  mono: '"SFMono-Regular", "SF Mono", Menlo, Monaco, Consolas, monospace',
}

export const lunarChartColors = {
  light: { activity: ['#d1dbee', '#afc1e5', '#8199ca', '#425f9d'], reasoning: '#887899', cached: '#5c969e' },
  dark: { activity: ['#303e59', '#445c83', '#6580b0', '#adc4ec'], reasoning: '#b7a1d5', cached: '#7ab2b5' },
}

export function applyLunarPalette(mode: keyof typeof lunarPalettes, root: HTMLElement) {
  for (const [name, value] of Object.entries(lunarPalettes[mode])) {
    root.style.setProperty(`--k-${name.replace(/[A-Z]/g, letter => `-${letter.toLowerCase()}`)}`, value)
  }
}
