import type { ReactNode } from 'react'
import { Separator } from '@/components/ui/separator'
import { SidebarTrigger, useSidebar } from '@/components/ui/sidebar'
import { cn } from '@/lib/utils'

interface Props {
  title: string
  description?: string
  // The action buttons on the right.
  children?: ReactNode
}

// The title bar at the top of every page; the window can be dragged by its empty areas.
export function PageHeader({ title, description, children }: Props) {
  const { state } = useSidebar()

  return (
    <header
      className={cn(
        'app-drag flex h-12 shrink-0 items-center gap-2 border-b px-4',
        // With the sidebar collapsed, the macOS traffic lights end up over the top-left corner of the
        // title bar; this leaves room for them.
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
