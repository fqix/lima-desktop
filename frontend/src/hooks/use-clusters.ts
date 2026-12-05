import { useCallback, useEffect, useMemo, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { ClusterService, ClustersChanged, type Cluster } from '@/lib/api'

// 一个实例在集群里的身份。
export interface Membership {
  cluster: string
  role: 'control-plane' | 'worker'
}

export interface ClustersState {
  // 首次加载完成前为 null。
  clusters: Cluster[] | null
  // 实例名 -> 所属集群与角色。
  membership: Record<string, Membership>
  reload: () => void
}

// 集群列表：先主动拉一次，之后靠后端的 clusters:changed 事件保持最新。
export function useClusters(enabled: boolean): ClustersState {
  const [clusters, setClusters] = useState<Cluster[] | null>(null)

  const reload = useCallback(() => {
    ClusterService.List().then(
      (next) => setClusters(next ?? []),
      // 读不到就当作没有集群，不打断实例页的使用。
      () => setClusters([]),
    )
  }, [])

  useEffect(() => {
    if (!enabled) {
      return
    }
    reload()
    return Events.On(ClustersChanged, (event) => setClusters(event.data ?? []))
  }, [enabled, reload])

  const membership = useMemo(() => {
    const map: Record<string, Membership> = {}
    for (const cluster of clusters ?? []) {
      map[cluster.controlPlane] = { cluster: cluster.name, role: 'control-plane' }
      for (const worker of cluster.workers ?? []) {
        map[worker] = { cluster: cluster.name, role: 'worker' }
      }
    }
    return map
  }, [clusters])

  return { clusters, membership, reload }
}
