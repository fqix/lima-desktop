package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/fqix/lima-desktop/internal/lima"
)

// 推送给前端的事件名。
const (
	eventInstancesChanged = "instances:changed"
	eventInstanceProgress = "instance:progress"
)

// 实例上正在进行的操作，取值会原样给到前端。
const (
	opStarting   = "starting"
	opStopping   = "stopping"
	opRestarting = "restarting"
	opDeleting   = "deleting"
)

const (
	// 事件流之外的兜底轮询间隔，用来发现事件没有覆盖到的变化。
	pollInterval = 5 * time.Second
	// 启动时事件很密集，合并这段时间内的刷新请求。
	refreshDebounce = 300 * time.Millisecond
	listTimeout     = 30 * time.Second
	// 首次启动要下载镜像并跑 provision 脚本，给足时间；比 limactl 自己的超时多留一点余量。
	startTimeout = lima.StartTimeout + 2*time.Minute
	opTimeout    = 5 * time.Minute

	// 应用退出时等内嵌终端结束的最长时间。
	terminalCloseTimeout = 3 * time.Second

	watchBackoffMin = time.Second
	watchBackoffMax = 30 * time.Second
)

func init() {
	// 注册事件的数据类型，binding 生成器据此为前端生成带类型的事件定义。
	application.RegisterEvent[Snapshot](eventInstancesChanged)
	application.RegisterEvent[Progress](eventInstanceProgress)
}

// Snapshot 是某一时刻的实例全貌。
type Snapshot struct {
	Instances []lima.Instance `json:"instances"`
	// Operations 记录正在执行操作的实例：实例名 -> 操作（starting / stopping / restarting / deleting）。
	Operations map[string]string `json:"operations"`
	// Progress 是正在执行操作的实例最近一次的启动进展：实例名 -> 进展。
	// 有些步骤（安装软件、拉取镜像）一停就是几分钟，其间没有新的事件，所以这里一直留到操作结束。
	Progress map[string]Progress `json:"progress"`
}

// Progress 是实例启动过程中的一步进展。
type Progress struct {
	Instance    string `json:"instance"`
	Step        int    `json:"step"`
	Total       int    `json:"total"`
	Description string `json:"description"`
	Done        bool   `json:"done"`
}

// Info 描述 limactl 的可用情况。
type Info struct {
	Available bool   `json:"available"`
	Binary    string `json:"binary"`
	Version   string `json:"version"`
	Error     string `json:"error"`
	// Platform 是应用运行的平台，形如 "darwin/arm64"；界面据此给出对应系统的安装方法。
	Platform string `json:"platform"`
	// Download 是找不到 limactl 时应用可以代为下载的 Lima；当前平台没有可下载的版本时为 nil。
	Download *LimaDownload `json:"download"`
	// Installing 表示 Lima 正在下载或安装，进度通过事件推送。
	Installing bool `json:"installing"`
}

// InstanceService 向前端提供实例的查询、起停删，以及状态变化的实时推送。
type InstanceService struct {
	// client 在找到 limactl 之前是 nil。它可能在运行中途由 InstallLima 设置，
	// 所以要在持有 mu 时读写；ready 返回 nil 之后可以直接使用。
	client  *lima.Client
	initErr error
	emit    func(name string, data any)

	// 下面几项在 ServiceStartup 里确定，之后不再改变。
	// baseCtx 的生命周期与应用一致，后台循环和下载都从它派生。
	baseCtx context.Context
	// limaDir 是应用自己下载的 Lima 存放的目录。
	limaDir string
	// release 是可供下载的 Lima；releaseErr 非空表示用户指定的发布信息有问题，此时不提供下载。
	release    lima.Release
	releaseErr error
	// ignoreSystemLima 为 true 时不使用系统里安装的 limactl。
	ignoreSystemLima bool
	// openTerminal 在系统终端里执行命令；测试里会替换掉。
	openTerminal func(argv []string) error
	// memberOf 返回实例所属的 Kubernetes 集群名，不属于任何集群时返回空。
	// 实例服务本身不知道集群的存在，由 ClusterService 在创建时接上。
	memberOf func(instance string) string

	cancel    context.CancelFunc
	wg        sync.WaitGroup
	refreshCh chan struct{}

	mu         sync.Mutex
	operations map[string]string
	// progress 是各实例最近一次的启动进展，操作结束时清掉。
	progress map[string]Progress
	// installCancel 在下载 Lima 期间非空，调用它可以取消下载。
	installCancel context.CancelFunc
	// closed 在应用开始退出后为 true，此后不再启动后台循环。
	closed   bool
	lastSent []byte
	// dirs 缓存实例名 -> 实例目录，随实例列表刷新。
	dirs map[string]string

	terms terminals
}

