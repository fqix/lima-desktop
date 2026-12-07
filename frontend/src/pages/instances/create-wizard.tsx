import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { CheckIcon, CircleAlertIcon, CircleCheckIcon, StarIcon } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { lookup, messages, useMessages, type Messages } from '@/i18n'
import {
  INSTANCE_NAME_PATTERN,
  InstanceService,
  type CreateDefaults,
  type CreateOptions,
  type Mount,
  type Template,
  type ValidateResult,
} from '@/lib/api'
import { notifyError, run } from '@/lib/feedback'
import { errorMessage } from '@/lib/format'
import { cn } from '@/lib/utils'
import { MountsField, mountsProblem, splitLines, type MountMode } from './mounts-field'

// Template categories: the subheadings of the Lima template README, in the order they are
// shown. Their names in the UI are in wizard.categories of the message tables.
const CATEGORY_ORDER = [
  'Default',
  'Linux distributions',
  'Container engines',
  'Container orchestration',
  'Container image builders',
  'Non-Linux',
  'Alternative package managers',
  'Optional feature enablers',
]
const ALL_CATEGORY = '__all__'
const RECOMMENDED_CATEGORY = '__recommended__'
const OTHER_CATEGORY = '__other__'

function categoryLabel(m: Messages, key: string): string {
  if (key === ALL_CATEGORY) {
    return m.wizard.categoryAll
  }
  if (key === RECOMMENDED_CATEGORY) {
    return m.wizard.categoryRecommended
  }
  if (key === OTHER_CATEGORY) {
    return m.wizard.categoryOther
  }
  return lookup(m.wizard.categories, key)
}

// Select does not allow an empty string as an option value; this value stands for "as the
// template says".
const DEFAULT_CHOICE = 'default'

const ARCH_CHOICES = ['aarch64', 'x86_64', 'riscv64', 'armv7l', 's390x', 'ppc64le']
const MOUNT_TYPE_CHOICES = ['virtiofs', '9p', 'reverse-sshfs']
const CONTAINERD_CHOICES = ['user', 'system', 'user+system', 'none'] as const

interface Props {
  existingNames: string[]
  onClose: () => void
}

