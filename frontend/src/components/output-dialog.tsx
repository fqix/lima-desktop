import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { useMessages } from '@/i18n'

interface Props {
  title: string
  description?: string
  // 纯文本输出。
  text?: string
  // 图片（data URL），用于截图。
  image?: string
  onClose: () => void
}

// 展示命令输出或截图的只读对话框。
export function OutputDialog({ title, description, text, image, onClose }: Props) {
  const m = useMessages()
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        {image && <img src={image} alt={title} className="max-h-[60vh] w-full rounded-md border object-contain" />}
        {text !== undefined && (
          <pre className="max-h-[60vh] select-text overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted p-3 font-mono text-xs">
            {text.trim() || m.common.noOutput}
          </pre>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{m.common.close}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
