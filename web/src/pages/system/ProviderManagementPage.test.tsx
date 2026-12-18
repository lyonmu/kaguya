/// <reference types="node" />
import { installDesktopFixture } from '../../test/desktop'
import { after, afterEach, it } from 'node:test'
import assert from 'node:assert/strict'
import { Window } from 'happy-dom'
import type { AIProvider } from '../../features/providers/types'

installDesktopFixture()

const dom = new Window({ url: 'http://localhost' })
const globals = {
  window: dom, document: dom.document, navigator: dom.navigator,
  HTMLElement: dom.HTMLElement, Element: dom.Element, Node: dom.Node,
  HTMLFieldSetElement: dom.HTMLFieldSetElement, HTMLButtonElement: dom.HTMLButtonElement,
  HTMLBodyElement: dom.HTMLBodyElement, HTMLHtmlElement: dom.HTMLHtmlElement,
  SVGElement: dom.SVGElement, ShadowRoot: dom.ShadowRoot,
  MutationObserver: dom.MutationObserver, ResizeObserver: dom.ResizeObserver,
  getComputedStyle: dom.getComputedStyle.bind(dom), IS_REACT_ACT_ENVIRONMENT: true,
}
const previous = new Map(Object.keys(globals).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)]))
for (const [key, value] of Object.entries(globals)) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value })
const { render, fireEvent, cleanup, waitFor, act } = await import('@testing-library/react')
const { App } = await import('antd')
const { ProviderManagementPage } = await import('./ProviderManagementPage')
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

// 后端只会返回掩码，测试据此确认页面不再自行拼装或回填明文。
const provider: AIProvider = {
  id: 'p1', provider_name: '示例提供商', provider_type: 'normal',
  api_key: 'sk-l••••7890', api_key_set: true, base_url: 'https://api.example.com/v1',
  models: [], created_at: '2026-09-10T00:00:00Z', updated_at: '2026-09-10T00:00:00Z',
}

it('lists the backend mask and requests the plaintext only when revealed', async () => {
  const paths: string[] = []
  globalThis.fetch = (async (url: RequestInfo | URL) => {
    const path = new URL(String(url), 'http://localhost').pathname
    paths.push(path)
    if (path.endsWith('/api-key')) return response({ id: 'p1', api_key: 'sk-live-full-value' })
    if (path.endsWith('/page')) return response({ total: 1, items: [provider], page: 1, page_size: 10 })
    return response([])
  }) as typeof fetch

  const view = render(<App><ProviderManagementPage /></App>)
  await waitFor(() => assert.ok(view.getByText('示例提供商')))
  // 列表阶段不应触碰明文接口。
  assert.ok(!paths.some(path => path.endsWith('/api-key')), 'api-key must not be fetched with the list')
  assert.ok(view.getByText('sk-l••••7890'))
  assert.equal(view.queryByText('sk-live-full-value'), null)

  await act(async () => {
    fireEvent.click(view.getByLabelText('查看 示例提供商 的 API Key'))
  })
  await waitFor(() => assert.ok(view.getByText('sk-live-full-value')))
  assert.ok(paths.some(path => path.endsWith('/provider/p1/api-key')), 'reveal must call the dedicated endpoint')
})

it('keeps the stored key when editing without entering a new one', async () => {
  const bodies: string[] = []
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(url), 'http://localhost').pathname
    if (path.endsWith('/page')) return response({ total: 1, items: [provider], page: 1, page_size: 10 })
    if (init?.method === 'PUT') {
      bodies.push(String(init.body))
      return response(provider)
    }
    return response([])
  }) as typeof fetch

  const view = render(<App><ProviderManagementPage /></App>)
  await waitFor(() => assert.ok(view.getByText('示例提供商')))
  await act(async () => {
    fireEvent.click(view.getByText('编辑'))
  })
  // 表单不能预填掩码，否则保存时会把掩码当成新密钥写回。
  // Modal 渲染在 portal 中，因此从 baseElement 查找。
  await waitFor(() => assert.ok(view.baseElement.querySelector('input#api_key'), 'api key input must exist'))
  const input = view.baseElement.querySelector<HTMLInputElement>('input#api_key')
  assert.equal(input?.value, '')

  await act(async () => {
    // antd 会在两个汉字的按钮文本中插入空格，因此按 DOM 位置而非文本来定位确认按钮。
    fireEvent.click(view.baseElement.querySelector<HTMLButtonElement>('.ant-modal-footer .ant-btn-primary')!)
  })
  await waitFor(() => assert.equal(bodies.length, 1))
  assert.equal(JSON.parse(bodies[0]).api_key, '', 'untouched api_key must be submitted empty')
})

