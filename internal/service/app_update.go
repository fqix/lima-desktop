package service

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
)

// How a new version of the app is installed from within the app. The values go to the frontend
// as they are.
const (
	// macOS: the app bundle is replaced with the one in the disk image of the release.
	updateMethodDMG = "dmg"
	// Linux: the AppImage file is replaced.
	updateMethodAppImage = "appimage"
	// Windows: the installer of the release is downloaded and run.
	updateMethodInstaller = "installer"
	// The app cannot do it; UpdateReason says why.
	updateMethodManual = "manual"
)

// Why the app cannot install a new version of itself. The values go to the frontend as they are.
const (
	// It was installed by the package manager of the system, which needs root to replace it.
	updateReasonPackage = "package"
	// It runs from a build directory and not from an installed copy.
	updateReasonDevelopment = "development"
	// There is no package for this platform.
	updateReasonPlatform = "platform"
	// macOS: it runs from the disk image or from the Downloads folder and was never moved to a
	// place of its own.
	updateReasonNotInstalled = "not-installed"
)

// The phases of installing a new version. The values go to the frontend as they are.
const (
	updatePhaseDownloading = "downloading"
	updatePhaseInstalling  = "installing"
	// The new version is in place; it is used from the next start on. On Windows the installer
	// is downloaded and runs when the app quits to make room for it.
	updatePhaseInstalled = "installed"
	updatePhaseFailed    = "failed"
)

const (
	// The macOS app bundle, and the name it had up to version 0.2.0. Finder shows the name of the
	// bundle, so it is the name of the app and not that of the executable.
	appBundleName    = "Lima Desktop.app"
	oldAppBundleName = "lima-desktop.app"
	checksumsName    = "SHA256SUMS"
	maxChecksumLen   = 1 << 20
	// Progress is pushed to the frontend at most this often while downloading.
	updateProgressInterval = 100 * time.Millisecond
)

var (
	// An installed macOS app: <bundle>.app/Contents/MacOS/<executable>.
	bundleExecutableRE = regexp.MustCompile(`^(.+\.app)/Contents/MacOS/[^/]+$`)
	// A line of SHA256SUMS: the checksum, then the file name, possibly marked as binary with *.
	checksumLineRE = regexp.MustCompile(`^([0-9a-f]{64})\s+\*?(\S+)$`)
)

// appInstallation says how the running copy of the app can be replaced.
type appInstallation struct {
	// Method is one of the updateMethod* constants.
	Method string
	// Target is what gets replaced: the app bundle on macOS, the AppImage file on Linux.
	Target string
	// Reason is set with updateMethodManual.
	Reason string
}

// detectInstallation works out how the app that runs as exe was installed.
func detectInstallation(goos, goarch, exe string, getenv func(string) string) appInstallation {
	manual := func(reason string) appInstallation {
		return appInstallation{Method: updateMethodManual, Reason: reason}
	}
	switch goos {
	case "darwin":
		m := bundleExecutableRE.FindStringSubmatch(filepath.ToSlash(exe))
		// `wails3 dev` and `wails3 build` produce bundles of their own; replacing one of those with
		// a release would only confuse the next build.
		if m == nil || strings.HasSuffix(m[1], ".dev.app") || !isAppBundleName(filepath.Base(m[1])) {
			return manual(updateReasonDevelopment)
		}
		// An app that was opened without being moved out of the Downloads folder or the disk image
		// runs from a read-only copy at a random path (App Translocation); there is nothing to
		// replace there.
		if strings.Contains(m[1], "/AppTranslocation/") || strings.HasPrefix(m[1], "/Volumes/") {
			return manual(updateReasonNotInstalled)
		}
		return appInstallation{Method: updateMethodDMG, Target: m[1]}
	case "linux":
		// The AppImage runtime sets APPIMAGE to the file it was started from.
		if image := getenv("APPIMAGE"); image != "" && filepath.IsAbs(image) {
			if info, err := os.Stat(image); err == nil && info.Mode().IsRegular() {
				return appInstallation{Method: updateMethodAppImage, Target: image}
			}
		}
		// Installed files of a .deb, .rpm or pacman package live in the system directories.
		for _, prefix := range []string{"/usr/", "/opt/", "/bin/"} {
			if strings.HasPrefix(exe, prefix) {
				return manual(updateReasonPackage)
			}
		}
		return manual(updateReasonDevelopment)
	case "windows":
		// There is only an x64 installer; Windows on ARM runs it through emulation.
		if goarch != "amd64" && goarch != "arm64" {
			return manual(updateReasonPlatform)
		}
		return appInstallation{Method: updateMethodInstaller}
	default:
		return manual(updateReasonPlatform)
	}
}

