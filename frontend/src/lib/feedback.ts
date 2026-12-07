import { toast } from 'sonner'
import { messages } from '@/i18n'
import { errorMessage } from '@/lib/format'

// A short notice that an operation succeeded.
export function notifyOk(message: string) {
  toast.success(message)
}

// An operation failed: the title says which one, the body is the error of limactl as it came.
// Errors usually have to be read closely to work out what went wrong, so the notice does not
// go away by itself; the user closes it.
export function notifyError(action: string, err: unknown) {
  toast.error(messages().common.failed(action), {
    description: errorMessage(err),
    duration: Infinity,
    closeButton: true,
  })
}

// Wraps one backend call: shows the error on failure and, optionally, a notice on success.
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
