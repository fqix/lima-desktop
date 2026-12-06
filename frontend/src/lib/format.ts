const GIB = 1024 ** 3
const MIB = 1024 ** 2

// 把字节数格式化成 GiB / MiB，最多保留一位小数（4294967296 -> "4 GiB"）。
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

// 把毫秒数格式化成 分:秒，满一小时后是 时:分:秒（252000 -> "4:12"）。
export function formatDuration(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000))
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  const seconds = String(total % 60).padStart(2, '0')
  return hours > 0 ? `${hours}:${String(minutes).padStart(2, '0')}:${seconds}` : `${minutes}:${seconds}`
}

// 给 POSIX shell 的参数加引号；只含安全字符时原样返回，方便阅读。
export function shellQuote(arg: string): string {
  if (/^[A-Za-z0-9_@%+=:,./-]+$/.test(arg)) {
    return arg
  }
  return `'${arg.replace(/'/g, `'\\''`)}'`
}

// 从 Wails 调用抛出的值里取出可读的错误信息。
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