it('fills a new provider model from the synchronized models.dev catalog', async () => {
  let saved: Record<string, unknown> | undefined
  let tested: Record<string, unknown> | undefined
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(url), 'http://localhost').pathname
    if (path.endsWith('/page')) return response({ total: 1, items: [provider], page: 1, page_size: 10 })
    if (path.endsWith('/provider/label')) return response([{ label: provider.provider_name, value: provider.id }])
    if (path.endsWith('/model/catalog')) return response({ total: 1, page: 1, page_size: 50, items: [{
      id: 'openai/gpt-test', provider_id: 'openai', provider_name: 'OpenAI', model_id: 'gpt-test',
      name: 'GPT Test', reasoning_enabled: 1,
      token_context_window: 128000, token_max_output_tokens: 32000,
      capability_tool_use: 1, capability_vision: 2, capability_structured_output: 1,
      last_updated: '2026-09-01',
    }] })
    if (path.endsWith('/model/test') && init?.method === 'POST') {
      tested = JSON.parse(String(init.body))
      return response({ reply: 'Hi there', duration_ms: 120 })
    }
    if (path.endsWith('/model') && init?.method === 'POST') {
      saved = JSON.parse(String(init.body))
      return response({ id: 'm1', provider_name: provider.provider_name, ...saved })
    }
    return response([])
  }) as typeof fetch

  const view = render(<App><ProviderManagementPage /></App>)
  await waitFor(() => assert.ok(view.getByText('示例提供商')))
  fireEvent.click(view.getByText('模型管理'))
  await waitFor(() => assert.ok(view.baseElement.querySelector('.ant-drawer-open')))
  fireEvent.click(view.getByRole('button', { name: /新增模型/ }))
  const catalog = await waitFor(() => view.baseElement.querySelector<HTMLInputElement>('input#catalog_model_id'))
  assert.ok(catalog)
  fireEvent.mouseDown(catalog)
  fireEvent.click(await view.findByText('GPT Test · OpenAI/gpt-test'))
  assert.equal(view.baseElement.querySelector<HTMLInputElement>('input#model_name')?.value, 'GPT Test')
  assert.equal(view.baseElement.querySelector<HTMLInputElement>('input#model_id')?.value, 'gpt-test')
  const confirm = () => view.baseElement.querySelector<HTMLButtonElement>('.ant-modal-footer .ant-btn-primary')!
  // 未测试前不允许保存，测试按钮提交的是弹窗中待保存的配置。
  assert.equal(confirm().disabled, true)
  await act(async () => { fireEvent.click(view.getByRole('button', { name: /测\s*试/ })) })
  await waitFor(() => assert.equal(confirm().disabled, false))
  assert.deepEqual(tested, {
    provider_id: 'p1', model_name: 'GPT Test', model_id: 'gpt-test', api_protocol: 'openai-chat', request_path: '/chat/completions',
    reasoning_enabled: 1, reasoning_effort: 'medium', token_context_window: 128000,
    token_max_output_tokens: 32000, capability_tool_use: 1, capability_vision: 2,
    capability_structured_output: 1,
  })
  fireEvent.click(confirm())
  await waitFor(() => assert.ok(saved))
  // 协议默认 Chat，请求路径由协议默认值带出。
  assert.deepEqual(saved, {
    provider_id: 'p1', model_name: 'GPT Test', model_id: 'gpt-test', api_protocol: 'openai-chat', request_path: '/chat/completions',
    reasoning_enabled: 1, reasoning_effort: 'medium', token_context_window: 128000,
    token_max_output_tokens: 32000, capability_tool_use: 1, capability_vision: 2,
    capability_structured_output: 1,
  })
})

