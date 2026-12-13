import type { Turn } from '../chat/types'

// Keep local history intact. The channel preview only shows a finished public answer.
export function finalChannelText(turn?: Pick<Turn, 'status' | 'finish_reason' | 'blocks'>) {
  if (!turn || (turn.status !== 'completed' && turn.status !== 'done') || turn.finish_reason !== 'stop') return ''
  for (let i = turn.blocks.length - 1; i >= 0; i--) {
    const block = turn.blocks[i]
    if (block.type === 'tool_call' || block.type === 'tool_result') break
    if (block.type === 'text' && block.text?.trim()) return block.text
  }
  return ''
}

export const deliveryLabels: Record<string, string> = {
  accepted: '等待处理', generating: '正在执行', ready: '等待回发', sending: '正在回发',
  submitted: '已提交 · 无回执', confirmed: '已确认收到', sent: '已发送', failed: '生成失败', send_failed: '已执行，回发失败',
  expired: '消息已过期', canceled: '已取消', interrupted: '执行中断', unknown: '发送结果待确认',
}

export const connectionLabels: Record<string, string> = {
  unbound: '未接入', connecting: '连接中', connected: '已连接', paused: '已暂停',
  blocked: '连接受阻', reconnecting: '重连中', session_expired: '授权已失效',
  reload: '已恢复默认 Skill', reset: '已开启新会话', ignored: '已忽略不支持的消息',
}

export const reasons: Record<string, string> = {
  network: '网络暂时不可用', secret: '请检查本地密钥', model: '请重新选择支持工具调用的模型',
  session_expired: '请用原账号重新扫码', host: '未受信任的微信服务地址', queue: '等待消息队列释放空间',
  missing_cursor: '微信未返回同步游标', storage: '请检查本地存储', protocol: '微信返回了无法识别的数据',
  truncated: '回发已截短，完整回答见对话', generation: '请检查模型服务与会话详情', empty_answer: '没有可回发的文字', rejected: '微信拒绝接收回复',
}
