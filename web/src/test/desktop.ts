import { afterEach, beforeEach } from 'node:test'

/** 仅测试使用。每条用例单独安装原生 location，并还原宿主属性及网络 mock。 */
export function installDesktopFixture() {
  let location: PropertyDescriptor | undefined
  let fetch: PropertyDescriptor | undefined
  beforeEach(() => {
    location = Object.getOwnPropertyDescriptor(globalThis, 'location')
    fetch = Object.getOwnPropertyDescriptor(globalThis, 'fetch')
    Object.defineProperty(globalThis, 'location', {
      configurable: true, writable: true,
      value: new URL('wails://localhost/#api-prefix=%2Fkaguya%2Fapi'),
    })
  })
  afterEach(() => {
    for (const [key, descriptor] of [['location', location], ['fetch', fetch]] as const) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor)
      else Reflect.deleteProperty(globalThis, key)
    }
  })
}
