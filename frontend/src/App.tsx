import { useCallback, useState } from 'react'
import { AppSidebar, type PageId } from '@/components/app-sidebar'
import { SidebarInset, SidebarProvider } from '@/components/ui/sidebar'
import { Toaster } from '@/components/ui/sonner'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useClusters } from '@/hooks/use-clusters'
import { useInstances } from '@/hooks/use-instances'
import { useSystemTheme } from '@/hooks/use-system-theme'
import { useUpdates } from '@/hooks/use-updates'
import { DiagnosticsPage } from '@/pages/diagnostics/diagnostics-page'
import { DisksPage } from '@/pages/disks/disks-page'
import type { DetailTab } from '@/pages/instances/instance-detail'
import { InstancesPage, type InstanceView } from '@/pages/instances/instances-page'
import { KubernetesPage } from '@/pages/kubernetes/kubernetes-page'
import { NetworksPage } from '@/pages/networks/networks-page'
import { SettingsPage } from '@/pages/settings/settings-page'

function App() {
  useSystemTheme()
  const [page, setPage] = useState<PageId>('instances')
  // The detail being viewed on the instances page; clicking a VM name on the clusters page leads
  // here too.
  const [instanceView, setInstanceView] = useState<InstanceView | null>(null)
  // The cluster to highlight when coming to the clusters page from the instances page.
  const [focusedCluster, setFocusedCluster] = useState<string | null>(null)

  const state = useInstances()
  const available = state.info?.available ?? false
  const clusters = useClusters(available)
  const updates = useUpdates()

  const navigate = useCallback((next: PageId) => {
    setPage(next)
    setFocusedCluster(null)
    // Clicking "Instances" in the sidebar again goes back to the list.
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
          updateAvailable={Boolean(updates?.app.available || updates?.lima.available)}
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
          {page === 'settings' && <SettingsPage updates={updates} onLimactlChanged={state.refreshInfo} />}
        </SidebarInset>
      </SidebarProvider>
      <Toaster position="bottom-right" />
    </TooltipProvider>
  )
}

export default App
