import {
  HardDriveIcon,
  LanguagesIcon,
  NetworkIcon,
  ServerIcon,
  SettingsIcon,
  ShipWheelIcon,
  StethoscopeIcon,
  type LucideIcon,
} from 'lucide-react'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
} from '@/components/ui/sidebar'
import { LANGUAGE_NAMES, setLanguage, useLanguage, useMessages, type Language } from '@/i18n'
import type { Info } from '@/lib/api'
import { cn } from '@/lib/utils'

export type PageId = 'instances' | 'kubernetes' | 'disks' | 'networks' | 'diagnostics' | 'settings'

interface NavItem {
  id: PageId
  icon: LucideIcon
}

// The names are in nav of the message tables, looked up by id.
const WORKSPACE: NavItem[] = [
  { id: 'instances', icon: ServerIcon },
  { id: 'kubernetes', icon: ShipWheelIcon },
  { id: 'disks', icon: HardDriveIcon },
  { id: 'networks', icon: NetworkIcon },
]

const SYSTEM: NavItem[] = [
  { id: 'diagnostics', icon: StethoscopeIcon },
  { id: 'settings', icon: SettingsIcon },
]

// On macOS the title bar is hidden and the traffic-light buttons are drawn over the top-left corner
// of the sidebar; the other systems keep their own title bar.
const IS_MAC = /Macintosh/.test(navigator.userAgent)

interface Props {
  page: PageId
  onNavigate: (page: PageId) => void
  info: Info | null
  // The total numbers of instances and clusters; not shown until they have loaded.
  instanceCount: number | null
  clusterCount: number | null
  // A new version of the app or of Lima is known to exist; marks the settings entry.
  updateAvailable: boolean
}

export function AppSidebar({ page, onNavigate, info, instanceCount, clusterCount, updateAvailable }: Props) {
  const m = useMessages()
  const language = useLanguage()
  const counts: Partial<Record<PageId, number | null>> = { instances: instanceCount, kubernetes: clusterCount }

  const renderItems = (items: NavItem[]) =>
    items.map((item) => (
      <SidebarMenuItem key={item.id}>
        <SidebarMenuButton
          isActive={page === item.id}
          tooltip={m.nav[item.id]}
          onClick={() => onNavigate(item.id)}
        >
          <item.icon />
          <span>{m.nav[item.id]}</span>
        </SidebarMenuButton>
        {typeof counts[item.id] === 'number' && <SidebarMenuBadge>{counts[item.id]}</SidebarMenuBadge>}
        {item.id === 'settings' && updateAvailable && <SidebarMenuBadge className="text-primary">{m.settings.updateBadge}</SidebarMenuBadge>}
      </SidebarMenuItem>
    ))

  return (
    <Sidebar collapsible="icon">
      {/* The header is also where the window is dragged. On macOS the traffic lights take up about
          76px on the left (they are larger and sit lower on recent versions), so the title goes to
          their right on the same row instead of below them, where they would cover it. The offset is
          on the title and not on the header: the title is hidden when the sidebar is collapsed, and a
          header wider than the collapsed sidebar would spill over the page header next to it. */}
      <SidebarHeader className={cn('app-drag h-12', IS_MAC ? 'justify-center' : 'justify-end pb-1')}>
        <span
          className={cn('truncate text-sm font-semibold group-data-[collapsible=icon]:hidden', IS_MAC ? 'pl-20' : 'px-2')}
        >
          Lima Desktop
        </span>
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupLabel>{m.nav.resources}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>{renderItems(WORKSPACE)}</SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        <SidebarGroup>
          <SidebarGroupLabel>{m.nav.system}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>{renderItems(SYSTEM)}</SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <SidebarMenuButton tooltip={m.language.label}>
                  <LanguagesIcon />
                  <span>{m.language.label}</span>
                </SidebarMenuButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent side="top" align="start" className="w-44">
                <DropdownMenuRadioGroup value={language} onValueChange={(value) => setLanguage(value as Language)}>
                  <DropdownMenuRadioItem value="system">{m.language.system}</DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="zh">{LANGUAGE_NAMES.zh}</DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="en">{LANGUAGE_NAMES.en}</DropdownMenuRadioItem>
                </DropdownMenuRadioGroup>
              </DropdownMenuContent>
            </DropdownMenu>
          </SidebarMenuItem>
        </SidebarMenu>
        <p
          className="truncate px-2 text-xs text-muted-foreground group-data-[collapsible=icon]:hidden"
          title={info?.binary || undefined}
        >
          {info === null ? m.nav.detecting : info.available ? `limactl ${info.version}` : m.nav.unavailable}
        </p>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  )
}
