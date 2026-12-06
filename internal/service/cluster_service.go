package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/fqix/lima-desktop/internal/lima"
)

const eventClustersChanged = "clusters:changed"

// 集群上正在进行的操作，取值会原样给到前端。
const (
	phaseCreating = "creating"
	phaseScaling  = "scaling"
	phaseStarting = "starting"
	phaseStopping = "stopping"
	phaseDeleting = "deleting"
)

// 操作进行到的步骤。这里只给代号，文案由前端按语言生成（frontend/src/i18n 里的 k8s.step），
// 增减步骤时两边要一起改。括号里是随步骤给出的参数。
const (
	stepPrepareControlPlane = "prepare-control-plane"
	stepCreateControlPlane  = "create-control-plane" // 控制面的实例名
	stepWaitControlPlane    = "wait-control-plane"   // 控制面的实例名
	stepInstallAddon        = "install-addon"        // 组件种类：csi 或 ingress
	stepPrepareWorkers      = "prepare-workers"
	stepRequestJoinToken    = "request-join-token"
	stepJoinWorkers         = "join-workers"        // 新工作节点的实例名
	stepRemoveWorker        = "remove-worker"       // 要移除的实例名
	stepStartControlPlane   = "start-control-plane" // 控制面的实例名
	stepStartWorkers        = "start-workers"
	stepStopWorkers         = "stop-workers"
	stepStopControlPlane    = "stop-control-plane" // 控制面的实例名
	stepDeleteInstances     = "delete-instances"
)

const (
	// 自动挑选 API 端口时的起点；6443 留给不经过本应用创建的集群。
	apiPortBase = 16443
	// 主机名是 lima-<实例名>，实例名是 <集群名>-worker-<序号>，整体不能超过 63 个字符。
	maxClusterNameLength = 40
	maxWorkers           = 20
	// 用户编辑的模板的大小上限。
	maxTemplateBytes = 1 << 20

	controlPlaneSuffix = "-cp"
	workerInfix        = "-worker-"
)

// 等控制面就绪时，连接失败后隔多久再试。是变量而不是常量，测试里会调小。
var waitRetryInterval = 5 * time.Second

func init() {
	application.RegisterEvent[[]Cluster](eventClustersChanged)
}

// NodeSize 是集群里一类节点的规格；0 表示用模板默认值。
type NodeSize struct {
	CPUs      int     `json:"cpus"`
	MemoryGiB float64 `json:"memoryGiB"`
	DiskGiB   float64 `json:"diskGiB"`
}

// ClusterOptions 描述要新建的集群。
type ClusterOptions struct {
	Name string `json:"name"`
	// Workers 是工作节点的数量；0 表示单节点集群。
	Workers int `json:"workers"`
	// Release 是 Kubernetes 发行分支（v1.xx）；为空时用模板默认值。
	Release string `json:"release"`
	// APIPort 是 apiserver 在宿主机上的端口；0 表示自动挑选。
	APIPort      int      `json:"apiPort"`
	ControlPlane NodeSize `json:"controlPlane"`
	Worker       NodeSize `json:"worker"`
	// Components 是要安装的 CNI、CSI 和 Ingress；留空时用 flannel，不装 CSI 和 Ingress。
	Components lima.ClusterComponents `json:"components"`
	// Mirrors 是镜像加速设置：核心镜像的仓库，以及按仓库配置的 containerd 镜像代理。
	Mirrors lima.ImageMirrors `json:"mirrors"`
	// ControlPlaneYAML / WorkerYAML 是用户编辑过的模板内容；为空时用按上面的选项生成的模板。
	ControlPlaneYAML string `json:"controlPlaneYAML"`
	WorkerYAML       string `json:"workerYAML"`
}

// ClusterTemplates 是按当前选项生成的节点模板，供用户在创建前查看和编辑。
type ClusterTemplates struct {
	ControlPlane string `json:"controlPlane"`
	Worker       string `json:"worker"`
}

// PendingCreate 是创建请求里从别的字段还原不出来的那部分。创建没走完时留在集群记录里，
// 之后"继续创建"靠它补上缺的东西；创建完成后清掉。
type PendingCreate struct {
	// Workers 是要求的工作节点总数。
	Workers      int      `json:"workers"`
	ControlPlane NodeSize `json:"controlPlane"`
	// ControlPlaneTemplate 是创建控制面用的模板；为空时用 Lima 自带的 k8s 模板。
	ControlPlaneTemplate string `json:"controlPlaneTemplate"`
	// FlannelVersion 不为空时覆盖模板默认的 flannel 版本。
	FlannelVersion string `json:"flannelVersion"`
}

// ClusterStep 是集群操作里的一步。
type ClusterStep struct {
	// ID 是步骤的代号（见 step* 常量）；Args 是这一步涉及的对象：实例名或组件种类。
	ID   string   `json:"id"`
	Args []string `json:"args"`
}

func newStep(id string, args ...string) ClusterStep {
	return ClusterStep{ID: id, Args: args}
}

// Cluster 是由本应用创建的一个 Kubernetes 集群。Lima 本身没有集群的概念，
// 集群与实例的对应关系保存在应用自己的配置文件里。
type Cluster struct {
	Name         string   `json:"name"`
	ControlPlane string   `json:"controlPlane"`
	Workers      []string `json:"workers"`
	APIPort      int      `json:"apiPort"`
	Release      string   `json:"release"`
	WorkerSize   NodeSize `json:"workerSize"`
	// Components 记录创建时选用的组件，仅用于展示。
	Components lima.ClusterComponents `json:"components"`
	// Mirrors 记录创建时的镜像加速设置，仅用于展示。
	Mirrors lima.ImageMirrors `json:"mirrors"`
	// WorkerTemplate 是工作节点的模板（用户编辑过的，或带镜像加速配置的）；
	// 为空时用 Lima 自带的 k8s 模板。以后增加节点时沿用。
	WorkerTemplate string    `json:"workerTemplate"`
	CreatedAt      time.Time `json:"createdAt"`
	// Incomplete 表示创建过程没有走完（失败或应用中途退出），集群可能不可用。
	Incomplete bool `json:"incomplete"`
	// Pending 只在 Incomplete 时有值，见 PendingCreate。这个功能出现之前创建的集群没有它。
	Pending *PendingCreate `json:"pending,omitempty"`

	// 以下是运行期状态，不写入配置文件。
	Phase string `json:"phase"`
	// Step 是当前步骤的代号（见 step* 常量），StepArgs 是这一步涉及的对象：实例名或组件种类。
	// 给用户看的文案由界面按语言生成。
	Step     string   `json:"step"`
	StepArgs []string `json:"stepArgs"`
	Error    string   `json:"error"`
	// Plan 是当前操作计划执行的全部步骤，按顺序排列；StepIndex 指向正在执行的那一步
	// （也就是 Step / StepArgs）。操作失败后两者保留，界面据此标出停在了哪一步；
	// 操作成功或者下一次操作开始时清掉。
	Plan      []ClusterStep `json:"plan"`
	StepIndex int           `json:"stepIndex"`
	// PhaseStartedAt / StepStartedAt 是整个操作和当前步骤开始的时间，界面用来显示已用时；
	// 没有操作在进行时为 nil。
	PhaseStartedAt *time.Time `json:"phaseStartedAt"`
	StepStartedAt  *time.Time `json:"stepStartedAt"`
}

