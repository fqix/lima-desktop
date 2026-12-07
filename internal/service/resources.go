package service

import (
	"context"

	"github.com/fqix/lima-desktop/internal/lima"
)

// Diagnostics gathers the output of `limactl info` and of the sudoers commands for the
// diagnostics page.
type Diagnostics struct {
	// Info is the raw JSON of `limactl info`.
	Info string `json:"info"`
	// Sudoers is the content that belongs in /etc/sudoers.d/lima; it is empty when generating it
	// failed, with the reason in SudoersError.
	Sudoers      string `json:"sudoers"`
	SudoersError string `json:"sudoersError"`
	// SudoersCheck is the output of `limactl sudoers --check`; SudoersOK means the check passed.
	SudoersCheck string `json:"sudoersCheck"`
	SudoersOK    bool   `json:"sudoersOK"`
}

// Disks returns the standalone disks that Lima manages.
func (s *InstanceService) Disks(ctx context.Context) ([]lima.Disk, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return s.client.Disks(ctx)
}

// DiskCreate creates a disk.
func (s *InstanceService) DiskCreate(ctx context.Context, name, size, format string) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskCreate(ctx, name, size, format)
}

// DiskResize changes the size of a disk.
func (s *InstanceService) DiskResize(ctx context.Context, name, size string) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskResize(ctx, name, size)
}

// DiskDelete deletes a disk, which cannot be undone; the caller is responsible for asking the
// user first.
func (s *InstanceService) DiskDelete(ctx context.Context, name string, force bool) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskDelete(ctx, name, force)
}

// DiskUnlock removes a stale in-use lock from a disk.
func (s *InstanceService) DiskUnlock(ctx context.Context, name string) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskUnlock(ctx, name)
}

// DiskImport imports an existing disk image file as a Lima disk.
func (s *InstanceService) DiskImport(ctx context.Context, name, file string) error {
	ctx, cancel, err := s.withClient(ctx, startTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.DiskImport(ctx, name, file)
}

// Networks returns the networks defined in Lima.
func (s *InstanceService) Networks(ctx context.Context) ([]lima.Network, error) {
	ctx, cancel, err := s.withClient(ctx, listTimeout)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return s.client.Networks(ctx)
}

// NetworkCreate creates a network.
func (s *InstanceService) NetworkCreate(ctx context.Context, opts lima.NetworkOptions) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.NetworkCreate(ctx, opts)
}

// NetworkDelete deletes a network; the caller is responsible for asking the user first.
func (s *InstanceService) NetworkDelete(ctx context.Context, name string) error {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	return s.client.NetworkDelete(ctx, name)
}

// Prune removes objects that are no longer needed, such as the download cache, and returns the
// output of limactl.
func (s *InstanceService) Prune(ctx context.Context, keepReferred bool) (string, error) {
	ctx, cancel, err := s.withClient(ctx, opTimeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	return s.client.Prune(ctx, keepReferred)
}

// Diagnostics collects the diagnostic information. The sudoers commands fail quite commonly
// (for example without socket_vmnet installed), so the reason is only recorded in the result
// and does not fail the whole call.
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
