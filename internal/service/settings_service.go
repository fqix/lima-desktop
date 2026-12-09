package service

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/fqix/lima-desktop/internal/lima"
)

// eventUpdatesChanged is pushed to the frontend when an update check starts or ends.
const eventUpdatesChanged = "updates:changed"

func init() {
	application.RegisterEvent[UpdateStatus](eventUpdatesChanged)
}

// VersionCheck compares the version in use with the latest released one.
type VersionCheck struct {
	// Current is the version in use; empty when it is not known (no limactl, for example).
	Current string `json:"current"`
	// Latest is the latest released version; empty until a check has succeeded.
	Latest string `json:"latest"`
	// Available is true when Latest is newer than Current.
	Available bool `json:"available"`
	// URL is the page of the latest release; empty when Latest is.
	URL string `json:"url"`
}

// UpdateStatus is what the app knows about new versions of itself and of Lima.
type UpdateStatus struct {
	App  VersionCheck `json:"app"`
	Lima VersionCheck `json:"lima"`
	// CheckedAt is when the versions were last looked up successfully; nil when never.
	CheckedAt *time.Time `json:"checkedAt"`
	// AppUpdate says whether the app can install a new version of itself, and how far an
	// installation has got.
	AppUpdate AppUpdate `json:"appUpdate"`
	// Checking is true while a check is under way.
	Checking bool `json:"checking"`
	// Error is why the latest check failed; empty when it succeeded.
	Error string `json:"error"`
}

// SettingsView is what the settings page shows.
type SettingsView struct {
	Settings Settings `json:"settings"`
	// Limactl describes the limactl in use, and LimactlSource where it comes from: "custom"
	// (chosen in the settings), "system" (found on the system) or "managed" (downloaded by the
	// app); empty when there is none.
	Limactl       Info   `json:"limactl"`
	LimactlSource string `json:"limactlSource"`
	// AppVersion is the version of the running app.
	AppVersion string `json:"appVersion"`
}

// SettingsService gives the frontend the user's preferences and the update checks.
type SettingsService struct {
	inst     *InstanceService
	clusters *ClusterService
	version  string

	emit func(name string, data any)
	// http, baseURL and now are replaced in tests.
	http    *http.Client
	baseURL string
	now     func() time.Time
	// The platform the app runs on, and the functions that replace the running copy of the app,
	// start the new one and end this one; tests replace all of them.
	goos, goarch string
	apply        func(ctx context.Context, installation appInstallation, file string) (appInstallation, error)
	relaunch     func(installation appInstallation) error
	quit         func()

	ctx context.Context
	wg  sync.WaitGroup

	mu        sync.Mutex
	checking  bool
	lastError string
	// limaVersion is the version of the limactl in use as it was last read; see refreshLimaVersion.
	limaVersion string
	// installation says how the running copy of the app can be replaced. Installing an update
	// can move the app, which changes it.
	installation appInstallation
	// update is the state of installing a new version of the app; updateCancel cancels its
	// download and is nil when none is in progress.
	update       AppUpdate
	updateCancel context.CancelFunc
}

// NewSettingsService creates the service. version is the version of the running app, see
// AppVersion.
func NewSettingsService(inst *InstanceService, clusters *ClusterService, version string) *SettingsService {
	exe, err := os.Executable()
	if err == nil {
		// The path may go through a symlink, which says nothing about where the app is installed.
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
	}
	return &SettingsService{
		goos:         runtime.GOOS,
		goarch:       runtime.GOARCH,
		installation: detectInstallation(runtime.GOOS, runtime.GOARCH, exe, os.Getenv),
		apply:        applyUpdate,
		relaunch:     relaunchApp,
		quit:         func() { application.Get().Quit() },
		inst:         inst,
		clusters:     clusters,
		version:      version,
		emit: func(name string, data any) {
			application.Get().Event.Emit(name, data)
		},
		http:    &http.Client{},
		baseURL: updateBaseURL(),
		now:     time.Now,
		ctx:     context.Background(),
	}
}

// ServiceStartup is called by Wails when the app starts. With automatic checks on, and the
// latest check more than a day ago, it looks for new versions in the background.
func (s *SettingsService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	settings := s.inst.currentSettings()
	if settings.AutoCheckUpdates && s.now().Sub(settings.Updates.CheckedAt) >= updateCheckInterval {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			if _, err := s.CheckUpdates(); err != nil {
				log.Printf("check for updates: %v", err)
			}
		}()
	}
	return nil
}

// ServiceShutdown is called by Wails when the app quits; it waits for a check in progress,
// which ends with the context of the app.
func (s *SettingsService) ServiceShutdown() error {
	s.wg.Wait()
	return nil
}

