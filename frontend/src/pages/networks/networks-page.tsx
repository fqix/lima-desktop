import { useState } from 'react'
import { PlusIcon, RefreshCwIcon, Trash2Icon } from 'lucide-react'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { PageHeader } from '@/components/page-header'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useResource } from '@/hooks/use-resource'
import { useMessages } from '@/i18n'
import { InstanceService, type Network } from '@/lib/api'
import { run } from '@/lib/feedback'

const NAME_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]*$/

// The description of each mode is in networks.modes of the message tables.
const MODES = ['user-v2', 'shared', 'host', 'bridged'] as const

type DialogState = { kind: 'create' } | { kind: 'delete'; network: Network } | null

const loadNetworks = () => InstanceService.Networks().then((networks) => networks ?? [])

// For `limactl network`: the network definitions that instances can join.
export function NetworksPage({ available }: { available: boolean }) {
  const m = useMessages()
  const n = m.networks
  const { data: networks, error, loading, reload } = useResource(loadNetworks, available)
  const [dialog, setDialog] = useState<DialogState>(null)
  const close = () => setDialog(null)

  return (
    <>
      <PageHeader title={m.nav.networks} description={n.description}>
        <Button variant="outline" size="sm" disabled={!available || loading} onClick={reload}>
          <RefreshCwIcon />
          {m.common.refresh}
        </Button>
        <Button size="sm" disabled={!available} onClick={() => setDialog({ kind: 'create' })}>
          <PlusIcon />
          {n.create}
        </Button>
      </PageHeader>

      <div className="flex-1 overflow-auto p-4">
        {error && (
          <Alert variant="destructive" className="mb-4">
            <AlertTitle>{n.loadFailed}</AlertTitle>
            <AlertDescription className="select-text break-all whitespace-pre-wrap">{error}</AlertDescription>
          </Alert>
        )}

        {networks !== null && networks.length === 0 && (
          <p className="mt-[12vh] text-center text-xs text-muted-foreground">{n.empty}</p>
        )}

        {networks !== null && networks.length > 0 && (
          <div className="rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{m.common.name}</TableHead>
                  <TableHead>{n.mode}</TableHead>
                  <TableHead>{n.gateway}</TableHead>
                  <TableHead>{n.netmask}</TableHead>
                  <TableHead>{n.interface}</TableHead>
                  <TableHead className="text-right">{m.common.actions}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {networks.map((network) => (
                  <TableRow key={network.name}>
                    <TableCell className="select-text font-medium">{network.name}</TableCell>
                    <TableCell><Badge variant="secondary">{network.mode}</Badge></TableCell>
                    <TableCell className="select-text font-mono text-xs">{network.gateway || '—'}</TableCell>
                    <TableCell className="select-text font-mono text-xs">{network.netmask || '—'}</TableCell>
                    <TableCell className="select-text font-mono text-xs">{network.interface || '—'}</TableCell>
                    <TableCell className="text-right">
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        className="text-destructive"
                        aria-label={n.deleteLabel(network.name)}
                        onClick={() => setDialog({ kind: 'delete', network })}
                      >
                        <Trash2Icon />
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}

        <p className="mt-3 text-xs text-muted-foreground">
          {n.footnote((text) => (
            <code className="select-text rounded bg-muted px-1 font-mono">{text}</code>
          ))}
        </p>
      </div>

      {dialog?.kind === 'create' && (
        <CreateNetworkDialog existing={(networks ?? []).map((network) => network.name)} onClose={close} onDone={reload} />
      )}
      {dialog?.kind === 'delete' && (
        <ConfirmDialog
          title={n.deleteTitle(dialog.network.name)}
          description={n.deleteDescription}
          confirmLabel={m.common.delete}
          destructive
          onClose={close}
          onConfirm={() => {
            const { name } = dialog.network
            run(n.actions.delete(name), () => InstanceService.NetworkDelete(name), n.done.deleted(name)).then((ok) => ok && reload())
            close()
          }}
        />
      )}
    </>
  )
}

function CreateNetworkDialog({ existing, onClose, onDone }: { existing: string[]; onClose: () => void; onDone: () => void }) {
  const m = useMessages()
  const n = m.networks
  const [name, setName] = useState('')
  const [mode, setMode] = useState('user-v2')
  const [gateway, setGateway] = useState('')
  const [iface, setIface] = useState('')
  const bridged = mode === 'bridged'

  const problem = !name
    ? n.nameRequired
    : !NAME_PATTERN.test(name)
      ? n.nameInvalid
      : existing.includes(name)
        ? n.nameDuplicate
        : bridged && !iface.trim()
          ? n.interfaceRequired
          : !bridged && gateway.trim() && !/^[0-9.]+\/[0-9]+$/.test(gateway.trim())
            ? n.gatewayInvalid
            : null

  const submit = () => {
    if (problem) {
      return
    }
    run(
      n.actions.create(name),
      () => InstanceService.NetworkCreate({ name, mode, gateway: bridged ? '' : gateway.trim(), interface: bridged ? iface.trim() : '' }),
      n.done.created(name),
    ).then((ok) => ok && onDone())
    onClose()
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <form className="grid gap-4" onSubmit={(event) => { event.preventDefault(); submit() }}>
          <DialogHeader>
            <DialogTitle>{n.create}</DialogTitle>
            <DialogDescription>{n.createDescription}</DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="network-name">{m.common.name}</Label>
            <Input id="network-name" autoFocus autoComplete="off" spellCheck={false} value={name} onChange={(event) => setName(event.target.value)} />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="network-mode">{n.mode}</Label>
            <Select value={mode} onValueChange={setMode}>
              <SelectTrigger id="network-mode" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent>
                {MODES.map((value) => (
                  <SelectItem key={value} value={value}>{n.modes[value]}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {bridged ? (
            <div className="grid gap-2">
              <Label htmlFor="network-interface">{n.physicalInterface}</Label>
              <Input id="network-interface" placeholder="en0" autoComplete="off" spellCheck={false} value={iface} onChange={(event) => setIface(event.target.value)} />
            </div>
          ) : (
            <div className="grid gap-2">
              <Label htmlFor="network-gateway">{n.gatewayOptional}</Label>
              <Input id="network-gateway" placeholder="192.168.42.1/24" autoComplete="off" spellCheck={false} value={gateway} onChange={(event) => setGateway(event.target.value)} />
            </div>
          )}
          {problem && name && <p className="text-xs text-destructive">{problem}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>{m.common.cancel}</Button>
            <Button type="submit" disabled={Boolean(problem)}>{m.common.create}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