// NewInstanceService 创建服务；limactl 的查找推迟到 ServiceStartup。
func NewInstanceService() *InstanceService {
	return &InstanceService{
		emit: func(name string, data any) {
			application.Get().Event.Emit(name, data)
		},
		openTerminal: launchTerminal,
		memberOf:     func(string) string { return "" },
		baseCtx:      context.Background(),
		release:      lima.DefaultRelease,
		refreshCh:    make(chan struct{}, 1),
		operations:   map[string]string{},
		progress:     map[string]Progress{},
		dirs:         map[string]string{},
		terms:        terminals{sessions: map[string]*terminalSession{}},
	}
}

// ServiceStartup 在应用启动时由 Wails 调用。
// 找不到 limactl 不算启动失败：界面仍然打开，并通过 Info 告诉用户原因。
func (s *InstanceService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.baseCtx = ctx
	s.configureLima()
	client, err := s.findClient()
	if err != nil {
		s.initErr = err
		log.Printf("limactl unavailable: %v", err)
		return nil
	}
	s.startLoops(ctx, client)
	return nil
}

// ServiceShutdown 在应用退出时由 Wails 调用，结束事件流子进程和后台循环。
func (s *InstanceService) ServiceShutdown() error {
	s.mu.Lock()
	s.closed = true
	cancel, installCancel := s.cancel, s.installCancel
	s.mu.Unlock()
	if installCancel != nil {
		installCancel()
	}
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()

	// 内嵌终端里的 shell 也要结束，否则会留下孤儿进程。
	ctx, cancel := context.WithTimeout(context.Background(), terminalCloseTimeout)
	defer cancel()
	s.terms.closeAll(ctx)
	return nil
}

func (s *InstanceService) startLoops(ctx context.Context, client *lima.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startLoopsLocked(ctx, client)
}

// startLoopsLocked 要在持有 mu 时调用。
func (s *InstanceService) startLoopsLocked(ctx context.Context, client *lima.Client) {
	s.client = client
	ctx, s.cancel = context.WithCancel(ctx)
	s.wg.Add(2)
	go func() {
		defer s.wg.Done()
		s.watchLoop(ctx)
	}()
	go func() {
		defer s.wg.Done()
		s.refreshLoop(ctx)
	}()
}

// Info 返回 limactl 的路径和版本；不可用时带上原因。
func (s *InstanceService) Info(ctx context.Context) Info {
	s.mu.Lock()
	client, initErr, installing := s.client, s.initErr, s.installCancel != nil
	s.mu.Unlock()

	info := Info{Platform: runtime.GOOS + "/" + runtime.GOARCH}
	if client == nil {
		info.Error = errString(initErr)
		info.Download = s.limaDownload()
		info.Installing = installing
		if s.releaseErr != nil {
			info.Error = fmt.Sprintf("%s; %v", info.Error, s.releaseErr)
		}
		return info
	}
	info.Binary = client.Binary()
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	version, err := client.Version(ctx)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Available = true
	info.Version = version
	return info
}

// List 返回当前的实例快照。
func (s *InstanceService) List(ctx context.Context) (Snapshot, error) {
	if err := s.ready(); err != nil {
		return Snapshot{}, err
	}
	return s.snapshot(ctx)
}

// Start 启动实例，阻塞到 limactl 返回。
func (s *InstanceService) Start(ctx context.Context, name string) error {
	return s.runOperation(ctx, name, opStarting, startTimeout, func(ctx context.Context) error {
		return s.client.Start(ctx, name)
	})
}

// Stop 停止实例。
func (s *InstanceService) Stop(ctx context.Context, name string, force bool) error {
	return s.runOperation(ctx, name, opStopping, opTimeout, func(ctx context.Context) error {
		return s.client.Stop(ctx, name, force)
	})
}

// Restart 重启实例。
func (s *InstanceService) Restart(ctx context.Context, name string) error {
	return s.runOperation(ctx, name, opRestarting, startTimeout, func(ctx context.Context) error {
		return s.client.Restart(ctx, name)
	})
}

