import { useCallback, useEffect, useState } from 'react'
import { errorMessage } from '@/lib/format'

export interface Resource<T> {
  // 首次加载完成前为 null。
  data: T | null
  error: string | null
  loading: boolean
  reload: () => void
}

// 加载一份后端数据，并提供手动刷新。enabled 为 false 时不发请求（例如 limactl 不可用）。
export function useResource<T>(load: () => Promise<T>, enabled: boolean): Resource<T> {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)
  const [version, setVersion] = useState(0)

  useEffect(() => {
    if (!enabled) {
      return
    }
    let alive = true
    setLoading(true)
    load()
      .then(
        (next) => {
          if (alive) {
            setData(next)
            setError(null)
          }
        },
        (err) => {
          if (alive) {
            setError(errorMessage(err))
          }
        },
      )
      .finally(() => {
        if (alive) {
          setLoading(false)
        }
      })
    return () => {
      alive = false
    }
    // load 由调用方保证稳定（模块级函数或 useCallback），version 用来触发重新加载。
  }, [enabled, load, version])

  const reload = useCallback(() => setVersion((current) => current + 1), [])
  return { data, error, loading, reload }
}