it('keeps the save button disabled while the model test fails', async () => {
  const savedPaths: string[] = []
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(url), 'http://localhost').pathname
    if (path.endsWith('/page')) return response({ total: 1, items: [provider], page: 1, page_size: 10 })
    if (path.endsWith('/provider/label')) return response([{ label: provider.provider_name, value: provider.id }])
    if (path.endsWith('/model/test')) return Response.json({ code: 103007, message: '模型测试失败: invalid api key' })
    if (path.endsWith('/model') && init?.method === 'POST') {
      savedPaths.push(path)
      return response({ id: 'm1' })
    }
    return response([])
  }) as typeof fetch

  const view = render(<App><ProviderManagementPage /></App>)
  await waitFor(() => assert.ok(view.getByText('示例提供商')))
  fireEvent.click(view.getByText('模型管理'))
  await waitFor(() => assert.ok(view.baseElement.querySelector('.ant-drawer-open')))
  fireEvent.click(view.getByRole('button', { name: /新增模型/ }))
  const name = await waitFor(() => view.baseElement.querySelector<HTMLInputElement>('input#model_name')!)
  fireEvent.change(name, { target: { value: 'GPT Test' } })
  fireEvent.change(view.baseElement.querySelector<HTMLInputElement>('input#model_id')!, { target: { value: 'gpt-test' } })

  const confirm = () => view.baseElement.querySelector<HTMLButtonElement>('.ant-modal-footer .ant-btn-primary')!
  assert.equal(confirm().disabled, true)
  await act(async () => { fireEvent.click(view.getByRole('button', { name: /测\s*试/ })) })
  // 失败原因直接来自后端，保存入口保持不可用。
  await waitFor(() => assert.ok(view.getByText(/invalid api key/)))
  assert.equal(confirm().disabled, true)
  assert.deepEqual(savedPaths, [])
})

it('prefills a new provider from the synchronized catalog', async () => {
  let saved: Record<string, unknown> | undefined
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(url), 'http://localhost').pathname
    if (path.endsWith('/page')) return response({ total: 0, items: [], page: 1, page_size: 10 })
    if (path.endsWith('/provider/catalog')) return response({ total: 1, page: 1, page_size: 50, items: [{
      id: 'deepseek', name: 'DeepSeek', api: 'https://api.deepseek.com', npm: '@ai-sdk/openai-compatible', doc: '', model_count: 4,
    }] })
    if (path.endsWith('/provider') && init?.method === 'POST') {
      saved = JSON.parse(String(init.body))
      return response({ id: 'p9', ...saved })
    }
    return response([])
  }) as typeof fetch

  const view = render(<App><ProviderManagementPage /></App>)
  await waitFor(() => assert.ok(view.getByText('暂无 AI 提供商')))
  fireEvent.click(view.getByRole('button', { name: /新增提供商/ }))
  const catalog = await waitFor(() => view.baseElement.querySelector<HTMLInputElement>('input#catalog_provider_id'))
  assert.ok(catalog)
  fireEvent.mouseDown(catalog)
  fireEvent.click(await view.findByText('DeepSeek · https://api.deepseek.com'))
  assert.equal(view.baseElement.querySelector<HTMLInputElement>('input#provider_name')?.value, 'DeepSeek')
  assert.equal(view.baseElement.querySelector<HTMLInputElement>('input#base_url')?.value, 'https://api.deepseek.com')
  await act(async () => {
    fireEvent.click(view.baseElement.querySelector<HTMLButtonElement>('.ant-modal-footer .ant-btn-primary')!)
  })
  await waitFor(() => assert.ok(saved))
  assert.deepEqual(saved, {
    provider_type: 'normal', provider_name: 'DeepSeek', base_url: 'https://api.deepseek.com', api_key: '',
  })
})

