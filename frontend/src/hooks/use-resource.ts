import { useCallback, useEffect, useState } from 'react'
import { errorMessage } from '@/lib/format'

export interface Resource<T> {
  // null until the first load has finished.
  data: T | null
  error: string | null
  loading: boolean
  reload: () => void
}

// Loads a piece of backend data and offers a manual refresh. No request is made while enabled
// is false (for example when limactl is not available).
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
    // The caller keeps load stable (a module-level function or useCallback); version triggers a
    // reload.
  }, [enabled, load, version])

  const reload = useCallback(() => setVersion((current) => current + 1), [])
  return { data, error, loading, reload }
}
