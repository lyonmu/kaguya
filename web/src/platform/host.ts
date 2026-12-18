import { SUCCESS_CODE } from '../api/codes'
import { ApiRequestError, isAbortError } from '../api/errors'

export const DESKTOP_PROTOCOL = 'wails:'
export const DESKTOP_HOSTNAME = 'localhost'
export const API_PREFIX_PARAM = 'api-prefix'
export const NATIVE_ROUTE_PREFIX = '/__desktop'

export interface HostLocation {
  protocol: string
  hostname: string
  hash: string
  port?: string
}

export type PrefixResult = { ok: true; prefix: string } | { ok: false; error: string }

const PREFIX_PATTERN = /^\/[A-Za-z0-9._~\-/]+$/
const RESERVED_PATHS = ['/wails', NATIVE_ROUTE_PREFIX, '/assets', '/kaguya-favicon.webp']

export function isDesktopLocation(location: HostLocation): boolean {
  return location.protocol === DESKTOP_PROTOCOL && location.hostname === DESKTOP_HOSTNAME && !location.port
}

export function isDesktop(): boolean {
  return typeof globalThis.location !== 'undefined' && isDesktopLocation(globalThis.location)
}

function overlaps(a: string, b: string): boolean {
  return a === b || a.startsWith(`${b}/`) || b.startsWith(`${a}/`)
}

/**
 * 解析宿主通过 fragment 注入的 API 前缀。只接受规范本地路径，
 * 非法配置返回错误而不是退回外部地址。
 */
export function parseDesktopApiPrefix(hash: string): PrefixResult {
  const rawHash = hash.startsWith('#') ? hash.slice(1) : hash
  const prefix = new URLSearchParams(rawHash).get(API_PREFIX_PARAM)
  if (prefix === null || prefix === '') {
    return { ok: false, error: '桌面配置缺少 API 前缀' }
  }
  if (!PREFIX_PATTERN.test(prefix) || prefix.includes('//') || prefix.includes('..')) {
    return { ok: false, error: '桌面配置的 API 前缀不是合法的本地路径' }
  }
  if (prefix === '/' || prefix.endsWith('/')) {
    return { ok: false, error: '桌面配置的 API 前缀不能指向根路径或以斜杠结尾' }
  }
  const segments = prefix.split('/').slice(1)
  if (segments.some(segment => segment === '' || segment === '.' || segment === '..')) {
    return { ok: false, error: '桌面配置的 API 前缀包含越级路径' }
  }
  if (RESERVED_PATHS.some(reserved => overlaps(prefix, reserved))) {
    return { ok: false, error: '桌面配置的 API 前缀与保留路径冲突' }
  }
  return { ok: true, prefix }
}

/** desktopApiBase 返回原生窗口提供的 API 前缀。 */
export function desktopApiBase(): PrefixResult {
  if (!isDesktop()) {
    return { ok: false, error: '当前页面不是 Kaguya Desktop 窗口' }
  }
  return parseDesktopApiPrefix(globalThis.location.hash)
}

async function postNative(path: string, body: unknown): Promise<void> {
  const base = desktopApiBase()
  if (!base.ok) throw new ApiRequestError(base.error)
  let response: Response
  try {
    response = await fetch(`${NATIVE_ROUTE_PREFIX}/${path}`, {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      credentials: 'same-origin',
      body: JSON.stringify(body),
    })
  } catch (error) {
    if (isAbortError(error)) throw error
    throw new ApiRequestError('无法连接到桌面宿主', { kind: 'network' })
  }
  let payload: unknown
  try {
    payload = await response.json()
  } catch (error) {
    if (isAbortError(error)) throw error
    throw new ApiRequestError('桌面宿主返回了无法解析的响应', {
      status: response.status,
      kind: response.ok ? 'protocol' : 'http',
    })
  }
  const envelope = typeof payload === 'object' && payload !== null ? (payload as { code?: unknown; message?: unknown }) : undefined
  const code = typeof envelope?.code === 'number' ? envelope.code : undefined
  if (!response.ok || code !== SUCCESS_CODE) {
    const message = typeof envelope?.message === 'string' && envelope.message ? envelope.message : '系统操作失败'
    throw new ApiRequestError(message, { code, status: response.status, kind: response.ok ? 'business' : 'http' })
  }
}

export async function copyText(text: string): Promise<void> {
  await postNative('clipboard', { text })
}

export async function openExternal(url: string): Promise<void> {
  await postNative('open-external', { url })
}
