import type { TurnStatus } from './types'

// 服务端状态（running/completed/interrupted/canceled/failed）与本地流状态
// （streaming/done/error/stopped）在展示层合并判断，避免各处重复判断字符串。
export const isRunningStatus = (status?: TurnStatus) => status === 'streaming' || status === 'running'
export const isFailedStatus = (status?: TurnStatus) => status === 'error' || status === 'failed'
// interrupted 是断联/超时；canceled 是用户主动停止（本地未保存的 stopped 同理）。
export const isInterruptedStatus = (status?: TurnStatus) => status === 'interrupted'
export const isCanceledStatus = (status?: TurnStatus) => status === 'stopped' || status === 'canceled'
export const isIncompleteStatus = (status?: TurnStatus) => isFailedStatus(status) || isInterruptedStatus(status) || isCanceledStatus(status)
export const isCompleteStatus = (status?: TurnStatus) => status === undefined || status === 'done' || status === 'completed'
// 服务端已持久化的状态；本地临时失败轮次（error/stopped）由前端丢弃，不占用轮次索引。
export const isPersistedStatus = (status?: TurnStatus) =>
  status === undefined || status === 'running' || status === 'completed' || status === 'interrupted' || status === 'canceled' || status === 'failed'

// 实时错误帧与历史回查共用固定提示。旧记录缺少分类时不推断原因。
const failureMessages = new Map<string, string>([
  ['summary_failed', '上下文压缩失败，原始历史已保留。请检查模型服务后在本会话继续。'],
  ['summary_incomplete', '模型未返回完整摘要，已保留原始历史。可换用上下文窗口更大的模型继续。'],
  ['summary_interrupted', '上下文压缩中断，原始历史已保留。可在本会话继续。'],
  ['summary_timeout', '等待模型生成摘要超时，原始历史已保留。可稍后继续。'],
  ['context_budget', '上下文空间不足。请精简输入、引用或指令，或换用窗口更大的模型。'],
  ['reference_failed', '引用内容读取失败，请检查引用的文件或目录。'],
  ['model_timeout', '等待模型响应超时。请检查连接后继续。'],
  ['request_interrupted', '本轮请求中断，已保留收到的内容。'],
  ['stream_incomplete', '模型响应提前结束，已保留收到的内容。'],
  ['output_limit', '本轮达到模型输出上限。可要求分步完成任务。'],
  ['provider_rate_limit', '模型服务已限流，请稍后继续。'],
  ['provider_access', '模型服务拒绝访问，请检查凭据和模型权限。'],
  ['provider_quota', '模型服务拒绝计费，请检查余额或套餐额度。'],
  ['provider_request', '模型服务拒绝了请求，请检查模型配置和输入大小。'],
  ['provider_unavailable', '模型服务暂时不可用，请稍后继续。'],
  ['network_failed', '无法连接模型服务，请检查网络后继续。'],
  ['storage_failed', '保存本轮结果失败，请重新加载历史确认保存状态。'],
])

export const chatFailureMessage = (reason: unknown) => typeof reason === 'string' ? failureMessages.get(reason) : undefined
