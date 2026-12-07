import { useState } from 'react'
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
import { Textarea } from '@/components/ui/textarea'
import { useMessages } from '@/i18n'
import { InstanceService, type Instance, type Mount, type Tuning } from '@/lib/api'
import { run } from '@/lib/feedback'
import { MountsField, mountsProblem, splitLines, type MountMode } from './mounts-field'

const GIB = 1024 ** 3

interface Props {
  instance: Instance
  onClose: () => void
}

// For `limactl edit`: changes the size and the mounts, or any setting through --set
// expressions.
export function EditDialog({ instance, onClose }: Props) {
  const m = useMessages()
  const currentMemory = instance.memory / GIB
  const currentDisk = instance.disk / GIB
  const [cpus, setCpus] = useState(String(instance.cpus))
  const [memory, setMemory] = useState(String(currentMemory))
  const [disk, setDisk] = useState(String(currentDisk))
  const [mountMode, setMountMode] = useState<MountMode>('')
  const [mounts, setMounts] = useState<Mount[]>([])
  const [setExprs, setSetExprs] = useState('')

  const cpusValue = Number(cpus)
  const memoryValue = Number(memory)
  const diskValue = Number(disk)

  // Only what was changed is sent to the backend; 0 means unchanged.
  const tuning: Tuning = {
    cpus: cpusValue !== instance.cpus ? cpusValue : 0,
    memoryGiB: memoryValue !== currentMemory ? memoryValue : 0,
    diskGiB: diskValue !== currentDisk ? diskValue : 0,
    mountMode,
    mounts: mountMode === 'custom' ? mounts.map((mount) => ({ ...mount, path: mount.path.trim() })) : [],
    mountType: '',
    networks: [],
    set: splitLines(setExprs),
  }

  const changed =
    tuning.cpus > 0 || tuning.memoryGiB > 0 || tuning.diskGiB > 0 || mountMode !== '' || (tuning.set?.length ?? 0) > 0

  const problem =
    !Number.isInteger(cpusValue) || cpusValue < 1
      ? m.editDialog.cpusInvalid
      : !(memoryValue > 0)
        ? m.editDialog.memoryInvalid
        : !(diskValue > 0)
          ? m.editDialog.diskInvalid
          : diskValue < currentDisk
            ? m.editDialog.diskShrink
            : mountsProblem(m, mountMode, mounts)

  const submit = () => {
    if (problem || !changed) {
      return
    }
    run(m.instances.actions.edit(instance.name), () => InstanceService.Edit(instance.name, tuning), m.instances.done.edited(instance.name))
    onClose()
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <form
          className="grid gap-4"
          onSubmit={(event) => {
            event.preventDefault()
            submit()
          }}
        >
          <DialogHeader>
            <DialogTitle>{m.editDialog.title(instance.name)}</DialogTitle>
            <DialogDescription>{m.editDialog.description}</DialogDescription>
          </DialogHeader>

          <div className="grid grid-cols-3 gap-3">
            <div className="grid gap-2">
              <Label htmlFor="edit-cpus">{m.common.cpuCount}</Label>
              <Input id="edit-cpus" type="number" min={1} step={1} value={cpus} onChange={(event) => setCpus(event.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="edit-memory">{m.common.memoryGiB}</Label>
              <Input id="edit-memory" type="number" min={0.5} step={0.5} value={memory} onChange={(event) => setMemory(event.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="edit-disk">{m.common.diskGiB}</Label>
              <Input id="edit-disk" type="number" min={currentDisk} step={1} value={disk} onChange={(event) => setDisk(event.target.value)} />
            </div>
          </div>

          <div className="grid gap-2">
            <Label>{m.mounts.title}</Label>
            <MountsField
              idPrefix="edit"
              defaultLabel={m.editDialog.keepMounts}
              mode={mountMode}
              mounts={mounts}
              onModeChange={setMountMode}
              onMountsChange={setMounts}
            />
          </div>

          <div className="grid gap-2">
            <Label htmlFor="edit-set">{m.mounts.setExpressions}</Label>
            <Textarea
              id="edit-set"
              className="font-mono text-xs"
              rows={2}
              spellCheck={false}
              placeholder={'.ssh.forwardAgent = true'}
              value={setExprs}
              onChange={(event) => setSetExprs(event.target.value)}
            />
          </div>

          {problem && <p className="text-xs text-destructive">{problem}</p>}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>{m.common.cancel}</Button>
            <Button type="submit" disabled={Boolean(problem) || !changed}>{m.common.save}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
