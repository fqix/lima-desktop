package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
)

// 第一期之外的实例操作，取值同样会原样给到前端。
const (
	opCreating     = "creating"
	opCloning      = "cloning"
	opRenaming     = "renaming"
	opResetting    = "resetting"
	opEditing      = "editing"
	opUpdating     = "updating"
	opSnapshotting = "snapshotting"
)

// ValidateResult 是模板校验的结果；不合法时 Output 里是 limactl 给出的原因。
type ValidateResult struct {
	OK     bool   `json:"ok"`
	Output string `json:"output"`
}

// CopyRequest 描述一次宿主机与实例之间的文件拷贝。
type CopyRequest struct {
	Instance string `json:"instance"`
	// Upload 为 true 表示从宿主机拷进实例，否则从实例拷到宿主机。
	Upload bool `json:"upload"`
	// HostPaths 是宿主机上的路径：上传时可以有多个来源，下载时只取第一个作为目标。
	HostPaths []string `json:"hostPaths"`
	GuestPath string   `json:"guestPath"`
	Recursive bool     `json:"recursive"`
}

// CreateDefaults 返回新建向导需要的模板列表、可用驱动和默认规格。
func (s *InstanceService) CreateDefaults(ctx context.Context) (lima.CreateDefaults, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return lima.CreateDefaults{}, err
	}
	defer cancel()
	return s.client.CreateDefaults(ctx)
}

// TemplateYAML 返回内置模板的内容，供向导里查看或作为自定义模板的起点。
func (s *InstanceService) TemplateYAML(ctx context.Context, name string) (string, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.TemplateYAML(ctx, name)
}

// ValidateTemplate 在真正创建之前让 limactl 检查模板和参数。
func (s *InstanceService) ValidateTemplate(ctx context.Context, opts lima.CreateOptions) (ValidateResult, error) {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return ValidateResult{}, err
	}
	defer cancel()
	out, err := s.client.Validate(ctx, opts)
	if err != nil {
		return ValidateResult{Output: err.Error()}, nil
	}
	return ValidateResult{OK: true, Output: out}, nil
}

// Create 新建实例；start 为 true 时创建完接着启动。
func (s *InstanceService) Create(ctx context.Context, opts lima.CreateOptions, start bool) error {
	if err := s.requireUnreserved(opts.Name); err != nil {
		return err
	}
	return s.create(ctx, opts, start)
}

// create 是不检查"名字是否留给了集群"的 Create，集群服务创建自己的节点时用。
func (s *InstanceService) create(ctx context.Context, opts lima.CreateOptions, start bool) error {
	return s.runOperation(ctx, opts.Name, opCreating, startTimeout, func(ctx context.Context) error {
		if err := s.client.Create(ctx, opts); err != nil {
			return err
		}
		if !start {
			return nil
		}
		s.setOperation(opts.Name, opStarting)
		s.requestRefresh()
		return s.client.Start(ctx, opts.Name)
	})
}

// Clone 把实例 name 复制成 newName。复制期间两个名字都被占用。
func (s *InstanceService) Clone(ctx context.Context, name, newName string) error {
	if err := s.requireUnreserved(newName); err != nil {
		return err
	}
	return s.runOperation(ctx, name, opCloning, startTimeout, func(ctx context.Context) error {
		return s.runOperation(ctx, newName, opCreating, startTimeout, func(ctx context.Context) error {
			return s.client.Clone(ctx, name, newName)
		})
	})
}

// Rename 重命名实例。集群按名字记录自己的节点，节点改名后集群就找不到它了，所以集群节点不允许重命名。
func (s *InstanceService) Rename(ctx context.Context, name, newName string) error {
	if cluster := s.memberOf(name); cluster != "" {
		return fmt.Errorf("instance %q is a node of cluster %q and cannot be renamed", name, cluster)
	}
	if err := s.requireUnreserved(newName); err != nil {
		return err
	}
	return s.runOperation(ctx, name, opRenaming, opTimeout, func(ctx context.Context) error {
		return s.client.Rename(ctx, name, newName)
	})
}

// FactoryReset 把实例恢复到刚创建时的状态，不可恢复；调用方负责事先向用户确认。
func (s *InstanceService) FactoryReset(ctx context.Context, name string) error {
	return s.runOperation(ctx, name, opResetting, opTimeout, func(ctx context.Context) error {
		return s.client.FactoryReset(ctx, name)
	})
}

// SetProtected 设置实例是否受保护（受保护的实例不能被删除）。
func (s *InstanceService) SetProtected(ctx context.Context, name string, protected bool) error {
	return s.runOperation(ctx, name, opUpdating, opTimeout, func(ctx context.Context) error {
		return s.client.Protect(ctx, name, protected)
	})
}

