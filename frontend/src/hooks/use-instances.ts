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

// 启动进度在最后一次更新后保留这么久；之后认为它已经过时，不再显示。
const PROGRESS_TTL_MS = 20_000

// 找不到 limactl 时，由应用下载 Lima 的过程。
export interface LimaInstallState {
  // 正在下载或解压时的进度；没有在进行时为 null。total 为 0 表示总大小未知。
  progress: { phase: string; done: number; total: number } | null
  // 最近一次下载失败的原因。
  error: string | null
  start: () => void
  cancel: () => void
}

export interface InstancesState {
  // limactl 的可用情况；还没查到时为 null。
  info: Info | null
  // 按名称排序的实例；首次加载完成前为 null。
  instances: Instance[] | null
  // 正在执行操作的实例：实例名 -> 操作。
  operations: Record<string, string>
  // 各实例最近一次启动进度。操作进行期间一直保留，哪怕很久没有新的进展。
  progress: Record<string, Progress>
  // 加载实例列表失败的原因。
  loadError: string | null
  reload: () => void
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

  // 查询 limactl 的可用情况；可用时顺带加载实例列表。启动时查一次，Lima 下载完成后再查一次。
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
        // 下载是在这个页面打开之前开始的（例如下载途中刷新了页面）：先显示为进行中，具体进度等下一个事件。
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
    // 立刻给出反馈，不等第一个进度事件。
    setInstallProgress({ phase: 'downloading', done: 0, total: downloadSize })
    // 结果既会从这里返回，也会通过事件送达；两边做的是同一件事，谁先到都可以。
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
    // 取消的结果由 InstallLima 的返回和事件体现，这里不需要处理。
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
      // 最后一步完成后进度就没有意义了，立即清掉，免得下一次操作开始时还显示上一次的结果。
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

  // 事件来得最快；但一个步骤可能持续几分钟没有新事件，事件带来的那份过一会儿就会被清掉，
  // 这时用后端随快照给出的那份（它一直留到操作结束）。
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
  return { info, instances, operations, progress: mergedProgress, loadError, reload, install }
}
