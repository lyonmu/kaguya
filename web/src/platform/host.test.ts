/// <reference types="node" />
import { afterEach, describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { copyText, openExternal, desktopApiBase, isDesktopLocation, parseDesktopApiPrefix } from './host'

const originalFetch = globalThis.fetch
const originalLocation = Object.getOwnPropertyDescriptor(globalThis, 'location')
const originalNavigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator')
const originalOpen = Object.getOwnPropertyDescriptor(globalThis, 'open')
afterEach(() => {
  globalThis.fetch = originalFetch
  for (const [key, descriptor] of [['location', originalLocation], ['navigator', originalNavigator], ['open', originalOpen]] as const) {
    if (descriptor) Object.defineProperty(globalThis, key, descriptor)
    else Reflect.deleteProperty(globalThis, key)
  }
})

function useDesktopLocation(hash = '#api-prefix=%2Fkaguya%2Fapi') {
  Object.defineProperty(globalThis, 'location', {
    configurable: true,
    writable: true,
    value: { protocol: 'wails:', hostname: 'localhost', hash },
  })
}

describe('desktop host detection', () => {
  it('only treats the native scheme as desktop', () => {
    assert.equal(isDesktopLocation({ protocol: 'wails:', hostname: 'localhost', hash: '' }), true)
    assert.equal(isDesktopLocation({ protocol: 'http:', hostname: 'localhost', hash: '' }), false)
    assert.equal(isDesktopLocation({ protocol: 'https:', hostname: '127.0.0.1', hash: '' }), false)
    assert.equal(isDesktopLocation({ protocol: 'wails:', hostname: 'example.com', hash: '' }), false)
  })

  it('parses the injected prefix and rejects illegal values', () => {
    for (const prefix of ['/kaguya/api','/api','/custom/v1','/A.1_~-']) {
      assert.deepEqual(parseDesktopApiPrefix('#api-prefix=' + encodeURIComponent(prefix)), { ok: true, prefix })
    }
    for (const prefix of ['','kaguya/api','/','/a//b','/a/','/a/./b','/a/../b','/a..b','/a?x=1','/a#b','/a\\b','/a b','/a%20b','/a:b','/中文','/wails','/wails/x','/__desktop','/__desktop/x','/assets','/assets/x','/kaguya-favicon.webp','/kaguya-favicon.webp/x']) {
      assert.equal(parseDesktopApiPrefix('#api-prefix=' + encodeURIComponent(prefix)).ok, false, prefix)
    }
    for (const hash of [
      '',
      '#other=1',
      '#api-prefix=',
      '#api-prefix=kaguya%2Fapi',
      '#api-prefix=%2F',
      '#api-prefix=%2Fkaguya%2F',
      '#api-prefix=%2Fa%2F%2Fb',
      '#api-prefix=%2Fa%2F..%2Fb',
      '#api-prefix=%2Fa%3Fx%3D1',
      '#api-prefix=%2Fwails',
      '#api-prefix=%2F__desktop',
      '#api-prefix=%2Fassets',
      '#api-prefix=%2Fkaguya-favicon.webp',
    ]) {
      const result = parseDesktopApiPrefix(hash)
      assert.equal(result.ok, false, `accepted ${hash}`)
    }
  })

  it('never falls back to an external base when the prefix is invalid', () => {
    useDesktopLocation('#api-prefix=')
    const resolved = desktopApiBase()
    assert.equal(resolved.ok, false)
  })

  it('posts native system operations instead of using browser APIs', async () => {
    useDesktopLocation()
    const calls: Array<{ url: string; init?: RequestInit }> = []
    globalThis.fetch = (async (url, init) => {
      calls.push({ url: String(url), init: init as RequestInit })
      return Response.json({ code: 100000, data: { ok: true }, message: '操作成功' })
    }) as typeof fetch

    await copyText('你好')
    assert.equal(calls[0].url, '/__desktop/clipboard')
    assert.equal(calls[0].init?.method, 'POST')
    assert.deepEqual(JSON.parse(String(calls[0].init?.body)), { text: '你好' })
    const headers = (calls[0].init?.headers ?? {}) as Record<string, string>
    assert.equal(headers['Content-Type'], 'application/json')

    globalThis.fetch = (async (url, init) => {
      calls.push({ url: String(url), init: init as RequestInit })
      return Response.json({ code: 100000, data: { ok: true }, message: '操作成功' })
    }) as typeof fetch
    await openExternal('https://example.com/docs')
    assert.equal(calls[1].url, '/__desktop/open-external')
    assert.deepEqual(JSON.parse(String(calls[1].init?.body)), { url: 'https://example.com/docs' })
  })

  it('surfaces native failures instead of reporting success', async () => {
    useDesktopLocation()
    globalThis.fetch = (async () => new Response(JSON.stringify({ code: 100007, message: '服务内部错误' }), { status: 500 })) as typeof fetch
    await assert.rejects(copyText('x'), /服务内部错误/)
  })

  it('rejects system operations outside a trusted window without side effects', async () => {
    let calls = 0
    const unexpected = () => { calls++; throw new Error('unexpected call') }
    globalThis.fetch = unexpected as typeof fetch
    Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { clipboard: { writeText: unexpected } } })
    Object.defineProperty(globalThis, 'open', { configurable: true, value: unexpected })
    for (const protocol of ['http:', 'https:', 'wails:']) {
      Object.defineProperty(globalThis, 'location', { configurable: true, value: { protocol, hostname: 'localhost', hash: '' } })
      await assert.rejects(copyText('x'), { kind: 'protocol' })
      await assert.rejects(openExternal('https://example.com'), { kind: 'protocol' })
    }
    assert.equal(calls, 0)
  })
})