// KubeconfigInfo 是连接集群所需的信息。
type KubeconfigInfo struct {
	// Path 是导出的 kubeconfig 文件位置，可以直接用作 KUBECONFIG。
	Path string `json:"path"`
	// Server 是 apiserver 在宿主机上的地址。
	Server string `json:"server"`
	// Content 是 kubeconfig 的内容，里面有集群管理员的证书和私钥。
	Content string `json:"content"`
}

// ClusterService 管理 Kubernetes 集群：按 Lima k8s 模板的方式用 kubeadm 组多节点集群。
type ClusterService struct {
	inst *InstanceService
	// path 是保存集群列表的文件；kubeconfigDir 存放端口已改写的 kubeconfig。
	path          string
	kubeconfigDir string
	portFree      func(port int) bool
	// taken 返回 names 里第一个已经存在的实例名，都不存在时返回空；测试里会替换掉。
	taken func(ctx context.Context, names []string) (string, error)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	clusters map[string]*Cluster
}

// NewClusterService 创建集群服务。它通过 InstanceService 操作实例，这样实例的占用状态和列表刷新保持一致。
func NewClusterService(inst *InstanceService) *ClusterService {
	c := &ClusterService{inst: inst, portFree: localPortFree, clusters: map[string]*Cluster{}}
	c.taken = c.takenInstance
	inst.memberOf = c.clusterOf
	return c
}

// clusterOf 返回实例所属的集群名；不是任何集群的节点时返回空。
func (c *ClusterService) clusterOf(instance string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cluster := range c.clusters {
		if cluster.ControlPlane == instance || contains(cluster.Workers, instance) {
			return cluster.Name
		}
	}
	return ""
}

// ServiceStartup 在应用启动时由 Wails 调用，读入已保存的集群。
func (c *ClusterService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return fmt.Errorf("locate config directory: %w", err)
	}
	c.init(ctx, filepath.Join(dir, "lima-desktop"))
	return nil
}

// ServiceShutdown 在应用退出时由 Wails 调用。进行中的集群操作会被取消。
func (c *ClusterService) ServiceShutdown() error {
	if c.cancel != nil {
		c.cancel()
	}
	c.wg.Wait()
	return nil
}

func (c *ClusterService) init(ctx context.Context, dir string) {
	c.ctx, c.cancel = context.WithCancel(ctx)
	c.path = filepath.Join(dir, "clusters.json")
	c.kubeconfigDir = filepath.Join(dir, "kubeconfigs")
	if err := c.load(); err != nil {
		log.Printf("load clusters: %v", err)
	}
}

