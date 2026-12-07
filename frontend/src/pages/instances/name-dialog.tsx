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
import { useMessages } from '@/i18n'
import { INSTANCE_NAME_PATTERN, InstanceService, type Instance } from '@/lib/api'
import { run } from '@/lib/feedback'

interface Props {
  mode: 'clone' | 'rename'
  instance: Instance
  existingNames: string[]
  onClose: () => void
}

// Clone and rename both need just a new name and share this dialog.
export function NameDialog({ mode, instance, existingNames, onClose }: Props) {
  const m = useMessages()
  const [name, setName] = useState(mode === 'clone' ? `${instance.name}-copy` : instance.name)

  const problem = !name
    ? m.nameDialog.required
    : !INSTANCE_NAME_PATTERN.test(name)
      ? m.nameDialog.invalid
      : existingNames.includes(name)
        ? m.nameDialog.duplicate
        : null

  const submit = () => {
    if (problem) {
      return
    }
    if (mode === 'clone') {
      run(m.instances.actions.clone(instance.name), () => InstanceService.Clone(instance.name, name), m.instances.done.cloned(name))
    } else {
      run(m.instances.actions.rename(instance.name), () => InstanceService.Rename(instance.name, name), m.instances.done.renamed(name))
    }
    onClose()
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form
          className="grid gap-4"
          onSubmit={(event) => {
            event.preventDefault()
            submit()
          }}
        >
          <DialogHeader>
            <DialogTitle>{mode === 'clone' ? m.nameDialog.cloneTitle(instance.name) : m.nameDialog.renameTitle(instance.name)}</DialogTitle>
            <DialogDescription>
              {mode === 'clone' ? m.nameDialog.cloneDescription : m.nameDialog.renameDescription}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="instance-name">{m.nameDialog.newName}</Label>
            <Input
              id="instance-name"
              autoFocus
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              value={name}
              aria-invalid={Boolean(problem)}
              onChange={(event) => setName(event.target.value)}
            />
            {problem && <p className="text-xs text-destructive">{problem}</p>}
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>{m.common.cancel}</Button>
            <Button type="submit" disabled={Boolean(problem)}>{mode === 'clone' ? m.nameDialog.clone : m.nameDialog.rename}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
