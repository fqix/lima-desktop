import { useMemo, useState } from 'react'
import { Clipboard } from '@wailsio/runtime'
import { CircleAlertIcon, CircleCheckIcon, CopyIcon, RefreshCwIcon, Trash2Icon } from 'lucide-react'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { OutputDialog } from '@/components/output-dialog'
import { PageHeader } from '@/components/page-header'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { useResource } from '@/hooks/use-resource'
import { useMessages } from '@/i18n'
import { InstanceService, type Info } from '@/lib/api'
import { notifyError, run } from '@/lib/feedback'

const loadDiagnostics = () => InstanceService.Diagnostics()

// For `limactl info`, `limactl sudoers` and `limactl prune`.
export function DiagnosticsPage({ info }: { info: Info | null }) {
  const m = useMessages()
  const d = m.diagnostics
  const available = info?.available ?? false
  const { data, error, loading, reload } = useResource(loadDiagnostics, available)
  const [keepReferred, setKeepReferred] = useState(true)
  const [confirmPrune, setConfirmPrune] = useState(false)
  const [pruneOutput, setPruneOutput] = useState<string | null>(null)

  // info is one very long line of JSON, which is only readable once it is reformatted; when it
  // cannot be parsed it is shown as it is.
  const prettyInfo = useMemo(() => {
    if (!data) {
      return ''
    }
    try {
      return JSON.stringify(JSON.parse(data.info), null, 2)
    } catch {
      return data.info
    }
  }, [data])

  const copy = (item: { action: string; done: string }, text: string) => run(item.action, () => Clipboard.SetText(text), item.done)

  const prune = () => {
    setConfirmPrune(false)
    InstanceService.Prune(keepReferred).then(setPruneOutput, (err) => notifyError(d.pruneAction, err))
  }

  return (
    <>
      <PageHeader title={m.nav.diagnostics} description={info?.available ? `limactl ${info.version}` : undefined}>
        <Button variant="outline" size="sm" disabled={!available || loading} onClick={reload}>
          <RefreshCwIcon />
          {m.common.refresh}
        </Button>
      </PageHeader>

      <div className="flex-1 space-y-4 overflow-auto p-4">
        {info !== null && !info.available && (
          <Alert variant="destructive">
            <CircleAlertIcon />
            <AlertTitle>{m.common.limactlMissing}</AlertTitle>
            <AlertDescription className="select-text break-all">{info.error || m.common.unknownReason}</AlertDescription>
          </Alert>
        )}

        {error && (
          <Alert variant="destructive">
            <AlertTitle>{d.loadFailed}</AlertTitle>
            <AlertDescription className="select-text break-all whitespace-pre-wrap">{error}</AlertDescription>
          </Alert>
        )}

        <Card>
          <CardHeader>
            <CardTitle>{d.pruneTitle}</CardTitle>
            <CardDescription>{d.pruneDescription}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap items-center gap-4">
            <Label className="font-normal">
              <Checkbox checked={keepReferred} onCheckedChange={(checked) => setKeepReferred(checked === true)} />
              {d.keepReferred}
            </Label>
            <Button variant="outline" size="sm" disabled={!available} onClick={() => setConfirmPrune(true)}>
              <Trash2Icon />
              {d.prune}
            </Button>
          </CardContent>
        </Card>

        {data && (
          <>
            <Card>
              <CardHeader>
                <CardTitle>{d.sudoersTitle}</CardTitle>
                <CardDescription>
                  {d.sudoersDescription}
                </CardDescription>
              </CardHeader>
              <CardContent className="grid gap-3">
                <Alert variant={data.sudoersOK ? 'default' : 'destructive'}>
                  {data.sudoersOK ? <CircleCheckIcon /> : <CircleAlertIcon />}
                  <AlertTitle>{data.sudoersOK ? d.sudoersOK : d.sudoersFailed}</AlertTitle>
                  {data.sudoersCheck.trim() && (
                    <AlertDescription className="select-text break-all whitespace-pre-wrap font-mono text-xs">
                      {data.sudoersCheck.trim()}
                    </AlertDescription>
                  )}
                </Alert>
                {data.sudoers ? (
                  <>
                    <pre className="max-h-48 select-text overflow-auto rounded-md bg-muted p-3 font-mono text-xs">{data.sudoers}</pre>
                    <Button variant="outline" size="sm" className="justify-self-start" onClick={() => copy(d.copySudoers, data.sudoers)}>
                      <CopyIcon />
                      {m.common.copyContent}
                    </Button>
                  </>
                ) : (
                  <p className="select-text break-all text-xs text-muted-foreground">{d.sudoersUnavailable(data.sudoersError)}</p>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>{d.envTitle}</CardTitle>
                <CardDescription>{d.envDescription}</CardDescription>
              </CardHeader>
              <CardContent className="grid gap-3">
                <pre className="max-h-96 select-text overflow-auto rounded-md bg-muted p-3 font-mono text-xs">{prettyInfo}</pre>
                <Button variant="outline" size="sm" className="justify-self-start" onClick={() => copy(d.copyEnv, prettyInfo)}>
                  <CopyIcon />
                  {m.common.copy}
                </Button>
              </CardContent>
            </Card>
          </>
        )}
      </div>

      {confirmPrune && (
        <ConfirmDialog
          title={d.confirmTitle}
          description={
            keepReferred
              ? d.confirmKeep
              : d.confirmAll
          }
          confirmLabel={d.prune}
          destructive
          onClose={() => setConfirmPrune(false)}
          onConfirm={prune}
        />
      )}

      {pruneOutput !== null && (
        <OutputDialog title={d.pruneDone} text={pruneOutput} onClose={() => setPruneOutput(null)} />
      )}
    </>
  )
}
