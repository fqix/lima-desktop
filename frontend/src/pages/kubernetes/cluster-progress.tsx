import { useEffect, useState } from 'react'
import { CheckIcon, CircleAlertIcon, CircleIcon, LoaderCircleIcon, ScrollTextIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useMessages } from '@/i18n'
import type { Cluster, ClusterStep, Instance, Progress } from '@/lib/api'
import { formatDuration } from '@/lib/format'
import { cn } from '@/lib/utils'

// These steps start VMs and their arguments are instance names: the start progress and the logs
// of those instances can be shown to the user directly. Stopping, removing and deleting carry
// instance names too, but have no start to watch, so they get no link to the logs.
const INSTANCE_STEPS = new Set(['create-control-plane', 'join-workers', 'start-control-plane', 'start-workers'])
// These two steps are the slowest the first time they run; while there is no finer-grained
// progress yet, they get a sentence of explanation.
const SLOW_STEPS = new Set(['create-control-plane', 'join-workers'])

type StepState = 'done' | 'current' | 'failed' | 'pending'

// useNow gives the current time once a second while active; it keeps the elapsed time fresh.
export function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) {
      return
    }
    setNow(Date.now())
    const timer = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [active])
  return now
}

// elapsedSince returns the milliseconds from since (a time given by the backend) to now, or
// null when since is missing or cannot be parsed.
export function elapsedSince(since: string | null | undefined, now: number): number | null {
  if (!since) {
    return null
  }
  const started = Date.parse(since)
  return Number.isNaN(started) ? null : Math.max(0, now - started)
}

interface Props {
  cluster: Cluster
  instances: Map<string, Instance>
  // The latest start progress of each instance.
  progress: Record<string, Progress>
  onOpenLogs: (instance: string) => void
}

// ClusterProgress shows the checklist of a cluster operation: what is done, which step is
// running, and what is left. After a failure the checklist stays, with the step it stopped at
// marked as failed.
export function ClusterProgress({ cluster, instances, progress, onOpenLogs }: Props) {
  const m = useMessages()
  const t = m.k8s.progress
  const busy = cluster.phase !== ''
  const now = useNow(busy)
  const plan = cluster.plan ?? []
  if (plan.length === 0 || (!busy && !cluster.error)) {
    return null
  }

  const stateOf = (index: number): StepState => {
    if (index < cluster.stepIndex) {
      return 'done'
    }
    if (index > cluster.stepIndex) {
      return 'pending'
    }
    return busy ? 'current' : 'failed'
  }

  return (
    <ol aria-label={t.title} className="grid gap-2 rounded-lg border p-3 text-sm">
      {plan.map((step, index) => {
        const state = stateOf(index)
        const active = state === 'current' || state === 'failed'
        const elapsed = state === 'current' ? elapsedSince(cluster.stepStartedAt, now) : null
        return (
          <li key={`${index}-${step.id}`} data-state={state} aria-current={state === 'current' ? 'step' : undefined}>
            <div className="flex items-center gap-2">
              <StepIcon state={state} />
              {/* The state is also said in words, not only shown as an icon, so that screen readers can read it. */}
              <span className="sr-only">{t.states[state]}</span>
              <span className={cn(state === 'pending' && 'text-muted-foreground', state === 'failed' && 'text-destructive', active && 'font-medium')}>
                {m.k8s.step(step.id, step.args ?? [])}
              </span>
              {elapsed !== null && <span className="ml-auto text-xs tabular-nums text-muted-foreground">{formatDuration(elapsed)}</span>}
            </div>
            {active && <StepDetail step={step} running={state === 'current'} instances={instances} progress={progress} onOpenLogs={onOpenLogs} />}
          </li>
        )
      })}
    </ol>
  )
}

function StepIcon({ state }: { state: StepState }) {
  const className = 'size-4 shrink-0'
  switch (state) {
    case 'done':
      return <CheckIcon aria-hidden className={cn(className, 'text-emerald-600 dark:text-emerald-400')} />
    case 'current':
      return <LoaderCircleIcon aria-hidden className={cn(className, 'animate-spin text-primary')} />
    case 'failed':
      return <CircleAlertIcon aria-hidden className={cn(className, 'text-destructive')} />
    default:
      return <CircleIcon aria-hidden className={cn(className, 'text-muted-foreground/50')} />
  }
}

interface DetailProps {
  step: ClusterStep
  running: boolean
  instances: Map<string, Instance>
  progress: Record<string, Progress>
  onOpenLogs: (instance: string) => void
}

// StepDetail is the detail under the current (or failed) step: how far each VM involved has
// got, and the link to the logs.
function StepDetail({ step, running, instances, progress, onOpenLogs }: DetailProps) {
  const m = useMessages()
  const t = m.k8s.progress
  const names = INSTANCE_STEPS.has(step.id) ? (step.args ?? []) : []
  // Only VMs that have been created have logs to look at.
  const existing = names.filter((name) => instances.has(name))
  const tracked = running ? names.filter((name) => progress[name]) : []
  if (existing.length === 0 && tracked.length === 0 && !(running && SLOW_STEPS.has(step.id))) {
    return null
  }

  return (
    <div className="mt-1.5 ml-6 grid gap-1.5">
      {tracked.map((name) => (
        <InstanceProgress key={name} name={names.length > 1 ? name : undefined} progress={progress[name]} />
      ))}
      {running && tracked.length === 0 && SLOW_STEPS.has(step.id) && <p className="text-xs text-muted-foreground">{t.firstRunHint}</p>}
      {existing.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {existing.map((name) => (
            <Button key={name} variant="outline" size="xs" onClick={() => onOpenLogs(name)}>
              <ScrollTextIcon />
              {existing.length > 1 ? `${t.viewLogs} · ${name}` : t.viewLogs}
            </Button>
          ))}
        </div>
      )}
    </div>
  )
}

// InstanceProgress is the start progress of one VM: which step, what it is doing, and a
// progress bar.
function InstanceProgress({ name, progress }: { name?: string; progress: Progress }) {
  const m = useMessages()
  // While step number `step` is running, the completed ones are the step - 1 before it.
  const completed = progress.done ? progress.step : progress.step - 1
  const percent = progress.total > 0 ? Math.min(100, Math.max(0, Math.round((completed / progress.total) * 100))) : 0
  const label = m.instance.progressStep(progress.description)
  return (
    <div>
      <div className="mb-1 flex items-baseline gap-2 text-xs">
        {name && <span className="shrink-0 font-medium">{name}</span>}
        <span className="shrink-0 tabular-nums text-muted-foreground">
          {progress.step}/{progress.total}
        </span>
        <span className="truncate" title={label}>
          {label}
        </span>
      </div>
      <div
        role="progressbar"
        aria-label={name ? `${name}: ${label}` : label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        className="h-1 overflow-hidden rounded-full bg-muted"
      >
        <div className="h-full rounded-full bg-primary transition-[width] duration-300" style={{ width: `${percent}%` }} />
      </div>
    </div>
  )
}
