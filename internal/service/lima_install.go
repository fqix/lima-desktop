package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/fqix/lima-desktop/internal/lima"
)

const eventLimaInstall = "lima:install"

const (
	// envLimaRelease points to a JSON file that replaces the Lima download information built into
	// the app (a lima.Release as JSON): the download address can be changed to a mirror, or another
	// Lima version can be used. The checksums come from that file as well.
	envLimaRelease = "LIMA_DESKTOP_LIMA_RELEASE"
	// envIgnoreSystemLima, when not empty, means a limactl installed on the system is not used,
	// only the copy the app downloaded itself.
	envIgnoreSystemLima = "LIMA_DESKTOP_IGNORE_SYSTEM_LIMA"
)

// Phases of the download progress events. The first two are lima.InstallDownloading /
// InstallExtracting; the rest are final states.
const (
	installDone      = "done"
	installFailed    = "failed"
	installCancelled = "cancelled"
)

// Minimum interval between progress pushes during a download, so that events do not flood.
const installProgressInterval = 100 * time.Millisecond

func init() {
	application.RegisterEvent[LimaInstallProgress](eventLimaInstall)
}

// LimaDownload describes the Lima that the app can download for the user.
type LimaDownload struct {
	Version string `json:"version"`
	// Size is the size of the archive in bytes; 0 when unknown.
	Size int64 `json:"size"`
	// URL is the address of the archive. The UI shows it when the download fails, so that it can
	// be downloaded by hand.
	URL string `json:"url"`
	// Dir is the directory the download is kept in.
	Dir string `json:"dir"`
}

// LimaInstallProgress is one progress report while Lima is downloaded and installed.
type LimaInstallProgress struct {
	// Phase is downloading or extracting, or one of the final states done, failed and cancelled.
	Phase string `json:"phase"`
	// Done and Total are the downloaded and the total bytes; a Total of 0 means the size is
	// unknown.
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
	// Error is only set with failed.
	Error string `json:"error"`
}

// configureLima determines the download directory and reads the Lima-related settings from the
// environment.
func (s *InstanceService) configureLima() {
	dir, err := limaInstallDir(runtime.GOOS)
	if err != nil {
		log.Printf("locate the directory for the downloaded Lima: %v", err)
	}
	s.limaDir = dir
	s.ignoreSystemLima = os.Getenv(envIgnoreSystemLima) != ""
	if path := os.Getenv(envLimaRelease); path != "" {
		release, err := loadRelease(path)
		if err != nil {
			s.releaseErr = fmt.Errorf("%s: %w", envLimaRelease, err)
			log.Print(s.releaseErr)
			return
		}
		s.release = release
	}
}

// limaInstallDir returns the directory the Lima downloaded by the app is kept in. It holds
// executables and not configuration, so it goes where each system keeps application data:
// ~/Library/Application Support on macOS, the XDG data directory on Linux, and LocalAppData,
// which does not roam with the account, on Windows.
func limaInstallDir(goos string) (string, error) {
	var base string
	switch goos {
	case "darwin":
		// Same as os.UserConfigDir, handled by the fallback below.
	case "windows":
		base = os.Getenv("LocalAppData")
	default:
		base = os.Getenv("XDG_DATA_HOME")
		// The XDG specification says a relative path is invalid; treat it as not set.
		if !filepath.IsAbs(base) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			base = filepath.Join(home, ".local", "share")
		}
	}
	if base == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		base = dir
	}
	return filepath.Join(base, "lima-desktop", "lima"), nil
}

