import { useEffect, useState, type ReactNode } from 'react'
import { Browser, Clipboard } from '@wailsio/runtime'
import { CircleAlertIcon, CopyIcon, DownloadIcon, ExternalLinkIcon, RefreshCwIcon, RotateCwIcon } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { PathInput } from '@/components/path-input'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Switch } from '@/components/ui/switch'
import { useResource } from '@/hooks/use-resource'
import { useLanguage, useMessages, type Messages } from '@/i18n'
import { SettingsService, type AppUpdate, type UpdateStatus, type VersionCheck } from '@/lib/api'
import { notifyError, run } from '@/lib/feedback'
import { formatBytes } from '@/lib/format'

const loadSettings = () => SettingsService.Get()

// How limactl is chosen: found by the app, or a path the user gives.
type LimactlMode = 'auto' | 'custom'

interface Props {
  // What is known about new versions; null until the backend has answered.
  updates: UpdateStatus | null
  // Called after the limactl in use was changed, so that the rest of the app reads everything
  // again from the new one.
  onLimactlChanged: () => void
}

// The settings page: which limactl the app uses, and the check for new versions.
export function SettingsPage({ updates, onLimactlChanged }: Props) {
  const m = useMessages()
  const t = m.settings
  const language = useLanguage()
  const { data, error, reload } = useResource(loadSettings, true)

  const [mode, setMode] = useState<LimactlMode>('auto')
  const [path, setPath] = useState('')
  const [applying, setApplying] = useState(false)

  // The form follows what is saved, also after a change was applied.
  const savedPath = data?.settings.limactlPath ?? ''
  useEffect(() => {
    setMode(savedPath ? 'custom' : 'auto')
    setPath(savedPath)
  }, [savedPath])

  const wanted = mode === 'custom' ? path.trim() : ''
  const changed = data !== null && wanted !== savedPath
  const applyLimactl = () => {
    setApplying(true)
    run(t.applyLimactl, () => SettingsService.SetLimactlPath(wanted), t.limactlApplied).then((ok) => {
      setApplying(false)
      if (ok) {
        reload()
        onLimactlChanged()
      }
    })
  }

  const setAutoCheck = (enabled: boolean) => {
    run(t.saveSettings, () => SettingsService.SetAutoCheckUpdates(enabled)).then(reload)
  }
  // The result comes back through the updates:changed event as well, which is what the page shows.
  const checkNow = () => {
    SettingsService.CheckUpdates().catch((err) => notifyError(t.checkUpdates, err))
  }

  const limactl = data?.limactl
  const checkedAt = updates?.checkedAt ? new Date(updates.checkedAt).toLocaleString(language === 'system' ? undefined : language) : null

  return (
    <>
      <PageHeader title={m.nav.settings} description={data?.appVersion ? t.appVersion(data.appVersion) : undefined} />

      <div className="flex-1 space-y-4 overflow-auto p-4">
        {error && (
          <Alert variant="destructive">
            <AlertTitle>{t.loadFailed}</AlertTitle>
            <AlertDescription className="select-text break-all whitespace-pre-wrap">{error}</AlertDescription>
          </Alert>
        )}

        <Card>
          <CardHeader>
            <CardTitle>{t.limactlTitle}</CardTitle>
            <CardDescription>{t.limactlDescription}</CardDescription>
          </CardHeader>
          <CardContent className="grid gap-4">
            {limactl && (
              <dl className="grid grid-cols-[7rem_1fr] gap-x-3 gap-y-1.5 text-sm" aria-label={t.limactlInUse}>
                <dt className="text-muted-foreground">{t.limactlInUse}</dt>
                <dd className="flex min-w-0 flex-wrap items-center gap-2">
                  {limactl.binary ? (
                    <>
                      <span className="select-text break-all font-mono text-xs">{limactl.binary}</span>
                      {data.limactlSource && <Badge variant="secondary">{t.sources[data.limactlSource as keyof typeof t.sources] ?? data.limactlSource}</Badge>}
                    </>
                  ) : (
                    <span className="text-muted-foreground">{m.common.none}</span>
                  )}
                </dd>
                <dt className="text-muted-foreground">{t.limactlVersion}</dt>
                <dd>{limactl.available ? limactl.version : <span className="text-muted-foreground">{m.common.none}</span>}</dd>
              </dl>
            )}
            {limactl && !limactl.available && (
              <Alert variant="destructive">
                <CircleAlertIcon />
                <AlertTitle>{m.common.limactlMissing}</AlertTitle>
                <AlertDescription className="select-text break-all">{limactl.error || m.common.unknownReason}</AlertDescription>
              </Alert>
            )}

            <RadioGroup value={mode} onValueChange={(value) => setMode(value as LimactlMode)} aria-label={t.limactlTitle}>
              <Label className="items-start font-normal">
                <RadioGroupItem value="auto" className="mt-0.5" />
                <span className="grid gap-1">
                  {t.limactlAuto}
                  <span className="text-xs text-muted-foreground">{t.limactlAutoHint}</span>
                </span>
              </Label>
              <Label className="items-start font-normal">
                <RadioGroupItem value="custom" className="mt-0.5" />
                <span className="grid gap-1">
                  {t.limactlCustom}
                  <span className="text-xs text-muted-foreground">{t.limactlCustomHint}</span>
                </span>
              </Label>
            </RadioGroup>
            {mode === 'custom' && (
              <div className="grid gap-2 pl-6">
                <Label htmlFor="settings-limactl-path">{t.limactlPath}</Label>
                <PathInput id="settings-limactl-path" value={path} onChange={setPath} placeholder="/opt/homebrew/bin/limactl" dialogTitle={t.limactlPath} />
              </div>
            )}
            <div>
              <Button size="sm" disabled={!changed || applying || (mode === 'custom' && !wanted)} onClick={applyLimactl}>
                {t.apply}
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>{t.updatesTitle}</CardTitle>
            <CardDescription>{t.updatesDescription}</CardDescription>
          </CardHeader>
          <CardContent className="grid gap-4">
            <Label className="items-start font-normal">
              <Switch
                className="mt-0.5"
                checked={data?.settings.autoCheckUpdates ?? false}
                disabled={data === null}
                onCheckedChange={setAutoCheck}
              />
              <span className="grid gap-1">
                {t.autoCheck}
                <span className="text-xs text-muted-foreground">{t.autoCheckHint}</span>
              </span>
            </Label>

            <ul className="grid gap-3" aria-label={t.updatesTitle}>
              <VersionRow name="Lima Desktop" check={updates?.app}>
                {updates?.app.available && <AppUpdateControls update={updates.appUpdate} />}
              </VersionRow>
              <VersionRow
                name="Lima"
                check={updates?.lima}
                hint={updates?.lima.available ? (data?.limactlSource === 'managed' ? t.limaManagedHint : t.limaUpdateHint) : undefined}
              />
            </ul>

            {updates?.error && (
              <Alert variant="destructive">
                <CircleAlertIcon />
                <AlertTitle>{t.checkFailed}</AlertTitle>
                <AlertDescription className="select-text break-all whitespace-pre-wrap">{updates.error}</AlertDescription>
              </Alert>
            )}

            <div className="flex flex-wrap items-center gap-3">
              <Button variant="outline" size="sm" disabled={updates?.checking ?? false} onClick={checkNow}>
                <RefreshCwIcon className={updates?.checking ? 'animate-spin' : undefined} />
                {updates?.checking ? t.checking : t.checkNow}
              </Button>
              <span className="text-xs text-muted-foreground">{checkedAt ? t.checkedAt(checkedAt) : t.neverChecked}</span>
            </div>
          </CardContent>
        </Card>
      </div>
    </>
  )
}

