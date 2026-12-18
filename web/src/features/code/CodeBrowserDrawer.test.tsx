/// <reference types="node" />
import { installDesktopFixture } from '../../test/desktop'
import { after, afterEach, it } from 'node:test'
import assert from 'node:assert/strict'
import { Window } from 'happy-dom'

installDesktopFixture()

const dom = new Window({
  url: 'http://localhost',
  settings: {
    // 仅在当前测试窗口模拟 diff 视图库使用的 2D 文本测量。
    canvasAdapter: {
      getContext: (_caller, kind) => kind === '2d' ? { font: '', measureText: (text: string) => ({ width: text.length * 7 }) } as never : null,
      toDataURL: () => '',
      toBlob: (_caller, callback) => callback(null),
    },
  },
})
const globals = {
  window: dom, document: dom.document, navigator: dom.navigator,
  HTMLElement: dom.HTMLElement, Element: dom.Element, Node: dom.Node,
  SVGElement: dom.SVGElement, ShadowRoot: dom.ShadowRoot,
  MutationObserver: dom.MutationObserver, ResizeObserver: dom.ResizeObserver,
  PointerEvent: dom.PointerEvent,
  cancelAnimationFrame: dom.cancelAnimationFrame.bind(dom),
  getComputedStyle: dom.getComputedStyle.bind(dom),
  requestAnimationFrame: dom.requestAnimationFrame.bind(dom),
  IS_REACT_ACT_ENVIRONMENT: true,
}
const previous = new Map(Object.keys(globals).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)]))
for (const [key, value] of Object.entries(globals)) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value })
const { render, fireEvent, cleanup, waitFor, act, within } = await import('@testing-library/react')
const { App } = await import('antd')
const { CodeBrowserDrawer } = await import('./components/CodeBrowserDrawer')

const originalFetch = globalThis.fetch
const response = (data: unknown) => Response.json({ code: 100000, data })
const diff = 'diff --git a/main.go b/main.go\nindex 000..111 100644\n--- a/main.go\n+++ b/main.go\n@@ -1 +1,2 @@\n package main\n+// hi\n'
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

it('loads the file tree with git badges and renders diff and file views on demand', async () => {
  const requests: string[] = []
  globalThis.fetch = (async (url: string) => {
    const value = String(url)
    requests.push(value)
    if (value.includes('/tree')) return response({ name: 'repo', path: '', items: [
      { name: 'src', path: 'src', is_dir: true, size: 0, children: [{ name: 'nested.go', path: 'src/nested.go', is_dir: false, size: 10 }] },
      { name: 'main.go', path: 'main.go', is_dir: false, size: 20 },
    ], truncated: false })
    if (value.includes('/git/status')) return response({ is_git: true, branch: 'main', head: 'abc1234', files: [{ path: 'main.go', status: 'modified', staged: false, additions: 1, deletions: 0 }], truncated: false })
    if (value.includes('/git/diff')) return response({ path: 'main.go', status: 'modified', binary: false, truncated: false, diff })
    if (value.includes('/content')) return response({ path: 'main.go', size: 20, binary: false, truncated: false, content: 'package main\n' })
    return response({})
  }) as typeof fetch
  let quoted = ''
  const view = render(<App><CodeBrowserDrawer onQuote={path => { quoted = path }} open projectId="1" projectName="repo" onClose={() => {}} /></App>)
  assert.ok(view.container)
  const panel = within(document.body)
  await waitFor(() => assert.ok(panel.getByText('main.go')))
  assert.ok(panel.getByText('M'))
  // 目录默认折叠，手动展开后才渲染子节点。
  assert.equal(panel.queryByText('nested.go'), null)
  const srcNode = panel.getByText('src').closest('.ant-tree-treenode')
  assert.ok(srcNode)
  fireEvent.click(srcNode.querySelector('.ant-tree-switcher')!)
  await waitFor(() => assert.ok(panel.getByText('nested.go')))
  const label = panel.getByText('main.go')
  fireEvent.click(label.closest('.ant-tree-node-content-wrapper') ?? label)
  await waitFor(() => assert.ok(dom.document.querySelector('.code-diff')), { timeout: 4000 })
  assert.ok(requests.some(url => url.includes('/git/diff')))
  fireEvent.click(panel.getByText('文件'))
  await waitFor(() => assert.ok(dom.document.querySelector('.code-lines')), { timeout: 4000 })
  assert.ok((dom.document.querySelector('.code-line-text')?.textContent ?? '').includes('package main'))
  fireEvent.click(panel.getByRole('button', { name: '引用到对话' }))
  assert.equal(quoted, 'main.go')
  // 拖动分隔条调整文件树宽度，并把结果写入本地存储。
  const browser = dom.document.querySelector('.code-browser') as unknown as HTMLElement
  const resizer = dom.document.querySelector('.code-resizer') as unknown as HTMLElement
  assert.ok(resizer)
  assert.equal(browser.style.getPropertyValue('--code-side-width'), '292px')
  fireEvent.pointerDown(resizer, { pointerId: 1, clientX: 400 })
  fireEvent.pointerMove(resizer, { pointerId: 1, clientX: 480 })
  fireEvent.pointerUp(resizer, { pointerId: 1, clientX: 480 })
  await waitFor(() => assert.equal(browser.style.getPropertyValue('--code-side-width'), '372px'))
  assert.equal(dom.localStorage.getItem('kaguya-code-side-width'), '372')
})

it('reloads file content when the project changes without closing the drawer', async () => {
  const contentRequests: string[] = []
  globalThis.fetch = (async (url: string) => {
    const value = String(url)
    if (value.includes('/tree')) return response({ name: 'repo', path: '', items: [
      { name: 'main.go', path: 'main.go', is_dir: false, size: 20 },
    ], truncated: false })
    if (value.includes('/git/status')) return response({ is_git: false, message: '当前项目不是 Git 仓库', files: [], truncated: false })
    if (value.includes('/content')) {
      contentRequests.push(value)
      return response({ path: 'main.go', size: 20, binary: false, truncated: false, content: value.includes('/project/a/') ? 'package a\n' : 'package b\n' })
    }
    return response({})
  }) as typeof fetch
  const view = render(<App><CodeBrowserDrawer open projectId="a" projectName="a" onClose={() => {}} /></App>)
  const panel = within(document.body)
  await waitFor(() => assert.ok(panel.getByText('main.go')))
  const label = panel.getByText('main.go')
  fireEvent.click(label.closest('.ant-tree-node-content-wrapper') ?? label)
  await waitFor(() => assert.match(dom.document.querySelector('.code-line-text')?.textContent ?? '', /package a/))
  view.rerender(<App><CodeBrowserDrawer open projectId="b" projectName="b" onClose={() => {}} /></App>)
  await waitFor(() => assert.match(dom.document.querySelector('.code-line-text')?.textContent ?? '', /package b/))
  assert.ok(contentRequests.some(url => url.includes('/project/a/content')))
  assert.ok(contentRequests.some(url => url.includes('/project/b/content')))
})
