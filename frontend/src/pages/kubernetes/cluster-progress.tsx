import { useEffect, useState } from 'react'
import { CheckIcon, CircleAlertIcon, CircleIcon, LoaderCircleIcon, ScrollTextIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useMessages } from '@/i18n'
import type { Cluster, ClusterStep, Instance, Progress } from '@/lib/api'
import { formatDuration } from '@/lib/format'
import { cn } from '@/lib/utils'

// 这些步骤会启动虚拟机，参数是实例名：它们的启动进展和日志可以直接给用户看。
// 停止、移除、删除也带实例名，但没有启动过程可看，不列日志入口。
const INSTANCE_STEPS = new Set(['create-control-plane', 'join-workers', 'start-control-plane', 'start-workers'])
// 这两步第一次做的时候最慢，还没有细分进展时给一句说明。
const SLOW_STEPS = new Set(['create-control-plane', 'join-workers'])

type StepState = 'done' | 'current' | 'failed' | 'pending'

// useNow 在 active 期间每秒给出一次当前时间，用来刷新"已用时"。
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

// elapsedSince 返回从 since（后端给的时间）到 now 经过的毫秒数；since 缺失或读不出来时返回 null。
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
  // 各实例最近一次的启动进展。
  progress: Record<string, Progress>
  onOpenLogs: (instance: string) => void
}

// ClusterProgress 显示集群操作的步骤清单：做完了哪些、现在在哪一步、还剩什么。
// 操作失败后清单还在，停下的那一步标成失败。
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
              {/* 状态除了图标，再用文字说一遍，读屏软件才读得到。 */}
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

// StepDetail 是当前（或出错的）步骤下面的细节：涉及的各台虚拟机进行到哪里，以及看日志的入口。
function StepDetail({ step, running, instances, progress, onOpenLogs }: DetailProps) {
  const m = useMessages()
  const t = m.k8s.progress
  const names = INSTANCE_STEPS.has(step.id) ? (step.args ?? []) : []
  // 只有已经建出来的虚拟机才有日志可看。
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

// InstanceProgress 是一台虚拟机的启动进展：第几步、在做什么，加一条进度条。
function InstanceProgress({ name, progress }: { name?: string; progress: Progress }) {
  const m = useMessages()
  // 正在做第 step 步时，做完的是前面的 step - 1 步。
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
