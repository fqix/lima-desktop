import { useEffect, useRef, useState } from 'react'
import {
  CircleAlertIcon,
  KeyRoundIcon,
  ListTreeIcon,
  MoreHorizontalIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  RotateCwIcon,
  SquareIcon,
  Trash2Icon,
} from 'lucide-react'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { OutputDialog } from '@/components/output-dialog'
import { PageHeader } from '@/components/page-header'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import type { ClustersState } from '@/hooks/use-clusters'
import { lookup, useMessages, type Messages } from '@/i18n'
import { ClusterService, type Cluster, type Instance, type Progress } from '@/lib/api'
import { notifyError, run } from '@/lib/feedback'
import { formatBytes, formatDuration } from '@/lib/format'
import { cn } from '@/lib/utils'
import type { DetailTab } from '@/pages/instances/instance-detail'
import { operationLabel, StatusLabel, statusLabel } from '@/pages/instances/instance-row'
import { ClusterProgress, elapsedSince, useNow } from './cluster-progress'
import { ConnectDialog } from './connect-dialog'
import { CreateClusterWizard } from './create-cluster-wizard'

type DialogState =
  | { kind: 'create' }
  | { kind: 'reset' | 'delete' | 'forget' | 'addWorkers' | 'connect'; cluster: Cluster }
  | { kind: 'removeWorker'; cluster: Cluster; worker: string }
  | { kind: 'output'; title: string; text: string }
  | null

interface Props {
  available: boolean
  clusters: ClustersState
  instances: Instance[] | null
  operations: Record<string, string>
  // The latest start progress of each instance; shown in the checklist while a cluster operation
  // is running.
  progress: Record<string, Progress>
  // The cluster to scroll to and highlight (when coming from the instances page).
  focus: string | null
  onOpenInstance: (name: string, tab?: DetailTab) => void
  // Reads the instance list again; the node states in the cluster cards come from it.
  onRefreshInstances: () => void
}