// Delete 删除实例及其磁盘，不可恢复；调用方负责事先向用户确认。
func (s *InstanceService) Delete(ctx context.Context, name string, force bool) error {
	return s.runOperation(ctx, name, opDeleting, opTimeout, func(ctx context.Context) error {
		return s.client.Delete(ctx, name, force)
	})
}

// runOperation 保证同一个实例同一时间只有一个操作，并在操作前后把最新状态推给前端。
func (s *InstanceService) runOperation(ctx context.Context, name, op string, timeout time.Duration, fn func(context.Context) error) error {
	if err := s.ready(); err != nil {
		return err
	}
	if err := lima.ValidateName(name); err != nil {
		return err
	}
	if err := s.beginOperation(name, op); err != nil {
		return err
	}
	s.requestRefresh()
	defer func() {
		s.endOperation(name)
		s.requestRefresh()
	}()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return fn(ctx)
}

func (s *InstanceService) beginOperation(name, op string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, busy := s.operations[name]; busy {
		return fmt.Errorf("instance %q is busy (%s)", name, current)
	}
	s.operations[name] = op
	// 上一次操作留下的进展和这一次无关。
	delete(s.progress, name)
	return nil
}

func (s *InstanceService) endOperation(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.operations, name)
	delete(s.progress, name)
}

func (s *InstanceService) ready() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		if s.initErr != nil {
			return s.initErr
		}
		return errors.New("instance service is not started")
	}
	return nil
}

func (s *InstanceService) snapshot(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	instances, err := s.client.List(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	s.rememberDirs(instances)

	s.mu.Lock()
	defer s.mu.Unlock()
	operations := make(map[string]string, len(s.operations))
	progress := make(map[string]Progress, len(s.operations))
	for name, op := range s.operations {
		operations[name] = op
		if p, ok := s.progress[name]; ok {
			progress[name] = p
		}
	}
	return Snapshot{Instances: instances, Operations: operations, Progress: progress}, nil
}

// requestRefresh 请求后台循环重新拉取实例列表；已有待处理的请求时不重复排队。
func (s *InstanceService) requestRefresh() {
	select {
	case s.refreshCh <- struct{}{}:
	default:
	}
}

// refreshLoop 在收到刷新请求或轮询到点时拉取实例列表，有变化才推送。
func (s *InstanceService) refreshLoop(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	s.refresh(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.refreshCh:
			// 等一小段时间，把紧随其后的请求合并成一次刷新。
			select {
			case <-ctx.Done():
				return
			case <-time.After(refreshDebounce):
			}
			select {
			case <-s.refreshCh:
			default:
			}
		}
		s.refresh(ctx)
	}
}

func (s *InstanceService) refresh(ctx context.Context) {
	snap, err := s.snapshot(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("refresh instances: %v", err)
		}
		return
	}
	data, err := json.Marshal(snap)
	if err != nil {
		log.Printf("marshal snapshot: %v", err)
		return
	}

	s.mu.Lock()
	changed := !bytes.Equal(data, s.lastSent)
	if changed {
		s.lastSent = data
	}
	s.mu.Unlock()

	if changed {
		s.emit(eventInstancesChanged, snap)
	}
}

// watchLoop 维持 `limactl watch` 事件流，进程异常退出时按退避间隔重连。
func (s *InstanceService) watchLoop(ctx context.Context) {
	backoff := watchBackoffMin
	for {
		started := time.Now()
		err := s.client.Watch(ctx, s.handleEvent)
		if ctx.Err() != nil {
			return
		}
		// 稳定运行过一段时间说明不是持续性故障，退避间隔归位。
		if time.Since(started) > watchBackoffMax {
			backoff = watchBackoffMin
		}
		log.Printf("limactl watch exited: %v; retrying in %s", err, backoff)

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, watchBackoffMax)
	}
}

func (s *InstanceService) handleEvent(ev lima.Event) {
	if p := ev.Event.Status.RequirementProgress; p != nil {
		progress := Progress{
			Instance:    ev.Instance,
			Step:        p.Step,
			Total:       p.Total,
			Description: p.Description,
			Done:        p.Done,
		}
		s.mu.Lock()
		// 只记正在由本应用操作的实例；别处（命令行）启动的实例没有"操作结束"来清理它。
		if _, busy := s.operations[ev.Instance]; busy {
			s.progress[ev.Instance] = progress
		}
		s.mu.Unlock()
		s.emit(eventInstanceProgress, progress)
	}
	s.requestRefresh()
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
