import { useEffect, useRef, useState } from 'react'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { useMessages } from '@/i18n'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { InstanceService, type LogFile } from '@/lib/api'
import { errorMessage, formatBytes } from '@/lib/format'
import { cn } from '@/lib/utils'

const POLL_MS = 1000
// The most lines kept in the UI; beyond that the oldest are dropped.
const MAX_LINES = 5000

interface Line {
  key: number
  time: string
  level: string
  text: string
}

// The host agent log has one JSON object per line: {"level":"info","msg":"…","time":"…"}.
// A line that parses is split into time, level and message; any other line is shown whole.
function parseLine(raw: string, key: number): Line {
  if (raw.startsWith('{')) {
    try {
      const entry = JSON.parse(raw) as Record<string, unknown>
      if (typeof entry.msg === 'string') {
        const time = typeof entry.time === 'string' ? entry.time.slice(11, 19) : ''
        const level = typeof entry.level === 'string' ? entry.level : ''
        const extra = Object.entries(entry)
          .filter(([field]) => !['msg', 'time', 'level'].includes(field))
          .map(([field, value]) => `${field}=${typeof value === 'string' ? value : JSON.stringify(value)}`)
          .join(' ')
        return { key, time, level, text: extra ? `${entry.msg}  ${extra}` : entry.msg }
      }
    } catch {
      // Not valid JSON: treat it as plain text.
    }
  }
  return { key, time: '', level: '', text: raw }
}

// The instance log viewer: reads what was added once a second, like tail -f.
export function LogViewer({ instance }: { instance: string }) {
  const m = useMessages()
  // What each log file is for, shown in the select.
  const hints: Record<string, string> = m.logs.hints
  const [files, setFiles] = useState<LogFile[] | null>(null)
  const [file, setFile] = useState('')
  const [lines, setLines] = useState<Line[]>([])
  const [error, setError] = useState<string | null>(null)
  const [follow, setFollow] = useState(true)
  const [showDebug, setShowDebug] = useState(false)
  const scrollRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    let alive = true
    InstanceService.Logs(instance).then(
      (next) => {
        if (!alive) {
          return
        }
        const list = next ?? []
        setFiles(list)
        // The host agent log is shown by default; the reason of a failed start is almost always there.
        setFile((current) => current || (list.find((item) => item.name === 'ha.stderr.log') ?? list[0])?.name || '')
      },
      (err) => alive && setError(errorMessage(err)),
    )
    return () => {
      alive = false
    }
  }, [instance])

  useEffect(() => {
    if (!file) {
      return
    }
    let alive = true
    let offset = -1
    let nextKey = 0
    // The previous read may have ended in half a line, which is kept and joined with the next one.
    let partial = ''
    let timer: ReturnType<typeof setTimeout> | undefined
    setLines([])
    setError(null)

    const poll = () => {
      InstanceService.ReadLog(instance, file, offset)
        .then(
          (chunk) => {
            if (!alive) {
              return
            }
            setError(null)
            if (chunk.reset) {
              partial = ''
              setLines([])
            }
            offset = chunk.offset
            if (!chunk.data) {
              return
            }
            const parts = (partial + chunk.data).split('\n')
            partial = parts.pop() ?? ''
            const added = parts.map((raw) => parseLine(raw.replace(/\r$/, ''), nextKey++))
            setLines((current) => [...current, ...added].slice(-MAX_LINES))
          },
          (err) => alive && setError(errorMessage(err)),
        )
        .finally(() => {
          if (alive) {
            timer = setTimeout(poll, POLL_MS)
          }
        })
    }
    poll()

    return () => {
      alive = false
      clearTimeout(timer)
    }
  }, [instance, file])

  // In follow mode, scroll to the bottom when new content arrives.
  useEffect(() => {
    if (follow && scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight
    }
  }, [lines, follow, showDebug])

  const visible = showDebug ? lines : lines.filter((line) => line.level !== 'debug')
  const hasLevels = lines.some((line) => line.level !== '')

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      <div className="flex flex-wrap items-center gap-4">
        <Select value={file} onValueChange={setFile}>
          <SelectTrigger className="w-80" aria-label={m.logs.file}>
            <SelectValue placeholder={files === null ? m.logs.reading : m.logs.noFiles} />
          </SelectTrigger>
          <SelectContent>
            {(files ?? []).map((item) => (
              <SelectItem key={item.name} value={item.name}>
                {item.name}
                <span className="text-muted-foreground">
                  {hints[item.name] ? ` · ${hints[item.name]}` : ''} · {formatBytes(item.size)}
                </span>
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Label className="font-normal">
          <Checkbox checked={follow} onCheckedChange={(checked) => setFollow(checked === true)} />
          {m.logs.follow}
        </Label>
        {hasLevels && (
          <Label className="font-normal">
            <Checkbox checked={showDebug} onCheckedChange={(checked) => setShowDebug(checked === true)} />
            {m.logs.showDebug}
          </Label>
        )}
        <span className="ml-auto text-xs text-muted-foreground">{m.logs.lines(visible.length)}</span>
      </div>

      {error && <p className="select-text break-all text-xs text-destructive">{m.logs.readFailed(error)}</p>}

      <div ref={scrollRef} className="min-h-0 flex-1 overflow-auto rounded-lg border bg-muted/40 p-3">
        {files !== null && files.length === 0 && (
          <p className="text-xs text-muted-foreground">{m.logs.empty}</p>
        )}
        <pre className="select-text font-mono text-xs leading-5 whitespace-pre-wrap break-all">
          {visible.map((line) => (
            <div key={line.key}>
              {line.time && <span className="text-muted-foreground">{line.time} </span>}
              {line.level && (
                <span
                  className={cn(
                    'inline-block w-12',
                    line.level === 'error' || line.level === 'fatal' ? 'text-destructive' : 'text-muted-foreground',
                    line.level === 'warning' && 'text-amber-600 dark:text-amber-400',
                  )}
                >
                  {line.level.slice(0, 5)}
                </span>
              )}
              <span className={cn((line.level === 'error' || line.level === 'fatal') && 'text-destructive')}>{line.text}</span>
            </div>
          ))}
        </pre>
      </div>
    </div>
  )
}