// The wizard for a new instance, for `limactl create` (optionally followed by `limactl start`).
export function CreateWizard({ existingNames, onClose }: Props) {
  const m = useMessages()
  const steps = m.wizard.steps
  const [step, setStep] = useState(0)
  const [defaults, setDefaults] = useState<CreateDefaults | null>(null)

  const [name, setName] = useState('')
  const [source, setSource] = useState<'template' | 'yaml'>('template')
  const [template, setTemplate] = useState('default')
  const [filter, setFilter] = useState('')
  const [category, setCategory] = useState(ALL_CATEGORY)
  const [yaml, setYaml] = useState('')

  const [cpus, setCpus] = useState('')
  const [memory, setMemory] = useState('')
  const [disk, setDisk] = useState('')
  const [vmType, setVmType] = useState('')
  const [arch, setArch] = useState('')
  const [containerd, setContainerd] = useState('')
  const [rosetta, setRosetta] = useState(false)
  const [plain, setPlain] = useState(false)

  const [mountMode, setMountMode] = useState<MountMode>('')
  const [mounts, setMounts] = useState<Mount[]>([])
  const [mountType, setMountType] = useState('')
  const [portForwards, setPortForwards] = useState('')
  const [networks, setNetworks] = useState('')
  const [params, setParams] = useState('')
  const [setExprs, setSetExprs] = useState('')

  const [start, setStart] = useState(true)
  const [validation, setValidation] = useState<ValidateResult | null>(null)
  const [validating, setValidating] = useState(false)

  useEffect(() => {
    let alive = true
    InstanceService.CreateDefaults().then(
      (next) => alive && setDefaults(next),
      (err) => alive && notifyError(messages().wizard.loadTemplates, err),
    )
    return () => {
      alive = false
    }
  }, [])

  // Category buttons: recommended, the categories that occur in the README, and last "other" for
  // templates without a description.
  const categories = useMemo(() => {
    const all = defaults?.templates ?? []
    const seen: string[] = []
    for (const item of all) {
      const key = item.category || OTHER_CATEGORY
      if (!seen.includes(key)) {
        seen.push(key)
      }
    }
    const order = (key: string) => (CATEGORY_ORDER.includes(key) ? CATEGORY_ORDER.indexOf(key) : 99)
    seen.sort((a, b) => order(a) - order(b))
    return [ALL_CATEGORY, ...(all.some((item) => item.recommended) ? [RECOMMENDED_CATEGORY] : []), ...seen]
  }, [defaults])

  const templates = useMemo(() => {
    const keyword = filter.trim().toLowerCase()
    // default comes first, recommended ones next, experimental templates last; the rest is sorted
    // by name.
    const rank = (item: Template) =>
      item.name === 'default' ? 0 : item.recommended ? 1 : item.name.startsWith('experimental/') ? 3 : 2
    return (defaults?.templates ?? [])
      .filter((item) => {
        if (keyword) {
          // A search is not limited to the category, and matches on both name and description.
          return item.name.toLowerCase().includes(keyword) || item.description.toLowerCase().includes(keyword)
        }
        if (category === ALL_CATEGORY) {
          return true
        }
        if (category === RECOMMENDED_CATEGORY) {
          return item.recommended
        }
        return (item.category || OTHER_CATEGORY) === category
      })
      .sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name))
  }, [defaults, filter, category])

  const selectedTemplate = (defaults?.templates ?? []).find((item) => item.name === template)

  const parsedParams = useMemo(() => parseParams(m, params), [m, params])

  const options: CreateOptions = {
    name,
    template: source === 'template' ? template : '',
    yaml: source === 'yaml' ? yaml : '',
    cpus: Number(cpus) || 0,
    memoryGiB: Number(memory) || 0,
    diskGiB: Number(disk) || 0,
    mountMode,
    mounts: mountMode === 'custom' ? mounts.map((mount) => ({ ...mount, path: mount.path.trim() })) : [],
    mountType,
    networks: splitLines(networks),
    set: splitLines(setExprs),
    vmType,
    arch,
    containerd,
    rosetta,
    plain,
    portForwards: splitLines(portForwards),
    params: parsedParams.values,
  }

  // The problem of each step, if any; a step with a problem cannot be left for the next one.
  const problems: (string | null)[] = [
    !name
      ? m.wizard.nameRequired
      : !INSTANCE_NAME_PATTERN.test(name)
        ? m.wizard.nameInvalid
        : existingNames.includes(name)
          ? m.wizard.nameDuplicate
          : source === 'template' && !template
            ? m.wizard.templateRequired
            : source === 'yaml' && !yaml.trim()
              ? m.wizard.yamlRequired
              : null,
    numberProblem(cpus, m.wizard.cpusInvalid, true) ??
      numberProblem(memory, m.wizard.memoryInvalid, false) ??
      numberProblem(disk, m.wizard.diskInvalid, false),
    mountsProblem(m, mountMode, mounts) ?? parsedParams.problem,
    null,
  ]
  const problem = problems[step]

  const validate = () => {
    setValidating(true)
    InstanceService.ValidateTemplate(options)
      .then(setValidation, (err) => setValidation({ ok: false, output: errorMessage(err) }))
      .finally(() => setValidating(false))
  }

  const create = () => {
    run(
      m.instances.actions.create(name),
      () => InstanceService.Create(options, start),
      start ? m.instances.done.createdAndStarted(name) : m.instances.done.created(name),
    )
    onClose()
  }

  const loadTemplateIntoYaml = () => {
    InstanceService.TemplateYAML(template).then(setYaml, (err) => notifyError(m.wizard.readTemplate(template), err))
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      {/* The content may be taller than the window: header and footer stay put, the middle scrolls. */}
      <DialogContent className="max-h-[calc(100vh-2rem)] grid-rows-[auto_auto_minmax(0,1fr)_auto] sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{m.wizard.title}</DialogTitle>
          <DialogDescription>{m.wizard.description}</DialogDescription>
        </DialogHeader>

        <ol className="flex items-center gap-2 text-xs">
          {steps.map((label, index) => (
            <li
              key={label}
              aria-current={index === step ? 'step' : undefined}
              className={cn('flex items-center gap-1.5', index > step && 'text-muted-foreground')}
            >
              <span
                className={cn(
                  'flex size-5 items-center justify-center rounded-full border text-[11px]',
                  index === step && 'border-primary bg-primary text-primary-foreground',
                  index < step && 'border-primary text-primary',
                )}
              >
                {index < step ? <CheckIcon className="size-3" /> : index + 1}
              </span>
              <span className={cn(index === step && 'font-medium')}>{label}</span>
              {index < steps.length - 1 && <span className="mx-1 h-px w-6 bg-border" />}
            </li>
          ))}
        </ol>

        {/* Here too the outer element scrolls, and the grid inside takes the height of its content. */}
        <div className="-mr-2 min-h-80 overflow-y-auto pr-2">
          <div className="grid content-start gap-4">
          {step === 0 && (
            <>
              <Field id="create-name" label={m.wizard.nameLabel}>
                <Input
                  id="create-name"
                  autoFocus
                  placeholder={m.wizard.namePlaceholder}
                  autoComplete="off"
                  autoCapitalize="off"
                  spellCheck={false}
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                />
              </Field>

              <Tabs value={source} onValueChange={(value) => setSource(value as 'template' | 'yaml')}>
                <TabsList>
                  <TabsTrigger value="template">{m.wizard.builtin}</TabsTrigger>
                  <TabsTrigger value="yaml">{m.wizard.customYaml}</TabsTrigger>
                </TabsList>

                <TabsContent value="template" className="grid gap-2">
                  <Input
                    aria-label={m.wizard.filterLabel}
                    placeholder={defaults ? m.wizard.filterPlaceholder(defaults.templates?.length ?? 0) : m.wizard.loadingTemplates}
                    autoComplete="off"
                    spellCheck={false}
                    value={filter}
                    onChange={(event) => setFilter(event.target.value)}
                  />
                  <div className="flex flex-wrap gap-1" role="tablist" aria-label={m.wizard.categoriesLabel}>
                    {categories.map((key) => (
                      <button
                        type="button"
                        role="tab"
                        aria-selected={key === category && !filter.trim()}
                        key={key}
                        className={cn(
                          'rounded-full border px-2.5 py-0.5 text-xs hover:bg-muted',
                          key === category && !filter.trim() && 'border-primary bg-primary text-primary-foreground hover:bg-primary',
                        )}
                        onClick={() => {
                          setCategory(key)
                          setFilter('')
                        }}
                      >
                        {categoryLabel(m, key)}
                      </button>
                    ))}
                  </div>
                  {/* The outer element scrolls: with a height limit on the list itself, many templates would
                      squash every row until it cannot be read. */}
                  <div className="h-48 overflow-y-auto rounded-md border p-1">
                    <div role="listbox" aria-label={m.wizard.templatesLabel} className="grid gap-0.5">
                      {templates.map((item) => (
                        <button
                          type="button"
                          role="option"
                          aria-selected={item.name === template}
                          key={item.name}
                          className={cn(
                            'flex h-8 shrink-0 items-center gap-3 rounded px-2 text-left text-xs hover:bg-muted',
                            item.name === template && 'bg-primary text-primary-foreground hover:bg-primary',
                          )}
                          onClick={() => setTemplate(item.name)}
                        >
                          <span className="w-56 shrink-0 truncate font-mono" title={item.name}>{item.name}</span>
                          <span className={cn('flex-1 truncate', item.name !== template && 'text-muted-foreground')} title={item.description}>
                            {item.description}
                          </span>
                          {item.recommended && <StarIcon className="size-3 shrink-0" aria-label={m.wizard.recommended} />}
                        </button>
                      ))}
                      {defaults && templates.length === 0 && (
                        <p className="p-2 text-xs text-muted-foreground">{m.wizard.noMatch}</p>
                      )}
                    </div>
                  </div>
                  <p className="truncate text-xs text-muted-foreground">
                    {m.wizard.selected}<span className="font-mono">{template}</span>
                    {selectedTemplate?.description ? ` · ${selectedTemplate.description}` : ''}
                  </p>
                </TabsContent>

                <TabsContent value="yaml" className="grid gap-2">
                  <Textarea
                    aria-label={m.wizard.yamlLabel}
                    className="h-44 resize-none font-mono text-xs"
                    spellCheck={false}
                    placeholder={'images:\n- location: "https://…"\n  arch: "aarch64"'}
                    value={yaml}
                    onChange={(event) => setYaml(event.target.value)}
                  />
                  <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={loadTemplateIntoYaml}>
                    {m.wizard.useTemplate(template)}
                  </Button>
                </TabsContent>
              </Tabs>
            </>
          )}

          {step === 1 && (
            <>
              <div className="grid grid-cols-3 gap-3">
                <Field id="create-cpus" label={m.common.cpuCount}>
                  <Input id="create-cpus" type="number" min={1} step={1} placeholder={placeholder(m, defaults?.cpus)} value={cpus} onChange={(event) => setCpus(event.target.value)} />
                </Field>
                <Field id="create-memory" label={m.common.memoryGiB}>
                  <Input id="create-memory" type="number" min={0.5} step={0.5} placeholder={placeholder(m, defaults?.memoryGiB)} value={memory} onChange={(event) => setMemory(event.target.value)} />
                </Field>
                <Field id="create-disk" label={m.common.diskGiB}>
                  <Input id="create-disk" type="number" min={1} step={1} placeholder={placeholder(m, defaults?.diskGiB)} value={disk} onChange={(event) => setDisk(event.target.value)} />
                </Field>
              </div>

              <div className="grid grid-cols-3 gap-3">
                <Field id="create-vmtype" label={m.wizard.vmType}>
                  <Choice id="create-vmtype" value={vmType} onChange={setVmType} choices={(defaults?.vmTypes ?? []).map((value) => ({ value, label: value }))} />
                </Field>
                <Field id="create-arch" label={m.wizard.arch}>
                  <Choice
                    id="create-arch"
                    value={arch}
                    onChange={setArch}
                    choices={ARCH_CHOICES.map((value) => ({ value, label: value === defaults?.hostArch ? m.wizard.hostArch(value) : value }))}
                  />
                </Field>
                <Field id="create-containerd" label="containerd">
                  <Choice id="create-containerd" value={containerd} onChange={setContainerd} choices={CONTAINERD_CHOICES.map((value) => ({ value, label: m.wizard.containerd[value] }))} />
                </Field>
              </div>

              <Toggle
                id="create-rosetta"
                label={m.wizard.rosetta}
                hint={m.wizard.rosettaHint}
                checked={rosetta}
                onChange={setRosetta}
              />
              <Toggle
                id="create-plain"
                label={m.wizard.plain}
                hint={m.wizard.plainHint}
                checked={plain}
                onChange={setPlain}
              />
            </>
          )}

          {step === 2 && (
            <>
              <div className="grid gap-2">
                <Label>{m.mounts.title}</Label>
                <MountsField
                  idPrefix="create"
                  defaultLabel={m.wizard.defaultMounts}
                  mode={mountMode}
                  mounts={mounts}
                  onModeChange={setMountMode}
                  onMountsChange={setMounts}
                />
              </div>

              <div className="grid grid-cols-2 gap-3">
                <Field id="create-mounttype" label={m.wizard.mountType}>
                  <Choice id="create-mounttype" value={mountType} onChange={setMountType} choices={MOUNT_TYPE_CHOICES.map((value) => ({ value, label: value }))} />
                </Field>
                <Field id="create-networks" label={m.wizard.networks}>
                  <Textarea id="create-networks" className="font-mono text-xs" rows={2} spellCheck={false} placeholder={'vzNAT\nlima:shared'} value={networks} onChange={(event) => setNetworks(event.target.value)} />
                </Field>
              </div>

              <div className="grid grid-cols-2 gap-3">
                <Field id="create-ports" label={m.wizard.portForwards}>
                  <Textarea id="create-ports" className="font-mono text-xs" rows={2} spellCheck={false} placeholder={'8080:80'} value={portForwards} onChange={(event) => setPortForwards(event.target.value)} />
                </Field>
                <Field id="create-params" label={m.wizard.params}>
                  <Textarea id="create-params" className="font-mono text-xs" rows={2} spellCheck={false} placeholder={'release=v1.35'} value={params} onChange={(event) => setParams(event.target.value)} />
                </Field>
              </div>

              <Field id="create-set" label={m.mounts.setExpressions}>
                <Textarea id="create-set" className="font-mono text-xs" rows={2} spellCheck={false} placeholder={'.ssh.forwardAgent = true'} value={setExprs} onChange={(event) => setSetExprs(event.target.value)} />
              </Field>
            </>
          )}

          {step === 3 && (
            <>
              <dl className="grid grid-cols-[6rem_1fr_6rem_1fr] gap-x-3 gap-y-1.5 text-sm">
                {summary(m, options, defaults).map(([label, value]) => (
                  <div className="contents" key={label}>
                    <dt className="text-muted-foreground">{label}</dt>
                    <dd className="select-text break-all">{value}</dd>
                  </div>
                ))}
              </dl>

              <Label className="font-normal">
                <Checkbox checked={start} onCheckedChange={(checked) => setStart(checked === true)} />
                {m.wizard.startAfter}
              </Label>

              <div className="grid gap-2">
                <Button type="button" variant="outline" size="sm" className="justify-self-start" disabled={validating} onClick={validate}>
                  {validating ? m.wizard.validating : m.wizard.validate}
                </Button>
                {validation && (
                  <Alert variant={validation.ok ? 'default' : 'destructive'}>
                    {validation.ok ? <CircleCheckIcon /> : <CircleAlertIcon />}
                    <AlertTitle>{validation.ok ? m.common.validated : m.common.validationFailed}</AlertTitle>
                    {validation.output.trim() && (
                      <AlertDescription className="max-h-32 select-text overflow-auto break-all whitespace-pre-wrap font-mono text-xs">
                        {validation.output.trim()}
                      </AlertDescription>
                    )}
                  </Alert>
                )}
              </div>
            </>
          )}
          </div>
        </div>

        <DialogFooter className="items-center">
          {problem && <p className="mr-auto text-xs text-destructive">{problem}</p>}
          <Button type="button" variant="outline" onClick={step === 0 ? onClose : () => setStep(step - 1)}>
            {step === 0 ? m.common.cancel : m.common.back}
          </Button>
          {step < steps.length - 1 ? (
            <Button type="button" disabled={Boolean(problem)} onClick={() => setStep(step + 1)}>{m.common.next}</Button>
          ) : (
            <Button type="button" onClick={create}>{start ? m.wizard.createAndStart : m.common.create}</Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function Field({ id, label, children }: { id: string; label: string; children: ReactNode }) {
  return (
    <div className="grid content-start gap-2">
      <Label htmlFor={id}>{label}</Label>
      {children}
    </div>
  )
}

interface ChoiceProps {
  id: string
  value: string
  onChange: (value: string) => void
  choices: { value: string; label: string }[]
}

// A select with a "template default" option; an empty string means as the template says.
function Choice({ id, value, onChange, choices }: ChoiceProps) {
  const m = useMessages()
  return (
    <Select value={value || DEFAULT_CHOICE} onValueChange={(next) => onChange(next === DEFAULT_CHOICE ? '' : next)}>
      <SelectTrigger id={id} className="w-full">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={DEFAULT_CHOICE}>{m.common.templateDefault}</SelectItem>
        {choices.map((choice) => (
          <SelectItem key={choice.value} value={choice.value}>{choice.label}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

interface ToggleProps {
  id: string
  label: string
  hint: string
  checked: boolean
  onChange: (checked: boolean) => void
}

function Toggle({ id, label, hint, checked, onChange }: ToggleProps) {
  return (
    <div className="flex items-center justify-between gap-4 rounded-md border px-3 py-2">
      <div>
        <Label htmlFor={id}>{label}</Label>
        <p className="text-xs text-muted-foreground">{hint}</p>
      </div>
      <Switch id={id} checked={checked} onCheckedChange={onChange} />
    </div>
  )
}

function placeholder(m: Messages, value: number | undefined): string {
  return value ? m.wizard.defaultWithValue(value) : m.common.templateDefault
}

// Empty means as the template says; anything else has to be a valid positive number, or
// problem is returned.
function numberProblem(text: string, problem: string, integer: boolean): string | null {
  if (text.trim() === '') {
    return null
  }
  const value = Number(text)
  if (!(value > 0) || (integer && !Number.isInteger(value))) {
    return problem
  }
  return null
}

// Parses template params written as "name=value".
function parseParams(m: Messages, text: string): { values: Record<string, string>; problem: string | null } {
  const values: Record<string, string> = {}
  for (const line of splitLines(text)) {
    const index = line.indexOf('=')
    const key = index > 0 ? line.slice(0, index).trim() : ''
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) {
      return { values, problem: m.wizard.paramInvalid(line) }
    }
    values[key] = line.slice(index + 1).trim()
  }
  return { values, problem: null }
}

function summary(m: Messages, options: CreateOptions, defaults: CreateDefaults | null): [string, string][] {
  const s = m.wizard.summary
  const templateDefault = m.common.templateDefault
  const fallback = (value: number | undefined) => placeholder(m, value)
  const list = (values: string[] | null) => (values && values.length > 0 ? values.join(m.common.listSeparator) : m.common.none)
  const mounts =
    options.mountMode === 'none'
      ? s.noMounts
      : options.mountMode === 'custom'
        ? (options.mounts ?? [])
            .map((mount) => (mount.writable ? s.mountWritable(mount.path) : s.mountReadOnly(mount.path)))
            .join(m.common.listSeparator)
        : templateDefault
  const params = Object.entries(options.params ?? {}).map(([key, value]) => `${key}=${value}`)

  return [
    [s.name, options.name],
    [s.source, options.template ? s.sourceTemplate(options.template) : m.wizard.customYaml],
    [s.cpu, options.cpus ? s.cores(options.cpus) : fallback(defaults?.cpus)],
    [s.memory, options.memoryGiB ? `${options.memoryGiB} GiB` : fallback(defaults?.memoryGiB)],
    [s.disk, options.diskGiB ? `${options.diskGiB} GiB` : fallback(defaults?.diskGiB)],
    [m.wizard.vmType, options.vmType || templateDefault],
    [m.wizard.arch, options.arch || templateDefault],
    ['containerd', options.containerd || templateDefault],
    [s.rosetta, options.rosetta ? s.rosettaOn : s.rosettaOff],
    [m.wizard.plain, options.plain ? s.yes : s.no],
    [m.mounts.title, mounts],
    [m.wizard.mountType, options.mountType || templateDefault],
    [s.networks, list(options.networks)],
    [s.portForwards, list(options.portForwards)],
    [s.params, list(params)],
    [s.set, list(options.set)],
  ]
}
