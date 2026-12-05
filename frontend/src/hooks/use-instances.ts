import { useCallback, useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import {
  InstanceProgress,
  InstanceService,
  InstancesChanged,
  type Info,
  type Instance,
  type Progress,
  type Snapshot,
} from '@/lib/api'
import { errorMessage } from '@/lib/format'

// 启动进度在最后一次更新后保留这么久；之后认为它已经过时，不再显示。
const PROGRESS_TTL_MS = 20_000

export interface InstancesState {
  // limactl 的可用情况；还没查到时为 null。
  info: Info | null
  // 按名称排序的实例；首次加载完成前为 null。
  instances: Instance[] | null
  // 正在执行操作的实例：实例名 -> 操作。
  operations: Record<string, string>
  // 各实例最近一次启动进度。
  progress: Record<string, Progress>
  // 加载实例列表失败的原因。
  loadError: string | null
  reload: () => void
}

export function useInstances(): InstancesState {
  const [info, setInfo] = useState<Info | null>(null)
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null)
  const [progress, setProgress] = useState<Record<string, Progress>>({})
  const [loadError, setLoadError] = useState<string | null>(null)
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

  useEffect(() => {
    alive.current = true
    const timers = progressTimers.current

    InstanceService.Info()
      .then((next) => {
        if (!alive.current) {
          return
        }
        setInfo(next)
        if (next.available) {
          reload()
        }
      })
      .catch((err) => {
        if (alive.current) {
          setInfo({ available: false, binary: '', version: '', error: errorMessage(err) })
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
      offChanged()
      offProgress()
      for (const name of Object.keys(timers)) {
        clearTimeout(timers[name])
        delete timers[name]
      }
    }
  }, [reload])

  const instances = snapshot
    ? [...(snapshot.instances ?? [])].sort((a, b) => a.name.localeCompare(b.name))
    : null

  const operations: Record<string, string> = {}
  for (const [name, operation] of Object.entries(snapshot?.operations ?? {})) {
    if (operation) {
      operations[name] = operation
    }
  }

  return { info, instances, operations, progress, loadError, reload }
}