// Kubernetes clusters: creating and managing multi-node clusters with the k8s template of Lima
// (kubeadm).
export function KubernetesPage({ available, clusters, instances, operations, progress, focus, onOpenInstance, onRefreshInstances }: Props) {
  const m = useMessages()
  const [dialog, setDialog] = useState<DialogState>(null)
  const close = () => setDialog(null)
  const list = clusters.clusters
  const byName = new Map((instances ?? []).map((instance) => [instance.name, instance]))

  const showNodes = (cluster: Cluster) => {
    ClusterService.Nodes(cluster.name).then(
      (text) => setDialog({ kind: 'output', title: m.k8s.nodesTitle(cluster.name), text }),
      (err) => notifyError(m.k8s.actions.readNodes(cluster.name), err),
    )
  }

  return (
    <>
      <PageHeader title="Kubernetes" description={list ? m.k8s.count(list.length) : undefined}>
        <Button
          variant="outline"
          size="sm"
          disabled={!available}
          onClick={() => {
            // The cluster records and the node states come from two different calls; refresh both.
            clusters.reload()
            onRefreshInstances()
          }}
        >
          <RefreshCwIcon />
          {m.common.refresh}
        </Button>
        <Button size="sm" disabled={!available} onClick={() => setDialog({ kind: 'create' })}>
          <PlusIcon />
          {m.k8s.create}
        </Button>
      </PageHeader>

      {/* As on the instances page: the cards fit the width, and the page only scrolls downwards. */}
      <div className="@container flex-1 space-y-4 overflow-x-hidden overflow-y-auto p-4">
        {list !== null && list.length === 0 && (
          <div className="mx-auto mt-[12vh] max-w-md text-center">
            <h2 className="mb-2 text-base font-semibold">{m.k8s.emptyTitle}</h2>
            <p className="mb-4 text-xs text-muted-foreground">
              {m.k8s.emptyHint}
            </p>
            <Button disabled={!available} onClick={() => setDialog({ kind: 'create' })}>
              <PlusIcon />
              {m.k8s.create}
            </Button>
          </div>
        )}

        {(list ?? []).map((cluster) => (
          <ClusterCard
            key={cluster.name}
            cluster={cluster}
            instances={byName}
            operations={operations}
            progress={progress}
            highlighted={focus === cluster.name}
            onOpenInstance={onOpenInstance}
            onShowNodes={() => showNodes(cluster)}
            onConnect={() => setDialog({ kind: 'connect', cluster })}
            onDialog={setDialog}
          />
        ))}

        <p className="text-xs text-muted-foreground">
          {m.k8s.footnote}
        </p>
      </div>

      {dialog?.kind === 'create' && (
        <CreateClusterWizard
          existingClusters={(list ?? []).map((cluster) => cluster.name)}
          existingInstances={[...byName.keys()]}
          onClose={close}
        />
      )}

      {dialog?.kind === 'addWorkers' && <AddWorkersDialog cluster={dialog.cluster} onClose={close} />}
      {dialog?.kind === 'connect' && <ConnectDialog cluster={dialog.cluster} onClose={close} />}

      {dialog?.kind === 'removeWorker' && (
        <ConfirmDialog
          title={m.k8s.removeWorkerTitle(dialog.worker)}
          description={m.k8s.removeWorkerDescription}
          confirmLabel={m.k8s.removeWorkerConfirm}
          requireText={dialog.worker}
          destructive
          onClose={close}
          onConfirm={() => {
            run(m.k8s.actions.removeWorker(dialog.worker), () => ClusterService.RemoveWorker(dialog.cluster.name, dialog.worker))
            close()
          }}
        />
      )}

      {dialog?.kind === 'reset' && (
        <ConfirmDialog
          title={m.k8s.resetTitle(dialog.cluster.name)}
          description={m.k8s.resetDescription(1 + (dialog.cluster.workers?.length ?? 0))}
          confirmLabel={m.k8s.resetConfirm}
          requireText={dialog.cluster.name}
          destructive
          onClose={close}
          onConfirm={() => {
            run(m.k8s.actions.reset(dialog.cluster.name), () => ClusterService.Reset(dialog.cluster.name))
            close()
          }}
        />
      )}

      {dialog?.kind === 'delete' && (
        <ConfirmDialog
          title={m.k8s.deleteTitle(dialog.cluster.name)}
          description={m.k8s.deleteDescription(1 + (dialog.cluster.workers?.length ?? 0))}
          confirmLabel={m.k8s.deleteConfirm}
          requireText={dialog.cluster.name}
          destructive
          onClose={close}
          onConfirm={() => {
            run(m.k8s.actions.delete(dialog.cluster.name), () => ClusterService.Delete(dialog.cluster.name))
            close()
          }}
        />
      )}

      {dialog?.kind === 'forget' && (
        <ConfirmDialog
          title={m.k8s.forgetTitle(dialog.cluster.name)}
          description={m.k8s.forgetDescription}
          confirmLabel={m.k8s.forgetConfirm}
          onClose={close}
          onConfirm={() => {
            run(m.k8s.actions.forget(dialog.cluster.name), () => ClusterService.Forget(dialog.cluster.name), m.k8s.done.forgotten)
            close()
          }}
        />
      )}

      {dialog?.kind === 'output' && <OutputDialog title={dialog.title} text={dialog.text} onClose={close} />}
    </>
  )
}

interface CardProps {
  cluster: Cluster
  instances: Map<string, Instance>
  operations: Record<string, string>
  progress: Record<string, Progress>
  highlighted: boolean
  onOpenInstance: (name: string, tab?: DetailTab) => void
  onShowNodes: () => void
  onConnect: () => void
  onDialog: (dialog: DialogState) => void
}