// isAppBundleName reports whether name is what the macOS app bundle is or was called.
func isAppBundleName(name string) bool {
	return name == appBundleName || name == oldAppBundleName
}

// updateAssetName returns the name of the release file that method installs, as the release
// workflow names them.
func updateAssetName(version, goos, goarch, method string) string {
	switch method {
	case updateMethodDMG:
		return fmt.Sprintf("lima-desktop-%s-macos-%s.dmg", version, goarch)
	case updateMethodAppImage:
		return fmt.Sprintf("lima-desktop-%s-linux-%s.AppImage", version, goarch)
	case updateMethodInstaller:
		return fmt.Sprintf("lima-desktop-%s-windows-amd64-installer.exe", version)
	default:
		return ""
	}
}

// fetchChecksums downloads the SHA256SUMS file of a release and returns file name -> checksum.
func fetchChecksums(ctx context.Context, client *http.Client, url string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "lima-desktop")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: unexpected status %s", url, resp.Status)
	}
	sums := map[string]string{}
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, maxChecksumLen))
	for scanner.Scan() {
		if m := checksumLineRE.FindStringSubmatch(strings.TrimSpace(scanner.Text())); m != nil {
			sums[m[2]] = m[1]
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	return sums, nil
}

// AppUpdate describes whether and how the app can install a new version of itself, and how far
// an installation has got.
type AppUpdate struct {
	// Method is how it is installed: "dmg", "appimage", "installer", or "manual" when the app
	// cannot do it; Reason then says why: "package", "development", "platform" or "not-installed".
	Method string `json:"method"`
	Reason string `json:"reason"`
	// Phase is empty until an installation is started, then "downloading", "installing",
	// "installed" or "failed".
	Phase string `json:"phase"`
	// Done and Total are the bytes downloaded so far and in all; Total is 0 while unknown.
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
	// Version is the version that is being installed or was installed.
	Version string `json:"version"`
	// Error is only set with "failed".
	Error string `json:"error"`
}

// InstallAppUpdate downloads the latest release of the app, checks it against the SHA256SUMS of
// that release and installs it over the running copy. It blocks until that is done, has failed
// or was cancelled; progress is pushed with the updates:changed event. The new version is used
// from the next start on, see RestartApp. Being cancelled is not a failure and returns nil.
func (s *SettingsService) InstallAppUpdate() error {
	latest := s.inst.currentSettings().Updates.App
	if latest == "" || s.version == "" || lima.CompareVersions(s.version, latest) >= 0 {
		return errors.New("no newer version of the app is known; check for updates first")
	}
	installation := s.currentInstallation()
	if installation.Method == updateMethodManual {
		return errors.New("this copy of the app cannot replace itself; install the new version by hand")
	}
	name := updateAssetName(latest, s.goos, s.goarch, installation.Method)

	s.mu.Lock()
	if s.update.Phase == updatePhaseDownloading || s.update.Phase == updatePhaseInstalling {
		s.mu.Unlock()
		return errors.New("an update is already being installed")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.updateCancel = cancel
	s.update = AppUpdate{Phase: updatePhaseDownloading, Version: latest}
	s.mu.Unlock()
	defer cancel()
	s.emitStatus()

	err := s.installAppUpdate(ctx, latest, name)

	s.mu.Lock()
	s.updateCancel = nil
	switch {
	case err == nil:
		s.update = AppUpdate{Phase: updatePhaseInstalled, Version: latest}
	case ctx.Err() != nil && s.ctx.Err() == nil:
		// Cancelled by the user: back to where it was before.
		s.update = AppUpdate{}
		err = nil
	default:
		s.update = AppUpdate{Phase: updatePhaseFailed, Version: latest, Error: err.Error()}
	}
	s.mu.Unlock()
	s.emitStatus()
	return err
}

func (s *SettingsService) installAppUpdate(ctx context.Context, version, name string) error {
	dir, err := os.MkdirTemp("", "lima-desktop-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	base := s.baseURL + "/" + appRepository + "/releases/download/v" + version
	sums, err := fetchChecksums(ctx, s.http, base+"/"+checksumsName)
	if err != nil {
		return err
	}
	sum, ok := sums[name]
	if !ok {
		return fmt.Errorf("%s of version %s does not list %s", checksumsName, version, name)
	}

	var last time.Time
	file, err := lima.Download(ctx, base+"/"+name, lima.Asset{Name: name, SHA256: sum}, dir, func(p lima.InstallProgress) {
		// The first report, with the total, and the last one are always pushed; the rest is
		// throttled.
		finished := p.Total > 0 && p.Done >= p.Total
		if now := s.now(); p.Done == 0 || finished || now.Sub(last) >= updateProgressInterval {
			last = now
			s.mu.Lock()
			s.update.Done, s.update.Total = p.Done, p.Total
			s.mu.Unlock()
			s.emitStatus()
		}
	})
	if err != nil {
		return err
	}
	// The download has a temporary name. The tools that take it from here go by the extension:
	// hdiutil expects a disk image to be called .dmg.
	named := filepath.Join(dir, name)
	if err := os.Rename(file, named); err != nil {
		return err
	}
	file = named

	s.mu.Lock()
	s.update.Phase = updatePhaseInstalling
	s.mu.Unlock()
	s.emitStatus()
	// From here on a cancellation is ignored: stopping halfway through replacing the app would
	// be worse than finishing.
	installation, err := s.apply(context.WithoutCancel(ctx), s.currentInstallation(), file)
	if err != nil {
		return err
	}
	// The app may be somewhere else now: the bundle was renamed after 0.2.0, and an update from
	// that version installs it under the new name. A restart has to start it from there.
	s.mu.Lock()
	s.installation = installation
	s.mu.Unlock()
	return nil
}

// currentInstallation returns how the running copy of the app can be replaced.
func (s *SettingsService) currentInstallation() appInstallation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.installation
}

// CancelAppUpdate cancels the download of an update; it does nothing when none is in progress,
// or when the downloaded version is already being installed.
func (s *SettingsService) CancelAppUpdate() {
	s.mu.Lock()
	cancel := s.updateCancel
	downloading := s.update.Phase == updatePhaseDownloading
	s.mu.Unlock()
	if cancel != nil && downloading {
		cancel()
	}
}

// RestartApp quits the app and starts the version that InstallAppUpdate put in place; on Windows
// it quits and runs the downloaded installer. It refuses while an instance or cluster operation
// is in progress, which quitting would interrupt.
func (s *SettingsService) RestartApp() error {
	s.mu.Lock()
	installed := s.update.Phase == updatePhaseInstalled
	s.mu.Unlock()
	if !installed {
		return errors.New("no new version has been installed")
	}
	if s.clusters != nil && s.clusters.busy() {
		return errors.New("a cluster operation is in progress; wait for it to finish first")
	}
	if s.inst.busy() {
		return errors.New("an operation is in progress; wait for it to finish first")
	}
	if err := s.relaunch(s.currentInstallation()); err != nil {
		return fmt.Errorf("start the new version: %w", err)
	}
	s.quit()
	return nil
}

// applyUpdate puts the downloaded file in place of the running copy, and returns the installation
// as it is afterwards: on macOS the app can end up under another name.
func applyUpdate(ctx context.Context, installation appInstallation, file string) (appInstallation, error) {
	switch installation.Method {
	case updateMethodDMG:
		target, err := installFromDMG(ctx, file, installation.Target)
		if err != nil {
			return installation, err
		}
		installation.Target = target
		return installation, nil
	case updateMethodAppImage:
		return installation, replaceFile(file, installation.Target, 0o755)
	case updateMethodInstaller:
		// The installer cannot replace the app while it runs, so it is only kept here; RestartApp
		// runs it on the way out.
		return installation, keepInstaller(file)
	default:
		return installation, fmt.Errorf("no way to install an update with method %q", installation.Method)
	}
}

// installFromDMG replaces the app bundle at bundle with the one in the disk image, the way
// scripts/install.sh does: the new bundle is copied next to the old one and the two are swapped,
// so that a failure on the way leaves the old app in place. It returns where the app is now.
//
// The app is installed under the name it has in the image. That is usually the name of bundle;
// it is not when a copy from before the bundle was renamed updates itself, and then the copy
// under the old name is removed once the new one is in place.
func installFromDMG(ctx context.Context, dmg, bundle string) (string, error) {
	mount, err := os.MkdirTemp("", "lima-desktop-dmg-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(mount)
	// Newer versions of macOS print a deprecation warning for hdiutil attach; it still works, and
	// its replacement does not exist on older versions.
	if out, err := exec.CommandContext(ctx, "hdiutil", "attach", "-nobrowse", "-readonly", "-mountpoint", mount, dmg).CombinedOutput(); err != nil {
		return "", fmt.Errorf("open the disk image: %w: %s", err, strings.TrimSpace(string(out)))
	}
	defer exec.Command("hdiutil", "detach", mount, "-force").Run()

	var source string
	for _, name := range []string{appBundleName, oldAppBundleName} {
		if info, err := os.Stat(filepath.Join(mount, name)); err == nil && info.IsDir() {
			source = filepath.Join(mount, name)
			break
		}
	}
	if source == "" {
		return "", fmt.Errorf("the disk image does not contain %s", appBundleName)
	}

	dir, name := filepath.Dir(bundle), filepath.Base(source)
	dest := filepath.Join(dir, name)
	staging := filepath.Join(dir, "."+name+".installing")
	old := filepath.Join(dir, "."+name+".old")
	if err := os.RemoveAll(staging); err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	if out, err := exec.CommandContext(ctx, "ditto", source, staging).CombinedOutput(); err != nil {
		return "", fmt.Errorf("copy the app to %s: %w: %s", dir, err, strings.TrimSpace(string(out)))
	}
	// The builds are signed ad hoc and not notarized, so a quarantined copy would be blocked on
	// first launch. Nothing here sets the attribute; it is cleared in case something did.
	_ = exec.CommandContext(ctx, "xattr", "-dr", "com.apple.quarantine", staging).Run()

	if err := os.RemoveAll(old); err != nil {
		return "", err
	}
	// Whatever is at the destination is moved aside and not deleted first, so that it can be put
	// back when the swap fails.
	replaced := false
	if _, err := os.Lstat(dest); err == nil {
		if err := os.Rename(dest, old); err != nil {
			return "", fmt.Errorf("move the current app aside: %w", err)
		}
		replaced = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.Rename(staging, dest); err != nil {
		if replaced {
			_ = os.Rename(old, dest)
		}
		return "", fmt.Errorf("move the new app into place: %w", err)
	}
	// The running process keeps its executable open, so what it was started from can go: the copy
	// that was moved aside, and the running copy itself when the new one has another name. Two
	// apps with the same identifier next to each other would leave it to chance which one opens.
	_ = os.RemoveAll(old)
	if dest != bundle {
		if err := os.RemoveAll(bundle); err != nil {
			log.Printf("the app is installed as %s, but the copy under its old name could not be removed: %v", dest, err)
		}
	}
	return dest, nil
}

// replaceFile puts a copy of source in the place of target with the given mode: written next to
// the target first and renamed, so that the target is never half written.
func replaceFile(source, target string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	staging := filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".installing")
	out, err := os.OpenFile(staging, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer os.Remove(staging)
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	// OpenFile applies the umask; the mode is set again without it.
	if err := os.Chmod(staging, mode); err != nil {
		return err
	}
	return os.Rename(staging, target)
}

// installerPath is where the downloaded Windows installer is kept until the app quits.
func installerPath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lima-desktop", "update", "lima-desktop-installer.exe"), nil
}

func keepInstaller(file string) error {
	path, err := installerPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return replaceFile(file, path, 0o755)
}

// relaunchApp starts what RestartApp promises, detached from this process, which is about to
// quit: the new version of the app, or on Windows the installer.
func relaunchApp(installation appInstallation) error {
	var cmd *exec.Cmd
	switch installation.Method {
	case updateMethodDMG:
		// The short wait gives this process time to quit first. It may still be shutting down when
		// the wait is over; without -n, open would then only bring it to the front and start nothing.
		cmd = exec.Command("/bin/sh", "-c", `sleep 1; exec open -n "$0"`, installation.Target)
	case updateMethodAppImage:
		cmd = exec.Command("/bin/sh", "-c", `sleep 1; exec "$0"`, installation.Target)
	case updateMethodInstaller:
		path, err := installerPath()
		if err != nil {
			return err
		}
		cmd = exec.Command(path)
	default:
		return fmt.Errorf("no way to restart with method %q", installation.Method)
	}
	detach(cmd)
	return cmd.Start()
}
