/// <reference types="node" />
import { afterEach, describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { buildUrl, ApiRequestError } from './http'
import { request } from './transport'
import { openStream } from './stream'

const originalFetch = globalThis.fetch
const originalLocation = Object.getOwnPropertyDescriptor(globalThis, 'location')
afterEach(() => {
  globalThis.fetch = originalFetch
  if (originalLocation) Object.defineProperty(globalThis, 'location', originalLocation)
  else Reflect.deleteProperty(globalThis, 'location')
})

function useDesktopLocation(hash = '#api-prefix=%2Fkaguya%2Fapi') {
  Object.defineProperty(globalThis, 'location', {
    configurable: true,
    writable: true,
    value: { protocol: 'wails:', hostname: 'localhost', hash },
  })
}

describe('desktop api base', () => {
  it('uses the native relative prefix for normal requests and SSE', async () => {
    useDesktopLocation()
    assert.equal(buildUrl('/v1/system/info'), '/kaguya/api/v1/system/info')
    assert.equal(buildUrl('/v1/chat/conversation/page', { page: 1 }), '/kaguya/api/v1/chat/conversation/page?page=1')

    const { streamChat } = await import('../features/chat/api')
    let requested = ''
    globalThis.fetch = (async (url, init) => {
      requested = String(url)
      assert.equal(init?.method, 'POST')
      return new Response('data: {"code":100000,"data":{"chat":{"id":"1","flag":"done"}}}\n\n', {
        headers: { 'Content-Type': 'text/event-stream' },
      })
    }) as typeof fetch
    await streamChat('1', '你好', new AbortController().signal, () => {})
    assert.equal(requested, '/kaguya/api/v1/chat/sse')
  })

  it('uses the injected custom prefix', () => {
    useDesktopLocation('#api-prefix=%2Fcustom%2Fv1')
    assert.equal(buildUrl('/v1/system/info'), '/custom/v1/v1/system/info')
  })

  it('rejects missing or illegal prefixes before REST or SSE fetch', async () => {
    let calls = 0
    globalThis.fetch = (async () => { calls++; throw new Error('unexpected fetch') }) as typeof fetch
    for (const hash of [undefined, '', '#api-prefix=%2Fwails', '#api-prefix=https://localhost']) {
      if (hash === undefined) Reflect.deleteProperty(globalThis, 'location')
      else useDesktopLocation(hash)
      const rejected = (error: unknown) => error instanceof ApiRequestError && error.kind === 'protocol'
      assert.throws(() => buildUrl('/v1/system/info'), rejected)
      await assert.rejects(request('GET', '/v1/system/info'), rejected)
      await assert.rejects(openStream('/v1/chat/sse'), rejected)
      await assert.rejects(openStream('/v1/events', { method: 'GET' }), rejected)
    }
    assert.equal(calls, 0)
  })
})