it('opens a local ChatGPT login without requesting an API key and cancels polling', async () => {
  const calls: string[] = []
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(url), 'http://localhost').pathname
    calls.push(`${init?.method} ${path}`)
    if (path.endsWith('/page')) return response({ chatgpt_available: true, items: [] })
    if (path.endsWith('/login')) {
      assert.deepEqual(JSON.parse(String(init?.body)), { provider_name: 'ChatGPT' })
      return response({ login_id: 'attempt', authorize_url: 'https://auth.openai.com/api/accounts/authorize?state=test' })
    }
    if (path.endsWith('/attempt')) return response({ status: 'pending' })
    return response([])
  }) as typeof fetch
  const view = render(<App><ProviderManagementPage /></App>)
  fireEvent.click(await view.findByText('连接 ChatGPT'))
  const login = await view.findByText('使用 ChatGPT 继续')
  assert.equal(view.baseElement.querySelector('#api_key, #base_url'), null)
  fireEvent.click(login)
  await waitFor(() => assert.ok(calls.some(c => /^GET .*login\/attempt$/.test(c))))
  fireEvent.click(await view.findByText('取消登录'))
  await waitFor(() => assert.ok(calls.some(c => /^DELETE .*login\/attempt$/.test(c))))
  assert.ok(view.getByText('使用 ChatGPT 继续'))
})

it('shows all subscription models immediately, refreshes the list and never sends a test request', async () => {
  const calls: string[] = []
  const plan = { ...provider, provider_type: 'chatgpt', api_key: '', api_key_set: false, base_url: 'https://api.openai.com/v1' }
  let refreshes = 0
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(url), 'http://localhost').pathname
    calls.push(`${init?.method} ${path}`)
    if (path.endsWith('/page')) return response({ chatgpt_available: true, items: [plan], total: 1 })
    if (path.endsWith('/chatgpt')) return response({ email: 'user@example.org', status: refreshes >= 4 ? 'reauth_required' : 'ready' })
    if (path.endsWith('/chatgpt/models')) {
      refreshes++
      if (refreshes === 2) return Response.json({ code: 106013, message: '服务暂不可用' })
      if (refreshes === 4) return Response.json({ code: 106010, message: '请重新登录 ChatGPT' })
      return response({ items: refreshes === 1 ? [
        { slug: 'test-model', display_name: 'Test', context_window: 12345, supported_reasoning_levels: [{ effort: 'low' }] },
        { slug: 'second-model', display_name: 'Second', input_modalities: ['image'] },
      ] : [] })
    }
    return response([])
  }) as typeof fetch
  const view = render(<App><ProviderManagementPage /></App>)
  fireEvent.click(await view.findByText('套餐账户'))
  await view.findByText('user@example.org')
  await view.findByText('共 2 个')
  assert.ok(view.getByText('test-model'))
  assert.ok(view.getByText('Second'))
  assert.ok(view.getByText((12345).toLocaleString()))
  assert.ok(view.getByText('推理'))
  assert.ok(view.getByText('视觉'))
  assert.equal(view.queryByText('新增模型'), null)
  assert.equal(view.queryByText('暂无模型，请先新增'), null)
  assert.equal(refreshes, 1)
  fireEvent.click(view.getByText('刷新模型'))
  await view.findByText('上次同步的列表')
  assert.ok(view.getByText('已连接'))
  assert.ok(view.getByText('test-model'))
  fireEvent.click(view.getByText('刷新模型'))
  await view.findByText('此账户目前没有可用模型')
  assert.equal(view.queryByText('test-model'), null)
  fireEvent.click(view.getByText('刷新模型'))
  await view.findByText('授权已失效')
  assert.equal(view.queryByText('已连接'), null)
  assert.equal(view.queryByText('上次同步的列表'), null)
  assert.equal(refreshes, 4)
  assert.ok(calls.every(call => call.startsWith('GET ') && !/catalog|api-key|model\/test/.test(call)))
})

it('does not offer login or model creation when ChatGPT is unavailable', async () => {
  globalThis.fetch = (async (url: RequestInfo | URL) => String(url).includes('/page')
    ? response({ chatgpt_available: false, total: 1, items: [{ ...provider, provider_type: 'chatgpt' }] })
    : response([])) as typeof fetch
  const view = render(<App><ProviderManagementPage /></App>)
  fireEvent.click(await view.findByText('套餐账户'))
  await view.findByText(/ChatGPT 授权服务尚未就绪/)
  assert.equal(view.queryByText('连接 ChatGPT'), null)
  assert.equal(view.queryByText('重新登录'), null)
  assert.equal(view.queryByText('新增模型'), null)
})
