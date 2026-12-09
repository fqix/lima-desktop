import { useCallback, useState } from 'react'
import { Clipboard } from '@wailsio/runtime'
import { PlusIcon, RefreshCwIcon } from 'lucide-react'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { OutputDialog } from '@/components/output-dialog'
import { PageHeader } from '@/components/page-header'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import type { ClustersState } from '@/hooks/use-clusters'
import type { InstancesState } from '@/hooks/use-instances'
import { useMessages } from '@/i18n'
import { InstanceService, type Instance } from '@/lib/api'
import { notifyError, notifyOk, run } from '@/lib/feedback'
import { formatBytes, shellQuote } from '@/lib/format'
import { CopyDialog } from './copy-dialog'
import { CreateWizard } from './create-wizard'
import { EditDialog } from './edit-dialog'
import { InstanceDetail, type DetailTab } from './instance-detail'
import { InstanceRow, PendingRow, type InstanceAction } from './instance-row'
import { LimaMissing } from './lima-missing'
import { NameDialog } from './name-dialog'
import { SnapshotDialog } from './snapshot-dialog'

type DialogState =
  | { kind: 'create' }
  | { kind: 'delete' | 'factoryReset' | 'forceStop' | 'clone' | 'rename' | 'edit' | 'snapshot' | 'copyFiles'; instance: Instance }
  | { kind: 'output'; title: string; description?: string; text?: string; image?: string }
  | null

// The instance detail being viewed; null shows the instance list.
export interface InstanceView {
  name: string
  tab: DetailTab
}

interface Props {
  state: InstancesState
  clusters: ClustersState
  view: InstanceView | null
  onViewChange: (view: InstanceView | null) => void
  onOpenCluster: (cluster: string) => void
}

