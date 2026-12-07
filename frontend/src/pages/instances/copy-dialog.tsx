import { useState } from 'react'
import { PathInput } from '@/components/path-input'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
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
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { useMessages } from '@/i18n'
import { InstanceService, type Instance } from '@/lib/api'
import { notifyError } from '@/lib/feedback'

interface Props {
  instance: Instance
  onClose: () => void
  // Called with the output of limactl after a successful copy.
  onDone: (output: string) => void
}

// For `limactl copy`: copies files or directories between the host and an instance.
export function CopyDialog({ instance, onClose, onDone }: Props) {
  const m = useMessages()
  const [upload, setUpload] = useState(true)
  const [hostPath, setHostPath] = useState('')
  const [guestPath, setGuestPath] = useState('')
  const [recursive, setRecursive] = useState(false)
  const [busy, setBusy] = useState(false)

  const host = hostPath.trim()
  const guest = guestPath.trim()
  const problem = !host
    ? m.copyDialog.hostRequired
    : !host.startsWith('/')
      ? m.copyDialog.hostNotAbsolute
      : !guest
        ? m.copyDialog.guestRequired
        : null

  const submit = () => {
    if (problem) {
      return
    }
    setBusy(true)
    InstanceService.Copy({ instance: instance.name, upload, hostPaths: [host], guestPath: guest, recursive })
      .then(onDone, (err) => notifyError(m.instances.actions.copyFiles, err))
      .finally(() => setBusy(false))
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <form
          className="grid gap-4"
          onSubmit={(event) => {
            event.preventDefault()
            submit()
          }}
        >
          <DialogHeader>
            <DialogTitle>{m.copyDialog.title(instance.name)}</DialogTitle>
            <DialogDescription>{m.copyDialog.description}</DialogDescription>
          </DialogHeader>

          <RadioGroup value={upload ? 'upload' : 'download'} onValueChange={(value) => setUpload(value === 'upload')}>
            <div className="flex items-center gap-2">
              <RadioGroupItem value="upload" id="copy-upload" />
              <Label htmlFor="copy-upload" className="font-normal">{m.copyDialog.upload}</Label>
            </div>
            <div className="flex items-center gap-2">
              <RadioGroupItem value="download" id="copy-download" />
              <Label htmlFor="copy-download" className="font-normal">{m.copyDialog.download}</Label>
            </div>
          </RadioGroup>

          <div className="grid gap-2">
            <Label htmlFor="copy-host">{upload ? m.copyDialog.hostSource : m.copyDialog.hostTarget}</Label>
            <PathInput
              id="copy-host"
              value={hostPath}
              onChange={setHostPath}
              placeholder="/Users/me/file.txt"
              directory={!upload}
              filesAndDirectories={upload}
              dialogTitle={upload ? m.copyDialog.pickSource : m.copyDialog.pickTarget}
            />
          </div>

          <div className="grid gap-2">
            <Label htmlFor="copy-guest">{upload ? m.copyDialog.guestTarget : m.copyDialog.guestSource}</Label>
            <Input
              id="copy-guest"
              className="font-mono text-xs"
              placeholder="/tmp/file.txt"
              autoComplete="off"
              spellCheck={false}
              value={guestPath}
              onChange={(event) => setGuestPath(event.target.value)}
            />
          </div>

          <Label className="font-normal">
            <Checkbox checked={recursive} onCheckedChange={(checked) => setRecursive(checked === true)} />
            {m.copyDialog.recursive}
          </Label>

          {problem && (host || guest) && <p className="text-xs text-destructive">{problem}</p>}

          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>{m.common.cancel}</Button>
            <Button type="submit" disabled={busy || Boolean(problem)}>{busy ? m.copyDialog.copying : m.copyDialog.copy}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
