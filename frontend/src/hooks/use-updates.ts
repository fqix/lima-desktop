import { useEffect, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { SettingsService, UpdatesChanged, type UpdateStatus } from '@/lib/api'

// What the app knows about new versions of itself and of Lima: read once without looking
// anything up, then kept up to date by the updates:changed event, which the backend sends when
// a check starts and when it ends. null until the first answer.
export function useUpdates(): UpdateStatus | null {
  const [status, setStatus] = useState<UpdateStatus | null>(null)

  useEffect(() => {
    let alive = true
    SettingsService.Updates().then(
      (next) => alive && setStatus((current) => current ?? next),
      // Not knowing is not worth an error message: the settings page shows the details.
      () => undefined,
    )
    const off = Events.On(UpdatesChanged, (event) => setStatus(event.data))
    return () => {
      alive = false
      off()
    }
  }, [])

  return status
}