export function InstancesPage({ state, clusters, view, onViewChange, onOpenCluster }: Props) {
  const m = useMessages()
  const { info, instances, operations, progress, loadError, reload, install } = state
  const { membership } = clusters
  const [dialog, setDialog] = useState<DialogState>(null)
  const close = useCallback(() => setDialog(null), [])

  const handleAction = useCallback((action: InstanceAction, instance: Instance) => {
    const { name } = instance
    switch (action) {
      case 'detail':
        onViewChange({ name, tab: 'overview' })
        break
      case 'terminal':
        onViewChange({ name, tab: 'terminal' })
        break
      case 'start':
        run(m.instances.actions.start(name), () => InstanceService.Start(name))
        break
      case 'stop':
        run(m.instances.actions.stop(name), () => InstanceService.Stop(name, false))
        break
      case 'restart':
        run(m.instances.actions.restart(name), () => InstanceService.Restart(name))
        break
      case 'shell':
        run(m.instances.actions.openShell(name), () => InstanceService.OpenShell(name))
        break
      case 'copySSH':
        run(
          m.instance.copySSH.action,
          () => Clipboard.SetText(`ssh -F ${shellQuote(instance.sshConfigFile)} ${shellQuote(instance.hostname)}`),
          m.instance.copySSH.done,
        )
        break
      case 'tunnel':
        InstanceService.Tunnel(name).then(
          (text) => setDialog({ kind: 'output', title: m.instances.tunnelTitle(name), description: m.instances.tunnelDescription, text }),
          (err) => notifyError(m.instances.actions.tunnel(name), err),
        )
        break
      case 'screenshot':
        InstanceService.Screenshot(name).then(
          (image) => setDialog({ kind: 'output', title: m.instances.screenshotTitle(name), image }),
          (err) => notifyError(m.instances.actions.screenshot(name), err),
        )
        break
      case 'protect':
        run(m.instances.actions.protect(name), () => InstanceService.SetProtected(name, true), m.instances.done.protected(name))
        break
      case 'unprotect':
        run(m.instances.actions.unprotect(name), () => InstanceService.SetProtected(name, false), m.instances.done.unprotected(name))
        break
      case 'autostartOn':
        run(m.instances.actions.enableAutostart(name), () => InstanceService.SetAutostart(name, true), m.instances.done.autostartEnabled(name))
        break
      case 'autostartOff':
        run(m.instances.actions.disableAutostart(name), () => InstanceService.SetAutostart(name, false), m.instances.done.autostartDisabled(name))
        break
      default:
        // The other actions need input or a confirmation first.
        setDialog({ kind: action, instance })
    }
  }, [onViewChange, m])

  const unavailable = info !== null && !info.available
  // Names that are being created or cloned and are not in the list yet.
  const known = new Set((instances ?? []).map((instance) => instance.name))
  const pending = Object.entries(operations).filter(([name]) => !known.has(name))
  const empty = instances !== null && instances.length === 0 && pending.length === 0

  return (
    <>
      {view !== null && (
        <InstanceDetail
          key={view.name}
          name={view.name}
          instance={(instances ?? []).find((instance) => instance.name === view.name)}
          tab={view.tab}
          onTabChange={(tab) => onViewChange({ name: view.name, tab })}
          operation={operations[view.name]}
          progress={progress[view.name]}
          membership={membership[view.name]}
          onBack={() => onViewChange(null)}
          onAction={handleAction}
          onOpenCluster={onOpenCluster}
        />
      )}

      {view === null && (
        <>
          <PageHeader title={m.instances.title} description={instances ? m.instances.count(instances.length) : undefined}>
            <Button variant="outline" size="sm" disabled={!info?.available} onClick={reload}>
              <RefreshCwIcon />
              {m.common.refresh}
            </Button>
            <Button size="sm" disabled={!info?.available} onClick={() => setDialog({ kind: 'create' })}>
              <PlusIcon />
              {m.instances.create}
            </Button>
          </PageHeader>

          {/* The table fits whatever width the page has, so the page only ever scrolls downwards.
              @container: the columns of the table go by the width of this area, which also changes
              when the sidebar is collapsed. */}
          <div className="@container flex-1 overflow-x-hidden overflow-y-auto p-4">
            {loadError && (
              <Alert variant="destructive" className="mb-4">
                <AlertTitle>{m.instances.loadFailed}</AlertTitle>
                <AlertDescription className="select-text break-all whitespace-pre-wrap">{loadError}</AlertDescription>
              </Alert>
            )}

            {unavailable && <LimaMissing info={info} install={install} />}

            {!unavailable && instances === null && !loadError && (
              <p className="mt-[12vh] text-center text-xs text-muted-foreground">{m.instances.loading}</p>
            )}

            {empty && (
              <div className="mx-auto mt-[12vh] max-w-md text-center">
                <h2 className="mb-2 text-base font-semibold">{m.instances.emptyTitle}</h2>
                <p className="mb-4 text-xs text-muted-foreground">{m.instances.emptyHint}</p>
                <Button onClick={() => setDialog({ kind: 'create' })}>
                  <PlusIcon />
                  {m.instances.create}
                </Button>
              </div>
            )}

            {instances !== null && !empty && (
              <div className="rounded-lg border">
                <Table>
                  <TableHeader>
                    <TableRow>
                      {/* The name column takes the width that is left over; see InstanceRow. */}
                      <TableHead className="w-full">{m.common.name}</TableHead>
                      <TableHead>{m.common.status}</TableHead>
                      <TableHead>{m.common.spec}</TableHead>
                      <TableHead className="@max-3xl:hidden">SSH</TableHead>
                      <TableHead className="text-right">{m.common.actions}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {pending.map(([name, operation]) => (
                      <PendingRow key={name} name={name} operation={operation} />
                    ))}
                    {instances.map((instance) => (
                      <InstanceRow
                        key={instance.name}
                        instance={instance}
                        operation={operations[instance.name]}
                        progress={progress[instance.name]}
                        membership={membership[instance.name]}
                        onAction={handleAction}
                      />
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
          </div>
        </>
      )}

      {dialog?.kind === 'create' && (
        <CreateWizard existingNames={[...known, ...pending.map(([name]) => name)]} onClose={close} />
      )}

      {dialog?.kind === 'delete' && (
        <ConfirmDialog
          title={m.instances.deleteTitle(dialog.instance.name)}
          description={m.instances.deleteDescription(formatBytes(dialog.instance.disk))}
          confirmLabel={m.common.delete}
          requireText={dialog.instance.name}
          destructive
          onClose={close}
          onConfirm={() => {
            const { name } = dialog.instance
            run(m.instances.actions.delete(name), () => InstanceService.Delete(name, false), m.instances.done.deleted(name))
            close()
          }}
        />
      )}

      {dialog?.kind === 'factoryReset' && (
        <ConfirmDialog
          title={m.instances.factoryResetTitle(dialog.instance.name)}
          description={m.instances.factoryResetDescription}
          confirmLabel={m.instances.factoryResetConfirm}
          requireText={dialog.instance.name}
          destructive
          onClose={close}
          onConfirm={() => {
            const { name } = dialog.instance
            run(m.instances.actions.factoryReset(name), () => InstanceService.FactoryReset(name), m.instances.done.factoryReset(name))
            close()
          }}
        />
      )}

      {dialog?.kind === 'forceStop' && (
        <ConfirmDialog
          title={m.instances.forceStopTitle(dialog.instance.name)}
          description={m.instances.forceStopDescription}
          confirmLabel={m.instances.forceStopConfirm}
          destructive
          onClose={close}
          onConfirm={() => {
            const { name } = dialog.instance
            run(m.instances.actions.forceStop(name), () => InstanceService.Stop(name, true))
            close()
          }}
        />
      )}

      {(dialog?.kind === 'clone' || dialog?.kind === 'rename') && (
        <NameDialog
          mode={dialog.kind}
          instance={dialog.instance}
          existingNames={[...known]}
          onClose={close}
        />
      )}

      {dialog?.kind === 'edit' && <EditDialog instance={dialog.instance} onClose={close} />}
      {dialog?.kind === 'snapshot' && <SnapshotDialog instance={dialog.instance} onClose={close} />}
      {dialog?.kind === 'copyFiles' && (
        <CopyDialog
          instance={dialog.instance}
          onClose={close}
          onDone={(text) => {
            notifyOk(m.instances.done.filesCopied)
            if (text.trim()) {
              setDialog({ kind: 'output', title: m.instances.copyOutputTitle, text })
            } else {
              close()
            }
          }}
        />
      )}

      {dialog?.kind === 'output' && (
        <OutputDialog
          title={dialog.title}
          description={dialog.description}
          text={dialog.text}
          image={dialog.image}
          onClose={close}
        />
      )}
    </>
  )
}
