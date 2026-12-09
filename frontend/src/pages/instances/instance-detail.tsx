import { useEffect, useState, type ReactNode } from 'react'
import { Clipboard } from '@wailsio/runtime'
import { ArrowLeftIcon, CopyIcon, PlayIcon, RotateCwIcon, ShipWheelIcon, SquareIcon } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import type { Membership } from '@/hooks/use-clusters'
import { useMessages, type Messages } from '@/i18n'
import { InstanceService, type Instance, type InstanceDetail as Detail, type PortForward, type Progress } from '@/lib/api'
import { run } from '@/lib/feedback'
import { errorMessage, formatBytes, shellQuote } from '@/lib/format'
import { operationLabel, StatusLabel, statusLabel, type InstanceAction } from './instance-row'
import { LogViewer } from './log-viewer'
import { TerminalView } from './terminal-view'

export type DetailTab = 'overview' | 'logs' | 'terminal' | 'config'

interface Props {
  // The live data from the list; undefined once the instance has been deleted.
  instance: Instance | undefined
  name: string
  tab: DetailTab
  onTabChange: (tab: DetailTab) => void
  operation?: string
  progress?: Progress
  membership?: Membership
  onBack: () => void
  onAction: (action: InstanceAction, instance: Instance) => void
  onOpenCluster: (cluster: string) => void
}

// The instance detail page: overview, logs, embedded terminal, configuration.
export function InstanceDetail({
  instance,
  name,
  tab,
  onTabChange,
  operation,
  progress,
  membership,
  onBack,
  onAction,
  onOpenCluster,
}: Props) {
  const m = useMessages()
  const [detail, setDetail] = useState<Detail | null>(null)
  const [error, setError] = useState<string | null>(null)
  // The terminal session is only opened the first time its tab is shown, and stays connected
  // when the user switches away.
  const [terminalOpened, setTerminalOpened] = useState(tab === 'terminal')

  const status = instance?.status
  const running = status === 'Running'
  const busy = Boolean(operation)

  // Read the details again after a state change (start, stop, edited configuration).
  useEffect(() => {
    let alive = true
    InstanceService.Detail(name).then(
      (next) => {
        if (alive) {
          setDetail(next)
          setError(null)
        }
      },
      (err) => alive && setError(errorMessage(err)),
    )
    return () => {
      alive = false
    }
  }, [name, status, operation])

  useEffect(() => {
    if (tab === 'terminal') {
      setTerminalOpened(true)
    }
  }, [tab])

  const statusKind = busy ? 'busy' : running ? 'running' : status === 'Stopped' ? 'stopped' : 'broken'
  const statusText = operation ? operationLabel(m, operation) : status ? statusLabel(m, status) : m.instance.missing

  return (
    <>
      <PageHeader title={name}>
        {instance && (
          <>
            <StatusLabel kind={statusKind} label={statusText} />
            {running && (
              <>
                <Button variant="outline" size="sm" disabled={busy} onClick={() => onAction('restart', instance)}>
                  <RotateCwIcon />
                  {m.instance.restart}
                </Button>
                <Button variant="outline" size="sm" disabled={busy} onClick={() => onAction('stop', instance)}>
                  <SquareIcon />
                  {m.instance.stop}
                </Button>
              </>
            )}
            {status === 'Stopped' && (
              <Button size="sm" disabled={busy} onClick={() => onAction('start', instance)}>
                <PlayIcon />
                {m.instance.start}
              </Button>
            )}
          </>
        )}
      </PageHeader>

      <div className="flex min-h-0 flex-1 flex-col gap-3 p-4">
        <div className="flex items-center gap-2">
          <Button variant="ghost" size="sm" onClick={onBack}>
            <ArrowLeftIcon />
            {m.detail.allInstances}
          </Button>
          {membership && (
            <Button variant="outline" size="sm" onClick={() => onOpenCluster(membership.cluster)}>
              <ShipWheelIcon />
              {m.detail.clusterButton(membership.cluster, m.instance.roles[membership.role])}
            </Button>
          )}
          {progress && (operation === 'starting' || operation === 'restarting') && (
            <span className="truncate text-xs text-muted-foreground">
              {progress.step}/{progress.total} {m.instance.progressStep(progress.description)}
            </span>
          )}
        </div>

        {!instance && (
          <Alert variant="destructive">
            <AlertTitle>{m.detail.goneTitle(name)}</AlertTitle>
            <AlertDescription>{m.detail.goneDescription}</AlertDescription>
          </Alert>
        )}

        <Tabs value={tab} onValueChange={(value) => onTabChange(value as DetailTab)} className="min-h-0 flex-1">
          <TabsList>
            <TabsTrigger value="overview">{m.detail.tabs.overview}</TabsTrigger>
            <TabsTrigger value="logs">{m.detail.tabs.logs}</TabsTrigger>
            <TabsTrigger value="terminal" disabled={!running}>{m.detail.tabs.terminal}</TabsTrigger>
            <TabsTrigger value="config">{m.detail.tabs.config}</TabsTrigger>
          </TabsList>

          <TabsContent value="overview" className="min-h-0 flex-1 overflow-auto">
            {error && <p className="select-text break-all text-xs text-destructive">{m.detail.loadFailed(error)}</p>}
            {detail && <Overview detail={detail} membership={membership} onOpenCluster={onOpenCluster} />}
          </TabsContent>

          <TabsContent value="logs" className="flex min-h-0 flex-1 flex-col">
            <LogViewer instance={name} />
          </TabsContent>

          {/* forceMount: switching to another tab hides the terminal without ending its session. */}
          <TabsContent value="terminal" forceMount className="flex min-h-0 flex-1 flex-col data-[state=inactive]:hidden">
            {terminalOpened && running ? (
              <TerminalView instance={name} />
            ) : (
              <p className="text-xs text-muted-foreground">{m.detail.terminalNeedsRunning}</p>
            )}
          </TabsContent>

          <TabsContent value="config" className="flex min-h-0 flex-1 flex-col">
            <ConfigView instance={name} revision={`${status}:${operation ?? ''}`} />
          </TabsContent>
        </Tabs>
      </div>
    </>
  )
}

