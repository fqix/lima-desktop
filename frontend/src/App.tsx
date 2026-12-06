import { useCallback, useState } from 'react'
import { AppSidebar, type PageId } from '@/components/app-sidebar'
import { SidebarInset, SidebarProvider } from '@/components/ui/sidebar'
import { Toaster } from '@/components/ui/sonner'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useClusters } from '@/hooks/use-clusters'
import { useInstances } from '@/hooks/use-instances'
import { useSystemTheme } from '@/hooks/use-system-theme'
import { DiagnosticsPage } from '@/pages/diagnostics/diagnostics-page'
import { DisksPage } from '@/pages/disks/disks-page'
import type { DetailTab } from '@/pages/instances/instance-detail'
import { InstancesPage, type InstanceView } from '@/pages/instances/instances-page'
import { KubernetesPage } from '@/pages/kubernetes/kubernetes-page'
import { NetworksPage } from '@/pages/networks/networks-page'

function App() {
  useSystemTheme()
  const [page, setPage] = useState<PageId>('instances')
  // 实例页正在看的详情；集群页点虚拟机名字时也会跳到这里。
  const [instanceView, setInstanceView] = useState<InstanceView | null>(null)
  // 从实例页跳到集群页时要突出显示的集群。
  const [focusedCluster, setFocusedCluster] = useState<string | null>(null)

  const state = useInstances()
  const available = state.info?.available ?? false
  const clusters = useClusters(available)

  const navigate = useCallback((next: PageId) => {
    setPage(next)
    setFocusedCluster(null)
    // 再次点击侧边栏的"实例"时回到列表。
    if (next === 'instances') {
      setInstanceView(null)
    }
  }, [])

  const openInstance = useCallback((name: string, tab: DetailTab = 'overview') => {
    setInstanceView({ name, tab })
    setPage('instances')
  }, [])

  const openCluster = useCallback((cluster: string) => {
    setFocusedCluster(cluster)
    setPage('kubernetes')
  }, [])

  return (
    <TooltipProvider>
      <SidebarProvider className="h-full min-h-0">
        <AppSidebar
          page={page}
          onNavigate={navigate}
          info={state.info}
          instanceCount={state.instances?.length ?? null}
          clusterCount={clusters.clusters?.length ?? null}
        />
        <SidebarInset className="min-h-0 min-w-0 overflow-hidden">
          {page === 'instances' && (
            <InstancesPage
              state={state}
              clusters={clusters}
              view={instanceView}
              onViewChange={setInstanceView}
              onOpenCluster={openCluster}
            />
          )}
          {page === 'kubernetes' && (
            <KubernetesPage
              available={available}
              clusters={clusters}
              instances={state.instances}
              operations={state.operations}
              progress={state.progress}
              focus={focusedCluster}
              onOpenInstance={openInstance}
              onRefreshInstances={state.reload}
            />
          )}
          {page === 'disks' && <DisksPage available={available} />}
          {page === 'networks' && <NetworksPage available={available} />}
          {page === 'diagnostics' && <DiagnosticsPage info={state.info} />}
        </SidebarInset>
      </SidebarProvider>
      <Toaster position="bottom-right" />
    </TooltipProvider>
  )
}

export default App
