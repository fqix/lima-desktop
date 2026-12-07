import { useRef, useState, type ReactNode } from 'react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useMessages } from '@/i18n'

interface Props {
  title: string
  description: ReactNode
  confirmLabel: string
  // When set, this text has to be typed exactly to confirm. For operations that cannot be
  // undone, such as deleting.
  requireText?: string
  destructive?: boolean
  onConfirm: () => void
  onClose: () => void
}

export function ConfirmDialog({
  title,
  description,
  confirmLabel,
  requireText,
  destructive = false,
  onConfirm,
  onClose,
}: Props) {
  const m = useMessages()
  const [typed, setTyped] = useState('')
  const inputRef = useRef<HTMLInputElement | null>(null)
  const allowed = requireText === undefined || typed === requireText

  return (
    <AlertDialog open onOpenChange={(open) => !open && onClose()}>
      <AlertDialogContent
        // The dialog puts the focus on the "Cancel" button by default; when a confirmation text has to
        // be typed, the input field gets the focus directly.
        onOpenAutoFocus={(event) => {
          if (inputRef.current) {
            event.preventDefault()
            inputRef.current.focus()
          }
        }}
      >
        <AlertDialogHeader>
          <AlertDialogTitle className="break-all">{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {requireText !== undefined && (
          <div className="grid gap-2">
            <Label htmlFor="confirm-text">
              {m.common.confirmPrefix} <code className="select-text rounded bg-muted px-1 font-mono">{requireText}</code> {m.common.confirmSuffix}
            </Label>
            <Input
              id="confirm-text"
              ref={inputRef}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              value={typed}
              onChange={(event) => setTyped(event.target.value)}
            />
          </div>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel>{m.common.cancel}</AlertDialogCancel>
          <AlertDialogAction
            variant={destructive ? 'destructive' : 'default'}
            disabled={!allowed}
            onClick={onConfirm}
          >
            {confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
