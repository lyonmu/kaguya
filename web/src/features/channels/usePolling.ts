import { useEffect, useState } from 'react'

// A single request owns each timer. Never let a late response overwrite a new revision.
export function usePolling<T>(read: (signal: AbortSignal) => Promise<T>, key: string, interval = 5000, immediate = true) {
  const [data, setData] = useState<T>()
  const [error, setError] = useState<{ key: string; message: string }>()
  useEffect(() => {
    if (!key) return
    const controller = new AbortController()
    let timer: number | undefined
    let loading = false
    const refresh = async () => {
      if (loading || document.hidden || controller.signal.aborted) return
      loading = true
      window.clearTimeout(timer)
      try {
        const result = await read(controller.signal)
        if (!controller.signal.aborted) {
          setData(result)
          setError(undefined)
        }
      } catch (e) {
        if (!controller.signal.aborted) setError({ key, message: e instanceof Error ? e.message : '加载失败' })
      } finally {
        loading = false
        if (!controller.signal.aborted) timer = window.setTimeout(refresh, interval)
      }
    }
    if (immediate) void refresh()
    else timer = window.setTimeout(refresh, interval)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      controller.abort()
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [read, key, interval, immediate])
  return { data, error: error?.key === key ? error.message : '' }
}
