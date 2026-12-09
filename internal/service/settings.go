package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
)

const settingsFileName = "settings.json"

// Settings are the user's preferences, kept in settings.json in the directory of the app.
type Settings struct {
	// LimactlPath is the limactl to use. Empty means the app finds one itself: in PATH, in the
	// usual install locations, then the copy it downloaded.
	LimactlPath string `json:"limactlPath"`
	// AutoCheckUpdates makes the app look for new versions of itself and of Lima when it starts,
	// at most once a day.
	AutoCheckUpdates bool `json:"autoCheckUpdates"`
	// Updates is what the latest check found; it is kept so that the app can say that a new
	// version exists without asking again on every start.
	Updates UpdateState `json:"updates"`
}

// UpdateState is the result of the latest successful update check.
type UpdateState struct {
	// CheckedAt is the zero time when no check has succeeded yet.
	CheckedAt time.Time `json:"checkedAt"`
	// App and Lima are the latest released versions, without a leading v.
	App  string `json:"app"`
	Lima string `json:"lima"`
}

func defaultSettings() Settings {
	return Settings{AutoCheckUpdates: true}
}

// loadSettings reads the settings file; a file that does not exist gives the defaults. Fields
// that the file does not mention keep their default as well.
func loadSettings(path string) (Settings, error) {
	settings := defaultSettings()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return defaultSettings(), fmt.Errorf("parse %s: %w", path, err)
	}
	return settings, nil
}

// saveSettings writes the settings file: to a temporary file first, which is then renamed, so
// that no damaged file is left behind when the write is cut short.
func saveSettings(path string, settings Settings) error {
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	// The directory is the one of the app, which also holds the kubeconfigs: when it has to be
	// created here, it is for the current user only as well.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), settingsFileName+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// configureSettings loads the settings from the directory of the app. Without a readable file
// the defaults apply; the reason is logged and the app starts all the same.
func (s *InstanceService) configureSettings() {
	s.settings = defaultSettings()
	dir, err := appDir()
	if err != nil {
		log.Printf("locate the settings file: %v", err)
		return
	}
	s.settingsPath = filepath.Join(dir, settingsFileName)
	settings, err := loadSettings(s.settingsPath)
	if err != nil {
		log.Printf("load settings: %v", err)
	}
	s.settings = settings
}

// currentSettings returns a copy of the settings.
func (s *InstanceService) currentSettings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// updateSettings changes the settings and saves them. When they cannot be saved the change is
// undone, so that what the app does and what the file says stay the same.
func (s *InstanceService) updateSettings(change func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateSettingsLocked(change)
}

// updateSettingsLocked has to be called with mu held.
func (s *InstanceService) updateSettingsLocked(change func(*Settings)) error {
	previous := s.settings
	change(&s.settings)
	if s.settingsPath == "" {
		return nil
	}
	if err := saveSettings(s.settingsPath, s.settings); err != nil {
		s.settings = previous
		return fmt.Errorf("save settings: %w", err)
	}
	return nil
}

// Where the limactl in use comes from. The values go to the frontend as they are.
const (
	limactlSourceCustom  = "custom"
	limactlSourceManaged = "managed"
	limactlSourceSystem  = "system"
)

// limactlSource says where the limactl at bin comes from: chosen in the settings, downloaded by
// the app, or found on the system.
func (s *InstanceService) limactlSource(bin string) string {
	if bin == "" {
		return ""
	}
	if custom := s.currentSettings().LimactlPath; custom != "" && custom == bin {
		return limactlSourceCustom
	}
	if rel, err := filepath.Rel(s.limaDir, bin); s.limaDir != "" && err == nil && filepath.IsLocal(rel) {
		return limactlSourceManaged
	}
	return limactlSourceSystem
}

// customClient returns a client for the limactl the user chose, after checking that it is a
// file and that it runs.
func (s *InstanceService) customClient(path string) (*lima.Client, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("the path of limactl has to be absolute: %q", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("the limactl chosen in the settings cannot be used: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("the limactl chosen in the settings cannot be used: %s is a directory", path)
	}
	client := lima.NewClientWithBinary(path)
	if err := s.limactlRuns(client); err != nil {
		return nil, fmt.Errorf("the limactl chosen in the settings cannot be used: %w", err)
	}
	return client, nil
}

// errSwitchingLimactl is what callers get while the limactl in use is being replaced.
var errSwitchingLimactl = errors.New("limactl is being switched, try again in a moment")

// switchLimactl makes the app use the limactl at path, or find one itself when path is empty,
// and remembers the choice. It refuses while an operation is in progress: an operation that
// began with one limactl must not continue with another.
//
// A limactl that cannot be used changes nothing, and neither does asking the app to find one
// when there is none to find: the app is never left without the limactl it had.
func (s *InstanceService) switchLimactl(path string) error {
	s.switchMu.Lock()
	defer s.switchMu.Unlock()

	client, err := s.findClientFor(path)
	if errors.Is(err, lima.ErrNotFound) {
		return errors.New("no limactl was found in PATH, in the usual install locations or among the app's downloads; the current one stays in use")
	}
	if err != nil {
		return err
	}

	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return errors.New("the application is shutting down")
	case s.installCancel != nil:
		s.mu.Unlock()
		return errors.New("Lima is being downloaded; wait for it to finish or cancel it first")
	case len(s.operations) > 0:
		s.mu.Unlock()
		return errors.New("an operation is in progress; wait for it to finish first")
	}
	// From here on new operations are turned away until the new limactl is in place.
	s.switching = true
	stop := s.cancel
	s.cancel = nil
	s.mu.Unlock()

	// The background loops use the current limactl; they have to be gone before it is replaced.
	if stop != nil {
		stop()
	}
	s.wg.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.switching = false
	if s.closed {
		return errors.New("the application is shutting down")
	}
	if err := s.updateSettingsLocked(func(settings *Settings) { settings.LimactlPath = path }); err != nil {
		// Carry on with the limactl that was in use.
		if s.client != nil {
			s.startLoopsLocked(s.baseCtx, s.client)
		}
		return err
	}
	// What was cached came from the other limactl.
	s.dirs = map[string]string{}
	s.lastSent = nil
	s.initErr = nil
	s.startLoopsLocked(s.baseCtx, client)
	return nil
}
