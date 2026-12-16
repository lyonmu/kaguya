import { SettingsTable } from '../../components/SettingsTable'
import type { AIModel } from './types'
import { ManageUsage } from './ManageUsage'
import { Alert, App, Button, Popconfirm, Space, Tag } from 'antd'
import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiRequestError, del, get, post } from '../../api/http'
import { CODES } from '../../api/codes'
import { openExternal } from '../../platform/host'
import { invalidateModelLabels } from './useModelLabels'

const loginPath = '/v1/system/chatgpt/login'
const accountPath = (id: string) => `/v1/system/provider/${encodeURIComponent(id)}/chatgpt`
const errorText = (error: unknown) => error instanceof Error ? error.message : 'ChatGPT 连接失败'

type SubscriptionModel = {
  slug: string
  display_name: string
  context_window?: number
  input_modalities?: string[]
  supported_reasoning_levels?: { effort: string }[]
}
type Account = { email: string; status: 'ready' | 'plan_disabled' | 'signed_out' | 'reauth_required' }
type Login = { login_id: string; authorize_url: string }
type LoginStatus = { status: string; provider_id?: string; account_status?: string; reason?: string }

export function ChatGPTLogin({ name, id, onSuccess }: {
  name?: string
  id?: string
  onSuccess: (providerID: string) => void
}) {
  const { message, modal } = App.useApp()
  const [pending, setPending] = useState(false)
  const [login, setLogin] = useState<Login>()
  const [error, setError] = useState('')
  const active = useRef<AbortController | null>(null)
  const current = useRef<string | null>(null)
  const timer = useRef<number | undefined>(undefined)
  const stop = useCallback(() => {
    active.current?.abort()
    active.current = null
    window.clearTimeout(timer.current)
    if (current.current) void del(current.current).catch(() => message.warning('取消未确认，登录请求将在超时后关闭'))
    current.current = null
  }, [message])
  useEffect(() => stop, [stop])

  const open = (url: string) => {
    void openExternal(url).catch(() => message.warning('请点击「打开授权页面」重试'))
  }
  const start = async () => {
    if (active.current) return
    if (!id && !name?.trim()) { setError('请输入提供商名称'); return }
    const controller = new AbortController()
    active.current = controller
    setError('')
    setPending(true)
    const finish = (reason?: string) => {
      if (controller.signal.aborted) return
      stop()
      setPending(false)
      setLogin(undefined)
      if (reason) setError(reason)
    }
    try {
      // 即使用户关闭弹窗，也需要拿到尝试 ID 才能撤销正在监听的回调。
      const result = await post<Login>(loginPath, id ? { provider_id: id } : { provider_name: name?.trim() })
      const path = `${loginPath}/${encodeURIComponent(result.login_id)}`
      if (controller.signal.aborted) { await del(path); return }
      current.current = path
      const url = new URL(result.authorize_url)
      if (url.origin !== 'https://auth.openai.com' || url.pathname !== '/api/accounts/authorize') throw new Error('授权地址无效')
      setLogin(result)
      open(result.authorize_url)
      const poll = async () => {
        try {
          const state = await get<LoginStatus>(path, undefined, controller.signal)
          if (controller.signal.aborted) return
          if (state.status === 'pending' || state.status === 'exchanging') {
            timer.current = window.setTimeout(poll, 2000)
            return
          }
          current.current = null
          if (state.status !== 'succeeded' || !state.provider_id) {
            finish(state.reason || (state.status === 'expired' ? '登录已超时，请重试' : '登录已取消'))
            return
          }
          finish()
          invalidateModelLabels()
          if (state.account_status === 'ready') {
            let welcomed = false
            try {
              welcomed = !!window.localStorage.getItem('kaguya.chatgpt.welcome')
              window.localStorage.setItem('kaguya.chatgpt.welcome', '1')
            } catch { /* 浏览器禁用存储时仍显示额度提醒。 */ }
            if (!welcomed) {
              modal.info({ title: '已启用 ChatGPT 套餐', content: <>选择该提供商的模型后，聊天、标题、压缩和自动任务可能使用你的套餐额度或已允许的积分。<ManageUsage /></>, okText: '知道了' })
            } else message.success('已连接 ChatGPT')
          } else message.warning('已登录，请授权使用 ChatGPT 套餐')
          onSuccess(state.provider_id)
        } catch (err) { finish(errorText(err)) }
      }
      void poll()
    } catch (err) { finish(errorText(err)) }
  }
  return <Space orientation="vertical">
    {pending ? <Space wrap>
      <span role="status">等待浏览器授权…</span>
      {login && <Button type="link" onClick={() => open(login.authorize_url)}>打开授权页面</Button>}
      <Button onClick={() => { stop(); setPending(false); setLogin(undefined) }}>取消登录</Button>
    </Space> : <Button type={id ? 'default' : 'primary'} onClick={() => void start()}>{id ? '重新登录' : '使用 ChatGPT 继续'}</Button>}
    {error && <Alert showIcon type="error" title={error} />}
  </Space>
}

