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

// The instance operations beyond the first milestone; these values go to the frontend as they
// are too.
const (
	opCreating     = "creating"
	opCloning      = "cloning"
	opRenaming     = "renaming"
	opResetting    = "resetting"
	opEditing      = "editing"
	opUpdating     = "updating"
	opSnapshotting = "snapshotting"
)

// ValidateResult is the result of validating a template; when it is not valid, Output holds
// the reason limactl gave.
type ValidateResult struct {
	OK     bool   `json:"ok"`
	Output string `json:"output"`
}

// CopyRequest describes one copy of files between the host and an instance.
type CopyRequest struct {
	Instance string `json:"instance"`
	// Upload set to true copies from the host into the instance, otherwise from the instance to
	// the host.
	Upload bool `json:"upload"`
	// HostPaths are paths on the host: an upload can have several sources, a download only takes
	// the first one as its target.
	HostPaths []string `json:"hostPaths"`
	GuestPath string   `json:"guestPath"`
	Recursive bool     `json:"recursive"`
}

// CreateDefaults returns the template list, the available drivers and the default sizes that
// the create wizard needs.
func (s *InstanceService) CreateDefaults(ctx context.Context) (lima.CreateDefaults, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return lima.CreateDefaults{}, err
	}
	defer cancel()
	return s.client.CreateDefaults(ctx)
}

// TemplateYAML returns the content of a built-in template, for the wizard to show or to start
// a custom template from.
func (s *InstanceService) TemplateYAML(ctx context.Context, name string) (string, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.TemplateYAML(ctx, name)
}

// ValidateTemplate has limactl check the template and the settings before anything is created.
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

// Create creates an instance; with start it is started right after.
func (s *InstanceService) Create(ctx context.Context, opts lima.CreateOptions, start bool) error {
	if err := s.requireUnreserved(opts.Name); err != nil {
		return err
	}
	return s.create(ctx, opts, start)
}

// create is Create without the check that the name is reserved for a cluster; the cluster
// service uses it to create its own nodes.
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

// Clone copies the instance name into newName. Both names are busy while it runs.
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

// Rename renames the instance. A cluster records its nodes by name and would lose a node that
// is renamed, so the nodes of a cluster cannot be renamed.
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

// FactoryReset returns the instance to the state it was created in, which cannot be undone;
// the caller is responsible for asking the user first.
func (s *InstanceService) FactoryReset(ctx context.Context, name string) error {
	return s.runOperation(ctx, name, opResetting, opTimeout, func(ctx context.Context) error {
		return s.client.FactoryReset(ctx, name)
	})
}

// SetProtected sets whether the instance is protected (a protected instance cannot be
// deleted).
func (s *InstanceService) SetProtected(ctx context.Context, name string, protected bool) error {
	return s.runOperation(ctx, name, opUpdating, opTimeout, func(ctx context.Context) error {
		return s.client.Protect(ctx, name, protected)
	})
}

// SetAutostart sets whether the instance starts when the user logs in.
func (s *InstanceService) SetAutostart(ctx context.Context, name string, enabled bool) error {
	return s.runOperation(ctx, name, opUpdating, opTimeout, func(ctx context.Context) error {
		return s.client.Autostart(ctx, name, enabled)
	})
}

// Edit changes the size and mounts of the instance.
func (s *InstanceService) Edit(ctx context.Context, name string, tuning lima.Tuning) error {
	return s.runOperation(ctx, name, opEditing, opTimeout, func(ctx context.Context) error {
		return s.client.Edit(ctx, name, tuning)
	})
}

// SnapshotList returns the snapshot list of the instance (the table limactl prints).
func (s *InstanceService) SnapshotList(ctx context.Context, name string) (string, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.SnapshotList(ctx, name)
}

// SnapshotTags returns the names of the snapshots the instance has.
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

// Snapshot runs create, apply or delete on a snapshot of the instance.
func (s *InstanceService) Snapshot(ctx context.Context, name, action, tag string) error {
	return s.runOperation(ctx, name, opSnapshotting, startTimeout, func(ctx context.Context) error {
		return s.client.Snapshot(ctx, action, name, tag)
	})
}

// Tunnel opens a SOCKS tunnel into the network of the instance and returns the instructions
// limactl prints.
func (s *InstanceService) Tunnel(ctx context.Context, name string) (string, error) {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.Tunnel(ctx, name)
}

// Screenshot captures what the display of the instance shows and returns a data URL that can
// be used in an <img> directly.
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

// Copy copies files between the host and an instance and returns the output of limactl.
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

// OpenShell opens an interactive shell of the instance in the system terminal.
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

// requireUnreserved refuses a name that is registered as a node of some cluster, even when no
// VM of that name exists right now. A cluster recognises its nodes by name and deletes the
// instances under those names outright, so only the cluster itself may create them.
func (s *InstanceService) requireUnreserved(name string) error {
	if cluster := s.memberOf(name); cluster != "" {
		return fmt.Errorf("the name %q belongs to a node of cluster %q; choose another name", name, cluster)
	}
	return nil
}

// withClient checks that limactl is available and puts a timeout on a one-off call.
func (s *InstanceService) withClient(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc, error) {
	if err := s.ready(); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	return ctx, cancel, nil
}

// setOperation changes the phase shown to the frontend within an operation in progress (for
// example from creating to starting).
func (s *InstanceService) setOperation(name, op string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.operations[name] = op
}