// List 返回所有集群，按名称排序。
func (c *ClusterService) List() []Cluster {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

// Releases 返回可供选择的 Kubernetes 发行分支，取自本机 Lima 的 k8s 模板。
func (c *ClusterService) Releases(ctx context.Context) (lima.K8sReleases, error) {
	if err := c.inst.ready(); err != nil {
		return lima.K8sReleases{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	return c.inst.client.K8sReleases(ctx)
}

// Components 返回创建集群时可以选择的 CNI、CSI 和 Ingress。
func (c *ClusterService) Components(ctx context.Context) (lima.ComponentCatalog, error) {
	_, catalog, err := c.k8sTemplate(ctx)
	return catalog, err
}

// k8sTemplate 读取本机 Lima 的 k8s 模板，并据此生成组件目录（flannel 的默认版本取自模板）。
func (c *ClusterService) k8sTemplate(ctx context.Context) (string, lima.ComponentCatalog, error) {
	if err := c.inst.ready(); err != nil {
		return "", lima.ComponentCatalog{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	template, err := c.inst.client.TemplateYAML(ctx, lima.K8sTemplate)
	if err != nil {
		return "", lima.ComponentCatalog{}, err
	}
	return template, lima.K8sComponentCatalog(lima.K8sFlannelVersion(template)), nil
}

// PreviewTemplates 返回按所选组件和镜像加速设置生成的节点模板：控制面的模板里是所选 CNI 的安装步骤，
// 两类节点的模板都带上镜像加速的配置。用户可以在此基础上修改后再创建。
func (c *ClusterService) PreviewTemplates(ctx context.Context, components lima.ClusterComponents, mirrors lima.ImageMirrors) (ClusterTemplates, error) {
	stock, catalog, err := c.k8sTemplate(ctx)
	if err != nil {
		return ClusterTemplates{}, err
	}
	normalized, err := lima.NormalizeComponents(components, catalog)
	if err != nil {
		return ClusterTemplates{}, err
	}
	controlPlane, worker, err := nodeTemplates(stock, normalized.CNI, mirrors)
	if err != nil {
		return ClusterTemplates{}, err
	}
	if controlPlane == "" {
		controlPlane = stock
	}
	if worker == "" {
		worker = stock
	}
	return ClusterTemplates{ControlPlane: controlPlane, Worker: worker}, nil
}

// nodeTemplates 按 CNI 和镜像加速设置生成两类节点的模板。
// 返回空字符串表示这类节点直接用 Lima 自带的 k8s 模板。
func nodeTemplates(stock string, cni lima.ComponentChoice, mirrors lima.ImageMirrors) (controlPlane, worker string, err error) {
	if controlPlane, err = lima.K8sControlPlaneTemplate(stock, cni); err != nil {
		return "", "", err
	}
	if mirrors.IsZero() {
		return controlPlane, "", nil
	}
	// 所有节点都要拉镜像，所以工作节点的模板也要改；控制面在换过 CNI 的基础上再改。
	base := controlPlane
	if base == "" {
		base = stock
	}
	if controlPlane, err = lima.ApplyImageMirrors(base, mirrors); err != nil {
		return "", "", err
	}
	if worker, err = lima.ApplyImageMirrors(stock, mirrors); err != nil {
		return "", "", err
	}
	return controlPlane, worker, nil
}

// SuggestAPIPort 返回一个没有被其他集群占用、当前也空闲的宿主机端口。
func (c *ClusterService) SuggestAPIPort() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pickAPIPortLocked()
}

// Create 开始创建集群后立即返回；后续进展通过 clusters:changed 事件推送，
// 失败原因记在集群的 Error 字段里。
func (c *ClusterService) Create(opts ClusterOptions) error {
	if err := c.inst.ready(); err != nil {
		return err
	}
	if err := validateClusterOptions(opts); err != nil {
		return err
	}

	// 组件的选择决定控制面用哪份模板：flannel 用 Lima 自带的，其他 CNI 用替换过安装步骤的。
	stock, catalog, err := c.k8sTemplate(context.Background())
	if err != nil {
		return err
	}
	components, err := lima.NormalizeComponents(opts.Components, catalog)
	if err != nil {
		return err
	}
	controlPlaneTemplate, workerTemplate, err := nodeTemplates(stock, components.CNI, opts.Mirrors)
	if err != nil {
		return err
	}
	// 只有 flannel 还由模板自己安装；用户改了它的版本时通过模板参数传进去。
	flannelVersion := ""
	if cniTemplate, _ := lima.K8sControlPlaneTemplate(stock, components.CNI); cniTemplate == "" && components.CNI.Version != lima.K8sFlannelVersion(stock) {
		flannelVersion = components.CNI.Version
	}
	// 用户编辑过模板时，以编辑后的内容为准。
	if opts.ControlPlaneYAML != "" {
		controlPlaneTemplate = opts.ControlPlaneYAML
	}
	if opts.WorkerYAML != "" {
		workerTemplate = opts.WorkerYAML
	}
	addons := []string{lima.ComponentCSI, lima.ComponentIngress}
	scripts := make([]string, len(addons))
	for i, choice := range []lima.ComponentChoice{components.CSI, components.Ingress} {
		if scripts[i], err = lima.AddonInstallScript(addons[i], choice); err != nil {
			return err
		}
	}

	// 集群把自己名下的实例当作可以整个删掉的东西，所以不能把已有的实例登记成节点：
	// 那样创建会失败，而之后删除集群时会把这个无关的实例一起删掉。
	nodes := append([]string{opts.Name + controlPlaneSuffix}, nextWorkerNames(opts.Name, nil, opts.Workers)...)
	checkCtx, cancel := context.WithTimeout(context.Background(), listTimeout)
	clash, err := c.taken(checkCtx, nodes)
	cancel()
	if err != nil {
		return err
	}
	if clash != "" {
		return fmt.Errorf("instance %q already exists; choose another cluster name", clash)
	}

	c.mu.Lock()
	if _, exists := c.clusters[opts.Name]; exists {
		c.mu.Unlock()
		return fmt.Errorf("cluster %q already exists", opts.Name)
	}
	port := opts.APIPort
	if port == 0 {
		port = c.pickAPIPortLocked()
	} else if owner := c.portOwnerLocked(port); owner != "" {
		c.mu.Unlock()
		return fmt.Errorf("API port %d is already used by cluster %q", port, owner)
	} else if !c.portFree(port) {
		c.mu.Unlock()
		return fmt.Errorf("port %d is already in use on this machine", port)
	}

	cluster := &Cluster{
		Name:           opts.Name,
		ControlPlane:   opts.Name + controlPlaneSuffix,
		Workers:        []string{},
		APIPort:        port,
		Release:        opts.Release,
		WorkerSize:     opts.Worker,
		Components:     components,
		Mirrors:        opts.Mirrors,
		WorkerTemplate: workerTemplate,
		CreatedAt:      time.Now(),
		Incomplete:     true,
		Pending: &PendingCreate{
			Workers:              opts.Workers,
			ControlPlane:         opts.ControlPlane,
			ControlPlaneTemplate: controlPlaneTemplate,
			FlannelVersion:       flannelVersion,
		},
	}
	// 整个创建过程要走的步骤：控制面，选了的 CSI / Ingress，然后是工作节点。
	plan := []ClusterStep{newStep(stepPrepareControlPlane), newStep(stepCreateControlPlane, cluster.ControlPlane)}
	for i, script := range scripts {
		if script != "" {
			plan = append(plan, newStep(stepInstallAddon, addons[i]))
		}
	}
	if opts.Workers > 0 {
		plan = append(plan, newStep(stepRequestJoinToken), newStep(stepJoinWorkers, nodes[1:]...))
	}
	startPlan(cluster, phaseCreating, plan)
	c.clusters[opts.Name] = cluster
	err = c.saveLocked()
	c.mu.Unlock()
	if err != nil {
		return err
	}
	c.changed()

	c.background(opts.Name, func(ctx context.Context) error {
		c.setStep(opts.Name, stepCreateControlPlane, cluster.ControlPlane)
		node := lima.K8sNodeOptions{
			Name: cluster.ControlPlane, Release: opts.Release, APIPort: port,
			CPUs: opts.ControlPlane.CPUs, MemoryGiB: opts.ControlPlane.MemoryGiB, DiskGiB: opts.ControlPlane.DiskGiB,
			TemplateYAML: controlPlaneTemplate, FlannelVersion: flannelVersion,
		}
		if err := c.createNode(ctx, node); err != nil {
			return err
		}
		// CNI 已经随控制面装好；CSI 和 Ingress 在控制面就绪后安装。
		for i, script := range scripts {
			if err := c.installAddon(ctx, opts.Name, cluster.ControlPlane, addons[i], script); err != nil {
				return err
			}
		}
		if err := c.addWorkers(ctx, opts.Name, opts.Workers); err != nil {
			return err
		}
		c.update(opts.Name, markComplete)
		return nil
	})
	return nil
}

// markComplete 记下创建已经走完。
func markComplete(cluster *Cluster) {
	cluster.Incomplete, cluster.Pending = false, nil
}

// installAddon 在控制面上执行一种组件的安装脚本；script 为空表示没选这种组件。
// 脚本用的是 kubectl apply 和 helm upgrade --install，重复执行是安全的。
func (c *ClusterService) installAddon(ctx context.Context, name, controlPlane, kind, script string) error {
	if script == "" {
		return nil
	}
	c.setStep(name, stepInstallAddon, kind)
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	out, err := c.inst.client.ShellScript(ctx, controlPlane, script)
	if err != nil {
		log.Printf("install %s on cluster %s: %s", kind, name, out)
		return fmt.Errorf("install %s component: %w", kind, err)
	}
	return nil
}

// resumeWork 是"继续创建"要补做的事，由集群记录和各实例当前的状态算出来。
type resumeWork struct {
	// createControlPlane / startControlPlane 至多一个为 true；都为 false 表示控制面已经在运行，只需要等它就绪。
	createControlPlane bool
	startControlPlane  bool
	// addons 是要（重新）安装的组件种类，scripts 是对应的安装脚本。
	addons  []string
	scripts []string
	// startWorkers 是已经存在但没在运行的工作节点。其中没加入过集群的，执行时会改成删掉重建。
	startWorkers []string
	// joinWorkers 是要创建并加入的工作节点：登记过但实例不存在的，加上还没建的。
	// 其中 freshWorkers 是名字还没登记过的那些。
	joinWorkers  []string
	freshWorkers []string
}

// planResume 算出继续创建 cluster 要补做的事，以及对应的步骤清单。states 是各实例当前的状态。
func planResume(cluster Cluster, states map[string]string) (resumeWork, []ClusterStep, error) {
	var work resumeWork
	var plan []ClusterStep

	switch state, exists := states[cluster.ControlPlane]; {
	case !exists && cluster.Pending == nil:
		// 没有创建时的设置（规格、模板）就建不出一样的控制面；老版本留下的记录是这种情况。
		return work, nil, fmt.Errorf("the control plane instance %q does not exist and its settings were not recorded; delete the cluster and create it again", cluster.ControlPlane)
	case !exists:
		work.createControlPlane = true
		plan = append(plan, newStep(stepCreateControlPlane, cluster.ControlPlane))
	case state != lima.StatusRunning:
		work.startControlPlane = true
		plan = append(plan, newStep(stepStartControlPlane, cluster.ControlPlane))
	default:
		// 虚拟机在运行不等于里面的 Kubernetes 装完了：上次中断时它可能还在自己往下装。
		plan = append(plan, newStep(stepWaitControlPlane, cluster.ControlPlane))
	}

	kinds := []string{lima.ComponentCSI, lima.ComponentIngress}
	for i, choice := range []lima.ComponentChoice{cluster.Components.CSI, cluster.Components.Ingress} {
		// 早期版本留下的记录里没有组件信息，按没选处理。
		if choice.ID == "" {
			continue
		}
		script, err := lima.AddonInstallScript(kinds[i], choice)
		if err != nil {
			return work, nil, err
		}
		if script != "" {
			work.addons, work.scripts = append(work.addons, kinds[i]), append(work.scripts, script)
			plan = append(plan, newStep(stepInstallAddon, kinds[i]))
		}
	}

	for _, worker := range cluster.Workers {
		switch state, exists := states[worker]; {
		case !exists:
			work.joinWorkers = append(work.joinWorkers, worker)
		case state != lima.StatusRunning:
			work.startWorkers = append(work.startWorkers, worker)
		}
	}
	if cluster.Pending != nil && cluster.Pending.Workers > len(cluster.Workers) {
		work.freshWorkers = nextWorkerNames(cluster.Name, cluster.Workers, cluster.Pending.Workers-len(cluster.Workers))
		work.joinWorkers = append(work.joinWorkers, work.freshWorkers...)
	}
	if len(work.startWorkers) > 0 {
		plan = append(plan, newStep(stepStartWorkers, work.startWorkers...))
	}
	if len(work.joinWorkers) > 0 {
		plan = append(plan, newStep(stepRequestJoinToken), newStep(stepJoinWorkers, work.joinWorkers...))
	}
	return work, plan, nil
}

// Resume 继续一个没有走完的创建：缺的虚拟机补建，停着的启动，还在自己往下装的等它装完，
// 然后补装组件、补齐工作节点。每一步都可以重复做，所以不需要知道上次停在了哪里。
// 和 Create 一样立即返回，进展通过 clusters:changed 事件推送。
func (c *ClusterService) Resume(name string) error {
	cluster, ok := c.get(name)
	if !ok {
		return fmt.Errorf("cluster %q does not exist", name)
	}
	if !cluster.Incomplete {
		return fmt.Errorf("cluster %q is already complete", name)
	}
	if err := c.inst.ready(); err != nil {
		return err
	}
	listCtx, cancel := context.WithTimeout(context.Background(), listTimeout)
	states, err := c.states(listCtx)
	cancel()
	if err != nil {
		return err
	}
	work, plan, err := planResume(cluster, states)
	if err != nil {
		return err
	}
	if err := c.begin(name, phaseCreating, plan...); err != nil {
		return err
	}
	c.background(name, func(ctx context.Context) error {
		return c.resume(ctx, cluster, work)
	})
	return nil
}

func (c *ClusterService) resume(ctx context.Context, cluster Cluster, work resumeWork) error {
	name, controlPlane := cluster.Name, cluster.ControlPlane
	switch {
	case work.createControlPlane:
		node := lima.K8sNodeOptions{
			Name: controlPlane, Release: cluster.Release, APIPort: cluster.APIPort,
			CPUs: cluster.Pending.ControlPlane.CPUs, MemoryGiB: cluster.Pending.ControlPlane.MemoryGiB, DiskGiB: cluster.Pending.ControlPlane.DiskGiB,
			TemplateYAML: cluster.Pending.ControlPlaneTemplate, FlannelVersion: cluster.Pending.FlannelVersion,
		}
		if err := c.createNode(ctx, node); err != nil {
			return err
		}
	case work.startControlPlane:
		// limactl start 会等模板里的探针全部通过，返回时 Kubernetes 已经可用。
		if err := c.inst.Start(ctx, controlPlane); err != nil {
			return err
		}
	default:
		if err := c.waitControlPlane(ctx, controlPlane); err != nil {
			return err
		}
	}

	for i, kind := range work.addons {
		if err := c.installAddon(ctx, name, controlPlane, kind, work.scripts[i]); err != nil {
			return err
		}
	}

	// 停着的工作节点分两种。加入过集群的直接启动就行；没加入过的，虚拟机里写的还是当初的加入令牌，
	// 而令牌 24 小时后过期，启动了也加不进来：删掉实例，和别的缺的节点一起用新令牌重建。
	var start []string
	join := work.joinWorkers
	for _, worker := range work.startWorkers {
		joined, err := c.workerJoined(ctx, controlPlane, worker)
		if err != nil {
			return err
		}
		if joined {
			start = append(start, worker)
			continue
		}
		if err := c.deleteInstance(ctx, worker); err != nil {
			return err
		}
		join = append(join, worker)
	}
	if len(start) > 0 {
		c.setStep(name, stepStartWorkers, start...)
		err := forEach(start, func(worker string) error { return c.inst.Start(ctx, worker) })
		if err != nil {
			return err
		}
	}
	if len(join) > 0 {
		if err := c.joinWorkers(ctx, name, join, work.freshWorkers); err != nil {
			return err
		}
	}
	c.update(name, markComplete)
	return nil
}

// workerJoined 判断工作节点是否已经加入过集群：看控制面那边有没有它这个节点。
func (c *ClusterService) workerJoined(ctx context.Context, controlPlane, worker string) (bool, error) {
	hostname := c.hostname(ctx, worker)
	if hostname == "" {
		// Lima 给实例起的主机名就是这个形式。
		hostname = "lima-" + worker
	}
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	joined, err := c.inst.client.K8sHasNode(ctx, controlPlane, hostname)
	if err != nil {
		return false, fmt.Errorf("check whether %s has joined the cluster: %w", worker, err)
	}
	return joined, nil
}

// waitControlPlane 等控制面里的 Kubernetes 可用。虚拟机刚起来时 SSH 可能还连不上，
// 连接失败就隔一会儿再试，直到超时。
func (c *ClusterService) waitControlPlane(ctx context.Context, controlPlane string) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	for {
		err := c.inst.client.K8sWaitReady(ctx, controlPlane)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("control plane %q did not become ready: %w", controlPlane, err)
		case <-time.After(waitRetryInterval):
		}
	}
}

// AddWorkers 给集群增加工作节点。
func (c *ClusterService) AddWorkers(name string, count int) error {
	if count < 1 || count > maxWorkers {
		return fmt.Errorf("worker count must be between 1 and %d", maxWorkers)
	}
	// 新节点的名字到真正创建时才最终确定，这里先按现有的节点推算出来给界面显示。
	cluster, _ := c.get(name)
	names := nextWorkerNames(name, cluster.Workers, count)
	plan := []ClusterStep{newStep(stepPrepareWorkers), newStep(stepRequestJoinToken), newStep(stepJoinWorkers, names...)}
	if err := c.begin(name, phaseScaling, plan...); err != nil {
		return err
	}
	c.background(name, func(ctx context.Context) error {
		return c.addWorkers(ctx, name, count)
	})
	return nil
}

// RemoveWorker 把一个工作节点从集群里摘掉并删除对应的实例。不可恢复，调用方负责事先确认。
func (c *ClusterService) RemoveWorker(name, instance string) error {
	cluster, ok := c.get(name)
	if !ok {
		return fmt.Errorf("cluster %q does not exist", name)
	}
	if !contains(cluster.Workers, instance) {
		return fmt.Errorf("%q is not a worker of cluster %q", instance, name)
	}
	if err := c.begin(name, phaseScaling, newStep(stepRemoveWorker, instance)); err != nil {
		return err
	}
	c.background(name, func(ctx context.Context) error {
		// 先尽力从 Kubernetes 里摘掉节点；控制面没在运行时做不到，不影响删除实例。
		if hostname := c.hostname(ctx, instance); hostname != "" {
			if err := c.inst.client.K8sDeleteNode(ctx, cluster.ControlPlane, hostname); err != nil {
				log.Printf("remove node %s from cluster %s: %v", hostname, name, err)
			}
		}
		if err := c.deleteInstance(ctx, instance); err != nil {
			return err
		}
		c.update(name, func(cl *Cluster) { cl.Workers = without(cl.Workers, instance) })
		return nil
	})
	return nil
}

// Start 启动集群：先控制面，再工作节点。
func (c *ClusterService) Start(name string) error {
	cluster, ok := c.get(name)
	if !ok {
		return fmt.Errorf("cluster %q does not exist", name)
	}
	plan := []ClusterStep{newStep(stepStartControlPlane, cluster.ControlPlane)}
	if len(cluster.Workers) > 0 {
		plan = append(plan, newStep(stepStartWorkers, cluster.Workers...))
	}
	if err := c.begin(name, phaseStarting, plan...); err != nil {
		return err
	}
	// 现在集群已经标记为忙，别的操作改不了它，重新取一份快照再用。
	cluster, _ = c.get(name)
	c.background(name, func(ctx context.Context) error {
		states, err := c.states(ctx)
		if err != nil {
			return err
		}
		if states[cluster.ControlPlane] != lima.StatusRunning {
			if err := c.inst.Start(ctx, cluster.ControlPlane); err != nil {
				return err
			}
		}
		if len(cluster.Workers) == 0 {
			return nil
		}
		c.setStep(name, stepStartWorkers, cluster.Workers...)
		return forEach(cluster.Workers, func(worker string) error {
			if states[worker] == lima.StatusRunning {
				return nil
			}
			return c.inst.Start(ctx, worker)
		})
	})
	return nil
}

// Stop 停止集群：先工作节点，再控制面。
func (c *ClusterService) Stop(name string) error {
	cluster, ok := c.get(name)
	if !ok {
		return fmt.Errorf("cluster %q does not exist", name)
	}
	var plan []ClusterStep
	if len(cluster.Workers) > 0 {
		plan = append(plan, newStep(stepStopWorkers, cluster.Workers...))
	}
	plan = append(plan, newStep(stepStopControlPlane, cluster.ControlPlane))
	if err := c.begin(name, phaseStopping, plan...); err != nil {
		return err
	}
	// 现在集群已经标记为忙，别的操作改不了它，重新取一份快照再用。
	cluster, _ = c.get(name)
	c.background(name, func(ctx context.Context) error {
		states, err := c.states(ctx)
		if err != nil {
			return err
		}
		err = forEach(cluster.Workers, func(worker string) error {
			if states[worker] != lima.StatusRunning {
				return nil
			}
			return c.inst.Stop(ctx, worker, false)
		})
		if err != nil {
			return err
		}
		c.setStep(name, stepStopControlPlane, cluster.ControlPlane)
		if states[cluster.ControlPlane] != lima.StatusRunning {
			return nil
		}
		return c.inst.Stop(ctx, cluster.ControlPlane, false)
	})
	return nil
}

// Delete 删除集群的全部实例和记录。不可恢复，调用方负责事先确认。
func (c *ClusterService) Delete(name string) error {
	cluster, ok := c.get(name)
	if !ok {
		return fmt.Errorf("cluster %q does not exist", name)
	}
	nodes := append(append([]string{}, cluster.Workers...), cluster.ControlPlane)
	if err := c.begin(name, phaseDeleting, newStep(stepDeleteInstances, nodes...)); err != nil {
		return err
	}
	// 现在集群已经标记为忙，别的操作改不了它，重新取一份快照再用。
	cluster, _ = c.get(name)
	c.background(name, func(ctx context.Context) error {
		nodes := append(append([]string{}, cluster.Workers...), cluster.ControlPlane)
		if err := forEach(nodes, func(node string) error { return c.deleteInstance(ctx, node) }); err != nil {
			return err
		}
		c.mu.Lock()
		delete(c.clusters, name)
		err := c.saveLocked()
		c.mu.Unlock()
		_ = os.Remove(c.kubeconfigPath(name))
		return err
	})
	return nil
}

// Forget 只删除集群记录，不动任何实例。用于实例已经在别处被删掉的情况。
func (c *ClusterService) Forget(name string) error {
	c.mu.Lock()
	cluster, ok := c.clusters[name]
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("cluster %q does not exist", name)
	}
	if cluster.Phase != "" {
		c.mu.Unlock()
		return fmt.Errorf("cluster %q is busy (%s)", name, cluster.Phase)
	}
	delete(c.clusters, name)
	err := c.saveLocked()
	c.mu.Unlock()
	_ = os.Remove(c.kubeconfigPath(name))
	c.changed()
	return err
}

// Kubeconfig 把集群的 kubeconfig（端口已改成宿主机上的 API 端口）写到应用的配置目录，
// 返回文件位置、API 地址和内容。
func (c *ClusterService) Kubeconfig(ctx context.Context, name string) (KubeconfigInfo, error) {
	cluster, ok := c.get(name)
	if !ok {
		return KubeconfigInfo{}, fmt.Errorf("cluster %q does not exist", name)
	}
	dir, err := c.inst.instanceDir(ctx, cluster.ControlPlane)
	if err != nil {
		return KubeconfigInfo{}, err
	}
	content, err := lima.ReadKubeconfig(dir, cluster.APIPort)
	if err != nil {
		return KubeconfigInfo{}, fmt.Errorf("%w (the control plane must be running)", err)
	}
	if err := os.MkdirAll(c.kubeconfigDir, 0o700); err != nil {
		return KubeconfigInfo{}, fmt.Errorf("create kubeconfig directory: %w", err)
	}
	path := c.kubeconfigPath(name)
	// kubeconfig 里有管理员证书和私钥，只允许当前用户读取。
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return KubeconfigInfo{}, fmt.Errorf("write kubeconfig: %w", err)
	}
	return KubeconfigInfo{
		Path:    path,
		Server:  "https://127.0.0.1:" + strconv.Itoa(cluster.APIPort),
		Content: content,
	}, nil
}

