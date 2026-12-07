import { PlusIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { useMessages, type Messages } from '@/i18n'
import type { Mount } from '@/lib/api'

// Corresponds to lima.MountDefault / MountNone / MountCustom in the backend.
export type MountMode = '' | 'none' | 'custom'

interface Props {
  // Tells apart the same group of controls when it appears more than once on a page.
  idPrefix: string
  // The text of the "leave as is" option: as the template says when creating, unchanged when
  // editing.
  defaultLabel: string
  mode: MountMode
  mounts: Mount[]
  onModeChange: (mode: MountMode) => void
  onMountsChange: (mounts: Mount[]) => void
}

// The mount settings shared by the create wizard and the edit dialog.
export function MountsField({ idPrefix, defaultLabel, mode, mounts, onModeChange, onMountsChange }: Props) {
  const m = useMessages()
  const update = (index: number, patch: Partial<Mount>) =>
    onMountsChange(mounts.map((mount, i) => (i === index ? { ...mount, ...patch } : mount)))

  return (
    <div className="grid gap-3">
      <RadioGroup value={mode || 'default'} onValueChange={(value) => onModeChange(value === 'default' ? '' : (value as MountMode))}>
        {[
          { value: 'default', label: defaultLabel },
          { value: 'none', label: m.mounts.none },
          { value: 'custom', label: m.mounts.custom },
        ].map((option) => (
          <div className="flex items-center gap-2" key={option.value}>
            <RadioGroupItem value={option.value} id={`${idPrefix}-mount-${option.value}`} />
            <Label htmlFor={`${idPrefix}-mount-${option.value}`} className="font-normal">{option.label}</Label>
          </div>
        ))}
      </RadioGroup>

      {mode === 'custom' && (
        <div className="grid gap-2 pl-6">
          {mounts.map((mount, index) => (
            <div className="flex items-center gap-2" key={index}>
              <Input
                aria-label={m.mounts.path(index + 1)}
                placeholder={m.mounts.pathPlaceholder}
                autoComplete="off"
                spellCheck={false}
                value={mount.path}
                onChange={(event) => update(index, { path: event.target.value })}
              />
              <Label className="shrink-0 font-normal">
                <Checkbox checked={mount.writable} onCheckedChange={(checked) => update(index, { writable: checked === true })} />
                {m.mounts.writable}
              </Label>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={m.mounts.remove(index + 1)}
                onClick={() => onMountsChange(mounts.filter((_, i) => i !== index))}
              >
                <XIcon />
              </Button>
            </div>
          ))}
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="justify-self-start"
            onClick={() => onMountsChange([...mounts, { path: '', writable: false }])}
          >
            <PlusIcon />
            {m.mounts.add}
          </Button>
        </div>
      )}
    </div>
  )
}

// Checks that the custom mounts are filled in completely and returns a description of the
// problem, or null when there is none.
export function mountsProblem(m: Messages, mode: MountMode, mounts: Mount[]): string | null {
  if (mode !== 'custom') {
    return null
  }
  if (mounts.length === 0) {
    return m.mounts.empty
  }
  for (const mount of mounts) {
    const path = mount.path.trim()
    if (!path.startsWith('/') && path !== '~' && !path.startsWith('~/')) {
      return m.mounts.notAbsolute
    }
    if (/[,:]/.test(path)) {
      return m.mounts.badChars
    }
  }
  return null
}

// Splits multi-line text into a list without empty lines, for "one per line" inputs such as
// port forwards and --set.
export function splitLines(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
}
