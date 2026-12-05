import type { ReactNode } from 'react'
import { Separator } from '@/components/ui/separator'
import { SidebarTrigger, useSidebar } from '@/components/ui/sidebar'
import { cn } from '@/lib/utils'

interface Props {
  title: string
  description?: string
  // 右侧的操作按钮。
  children?: ReactNode
}

// 每个页面顶部的标题栏；空白处可以拖动窗口。
export function PageHeader({ title, description, children }: Props) {
  const { state } = useSidebar()

  return (
    <header
      className={cn(
        'app-drag flex h-12 shrink-0 items-center gap-2 border-b px-4',
        // 侧边栏折叠后，macOS 的红绿灯按钮会落在标题栏左上角，这里把位置让出来。
        state === 'collapsed' && 'pl-10',
      )}
    >
      <SidebarTrigger className="app-no-drag -ml-1" />
      <Separator orientation="vertical" className="mr-1 data-[orientation=vertical]:h-4" />
      <h1 className="text-sm font-semibold">{title}</h1>
      {description && <span className="truncate text-xs text-muted-foreground">{description}</span>}
      <div className="app-no-drag ml-auto flex items-center gap-2">{children}</div>
    </header>
  )
}
