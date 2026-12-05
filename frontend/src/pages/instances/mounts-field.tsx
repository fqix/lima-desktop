import { PlusIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { useMessages, type Messages } from '@/i18n'
import type { Mount } from '@/lib/api'

// 与后端 lima.MountDefault / MountNone / MountCustom 对应。
export type MountMode = '' | 'none' | 'custom'

interface Props {
  // 用来区分页面上多处出现的同一组控件。
  idPrefix: string
  // "保持不变"这一项的文案：新建时是沿用模板，编辑时是不修改。
  defaultLabel: string
  mode: MountMode
  mounts: Mount[]
  onModeChange: (mode: MountMode) => void
  onMountsChange: (mounts: Mount[]) => void
}

// 新建向导和编辑配置共用的挂载设置。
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

// 检查自定义挂载是否填写完整，返回问题描述；没有问题返回 null。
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

// 把多行文本拆成去掉空行的列表，用于端口转发、--set 这类"一行一个"的输入。
export function splitLines(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
}