function ClusterCard({ cluster, instances, operations, progress, highlighted, onOpenInstance, onShowNodes, onConnect, onDialog }: CardProps) {
  const m = useMessages()
  const now = useNow(cluster.phase !== '')
  const ref = useRef<HTMLDivElement | null>(null)
  useEffect(() => {
    if (highlighted) {
      ref.current?.scrollIntoView({ block: 'nearest' })
    }
  }, [highlighted])

  // Workers are created in parallel and registered in no fixed order; sort them by number for
  // display.
  const workers = [...(cluster.workers ?? [])].sort((a, b) => a.localeCompare(b, undefined, { numeric: true }))
  const nodes = [
    { name: cluster.controlPlane, role: m.instance.roles['control-plane'], worker: false },
    ...workers.map((name) => ({ name, role: m.instance.roles.worker, worker: true })),
  ]
  const running = nodes.filter((node) => instances.get(node.name)?.status === 'Running').length
  const existing = nodes.filter((node) => instances.has(node.name)).length
  const busy = cluster.phase !== ''
  // A reset that stopped before the old VMs were all deleted; resuming goes on with the reset.
  const resetPending = cluster.pending?.wipe === true
  const controlPlaneRunning = instances.get(cluster.controlPlane)?.status === 'Running'

  return (
    <Card ref={ref} className={cn(highlighted && 'ring-2 ring-primary')}>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          {/* A long name breaks instead of pushing the buttons out of the card. */}
          <span className="min-w-0 break-all select-text">{cluster.name}</span>
          <Badge variant="secondary">{cluster.release || m.k8s.defaultRelease}</Badge>
          <Badge variant="outline" className="font-mono">127.0.0.1:{cluster.apiPort}</Badge>
          {componentLabels(m, cluster).map((label) => (
            <Badge key={label} variant="outline">{label}</Badge>
          ))}
          {cluster.incomplete && !busy && (
            <Badge variant="destructive">{resetPending ? m.k8s.resetIncomplete : m.k8s.incomplete}</Badge>
          )}
        </CardTitle>
        <CardDescription>
          {busy ? (
            <StatusLabel
              kind="busy"
              label={m.k8s.busy(lookup(m.k8s.phases, cluster.phase), formatDuration(elapsedSince(cluster.phaseStartedAt, now) ?? 0))}
            />
          ) : (
            <StatusLabel
              kind={running === nodes.length ? 'running' : running === 0 ? 'stopped' : 'busy'}
              label={m.k8s.nodesRunning(running, nodes.length)}
            />
          )}
        </CardDescription>
        <CardAction className="flex items-center gap-1.5">
          {cluster.incomplete && !busy && (
            <Button
              size="sm"
              title={resetPending ? m.k8s.resumeResetHint : m.k8s.resumeHint}
              onClick={() =>
                run((resetPending ? m.k8s.actions.reset : m.k8s.actions.resume)(cluster.name), () => ClusterService.Resume(cluster.name))
              }
            >
              <RotateCwIcon />
              {resetPending ? m.k8s.resumeReset : m.k8s.resume}
            </Button>
          )}
          {running < existing && (
            <Button size="sm" disabled={busy} onClick={() => run(m.k8s.actions.start(cluster.name), () => ClusterService.Start(cluster.name))}>
              <PlayIcon />
              {m.instance.start}
            </Button>
          )}
          {running > 0 && (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => run(m.k8s.actions.stop(cluster.name), () => ClusterService.Stop(cluster.name))}>
              <SquareIcon />
              {m.instance.stop}
            </Button>
          )}
          <Button variant="outline" size="sm" disabled={!controlPlaneRunning} onClick={onConnect}>
            <KeyRoundIcon />
            {m.k8s.connect}
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon-sm" aria-label={m.k8s.moreActions(cluster.name)}>
                <MoreHorizontalIcon />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-48">
              <DropdownMenuItem disabled={!controlPlaneRunning} onSelect={onShowNodes}>
                <ListTreeIcon />
                {m.k8s.showNodes}
              </DropdownMenuItem>
              <DropdownMenuItem disabled={busy || !controlPlaneRunning} onSelect={() => onDialog({ kind: 'addWorkers', cluster })}>
                <PlusIcon />
                {m.k8s.addWorkers}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem disabled={busy} onSelect={() => onDialog({ kind: 'reset', cluster })}>
                <RotateCcwIcon />
                {m.k8s.reset}
              </DropdownMenuItem>
              <DropdownMenuItem disabled={busy} onSelect={() => onDialog({ kind: 'forget', cluster })}>
                {m.k8s.forget}
              </DropdownMenuItem>
              <DropdownMenuItem variant="destructive" disabled={busy} onSelect={() => onDialog({ kind: 'delete', cluster })}>
                <Trash2Icon />
                {m.k8s.delete}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </CardAction>
      </CardHeader>

      <CardContent className="grid gap-3">
        {cluster.error && (
          <Alert variant="destructive">
            <CircleAlertIcon />
            <AlertTitle>{m.k8s.lastError}</AlertTitle>
            <AlertDescription className="max-h-32 select-text overflow-auto break-all whitespace-pre-wrap font-mono text-xs">
              {cluster.error}
            </AlertDescription>
          </Alert>
        )}

        <ClusterProgress cluster={cluster} instances={instances} progress={progress} onOpenLogs={(name) => onOpenInstance(name, 'logs')} />

        {/* min-w-0: as a grid item it would otherwise grow to the width the table asks for. */}
        <div className="min-w-0 rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{m.k8s.role}</TableHead>
                <TableHead className="w-full">{m.k8s.vm}</TableHead>
                <TableHead>{m.common.status}</TableHead>
                <TableHead className="@max-2xl:hidden">{m.common.spec}</TableHead>
                <TableHead className="text-right">{m.common.actions}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {nodes.map((node) => {
                const instance = instances.get(node.name)
                const operation = operations[node.name]
                return (
                  <TableRow key={node.name}>
                    <TableCell>{node.role}</TableCell>
                    {/* The name gets the width that is left, and wraps when that is not enough. */}
                    <TableCell className="w-full max-w-0 break-all whitespace-normal">
                      {instance ? (
                        <button
                          type="button"
                          className="cursor-pointer select-text rounded-sm text-left font-medium underline-offset-4 hover:underline"
                          title={m.k8s.viewVM}
                          onClick={() => onOpenInstance(node.name)}
                        >
                          {node.name}
                        </button>
                      ) : (
                        <span className="select-text font-medium">{node.name}</span>
                      )}
                    </TableCell>
                    <TableCell>
                      {operation ? (
                        <StatusLabel kind="busy" label={operationLabel(m, operation)} />
                      ) : !instance ? (
                        <span className="text-muted-foreground">{m.instance.missing}</span>
                      ) : (
                        <StatusLabel
                          kind={instance.status === 'Running' ? 'running' : instance.status === 'Stopped' ? 'stopped' : 'broken'}
                          label={statusLabel(m, instance.status)}
                        />
                      )}
                    </TableCell>
                    {/* Left out when the card is narrow; the instances page has it too. */}
                    <TableCell className="@max-2xl:hidden">
                      {instance ? `${instance.cpus} CPU · ${formatBytes(instance.memory)} · ${formatBytes(instance.disk)}` : '—'}
                    </TableCell>
                    <TableCell className="text-right">
                      {node.worker && (
                        <Button
                          variant="ghost"
                          size="sm"
                          className="text-destructive"
                          disabled={busy}
                          onClick={() => onDialog({ kind: 'removeWorker', cluster, worker: node.name })}
                        >
                          {m.k8s.remove}
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      </CardContent>
    </Card>
  )
}

// The components chosen for a cluster, shown as small badges next to the card title; "none" is
// not shown.
function componentLabels(m: Messages, cluster: Cluster): string[] {
  const labels: string[] = []
  const add = (prefix: string, choice: { id: string; version: string } | undefined) => {
    if (!choice || !choice.id || choice.id === 'none') {
      return
    }
    const name = choice.id === 'custom' ? m.k8s.customComponent : choice.id
    labels.push(`${prefix} ${name}${choice.version ? ` ${choice.version}` : ''}`)
  }
  add('CNI', cluster.components?.cni)
  add('CSI', cluster.components?.csi)
  add('Ingress', cluster.components?.ingress)
  if (cluster.mirrors?.repository || (cluster.mirrors?.registries ?? []).length > 0) {
    labels.push(m.k8s.mirrors)
  }
  return labels
}

function AddWorkersDialog({ cluster, onClose }: { cluster: Cluster; onClose: () => void }) {
  const m = useMessages()
  const [count, setCount] = useState('1')
  const value = Number(count)
  const valid = Number.isInteger(value) && value >= 1 && value <= 20
  const size = cluster.workerSize

  const submit = () => {
    if (!valid) {
      return
    }
    run(m.k8s.actions.addWorkers(cluster.name), () => ClusterService.AddWorkers(cluster.name, value), m.k8s.done.addingWorkers(value))
    onClose()
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form className="grid gap-4" onSubmit={(event) => { event.preventDefault(); submit() }}>
          <DialogHeader>
            <DialogTitle>{m.k8s.addWorkersTitle(cluster.name)}</DialogTitle>
            <DialogDescription>
              {m.k8s.addWorkersDescription(size.cpus ? m.k8s.size(size.cpus, size.memoryGiB, size.diskGiB) : '')}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="add-workers">{m.k8s.addWorkersCount}</Label>
            <Input id="add-workers" className="w-32" type="number" min={1} max={20} autoFocus value={count} onChange={(event) => setCount(event.target.value)} />
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>{m.common.cancel}</Button>
            <Button type="submit" disabled={!valid}>{m.k8s.add}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
