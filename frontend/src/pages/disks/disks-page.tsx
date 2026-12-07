import { useState } from 'react'
import { DownloadIcon, MoreHorizontalIcon, PlusIcon, RefreshCwIcon } from 'lucide-react'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { PageHeader } from '@/components/page-header'
import { PathInput } from '@/components/path-input'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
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
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useResource } from '@/hooks/use-resource'
import { useMessages, type Messages } from '@/i18n'
import { InstanceService, type Disk } from '@/lib/api'
import { run } from '@/lib/feedback'
import { formatBytes } from '@/lib/format'

const NAME_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]*$/
const SIZE_PATTERN = /^[0-9]+(?:\.[0-9]+)?[A-Za-z]{0,3}$/

type DialogState =
  | { kind: 'create' | 'import' }
  | { kind: 'resize' | 'delete'; disk: Disk }
  | null

const loadDisks = () => InstanceService.Disks().then((disks) => disks ?? [])

// For `limactl disk`: additional disks that exist independently of instances.
export function DisksPage({ available }: { available: boolean }) {
  const m = useMessages()
  const d = m.disks
  const { data: disks, error, loading, reload } = useResource(loadDisks, available)
  const [dialog, setDialog] = useState<DialogState>(null)
  const close = () => setDialog(null)
  const after = (ok: boolean) => ok && reload()

  return (
    <>
      <PageHeader title={m.nav.disks} description={d.description}>
        <Button variant="outline" size="sm" disabled={!available || loading} onClick={reload}>
          <RefreshCwIcon />
          {m.common.refresh}
        </Button>
        <Button variant="outline" size="sm" disabled={!available} onClick={() => setDialog({ kind: 'import' })}>
          <DownloadIcon />
          {d.import}
        </Button>
        <Button size="sm" disabled={!available} onClick={() => setDialog({ kind: 'create' })}>
          <PlusIcon />
          {d.create}
        </Button>
      </PageHeader>

      <div className="flex-1 overflow-auto p-4">
        {error && (
          <Alert variant="destructive" className="mb-4">
            <AlertTitle>{d.loadFailed}</AlertTitle>
            <AlertDescription className="select-text break-all whitespace-pre-wrap">{error}</AlertDescription>
          </Alert>
        )}

        {disks !== null && disks.length === 0 && (
          <div className="mx-auto mt-[12vh] max-w-md text-center">
            <h2 className="mb-2 text-base font-semibold">{d.emptyTitle}</h2>
            <p className="text-xs text-muted-foreground">
              {d.emptyHint}
            </p>
          </div>
        )}

        {disks !== null && disks.length > 0 && (
          <div className="rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{m.common.name}</TableHead>
                  <TableHead>{d.size}</TableHead>
                  <TableHead>{d.format}</TableHead>
                  <TableHead>{d.usedBy}</TableHead>
                  <TableHead>{d.location}</TableHead>
                  <TableHead className="text-right">{m.common.actions}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {disks.map((disk) => (
                  <TableRow key={disk.name}>
                    <TableCell className="select-text font-medium">{disk.name}</TableCell>
                    <TableCell>{formatBytes(disk.size)}</TableCell>
                    <TableCell>{disk.format || '—'}</TableCell>
                    <TableCell>{disk.instance || <span className="text-muted-foreground">{d.unused}</span>}</TableCell>
                    <TableCell className="max-w-64 select-text truncate font-mono text-xs" title={disk.dir}>{disk.dir}</TableCell>
                    <TableCell className="text-right">
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <Button variant="ghost" size="icon-sm" aria-label={d.rowActions(disk.name)}>
                            <MoreHorizontalIcon />
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuItem onSelect={() => setDialog({ kind: 'resize', disk })}>{d.resize}</DropdownMenuItem>
                          <DropdownMenuItem
                            onSelect={() => run(d.actions.unlock(disk.name), () => InstanceService.DiskUnlock(disk.name), d.done.unlocked(disk.name)).then(after)}
                          >
                            {d.unlock}
                          </DropdownMenuItem>
                          <DropdownMenuSeparator />
                          <DropdownMenuItem variant="destructive" onSelect={() => setDialog({ kind: 'delete', disk })}>
                            {m.common.deleteEllipsis}
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </div>

      {dialog?.kind === 'create' && <CreateDiskDialog existing={(disks ?? []).map((disk) => disk.name)} onClose={close} onDone={reload} />}
      {dialog?.kind === 'import' && <ImportDiskDialog existing={(disks ?? []).map((disk) => disk.name)} onClose={close} onDone={reload} />}
      {dialog?.kind === 'resize' && <ResizeDiskDialog disk={dialog.disk} onClose={close} onDone={reload} />}
      {dialog?.kind === 'delete' && (
        <ConfirmDialog
          title={d.deleteTitle(dialog.disk.name)}
          description={
            dialog.disk.instance
              ? d.deleteInUse(dialog.disk.instance)
              : d.deleteDescription
          }
          confirmLabel={m.common.delete}
          requireText={dialog.disk.name}
          destructive
          onClose={close}
          onConfirm={() => {
            const { name, instance } = dialog.disk
            run(d.actions.delete(name), () => InstanceService.DiskDelete(name, Boolean(instance)), d.done.deleted(name)).then(after)
            close()
          }}
        />
      )}
    </>
  )
}

interface FormProps {
  existing: string[]
  onClose: () => void
  onDone: () => void
}

function nameProblem(m: Messages, name: string, existing: string[]): string | null {
  if (!name) {
    return m.disks.nameRequired
  }
  if (!NAME_PATTERN.test(name)) {
    return m.disks.nameInvalid
  }
  return existing.includes(name) ? m.disks.nameDuplicate : null
}

function sizeProblem(m: Messages, size: string): string | null {
  return SIZE_PATTERN.test(size) ? null : m.disks.sizeInvalid
}

function CreateDiskDialog({ existing, onClose, onDone }: FormProps) {
  const m = useMessages()
  const d = m.disks
  const [name, setName] = useState('')
  const [size, setSize] = useState('10GiB')
  const [format, setFormat] = useState('qcow2')
  const problem = nameProblem(m, name, existing) ?? sizeProblem(m, size)

  const submit = () => {
    if (problem) {
      return
    }
    run(d.actions.create(name), () => InstanceService.DiskCreate(name, size, format), d.done.created(name)).then((ok) => ok && onDone())
    onClose()
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form className="grid gap-4" onSubmit={(event) => { event.preventDefault(); submit() }}>
          <DialogHeader>
            <DialogTitle>{d.create}</DialogTitle>
            <DialogDescription>{d.createDescription}</DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="disk-name">{m.common.name}</Label>
            <Input id="disk-name" autoFocus autoComplete="off" spellCheck={false} value={name} onChange={(event) => setName(event.target.value)} />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div className="grid gap-2">
              <Label htmlFor="disk-size">{d.size}</Label>
              <Input id="disk-size" autoComplete="off" spellCheck={false} value={size} onChange={(event) => setSize(event.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="disk-format">{d.format}</Label>
              <Select value={format} onValueChange={setFormat}>
                <SelectTrigger id="disk-format" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="qcow2">{d.formatQcow2}</SelectItem>
                  <SelectItem value="raw">raw</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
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

function ImportDiskDialog({ existing, onClose, onDone }: FormProps) {
  const m = useMessages()
  const d = m.disks
  const [name, setName] = useState('')
  const [file, setFile] = useState('')
  const problem = nameProblem(m, name, existing) ?? (file.trim().startsWith('/') ? null : d.fileRequired)

  const submit = () => {
    if (problem) {
      return
    }
    run(d.actions.import(name), () => InstanceService.DiskImport(name, file.trim()), d.done.imported(name)).then((ok) => ok && onDone())
    onClose()
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <form className="grid gap-4" onSubmit={(event) => { event.preventDefault(); submit() }}>
          <DialogHeader>
            <DialogTitle>{d.importTitle}</DialogTitle>
            <DialogDescription>{d.importDescription}</DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="import-name">{d.diskName}</Label>
            <Input id="import-name" autoFocus autoComplete="off" spellCheck={false} value={name} onChange={(event) => setName(event.target.value)} />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="import-file">{d.imageFile}</Label>
            <PathInput id="import-file" value={file} onChange={setFile} placeholder="/path/to/disk.qcow2" dialogTitle={d.pickImage} />
          </div>
          {problem && (name || file) && <p className="text-xs text-destructive">{problem}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>{m.common.cancel}</Button>
            <Button type="submit" disabled={Boolean(problem)}>{d.import}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function ResizeDiskDialog({ disk, onClose, onDone }: { disk: Disk; onClose: () => void; onDone: () => void }) {
  const m = useMessages()
  const d = m.disks
  const [size, setSize] = useState('')
  const problem = sizeProblem(m, size)

  const submit = () => {
    if (problem) {
      return
    }
    run(d.actions.resize(disk.name), () => InstanceService.DiskResize(disk.name, size), d.done.resized(disk.name)).then((ok) => ok && onDone())
    onClose()
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form className="grid gap-4" onSubmit={(event) => { event.preventDefault(); submit() }}>
          <DialogHeader>
            <DialogTitle>{d.resizeTitle(disk.name)}</DialogTitle>
            <DialogDescription>{d.resizeDescription(formatBytes(disk.size))}</DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="resize-size">{d.newSize}</Label>
            <Input id="resize-size" autoFocus placeholder={d.newSizePlaceholder} autoComplete="off" spellCheck={false} value={size} onChange={(event) => setSize(event.target.value)} />
          </div>
          {problem && size && <p className="text-xs text-destructive">{problem}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>{m.common.cancel}</Button>
            <Button type="submit" disabled={Boolean(problem)}>{d.resizeSubmit}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
