/// <reference types="node" />
import { after, afterEach, it } from 'node:test'
import assert from 'node:assert/strict'
import { Window } from 'happy-dom'
import { useColorMode } from './colorMode'

const dom = new Window({ url: 'http://localhost' })
const themeColor = dom.document.createElement('meta')
themeColor.name = 'theme-color'
dom.document.head.append(themeColor)
const globals = { window: dom, document: dom.document, IS_REACT_ACT_ENVIRONMENT: true }
const previous = new Map(Object.keys(globals).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)]))
for (const [key, value] of Object.entries(globals)) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value })
const { renderHook, act, cleanup } = await import('@testing-library/react')

afterEach(() => {
  cleanup()
  dom.localStorage.clear()
  dom.happyDOM.settings.device.prefersColorScheme = 'light'
})
after(async () => {
  await dom.happyDOM.close()
  for (const [key, descriptor] of previous) {
    if (descriptor) Object.defineProperty(globalThis, key, descriptor)
    else Reflect.deleteProperty(globalThis, key)
  }
})

function changeSystem(mode: 'light' | 'dark') {
  act(() => {
    dom.happyDOM.settings.device.prefersColorScheme = mode
    // happy-dom 在 resize 时重新计算媒体查询并发送 change。
    dom.dispatchEvent(new dom.Event('resize'))
  })
}

function checkAppearance(mode: 'light' | 'dark') {
  const root = document.documentElement
  assert.equal(root.dataset.theme, mode)
  assert.equal(root.classList.contains('dark'), mode === 'dark')
  assert.equal(root.style.colorScheme, mode)
  const canvas = mode === 'dark' ? '#0e1420' : '#faf9f3'
  assert.equal(root.style.getPropertyValue('--k-canvas'), canvas)
  assert.equal(themeColor.content, canvas)
}

it('follows both system transitions after upgrading from a saved two-mode theme', () => {
  dom.localStorage.setItem('kaguya-color-mode', 'dark')
  const { result } = renderHook(useColorMode)
  assert.equal(result.current.colorPreference, 'system')
  checkAppearance('light')
  changeSystem('dark')
  checkAppearance('dark')
  changeSystem('light')
  checkAppearance('light')
})

it('persists explicit choices and immediately follows the current system on reselecting automatic mode', () => {
  const first = renderHook(useColorMode)
  act(() => first.result.current.setColorPreference('light'))
  changeSystem('dark')
  checkAppearance('light')
  first.unmount()
  const second = renderHook(useColorMode)
  assert.equal(second.result.current.colorPreference, 'light')
  checkAppearance('light')
  act(() => second.result.current.setColorPreference('dark'))
  changeSystem('light')
  checkAppearance('dark')
  act(() => second.result.current.setColorPreference('system'))
  checkAppearance('light')
  changeSystem('dark')
  checkAppearance('dark')
  second.unmount()
  const third = renderHook(useColorMode)
  assert.equal(third.result.current.colorPreference, 'system')
  checkAppearance('dark')
})
