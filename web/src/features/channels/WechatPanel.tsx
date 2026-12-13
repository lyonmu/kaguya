import { useCallback, useEffect, useState } from 'react'
import { Alert, App, Button, Empty, Modal, Popover, Progress, QRCode, Spin, Switch } from 'antd'
import { ArrowUpRightIcon, ChatsCircleIcon, QrCodeIcon, ShieldCheckIcon, SlidersHorizontalIcon, WechatLogoIcon } from '@phosphor-icons/react'
import { ModelCascader } from '../providers/ModelCascader'
import { useModelLabels } from '../providers/useModelLabels'
import type { ModelLabelOption } from '../providers/types'
import { SkillPicker } from '../skills/SkillPicker'
import { ApiRequestError } from '../../api/errors'
import { CODES } from '../../api/codes'
import { fetchConversationContext, fetchTurns } from '../chat/api'
import { kaguyaAvatar, userAvatar } from '../../assets/avatars'
import * as api from './api'
import { connectionLabels, deliveryLabels, finalChannelText, reasons } from './status'
import { usePolling } from './usePolling'

const permission = '微信消息可直接调用 Kaguya 的工具，包括执行 Bash 命令、读写文件和使用已启用的 MCP 与 Skill。执行前不会逐次询问。'
const warning = '微信会话使用普通会话的工作目录。Bash 以本机运行 Kaguya 的用户权限执行。停止回复不会撤销已执行的操作。'

export function WechatIcon() {
  return <span className="mc-logo"><WechatLogoIcon weight="fill" /></span>
}
export function Status({ item }: { item?: api.Binding }) {
  const state = item?.state ?? 'unbound'
  return <span className={`mc-state ${state}`}>{connectionLabels[state] ?? state}</span>
}

function WechatContext({ id }: { id: string }) {
  const read = useCallback(async (signal: AbortSignal) => {
    try {
      return await fetchConversationContext(id, signal)
    } catch (error) {
      // 首轮生成中或尚无成功轮次时，接口还没有可返回的上下文。
      if (error instanceof ApiRequestError && error.code === CODES.ConversationNotFound) return null
      throw error
    }
  }, [id])
  const { data, error } = usePolling(read, id)
  if (error) return <small role="status">上下文占用加载失败，将自动重试</small>
  if (!id || data === null) return <small>首轮对话完成后显示上下文占用</small>
  if (!data) return <small>正在加载上下文占用…</small>
  const { context_tokens: used, context_window: windowSize, effective_window: limit, percent, window_ratio: ratio } = data
  const known = used != null && limit > 0 && percent != null
  return <div className="mc-context" aria-label="最近完成轮次的上下文占用" role="group">
    <div>
      <span>{used == null ? '模型未返回用量' : `${used.toLocaleString()}${limit > 0 ? ' / ' + limit.toLocaleString() : ''} tokens`}</span>
      <b>{known ? `已用 ${percent.toFixed(1)}%` : '占用比例未知'}</b>
    </div>
    {known && <Progress aria-label="上下文占用" percent={Math.min(percent, 100)} showInfo={false}
      strokeColor={percent >= 100 ? 'var(--danger)' : percent >= 80 ? 'var(--gold)' : 'var(--accent)'} />}
    <small>
      <span>最近完成轮次{data.model_name && ` · ${data.model_name}`}</span>
      <span>{windowSize > 0 && ratio > 0
        ? `模型窗口 ${windowSize.toLocaleString()} × 自动压缩阈值 ${Math.round(ratio * 100)}%`
        : '模型窗口未知'}</span>
    </small>
  </div>
}

function Preview({ id, onHistory }: { id: string; onHistory: (id: string) => void }) {
  const read = useCallback((signal: AbortSignal) => fetchTurns(id, 0, signal, 1), [id])
  const { data, error } = usePolling(read, id, 2000)
  const turn = data?.items.at(-1)
  const text = finalChannelText(turn)
  return <section className="mc-box">
    <header><h3><ChatsCircleIcon />微信会话</h3>
      {id && <Button type="link" onClick={() => onHistory(id)}>查看对话 <ArrowUpRightIcon /></Button>}
    </header>
    {error ? <Alert type="error" title={error} /> : turn ? <div className="mc-thread">
      <small>{new Date(turn.started_at).toLocaleString()} · {turn.model_name}</small>
      <div className="mc-user"><img {...userAvatar} alt="" /><p>{turn.user_content}</p></div>
      <div><img {...kaguyaAvatar} alt="" /><p>{text || (turn.status === 'running' ? '正在处理…' : '未生成文字回复')}</p></div>
      <small>{deliveryLabels[turn.channel_delivery ?? ''] ?? (turn.status === 'running' ? '正在执行' : '')}</small>
    </div> : id && !data ? <Spin /> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="下一条微信消息将开启对话" />}
  </section>
}

interface Props {
  item?: api.Binding
  onRefresh: () => void
  onHistory: (id: string) => void
  onConfigure: () => void
}
const failure = (e: unknown) => e instanceof Error ? e.message : '操作失败'

