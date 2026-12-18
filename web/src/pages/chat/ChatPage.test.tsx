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
const { render, fireEvent, cleanup, waitFor, act, within } = await import('@testing-library/react')
const { App } = await import('antd')
const { ChatPage: WorkspaceChatPage } = await import('./ChatPage')
const { ChatProvider } = await import('../../features/chat/ChatProvider')
function ChatPage() { return <ChatProvider><WorkspaceChatPage /></ChatProvider> }
const { AppLayout } = await import('../../components/layout/AppLayout')
const { invalidateModelLabels } = await import('../../features/providers/useModelLabels')
const { VirtualList } = await import('../../features/chat/components/VirtualList')
const { MessageList: RuntimeMessageList } = await import('../../features/chat/components/MessageList')
const { AssistantThread } = await import('../../features/chat/components/AssistantThread')
function MessageList(props: React.ComponentProps<typeof RuntimeMessageList>) {
  return <AssistantThread turns={props.turns} streaming={props.streaming} disabled={false} onSend={async () => {}} onStop={() => {}}><RuntimeMessageList {...props} /></AssistantThread>
}
const originalFetch = globalThis.fetch
const response = (data: unknown) => Response.json({ code: 100000, data })

function mockSavedConversations(initial: { id: string; title: string; project_id?: string }[]) {
  let items = [...initial]
  const deleted: string[] = []
  const project = { id: 'p1', name: '项目一', path: '/root/one', description: '', created_at: '' }
  globalThis.fetch = (async (url, init) => {
    const { pathname, searchParams } = new URL(String(url), 'http://localhost')
    if (pathname.endsWith('/events')) return new Response(new ReadableStream(), { headers: { 'Content-Type': 'text/event-stream' } })
    if (pathname.endsWith('/model/label') || pathname.endsWith('/approvals')) return response([])
    if (pathname.endsWith('/project/page')) return response({ items: [project], total: 1 })
    if (pathname.endsWith('/project/p1')) return response(project)
    if (pathname.endsWith('/conversation/page')) {
      const matching = items.filter(item => (item.project_id ?? null) === searchParams.get('project_id'))
      return response({ items: matching, total: matching.length })
    }
    if (pathname.endsWith('/title-snapshots')) {
      const { ids } = JSON.parse(String(init?.body)) as { ids: string[] }
      return response({
        items: items.filter(item => ids.includes(item.id)).map(item => ({ id: item.id, title: item.title, title_revision: 0, job_status: null, job_revision: 0 })),
        missing_ids: ids.filter(id => !items.some(item => item.id === id)),
      })
    }
    if (pathname.endsWith('/turns')) return response({ items: [], page: 1, total_pages: 0 })
    const id = pathname.split('/').at(-1)!
    if (init?.method === 'DELETE') {
      deleted.push(id)
      items = items.filter(item => item.id !== id)
      return response(null)
    }
    return response(items.find(item => item.id === id))
  }) as typeof fetch
  return deleted
}

