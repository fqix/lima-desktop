import { toast } from 'sonner'
import { messages } from '@/i18n'
import { errorMessage } from '@/lib/format'

// 操作成功的简短提示。
export function notifyOk(message: string) {
  toast.success(message)
}

// 操作失败：标题说明是哪个操作，正文是 limactl 的报错原文。
// 报错往往要对照着排查，所以不自动消失，由用户手动关闭。
export function notifyError(action: string, err: unknown) {
  toast.error(messages().common.failed(action), {
    description: errorMessage(err),
    duration: Infinity,
    closeButton: true,
  })
}

// 把一次后端调用包起来：失败时弹出报错，成功时可选地提示。
export function run(action: string, call: () => Promise<unknown>, okMessage?: string): Promise<boolean> {
  return call().then(
    () => {
      if (okMessage) {
        notifyOk(okMessage)
      }
      return true
    },
    (err) => {
      notifyError(action, err)
      return false
    },
  )
}
