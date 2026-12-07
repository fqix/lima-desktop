package service

import (
	"context"
	"fmt"

	"github.com/fqix/lima-desktop/internal/lima"
)

// Upper bound of one log read; the first read takes only this much from the end too.
const logChunkBytes = 256 * 1024

// Detail returns the details of an instance for the detail page.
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

// Config returns the content of the lima.yaml of an instance.
func (s *InstanceService) Config(ctx context.Context, name string) (string, error) {
	dir, err := s.instanceDir(ctx, name)
	if err != nil {
		return "", err
	}
	return lima.ReadConfig(dir)
}

// Logs lists the log files of an instance.
func (s *InstanceService) Logs(ctx context.Context, name string) ([]lima.LogFile, error) {
	dir, err := s.instanceDir(ctx, name)
	if err != nil {
		return nil, err
	}
	return lima.ListLogs(dir)
}

// ReadLog reads a piece of an instance log. A negative offset starts from the end; passing the
// Offset of the previous call after that follows the log.
func (s *InstanceService) ReadLog(ctx context.Context, name, file string, offset int64) (lima.LogChunk, error) {
	dir, err := s.instanceDir(ctx, name)
	if err != nil {
		return lima.LogChunk{}, err
	}
	return lima.ReadLog(dir, file, offset, logChunkBytes)
}

// instanceDir returns the directory of an instance. The log panel asks once a second, so the
// answer already known from the instance list is preferred, and limactl is only asked when it
// is not known.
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

// rememberDirs replaces the whole directory cache with the latest instance list, which drops
// the instances that were deleted.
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
