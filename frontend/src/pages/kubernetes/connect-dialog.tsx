import { useEffect, useState, type ReactNode } from 'react'
import { Clipboard } from '@wailsio/runtime'
import { CopyIcon } from 'lucide-react'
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
import { useMessages } from '@/i18n'
import { ClusterService, type Cluster, type KubeconfigInfo } from '@/lib/api'
import { run } from '@/lib/feedback'
import { errorMessage, shellQuote } from '@/lib/format'

interface Props {
  cluster: Cluster
  onClose: () => void
}

// Connecting to a cluster: tells the user where the kubeconfig is and how to use it, and lets
// them look at its content.
export function ConnectDialog({ cluster, onClose }: Props) {
  const m = useMessages()
  const [info, setInfo] = useState<KubeconfigInfo | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [showContent, setShowContent] = useState(false)

  useEffect(() => {
    let alive = true
    ClusterService.Kubeconfig(cluster.name).then(
      (next) => alive && setInfo(next),
      (err) => alive && setError(errorMessage(err)),
    )
    return () => {
      alive = false
    }
  }, [cluster.name])

  const copy = (item: { action: string; done: string }, text: string) => run(item.action, () => Clipboard.SetText(text), item.done)
  const copyCommandLabel = m.connect.copyCommand.action
  const exportCommand = info ? `export KUBECONFIG=${shellQuote(info.path)}` : ''
  const oneOff = info ? `kubectl --kubeconfig ${shellQuote(info.path)} get nodes` : ''

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[calc(100vh-2rem)] grid-rows-[auto_minmax(0,1fr)_auto] sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{m.connect.title(cluster.name)}</DialogTitle>
          <DialogDescription>
            {m.connect.description}
          </DialogDescription>
        </DialogHeader>

        <div className="-mr-2 overflow-y-auto pr-2">
          <div className="grid gap-4">
            {error && (
              <Alert variant="destructive">
                <AlertTitle>{m.connect.exportFailed}</AlertTitle>
                <AlertDescription className="select-text break-all whitespace-pre-wrap">
                  {error}
                  {'\n'}
                  {m.connect.needsRunning}
                </AlertDescription>
              </Alert>
            )}

            {info && (
              <>
                <Step index={1} title={m.connect.stepExport}>
                  <Command text={exportCommand} label={copyCommandLabel} onCopy={() => copy(m.connect.copyCommand, exportCommand)} />
                </Step>
                <Step index={2} title={m.connect.stepVerify}>
                  <Command text="kubectl get nodes" label={copyCommandLabel} onCopy={() => copy(m.connect.copyCommand, 'kubectl get nodes')} />
                </Step>
                <Step title={m.connect.stepOneOff}>
                  <Command text={oneOff} label={copyCommandLabel} onCopy={() => copy(m.connect.copyCommand, oneOff)} />
                </Step>

                <dl className="grid grid-cols-[6rem_1fr] gap-x-3 gap-y-1.5 text-sm">
                  <dt className="text-muted-foreground">{m.connect.apiAddress}</dt>
                  <dd className="select-text font-mono text-xs">{info.server}</dd>
                  <dt className="text-muted-foreground">{m.connect.filePath}</dt>
                  <dd className="select-text break-all font-mono text-xs">{info.path}</dd>
                </dl>

                <div className="grid gap-2">
                  <div className="flex items-center gap-2">
                    <Button variant="outline" size="sm" onClick={() => setShowContent((current) => !current)}>
                      {showContent ? m.connect.hide : m.connect.show}
                    </Button>
                    <Button variant="outline" size="sm" onClick={() => copy(m.connect.copyKubeconfig, info.content)}>
                      <CopyIcon />
                      {m.common.copyContent}
                    </Button>
                    <span className="text-xs text-muted-foreground">{m.connect.secretWarning}</span>
                  </div>
                  {showContent && (
                    <pre className="max-h-64 select-text overflow-auto rounded-md bg-muted p-3 font-mono text-xs">{info.content}</pre>
                  )}
                </div>
              </>
            )}

            {!info && !error && <p className="text-xs text-muted-foreground">{m.connect.exporting}</p>}
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{m.common.close}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function Step({ index, title, children }: { index?: number; title: string; children: ReactNode }) {
  return (
    <div className="grid gap-1.5">
      <p className="text-sm">
        {index !== undefined && <span className="mr-1.5 text-muted-foreground">{index}.</span>}
        {title}
      </p>
      {children}
    </div>
  )
}

function Command({ text, label, onCopy }: { text: string; label: string; onCopy: () => void }) {
  return (
    <div className="flex items-center gap-2 rounded-md bg-muted px-3 py-1.5">
      <code className="flex-1 select-text break-all font-mono text-xs">{text}</code>
      <Button variant="ghost" size="icon-xs" aria-label={label} onClick={onCopy}>
        <CopyIcon />
      </Button>
    </div>
  )
}
