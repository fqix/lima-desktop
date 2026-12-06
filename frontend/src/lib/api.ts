// 后端接口的统一出口。bindings 目录由 Wails 生成，位于 src 之外，
// 页面一律从这里导入，避免到处写相对路径。
export { ClusterService, InstanceService } from '../../bindings/github.com/fqix/lima-desktop/internal/service'
export type {
  Cluster,
  ClusterOptions,
  ClusterStep,
  ClusterTemplates,
  CopyRequest,
  Diagnostics,
  Info,
  KubeconfigInfo,
  LimaDownload,
  LimaInstallProgress,
  NodeSize,
  Progress,
  Snapshot,
  ValidateResult,
} from '../../bindings/github.com/fqix/lima-desktop/internal/service'
export type {
  ClusterComponents,
  Component,
  ComponentCatalog,
  ComponentChoice,
  CreateDefaults,
  CreateOptions,
  DetailMount,
  DetailNetwork,
  Disk,
  ImageMirrors,
  Instance,
  InstanceDetail,
  K8sReleases,
  LogFile,
  Mount,
  Network,
  NetworkOptions,
  PortForward,
  RegistryMirror,
  Template,
  Tuning,
} from '../../bindings/github.com/fqix/lima-desktop/internal/lima'
export {
  ClustersChanged,
  InstanceProgress,
  InstancesChanged,
  LimaInstall,
  TerminalData as TerminalDataEvent,
  TerminalExit as TerminalExitEvent,
} from '../../bindings/events'

// 实例名规则，与后端 lima.ValidateName 一致。
export const INSTANCE_NAME_PATTERN = /^[A-Za-z0-9]+(?:[._-][A-Za-z0-9]+)*$/
