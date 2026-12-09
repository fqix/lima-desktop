import {
  CameraIcon,
  CopyIcon,
  FilesIcon,
  HistoryIcon,
  LockIcon,
  LockOpenIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlayIcon,
  PowerOffIcon,
  RotateCcwIcon,
  RotateCwIcon,
  SettingsIcon,
  ShipWheelIcon,
  SquareIcon,
  SquareTerminalIcon,
  TerminalIcon,
  Trash2Icon,
  WaypointsIcon,
  ZapIcon,
  ZapOffIcon,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { TableCell, TableRow } from '@/components/ui/table'
import type { Membership } from '@/hooks/use-clusters'
import { lookup, useMessages, type Messages } from '@/i18n'
import type { Instance, Progress } from '@/lib/api'
import { formatBytes } from '@/lib/format'
import { cn } from '@/lib/utils'

export type InstanceAction =
  | 'detail'
  | 'terminal'
  | 'start'
  | 'stop'
  | 'forceStop'
  | 'restart'
  | 'shell'
  | 'copySSH'
  | 'copyFiles'
  | 'tunnel'
  | 'screenshot'
  | 'edit'
  | 'clone'
  | 'rename'
  | 'snapshot'
  | 'protect'
  | 'unprotect'
  | 'autostartOn'
  | 'autostartOff'
  | 'factoryReset'
  | 'delete'

// Values of operations in the backend -> UI text; an unknown value is shown as it is.
export function operationLabel(m: Messages, operation: string): string {
  return lookup(m.instance.operations, operation)
}

// Instance status as limactl reports it -> UI text.
export function statusLabel(m: Messages, status: string): string {
  return lookup(m.instance.status, status)
}

interface StatusProps {
  kind: 'running' | 'stopped' | 'broken' | 'busy'
  label: string
}

export function StatusLabel({ kind, label }: StatusProps) {
  return (
    <span className={cn('inline-flex items-center gap-1.5', kind === 'broken' && 'text-destructive')}>
      <span
        aria-hidden="true"
        className={cn(
          'size-2 rounded-full',
          kind === 'running' && 'bg-emerald-500',
          kind === 'stopped' && 'bg-muted-foreground/50',
          kind === 'broken' && 'bg-destructive',
          kind === 'busy' && 'animate-pulse bg-amber-500 motion-reduce:animate-none',
        )}
      />
      {label}
    </span>
  )
}

interface Props {
  instance: Instance
  operation?: string
  progress?: Progress
  // The Kubernetes cluster the instance belongs to; undefined when it belongs to none.
  membership?: Membership
  onAction: (action: InstanceAction, instance: Instance) => void
}

export function InstanceRow({ instance, operation, progress, membership, onAction }: Props) {
  const m = useMessages()
  const busy = Boolean(operation)
  const running = instance.status === 'Running'
  const stopped = instance.status === 'Stopped'
  const errors = instance.errors ?? []
  const act = (action: InstanceAction) => () => onAction(action, instance)

  const statusKind = busy ? 'busy' : running ? 'running' : stopped ? 'stopped' : 'broken'
  const statusText = operation ? operationLabel(m, operation) : statusLabel(m, instance.status)

  // Progress only means something during a start or restart; once the instance runs steadily,
  // the last step left over is no longer shown.
  const showProgress = progress && (operation === 'starting' || operation === 'restarting' || !running)

  return (
    <TableRow>
      {/* w-full max-w-0: this cell gets the width the other columns leave, and what is in it wraps
          or is cut to fit instead of making the table wider than the page. */}
      <TableCell className="w-full max-w-0 whitespace-normal">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 font-medium">
          <button
            type="button"
            className="cursor-pointer select-text rounded-sm text-left break-all underline-offset-4 hover:underline focus-visible:outline-2"
            title={m.row.viewDetail}
            onClick={act('detail')}
          >
            {instance.name}
          </button>
          {instance.protected && (
            <Badge variant="outline" title={m.row.protectedHint}>
              <LockIcon />
              {m.row.protected}
            </Badge>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
          {membership && (
            <Badge
              variant="secondary"
              className="max-w-full shrink justify-start [&>svg]:shrink-0"
              title={m.row.clusterBadge(membership.cluster, m.instance.roles[membership.role])}
            >
              <ShipWheelIcon />
              <span className="truncate">
                {membership.cluster} · {m.instance.roles[membership.role]}
              </span>
            </Badge>
          )}
          <span>
            {instance.vmType} · {instance.arch}
          </span>
        </div>
      </TableCell>
      <TableCell>
        <StatusLabel kind={statusKind} label={statusText} />
        {showProgress && (
          <div className="max-w-40 truncate text-xs text-muted-foreground @3xl:max-w-64" title={m.instance.progressStep(progress.description)}>
            {progress.step}/{progress.total} {m.instance.progressStep(progress.description)}
          </div>
        )}
        {errors.map((message) => (
          <div className="max-w-40 text-xs break-words whitespace-normal text-destructive @3xl:max-w-64" key={message}>
            {message}
          </div>
        ))}
      </TableCell>
      <TableCell>
        <div>
          {instance.cpus} CPU · {formatBytes(instance.memory)}
        </div>
        <div className="text-xs text-muted-foreground">{m.instance.disk(formatBytes(instance.disk))}</div>
      </TableCell>
      {/* Left out when there is no room for it; copying the SSH command is in the menu as well.
          Written as "hide when narrow" so that a web view without container queries shows it. */}
      <TableCell className="@max-3xl:hidden">
        {running && instance.sshLocalPort > 0 ? (
          <Button
            variant="ghost"
            size="xs"
            className="font-mono"
            title={m.instance.copySSH.action}
            onClick={act('copySSH')}
          >
            {instance.sshAddress || '127.0.0.1'}:{instance.sshLocalPort}
          </Button>
        ) : (
          <span className="text-muted-foreground">—</span>
        )}
      </TableCell>
      <TableCell>
        <div className="flex items-center justify-end gap-1.5">
          {running && (
            <>
              <Button variant="outline" size="sm" disabled={busy} onClick={act('terminal')}>
                <TerminalIcon />
                {m.instance.terminal}
              </Button>
              <Button variant="outline" size="sm" disabled={busy} onClick={act('stop')}>
                <SquareIcon />
                {m.instance.stop}
              </Button>
            </>
          )}
          {stopped && (
            <Button size="sm" disabled={busy} onClick={act('start')}>
              <PlayIcon />
              {m.instance.start}
            </Button>
          )}
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon-sm" aria-label={m.row.moreActions(instance.name)}>
                <MoreHorizontalIcon />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-48">
              {running && (
                <>
                  <DropdownMenuGroup>
                    <DropdownMenuItem disabled={busy} onSelect={act('restart')}>
                      <RotateCwIcon />
                      {m.instance.restart}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={act('forceStop')}>
                      <PowerOffIcon />
                      {m.row.forceStop}
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuGroup>
                    <DropdownMenuItem onSelect={act('shell')}>
                      <SquareTerminalIcon />
                      {m.row.openSystemTerminal}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={act('copySSH')}>
                      <CopyIcon />
                      {m.instance.copySSH.action}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={act('copyFiles')}>
                      <FilesIcon />
                      {m.row.copyFiles}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={act('tunnel')}>
                      <WaypointsIcon />
                      {m.row.tunnel}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={act('screenshot')}>
                      <CameraIcon />
                      {m.row.screenshot}
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                </>
              )}
              <DropdownMenuGroup>
                <DropdownMenuItem disabled={busy || running} onSelect={act('edit')}>
                  <SettingsIcon />
                  {m.row.edit}
                </DropdownMenuItem>
                <DropdownMenuItem disabled={busy} onSelect={act('clone')}>
                  <CopyIcon />
                  {m.row.clone}
                </DropdownMenuItem>
                {/* A cluster records its nodes by name and would lose a renamed one; the backend refuses it too. */}
                <DropdownMenuItem disabled={busy || running || Boolean(membership)} onSelect={act('rename')}>
                  <PencilIcon />
                  {m.row.rename}
                </DropdownMenuItem>
                <DropdownMenuItem disabled={busy} onSelect={act('snapshot')}>
                  <HistoryIcon />
                  {m.row.snapshot}
                </DropdownMenuItem>
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                {instance.protected ? (
                  <DropdownMenuItem disabled={busy} onSelect={act('unprotect')}>
                    <LockOpenIcon />
                    {m.row.unprotect}
                  </DropdownMenuItem>
                ) : (
                  <DropdownMenuItem disabled={busy} onSelect={act('protect')}>
                    <LockIcon />
                    {m.row.protect}
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem disabled={busy} onSelect={act('autostartOn')}>
                  <ZapIcon />
                  {m.row.autostartOn}
                </DropdownMenuItem>
                <DropdownMenuItem disabled={busy} onSelect={act('autostartOff')}>
                  <ZapOffIcon />
                  {m.row.autostartOff}
                </DropdownMenuItem>
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuItem variant="destructive" disabled={busy || running} onSelect={act('factoryReset')}>
                  <RotateCcwIcon />
                  {m.row.factoryReset}
                </DropdownMenuItem>
                <DropdownMenuItem
                  variant="destructive"
                  disabled={busy || running || instance.protected}
                  onSelect={act('delete')}
                >
                  <Trash2Icon />
                  {m.common.deleteEllipsis}
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </TableCell>
    </TableRow>
  )
}

// A name that is being created or cloned and is not in the instance list yet is shown as a
// placeholder row.
export function PendingRow({ name, operation }: { name: string; operation: string }) {
  const m = useMessages()
  return (
    <TableRow>
      <TableCell className="w-full max-w-0 font-medium break-all whitespace-normal">{name}</TableCell>
      <TableCell>
        <StatusLabel kind="busy" label={operationLabel(m, operation)} />
      </TableCell>
      <TableCell className="text-muted-foreground">—</TableCell>
      <TableCell className="text-muted-foreground @max-3xl:hidden">—</TableCell>
      <TableCell />
    </TableRow>
  )
}