// Nodes 返回 `kubectl get nodes -o wide` 的输出。
func (c *ClusterService) Nodes(ctx context.Context, name string) (string, error) {
	cluster, ok := c.get(name)
	if !ok {
		return "", fmt.Errorf("cluster %q does not exist", name)
	}
	if err := c.inst.ready(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	return c.inst.client.K8sNodes(ctx, cluster.ControlPlane)
}

// ---- 内部实现 ----

// addWorkers 让控制面签发加入令牌，然后并行创建 count 个工作节点。
func (c *ClusterService) addWorkers(ctx context.Context, name string, count int) error {
	if count == 0 {
		return nil
	}
	cluster, ok := c.get(name)
	if !ok {
		return fmt.Errorf("cluster %q does not exist", name)
	}
	names := nextWorkerNames(name, cluster.Workers, count)
	return c.joinWorkers(ctx, name, names, names)
}

// joinWorkers 让控制面签发加入令牌，然后并行创建 names 这些工作节点。
// fresh 是其中还没登记到集群里的名字，创建前要确认没有被别的实例占用。
func (c *ClusterService) joinWorkers(ctx context.Context, name string, names, fresh []string) error {
	cluster, ok := c.get(name)
	if !ok {
		return fmt.Errorf("cluster %q does not exist", name)
	}

	c.setStep(name, stepRequestJoinToken)
	joinCtx, cancel := context.WithTimeout(ctx, opTimeout)
	join, err := c.inst.client.K8sJoinInfo(joinCtx, cluster.ControlPlane)
	cancel()
	if err != nil {
		return err
	}

	// 新节点的名字如果已经被别的实例占用，就不能登记：登记之后它会被当成集群的节点，
	// 移除节点或删除集群时会被一起删掉。
	clash, err := c.taken(ctx, fresh)
	if err != nil {
		return err
	}
	if clash != "" {
		return fmt.Errorf("instance %q already exists and is not part of cluster %q; rename or delete it first", clash, name)
	}
	c.setStep(name, stepJoinWorkers, names...)
	return forEach(names, func(worker string) error {
		node := lima.K8sNodeOptions{
			Name: worker, Release: cluster.Release, Join: &join,
			CPUs: cluster.WorkerSize.CPUs, MemoryGiB: cluster.WorkerSize.MemoryGiB, DiskGiB: cluster.WorkerSize.DiskGiB,
			TemplateYAML: cluster.WorkerTemplate,
		}
		// 先登记再创建：即使中途失败，这个实例也归属于集群，删除集群时会一并清理。
		c.update(name, func(cl *Cluster) {
			if !contains(cl.Workers, worker) {
				cl.Workers = append(cl.Workers, worker)
			}
		})
		return c.createNode(ctx, node)
	})
}

func (c *ClusterService) createNode(ctx context.Context, node lima.K8sNodeOptions) error {
	opts, err := lima.K8sNodeCreateOptions(node)
	if err != nil {
		return err
	}
	// 节点的名字已经登记在集群里，要用不检查名字归属的 create。
	return c.inst.create(ctx, opts, true)
}

// deleteInstance 强制删除实例；实例已经不存在时视为成功。
func (c *ClusterService) deleteInstance(ctx context.Context, instance string) error {
	states, err := c.states(ctx)
	if err != nil {
		return err
	}
	if _, exists := states[instance]; !exists {
		return nil
	}
	return c.inst.Delete(ctx, instance, true)
}

// takenInstance 是 taken 的默认实现：在当前的实例列表里查这些名字。
func (c *ClusterService) takenInstance(ctx context.Context, names []string) (string, error) {
	states, err := c.states(ctx)
	if err != nil {
		return "", err
	}
	for _, name := range names {
		if _, exists := states[name]; exists {
			return name, nil
		}
	}
	return "", nil
}

// states 返回实例名 -> 状态。
func (c *ClusterService) states(ctx context.Context) (map[string]string, error) {
	snap, err := c.inst.List(ctx)
	if err != nil {
		return nil, err
	}
	states := make(map[string]string, len(snap.Instances))
	for _, inst := range snap.Instances {
		states[inst.Name] = inst.Status
	}
	return states, nil
}

// hostname 返回实例的主机名（也就是它在 Kubernetes 里的节点名）；查不到时返回空。
func (c *ClusterService) hostname(ctx context.Context, instance string) string {
	snap, err := c.inst.List(ctx)
	if err != nil {
		return ""
	}
	for _, inst := range snap.Instances {
		if inst.Name == instance {
			return inst.Hostname
		}
	}
	return ""
}

// startPlan 让集群进入 phase，从 plan 的第一步开始；plan 不能为空。
func startPlan(cluster *Cluster, phase string, plan []ClusterStep) {
	now := time.Now()
	cluster.Phase, cluster.Error = phase, ""
	cluster.Plan, cluster.StepIndex = plan, 0
	cluster.Step, cluster.StepArgs = plan[0].ID, plan[0].Args
	cluster.PhaseStartedAt, cluster.StepStartedAt = &now, &now
}

// advanceStep 把集群推进到步骤 id。计划里在当前步骤之后有这一步就跳到那里（中间的视为已完成），
// 没有就插在当前步骤后面，保证界面上的清单和实际执行的一致。args 会替换计划里预估的参数。
func advanceStep(cluster *Cluster, id string, args []string) {
	if cluster.Step == id && slices.Equal(cluster.StepArgs, args) {
		return
	}
	next := -1
	for i := cluster.StepIndex + 1; i < len(cluster.Plan); i++ {
		if cluster.Plan[i].ID != id {
			continue
		}
		// 同一个代号出现多次时（两种组件各装一次），优先选参数一致的那一步。
		if next < 0 || slices.Equal(cluster.Plan[i].Args, args) {
			next = i
		}
		if slices.Equal(cluster.Plan[i].Args, args) {
			break
		}
	}
	if next < 0 {
		next = min(cluster.StepIndex+1, len(cluster.Plan))
		plan := append([]ClusterStep{}, cluster.Plan[:next]...)
		plan = append(plan, newStep(id))
		cluster.Plan = append(plan, cluster.Plan[next:]...)
	}
	now := time.Now()
	cluster.Plan[next].Args = args
	cluster.StepIndex = next
	cluster.Step, cluster.StepArgs = id, args
	cluster.StepStartedAt = &now
}

// clearRuntime 清掉只在运行期有意义的状态；这些不写入配置文件，读回来时也不采用。
func clearRuntime(cluster *Cluster) {
	cluster.Phase, cluster.Step, cluster.StepArgs, cluster.Error = "", "", nil, ""
	cluster.Plan, cluster.StepIndex = nil, 0
	cluster.PhaseStartedAt, cluster.StepStartedAt = nil, nil
}

// begin 把集群标记为忙，并登记这次操作要走的步骤；同一个集群同一时间只允许一个操作。
func (c *ClusterService) begin(name, phase string, plan ...ClusterStep) error {
	if err := c.inst.ready(); err != nil {
		return err
	}
	c.mu.Lock()
	cluster, ok := c.clusters[name]
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("cluster %q does not exist", name)
	}
	if cluster.Phase != "" {
		c.mu.Unlock()
		return fmt.Errorf("cluster %q is busy (%s)", name, cluster.Phase)
	}
	startPlan(cluster, phase, plan)
	c.mu.Unlock()
	c.changed()
	return nil
}