afterEach(async () => {
  invalidateModelLabels()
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

it('keeps the project and unsent draft when returning from preferences', async () => {
  mockSavedConversations([])
  const layout = (page: 'chat' | 'system-info') => (
    <App><AppLayout colorPreference="light" currentPage={page} onPageChange={() => {}} onColorPreferenceChange={() => {}}
      workspace={<ChatPage />}>配置页面</AppLayout></App>
  )
  const view = render(layout('chat'))
  fireEvent.click(await view.findByRole('button', { name: 'folder-open 项目一' }))
  fireEvent.change(view.getByLabelText('对话消息'), { target: { value: '检查一个问题' } })
  view.rerender(layout('system-info'))
  assert.ok(view.getByText('配置页面'))
  fireEvent.keyDown(window, { key: 'o', shiftKey: true, metaKey: true })
  view.rerender(layout('chat'))
  assert.ok(await view.findByRole('button', { name: '切换工作区，当前为项目一' }))
  assert.equal((view.getByLabelText('对话消息') as HTMLTextAreaElement).value, '检查一个问题')
})

it('hides runtime details, toggles the conversation panel and offers model selection', async () => {
  globalThis.fetch = (async url => {
    if (String(url).includes('/model/label')) return response([
      { label: '模型 A', value: 'local-a', provider_name: '提供商 A', provider_id: 'p', model_id: 'api-a', is_default: true },
      { label: '模型 B', value: 'local-b', provider_name: '提供商 B', provider_id: 'p2', model_id: 'api-b', is_default: false },
    ])
    return response({ items: [], total: 0 })
  }) as typeof fetch
  const view = render(<App><ChatPage /></App>)
  assert.ok(view.getByTitle(/新建普通对话 +Ctrl\+Shift\+O/))
  assert.equal(view.queryByText('运行详情'), null)
  assert.ok(view.container.querySelector('.chat-sidebar'))
  fireEvent.click(view.getByLabelText('收起会话列表'))
  assert.equal(view.container.querySelector('.chat-sidebar'), null)
  fireEvent.click(view.getByLabelText('展开会话列表'))
  assert.ok(view.container.querySelector('.chat-sidebar'))
  const selector = view.getByRole('button', { name: '对话模型' })
  await waitFor(() => assert.equal(selector.textContent?.trim(), '模型 A'))
  fireEvent.click(selector)
  const dialog = within(await view.findByRole('dialog', { name: '对话模型' }))
  assert.equal(dialog.getByRole('button', { name: '模型 A' }).getAttribute('aria-current'), 'true')
  const search = dialog.getByRole('textbox', { name: '搜索对话模型' })
  fireEvent.change(search, { target: { value: 'missing' } })
  assert.ok(dialog.getByText('未找到模型'))
  assert.ok(dialog.getByRole('textbox', { name: '搜索对话模型' }) === search)
  fireEvent.change(search, { target: { value: 'api-b' } })
  assert.equal(dialog.queryByRole('button', { name: '提供商 A' }), null)
  fireEvent.click(dialog.getByRole('button', { name: '模型 B' }))
  await waitFor(() => assert.equal(selector.textContent?.trim(), '模型 B'))
  fireEvent.click(selector)
  const nextDialog = within(await view.findByRole('dialog', { name: '对话模型' }))
  const field = nextDialog.getByRole<HTMLInputElement>('textbox', { name: '搜索对话模型' })
  await waitFor(() => assert.ok(document.activeElement === field, '搜索框在弹层打开后获得焦点'))
  fireEvent.click(nextDialog.getByRole('button', { name: '关闭模型选择' }))
  await waitFor(() => assert.equal(view.queryByRole('dialog', { name: '对话模型' }), null))
  assert.equal(selector.textContent?.trim(), '模型 B')
  fireEvent.click(selector)
  const resetDialog = within(await view.findByRole('dialog', { name: '对话模型' }))
  fireEvent.click(resetDialog.getByRole('button', { name: '提供商 A' }))
  fireEvent.click(resetDialog.getByRole('button', { name: '模型 A' }))
  await waitFor(() => assert.equal(selector.textContent?.trim(), '模型 A'))
  assert.ok(view.container.querySelector('.chat-access-mode'))
})

it('shows only the ChatGPT provider name and preserves catalog order without changing the selection', async () => {
  const labels = ['GPT-6.3-Astra', 'GPT-6.2-Astra', 'GPT-6.2-Sol', 'GPT-6.1 Terra', 'GPT-6.1-Sol', 'GPT-6-Astra', 'GPT-6-Sol', 'GPT-6-Luna', 'GPT-5.6-Luna']
  globalThis.fetch = (async url => String(url).includes('/model/label')
    ? response(labels.map((label, i) => ({
      label, value: String(i + 1), model_id: label.toLowerCase().replace(' ', '-'),
      provider_type: 'chatgpt', provider_name: 'ChatGPT', provider_id: 'p', is_default: i === labels.length - 1,
    })))
    : response({ items: [], total: 0 })) as typeof fetch
  const view = render(<App><ChatPage /></App>)
  const selector = view.getByRole('button', { name: '对话模型' })
  await waitFor(() => assert.equal(selector.textContent?.trim(), 'GPT-5.6-Luna'))
  assert.equal(view.queryByText(/使用 ChatGPT 套餐|管理 ChatGPT 用量/), null)
  fireEvent.click(selector)
  const dialog = within(await view.findByRole('dialog', { name: '对话模型' }))
  assert.ok(dialog.getByRole('button', { name: 'ChatGPT' }))
  const list = within(dialog.getByRole('group', { name: 'ChatGPT 的模型' }))
  assert.deepEqual(list.getAllByRole('button').map(button => button.textContent?.trim()), labels)
  assert.equal(list.getByRole('button', { name: 'GPT-5.6-Luna' }).getAttribute('aria-current'), 'true')
  fireEvent.click(list.getByRole('button', { name: 'GPT-6.3-Astra' }))
  await waitFor(() => assert.equal(selector.textContent?.trim(), 'GPT-6.3-Astra'))
  assert.equal(view.queryByText(/使用 ChatGPT 套餐|管理 ChatGPT 用量/), null)
})

it('groups navigation with refresh and keeps it accessible after collapsing the conversation list', async () => {
  globalThis.fetch = (async url => response(String(url).includes('/model/label') ? [] : { items: [], total: 0 })) as typeof fetch
  let page = ''
  const themes: string[] = []
  const view = render(<App><AppLayout colorPreference="light" currentPage="chat" onPageChange={value => { page = value }} onColorPreferenceChange={value => themes.push(value)} workspace={<ChatPage />} /></App>)
  assert.equal(view.container.querySelector('.ant-layout-sider'), null)
  assert.equal(view.queryByLabelText('Console ready'), null)
  assert.equal(view.queryByText('K'), null)
  const commands = within(view.getByRole('toolbar', { name: '快捷操作' }))
  assert.ok(view.getByRole('button', { name: 'Kaguya · 返回对话' }))
  const logo = view.container.querySelector('.workspace-brand img')
  assert.equal(view.container.querySelector('.scenery, .veil'), null)
  const greeting = view.container.querySelector('.greeting img')
  assert.ok(logo?.getAttribute('src')?.endsWith('/assets/kaguya-144.webp'))
  assert.ok(logo?.getAttribute('srcset')?.includes('/assets/kaguya-288.webp 2x'))
  assert.equal(greeting?.getAttribute('src'), logo?.getAttribute('src'))
  assert.equal(greeting?.getAttribute('srcset'), logo?.getAttribute('srcset'))
  const more = () => commands.getByRole('button', { name: '更多会话操作' })
  fireEvent.click(view.getByLabelText('偏好与配置'))
  assert.equal(page, 'ai-providers')
  fireEvent.click(view.getByLabelText('切换颜色模式'))
  const themeMenu = within(await view.findByRole('menu'))
  assert.equal(themeMenu.getByRole('menuitem', { name: '明亮模式' }).getAttribute('aria-current'), 'true')
  assert.ok(themeMenu.getByText('跟随系统'))
  fireEvent.click(themeMenu.getByText('暗黑模式'))
  assert.deepEqual(themes, ['dark'])
  fireEvent.click(view.getByRole('button', { name: 'Kaguya · 返回对话' }))
  assert.equal(page, 'chat')
  fireEvent.click(view.getByLabelText('收起会话列表'))
  assert.equal(view.container.querySelector('.chat-sidebar'), null)
  fireEvent.click(more())
  const menu = within(await view.findByRole('menu'))
  for (const name of ['偏好与配置', '切换颜色模式', '刷新列表', '收起快捷操作']) {
    assert.ok(menu.getByRole('menuitem', { name }).querySelector('svg.ant-dropdown-menu-item-icon'), name)
  }
  assert.equal(menu.queryByRole('menuitem', { name: /山水背景/ }), null)
  fireEvent.click(menu.getByText('收起快捷操作'))
  await waitFor(() => assert.equal(view.queryAllByRole('menu').length, 0))
  fireEvent.click(more())
  assert.ok((await view.findByRole('menuitem', { name: '展开快捷操作' })).querySelector('svg.ant-dropdown-menu-item-icon'))
  fireEvent.click(view.getByText('展开快捷操作'))
  await waitFor(() => assert.equal(view.queryAllByRole('menu').length, 0))
  fireEvent.click(more())
  assert.ok(await view.findByText('收起快捷操作'))
  assert.ok(view.getByText('刷新列表'))
})

it('keeps the sidebar switch above both search fields and separates their filters', async () => {
  mockSavedConversations([])
  const view = render(<App><ChatPage /></App>)
  assert.ok(view.getByRole('radio', { name: '全部', checked: true }))
  fireEvent.click(view.getByRole('radio', { name: '对话' }))
  const header = view.container.querySelector('.chat-sidebar-head')!
  const checkSearch = (label: string) => {
    const field = view.getByRole('textbox', { name: label }) as HTMLInputElement
    assert.ok(header.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING)
    assert.equal(field.value, '')
    return field
  }
  fireEvent.input(checkSearch('搜索对话标题前缀'), { target: { value: '标题' } })
  fireEvent.click(view.getByRole('radio', { name: '项目' }))
  fireEvent.input(checkSearch('搜索项目'), { target: { value: '示例' } })
  fireEvent.click(view.getByRole('radio', { name: '对话' }))
  checkSearch('搜索对话标题前缀')
})

it('refreshes the visible project list from the toolbar and explains the disabled composer', async () => {
  const project = { id: 'p1', name: '示例项目', path: '/root/demo', description: '', created_at: '' }
  const projectRequests: string[] = []
  globalThis.fetch = (async url => {
    const { pathname, searchParams } = new URL(String(url), 'http://localhost')
    if (pathname.endsWith('/project/page')) {
      const keyword = searchParams.get('keyword') ?? ''
      projectRequests.push(keyword)
      const items = [{ ...project, name: projectRequests.length > 2 ? '示例项目已更新' : project.name }]
      return response({ items, total: items.length })
    }
    if (pathname.endsWith('/model/label') || pathname.endsWith('/approvals')) return response([])
    return response({ items: [], total: 0 })
  }) as typeof fetch
  const view = render(<App><ChatPage /></App>)
  fireEvent.click(view.getByRole('radio', { name: '项目' }))
  assert.ok(view.getByPlaceholderText('选择一个项目以开始对话').hasAttribute('disabled'))
  await view.findByText('示例项目')
  const search = view.getByRole('textbox', { name: '搜索项目' })
  fireEvent.input(search, { target: { value: '示例' } })
  await view.findByText('示例项目')
  fireEvent.click(view.getByRole('button', { name: '刷新项目列表' }))
  fireEvent.click(await view.findByText('示例项目已更新'))
  assert.deepEqual(projectRequests, ['', '示例', '示例'])
  assert.equal(view.getByPlaceholderText('描述任务，输入 @ 引用项目文件或目录…').hasAttribute('disabled'), false)
})

it('opens the next saved conversation after deleting the current one and falls back at the end', async () => {
  const deleted = mockSavedConversations([
    { id: '101', title: '第一条' }, { id: '102', title: '第二条' }, { id: '103', title: '第三条' },
  ])
  const view = render(<App><ChatPage /></App>)
  fireEvent.click(await view.findByRole('button', { name: '第二条 默认模型' }))
  await view.findByRole('heading', { name: '第二条' })
  const removeCurrent = async (next: string) => {
    const actions = view.getByLabelText('更多会话操作')
    await waitFor(() => assert.equal(actions.hasAttribute('disabled'), false))
    fireEvent.mouseEnter(actions)
    fireEvent.click(await view.findByRole('menuitem', { name: /删除对话/ }))
    fireEvent.mouseLeave(actions)
    const confirm = { name: /^删\s*除$/ }
    fireEvent.click(await view.findByRole('button', confirm))
    await waitFor(() => assert.equal(view.queryByRole('button', confirm), null))
    await view.findByRole('heading', { name: next })
    assert.equal(view.queryByText('会话已删除或不可用'), null)
  }
  await removeCurrent('第三条')
  assert.equal(view.container.querySelector('.chat-session-list .active .chat-session-title')?.textContent, '第三条')
  await removeCurrent('第一条')
  await removeCurrent('今天想做些什么？')
  assert.deepEqual(deleted, ['102', '103', '101'])
  assert.equal(view.container.querySelector('.chat-session-list .active'), null)
})

it('deletes an inactive ordinary conversation from its row without switching the active conversation', async () => {
  const deleted = mockSavedConversations([
    { id: '101', title: '当前会话' }, { id: '102', title: '待删会话' },
  ])
  const view = render(<App><ChatPage /></App>)
  fireEvent.click(await view.findByRole('button', { name: '当前会话 默认模型' }))
  await view.findByRole('heading', { name: '当前会话' })
  fireEvent.click(view.getByRole('button', { name: '待删会话 会话操作' }))
  fireEvent.click(await view.findByRole('menuitem', { name: /删除对话/ }))
  assert.deepEqual(deleted, [])
  assert.ok(view.getByRole('heading', { name: '当前会话' }))
  const confirm = await view.findByRole('button', { name: /^删\s*除$/ })
  await act(async () => { fireEvent.click(confirm) })
  await waitFor(() => assert.equal(view.container.querySelector('.chat-session-list [aria-label="待删会话 会话操作"]'), null))
  assert.deepEqual(deleted, ['102'])
  assert.equal(view.container.querySelector('.chat-session-list .active .chat-session-title')?.textContent, '当前会话')
})

it('deletes the active conversation from a project row and opens the next conversation in that project', async () => {
  const deleted = mockSavedConversations([
    { id: '201', title: '项目会话甲', project_id: 'p1' },
    { id: '202', title: '项目会话乙', project_id: 'p1' },
    { id: '101', title: '普通会话' },
  ])
  const view = render(<App><ChatPage /></App>)
  fireEvent.click(view.getByRole('radio', { name: '项目' }))
  fireEvent.click(await view.findByRole('button', { name: '展开项目 项目一' }))
  fireEvent.click(await view.findByRole('button', { name: '项目会话甲' }))
  await view.findByRole('heading', { name: '项目会话甲' })
  fireEvent.click(view.getByRole('button', { name: '项目会话甲 会话操作' }))
  fireEvent.click(await view.findByRole('menuitem', { name: /删除对话/ }))
  fireEvent.click(await view.findByRole('button', { name: /^删\s*除$/ }))
  await view.findByRole('heading', { name: '项目会话乙' })
  assert.deepEqual(deleted, ['201'])
  assert.equal(view.container.querySelector('.project-conversation.active')?.textContent, '项目会话乙')
  assert.equal(view.queryByText('会话已删除或不可用'), null)
})

it('only offers the code browser for project conversations', async () => {
  mockSavedConversations([
    { id: '101', title: '普通会话' },
    { id: '201', title: '项目会话', project_id: 'p1' },
  ])
  const view = render(<App><ChatPage /></App>)
  const openMenu = async () => {
    const actions = view.getByLabelText('更多会话操作')
    await waitFor(() => assert.equal(actions.hasAttribute('disabled'), false))
    fireEvent.mouseEnter(actions)
    return within(await view.findByRole('menu'))
  }
  fireEvent.click(await view.findByRole('button', { name: '普通会话 默认模型' }))
  await view.findByRole('heading', { name: '普通会话' })
  assert.equal(view.queryByLabelText('查看代码与改动'), null)
  assert.equal((await openMenu()).queryByRole('menuitem', { name: /查看代码与改动/ }), null)
  fireEvent.mouseLeave(view.getByLabelText('更多会话操作'))

  fireEvent.click(view.getByRole('radio', { name: '项目' }))
  fireEvent.click(await view.findByRole('button', { name: '展开项目 项目一' }))
  fireEvent.click(await view.findByRole('button', { name: '项目会话' }))
  await view.findByRole('heading', { name: '项目会话' })
  assert.ok(view.getByLabelText('查看代码与改动'))
  assert.ok((await openMenu()).getByRole('menuitem', { name: /查看代码与改动/ }))
})

it('virtualizes long lists and updates the visible window on scroll', () => {
  const original = dom.HTMLElement.prototype.getBoundingClientRect
  dom.HTMLElement.prototype.getBoundingClientRect = () => new dom.DOMRect(0, 0, 500, 100)
  try {
    const view = render(<VirtualList items={Array.from({ length: 1000 }, (_, index) => index)} itemKey={item => item} estimate={100} renderItem={item => <span data-testid="row">{item}</span>} />)
    assert.ok(view.getAllByTestId('row').length < 20)
    const viewport = view.container.firstElementChild!
    Object.defineProperty(viewport, 'clientHeight', { value: 500, configurable: true })
    fireEvent.scroll(viewport, { target: { scrollTop: 5000 } })
    assert.ok(view.getAllByTestId('row').length < 20)
    assert.ok(view.getByText('50'))
    assert.equal(view.queryByText('0'), null)
  } finally { dom.HTMLElement.prototype.getBoundingClientRect = original }
})

it('reveals a selected conversation outside the virtual window and supports repeated jumps', () => {
  const original = dom.HTMLElement.prototype.getBoundingClientRect
  dom.HTMLElement.prototype.getBoundingClientRect = () => new dom.DOMRect(0, 0, 500, 100)
  try {
    const props = { items: Array.from({ length: 1000 }, (_, index) => index), itemKey: (item: number) => item, estimate: 100, renderItem: (item: number) => <span data-testid="row">{item}</span> }
    const view = render(<VirtualList {...props} />)
    const viewport = view.container.firstElementChild!
    Object.defineProperty(viewport, 'clientHeight', { value: 500, configurable: true })
    view.rerender(<VirtualList {...props} reveal={{ key: 800, request: {} }} />)
    assert.ok(view.getByText('800'))
    assert.ok(view.getAllByTestId('row').length < 20)
    fireEvent.scroll(viewport, { target: { scrollTop: 0 } })
    assert.equal(view.queryByText('800'), null)
    view.rerender(<VirtualList {...props} reveal={{ key: 800, request: {} }} />)
    assert.ok(view.getByText('800'))
  } finally { dom.HTMLElement.prototype.getBoundingClientRect = original }
})

it('links recent running sessions to their project or ordinary list without cancelling streams', async () => {
  const project = { id: 'p1', name: '项目一', path: '/root/one', description: '', created_at: '' }
  let hideProject = false
  let delayProject = false
  let resolveProject: ((value: Response) => void) | undefined
  const streams: Array<{ signal: AbortSignal; start: () => void }> = []
  globalThis.fetch = (async (url, init) => {
    const parsed = new URL(String(url), 'http://localhost')
    const path = parsed.pathname
    if (path.endsWith('/sse')) {
      const index = streams.length + 1
      const signal = init!.signal as AbortSignal
      return new Response(new ReadableStream({ start(controller) {
        streams.push({ signal, start() {
          controller.enqueue(new TextEncoder().encode(`data: ${JSON.stringify({ code: 100000, data: { chat: { id: `c${index}`, flag: 'start' } } })}\n\n`))
        } })
        signal.addEventListener('abort', () => controller.error(new DOMException('Aborted', 'AbortError')))
      } }), { headers: { 'Content-Type': 'text/event-stream' } })
    }
    if (path.endsWith('/project/page')) return response({ items: hideProject ? [] : [project], total: hideProject ? 0 : 1 })
    if (path.endsWith('/project/p1')) {
      if (delayProject) return new Promise<Response>(resolve => { resolveProject = resolve })
      return response(project)
    }
    if (path.includes('/model/label')) return response([])
    return response({ items: [], total: 0 })
  }) as typeof fetch
  const view = render(<App><ChatPage /></App>)
  fireEvent.click(view.getByRole('radio', { name: '项目' }))
  fireEvent.click(await view.findByRole('button', { name: 'folder-open 项目一' }))
  fireEvent.change(view.getByLabelText('对话消息'), { target: { value: '项目任务' } })
  fireEvent.click(view.getByLabelText('发送消息'))
  await waitFor(() => assert.equal(streams.length, 1))
  fireEvent.click(view.getByRole('radio', { name: '对话' }))
  fireEvent.change(view.getByLabelText('对话消息'), { target: { value: '普通任务' } })
  fireEvent.click(view.getByLabelText('发送消息'))
  await waitFor(() => assert.equal(streams.length, 2))
  hideProject = true
  fireEvent.click(view.getByRole('button', { name: '◌ 项目任务 正在运行 · 项目' }))
  await waitFor(() => assert.ok(view.container.querySelector('.project-group-name.selected')))
  assert.equal(view.getByRole('radio', { name: '项目' }).getAttribute('aria-checked'), 'true')
  assert.equal(view.container.querySelector('.project-conversation.active')?.textContent, '项目任务')
  await act(async () => { streams[0].start(); streams[1].start() })
  assert.equal(view.container.querySelector('.project-conversation.active')?.textContent, '项目任务')
  fireEvent.click(view.getByRole('button', { name: '◌ 普通任务 正在运行' }))
  assert.equal(view.getByRole('radio', { name: '对话' }).getAttribute('aria-checked'), 'true')
  assert.equal(view.container.querySelector('.chat-session-list .active .chat-session-title')?.textContent, '普通任务')
  fireEvent.input(view.getByLabelText('搜索对话标题前缀'), { target: { value: '无匹配项' } })
  fireEvent.click(view.getByRole('button', { name: '◌ 普通任务 正在运行' }))
  assert.equal((view.getByLabelText('搜索对话标题前缀') as HTMLInputElement).value, '')
  delayProject = true
  fireEvent.click(view.getByRole('button', { name: '◌ 项目任务 正在运行 · 项目' }))
  await waitFor(() => assert.ok(resolveProject))
  fireEvent.click(view.getByRole('button', { name: '◌ 普通任务 正在运行' }))
  await act(async () => { resolveProject!(response(project)) })
  assert.equal(view.getByRole('radio', { name: '对话' }).getAttribute('aria-checked'), 'true')
  assert.equal(view.container.querySelector('.project-group'), null)
  assert.ok(streams.every(stream => !stream.signal.aborted))
})

it('uses the Kaguya image for welcome and replies while retaining the user avatar', () => {
  const props = { loading: false, streaming: false, page: 1, totalPages: 1, initialEnd: false, onPageChange: async () => {} }
  const view = render(<MessageList {...props} turns={[]} />)
  assert.ok(view.getByRole('heading', { name: 'Kaguya' }))
  assert.ok(view.container.querySelector('.chat-welcome .kaguya-avatar')?.getAttribute('src')?.endsWith('/assets/kaguya-144.webp'))
  view.rerender(<MessageList {...props} turns={[{ turn_index: 1, user_content: '你好', model_name: '', model_id: '', api_protocol: '', started_at: new Date().toISOString(), duration_ms: 0, tool_calls: 0, blocks: [] }]} />)
  assert.ok(view.container.querySelector('.chat-avatar.ai .kaguya-avatar')?.getAttribute('src')?.endsWith('/assets/kaguya-144.webp'))
  assert.ok(view.getByAltText('用户头像').getAttribute('src')?.endsWith('/assets/lyonmu-144.webp'))
  assert.equal(view.getByAltText('用户头像').getAttribute('width'), '28')
})

it('shows one dash per message page and synchronizes the selected page', () => {
  let selected = 0
  const props = { turns: [], loading: false, streaming: false, totalPages: 3, initialEnd: false, onPageChange: async (page: number) => { selected = page } }
  const view = render(<MessageList {...props} page={3} />)
  assert.equal(view.getByLabelText('第 3 页').getAttribute('aria-current'), 'page')
  fireEvent.click(view.getByLabelText('第 1 页'))
  assert.equal(selected, 1)
  view.rerender(<MessageList {...props} page={1} />)
  assert.equal(view.getByLabelText('第 1 页').getAttribute('aria-current'), 'page')
  assert.equal(view.getByLabelText('第 3 页').getAttribute('aria-current'), null)
  assert.equal(view.container.querySelectorAll('.chat-page-rail button').length, 3)
})

it('opens AI providers when entering system settings', () => {
  let page = ''
  const view = render(<AppLayout colorPreference="light" currentPage="system-info" onPageChange={value => { page = value }} onColorPreferenceChange={() => {}} />)
  fireEvent.click(view.getByRole('button', { name: '偏好与配置' }))
  assert.equal(page, 'ai-providers')
})

it('runs two conversations through assistant-ui and retains them across system navigation', async () => {
  const streams: Array<{ signal: AbortSignal; emit: (flag: string, text?: string) => void }> = []
  globalThis.fetch = (async (url, init) => {
    const path = String(url)
    if (path.endsWith('/sse')) {
      const index = streams.length + 1
      const signal = init!.signal as AbortSignal
      return new Response(new ReadableStream({ start(controller) {
        streams.push({ signal, emit(flag, text) {
          controller.enqueue(new TextEncoder().encode(`data: ${JSON.stringify({ code: 100000, data: { chat: { id: `conv-${index}`, flag, content: text }, usage: { total_tokens: 1 } } })}\n\n`))
          if (flag === 'done') controller.close()
        } })
        signal.addEventListener('abort', () => controller.error(new DOMException('Aborted', 'AbortError')))
      } }), { headers: { 'Content-Type': 'text/event-stream' } })
    }
    if (path.includes('/model/label')) return response([])
    if (path.includes('/page')) return response({ items: [], total: 0 })
    if (path.endsWith('/context')) return response({ percent: null })
    return response({ id: path.split('/').at(-1), title: '已完成的测试', turn_count: 1 })
  }) as typeof fetch
  const { useState } = await import('react')
  function Navigation() {
    const [page, setPage] = useState<import('../../components/layout/AppLayout').SystemPage>('chat')
    return <App><ChatProvider><AppLayout colorPreference="light" currentPage={page} onPageChange={setPage} onColorPreferenceChange={() => {}} workspace={<WorkspaceChatPage />}><div>配置页面</div></AppLayout></ChatProvider></App>
  }
  const view = render(<Navigation />)
  fireEvent.change(view.getByLabelText('对话消息'), { target: { value: 'first task' } })
  fireEvent.click(view.getByLabelText('发送消息'))
  await waitFor(() => assert.equal(streams.length, 1))
  fireEvent.click(view.getByRole('button', { name: '新建普通对话' }))
  fireEvent.change(view.getByLabelText('对话消息'), { target: { value: 'second task' } })
  fireEvent.keyDown(view.getByLabelText('对话消息'), { key: 'Enter' })
  await waitFor(() => assert.equal(streams.length, 2))
  await act(async () => { streams[0].emit('start'); streams[1].emit('start'); streams[0].emit('delta', 'first answer'); streams[1].emit('delta', 'second answer') })
  assert.ok(view.getByText('second answer'))
  assert.equal(view.queryByText('first answer'), null)
  fireEvent.click(view.getByRole('button', { name: '偏好与配置' }))
  assert.ok(view.getByText('配置页面'))
  assert.ok(streams.every(stream => !stream.signal.aborted))
  await act(async () => { streams[0].emit('done') })
  fireEvent.click(view.getByLabelText('对话管理'))
  assert.ok(view.getByText('second answer'))
  assert.equal(streams[1].signal.aborted, false)
  fireEvent.click(view.getByRole('button', { name: '已完成的测试 查看结果' }))
  assert.ok(view.getByText('first answer'))
  // 首轮 start 后立即读取会话详情，本地列表改用持久化标题。
  fireEvent.click(await view.findByRole('button', { name: '◌ 已完成的测试 正在运行' }))
  fireEvent.click(view.getByRole('button', { name: '停止' }))
  await waitFor(() => assert.equal(streams[1].signal.aborted, true))
  assert.equal(streams[0].signal.aborted, false)
})

it('hides memory references and controls even for existing memory-enabled conversations', async () => {
  let updated: Record<string, unknown> | undefined
  const conversation = {
    is_project: false, project_id: null, id: 'c-1', title: '记忆会话', favorite: false, turn_count: 1,
    model_id: 'm', model_name: '模型', created_at: new Date().toISOString(), last_message_at: new Date().toISOString(),
    duration_ms: 1, tool_calls: 0, usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2, cached_tokens: 0, cache_creation_tokens: 0, reasoning_tokens: 0 },
    memory_mode: 'inherit',
    memory_refs: { retriever_version: 1, estimated_tokens: 42, items: [{ page_id: 'p-1', version: 3, title: 'Memory 使用 SQLCipher', status: 'active', deleted: false }] },
  }
  globalThis.fetch = (async (url, init) => {
    const target = String(url)
    if (target.includes('/model/label')) return response([])
    if (init?.method === 'PUT') { updated = JSON.parse(String(init.body)); return response({ ...conversation, memory_mode: String(updated?.memory_mode ?? 'inherit') }) }
    if (target.includes('/project/page')) return response({ items: [], total: 0 })
    if (target.includes('/conversation/page')) return response({ items: [conversation], total: 1 })
    if (target.includes('/turns')) return response({ total: 0, page: 1, page_size: 5, total_pages: 0, items: [], has_more: false, next_before: 0 })
    return response(conversation)
  }) as typeof fetch
  const view = render(<App><ChatPage /></App>)
  fireEvent.click(await view.findByRole('button', { name: /^记忆会话 模型/ }))
  await waitFor(() => assert.equal(view.getByRole('button', { name: '更多会话操作' }).hasAttribute('disabled'), false))
  assert.equal(view.queryByText(/本轮提供 1 条记忆目录/), null)
  fireEvent.mouseEnter(view.getByRole('button', { name: '更多会话操作' }))
  await view.findByText('重新加载历史')
  assert.ok(view.getByRole('menuitem', { name: '补生成标题' }).querySelector('svg.ant-dropdown-menu-item-icon'))
  assert.equal(view.queryByText('本会话记忆'), null)
  assert.equal(updated, undefined)
})

it('opens the Skill drawer for a selected project before sending and keeps ordinary candidates global', async () => {
  mockSavedConversations([])
  const previousFetch = globalThis.fetch
  const requests: string[] = []
  globalThis.fetch = (async (input, options) => {
    const url = new URL(String(input), 'http://localhost')
    if (!url.pathname.includes('/v1/skills')) return previousFetch(input, options)
    requests.push(url.pathname + url.search)
    if (url.pathname.endsWith('/effective')) return response({ items: [{ id: 'user-skill', name: 'shared-review', description: '通用审查', source: 'user', relative_dir: 'shared-review' }], diagnostics: [] })
    return response({ items: [{ id: 'project-skill', name: 'project-review', description: '项目审查', source: 'project', relative_dir: '.skill/project-review', enabled: true, status: 'active', can_delete: true }], diagnostics: [] })
  }) as typeof fetch
  const view = render(<App><ChatPage /></App>)
  assert.equal(view.queryByLabelText('项目 Skill'), null)
  fireEvent.click(view.getByRole('radio', { name: '项目' }))
  fireEvent.click(await view.findByRole('button', { name: 'folder-open 项目一' }))
  const button = view.getByLabelText('项目 Skill')
  assert.equal(button.hasAttribute('disabled'), false)
  assert.equal(view.getByLabelText('查看代码与改动').hasAttribute('disabled'), false)
  fireEvent.click(button)
  const title = await view.findByText('项目 Skill · 项目一')
  const drawer = title.closest<HTMLElement>('[role=dialog]')
  assert.ok(drawer)
  assert.ok(await within(drawer).findByRole('button', { name: 'project-review' }))
  assert.deepEqual(requests, ['/kaguya/api/v1/skills?project_id=p1'])
  fireEvent.click(within(drawer).getByRole('button', { name: 'Close' }))
  fireEvent.click(view.getByRole('radio', { name: '对话' }))
  await waitFor(() => assert.equal(view.queryByLabelText('项目 Skill'), null))
  fireEvent.click(view.getByLabelText('本会话 Skill'))
  const candidate = await view.findByRole('checkbox', { name: /shared-review/ })
  assert.ok((candidate as HTMLInputElement).checked)
  fireEvent.click(candidate)
  assert.equal((candidate as HTMLInputElement).checked, false)
  assert.ok(within(view.getByLabelText('本会话已关闭的 Skill')).getByText('已关闭 shared-review · 用户目录'))
  assert.equal(requests.at(-1), '/kaguya/api/v1/skills/effective')
})

it('appends a starter to the current draft without submitting or replacing user input', async () => {
  let sent = false
  globalThis.fetch = (async url => {
    if (String(url).includes('/sse')) sent = true
    return String(url).includes('/model/label') ? response([]) : response({ items: [], total: 0 })
  }) as typeof fetch
  const view = render(<App><ChatPage /></App>)
  const input = view.getByLabelText('对话消息') as HTMLTextAreaElement
  fireEvent.change(input, { target: { value: '保留这段话' } })
  fireEvent.click(view.getByRole('button', { name: '润色文字' }))
  await waitFor(() => assert.match(input.value, /^保留这段话\n帮我润色/))
  assert.equal(sent, false)
})

it('shows compaction events in read-only WeChat history without requesting occupancy', async () => {
  const requests: string[] = []
  const item = { id: 'wechat-history', title: '微信对话', source: 'channel', turn_count: 1 }
  mockSavedConversations([item])
  const fetchMock = globalThis.fetch
  globalThis.fetch = (async (url, init) => {
    const { pathname } = new URL(String(url), 'http://localhost')
    if (pathname.endsWith('/wechat-history')) await new Promise(resolve => setTimeout(resolve, 50))
    if (pathname.endsWith('/context')) requests.push(pathname)
    if (pathname.endsWith('/turns')) return response({ page: 1, total_pages: 1, items: [{
      turn_index: 1, user_content: '继续', started_at: new Date().toISOString(), blocks: [],
      status: 'completed', compaction_count: 2, channel_delivery: 'confirmed',
    }] })
    return fetchMock(url, init)
  }) as typeof fetch
  const view = render(<App><ChatProvider><WorkspaceChatPage channelHistory={item.id} /></ChatProvider></App>)
  await view.findByText(/只读，请在微信中继续对话/)
  assert.equal(view.getAllByText('已自动压缩上下文 · 2 次').length, 1)
  assert.equal(view.queryByLabelText(/上下文占用/), null)
  assert.deepEqual(requests, [])
  view.unmount()
})

it('polls a visible WeChat thread through generation and delivery, then stops in settings', async () => {
  const item = { id: 'wx', title: '微信对话', source: 'channel', turn_count: 0 }
  mockSavedConversations([item])
  const fallback = globalThis.fetch
  let reads = 0, lists = 0
  let pollingSignal: AbortSignal | undefined
  const turn = { turn_index: 1, user_content: '新问题', started_at: new Date().toISOString() }
  globalThis.fetch = (async (url, init) => {
    const { pathname } = new URL(String(url), 'http://localhost')
    if (pathname.endsWith('/conversation/page')) lists++
    if (pathname.endsWith('/turns')) {
      reads++
      pollingSignal = init?.signal ?? undefined
      const running = reads < 3
      return response({ page: 1, total_pages: 1, items: [{ ...turn,
        status: running ? 'running' : 'completed', channel_delivery: running ? '' : reads === 3 ? 'ready' : 'sent',
        blocks: [{ type: 'text', text: running ? '处理中' + reads : '完整答复' }],
      }] })
    }
    return fallback(url, init)
  }) as typeof fetch
  const page = (current: 'chat' | 'system-info') => <App><ChatProvider>
    <AppLayout colorPreference="light" currentPage={current} onPageChange={() => {}} onColorPreferenceChange={() => {}}
      workspace={<WorkspaceChatPage channelHistory={item.id} />}>配置页面</AppLayout>
  </ChatProvider></App>
  const view = render(page('chat'))
  await view.findByText('处理中1')
  assert.equal(reads, 1)
  await view.findByText('处理中2', {}, { timeout: 2000 })
  const before = lists
  item.turn_count++
  await view.findByText('完整答复', {}, { timeout: 2000 })
  assert.ok(view.getByText('等待回发'))
  await waitFor(() => assert.ok(lists > before))
  await act(async () => { dom.document.dispatchEvent(new dom.Event('visibilitychange')) })
  assert.ok(view.getByText('已发送'))
  assert.equal(reads, 4)
  view.rerender(page('system-info'))
  assert.equal(pollingSignal?.aborted, true)
  await act(async () => { dom.document.dispatchEvent(new dom.Event('visibilitychange')) })
  assert.equal(reads, 4)
})

it('discovers a new WeChat question from an idle read-only page without overlapping requests', async () => {
  const item = { id: 'idle', title: '微信对话', source: 'channel', turn_count: 1 }
  mockSavedConversations([item])
  const fallback = globalThis.fetch
  const first = { turn_index: 1, user_content: '上一轮', started_at: new Date().toISOString(), status: 'completed', blocks: [] }
  let reads = 0
  let release!: (response: Response) => void
  globalThis.fetch = (async (url, init) => {
    if (!String(url).includes('/idle/turns')) return fallback(url, init)
    if (++reads === 1) return response({ page: 1, total_pages: 1, items: [first] })
    return new Promise<Response>(resolve => { release = resolve })
  }) as typeof fetch
  const view = render(<App><ChatProvider><WorkspaceChatPage channelHistory={item.id} /></ChatProvider></App>)
  await view.findByText('上一轮')
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 1500)) })
  assert.equal(reads, 1)
  await waitFor(() => assert.equal(reads, 2), { timeout: 2300 })
  await act(async () => { dom.document.dispatchEvent(new dom.Event('visibilitychange')) })
  assert.equal(reads, 2)
  await act(async () => {
    release(response({ page: 1, total_pages: 1, items: [first, { ...first, turn_index: 2, user_content: '来自微信的新问题', status: 'running' }] }))
  })
  assert.ok(view.getByText('来自微信的新问题'))
  assert.ok(view.getByText(/只读，请在微信中继续对话/))
})
