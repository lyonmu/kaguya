/// <reference types="node" />
import { installDesktopFixture } from '../../test/desktop'
import { after, afterEach, it } from 'node:test'
import assert from 'node:assert/strict'
import { Window } from 'happy-dom'

installDesktopFixture()

const dom = new Window({ url: 'http://localhost' })
const globals = {
  matchMedia: dom.matchMedia.bind(dom),
  window: dom, document: dom.document, navigator: dom.navigator,
  HTMLElement: dom.HTMLElement, Element: dom.Element, Node: dom.Node,
  HTMLFieldSetElement: dom.HTMLFieldSetElement, HTMLButtonElement: dom.HTMLButtonElement,
  HTMLInputElement: dom.HTMLInputElement, HTMLFormElement: dom.HTMLFormElement,
  HTMLLabelElement: dom.HTMLLabelElement, HTMLSlotElement: dom.HTMLSlotElement, NodeFilter: dom.NodeFilter,
  Event: dom.Event, CustomEvent: dom.CustomEvent,
  HTMLBodyElement: dom.HTMLBodyElement, HTMLHtmlElement: dom.HTMLHtmlElement,
  SVGElement: dom.SVGElement, ShadowRoot: dom.ShadowRoot,
  MutationObserver: dom.MutationObserver, ResizeObserver: dom.ResizeObserver,
  cancelAnimationFrame: dom.cancelAnimationFrame.bind(dom),
  getComputedStyle: dom.getComputedStyle.bind(dom),
  requestAnimationFrame: dom.requestAnimationFrame.bind(dom),
  IS_REACT_ACT_ENVIRONMENT: true,
}
const previous = new Map(Object.keys(globals).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)]))
for (const [key, value] of Object.entries(globals)) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value })
const { render, cleanup, act } = await import('@testing-library/react')
const { App } = await import('antd')
const { WechatPanel } = await import('./WechatPanel')
const { invalidateModelLabels } = await import('../providers/useModelLabels')
const originalFetch = globalThis.fetch
const response = (data: unknown) => Response.json({ code: 100000, data })
afterEach(async () => {
  cleanup()
  invalidateModelLabels()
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

function panel(id: string, pending = 0) {
  const item = {
    binding_id: 'wechat', kind: 'wechat', revision: 1, account_hint: '***', state: 'connected',
    model_record_id: 'fixture', model_name: 'Fixture', auto_connect: true, conversation_id: id, pending_count: pending,
  }
  return <App><WechatPanel item={item} onRefresh={() => {}} onHistory={() => {}} onConfigure={() => {}} /></App>
}

function mockContext(read: (path: string) => Response | Promise<Response>) {
  globalThis.fetch = (async url => {
    const path = String(url)
    if (path.endsWith('/context')) return read(path)
    if (path.includes('/model/label')) return response([])
    return response({ items: [], page: 1, total_pages: 0 })
  }) as typeof fetch
}

it('refreshes the latest completed context and clears it on reset', async () => {
  let used = 450
  let calls = 0
  mockContext(() => {
    calls++
    return response({ conversation_id: 'one', model_name: 'Previous', context_tokens: used,
      context_window: 1000, effective_window: 900, window_ratio: 0.9, percent: used / 9 })
  })
  const view = render(panel('one'))
  await view.findByText('已用 50.0%')
  assert.ok(view.getByText('450 / 900 tokens'))
  assert.ok(view.getByText('最近完成轮次 · Previous'))
  assert.ok(view.getByText('模型窗口 1,000 × 自动压缩阈值 90%'))
  used = 720
  await act(async () => { dom.document.dispatchEvent(new dom.Event('visibilitychange')) })
  await view.findByText('已用 80.0%')
  assert.equal(calls, 2)
  view.rerender(panel(''))
  assert.ok(view.getByText(/首轮对话完成/))
  assert.equal(view.queryByText('已用 80.0%'), null)
  assert.equal(calls, 2)
})

it('keeps an unfinished first turn, unknown usage and unavailable context distinct', async () => {
  mockContext(path => {
    if (path.includes('/first/')) return Response.json({ code: 102003, message: '会话不存在或已删除' })
    if (path.includes('/unknown/')) return response({ conversation_id: 'unknown', context_tokens: null, percent: null, context_window: 0 })
    return response({ conversation_id: 'bad', percent: 'invalid', context_tokens: 50 })
  })
  const view = render(panel('first', 1))
  await view.findByText(/首轮对话完成/)
  for (const name of ['恢复默认 Skill', '开启新会话']) {
    assert.equal((view.getByRole('button', { name }) as HTMLButtonElement).disabled, true)
  }
  view.rerender(panel('unknown'))
  await view.findByText('模型未返回用量')
  assert.ok(view.getByText('占用比例未知'))
  assert.equal(view.queryByRole('progressbar'), null)
  view.rerender(panel('bad'))
  await view.findByText(/加载失败，将自动重试/)
})

it('polls only the latest turn for the visible WeChat preview and stops when hidden', async () => {
  const requests: URL[] = []
  const turn = { turn_index: 1, user_content: '天气', started_at: new Date().toISOString() }
  globalThis.fetch = (async url => {
    const path = new URL(String(url), 'http://localhost')
    if (path.pathname.endsWith('/turns')) {
      requests.push(path)
      const done = requests.length > 1
      return response({ items: [{ ...turn, status: done ? 'completed' : 'running', finish_reason: done ? 'stop' : '',
        blocks: [{ type: 'text', text: done ? '今天晴天' : '准备查询' }] }], page: 0, total_pages: 1 })
    }
    if (path.pathname.endsWith('/context')) return response({ conversation_id: 'one', percent: null })
    return response([])
  }) as typeof fetch
  const view = render(panel('one'))
  await view.findByText('正在处理…')
  assert.equal(view.queryByText('准备查询'), null)
  await view.findByText('今天晴天', {}, { timeout: 3000 })
  assert.equal(requests.length, 2)
  assert.ok(requests.every(url => url.searchParams.get('limit') === '1' && url.searchParams.get('compact') === 'true'))
  Object.defineProperty(dom.document, 'hidden', { configurable: true, value: true })
  try {
    await act(async () => { dom.document.dispatchEvent(new dom.Event('visibilitychange')) })
    assert.equal(requests.length, 2)
  } finally { Reflect.deleteProperty(dom.document, 'hidden') }
  await act(async () => { dom.document.dispatchEvent(new dom.Event('visibilitychange')) })
  assert.equal(requests.length, 3)
})