// background 在后台执行集群操作，结束时清掉忙状态并记录失败原因。
func (c *ClusterService) background(name string, fn func(ctx context.Context) error) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		err := fn(c.ctx)

		c.mu.Lock()
		if cluster, ok := c.clusters[name]; ok {
			// 失败时留着步骤清单和停下的位置，界面要用来标出是哪一步出的错。
			plan, index := cluster.Plan, cluster.StepIndex
			clearRuntime(cluster)
			if err != nil {
				cluster.Error = err.Error()
				cluster.Plan, cluster.StepIndex = plan, index
			}
		}
		if saveErr := c.saveLocked(); saveErr != nil {
			log.Printf("save clusters: %v", saveErr)
		}
		c.mu.Unlock()
		c.changed()
	}()
}

func (c *ClusterService) get(name string) (Cluster, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cluster, ok := c.clusters[name]
	if !ok {
		return Cluster{}, false
	}
	return copyCluster(cluster), true
}

func (c *ClusterService) update(name string, fn func(*Cluster)) {
	c.mu.Lock()
	if cluster, ok := c.clusters[name]; ok {
		fn(cluster)
	}
	if err := c.saveLocked(); err != nil {
		log.Printf("save clusters: %v", err)
	}
	c.mu.Unlock()
	c.changed()
}