// One product in the update list: the version in use, the latest one, and where to get it.
function VersionRow({ name, check, hint, children }: { name: string; check: VersionCheck | undefined; hint?: string; children?: ReactNode }) {
  const m = useMessages()
  const t = m.settings
  return (
    <li className="grid gap-1 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{name}</span>
        <span className="text-muted-foreground">{describeVersions(m, check)}</span>
        {check?.available && <Badge>{t.updateAvailable}</Badge>}
        {check?.latest && !check.available && check.current && <Badge variant="secondary">{t.upToDate}</Badge>}
        {check?.available && check.url && (
          <Button
            variant="link"
            size="sm"
            className="h-auto p-0"
            onClick={() => Browser.OpenURL(check.url).catch((err) => notifyError(t.openRelease, err))}
          >
            <ExternalLinkIcon />
            {t.openRelease}
          </Button>
        )}
      </div>
      {check?.available && check.url && <span className="select-text break-all font-mono text-xs text-muted-foreground">{check.url}</span>}
      {hint && <span className="text-xs text-muted-foreground">{hint}</span>}
      {children}
    </li>
  )
}

// The command of the one-line install script, for the copies of the app that cannot replace
// themselves.
const INSTALL_COMMAND = 'curl -fsSL https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.sh | sh'

// Installing the new version of the app: the button that starts it, the progress of the
// download, and the restart at the end. A copy of the app that cannot replace itself says why,
// and what to do instead.
function AppUpdateControls({ update }: { update: AppUpdate }) {
  const t = useMessages().settings

  if (update.method === 'manual') {
    if (update.reason !== 'package') {
      const reasons: Record<string, string> = { development: t.updateDevelopment, 'not-installed': t.updateNotInstalled }
      return <span className="text-xs text-muted-foreground">{reasons[update.reason] ?? t.appUpdateHint}</span>
    }
    return (
      <div className="grid gap-1.5">
        <span className="text-xs text-muted-foreground">{t.updatePackage}</span>
        <div className="flex items-center gap-2">
          <code className="select-text break-all rounded-md bg-muted px-2 py-1 font-mono text-xs">{INSTALL_COMMAND}</code>
          <Button variant="outline" size="sm" onClick={() => run(t.copyCommand, () => Clipboard.SetText(INSTALL_COMMAND), t.commandCopied)}>
            <CopyIcon />
            {t.copy}
          </Button>
        </div>
      </div>
    )
  }

  // The outcome also arrives through the updates:changed event, which is what is shown; only an
  // error that the event cannot carry (a refusal before anything started) is reported here.
  const install = () => {
    SettingsService.InstallAppUpdate().catch((err) => notifyError(t.installUpdate, err))
  }
  const restart = () => {
    SettingsService.RestartApp().catch((err) => notifyError(t.restart, err))
  }
  const installer = update.method === 'installer'

  switch (update.phase) {
    case 'downloading': {
      const known = update.total > 0
      const percent = known ? Math.min(100, Math.round((update.done / update.total) * 100)) : undefined
      return (
        <div className="grid max-w-md gap-2">
          <div className="flex items-baseline justify-between text-xs">
            <span>{t.downloadingUpdate(update.version)}</span>
            {known && <span className="tabular-nums text-muted-foreground">{`${formatBytes(update.done)} / ${formatBytes(update.total)}`}</span>}
          </div>
          <div
            role="progressbar"
            aria-label={t.downloadingUpdate(update.version)}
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
          <div>
            <Button variant="outline" size="sm" onClick={() => SettingsService.CancelAppUpdate().catch(() => undefined)}>
              {t.cancelUpdate}
            </Button>
          </div>
        </div>
      )
    }
    case 'installing':
      return <span className="text-xs text-muted-foreground">{t.installingUpdate(update.version)}</span>
    case 'installed':
      return (
        <div className="grid gap-2">
          <span className="text-xs">{installer ? t.installerReady(update.version) : t.updateInstalled(update.version)}</span>
          <div>
            <Button size="sm" onClick={restart}>
              <RotateCwIcon />
              {installer ? t.quitAndInstall : t.restartNow}
            </Button>
          </div>
        </div>
      )
    default:
      return (
        <div className="grid gap-2">
          {update.phase === 'failed' && (
            <Alert variant="destructive">
              <CircleAlertIcon />
              <AlertTitle>{t.updateFailed}</AlertTitle>
              <AlertDescription className="select-text break-all whitespace-pre-wrap">{update.error}</AlertDescription>
            </Alert>
          )}
          <span className="text-xs text-muted-foreground">{installer ? t.installHintInstaller : t.installHint}</span>
          <div>
            <Button size="sm" onClick={install}>
              <DownloadIcon />
              {update.phase === 'failed' ? t.retryUpdate : t.installUpdateButton}
            </Button>
          </div>
        </div>
      )
  }
}

function describeVersions(m: Messages, check: VersionCheck | undefined): string {
  const t = m.settings
  const current = check?.current ? t.currentVersion(check.current) : t.currentUnknown
  return check?.latest ? `${current} · ${t.latestVersion(check.latest)}` : current
}
