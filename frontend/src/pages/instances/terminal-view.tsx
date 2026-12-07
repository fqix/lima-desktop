import { useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { Button } from '@/components/ui/button'
import { useMessages } from '@/i18n'
import { InstanceService, TerminalDataEvent, TerminalExitEvent } from '@/lib/api'
import { errorMessage } from '@/lib/format'

function decodeBase64(data: string): Uint8Array {
  const binary = atob(data)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i)
  }
  return bytes
}

// The embedded terminal: the backend runs `limactl shell <instance>` in a pseudo-terminal, and
// this component takes care of display and input.
export function TerminalView({ instance }: { instance: string }) {
  const m = useMessages()
  const containerRef = useRef<HTMLDivElement | null>(null)
  // Changing attempt opens a new session; used by "reconnect".
  const [attempt, setAttempt] = useState(0)
  // Why the session ended: error is the text from the backend (empty for a normal exit),
  // failedToOpen means the session was never established. Only the reason is stored; the message
  // is looked up when rendering, so that it follows a change of language.
  const [ended, setEnded] = useState<{ error: string; failedToOpen: boolean } | null>(null)

  useEffect(() => {
    const container = containerRef.current
    if (!container) {
      return
    }
    setEnded(null)

    const terminal = new Terminal({
      cursorBlink: true,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace',
      fontSize: 13,
      scrollback: 5000,
      theme: { background: '#0b0d10', foreground: '#e6e8ec' },
    })
    const fit = new FitAddon()
    terminal.loadAddon(fit)
    terminal.open(container)
    fit.fit()

    let disposed = false
    let sessionId: string | null = null
    // The session ID is only known when TerminalOpen returns, and output may arrive before that,
    // so it is kept until then.
    const early: { id: string; data: string }[] = []

    const offData = Events.On(TerminalDataEvent, (event) => {
      const { id, data } = event.data
      if (sessionId === null) {
        early.push({ id, data })
      } else if (id === sessionId) {
        terminal.write(decodeBase64(data))
      }
    })
    const offExit = Events.On(TerminalExitEvent, (event) => {
      if (event.data.id === sessionId) {
        setEnded({ error: event.data.error, failedToOpen: false })
      }
    })

    InstanceService.TerminalOpen(instance, terminal.cols, terminal.rows).then(
      (id) => {
        if (disposed) {
          // The component was unmounted before the session was established: close the session that was
          // just opened.
          InstanceService.TerminalClose(id).catch(() => undefined)
          return
        }
        sessionId = id
        for (const chunk of early) {
          if (chunk.id === id) {
            terminal.write(decodeBase64(chunk.data))
          }
        }
        early.length = 0
        terminal.focus()
      },
      (err) => {
        if (!disposed) {
          setEnded({ error: errorMessage(err), failedToOpen: true })
        }
      },
    )

    const input = terminal.onData((data) => {
      if (sessionId !== null) {
        InstanceService.TerminalWrite(sessionId, data).catch(() => undefined)
      }
    })

    const resize = new ResizeObserver(() => {
      // The size is 0 while the tab it is in is hidden; do not resize then.
      if (container.clientWidth === 0 || container.clientHeight === 0) {
        return
      }
      fit.fit()
      if (sessionId !== null) {
        InstanceService.TerminalResize(sessionId, terminal.cols, terminal.rows).catch(() => undefined)
      }
    })
    resize.observe(container)

    return () => {
      disposed = true
      resize.disconnect()
      input.dispose()
      offData()
      offExit()
      if (sessionId !== null) {
        InstanceService.TerminalClose(sessionId).catch(() => undefined)
      }
      terminal.dispose()
    }
  }, [instance, attempt])

  return (
    <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg bg-[#0b0d10] p-2">
      <div ref={containerRef} className="min-h-0 flex-1 select-text" />
      {ended && (
        <div className="absolute inset-x-0 bottom-0 flex items-center gap-3 bg-black/70 px-3 py-2 text-xs text-white">
          <span className="flex-1 truncate">
            {ended.failedToOpen ? m.terminal.openFailed(ended.error) : ended.error || m.terminal.ended}
          </span>
          <Button size="sm" variant="secondary" onClick={() => setAttempt((current) => current + 1)}>
            {m.terminal.reconnect}
          </Button>
        </div>
      )}
    </div>
  )
}