func (c *ClusterService) setStep(name, step string, args ...string) {
	c.mu.Lock()
	if cluster, ok := c.clusters[name]; ok {
		advanceStep(cluster, step, args)
	}
	c.mu.Unlock()
	c.changed()
}

func (c *ClusterService) changed() {
	c.inst.emit(eventClustersChanged, c.List())
}

func (c *ClusterService) snapshotLocked() []Cluster {
	list := make([]Cluster, 0, len(c.clusters))
	for _, cluster := range c.clusters {
		list = append(list, copyCluster(cluster))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

func (c *ClusterService) portOwnerLocked(port int) string {
	for _, cluster := range c.clusters {
		if cluster.APIPort == port {
			return cluster.Name
		}
	}
	return ""
}

func (c *ClusterService) pickAPIPortLocked() int {
	for port := apiPortBase; port < apiPortBase+1000; port++ {
		if c.portOwnerLocked(port) == "" && c.portFree(port) {
			return port
		}
	}
	return apiPortBase
}

func (c *ClusterService) kubeconfigPath(name string) string {
	return filepath.Join(c.kubeconfigDir, name+".yaml")
}

// load 读入保存的集群；文件不存在说明还没有集群。
func (c *ClusterService) load() error {
	data, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var stored []Cluster
	if err := json.Unmarshal(data, &stored); err != nil {
		return fmt.Errorf("parse %s: %w", c.path, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range stored {
		cluster := stored[i]
		if lima.ValidateName(cluster.Name) != nil {
			continue
		}
		if cluster.Workers == nil {
			cluster.Workers = []string{}
		}
		// 运行期状态不应该出现在文件里；即使有也不采信。
		clearRuntime(&cluster)
		c.clusters[cluster.Name] = &cluster
	}
	return nil
}

// saveLocked 把集群列表写回文件：先写临时文件再改名，避免写到一半时留下损坏的文件。
func (c *ClusterService) saveLocked() error {
	list := c.snapshotLocked()
	for i := range list {
		clearRuntime(&list[i])
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return fmt.Errorf("encode clusters: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write clusters: %w", err)
	}
	if err := os.Rename(tmp, c.path); err != nil {
		return fmt.Errorf("replace clusters file: %w", err)
	}
	return nil
}

func validateClusterOptions(opts ClusterOptions) error {
	if err := lima.ValidateName(opts.Name); err != nil {
		return err
	}
	if len(opts.Name) > maxClusterNameLength {
		return fmt.Errorf("cluster name must be at most %d characters", maxClusterNameLength)
	}
	if opts.Workers < 0 || opts.Workers > maxWorkers {
		return fmt.Errorf("worker count must be between 0 and %d", maxWorkers)
	}
	if err := lima.ValidateK8sRelease(opts.Release); err != nil {
		return err
	}
	if opts.APIPort != 0 && (opts.APIPort < 1024 || opts.APIPort > 65535) {
		return fmt.Errorf("invalid API port %d", opts.APIPort)
	}
	for _, size := range []NodeSize{opts.ControlPlane, opts.Worker} {
		if size.CPUs < 0 || size.MemoryGiB < 0 || size.DiskGiB < 0 {
			return errors.New("node size must not be negative")
		}
	}
	if err := opts.Mirrors.Validate(); err != nil {
		return err
	}
	if len(opts.ControlPlaneYAML) > maxTemplateBytes || len(opts.WorkerYAML) > maxTemplateBytes {
		return fmt.Errorf("template must be smaller than %d bytes", maxTemplateBytes)
	}
	return nil
}

// nextWorkerNames 生成 count 个新的工作节点名，序号接在已有的最大序号之后。
func nextWorkerNames(cluster string, existing []string, count int) []string {
	prefix := cluster + workerInfix
	last := 0
	for _, worker := range existing {
		if n, err := strconv.Atoi(strings.TrimPrefix(worker, prefix)); err == nil && n > last {
			last = n
		}
	}
	names := make([]string, count)
	for i := range names {
		names[i] = prefix + strconv.Itoa(last+i+1)
	}
	return names
}

// forEach 并行地对每一项执行 fn，等全部结束后返回汇总的错误。
func forEach(items []string, fn func(item string) error) error {
	errs := make([]error, len(items))
	var wg sync.WaitGroup
	for i, item := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = fn(item)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

func copyCluster(cluster *Cluster) Cluster {
	copied := *cluster
	copied.Workers = append([]string{}, cluster.Workers...)
	copied.StepArgs = append([]string{}, cluster.StepArgs...)
	if cluster.Plan != nil {
		copied.Plan = make([]ClusterStep, len(cluster.Plan))
		for i, step := range cluster.Plan {
			copied.Plan[i] = ClusterStep{ID: step.ID, Args: append([]string{}, step.Args...)}
		}
	}
	if cluster.Pending != nil {
		pending := *cluster.Pending
		copied.Pending = &pending
	}
	if cluster.PhaseStartedAt != nil {
		started := *cluster.PhaseStartedAt
		copied.PhaseStartedAt = &started
	}
	if cluster.StepStartedAt != nil {
		started := *cluster.StepStartedAt
		copied.StepStartedAt = &started
	}
	return copied
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func without(list []string, drop string) []string {
	kept := make([]string, 0, len(list))
	for _, item := range list {
		if item != drop {
			kept = append(kept, item)
		}
	}
	return kept
}

func localPortFree(port int) bool {
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	listener.Close()
	return true
}
