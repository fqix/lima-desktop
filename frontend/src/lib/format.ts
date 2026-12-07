const GIB = 1024 ** 3
const MIB = 1024 ** 2

// Formats a number of bytes as GiB / MiB with at most one decimal (4294967296 -> "4 GiB").
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return '—'
  }
  if (bytes >= GIB) {
    return `${trimDecimal(bytes / GIB)} GiB`
  }
  return `${trimDecimal(bytes / MIB)} MiB`
}

function trimDecimal(value: number): string {
  return value.toFixed(1).replace(/\.0$/, '')
}

// Formats milliseconds as minutes:seconds, or hours:minutes:seconds from one hour on (252000
// -> "4:12").
export function formatDuration(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000))
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  const seconds = String(total % 60).padStart(2, '0')
  return hours > 0 ? `${hours}:${String(minutes).padStart(2, '0')}:${seconds}` : `${minutes}:${seconds}`
}

// Quotes an argument for a POSIX shell; one made of safe characters only is returned as it is,
// which is easier to read.
export function shellQuote(arg: string): string {
  if (/^[A-Za-z0-9_@%+=:,./-]+$/.test(arg)) {
    return arg
  }
  return `'${arg.replace(/'/g, `'\\''`)}'`
}

// Takes a readable error message out of the value a Wails call throws.
export function errorMessage(err: unknown): string {
  if (err instanceof Error) {
    return err.message
  }
  if (typeof err === 'string') {
    return err
  }
  try {
    return JSON.stringify(err)
  } catch {
    return String(err)
  }
}