function BindModal({ item, models, onClose, onRefresh, onConfigure }: Props & { models: ModelLabelOption[]; onClose: () => void }) {
  const [qr, setQR] = useState<api.Scan>()
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [attempt, setAttempt] = useState(1)
  const [auto, setAuto] = useState(item?.auto_connect ?? true)
  const [model, setModel] = useState(models.find(m => m.value === item?.model_record_id)?.value ?? models.find(m => m.is_default)?.value ?? models[0]?.value ?? '')
  const { modal } = App.useApp()
  useEffect(() => {
    let active = true
    let request: Promise<api.Scan> | undefined
    const timer = window.setTimeout(() => {
      request = api.scan(item)
      void request.then(result => { if (active) setQR(result) }).catch(e => { if (active) setError(failure(e)) })
    }, 0)
    return () => {
      active = false
      window.clearTimeout(timer)
      void request?.then(result => api.cancelScan(result.session_id)).catch(() => {
        // 服务端也会在扫码期限结束后清理。
      })
    }
  }, [attempt, item])
  const sid = qr?.session_id
  const read = useCallback((signal: AbortSignal) => api.scanStatus(sid!, signal), [sid])
  const { data, error: pollingError } = usePolling(read, sid ?? '', 1500)
  const current = data?.session_id === sid && sid ? data : qr
  const pending = current?.state === 'pending_confirmation'
  const expired = current?.state === 'failed' || current?.state === 'expired'
  const submit = async () => {
    if (!pending || !sid || saving) return
    setSaving(true)
    try {
      await api.confirmScan(sid, model, auto)
      onClose()
      onRefresh()
    } catch (e) { setError(failure(e)) } finally { setSaving(false) }
  }
  function confirm() {
    if (item?.conversation_id && item.model_record_id !== model) {
      modal.confirm({ title: '确认切换回复模型？', content: '后续请求会将当前对话上下文发送给所选模型的提供商。', onOk: submit })
    } else void submit()
  }
  return <Modal title={item ? '重新授权微信' : '连接微信 ClawBot'} open onCancel={onClose} mask={{ closable: !saving }} closable={!saving}
    onOk={confirm} okText="确认连接" okButtonProps={{ disabled: !pending || !models.some(m => m.value === model) }} confirmLoading={saving} cancelButtonProps={{ disabled: saving }}>
    <div className="mc-scan">
      {pending ? <><WechatIcon /><strong>已扫码 · {current.account_hint}</strong><span>请确认这是你本人的微信账号</span></>
        : expired || (!qr && error) ? <><p>{reasons[current?.error_code ?? ''] ?? '二维码不可用'}</p>
          <Button onClick={() => { setQR(undefined); setError(''); setAttempt(n => n + 1) }}>刷新二维码</Button></>
          : qr?.qr_payload ? <><QRCode value={qr.qr_payload} size={196} color="#102445" bgColor="#fff" />
            <strong>{current?.state === 'scanned' ? '已扫码，请在微信中确认' : '请用本人微信扫描二维码'}</strong></> : <Spin />}
    </div>
    {(error || pollingError) && <Alert type="error" title={error || pollingError} />}
    <div className="mc-form">
      <label>回复模型</label>
      {models.length ? <ModelCascader displayLeafOnly aria-label="回复模型" models={models} value={model} onChange={setModel} />
        : <Button onClick={onConfigure}>前往 AI 配置添加支持工具调用的模型</Button>}
      <div className="mc-row">启动时自动连接<Switch checked={auto} onChange={setAuto} aria-label="启动时自动连接" /></div>
      <Alert type="warning" showIcon title="工具权限 · 完全访问" description={permission} />
    </div>
  </Modal>
}