export function ChatGPTAccount({ id, onSync, cached }: {
  id: string
  onSync: () => void
  cached: AIModel[]
}) {
  const [models, setModels] = useState<SubscriptionModel[]>()
  const [account, setAccount] = useState<Account>()
  const [error, setError] = useState('')
  const [revision, setRevision] = useState(0)
  const [busy, setBusy] = useState(true)
  const { message } = App.useApp()
  const refresh = () => {
    setBusy(true)
    setError('')
    setRevision(v => v + 1)
  }
  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    const load = async () => {
      const next = await get<Account>(accountPath(id), undefined, signal)
      if (signal.aborted) return
      setAccount(next)
      if (next.status === 'ready') {
        const data = await get<{ items: SubscriptionModel[] }>(accountPath(id) + '/models', undefined, signal)
        if (signal.aborted) return
        setModels(data.items)
        invalidateModelLabels()
        onSync()
      } else {
        setModels(undefined)
      }
    }
    void load().catch(async err => {
      if (signal.aborted) return
      setError(errorText(err))
      // 目录请求可能触发续期。只有后端确认失效时才撤下缓存模型。
      if (err instanceof ApiRequestError && (err.code === CODES.ChatGPTLoginRequired || err.code === CODES.ChatGPTPlanDisabled)) {
        const current = await get<Account>(accountPath(id), undefined, signal).catch(() => undefined)
        if (signal.aborted || !current || current.status === 'ready') return
        setAccount(current)
        setModels(undefined)
        invalidateModelLabels()
      }
    })
      .finally(() => { if (!signal.aborted) setBusy(false) })
    return () => controller.abort()
  }, [id, revision, onSync])
  const logout = async () => {
    try {
      const result = await post<{ revocation_confirmed: boolean }>(accountPath(id) + '/logout')
      if (!result.revocation_confirmed) message.warning('已在本机退出，远端撤销未确认，请到 ChatGPT 设置中断开连接')
      invalidateModelLabels()
      refresh()
    } catch (err) { setError(errorText(err)) }
  }
  const rows: SubscriptionModel[] = models ?? cached.map(model => ({
    slug: model.model_id,
    supported_reasoning_levels: model.reasoning_enabled === 1 ? [{ effort: model.reasoning_effort }] : [],
    display_name: model.model_name,
    context_window: model.token_context_window,
    input_modalities: model.capability_vision === 1 ? ['image'] : [],
  }))
  const label = { ready: '已连接', signed_out: '已退出', plan_disabled: '未授权套餐', reauth_required: '授权已失效' }
  return <div className="mb-4">
    <Space orientation="vertical">
      <Space wrap>
        {account && <Tag color={account.status === 'ready' ? 'green' : undefined}>{label[account.status]}</Tag>}
        <strong>{account?.email || 'ChatGPT'}</strong>
        <ManageUsage />
      </Space>
      {account?.status === 'ready' &&
        <span className="text-k-text-muted">可直接在对话和系统配置中选择模型。刷新列表不会发起模型推理。</span>}
      <Space wrap>
        <Button loading={busy} onClick={refresh}>{account?.status === 'ready' ? '刷新模型' : '刷新状态'}</Button>
        <ChatGPTLogin id={id} onSuccess={refresh} />
        {account && account.status !== 'signed_out' && <Popconfirm title="退出此 ChatGPT 账户？" onConfirm={logout}><Button type="text" danger>退出登录</Button></Popconfirm>}
      </Space>
      {error && <Alert title={error} type="warning" showIcon />}
    </Space>
    {account?.status === 'ready' && <>
      <div className="mt-5 mb-2 flex items-center gap-2">
        <strong>可用模型</strong>
        <span className="text-[12px] text-k-text-muted">
          {busy ? '正在获取…' : error ? (rows.length ? '上次同步的列表' : '获取失败') : `共 ${rows.length} 个`}
        </span>
      </div>
      <SettingsTable<SubscriptionModel>
        dataSource={rows}
        loading={busy}
        columns={[
          { title: '模型名称', key: 'name', render: (_, m) => <strong>{m.display_name || m.slug}</strong> },
          { title: '模型标识', dataIndex: 'slug', render: slug => <span className="font-mono text-[12px]">{slug}</span> },
          { title: '上下文', dataIndex: 'context_window', render: value => value?.toLocaleString() || '—' },
          { title: '能力', key: 'features', render: (_, m) => <Space size={[2, 4]} wrap>
            {m.supported_reasoning_levels?.length ? <Tag>推理</Tag> : null}
            {m.input_modalities?.includes('image') && <Tag>视觉</Tag>}
            <Tag>工具</Tag>
          </Space> },
        ]}
        locale={{ emptyText: busy ? '正在获取可用模型…' : error ? '请重试刷新模型' : '此账户目前没有可用模型' }}
        rowKey="slug"
        pagination={false}
        size="small"
      />
    </>}
  </div>
}
