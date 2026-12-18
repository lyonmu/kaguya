/// <reference types="node" />
import { after, afterEach, it } from 'node:test'
import assert from 'node:assert/strict'
import { Window } from 'happy-dom'

const dom = new Window({ url: 'http://localhost' })
const globals = {
  location: { protocol: 'wails:', hostname: 'localhost', hash: '#api-prefix=/kaguya/api' },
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
const { SystemInfoPage } = await import('./SystemInfoPage')
const { invalidateModelLabels } = await import('../../features/providers/useModelLabels')
const { ModelCascader } = await import('../../features/providers/ModelCascader')
const { AppLayout } = await import('../../components/layout/AppLayout')
const originalFetch = globalThis.fetch
const response = (data: unknown) => Response.json({ code: 100000, data })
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

it('saves local model record IDs without displaying or submitting unsupported power settings', async () => {
  const saved: Record<string, unknown>[] = []
  const config = { context_compaction_percent: 90, agent_max_steps: 64, command_timeout_seconds: 120, chat_max_retries: 5, global_agents_paths: ['~/.config/agents/AGENTS.md', '~/.codex/AGENTS.md'], system_prompt: '', default_model_id: '', task_model_id: '', global_system_prompt: '可编辑基础人设', model_sync_enabled: false, provider_sync_url: 'https://models.dev/api.json', model_sync_url: 'https://models.dev/models.json', model_sync_interval_hours: 24, model_sync_catalog_count: 0, provider_catalog_count: 0, model_sync_last_error: '', memory_enabled: false, memory_auto_capture: false, memory_context_tokens: 2000, memory_policy_epoch: 0 }
  globalThis.fetch = (async (url, init) => {
    if (String(url).includes('/model/label')) return response([
      { label: '聊天模型', value: 'local-chat', provider_name: '提供商 A', provider_id: 'p', model_id: 'api-chat', is_default: true },
      { label: '任务模型', value: 'local-task', provider_name: '提供商 B', provider_id: 'p2', model_id: 'api-task', is_default: false },
    ])
    if (init?.method === 'PUT') {
      const body = JSON.parse(String(init.body))
      saved.push(body)
      // 路径使用专用端点：先保存整体配置，再保存路径列表；两次都反映到最新配置。
      Object.assign(config, body.paths ? { global_agents_paths: body.paths } : body)
      return response(config)
    }
    return response(config)
  }) as typeof fetch
  const view = render(<App><SystemInfoPage /></App>)
  await waitFor(() => assert.equal((view.getByLabelText('全局基础提示词') as HTMLTextAreaElement).value, '可编辑基础人设'))
  assert.equal(view.queryByText('电源管理'), null)
  assert.equal(view.queryByLabelText('启用长期记忆'), null)
  assert.equal(view.queryByLabelText('自动整理记忆'), null)
  fireEvent.change(view.getByLabelText('会话压缩比例'), { target: { value: '75' } })
  fireEvent.change(view.getByLabelText('提供商目录同步地址'), { target: { value: 'https://mirror.example/api.json' } })
  fireEvent.change(view.getByLabelText('模型目录同步地址'), { target: { value: 'https://mirror.example/models.json' } })
  fireEvent.change(view.getByLabelText('全局基础提示词'), { target: { value: '新的基础人设' } })
  fireEvent.change(view.getByLabelText('附加系统提示词'), { target: { value: '请简洁回答' } })
  assert.equal(view.queryByText('模型选择统一在这里管理'), null)
  assert.equal(view.queryByText('用于服务端的聊天和标题生成请求，不修改浏览器请求头。'), null)
  for (const [label, provider, model] of [['默认对话模型', '提供商 A', '聊天模型'], ['后台任务模型', '提供商 B', '任务模型']]) {
    const selector = view.getByRole('combobox', { name: label })
    fireEvent.mouseDown(selector.closest('.ant-select')!.querySelector('.ant-select-selector') ?? selector)
    const popup = await waitFor(() => {
      const element = Array.from(dom.document.querySelectorAll('.ant-cascader-dropdown:not(.ant-select-dropdown-hidden)')).at(-1)
      assert.ok(element)
      return element as unknown as HTMLElement
    })
    fireEvent.click(within(popup).getByText(provider))
    fireEvent.click(await within(popup).findByText(model))
  }
  fireEvent.click(view.getByRole('button', { name: /保存配置/ }))
  await waitFor(() => assert.equal(saved.length, 2))
  assert.deepEqual(saved[0], { context_compaction_percent: 75, agent_max_steps: 64, command_timeout_seconds: 120, chat_max_retries: 5, global_system_prompt: '新的基础人设', system_prompt: '请简洁回答', model_sync_enabled: false, provider_sync_url: 'https://mirror.example/api.json', model_sync_url: 'https://mirror.example/models.json', model_sync_interval_hours: 24, default_model_id: 'local-chat', task_model_id: 'local-task', memory_enabled: false, memory_auto_capture: false, memory_context_tokens: 2000 })
  assert.deepEqual(saved[1], { paths: config.global_agents_paths })
  assert.equal((view.getByLabelText('全局基础提示词') as HTMLTextAreaElement).value, '新的基础人设')
})

it('refreshes sync status on failure and success without replacing unsaved form inputs', async () => {
  const config = { context_compaction_percent: 90, agent_max_steps: 0, command_timeout_seconds: 120, chat_max_retries: 5, global_agents_paths: [], system_prompt: '', default_model_id: '', task_model_id: '', global_system_prompt: 'saved', model_sync_enabled: false, provider_sync_url: 'https://models.dev/api.json', model_sync_url: 'https://models.dev/models.json', model_sync_interval_hours: 24, model_sync_catalog_count: 0, provider_catalog_count: 0, model_sync_last_error: '', memory_enabled: false, memory_auto_capture: false, memory_context_tokens: 2000, memory_policy_epoch: 0 }
  let calls = 0
  let unreadable = false
  globalThis.fetch = (async (url, init) => {
    if (String(url).includes('/model/label')) return response([])
    if (init?.method === 'POST') {
      calls++
      if (calls <= 2) {
        config.model_sync_last_error = '无法保存模型目录'
        return Response.json({ code: 999999, message: '目录同步失败' })
      }
      config.model_sync_last_error = ''
      config.model_sync_catalog_count = 1
      config.provider_catalog_count = 1
      return response({ count: 1, provider_count: 1, synced_at: '2026-01-01T00:00:00Z' })
    }
    if (unreadable) return Response.json({ code: 999999, message: '配置暂不可读' })
    return response(config)
  }) as typeof fetch
  const view = render(<App><SystemInfoPage /></App>)
  const input = await view.findByLabelText('全局基础提示词') as HTMLTextAreaElement
  fireEvent.change(input, { target: { value: 'unsaved draft' } })
  fireEvent.change(view.getByLabelText('模型目录同步地址'), { target: { value: 'https://unsaved.invalid/models' } })
  const button = view.getByRole('button', { name: /立即同步/ })
  fireEvent.click(button)
  await view.findByText('最近失败：无法保存模型目录')
  assert.equal(input.value, 'unsaved draft')
  await waitFor(() => assert.equal(button.classList.contains('ant-btn-loading'), false))
  unreadable = true
  fireEvent.click(button)
  await view.findByText('同步状态刷新失败，请重试或重新加载')
  await waitFor(() => assert.equal(button.classList.contains('ant-btn-loading'), false))
  assert.equal(input.value, 'unsaved draft')
  assert.equal(button.hasAttribute('disabled'), false)
  unreadable = false
  fireEvent.click(button)
  await waitFor(() => assert.ok(view.getByText(/提供商 1 个 · 模型 1 项/)))
  assert.equal(view.queryByText(/最近失败：/), null)
  assert.equal(input.value, 'unsaved draft')
  assert.equal((view.getByLabelText('模型目录同步地址') as HTMLInputElement).value, 'https://unsaved.invalid/models')
  assert.equal(calls, 3)
})

it('searches models by API ID, clears configuration and restores the chat default', async () => {
  const models = [
    { label: '同名模型', value: 'local-a', provider_name: '提供商 A', provider_id: 'a', model_id: 'api-alpha', is_default: true },
    { label: '同名模型', value: 'local-b', provider_name: '提供商 B', provider_id: 'b', model_id: 'api-beta', is_default: false },
  ]
  let selected = ''
  const view = render(<ModelCascader aria-label="模型" models={models} onChange={value => { selected = value }} />)
  const input = view.getByRole('combobox', { name: '模型' })
  fireEvent.change(input, { target: { value: 'API-BETA' } })
  const result = await view.findByText('提供商 B / 同名模型')
  fireEvent.click(result)
  assert.equal(selected, 'local-b')
  view.rerender(<ModelCascader aria-label="模型" models={models} value={selected} onChange={value => { selected = value }} />)
  const clear = view.container.querySelector('.ant-select-clear')
  assert.ok(clear)
  fireEvent.click(clear)
  assert.equal(selected, '')
  view.unmount()
  selected = 'local-a'
  const chat = render(<ModelCascader aria-label="模型" models={models} value={selected} defaultOption displayLeafOnly onChange={value => { selected = value }} />)
  const chatInput = chat.getByRole('combobox', { name: '模型' })
  assert.equal(chatInput.closest('.ant-select')?.textContent?.trim(), '同名模型')
  fireEvent.mouseDown(chatInput.closest('.ant-select')!.querySelector('.ant-select-selector') ?? chatInput)
  const chatPopup = await waitFor(() => {
    const element = Array.from(dom.document.querySelectorAll('.ant-cascader-dropdown:not(.ant-select-dropdown-hidden)')).at(-1)
    assert.ok(element)
    return element as unknown as HTMLElement
  })
  fireEvent.click(await within(chatPopup).findByText('提供商 A'))
  fireEvent.click(await within(chatPopup).findByText('同名模型'))
  assert.equal(selected, '')
})

it('shows a config loading error instead of an editable empty form', async () => {
  globalThis.fetch = (async () => Response.json({ code: 999999, message: '加载失败' })) as typeof fetch
  const view = render(<App><SystemInfoPage /></App>)
  await waitFor(() => assert.ok(view.getByText('加载失败')))
  assert.equal(view.queryByRole('button', { name: /保存配置/ }), null)
})

it('toggles the system sidebar and exposes system config and usage in mobile navigation', async () => {
  let next = ''
  const view = render(<AppLayout colorPreference="light" currentPage="ai-providers" onPageChange={value => { next = value }} onColorPreferenceChange={() => {}} />)
  fireEvent.click(view.getByLabelText('收起系统菜单'))
  assert.equal(view.getByLabelText('展开系统菜单').getAttribute('aria-expanded'), 'false')
  fireEvent.click(view.getByLabelText('展开系统菜单'))
  assert.equal(view.getByLabelText('收起系统菜单').getAttribute('aria-expanded'), 'true')
  fireEvent.click(view.getByLabelText('打开系统菜单'))
  const dialog = await waitFor(() => view.getByRole('dialog'))
  assert.ok(Array.from(dialog.querySelectorAll('[role="menuitem"]')).some(item => item.textContent?.includes('用量分析')))
  const configItem = Array.from(dialog.querySelectorAll('[role="menuitem"]')).find(item => item.textContent?.includes('系统配置'))
  assert.ok(configItem)
  fireEvent.click(configItem)
  assert.equal(next, 'system-info')
  await waitFor(() => assert.equal(view.getByLabelText('打开系统菜单').getAttribute('aria-expanded'), 'false'))
})

it('shows asynchronous instruction publication and refreshes it without replacing a draft', async () => {
  const config = { context_compaction_percent: 90, agent_max_steps: 0, command_timeout_seconds: 120, chat_max_retries: 5, global_agents_paths: [], system_prompt: '', default_model_id: '', task_model_id: '', global_system_prompt: 'saved', model_sync_enabled: false, provider_sync_url: 'https://models.dev/api.json', model_sync_url: 'https://models.dev/models.json', model_sync_interval_hours: 24, model_sync_catalog_count: 0, provider_catalog_count: 0, model_sync_last_error: '', memory_enabled: false, memory_auto_capture: false, memory_context_tokens: 2000, memory_policy_epoch: 0, instruction_status: { generation: 2, loaded_generation: 1, version: 1, hash: 'first', last_error: '' } }
  let calls = 0
  let pollSignal: AbortSignal | null | undefined
  globalThis.fetch = (async (url, init) => {
    if (String(url).includes('/model/label')) return response([])
    calls++
    if (calls > 1) {
      pollSignal = init?.signal
      config.instruction_status = { generation: 2, loaded_generation: 2, version: 2, hash: 'second', last_error: '' }
      config.global_system_prompt = 'different server value'
    }
    return response(config)
  }) as typeof fetch
  const view = render(<App><SystemInfoPage /></App>)
  const input = await view.findByLabelText('全局基础提示词') as HTMLTextAreaElement
  await view.findByText(/全局指令配置已保存，正在加载/)
  fireEvent.change(input, { target: { value: 'unsaved instructions draft' } })
  await waitFor(() => assert.ok(view.getByText(/全局指令已发布版本 v2/)), { timeout: 4000 })
  assert.equal(input.value, 'unsaved instructions draft')
  assert.equal(view.queryByText(/全局指令配置已保存，正在加载/), null)
  view.unmount()
  assert.equal(pollSignal?.aborted, true)
})

it('reports unavailable publication status and keeps the last confirmed version', async () => {
  const config = { context_compaction_percent: 90, agent_max_steps: 0, command_timeout_seconds: 120, chat_max_retries: 5, global_agents_paths: [], system_prompt: '', default_model_id: '', task_model_id: '', global_system_prompt: 'saved', model_sync_enabled: false, provider_sync_url: 'https://models.dev/api.json', model_sync_url: 'https://models.dev/models.json', model_sync_interval_hours: 24, model_sync_catalog_count: 0, provider_catalog_count: 0, model_sync_last_error: '', memory_enabled: false, memory_auto_capture: false, memory_context_tokens: 2000, memory_policy_epoch: 0, instruction_status: { generation: 3, loaded_generation: 2, version: 2, hash: 'old', last_error: 'source_missing' } }
  let calls = 0
  globalThis.fetch = (async url => {
    if (String(url).includes('/model/label')) return response([])
    return ++calls === 1 ? response(config) : Response.json({ code: 999999, message: 'unavailable' })
  }) as typeof fetch
  const view = render(<App><SystemInfoPage /></App>)
  await view.findByText(/指令文件暂时不存在（继续使用版本 v2）/)
  await waitFor(() => assert.ok(view.getByText(/全局指令发布状态暂时无法确认/)), { timeout: 4000 })
  assert.ok(view.getByText(/继续使用版本 v2/))
})

it('ignores a status poll started before saving a newer instruction configuration', async () => {
  const config = { context_compaction_percent: 90, agent_max_steps: 0, command_timeout_seconds: 120, chat_max_retries: 5, global_agents_paths: [], system_prompt: '', default_model_id: '', task_model_id: '', global_system_prompt: 'saved', model_sync_enabled: false, provider_sync_url: 'https://models.dev/api.json', model_sync_url: 'https://mirror.example/models.json', model_sync_interval_hours: 24, model_sync_catalog_count: 0, provider_catalog_count: 0, model_sync_last_error: '', memory_enabled: false, memory_auto_capture: false, memory_context_tokens: 2000, memory_policy_epoch: 0, instruction_status: { generation: 0, loaded_generation: 0, version: 1, hash: 'initial', last_error: '' } }
  let reads = 0
  let release: (() => void) | undefined
  globalThis.fetch = (async (url, init) => {
    if (String(url).includes('/model/label')) return response([])
    if (init?.method === 'PUT') {
      if (String(url).includes('/agents-paths')) config.instruction_status = { generation: 1, loaded_generation: 0, version: 1, hash: 'initial', last_error: '' }
      return response(config)
    }
    if (++reads === 2) {
      const old = response(config)
      await new Promise<void>(resolve => { release = resolve })
      return old
    }
    return response(config)
  }) as typeof fetch
  const view = render(<App><SystemInfoPage /></App>)
  await view.findByLabelText('全局基础提示词')
  try {
    await waitFor(() => assert.ok(release), { timeout: 4000 })
    fireEvent.click(view.getByRole('button', { name: /保存配置/ }))
    await view.findByText(/全局指令配置已保存，正在加载/)
    await act(async () => { release?.(); await new Promise(resolve => setTimeout(resolve, 0)) })
    assert.ok(view.getByText(/全局指令配置已保存，正在加载/))
  } finally {
    release?.()
    view.unmount()
  }
})

it('keeps settings destinations and return navigation accessible with a folded sidebar', async () => {
  const visited: string[] = []
  const view = render(<AppLayout colorPreference="dark" currentPage="system-info" onPageChange={page => visited.push(page)} onColorPreferenceChange={mode => visited.push(mode)} />)
  fireEvent.click(view.getByLabelText('收起系统菜单'))
  assert.equal(view.getByRole('button', { name: '系统配置' }).getAttribute('aria-current'), 'page')
  for (const name of ['AI 配置', '消息渠道', '用量分析', '切换颜色模式', '对话管理']) {
    fireEvent.click(view.getByRole('button', { name }))
    if (name === '切换颜色模式') fireEvent.click(await view.findByText('跟随系统'))
  }
  assert.deepEqual(visited, ['ai-providers', 'message-channels', 'token-usage', 'system', 'chat'])
})

it('saves desktop wake modes and preserves the battery choice when disabled', async () => {
  const previousLocation = Object.getOwnPropertyDescriptor(globalThis, 'location')
  Object.defineProperty(globalThis, 'location', { configurable: true, value: { protocol: 'wails:', hostname: 'localhost', hash: '#api-prefix=/kaguya/api' } })
  const saved: Record<string, unknown>[] = []
  const config = {
    keep_awake_mode: 'off', keep_awake_on_battery: false,
    agent_max_steps: 0, context_compaction_percent: 90, command_timeout_seconds: 120, chat_max_retries: 5,
    model_sync_url: 'https://models.dev/models.json', provider_sync_url: 'https://models.dev/api.json',
    model_sync_interval_hours: 24, model_sync_catalog_count: 0, provider_catalog_count: 0,
  }
  globalThis.fetch = (async (url, init) => {
    if (String(url).includes('/model/label')) return response([])
    if (init?.method === 'PUT' && !String(url).includes('/agents-paths')) {
      const value = JSON.parse(String(init.body))
      saved.push(value)
      Object.assign(config, value)
    }
    return response(config)
  }) as typeof fetch
  try {
    const view = render(<App><SystemInfoPage /></App>)
    const click = async (element: HTMLElement) => { await act(async () => { fireEvent.click(element) }) }
    const panel = within(await view.findByRole('region', { name: '电源管理' }))
    const battery = panel.getByLabelText('使用电池时也开启') as HTMLInputElement
    assert.equal(battery.disabled, true)
    assert.equal((panel.getByLabelText('仅接通电源时开启') as HTMLInputElement).checked, true)
    await click(panel.getByLabelText('自动'))
    await waitFor(() => assert.equal(battery.disabled, false))
    assert.ok(panel.getByText(/最后一个任务结束 30 秒后恢复/))
    await click(battery)
    assert.equal(panel.queryByText(/增加耗电量/), null)
    await click(panel.getByLabelText('始终开启'))
    await panel.findByText(/增加耗电量/)
    const save = view.getByRole('button', { name: /保存配置/ })
    await click(save)
    await waitFor(() => assert.equal(saved.length, 1))
    assert.equal(saved[0].keep_awake_mode, 'always')
    assert.equal(saved[0].keep_awake_on_battery, true)
    await click(panel.getByLabelText('关闭'))
    await waitFor(() => assert.equal(battery.disabled, true))
    assert.equal(battery.checked, true)
    await click(save)
    await waitFor(() => assert.equal(saved.length, 2))
    assert.equal(saved[1].keep_awake_mode, 'off')
    assert.equal(saved[1].keep_awake_on_battery, true)
    view.unmount()
  } finally {
    if (previousLocation) Object.defineProperty(globalThis, 'location', previousLocation)
    else Reflect.deleteProperty(globalThis, 'location')
  }
})