// SetAutostart 设置实例是否随系统登录自动启动。
func (s *InstanceService) SetAutostart(ctx context.Context, name string, enabled bool) error {
	return s.runOperation(ctx, name, opUpdating, opTimeout, func(ctx context.Context) error {
		return s.client.Autostart(ctx, name, enabled)
	})
}

// Edit 修改实例的规格与挂载。
func (s *InstanceService) Edit(ctx context.Context, name string, tuning lima.Tuning) error {
	return s.runOperation(ctx, name, opEditing, opTimeout, func(ctx context.Context) error {
		return s.client.Edit(ctx, name, tuning)
	})
}

// SnapshotList 返回实例的快照列表（limactl 的表格输出）。
func (s *InstanceService) SnapshotList(ctx context.Context, name string) (string, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.SnapshotList(ctx, name)
}

// SnapshotTags 返回实例已有的快照名。
func (s *InstanceService) SnapshotTags(ctx context.Context, name string) ([]string, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return nil, err
	}
	defer cancel()
	tags, err := s.client.SnapshotTags(ctx, name)
	if err != nil {
		return nil, err
	}
	if tags == nil {
		tags = []string{}
	}
	return tags, nil
}

// Snapshot 对实例的快照执行 create / apply / delete。
func (s *InstanceService) Snapshot(ctx context.Context, name, action, tag string) error {
	return s.runOperation(ctx, name, opSnapshotting, startTimeout, func(ctx context.Context) error {
		return s.client.Snapshot(ctx, action, name, tag)
	})
}

// Tunnel 建立到实例网络的 SOCKS 隧道，返回 limactl 给出的使用说明。
func (s *InstanceService) Tunnel(ctx context.Context, name string) (string, error) {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.Tunnel(ctx, name)
}

// Screenshot 截取实例显示器的画面，返回可直接用于 <img> 的 data URL。
func (s *InstanceService) Screenshot(ctx context.Context, name string) (string, error) {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()

	dir, err := os.MkdirTemp("", "lima-screenshot-*")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, "screenshot.png")
	if err := s.client.Screenshot(ctx, name, path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read screenshot: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), nil
}

// Copy 在宿主机和实例之间拷贝文件，返回 limactl 的输出。
func (s *InstanceService) Copy(ctx context.Context, req CopyRequest) (string, error) {
	sources, target, err := copyArgs(req)
	if err != nil {
		return "", err
	}
	ctx, cancel, err := s.withClient(ctx, startTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.Copy(ctx, sources, target, req.Recursive)
}

// OpenShell 在系统终端里打开实例的交互式 shell。
func (s *InstanceService) OpenShell(name string) error {
	if err := s.ready(); err != nil {
		return err
	}
	argv, err := s.client.ShellCommand(name)
	if err != nil {
		return err
	}
	return s.openTerminal(argv)
}

func copyArgs(req CopyRequest) (sources []string, target string, err error) {
	if err := lima.ValidateName(req.Instance); err != nil {
		return nil, "", err
	}
	if req.GuestPath == "" {
		return nil, "", errors.New("guest path must not be empty")
	}
	if len(req.HostPaths) == 0 {
		return nil, "", errors.New("host path must not be empty")
	}
	for _, path := range req.HostPaths {
		if !filepath.IsAbs(path) {
			return nil, "", fmt.Errorf("host path %q must be absolute", path)
		}
	}
	guest := req.Instance + ":" + req.GuestPath
	if req.Upload {
		return req.HostPaths, guest, nil
	}
	return []string{guest}, req.HostPaths[0], nil
}

// requireUnreserved 拒绝使用已经登记为某个集群节点的名字，即使对应的虚拟机现在并不存在。
// 集群按名字认自己的节点，并且会把名下的实例整个删掉，所以这样的名字只能由集群自己来创建。
func (s *InstanceService) requireUnreserved(name string) error {
	if cluster := s.memberOf(name); cluster != "" {
		return fmt.Errorf("the name %q belongs to a node of cluster %q; choose another name", name, cluster)
	}
	return nil
}

// withClient 检查 limactl 可用，并给一次性调用套上超时。
func (s *InstanceService) withClient(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc, error) {
	if err := s.ready(); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	return ctx, cancel, nil
}

// setOperation 在一个进行中的操作内部切换展示给前端的阶段（例如创建完成后转为启动）。
func (s *InstanceService) setOperation(name, op string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.operations[name] = op
}
