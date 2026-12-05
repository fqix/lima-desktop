import { useEffect, useRef, useState } from 'react'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { useMessages } from '@/i18n'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { InstanceService, type LogFile } from '@/lib/api'
import { errorMessage, formatBytes } from '@/lib/format'
import { cn } from '@/lib/utils'

const POLL_MS = 1000
// 界面上最多保留的行数，再多就丢掉最早的。
const MAX_LINES = 5000

interface Line {
  key: number
  time: string
  level: string
  text: string
}

// 宿主代理的日志是一行一个 JSON：{"level":"info","msg":"…","time":"…"}。
// 能解析就拆成时间、级别、内容三段，否则整行原样显示。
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
      // 不是合法的 JSON，按普通文本处理。
    }
  }
  return { key, time: '', level: '', text: raw }
}

// 实例日志查看器：每秒读取新增的内容，相当于 tail -f。
export function LogViewer({ instance }: { instance: string }) {
  const m = useMessages()
  // 各日志文件的用途，显示在下拉框里。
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
        // 默认看宿主代理日志，启动失败的原因基本都在这里。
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
    // 上一次读到的末尾可能是半行，留到下一次拼起来。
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

  // 跟随模式下，新内容到了就滚到底。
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