func loadRelease(path string) (lima.Release, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return lima.Release{}, err
	}
	var release lima.Release
	if err := json.Unmarshal(data, &release); err != nil {
		return lima.Release{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := release.Validate(); err != nil {
		return lima.Release{}, fmt.Errorf("%s: %w", path, err)
	}
	return release, nil
}

// findClient looks for limactl: one installed on the system first, then the one the app
// downloaded itself.
func (s *InstanceService) findClient() (*lima.Client, error) {
	return s.findClientFor(s.currentSettings().LimactlPath)
}

// findClientFor returns a client for the limactl at custom when one is given, and looks for
// limactl the usual way otherwise.
func (s *InstanceService) findClientFor(custom string) (*lima.Client, error) {
	if custom != "" {
		return s.customClient(custom)
	}
	if s.ignoreSystemLima {
		bin, ok := lima.InstalledBinary(s.limaDir)
		if !ok {
			return nil, lima.ErrNotFound
		}
		return lima.NewClientWithBinary(bin), nil
	}
	return lima.NewClient(s.limaDir)
}

// limaDownload returns the Lima that can be downloaded for the current platform, or nil when
// there is none.
func (s *InstanceService) limaDownload() *LimaDownload {
	// With a limactl chosen in the settings, a download would not be used on the next start: the
	// way out is to change the setting, which the error says.
	if s.releaseErr != nil || s.limaDir == "" || s.currentSettings().LimactlPath != "" {
		return nil
	}
	asset, ok := s.release.Asset(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return nil
	}
	return &LimaDownload{
		Version: s.release.Version,
		Size:    asset.Size,
		URL:     s.release.URL(asset),
		Dir:     filepath.Join(s.limaDir, s.release.Version),
	}
}

// InstallLima downloads Lima and starts using the limactl in it. It blocks until that is done,
// has failed or was cancelled; progress is pushed as events. It is only available when no
// limactl is found. The download belongs to the app and not to the window that started it, so
// it is not cancelled with the ctx of the caller: call CancelLimaInstall for that. Being
// cancelled is not a failure and returns nil.
func (s *InstanceService) InstallLima(_ context.Context) error {
	s.mu.Lock()
	var err error
	switch {
	case s.closed:
		err = errors.New("the application is shutting down")
	case s.client != nil:
		err = errors.New("limactl is already available")
	case s.installCancel != nil:
		err = errors.New("Lima is already being downloaded")
	case s.releaseErr != nil:
		err = s.releaseErr
	case s.limaDir == "":
		err = errors.New("no directory to download Lima to")
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(s.baseCtx)
	s.installCancel = cancel
	s.mu.Unlock()

	err = s.installLima(ctx)
	cancelled := errors.Is(err, context.Canceled) && ctx.Err() != nil
	cancel()

	s.mu.Lock()
	s.installCancel = nil
	s.mu.Unlock()

	switch {
	case err == nil:
		s.emit(eventLimaInstall, LimaInstallProgress{Phase: installDone})
	case cancelled:
		s.emit(eventLimaInstall, LimaInstallProgress{Phase: installCancelled})
		return nil
	default:
		log.Printf("install Lima: %v", err)
		s.emit(eventLimaInstall, LimaInstallProgress{Phase: installFailed, Error: err.Error()})
	}
	return err
}

// CancelLimaInstall cancels the download in progress; it does nothing when there is none.
func (s *InstanceService) CancelLimaInstall() {
	s.mu.Lock()
	cancel := s.installCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *InstanceService) installLima(ctx context.Context) error {
	// The download directory already has a working copy (for example another process of the app
	// just installed it): use it. Downloading again would not only be pointless; replacing the
	// directory would also disrupt the process that is using it.
	if bin, ok := lima.InstalledBinary(s.limaDir); ok {
		client := lima.NewClientWithBinary(bin)
		if err := s.limactlRuns(client); err == nil {
			return s.adoptClient(client)
		}
	}

	var last time.Time
	var lastPhase string
	report := func(p lima.InstallProgress) {
		// A change of phase and the end of the download are always pushed; everything else is
		// throttled to the interval.
		finished := p.Total > 0 && p.Done >= p.Total
		if p.Phase == lastPhase && !finished && time.Since(last) < installProgressInterval {
			return
		}
		last, lastPhase = time.Now(), p.Phase
		s.emit(eventLimaInstall, LimaInstallProgress{Phase: p.Phase, Done: p.Done, Total: p.Total})
	}

	bin, err := lima.Install(ctx, s.release, s.limaDir, report)
	if err != nil {
		return err
	}
	// The files are installed. From here on a cancellation is ignored: otherwise Lima would be on
	// disk without the app using it.
	client := lima.NewClientWithBinary(bin)
	if err := s.limactlRuns(client); err != nil {
		return fmt.Errorf("the downloaded limactl does not run: %w", err)
	}
	return s.adoptClient(client)
}

// limactlRuns confirms that limactl can be executed. It is only aborted when the app quits,
// not when the download is cancelled.
func (s *InstanceService) limactlRuns(client *lima.Client) error {
	ctx, cancel := context.WithTimeout(s.baseCtx, listTimeout)
	defer cancel()
	_, err := client.Version(ctx)
	return err
}

// adoptClient starts using client and starts the background loops.
func (s *InstanceService) adoptClient(client *lima.Client) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("the application is shutting down")
	}
	s.initErr = nil
	s.startLoopsLocked(s.baseCtx, client)
	return nil
}