export function WechatPanel(props: Props) {
  const { item, onConfigure, onRefresh, onHistory } = props
  const { modal, message } = App.useApp()
  const labels = useModelLabels()
  const models = labels.models.filter(model => model.capability_tool_use === 1)
  const [binding, setBinding] = useState<{ item?: api.Binding }>()
  const [busy, setBusy] = useState(false)
  const [draft, setDraft] = useState<{ revision: number; model: string; auto: boolean }>()
  const model = draft?.model ?? item?.model_record_id ?? ''
  const auto = draft?.auto ?? item?.auto_connect ?? true
  const unavailable = !models.some(m => m.value === model)
  const expired = item?.state === 'session_expired'
  const active = item && ['connecting', 'connected', 'reconnecting'].includes(item.state)
  const id = item?.conversation_id ?? ''
  const perform = async (action: () => Promise<unknown>) => {
    if (busy) return
    setBusy(true)
    try {
      await action()
      setDraft(undefined)
      void message.success('操作成功')
    } catch (e) { void message.error(failure(e)) } finally { setBusy(false); onRefresh() }
  }
  const ask = (title: string, content: string, action: () => Promise<unknown>, danger = false) => {
    modal.confirm({ title, content, okButtonProps: { danger }, onOk: () => perform(action) })
  }
  const save = () => {
    if (!item || !draft) return
    const action = () => api.settings({ ...item, revision: draft.revision }, model, auto)
    if (id && model !== item.model_record_id && models.find(m => m.value === model)?.provider_id !== models.find(m => m.value === item.model_record_id)?.provider_id) {
      ask('切换模型提供商？', '后续请求会将当前对话上下文发送给新的提供商。', action)
    } else void perform(action)
  }
  return <>
    <section className="mc-banner">
      <div><h2><WechatIcon />微信 ClawBot <Status item={item} /></h2>
        <p>{item ? `绑定账号 · ${item.account_hint}　｜　iLink 直连` : '通过 iLink 直连微信，仅接收本人私聊文本。'}</p>
        {item?.last_poll_at && <small>最近同步　{new Date(item.last_poll_at).toLocaleString()}</small>}
      </div>
      <div className="mc-actions">
        {!item || expired ? <Button type="primary" icon={<QrCodeIcon />} disabled={labels.loading || busy} onClick={() => setBinding({ item })}>{item ? '重新扫码' : '扫码接入'}</Button> :
          <><Button disabled={busy} onClick={() => active ? ask('暂停接收微信消息？', '未发送的回复将取消。停止回复不会撤销已执行的操作。', () => api.connect(item, false)) : void perform(() => api.connect(item, true))}>{active ? '暂停接收' : '恢复连接'}</Button>
          {item.state === 'reconnecting' && <Button disabled={busy} onClick={() => void perform(() => api.connect(item, true))}>立即重连</Button>}</>}
        {item && <Button disabled={busy} onClick={() => ask('解除微信绑定？', '将移除本机的微信凭据并停止收发，保留只读会话历史。微信侧授权需要在微信中管理。', () => api.unbind(item), true)}>解除绑定</Button>}
      </div>
    </section>
    {item?.last_error_code && <Alert showIcon type="warning" title={reasons[item.last_error_code] ?? '连接异常'} />}
    {labels.error && <Alert type="error" title={labels.error} action={<Button onClick={labels.retry}>重试</Button>} />}
    {!labels.loading && !models.length && <Alert type="info" title="需要支持工具调用的回复模型" action={<Button onClick={onConfigure}>前往 AI 配置</Button>} />}
    {item ? <div className="mc-columns">
      <section className="mc-box"><header><h3><SlidersHorizontalIcon />回复设置</h3>
        <Popover trigger="click" title="完全访问" content={<p style={{ maxWidth: 300 }}>{warning}</p>}><Button type="link" icon={<ShieldCheckIcon />}>权限说明</Button></Popover></header>
        <div className="mc-form">
          <label>回复模型</label>
          <ModelCascader displayLeafOnly models={models} aria-label="回复模型" value={unavailable ? '' : model} placeholder="请选择可用模型" loading={labels.loading}
            onChange={value => setDraft({ revision: draft?.revision ?? item.revision, model: value, auto })} />
          <div className="mc-row">接收范围<span>仅本人私聊文本</span></div>
          <div className="mc-row">工具权限<span>完全访问</span></div>
          <div className="mc-row">当前会话 Skill
            <div className="mc-actions">
              <Button type="link" disabled={!id || busy || !!item.pending_count} onClick={() => ask('恢复默认 Skill？', '本次会话的 Skill 将恢复为管理页设置。对话上下文和回复模型保持不变。', () => api.changeSession(item, 'reload'))}>恢复默认 Skill</Button>
              <SkillPicker key={`${id}-${item.revision}`} disabled={!id || busy} conversationId={id} selected={[]} onChange={() => {}} />
            </div>
          </div>
          <div>
            <div className="mc-row">会话上下文
              <Button type="link" disabled={!id || busy || !!item.pending_count} onClick={() => ask('开启新会话？', '保留旧对话供查看。下一条微信消息从空白上下文开始，Skill 恢复管理设置。', () => api.changeSession(item, 'reset'))}>开启新会话</Button>
            </div>
            <WechatContext key={id} id={id} />
          </div>
          <div className="mc-row"><div>启动时自动连接<small>手动暂停后需主动恢复</small></div>
            <Switch aria-label="启动时自动连接" checked={auto} onChange={value => setDraft({ revision: draft?.revision ?? item.revision, model, auto: value })} /></div>
          {draft && <div className="mc-actions"><Button onClick={() => setDraft(undefined)}>取消</Button><Button type="primary" disabled={unavailable || busy} onClick={save}>保存设置</Button></div>}
        </div>
      </section>
      <Preview id={id} key={id} onHistory={onHistory} />
    </div> : <section className="mc-box"><h3><ShieldCheckIcon />工具权限 · 完全访问</h3><p>{permission}</p><p>{warning}</p></section>}
    {binding && <BindModal {...props} item={binding.item} models={models} onClose={() => setBinding(undefined)} />}
  </>
}
