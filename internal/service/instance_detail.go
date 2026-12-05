package service

import (
	"context"
	"fmt"

	"github.com/fqix/lima-desktop/internal/lima"
)

// 单次读取日志的上限；首次打开时也只取末尾这么多。
const logChunkBytes = 256 * 1024

// Detail 返回实例的详细信息，供详情页展示。
func (s *InstanceService) Detail(ctx context.Context, name string) (lima.InstanceDetail, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return lima.InstanceDetail{}, err
	}
	defer cancel()
	detail, err := s.client.Detail(ctx, name)
	if err != nil {
		return lima.InstanceDetail{}, err
	}
	s.rememberDir(detail.Name, detail.Dir)
	return detail, nil
}

// Config 返回实例的 lima.yaml 内容。
func (s *InstanceService) Config(ctx context.Context, name string) (string, error) {
	dir, err := s.instanceDir(ctx, name)
	if err != nil {
		return "", err
	}
	return lima.ReadConfig(dir)
}

// Logs 列出实例的日志文件。
func (s *InstanceService) Logs(ctx context.Context, name string) ([]lima.LogFile, error) {
	dir, err := s.instanceDir(ctx, name)
	if err != nil {
		return nil, err
	}
	return lima.ListLogs(dir)
}

// ReadLog 读取实例日志的一段。offset 传负数表示从末尾开始，之后传上一次返回的 Offset 即可持续追踪。
func (s *InstanceService) ReadLog(ctx context.Context, name, file string, offset int64) (lima.LogChunk, error) {
	dir, err := s.instanceDir(ctx, name)
	if err != nil {
		return lima.LogChunk{}, err
	}
	return lima.ReadLog(dir, file, offset, logChunkBytes)
}

// instanceDir 返回实例目录。日志面板每秒都会来问一次，所以优先用实例列表里已经拿到的结果，
// 只有不知道时才去问 limactl。
func (s *InstanceService) instanceDir(ctx context.Context, name string) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	if err := lima.ValidateName(name); err != nil {
		return "", err
	}

	s.mu.Lock()
	dir := s.dirs[name]
	s.mu.Unlock()
	if dir != "" {
		return dir, nil
	}

	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	detail, err := s.client.Detail(ctx, name)
	if err != nil {
		return "", err
	}
	if detail.Dir == "" {
		return "", fmt.Errorf("instance %q has no directory", name)
	}
	s.rememberDir(name, detail.Dir)
	return detail.Dir, nil
}

func (s *InstanceService) rememberDir(name, dir string) {
	if name == "" || dir == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirs[name] = dir
}

// rememberDirs 用最新的实例列表整体替换目录缓存，已经删除的实例随之清掉。
func (s *InstanceService) rememberDirs(instances []lima.Instance) {
	dirs := make(map[string]string, len(instances))
	for _, inst := range instances {
		if inst.Dir != "" {
			dirs[inst.Name] = inst.Dir
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirs = dirs
}
