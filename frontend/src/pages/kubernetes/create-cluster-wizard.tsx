import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { CheckIcon, CircleAlertIcon, CircleCheckIcon } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { messages, useMessages, type Messages } from '@/i18n'
import {
  ClusterService,
  INSTANCE_NAME_PATTERN,
  InstanceService,
  type ClusterComponents,
  type ClusterOptions,
  type ClusterTemplates,
  type Component,
  type ComponentCatalog,
  type ComponentChoice,
  type ImageMirrors,
  type NodeSize,
  type RegistryMirror,
  type ValidateResult,
} from '@/lib/api'
import { PathInput } from '@/components/path-input'
import { notifyError, run } from '@/lib/feedback'
import { errorMessage } from '@/lib/format'
import { cn } from '@/lib/utils'
import { splitLines } from '@/pages/instances/mounts-field'

// The names of the steps are in clusterWizard.steps of the message tables; this is the index
// of the "templates" step among them.
const TEMPLATE_STEP = 3

// Same as maxClusterNameLength / maxWorkers in the backend.
const MAX_NAME_LENGTH = 40
const MAX_WORKERS = 20
// Select does not allow an empty string as an option value; this value stands for "the default
// version of the template".
const DEFAULT_RELEASE = 'default'
// The minimum kubeadm requires for a control plane: 2 CPUs and about 2 GiB of memory.
const MIN_CONTROL_PLANE_CPUS = 2
const MIN_CONTROL_PLANE_MEMORY = 2
// Same as the validation in the backend: component versions, and https manifest URLs made of
// safe characters only.
const VERSION_PATTERN = /^v?[0-9]+(?:\.[0-9]+){1,2}(?:[-.][0-9A-Za-z.]+)?$/
const MANIFEST_URL_PATTERN = /^https:\/\/[A-Za-z0-9._~:/?#@!&=+,;%-]+$/
const CUSTOM = 'custom'

// Presets for the core image repository. The Aliyun address is the repository that
// --image-mirror-country=cn of minikube uses.
const OFFICIAL_REPOSITORY = 'official'
const REPOSITORY_PRESETS = [
  { id: 'aliyun', name: (m: Messages) => m.clusterWizard.presetAliyun, repository: 'registry.cn-hangzhou.aliyuncs.com/google_containers' },
]
// Same as the validation of lima.ImageMirrors in the backend.
const REPOSITORY_PATTERN = /^[A-Za-z0-9][A-Za-z0-9.-]*(?::[0-9]+)?(?:\/[A-Za-z0-9][A-Za-z0-9._-]*)*$/
const REGISTRY_PATTERN = /^(?:_default|[A-Za-z0-9][A-Za-z0-9.-]*(?::[0-9]+)?)$/
const MIRROR_URL_PATTERN = /^https?:\/\/[A-Za-z0-9._~:/?#@!&=+,;%-]+$/

type Kind = 'cni' | 'csi' | 'ingress'

// The title and hint of each kind of component are in clusterWizard.kinds of the message
// tables.
const KINDS: Kind[] = ['cni', 'csi', 'ingress']

const LOCAL_PATH = 'local-path'

// Same as the validation of the storage directories in the backend (internal/lima/k8s_storage.go):
// a data directory is an absolute path of plain segments, outside the system directories and not
// one of the directories that hold other things as well; a host directory is an absolute path.
const DATA_DIR_PATTERN = /^(?:\/[A-Za-z0-9._-]+)+$/
const SYSTEM_DIRS = [
  ...['/bin', '/boot', '/dev', '/etc', '/lib', '/lib32', '/lib64', '/proc', '/root', '/run', '/sbin', '/sys', '/usr'],
  ...['/opt/cni', '/opt/containerd'],
  ...['/var/lib/cni', '/var/lib/containerd', '/var/lib/docker', '/var/lib/etcd', '/var/lib/kubelet'],
  ...['/var/log', '/var/run'],
]
const SHARED_DIRS = ['/home', '/media', '/mnt', '/opt', '/srv', '/tmp', '/var', '/var/lib']
const HOST_DIR_PATTERN = /^(?:\/|[A-Za-z]:[\\/])./

interface SizeText {
  cpus: string
  memory: string
  disk: string
}

// What the wizard holds for one kind of component; the version and the manifest URLs stay as
// the text of their input fields.
interface ChoiceText {
  id: string
  version: string
  manifests: string
  // Only used by components that keep volumes in a directory (the option has a defaultDataDir).
  dataDir: string
  hostDir: string
}

const NO_CHOICE_TEXT = { version: '', manifests: '', dataDir: '', hostDir: '' }

interface Props {
  existingClusters: string[]
  existingInstances: string[]
  onClose: () => void
}

// The wizard for a new Kubernetes cluster: one control plane and any number of workers,
// created from the k8s template of Lima (kubeadm).
export function CreateClusterWizard({ existingClusters, existingInstances, onClose }: Props) {
  const m = useMessages()
  const w = m.clusterWizard
  const steps = w.steps
  const [step, setStep] = useState(0)
  const [suggestedName] = useState(() => defaultClusterName(existingClusters, existingInstances))
  const [name, setName] = useState(suggestedName)
  const [release, setRelease] = useState('')
  // The release branches that can be chosen, newest first; when they cannot be read, only "the
  // default of the template" is offered.
  const [releases, setReleases] = useState<string[]>([])
  const [apiPort, setApiPort] = useState('')
  // A single node by default: Lima's k8s template removes the control-plane taint, so the control
  // plane alone can run workloads.
  const [workers, setWorkers] = useState('0')
  const [controlPlane, setControlPlane] = useState<SizeText>({ cpus: '2', memory: '4', disk: '40' })
  const [worker, setWorker] = useState<SizeText>({ cpus: '2', memory: '4', disk: '40' })

  const [catalog, setCatalog] = useState<ComponentCatalog | null>(null)
  const [choices, setChoices] = useState<Record<Kind, ChoiceText>>({
    cni: { id: 'flannel', ...NO_CHOICE_TEXT },
    // local-path by default: it needs no mount and gives the cluster a default StorageClass, so PVCs
    // work out of the box.
    csi: { id: LOCAL_PATH, ...NO_CHOICE_TEXT },
    ingress: { id: 'none', ...NO_CHOICE_TEXT },
  })

  // Image mirrors: the core image repository (official / a preset / custom), and per-registry
  // mirrors written as "registry=mirror address".
  const [repositoryChoice, setRepositoryChoice] = useState(OFFICIAL_REPOSITORY)
  const [customRepository, setCustomRepository] = useState('')
  const [registryMirrors, setRegistryMirrors] = useState('')

  // generated holds the templates generated for the current components; text is what the editors
  // contain. When the two differ, the user has edited them.
  const [generated, setGenerated] = useState<ClusterTemplates | null>(null)
  const [generatedFor, setGeneratedFor] = useState('')
  const [text, setText] = useState<ClusterTemplates>({ controlPlane: '', worker: '' })
  const [templateError, setTemplateError] = useState<string | null>(null)
  const [validation, setValidation] = useState<{ target: string; result: ValidateResult } | null>(null)

  useEffect(() => {
    let alive = true
    // Let the backend pick a free port as the default.
    ClusterService.SuggestAPIPort().then(
      (port) => alive && setApiPort((current) => current || String(port)),
      () => undefined,
    )
    ClusterService.Releases().then(
      (next) => alive && setReleases(next.options ?? []),
      () => undefined,
    )
    ClusterService.Components().then(
      (next) => alive && setCatalog(next),
      (err) => alive && notifyError(messages().clusterWizard.loadCatalog, err),
    )
    return () => {
      alive = false
    }
  }, [])

  const components: ClusterComponents = useMemo(
    () => ({
      cni: toChoice(choices.cni, optionsOf(catalog, 'cni')),
      csi: toChoice(choices.csi, optionsOf(catalog, 'csi')),
      ingress: toChoice(choices.ingress, optionsOf(catalog, 'ingress')),
    }),
    [choices, catalog],
  )
  const parsedMirrors = useMemo(
    () => parseMirrors(m, repositoryChoice, customRepository, registryMirrors),
    [m, repositoryChoice, customRepository, registryMirrors],
  )
  const mirrors = parsedMirrors.value
  // The templates depend on both the components and the image mirrors; when either changes they
  // are generated again.
  const componentsKey = JSON.stringify([components, mirrors])
  const componentsProblem = KINDS.map((kind) => choiceProblem(m, w.kinds[kind].short, choices[kind], optionsOf(catalog, kind))).find(Boolean) ?? null

  // On entering the "templates" step, the templates are generated for the components chosen at
  // that point. Unedited templates are simply replaced; edited ones are kept, with a hint that
  // they can be generated again.
  useEffect(() => {
    if (step !== TEMPLATE_STEP || generatedFor === componentsKey) {
      return
    }
    let alive = true
    setTemplateError(null)
    ClusterService.PreviewTemplates(components, mirrors).then(
      (next) => {
        if (!alive) {
          return
        }
        setText((current) => ({
          controlPlane: generated === null || current.controlPlane === generated.controlPlane ? next.controlPlane : current.controlPlane,
          worker: generated === null || current.worker === generated.worker ? next.worker : current.worker,
        }))
        setGenerated(next)
        setGeneratedFor(componentsKey)
        setValidation(null)
      },
      (err) => alive && setTemplateError(errorMessage(err)),
    )
    return () => {
      alive = false
    }
  }, [step, componentsKey, generatedFor, components, mirrors, generated])

  const workerCount = Number(workers)
  const controlPlaneName = `${name}-cp`
  const workerNames = Array.from({ length: Number.isInteger(workerCount) && workerCount > 0 ? workerCount : 0 }, (_, i) => `${name}-worker-${i + 1}`)
  const nodeNames = [controlPlaneName, ...workerNames]
  const clash = nodeNames.find((node) => existingInstances.includes(node))

  const controlPlaneEdited = generated !== null && text.controlPlane !== generated.controlPlane
  const workerEdited = generated !== null && text.worker !== generated.worker

  const problems: (string | null)[] = [
    !name
      ? w.nameRequired
      : !INSTANCE_NAME_PATTERN.test(name)
        ? w.nameInvalid
        : name.length > MAX_NAME_LENGTH
          ? w.nameTooLong(MAX_NAME_LENGTH)
          : existingClusters.includes(name)
            ? w.nameDuplicate
            : !Number.isInteger(Number(apiPort)) || Number(apiPort) < 1024 || Number(apiPort) > 65535
              ? w.portInvalid
              : null,
    !Number.isInteger(workerCount) || workerCount < 0 || workerCount > MAX_WORKERS
      ? w.workersInvalid(MAX_WORKERS)
      : clash
        ? w.instanceClash(clash)
        : (sizeProblem(m, w.controlPlane, controlPlane, MIN_CONTROL_PLANE_CPUS, MIN_CONTROL_PLANE_MEMORY) ??
          (workerCount > 0 ? sizeProblem(m, w.worker, worker, 1, 1) : null)),
    catalog === null ? w.loadingCatalog : (componentsProblem ?? parsedMirrors.problem),
    templateError
      ? w.templateFailed
      : generated === null
        ? w.generating
        : !text.controlPlane.trim()
          ? w.controlPlaneEmpty
          : workerCount > 0 && !text.worker.trim()
            ? w.workerEmpty
            : null,
    null,
  ]
  const problem = problems[step]

  const toSize = (size: SizeText): NodeSize => ({ cpus: Number(size.cpus), memoryGiB: Number(size.memory), diskGiB: Number(size.disk) })
  const options: ClusterOptions = {
    name,
    workers: workerCount,
    release,
    apiPort: Number(apiPort),
    controlPlane: toSize(controlPlane),
    worker: toSize(worker),
    components,
    mirrors,
    // Unedited templates are not sent: the backend generates them from the options itself, which
    // keeps the behaviour in step with the templates.
    controlPlaneYAML: controlPlaneEdited ? text.controlPlane : '',
    workerYAML: workerEdited ? text.worker : '',
  }

  const total = {
    cpus: options.controlPlane.cpus + options.worker.cpus * workerCount,
    memory: options.controlPlane.memoryGiB + options.worker.memoryGiB * workerCount,
    disk: options.controlPlane.diskGiB + options.worker.diskGiB * workerCount,
  }

  const create = () => {
    run(m.k8s.actions.create(name), () => ClusterService.Create(options), m.k8s.done.creating(name))
    onClose()
  }

  const validate = (target: keyof ClusterTemplates) => {
    InstanceService.ValidateTemplate(yamlOnly(text[target])).then(
      (result) => setValidation({ target, result }),
      (err) => setValidation({ target, result: { ok: false, output: errorMessage(err) } }),
    )
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[calc(100vh-2rem)] grid-rows-[auto_auto_minmax(0,1fr)_auto] sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{w.title}</DialogTitle>
          <DialogDescription>{w.description}</DialogDescription>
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
              {index < steps.length - 1 && <span className="mx-1 h-px w-5 bg-border" />}
            </li>
          ))}
        </ol>

        <div className="-mr-2 min-h-80 overflow-y-auto pr-2">
          <div className="grid content-start gap-4">
            {step === 0 && (
              <>
                <Field id="cluster-name" label={w.nameLabel} hint={w.nameHint}>
                  <Input
                    id="cluster-name"
                    autoFocus
                    placeholder={w.namePlaceholder}
                    autoComplete="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    value={name}
                    // While the name is still the prefilled one it is selected on focus, so that typing
                    // replaces it. A name the user typed is left alone.
                    onFocus={(event) => name === suggestedName && event.target.select()}
                    onChange={(event) => setName(event.target.value)}
                  />
                </Field>
                <div className="grid grid-cols-2 gap-3">
                  <Field id="cluster-release" label={w.release} hint={w.releaseHint}>
                    <Select value={release || DEFAULT_RELEASE} onValueChange={(next) => setRelease(next === DEFAULT_RELEASE ? '' : next)}>
                      <SelectTrigger id="cluster-release" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value={DEFAULT_RELEASE}>
                          {releases.length > 0 ? w.releaseDefault(releases[0]) : m.common.templateDefault}
                        </SelectItem>
                        {releases.slice(1).map((item) => (
                          <SelectItem key={item} value={item}>{item}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                  <Field id="cluster-port" label={w.apiPort} hint={w.apiPortHint}>
                    <Input id="cluster-port" type="number" min={1024} max={65535} value={apiPort} onChange={(event) => setApiPort(event.target.value)} />
                  </Field>
                </div>
              </>
            )}

            {step === 1 && (
              <>
                <Field id="cluster-workers" label={w.workers} hint={w.workersHint}>
                  <Input id="cluster-workers" className="w-32" type="number" min={0} max={MAX_WORKERS} value={workers} onChange={(event) => setWorkers(event.target.value)} />
                </Field>
                <SizeFields idPrefix="cp" title={w.controlPlaneSize} value={controlPlane} onChange={setControlPlane} />
                {workerCount > 0 && <SizeFields idPrefix="worker" title={w.workerSize} value={worker} onChange={setWorker} />}
              </>
            )}

            {step === 2 && (
              <>
                {KINDS.map((kind) => (
                  <ComponentField
                    key={kind}
                    kind={kind}
                    title={w.kinds[kind].title}
                    hint={w.kinds[kind].hint}
                    options={optionsOf(catalog, kind)}
                    value={choices[kind]}
                    onChange={(next) => setChoices((current) => ({ ...current, [kind]: next }))}
                  />
                ))}

                <fieldset className="grid gap-3 rounded-md border p-3">
                  <legend className="px-1 text-sm font-medium">{w.mirrors}</legend>
                  <p className="-mt-1 text-xs text-muted-foreground">
                    {w.mirrorsHint}
                  </p>
                  <div className="grid grid-cols-2 gap-3">
                    <Field id="mirror-repository" label={w.repository} hint={w.repositoryHint}>
                      <Select value={repositoryChoice} onValueChange={setRepositoryChoice}>
                        <SelectTrigger id="mirror-repository" className="w-full">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value={OFFICIAL_REPOSITORY}>{w.repositoryOfficial}</SelectItem>
                          {REPOSITORY_PRESETS.map((preset) => (
                            <SelectItem key={preset.id} value={preset.id}>{preset.name(m)}</SelectItem>
                          ))}
                          <SelectItem value={CUSTOM}>{w.repositoryCustom}</SelectItem>
                        </SelectContent>
                      </Select>
                    </Field>
                    {repositoryChoice !== OFFICIAL_REPOSITORY && (
                      <Field id="mirror-repository-value" label={w.repositoryAddress} hint={w.repositoryAddressHint}>
                        <Input
                          id="mirror-repository-value"
                          className="font-mono text-xs"
                          placeholder="registry.example.com/k8s"
                          autoComplete="off"
                          spellCheck={false}
                          readOnly={repositoryChoice !== CUSTOM}
                          value={repositoryChoice === CUSTOM ? customRepository : mirrors.repository}
                          onChange={(event) => setCustomRepository(event.target.value.trim())}
                        />
                      </Field>
                    )}
                  </div>
                  <Field
                    id="mirror-registries"
                    label={w.registries}
                    hint={w.registriesHint}
                  >
                    <Textarea
                      id="mirror-registries"
                      className="font-mono text-xs"
                      rows={2}
                      spellCheck={false}
                      placeholder={'docker.io=https://mirror.example.com\nquay.io=https://quay-mirror.example.com'}
                      value={registryMirrors}
                      onChange={(event) => setRegistryMirrors(event.target.value)}
                    />
                  </Field>
                </fieldset>
              </>
            )}

            {step === TEMPLATE_STEP && (
              <>
                <p className="text-xs text-muted-foreground">
                  {w.templateHint}
                </p>
                {templateError && (
                  <Alert variant="destructive">
                    <CircleAlertIcon />
                    <AlertTitle>{w.templateFailed}</AlertTitle>
                    <AlertDescription className="select-text break-all whitespace-pre-wrap">{templateError}</AlertDescription>
                  </Alert>
                )}
                {generated && (
                  <Tabs defaultValue="controlPlane">
                    <TabsList>
                      <TabsTrigger value="controlPlane">{w.controlPlane}{controlPlaneEdited ? w.edited : ''}</TabsTrigger>
                      <TabsTrigger value="worker" disabled={workerCount === 0}>{w.worker}{workerEdited ? w.edited : ''}</TabsTrigger>
                    </TabsList>
                    {(['controlPlane', 'worker'] as const).map((target) => (
                      <TabsContent key={target} value={target} className="grid gap-2">
                        <Textarea
                          aria-label={target === 'controlPlane' ? w.controlPlaneTemplate : w.workerTemplate}
                          className="h-64 resize-none font-mono text-xs"
                          spellCheck={false}
                          value={text[target]}
                          onChange={(event) => {
                            setText((current) => ({ ...current, [target]: event.target.value }))
                            setValidation(null)
                          }}
                        />
                        <div className="flex items-center gap-2">
                          <Button type="button" variant="outline" size="sm" onClick={() => validate(target)}>
                            {w.validate}
                          </Button>
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={text[target] === generated[target]}
                            onClick={() => {
                              setText((current) => ({ ...current, [target]: generated[target] }))
                              setValidation(null)
                            }}
                          >
                            {w.restore}
                          </Button>
                          {target === 'worker' && (
                            <span className="text-xs text-muted-foreground">{w.workerParamsHint}</span>
                          )}
                        </div>
                        {validation?.target === target && (
                          <Alert variant={validation.result.ok ? 'default' : 'destructive'}>
                            {validation.result.ok ? <CircleCheckIcon /> : <CircleAlertIcon />}
                            <AlertTitle>{validation.result.ok ? m.common.validated : m.common.validationFailed}</AlertTitle>
                            {validation.result.output.trim() && (
                              <AlertDescription className="max-h-24 select-text overflow-auto break-all whitespace-pre-wrap font-mono text-xs">
                                {validation.result.output.trim()}
                              </AlertDescription>
                            )}
                          </Alert>
                        )}
                      </TabsContent>
                    ))}
                  </Tabs>
                )}
              </>
            )}

            {step === 4 && (
              <>
                <dl className="grid grid-cols-[7rem_1fr] gap-x-3 gap-y-1.5 text-sm">
                  <Row label={w.summaryCluster}>{name}</Row>
                  <Row label="Kubernetes">{release || releases[0] || w.summaryDefaultRelease} · kubeadm</Row>
                  {KINDS.map((kind) => (
                    <Row key={kind} label={w.kinds[kind].short}>{describeChoice(m, choices[kind], optionsOf(catalog, kind))}</Row>
                  ))}
                  <Row label={w.mirrors}>{describeMirrors(m, mirrors)}</Row>
                  <Row label={w.summaryApi}>https://127.0.0.1:{apiPort}</Row>
                  <Row label={w.summaryNetwork}>{w.summaryNetworkValue}</Row>
                  <Row label={w.controlPlane}>
                    <span className="font-mono text-xs">{controlPlaneName}</span> · {describeSize(m, controlPlane)}
                    {controlPlaneEdited && w.summaryEditedTemplate}
                  </Row>
                  <Row label={w.worker}>
                    {workerCount === 0 ? (
                      m.common.none
                    ) : (
                      <>
                        <span className="font-mono text-xs">{workerNames.join(m.common.listSeparator)}</span> · {w.summaryEach(describeSize(m, worker))}
                        {workerEdited && w.summaryEditedTemplate}
                      </>
                    )}
                  </Row>
                  <Row label={w.summaryTotal}>{w.summaryTotalValue(total.cpus, total.memory, total.disk)}</Row>
                </dl>
                <p className="text-xs text-muted-foreground">
                  {w.summaryNote}
                </p>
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
            <Button type="button" onClick={create}>{w.create}</Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// Turns the input of the wizard into the image mirror settings the backend takes, and points
// out what is written wrongly.
function parseMirrors(m: Messages, choice: string, custom: string, registriesText: string): { value: ImageMirrors; problem: string | null } {
  const w = m.clusterWizard
  const preset = REPOSITORY_PRESETS.find((item) => item.id === choice)
  const repository = choice === OFFICIAL_REPOSITORY ? '' : (preset?.repository ?? custom.trim())
  const registries: RegistryMirror[] = []
  let problem: string | null = null

  if (choice === CUSTOM && !repository) {
    problem = w.repositoryRequired
  } else if (repository && !REPOSITORY_PATTERN.test(repository)) {
    problem = w.repositoryInvalid
  }

  for (const line of splitLines(registriesText)) {
    const index = line.indexOf('=')
    const registry = index > 0 ? line.slice(0, index).trim() : ''
    const mirror = index > 0 ? line.slice(index + 1).trim() : ''
    if (!REGISTRY_PATTERN.test(registry) || !MIRROR_URL_PATTERN.test(mirror)) {
      problem ??= w.registryInvalid(line)
      continue
    }
    if (registries.some((item) => item.registry === registry)) {
      problem ??= w.registryDuplicate(registry)
      continue
    }
    registries.push({ registry, mirror })
  }
  return { value: { repository, registries }, problem }
}

function describeMirrors(m: Messages, mirrors: ImageMirrors): string {
  const w = m.clusterWizard
  const parts: string[] = []
  if (mirrors.repository) {
    parts.push(w.mirrorRepository(mirrors.repository))
  }
  for (const item of mirrors.registries ?? []) {
    parts.push(`${item.registry} → ${item.mirror}`)
  }
  return parts.length > 0 ? parts.join(w.mirrorsSeparator) : w.mirrorsNone
}

function optionsOf(catalog: ComponentCatalog | null, kind: Kind): Component[] {
  return catalog?.[kind] ?? []
}

function toChoice(choice: ChoiceText, options: Component[]): ComponentChoice {
  // The directories stay in the wizard when the user switches to another component and back, but
  // are only sent for a component that has them.
  const storage = Boolean(options.find((item) => item.id === choice.id)?.defaultDataDir)
  return {
    id: choice.id,
    version: choice.version.trim(),
    manifests: choice.id === CUSTOM ? splitLines(choice.manifests) : [],
    dataDir: storage ? choice.dataDir.trim() : '',
    hostDir: storage ? choice.hostDir.trim() : '',
  }
}

function dataDirValid(dir: string): boolean {
  return (
    DATA_DIR_PATTERN.test(dir) &&
    !dir.split('/').some((segment) => segment === '.' || segment === '..') &&
    !SYSTEM_DIRS.some((system) => dir === system || dir.startsWith(`${system}/`)) &&
    !SHARED_DIRS.includes(dir)
  )
}

function choiceProblem(m: Messages, label: string, choice: ChoiceText, options: Component[]): string | null {
  const w = m.clusterWizard
  if (choice.id === CUSTOM) {
    const urls = splitLines(choice.manifests)
    if (urls.length === 0) {
      return w.manifestsRequired(label)
    }
    const bad = urls.find((url) => !MANIFEST_URL_PATTERN.test(url))
    return bad ? w.manifestInvalid(label, bad) : null
  }
  const option = options.find((item) => item.id === choice.id)
  if (option?.defaultVersion && choice.version.trim() && !VERSION_PATTERN.test(choice.version.trim())) {
    return w.versionInvalid(label, option.defaultVersion)
  }
  if (option?.defaultDataDir) {
    if (choice.dataDir.trim() && !dataDirValid(choice.dataDir.trim())) {
      return w.dataDirInvalid(label)
    }
    if (choice.hostDir.trim() && !HOST_DIR_PATTERN.test(choice.hostDir.trim())) {
      return w.hostDirInvalid(label)
    }
  }
  return null
}

// The prefilled cluster name: the first of k8s, k8s-2, k8s-3 … that is free. A name is taken when a
// cluster already has it, or when an instance is called <name>-cp or <name>-worker-N, which are the
// names the nodes would get.
function defaultClusterName(clusters: string[], instances: string[]): string {
  const taken = (candidate: string) =>
    clusters.includes(candidate) ||
    instances.some((instance) => instance === `${candidate}-cp` || instance.startsWith(`${candidate}-worker-`))
  let candidate = 'k8s'
  for (let n = 2; taken(candidate); n++) {
    candidate = `k8s-${n}`
  }
  return candidate
}

function describeChoice(m: Messages, choice: ChoiceText, options: Component[]): string {
  const option = options.find((item) => item.id === choice.id)
  if (choice.id === CUSTOM) {
    return m.clusterWizard.customManifests(splitLines(choice.manifests).join(m.common.listSeparator))
  }
  const version = choice.version.trim() || option?.defaultVersion
  const name = `${option ? m.common.localized(option.name) : choice.id}${version ? ` ${version}` : ''}`
  if (!option?.defaultDataDir) {
    return name
  }
  return `${name} · ${m.clusterWizard.storageDirs(choice.dataDir.trim() || option.defaultDataDir, choice.hostDir.trim())}`
}

interface ComponentFieldProps {
  kind: Kind
  title: string
  hint: string
  options: Component[]
  value: ChoiceText
  onChange: (value: ChoiceText) => void
}

// The choice for one kind of component: the options come from the component catalog of the
// backend, the version can be changed where there is one, and "custom manifests" takes URLs.
function ComponentField({ kind, title, hint, options, value, onChange }: ComponentFieldProps) {
  const m = useMessages()
  const option = options.find((item) => item.id === value.id)

  return (
    <fieldset className="grid gap-3 rounded-md border p-3">
      <legend className="px-1 text-sm font-medium">{title}</legend>
      <p className="-mt-1 text-xs text-muted-foreground">{hint}</p>
      <div className="grid grid-cols-[1fr_10rem] gap-3">
        <div className="grid gap-2">
          <Label htmlFor={`component-${kind}`}>{m.clusterWizard.component}</Label>
          <Select value={value.id} onValueChange={(id) => onChange({ ...value, id, version: '' })}>
            <SelectTrigger id={`component-${kind}`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {options.map((item) => (
                <SelectItem key={item.id} value={item.id}>{m.common.localized(item.name)}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        {option?.defaultVersion && (
          <div className="grid gap-2">
            <Label htmlFor={`component-${kind}-version`}>{m.clusterWizard.version}</Label>
            <Input
              id={`component-${kind}-version`}
              className="font-mono text-xs"
              placeholder={option.defaultVersion}
              autoComplete="off"
              spellCheck={false}
              value={value.version}
              onChange={(event) => onChange({ ...value, version: event.target.value })}
            />
          </div>
        )}
      </div>
      {option && <p className="text-xs text-muted-foreground">{m.common.localized(option.description)}</p>}
      {option?.defaultDataDir && (
        <>
          <div className="grid gap-2">
            <Label htmlFor={`component-${kind}-data-dir`}>{m.clusterWizard.dataDir}</Label>
            <Input
              id={`component-${kind}-data-dir`}
              className="font-mono text-xs"
              placeholder={option.defaultDataDir}
              autoComplete="off"
              spellCheck={false}
              value={value.dataDir}
              onChange={(event) => onChange({ ...value, dataDir: event.target.value })}
            />
            <p className="text-xs text-muted-foreground">{m.clusterWizard.dataDirHint}</p>
          </div>
          <div className="grid gap-2">
            <Label htmlFor={`component-${kind}-host-dir`}>{m.clusterWizard.hostDir}</Label>
            <PathInput
              id={`component-${kind}-host-dir`}
              directory
              placeholder={m.clusterWizard.hostDirPlaceholder}
              dialogTitle={m.clusterWizard.hostDir}
              value={value.hostDir}
              onChange={(hostDir) => onChange({ ...value, hostDir })}
            />
            {/* What the choice means for the volumes: it decides whether they can be shared between nodes. */}
            <p className="text-xs text-muted-foreground">
              {value.hostDir.trim() ? m.clusterWizard.hostDirShared : m.clusterWizard.hostDirLocal}
            </p>
            {value.hostDir.trim() && <p className="text-xs text-muted-foreground">{m.clusterWizard.hostDirCaveat}</p>}
          </div>
        </>
      )}
      {value.id === CUSTOM && (
        <div className="grid gap-2">
          <Label htmlFor={`component-${kind}-manifests`}>{m.clusterWizard.manifests}</Label>
          <Textarea
            id={`component-${kind}-manifests`}
            className="font-mono text-xs"
            rows={2}
            spellCheck={false}
            placeholder="https://example.com/manifest.yaml"
            value={value.manifests}
            onChange={(event) => onChange({ ...value, manifests: event.target.value })}
          />
        </div>
      )}
    </fieldset>
  )
}

// The validation call takes complete create options; only the template content is filled in
// here.
function yamlOnly(yaml: string) {
  return {
    name: '',
    template: '',
    yaml,
    cpus: 0,
    memoryGiB: 0,
    diskGiB: 0,
    mountMode: '',
    mounts: [],
    mountType: '',
    networks: [],
    set: [],
    vmType: '',
    arch: '',
    containerd: '',
    rosetta: false,
    plain: false,
    portForwards: [],
    params: {},
  }
}

function Field({ id, label, hint, children }: { id: string; label: string; hint?: string; children: ReactNode }) {
  return (
    <div className="grid content-start gap-2">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="select-text break-all">{children}</dd>
    </>
  )
}

interface SizeFieldsProps {
  idPrefix: string
  title: string
  value: SizeText
  onChange: (value: SizeText) => void
}

function SizeFields({ idPrefix, title, value, onChange }: SizeFieldsProps) {
  const m = useMessages()
  return (
    <fieldset className="grid gap-2 rounded-md border p-3">
      <legend className="px-1 text-sm font-medium">{title}</legend>
      <div className="grid grid-cols-3 gap-3">
        <Field id={`${idPrefix}-cpus`} label={m.common.cpuCount}>
          <Input id={`${idPrefix}-cpus`} type="number" min={1} step={1} value={value.cpus} onChange={(event) => onChange({ ...value, cpus: event.target.value })} />
        </Field>
        <Field id={`${idPrefix}-memory`} label={m.common.memoryGiB}>
          <Input id={`${idPrefix}-memory`} type="number" min={1} step={0.5} value={value.memory} onChange={(event) => onChange({ ...value, memory: event.target.value })} />
        </Field>
        <Field id={`${idPrefix}-disk`} label={m.common.diskGiB}>
          <Input id={`${idPrefix}-disk`} type="number" min={10} step={1} value={value.disk} onChange={(event) => onChange({ ...value, disk: event.target.value })} />
        </Field>
      </div>
    </fieldset>
  )
}

function describeSize(m: Messages, size: SizeText): string {
  return m.k8s.size(size.cpus, size.memory, size.disk)
}

function sizeProblem(m: Messages, label: string, size: SizeText, minCpus: number, minMemory: number): string | null {
  const w = m.clusterWizard
  const cpus = Number(size.cpus)
  const memory = Number(size.memory)
  const disk = Number(size.disk)
  if (!Number.isInteger(cpus) || cpus < minCpus) {
    return w.cpusTooFew(label, minCpus)
  }
  if (!(memory >= minMemory)) {
    return w.memoryTooSmall(label, minMemory)
  }
  if (!(disk >= 10)) {
    return w.diskTooSmall(label)
  }
  return null
}
