/// <reference types="node" />
import { installDesktopFixture } from '../../test/desktop'
import { after, afterEach, it } from 'node:test'
import assert from 'node:assert/strict'
import { Window } from 'happy-dom'
import type { SkillItem } from '../../features/skills/types'

installDesktopFixture()

const dom = new Window({ url: 'http://localhost' })
const globals = {
  window: dom, document: dom.document, navigator: dom.navigator,
  HTMLElement: dom.HTMLElement, Element: dom.Element, Node: dom.Node,
  HTMLFieldSetElement: dom.HTMLFieldSetElement, HTMLButtonElement: dom.HTMLButtonElement,
  SVGElement: dom.SVGElement, ShadowRoot: dom.ShadowRoot,
  MutationObserver: dom.MutationObserver, ResizeObserver: dom.ResizeObserver,
  getComputedStyle: dom.getComputedStyle.bind(dom), IS_REACT_ACT_ENVIRONMENT: true,
}
const previous = new Map(Object.keys(globals).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)]))
for (const [key, value] of Object.entries(globals)) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value })
const { render, fireEvent, cleanup, waitFor, act, within } = await import('@testing-library/react')
const { App } = await import('antd')
const { SkillManagementPanel } = await import('./SkillManagementPanel')
const originalFetch = globalThis.fetch
const response = (data: unknown) => Response.json({ code: 100000, data })
afterEach(async () => {
  cleanup()
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)) })
  globalThis.fetch = originalFetch
})
after(async () => {
  await dom.happyDOM.close()
  for (const [key, descriptor] of previous) {
    if (descriptor) Object.defineProperty(globalThis, key, descriptor)
    else Reflect.deleteProperty(globalThis, key)
  }
})

it('separates the two global sources and applies changes after server confirmation', async () => {
  let user: SkillItem | undefined = { id: 'u', name: 'personal-review', description: '用户包', source: 'user', relative_dir: 'personal-review', enabled: false, status: 'disabled', can_delete: true }
  const shared: SkillItem = { id: 's', name: 'shared-review', description: '共享包', source: 'shared', relative_dir: 'shared-review', enabled: true, status: 'active', can_delete: false }
  const revision = 'b'.repeat(64)
  globalThis.fetch = (async (url, options) => {
    const path = new URL(String(url), 'http://localhost').pathname
    if (path.endsWith('/skills')) return response({ items: user ? [user, shared] : [shared], diagnostics: [] })
    if (path.endsWith('/state')) {
      assert.equal(JSON.parse(String(options?.body)).enabled, true)
      user = { ...user!, enabled: true, status: 'active' }
      return response(user)
    }
    if (options?.method === 'DELETE') {
      assert.equal(new Headers(options.headers).get('If-Match'), `"${revision}"`)
      user = undefined
      return response({ removed: true })
    }
    return response({ ...user, revision, document: '# Skill 正文' })
  }) as typeof fetch

  const view = render(<App><SkillManagementPanel /></App>)
  const userGroup = within(await view.findByRole('region', { name: '用户目录' }))
  const sharedGroup = within(view.getByRole('region', { name: '全局共享' }))
  assert.ok(userGroup.getByText('~/.kaguya/skills/'))
  assert.ok(sharedGroup.getByText('~/.agents/skills/'))
  assert.equal(sharedGroup.getByRole('switch').getAttribute('aria-checked'), 'true')
  assert.equal(userGroup.getByRole('switch').getAttribute('aria-checked'), 'false')
  assert.equal(sharedGroup.queryByRole('button', { name: '删除' }), null)
  assert.ok(sharedGroup.getByRole('button', { name: '复制' }))
  fireEvent.click(await userGroup.findByRole('switch', { name: /personal-review/ }))
  await waitFor(() => assert.equal(userGroup.getByRole('switch').getAttribute('aria-checked'), 'true'))
  fireEvent.click(userGroup.getByRole('button', { name: 'personal-review' }))
  const preview = await view.findByRole('dialog', { name: 'personal-review' })
  assert.ok(await within(preview).findByText('# Skill 正文'))
  fireEvent.click(within(preview).getByRole('button', { name: 'Close' }))
  fireEvent.click(userGroup.getByRole('button', { name: /^删\s*除$/ }))
  const confirmation = await view.findByRole('dialog', { name: '删除 personal-review？' })
  await within(confirmation).findByText(/移除这个目录/)
  fireEvent.click(within(confirmation).getByRole('button', { name: /^删\s*除$/ }))
  await waitFor(() => assert.equal(userGroup.queryByText('personal-review'), null))
  assert.ok(sharedGroup.getByRole('button', { name: 'shared-review' }))
})