// refreshLimaVersion reads the version of the limactl in use again. Reading it runs limactl, so
// the status does not do that every time it is put together: it uses what was read here, which
// is called whenever the version can have changed or someone is looking.
func (s *SettingsService) refreshLimaVersion(ctx context.Context) Info {
	info := s.inst.Info(ctx)
	s.mu.Lock()
	s.limaVersion = info.Version
	s.mu.Unlock()
	return info
}

// Get returns the settings together with what they currently amount to.
func (s *SettingsService) Get(ctx context.Context) SettingsView {
	info := s.refreshLimaVersion(ctx)
	return SettingsView{
		Settings:      s.inst.currentSettings(),
		Limactl:       info,
		LimactlSource: s.inst.limactlSource(info.Binary),
		AppVersion:    s.version,
	}
}

// SetLimactlPath makes the app use the limactl at path, or find one itself when path is empty.
// It is refused while an instance or cluster operation is in progress.
func (s *SettingsService) SetLimactlPath(path string) error {
	if s.clusters != nil && s.clusters.busy() {
		return errors.New("a cluster operation is in progress; wait for it to finish first")
	}
	if err := s.inst.switchLimactl(path); err != nil {
		return err
	}
	// The update status compares against the limactl in use, which just changed.
	s.refreshLimaVersion(s.ctx)
	s.emitStatus()
	return nil
}

// SetAutoCheckUpdates turns the check for new versions at start-up on or off.
func (s *SettingsService) SetAutoCheckUpdates(enabled bool) error {
	return s.inst.updateSettings(func(settings *Settings) { settings.AutoCheckUpdates = enabled })
}

// Updates returns what is known about new versions without looking anything up.
func (s *SettingsService) Updates(ctx context.Context) UpdateStatus {
	s.refreshLimaVersion(ctx)
	return s.status()
}

// CheckUpdates looks up the latest releases of the app and of Lima now, remembers them and
// returns the new status. The status is also pushed as an event when the check starts and when
// it ends.
func (s *SettingsService) CheckUpdates() (UpdateStatus, error) {
	s.mu.Lock()
	if s.checking {
		s.mu.Unlock()
		return s.status(), errors.New("a check for updates is already in progress")
	}
	s.checking = true
	s.mu.Unlock()
	s.refreshLimaVersion(s.ctx)
	s.emitStatus()

	app, appErr := latestRelease(s.ctx, s.http, s.baseURL, appRepository)
	limaLatest, limaErr := latestRelease(s.ctx, s.http, s.baseURL, limaRepository)
	err := errors.Join(appErr, limaErr)

	// What was found is kept even when the other lookup failed.
	saveErr := s.inst.updateSettings(func(settings *Settings) {
		if appErr == nil {
			settings.Updates.App = app
		}
		if limaErr == nil {
			settings.Updates.Lima = limaLatest
		}
		if err == nil {
			settings.Updates.CheckedAt = s.now()
		}
	})
	err = errors.Join(err, saveErr)

	s.mu.Lock()
	s.checking = false
	s.lastError = ""
	if err != nil {
		s.lastError = err.Error()
	}
	s.mu.Unlock()

	status := s.status()
	s.emit(eventUpdatesChanged, status)
	return status, err
}

// emitStatus pushes the current status to the frontend.
func (s *SettingsService) emitStatus() {
	s.emit(eventUpdatesChanged, s.status())
}

// status puts together the versions in use and the latest ones that were found. It runs
// nothing and asks nobody, so it can be called as often as progress is reported.
func (s *SettingsService) status() UpdateStatus {
	state := s.inst.currentSettings().Updates
	s.mu.Lock()
	status := UpdateStatus{Checking: s.checking, Error: s.lastError, AppUpdate: s.update}
	status.AppUpdate.Method, status.AppUpdate.Reason = s.installation.Method, s.installation.Reason
	limaVersion := s.limaVersion
	s.mu.Unlock()
	if !state.CheckedAt.IsZero() {
		checkedAt := state.CheckedAt
		status.CheckedAt = &checkedAt
	}
	status.App = s.compare(s.version, state.App, appRepository)
	status.Lima = s.compare(limaVersion, state.Lima, limaRepository)
	return status
}

func (s *SettingsService) compare(current, latest, repository string) VersionCheck {
	check := VersionCheck{Current: current, Latest: latest}
	if latest == "" {
		return check
	}
	check.URL = releasePage(s.baseURL, repository, latest)
	check.Available = current != "" && lima.CompareVersions(current, latest) < 0
	return check
}
