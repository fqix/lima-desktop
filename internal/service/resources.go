package service

import (
	"context"

	"github.com/fqix/lima-desktop/internal/lima"
)

// Diagnostics 汇总 `limactl info` 和 sudoers 相关的输出，供诊断页展示。
type Diagnostics struct {
	// Info 是 `limactl info` 的原始 JSON。
	Info string `json:"info"`
	// Sudoers 是应写入 /etc/sudoers.d/lima 的内容；生成失败时为空，原因在 SudoersError。
	Sudoers      string `json:"sudoers"`
	SudoersError string `json:"sudoersError"`
	// SudoersCheck 是 `limactl sudoers --check` 的输出；SudoersOK 表示检查通过。
	SudoersCheck string `json:"sudoersCheck"`
	SudoersOK    bool   `json:"sudoersOK"`
}

// Disks 返回 Lima 管理的独立磁盘。
func (s *InstanceService) Disks(ctx context.Context) ([]lima.Disk, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return s.client.Disks(ctx)
}

// DiskCreate 新建磁盘。
func (s *InstanceService) DiskCreate(ctx context.Context, name, size, format string) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskCreate(ctx, name, size, format)
}

// DiskResize 调整磁盘容量。
func (s *InstanceService) DiskResize(ctx context.Context, name, size string) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskResize(ctx, name, size)
}

// DiskDelete 删除磁盘，不可恢复；调用方负责事先向用户确认。
func (s *InstanceService) DiskDelete(ctx context.Context, name string, force bool) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskDelete(ctx, name, force)
}

// DiskUnlock 解除磁盘上残留的占用锁。
func (s *InstanceService) DiskUnlock(ctx context.Context, name string) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskUnlock(ctx, name)
}

// DiskImport 把已有的磁盘镜像文件导入为 Lima 磁盘。
func (s *InstanceService) DiskImport(ctx context.Context, name, file string) error {
	ctx, cancel, err := s.withClient(ctx, startTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskImport(ctx, name, file)
}

// Networks 返回 Lima 的网络定义。
func (s *InstanceService) Networks(ctx context.Context) ([]lima.Network, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return s.client.Networks(ctx)
}

// NetworkCreate 新建网络。
func (s *InstanceService) NetworkCreate(ctx context.Context, opts lima.NetworkOptions) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.NetworkCreate(ctx, opts)
}

// NetworkDelete 删除网络；调用方负责事先向用户确认。
func (s *InstanceService) NetworkDelete(ctx context.Context, name string) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.NetworkDelete(ctx, name)
}

// Prune 清理下载缓存等不再需要的对象，返回 limactl 的输出。
func (s *InstanceService) Prune(ctx context.Context, keepReferred bool) (string, error) {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.Prune(ctx, keepReferred)
}

// Diagnostics 收集诊断信息。sudoers 相关命令失败属于常见情况（例如没装 socket_vmnet），
// 所以只把原因记在结果里，不让整个调用失败。
func (s *InstanceService) Diagnostics(ctx context.Context) (Diagnostics, error) {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return Diagnostics{}, err
	}
	defer cancel()

	info, err := s.client.InfoJSON(ctx)
	if err != nil {
		return Diagnostics{}, err
	}
	d := Diagnostics{Info: info}

	if d.Sudoers, err = s.client.Sudoers(ctx); err != nil {
		d.SudoersError = err.Error()
	}
	check, err := s.client.SudoersCheck(ctx)
	d.SudoersCheck = check
	d.SudoersOK = err == nil
	if err != nil && check == "" {
		d.SudoersCheck = err.Error()
	}
	return d, nil
}