interface OverviewProps {
  detail: Detail
  membership?: Membership
  onOpenCluster: (cluster: string) => void
}

function Overview({ detail, membership, onOpenCluster }: OverviewProps) {
  const m = useMessages()
  // The k8s template tells the user to use the kubeconfig Lima copies into the instance
  // directory. That file names port 6443 of the VM, while the app forwards the API server of
  // each cluster to a port of its own on the host, so for a control plane the notes point at
  // the cluster instead, where the kubeconfig with the forwarded port is.
  const controlPlaneOf = membership?.role === 'control-plane' ? membership.cluster : undefined
  const ssh = `ssh -F ${shellQuote(detail.sshConfigFile)} ${shellQuote(detail.hostname)}`
  const mounts = detail.mounts ?? []
  const forwards = detail.portForwards ?? []
  const networks = detail.networks ?? []
  const disks = detail.additionalDisks ?? []

  return (
    <div className="grid gap-4 pb-2">
      <Section title={m.detail.basic}>
        <dl className="grid grid-cols-[7rem_1fr] gap-x-3 gap-y-1.5 md:grid-cols-[7rem_1fr_7rem_1fr]">
          <Item label={m.common.spec}>{detail.cpus} CPU · {formatBytes(detail.memory)} · {m.instance.disk(formatBytes(detail.disk))}</Item>
          <Item label={m.detail.virtualization}>{detail.vmType} · {detail.arch}{detail.os ? ` · ${detail.os}` : ''}</Item>
          <Item label={m.detail.hostname}>{detail.hostname}</Item>
          <Item label={m.detail.limaVersion}>{detail.limaVersion || '—'}</Item>
          <Item label={m.detail.guestUser}>{detail.guestUser ? m.detail.guestUserValue(detail.guestUser, detail.guestHome) : '—'}</Item>
          <Item label={m.detail.mountType}>{detail.mountType || m.detail.defaultValue}</Item>
          <Item label={m.detail.protection}>{detail.protected ? m.detail.protectedYes : m.detail.protectedNo}</Item>
          <Item label={m.detail.process}>{detail.hostAgentPID ? `hostagent ${detail.hostAgentPID}` : m.detail.notRunning}</Item>
          <Item label={m.detail.dir} wide>
            <span className="font-mono text-xs">{detail.dir}</span>
          </Item>
          {detail.status === 'Running' && detail.sshLocalPort > 0 && (
            <Item label="SSH" wide>
              <span className="font-mono text-xs">{ssh}</span>
              <Button variant="ghost" size="icon-xs" className="ml-1" aria-label={m.instance.copySSH.action} onClick={() => run(m.instance.copySSH.action, () => Clipboard.SetText(ssh), m.instance.copySSH.done)}>
                <CopyIcon />
              </Button>
            </Item>
          )}
        </dl>
      </Section>

      {controlPlaneOf ? (
        <Section title={m.detail.message} hint={m.detail.clusterNotesHint(controlPlaneOf)}>
          <p className="mb-2 text-xs text-muted-foreground">{m.detail.clusterNotes}</p>
          <Button variant="outline" size="sm" onClick={() => onOpenCluster(controlPlaneOf)}>
            <ShipWheelIcon />
            {m.detail.openCluster(controlPlaneOf)}
          </Button>
        </Section>
      ) : (
        detail.message && (
          <Section title={m.detail.message} hint={m.detail.messageHint}>
            <pre className="select-text rounded-md bg-muted p-3 font-mono text-xs whitespace-pre-wrap break-all">{detail.message}</pre>
          </Section>
        )
      )}

      {(detail.errors ?? []).length > 0 && (
        <Alert variant="destructive">
          <AlertTitle>{m.detail.errorsTitle}</AlertTitle>
          <AlertDescription className="select-text break-all whitespace-pre-wrap">{(detail.errors ?? []).join('\n')}</AlertDescription>
        </Alert>
      )}

      <Section title={m.detail.mounts} hint={m.detail.mountsCount(mounts.length)}>
        {mounts.length === 0 ? (
          <Empty>{m.detail.noMounts}</Empty>
        ) : (
          <ul className="grid gap-1">
            {mounts.map((mount) => (
              <li key={mount.location} className="flex items-center gap-2 font-mono text-xs">
                <span className="select-text">{mount.location}</span>
                {mount.mountPoint !== mount.location && <span className="select-text text-muted-foreground">→ {mount.mountPoint}</span>}
                <Badge variant={mount.writable ? 'default' : 'secondary'}>{mount.writable ? m.detail.writable : m.detail.readOnly}</Badge>
              </li>
            ))}
          </ul>
        )}
      </Section>

      <Section title={m.detail.forwards} hint={m.detail.forwardsHint}>
        {forwards.length === 0 ? (
          <Empty>{m.detail.noForwards}</Empty>
        ) : (
          <ul className="grid gap-1">
            {forwards.map((rule, index) => (
              <li key={index} className="select-text font-mono text-xs">{describeForward(m, rule)}</li>
            ))}
          </ul>
        )}
      </Section>

      <Section title={m.detail.networks} hint={m.detail.networksCount(networks.length)}>
        {networks.length === 0 ? (
          <Empty>{m.detail.noNetworks}</Empty>
        ) : (
          <ul className="grid gap-1">
            {networks.map((network, index) => (
              <li key={index} className="select-text font-mono text-xs">
                {network.lima ? `lima:${network.lima}` : network.vzNAT ? 'vzNAT' : network.socket || '—'}
                <span className="text-muted-foreground">
                  {network.interface ? ` · ${network.interface}` : ''}
                  {network.macAddress ? ` · ${network.macAddress}` : ''}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Section>

      {disks.length > 0 && (
        <Section title={m.detail.disks} hint={m.detail.disksCount(disks.length)}>
          <div className="flex flex-wrap gap-1">
            {disks.map((disk) => (
              <Badge key={disk} variant="secondary">{disk}</Badge>
            ))}
          </div>
        </Section>
      )}
    </div>
  )
}

function ConfigView({ instance, revision }: { instance: string; revision: string }) {
  const m = useMessages()
  const [text, setText] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    let alive = true
    InstanceService.Config(instance).then(
      (next) => {
        if (alive) {
          setText(next)
          setError(null)
        }
      },
      (err) => alive && setError(errorMessage(err)),
    )
    return () => {
      alive = false
    }
  }, [instance, revision])

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      <div className="flex items-center gap-2">
        <p className="text-xs text-muted-foreground">
          {m.detail.configHint}
        </p>
        <Button
          variant="outline"
          size="sm"
          className="ml-auto"
          disabled={!text}
          onClick={() => run(m.detail.copyConfig.action, () => Clipboard.SetText(text ?? ''), m.detail.copyConfig.done)}
        >
          <CopyIcon />
          {m.common.copy}
        </Button>
      </div>
      {error && <p className="select-text break-all text-xs text-destructive">{m.detail.configLoadFailed(error)}</p>}
      <pre className="min-h-0 flex-1 select-text overflow-auto rounded-lg border bg-muted/40 p-3 font-mono text-xs">{text ?? ''}</pre>
    </div>
  )
}

function Section({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="rounded-lg border p-3">
      <h2 className="mb-2 flex items-baseline gap-2 text-sm font-medium">
        {title}
        {hint && <span className="text-xs font-normal text-muted-foreground">{hint}</span>}
      </h2>
      {children}
    </section>
  )
}

function Item({ label, wide = false, children }: { label: string; wide?: boolean; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className={wide ? 'select-text break-all md:col-span-3' : 'select-text break-all'}>{children}</dd>
    </>
  )
}

function Empty({ children }: { children: ReactNode }) {
  return <p className="text-xs text-muted-foreground">{children}</p>
}

// Writes a port forwarding rule as "host → VM".
function describeForward(m: Messages, rule: PortForward): string {
  const range = (single: number, [from, to]: number[]) => (from && to && from !== to ? `${from}-${to}` : String(single || from || ''))
  const guest = rule.guestSocket || `${rule.guestIP || '127.0.0.1'}:${range(rule.guestPort, rule.guestPortRange)}`
  if (rule.ignore) {
    return m.detail.forwardIgnored(guest)
  }
  const host = rule.hostSocket || `${rule.hostIP || '127.0.0.1'}:${range(rule.hostPort, rule.hostPortRange)}`
  const proto = rule.proto && rule.proto !== 'any' ? `  (${rule.proto})` : ''
  return m.detail.forward(host, guest, proto)
}
