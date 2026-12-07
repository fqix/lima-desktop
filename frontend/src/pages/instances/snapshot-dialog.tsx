import { useCallback, useEffect, useState } from 'react'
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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useMessages } from '@/i18n'
import { InstanceService, type Instance } from '@/lib/api'
import { notifyError, notifyOk } from '@/lib/feedback'
import { errorMessage } from '@/lib/format'

// The rule for snapshot names, same as in the backend.
const TAG_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]*$/

interface Props {
  instance: Instance
  onClose: () => void
}

// For `limactl snapshot`. The command is still experimental in Lima and not supported by every
// driver; when it is not, the error of limactl is shown as it is.
export function SnapshotDialog({ instance, onClose }: Props) {
  const m = useMessages()
  const { name } = instance
  const [tags, setTags] = useState<string[] | null>(null)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [newTag, setNewTag] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    InstanceService.SnapshotTags(name).then(
      (next) => {
        setTags(next ?? [])
        setLoadError(null)
      },
      (err) => setLoadError(errorMessage(err)),
    )
  }, [name])

  useEffect(load, [load])

  const act = (action: 'create' | 'apply' | 'delete', tag: string) => {
    setBusy(true)
    InstanceService.Snapshot(name, action, tag)
      .then(
        () => {
          notifyOk(m.snapshot.done[action](tag))
          if (action === 'create') {
            setNewTag('')
          }
          load()
        },
        (err) => notifyError(m.snapshot.action[action](tag), err),
      )
      .finally(() => setBusy(false))
  }

  const tagProblem = newTag && !TAG_PATTERN.test(newTag) ? m.snapshot.tagInvalid : tags?.includes(newTag) ? m.snapshot.tagDuplicate : null

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{m.snapshot.title(name)}</DialogTitle>
          <DialogDescription>{m.snapshot.description}</DialogDescription>
        </DialogHeader>

        {loadError && (
          <Alert variant="destructive">
            <AlertTitle>{m.snapshot.loadFailed}</AlertTitle>
            <AlertDescription className="select-text break-all whitespace-pre-wrap">
              {loadError}
              {/unimplemented/.test(loadError) && `\n\n${m.snapshot.unsupported(instance.vmType)}`}
            </AlertDescription>
          </Alert>
        )}

        {tags !== null && (
          <div className="grid gap-2">
            {tags.length === 0 && <p className="text-xs text-muted-foreground">{m.snapshot.empty}</p>}
            {tags.map((tag) => (
              <div className="flex items-center gap-2 rounded-md border px-3 py-1.5" key={tag}>
                <span className="flex-1 select-text truncate font-mono text-xs">{tag}</span>
                <Button variant="outline" size="sm" disabled={busy} onClick={() => act('apply', tag)}>{m.snapshot.restore}</Button>
                <Button variant="ghost" size="sm" className="text-destructive" disabled={busy} onClick={() => act('delete', tag)}>
                  {m.common.delete}
                </Button>
              </div>
            ))}
          </div>
        )}

        <form
          className="grid gap-2"
          onSubmit={(event) => {
            event.preventDefault()
            if (newTag && !tagProblem) {
              act('create', newTag)
            }
          }}
        >
          <Label htmlFor="snapshot-tag">{m.snapshot.newSnapshot}</Label>
          <div className="flex gap-2">
            <Input
              id="snapshot-tag"
              placeholder={m.snapshot.tagPlaceholder}
              autoComplete="off"
              spellCheck={false}
              value={newTag}
              aria-invalid={Boolean(tagProblem)}
              onChange={(event) => setNewTag(event.target.value)}
            />
            <Button type="submit" disabled={busy || !newTag || Boolean(tagProblem)}>{m.common.create}</Button>
          </div>
          {tagProblem && <p className="text-xs text-destructive">{tagProblem}</p>}
        </form>

        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{m.common.close}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
