import { CircleAlertIcon, DownloadIcon } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import type { LimaInstallState } from '@/hooks/use-instances'
import { useMessages } from '@/i18n'
import type { Info } from '@/lib/api'
import { formatBytes } from '@/lib/format'

// The install command the Lima documentation gives for each system
// (https://lima-vm.io/docs/installation/).
function installCommand(os: string): string {
  return os === 'windows' ? 'winget install Lima.Lima' : 'brew install lima'
}

function hostOf(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

// What the instances page shows when no limactl is found: the reason, a download when one is
// available, and how to install it yourself.
export function LimaMissing({ info, install }: { info: Info; install: LimaInstallState }) {
  const m = useMessages()
  const t = m.limaInstall
  const os = info.platform.split('/')[0]
  const command = <code className="select-text rounded bg-muted px-1">{installCommand(os)}</code>
  const { download } = info
  const { progress } = install

  return (
    <div className="mx-auto mt-[12vh] max-w-md text-center">
      <h2 className="mb-2 text-base font-semibold">{m.common.limactlMissing}</h2>
      <p className="mb-4 break-all">{info.error || m.common.unknownReason}</p>

      {download && progress && (
        <div className="mb-4">
          <InstallProgress progress={progress} />
          <Button variant="outline" size="sm" className="mt-3" onClick={install.cancel}>
            {m.common.cancel}
          </Button>
        </div>
      )}

      {download && !progress && (
        <div className="mb-4">
          {install.error && (
            <Alert variant="destructive" className="mb-3">
              <CircleAlertIcon />
              <AlertTitle>{t.failed}</AlertTitle>
              <AlertDescription className="select-text break-all whitespace-pre-wrap">{install.error}</AlertDescription>
            </Alert>
          )}
          <Button onClick={install.start}>
            <DownloadIcon />
            {install.error ? t.retry : t.download(download.version)}
          </Button>
          <p className="mt-3 text-xs text-muted-foreground">
            {t.hint(
              hostOf(download.url),
              download.size > 0 ? formatBytes(download.size) : null,
              <code className="select-text break-all rounded bg-muted px-1">{download.dir}</code>,
            )}
          </p>
        </div>
      )}

      <p className="text-xs text-muted-foreground">{download ? t.manualHint(command) : m.instances.installHint(command)}</p>
      {os === 'linux' && <p className="mt-2 text-xs text-muted-foreground">{t.linuxNote}</p>}
      {os === 'windows' && <p className="mt-2 text-xs text-muted-foreground">{t.windowsNote}</p>}
    </div>
  )
}

function InstallProgress({ progress }: { progress: NonNullable<LimaInstallState['progress']> }) {
  const t = useMessages().limaInstall
  const downloading = progress.phase === 'downloading'
  // With an unknown total size, or while extracting, there is no percentage to show.
  const known = downloading && progress.total > 0
  const percent = known ? Math.min(100, Math.round((progress.done / progress.total) * 100)) : undefined
  const label = downloading ? t.downloading : t.extracting

  return (
    <div>
      <div className="mb-2 flex items-baseline justify-between text-xs">
        <span>{label}</span>
        {known && (
          <span className="tabular-nums text-muted-foreground">
            {t.progress(formatBytes(progress.done), formatBytes(progress.total))}
          </span>
        )}
      </div>
      <div
        role="progressbar"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        className="h-1.5 overflow-hidden rounded-full bg-muted"
      >
        <div
          className={known ? 'h-full rounded-full bg-primary transition-[width] duration-200' : 'h-full w-full animate-pulse rounded-full bg-primary/60'}
          style={known ? { width: `${percent}%` } : undefined}
        />
      </div>
    </div>
  )
}
