import { del, get, post, put } from '../../api/http'

export interface Channel { kind: string; name: string; protocol: string }
export interface Binding {
  binding_id: string
  kind: string
  revision: number
  account_hint: string
  state: string
  model_record_id: string
  model_name: string
  auto_connect: boolean
  conversation_id?: string | null
  pending_count: number
  last_poll_at?: string
  last_error_code?: string
}
export interface Event {
  id: string
  binding_id: string
  kind: string
  category: string
  status: string
  reason_code?: string
  failed: boolean
  at: string
  model_name?: string
  duration_ms: number
  tool_calls: number
  conversation_id?: string
}
export interface Scan {
  session_id: string
  state: string
  qr_payload?: string
  account_hint?: string
  error_code?: string
}

const path = '/v1/system/message-channels'
const qr = `${path}/wechat/qr-sessions`
const session = (sid: string) => `${qr}/${encodeURIComponent(sid)}`
const url = (item: Binding) => `${path}/bindings/${encodeURIComponent(item.binding_id)}`
type List<T> = { items: T[] }

export async function readChannels(signal: AbortSignal) {
  const [catalog, bindings, events] = await Promise.all([
    get<List<Channel>>(`${path}/catalog`, undefined, signal),
    get<List<Binding>>(`${path}/bindings`, undefined, signal),
    get<List<Event>>(`${path}/activities`, { limit: 100 }, signal),
  ])
  return { catalog: catalog.items, bindings: bindings.items, events: events.items }
}
export function scan(item?: Binding) {
  return post<Scan>(qr, item ? { purpose: 'reauth', binding_id: item.binding_id, revision: item.revision } : { purpose: 'bind' })
}
export const scanStatus = (sid: string, signal: AbortSignal) => get<Scan>(session(sid), undefined, signal)
export const cancelScan = (sid: string) => del(session(sid))
export const confirmScan = (sid: string, model: string, auto: boolean) =>
  post<Binding>(`${session(sid)}/confirm`, { model_record_id: model, auto_connect: auto })
export const settings = (item: Binding, model: string, auto: boolean) =>
  put<Binding>(`${url(item)}/settings`, { revision: item.revision, model_record_id: model, auto_connect: auto })
export const connect = (item: Binding, enabled: boolean) =>
  put<Binding>(`${url(item)}/state`, { revision: item.revision, enabled })
export const changeSession = (item: Binding, mode: 'reset' | 'reload') =>
  post<Binding>(`${url(item)}/conversation/${mode}`, { revision: item.revision })
export const unbind = (item: Binding) => del(url(item), { revision: item.revision })
export const markReceived = (event: Event) =>
  put<void>(`${path}/bindings/${encodeURIComponent(event.binding_id)}/activities/${encodeURIComponent(event.id)}/received`)
