import { useState } from 'react'
import { Alert, Button, Empty, Segmented, Spin, Tabs } from 'antd'
import { ArrowUpRightIcon, CaretRightIcon, ClockCounterClockwiseIcon, PaperPlaneTiltIcon, PlugsConnectedIcon, WarningCircleIcon } from '@phosphor-icons/react'
import { WechatPanel, WechatIcon, Status } from '../../features/channels/WechatPanel'
import { connectionLabels, deliveryLabels, reasons } from '../../features/channels/status'
import { readChannels, type Event } from '../../features/channels/api'
import { usePolling } from '../../features/channels/usePolling'
import './message-channels.css'

const filters = [
  { label: '全部', value: 'all' }, { label: '消息收发', value: 'message' },
  { label: '连接状态', value: 'connection' }, { label: '异常', value: 'failed' },
]

interface Props {
  onConfigure: () => void
  onHistory: (id: string) => void
}

function Activities({ events, more, onHistory }: Pick<Props, 'onHistory'> & { events: Event[]; more?: () => void }) {
  return <section className="mc-box">
    {more && <header><h3><ClockCounterClockwiseIcon />最近活动</h3><Button type="link" onClick={more}>查看全部 <CaretRightIcon /></Button></header>}
    {!events.length && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无活动记录" />}
    {events.map(event => {
      const message = event.category === 'message'
      const Icon = event.failed ? WarningCircleIcon : message ? PaperPlaneTiltIcon : PlugsConnectedIcon
      const detail = [event.model_name, event.duration_ms ? `${(event.duration_ms / 1000).toFixed(1)} 秒` : '',
        event.tool_calls ? `${event.tool_calls} 次工具调用` : '', reasons[event.reason_code ?? '']].filter(Boolean).join(' · ')
      return <div className="mc-event" key={event.id}>
        <i className={event.failed ? 'mc-danger' : ''}><Icon /></i>
        <div><b>{deliveryLabels[event.status] ?? connectionLabels[event.status] ?? event.status}</b>
          {detail && <small>{detail}</small>}</div>
        <small>{event.kind === 'wechat' ? '微信' : event.kind}　{new Date(event.at).toLocaleString()}</small>
        {event.conversation_id && <Button type="text" aria-label="查看关联对话" icon={<ArrowUpRightIcon />} onClick={() => onHistory(event.conversation_id!)} />}
      </div>
    })}
  </section>
}

export function MessageChannelsPage({ onConfigure, onHistory }: Props) {
  const [tab, setTab] = useState('overview')
  const [filter, setFilter] = useState('all')
  const [revision, setRevision] = useState(1)
  const refresh = () => setRevision(n => n + 1)
  const { data, error } = usePolling(readChannels, String(revision))
  const { catalog = [], bindings = [], events = [] } = data ?? {}
  const connected = new Set(bindings.filter(item => item.state === 'connected').map(item => item.kind)).size
  const openActivity = (next: string) => { setFilter(next); setTab('activities') }
  const recent = (items: Event[]) => <Activities more={() => openActivity('all')} events={items.slice(0, 3)} onHistory={onHistory} />
  const overview = <>
    <section className="mc-banner mc-count">
      <div>已连接渠道<strong>{connected} <small>/ {catalog.length}</small></strong></div>
      <div>待处理消息<strong>{bindings.reduce((n, b) => n + b.pending_count, 0)}</strong></div>
      <button onClick={() => openActivity('failed')}>异常活动 <CaretRightIcon /><strong>{events.filter(event => event.failed).length}</strong></button>
    </section>
    <section className="mc-box">
      <header><h3><PlugsConnectedIcon />渠道管理</h3><small>共 {catalog.length} 个渠道</small></header>
      {catalog.map(channel => {
        const item = bindings.find(b => b.kind === channel.kind)
        return <div key={channel.kind} className="mc-entry">
          <div>{channel.kind === 'wechat' && <WechatIcon />}<div><b>{channel.name}</b><small>{channel.kind === 'wechat' && 'ClawBot · '}{channel.protocol}</small></div></div>
          <Status item={item} />
          <div><small>绑定账号</small>{item?.account_hint ?? '—'}</div>
          <div><small>回复模型</small>{item?.model_name || '—'}</div>
          <Button type="primary" onClick={() => setTab(channel.kind)}>{item ? '管理' : '接入'}</Button>
        </div>
      })}
    </section>
    {recent(events)}
  </>
  return <div className="mc-page">
    <h1>消息渠道</h1>
    {error && <Alert type="error" title={error} action={<Button onClick={refresh}>重试</Button>} />}
    {!data ? !error && <Spin /> : <Tabs activeKey={tab} onChange={setTab} destroyOnHidden items={[
      { key: 'overview', label: '渠道概览', children: overview },
      ...catalog.map(channel => {
        const item = bindings.find(b => b.kind === channel.kind)
        return { key: channel.kind, label: channel.name, children: <>
          {channel.kind === 'wechat' && <WechatPanel key={item?.binding_id ?? 'new'} item={item} onConfigure={onConfigure} onHistory={onHistory} onRefresh={refresh} />}
          {item && recent(events.filter(event => event.binding_id === item.binding_id))}
        </> }
      }),
      { key: 'activities', label: '活动记录', children: <>
        <Segmented value={filter} options={filters} onChange={setFilter} />
        <Activities events={events.filter(item => filter === 'all' || (filter === 'failed' ? item.failed : item.category === filter))} onHistory={onHistory} />
      </> },
    ].map(({children, ...tab}) => ({ ...tab, children: <div className="mc-stack">{children}</div> }))} />}
  </div>
}
