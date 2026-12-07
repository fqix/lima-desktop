import { useCallback, useEffect, useMemo, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { ClusterService, ClustersChanged, type Cluster } from '@/lib/api'

// What an instance is within a cluster.
export interface Membership {
  cluster: string
  role: 'control-plane' | 'worker'
}

export interface ClustersState {
  // null until the first load has finished.
  clusters: Cluster[] | null
  // Instance name -> its cluster and role.
  membership: Record<string, Membership>
  reload: () => void
}

// The cluster list: fetched once, then kept up to date by the clusters:changed event of the
// backend.
export function useClusters(enabled: boolean): ClustersState {
  const [clusters, setClusters] = useState<Cluster[] | null>(null)

  const reload = useCallback(() => {
    ClusterService.List().then(
      (next) => setClusters(next ?? []),
      // When it cannot be read, act as if there were no clusters, so that the instances page stays
      // usable.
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
