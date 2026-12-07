import { useCallback, useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import {
  InstanceProgress,
  InstanceService,
  InstancesChanged,
  LimaInstall,
  type Info,
  type Instance,
  type Progress,
  type Snapshot,
} from '@/lib/api'
import { errorMessage } from '@/lib/format'

// Start progress is kept this long after its last update; after that it counts as stale and is
// no longer shown.
const PROGRESS_TTL_MS = 20_000

// The download of Lima by the app when no limactl is found.
export interface LimaInstallState {
  // The progress while downloading or extracting; null when nothing is in progress. A total of 0
  // means the size is unknown.
  progress: { phase: string; done: number; total: number } | null
  // Why the latest download failed.
  error: string | null
  start: () => void
  cancel: () => void
}

export interface InstancesState {
  // Whether limactl is available; null until that is known.
  info: Info | null
  // The instances sorted by name; null until the first load has finished.
  instances: Instance[] | null
  // Instances with an operation in progress: instance name -> operation.
  operations: Record<string, string>
  // The latest start progress of each instance. It is kept for as long as the operation runs,
  // even when nothing new has come in for a long time.
  progress: Record<string, Progress>
  // Why loading the instance list failed.
  loadError: string | null
  reload: () => void
  // Asks again whether limactl is available and reads the instances from it; for after the
  // limactl in use was changed.
  refreshInfo: () => void
  install: LimaInstallState
}

export function useInstances(): InstancesState {
  const [info, setInfo] = useState<Info | null>(null)
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null)
  const [progress, setProgress] = useState<Record<string, Progress>>({})
  const [loadError, setLoadError] = useState<string | null>(null)
  const [installProgress, setInstallProgress] = useState<LimaInstallState['progress']>(null)
  const [installError, setInstallError] = useState<string | null>(null)
  const alive = useRef(true)
  const progressTimers = useRef<Record<string, ReturnType<typeof setTimeout>>>({})

  const reload = useCallback(() => {
    InstanceService.List()
      .then((next) => {
        if (alive.current) {
          setSnapshot(next)
          setLoadError(null)
        }
      })
      .catch((err) => {
        if (alive.current) {
          setLoadError(errorMessage(err))
        }
      })
  }, [])

  // Queries whether limactl is available and, when it is, loads the instance list as well. Done
  // once at start-up and once more when Lima has been downloaded.
  const refreshInfo = useCallback(() => {
    InstanceService.Info()
      .then((next) => {
        if (!alive.current) {
          return
        }
        setInfo(next)
        if (next.available) {
          reload()
        }
        // The download began before this page was opened (for example the page was reloaded during the
        // download): show it as in progress and wait for the next event for the actual numbers.
        if (next.installing) {
          setInstallProgress((current) => current ?? { phase: 'downloading', done: 0, total: next.download?.size ?? 0 })
        }
      })
      .catch((err) => {
        if (alive.current) {
          setInfo({
            available: false,
            binary: '',
            version: '',
            error: errorMessage(err),
            platform: '',
            download: null,
            installing: false,
          })
        }
      })
  }, [reload])

  const downloadSize = info?.download?.size ?? 0
  const startInstall = useCallback(() => {
    setInstallError(null)
    // Give feedback at once, without waiting for the first progress event.
    setInstallProgress({ phase: 'downloading', done: 0, total: downloadSize })
    // The result comes back from this call and also arrives as an event; both do the same thing,
    // so it does not matter which is first.
    InstanceService.InstallLima()
      .then(() => {
        if (alive.current) {
          setInstallProgress(null)
          refreshInfo()
        }
      })
      .catch((err) => {
        if (alive.current) {
          setInstallProgress(null)
          setInstallError(errorMessage(err))
        }
      })
  }, [refreshInfo, downloadSize])

  const cancelInstall = useCallback(() => {
    // The outcome of the cancellation shows in what InstallLima returns and in the events; nothing
    // to handle here.
    InstanceService.CancelLimaInstall().catch(() => {})
  }, [])

  useEffect(() => {
    alive.current = true
    const timers = progressTimers.current

    refreshInfo()

    const offInstall = Events.On(LimaInstall, (event) => {
      const update = event.data
      switch (update.phase) {
        case 'done':
          setInstallProgress(null)
          setInstallError(null)
          refreshInfo()
          break
        case 'failed':
          setInstallProgress(null)
          setInstallError((current) => current ?? update.error)
          break
        case 'cancelled':
          setInstallProgress(null)
          break
        default:
          setInstallProgress({ phase: update.phase, done: update.done, total: update.total })
      }
    })

    const offChanged = Events.On(InstancesChanged, (event) => {
      setSnapshot(event.data)
      setLoadError(null)
    })

    const dropProgress = (name: string) => {
      clearTimeout(timers[name])
      delete timers[name]
      setProgress((current) => {
        const { [name]: _dropped, ...rest } = current
        return rest
      })
    }

    const offProgress = Events.On(InstanceProgress, (event) => {
      const update = event.data
      // Once the last step is done the progress means nothing any more. It is cleared at once, so
      // that the next operation does not begin by showing the result of the previous one.
      if (update.done && update.step >= update.total) {
        dropProgress(update.instance)
        return
      }
      setProgress((current) => ({ ...current, [update.instance]: update }))
      clearTimeout(timers[update.instance])
      timers[update.instance] = setTimeout(() => dropProgress(update.instance), PROGRESS_TTL_MS)
    })

    return () => {
      alive.current = false
      offInstall()
      offChanged()
      offProgress()
      for (const name of Object.keys(timers)) {
        clearTimeout(timers[name])
        delete timers[name]
      }
    }
  }, [refreshInfo])

  const instances = snapshot
    ? [...(snapshot.instances ?? [])].sort((a, b) => a.name.localeCompare(b.name))
    : null

  const operations: Record<string, string> = {}
  for (const [name, operation] of Object.entries(snapshot?.operations ?? {})) {
    if (operation) {
      operations[name] = operation
    }
  }

  // Events are the fastest source. But a step can go on for minutes without a new event, and what
  // an event brought is cleared after a while; then the copy that comes with the snapshot from
  // the backend is used, which stays until the operation ends.
  const mergedProgress: Record<string, Progress> = {}
  for (const [name, entry] of Object.entries(snapshot?.progress ?? {})) {
    if (entry) {
      mergedProgress[name] = entry
    }
  }
  Object.assign(mergedProgress, progress)

  const install: LimaInstallState = {
    progress: installProgress,
    error: installError,
    start: startInstall,
    cancel: cancelInstall,
  }
  return { info, instances, operations, progress: mergedProgress, loadError, reload, refreshInfo, install }
}
