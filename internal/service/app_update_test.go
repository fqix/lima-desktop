package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDetectInstallation(t *testing.T) {
	image := writeFile(t, "lima-desktop.AppImage", "image", 0o755)
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	for name, tt := range map[string]struct {
		goos, goarch, exe string
		env               map[string]string
		want              appInstallation
	}{
		"macOS, installed": {
			"darwin", "arm64", "/Applications/Lima Desktop.app/Contents/MacOS/lima-desktop", nil,
			appInstallation{Method: updateMethodDMG, Target: "/Applications/Lima Desktop.app"},
		},
		// Up to version 0.2.0 the bundle was called after the executable.
		"macOS, installed under the old name": {
			"darwin", "arm64", "/Applications/lima-desktop.app/Contents/MacOS/lima-desktop", nil,
			appInstallation{Method: updateMethodDMG, Target: "/Applications/lima-desktop.app"},
		},
		"macOS, another app's bundle": {
			"darwin", "arm64", "/Applications/Something Else.app/Contents/MacOS/lima-desktop", nil,
			appInstallation{Method: updateMethodManual, Reason: updateReasonDevelopment},
		},
		"macOS, in the user's Applications": {
			"darwin", "amd64", "/Users/me/Applications/Lima Desktop.app/Contents/MacOS/lima-desktop", nil,
			appInstallation{Method: updateMethodDMG, Target: "/Users/me/Applications/Lima Desktop.app"},
		},
		"macOS, wails3 dev": {
			"darwin", "arm64", "/src/lima-desktop/bin/lima-desktop.dev.app/Contents/MacOS/lima-desktop", nil,
			appInstallation{Method: updateMethodManual, Reason: updateReasonDevelopment},
		},
		"macOS, opened from the Downloads folder": {
			"darwin", "arm64", "/private/var/folders/ab/T/AppTranslocation/1234-ABCD/d/Lima Desktop.app/Contents/MacOS/lima-desktop", nil,
			appInstallation{Method: updateMethodManual, Reason: updateReasonNotInstalled},
		},
		"macOS, opened from the disk image": {
			"darwin", "arm64", "/Volumes/Lima Desktop/Lima Desktop.app/Contents/MacOS/lima-desktop", nil,
			appInstallation{Method: updateMethodManual, Reason: updateReasonNotInstalled},
		},
		"macOS, bare binary": {
			"darwin", "arm64", "/src/lima-desktop/bin/lima-desktop", nil,
			appInstallation{Method: updateMethodManual, Reason: updateReasonDevelopment},
		},
		"Linux, AppImage": {
			"linux", "amd64", "/tmp/.mount_lima-dXYZ/usr/bin/lima-desktop", map[string]string{"APPIMAGE": image},
			appInstallation{Method: updateMethodAppImage, Target: image},
		},
		"Linux, APPIMAGE points nowhere": {
			"linux", "amd64", "/usr/bin/lima-desktop", map[string]string{"APPIMAGE": filepath.Join(t.TempDir(), "gone.AppImage")},
			appInstallation{Method: updateMethodManual, Reason: updateReasonPackage},
		},
		"Linux, system package": {
			"linux", "arm64", "/usr/bin/lima-desktop", nil,
			appInstallation{Method: updateMethodManual, Reason: updateReasonPackage},
		},
		"Linux, build directory": {
			"linux", "amd64", "/home/me/src/lima-desktop/bin/lima-desktop", nil,
			appInstallation{Method: updateMethodManual, Reason: updateReasonDevelopment},
		},
		"Windows": {
			"windows", "amd64", `C:\Program Files\lima-desktop\lima-desktop.exe`, nil,
			appInstallation{Method: updateMethodInstaller},
		},
		"another system": {
			"freebsd", "amd64", "/usr/local/bin/lima-desktop", nil,
			appInstallation{Method: updateMethodManual, Reason: updateReasonPlatform},
		},
	} {
		if got := detectInstallation(tt.goos, tt.goarch, tt.exe, env(tt.env)); got != tt.want {
			t.Errorf("%s: %+v, want %+v", name, got, tt.want)
		}
	}
}

// The names are those of the files of release v0.1.0.
func TestUpdateAssetName(t *testing.T) {
	for want, tt := range map[string][3]string{
		"lima-desktop-0.1.0-macos-arm64.dmg":             {"darwin", "arm64", updateMethodDMG},
		"lima-desktop-0.1.0-macos-amd64.dmg":             {"darwin", "amd64", updateMethodDMG},
		"lima-desktop-0.1.0-linux-amd64.AppImage":        {"linux", "amd64", updateMethodAppImage},
		"lima-desktop-0.1.0-linux-arm64.AppImage":        {"linux", "arm64", updateMethodAppImage},
		"lima-desktop-0.1.0-windows-amd64-installer.exe": {"windows", "arm64", updateMethodInstaller},
		"": {"linux", "amd64", updateMethodManual},
	} {
		if got := updateAssetName("0.1.0", tt[0], tt[1], tt[2]); got != want {
			t.Errorf("%v: %q, want %q", tt, got, want)
		}
	}
}

// updateRelease serves a release of the app the way github.com does: SHA256SUMS and the files
// under <repository>/releases/download/v<version>/. sums overrides the checksum that is
// published for a file. gate, when not nil, holds back the body of the files until it is closed.
func updateRelease(t *testing.T, version string, files map[string]string, sums map[string]string, gate <-chan struct{}) *httptest.Server {
	t.Helper()
	prefix := "/" + appRepository + "/releases/download/v" + version + "/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, prefix)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if name == checksumsName {
			for file, content := range files {
				sum, overridden := sums[file]
				if !overridden {
					digest := sha256.Sum256([]byte(content))
					sum = hex.EncodeToString(digest[:])
				}
				fmt.Fprintf(w, "%s  %s\n", sum, file)
			}
			return
		}
		content, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(content)))
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write([]byte(content))
	}))
	t.Cleanup(server.Close)
	return server
}

// newTestUpdater returns a settings service that believes it is version 0.1.0 of an AppImage
// at the returned path, and knows that 0.2.0 exists.
func newTestUpdater(t *testing.T) (*SettingsService, string) {
	t.Helper()
	s, inst, _ := newTestSettings(t)
	target := writeFile(t, "lima-desktop.AppImage", "old version", 0o755)
	s.goos, s.goarch = "linux", "amd64"
	s.installation = appInstallation{Method: updateMethodAppImage, Target: target}
	if err := inst.updateSettings(func(settings *Settings) { settings.Updates.App = "0.2.0" }); err != nil {
		t.Fatal(err)
	}
	return s, target
}

const testAppImage = "lima-desktop-0.2.0-linux-amd64.AppImage"

func TestInstallAppUpdate(t *testing.T) {
	s, target := newTestUpdater(t)
	server := updateRelease(t, "0.2.0", map[string]string{testAppImage: "new version", "other.dmg": "x"}, nil, nil)
	s.http, s.baseURL = server.Client(), server.URL
	ctx := context.Background()

	if got := s.Updates(ctx).AppUpdate; got.Method != updateMethodAppImage || got.Phase != "" {
		t.Fatalf("before: %+v", got)
	}
	// The verified download reaches the installer under the name of the release file: tools such
	// as hdiutil go by the extension.
	var installedFrom string
	apply := s.apply
	s.apply = func(ctx context.Context, installation appInstallation, file string) (appInstallation, error) {
		installedFrom = filepath.Base(file)
		return apply(ctx, installation, file)
	}
	if err := s.InstallAppUpdate(); err != nil {
		t.Fatalf("InstallAppUpdate: %v", err)
	}
	if installedFrom != testAppImage {
		t.Errorf("installed from a file called %q, want %q", installedFrom, testAppImage)
	}
	// The file is replaced and still executable; nothing is left next to it.
	if data, err := os.ReadFile(target); err != nil || string(data) != "new version" {
		t.Errorf("target = %q, %v", data, err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("mode of the target: %v, %v", info, err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(target)); len(entries) != 1 {
		t.Errorf("files left next to the target: %v", entries)
	}
	if got := s.Updates(ctx).AppUpdate; got.Phase != updatePhaseInstalled || got.Version != "0.2.0" || got.Error != "" {
		t.Errorf("after: %+v", got)
	}
}

func TestInstallAppUpdateFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		files, sums map[string]string
		wantErr     string
	}{
		"checksum mismatch": {
			map[string]string{testAppImage: "tampered"},
			map[string]string{testAppImage: strings.Repeat("0", 64)},
			"checksum mismatch",
		},
		"file not listed in SHA256SUMS": {map[string]string{"other.dmg": "x"}, nil, "does not list"},
	} {
		s, target := newTestUpdater(t)
		server := updateRelease(t, "0.2.0", tt.files, tt.sums, nil)
		s.http, s.baseURL = server.Client(), server.URL
		applied := false
		s.apply = func(_ context.Context, installation appInstallation, _ string) (appInstallation, error) {
			applied = true
			return installation, nil
		}

		err := s.InstallAppUpdate()
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("%s: err = %v, want one containing %q", name, err, tt.wantErr)
		}
		if applied {
			t.Errorf("%s: an unverified file was installed", name)
		}
		if data, _ := os.ReadFile(target); string(data) != "old version" {
			t.Errorf("%s: the target changed to %q", name, data)
		}
		if got := s.Updates(context.Background()).AppUpdate; got.Phase != updatePhaseFailed || got.Error == "" {
			t.Errorf("%s: status %+v, want failed with a reason", name, got)
		}
	}

	// Nothing newer known, or no way to install: refused before anything is downloaded.
	s, _ := newTestUpdater(t)
	s.version = "0.2.0"
	if err := s.InstallAppUpdate(); err == nil {
		t.Error("installed although the running version is the latest one")
	}
	s.version = "0.1.0"
	s.installation = appInstallation{Method: updateMethodManual, Reason: updateReasonPackage}
	if err := s.InstallAppUpdate(); err == nil {
		t.Error("installed although this copy cannot replace itself")
	}
	if got := s.Updates(context.Background()).AppUpdate; got.Phase != "" || got.Method != updateMethodManual || got.Reason != updateReasonPackage {
		t.Errorf("status after a refusal: %+v", got)
	}
}

// Cancelling a download is not a failure, and leaves everything as it was.
func TestCancelAppUpdate(t *testing.T) {
	s, target := newTestUpdater(t)
	gate := make(chan struct{})
	defer close(gate)
	server := updateRelease(t, "0.2.0", map[string]string{testAppImage: "new version"}, nil, gate)
	s.http, s.baseURL = server.Client(), server.URL

	// Cancelling with nothing in progress does nothing.
	s.CancelAppUpdate()

	var wg sync.WaitGroup
	var installErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		installErr = s.InstallAppUpdate()
	}()
	// The download has started once its total size is known.
	deadline := time.Now().Add(10 * time.Second)
	for s.Updates(context.Background()).AppUpdate.Total == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the download to start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.CancelAppUpdate()
	wg.Wait()

	if installErr != nil {
		t.Errorf("a cancelled update returned %v", installErr)
	}
	if got := s.Updates(context.Background()).AppUpdate; got.Phase != "" {
		t.Errorf("status after cancelling: %+v", got)
	}
	if data, _ := os.ReadFile(target); string(data) != "old version" {
		t.Errorf("the target changed to %q", data)
	}
}

func TestRestartApp(t *testing.T) {
	s, _ := newTestUpdater(t)
	server := updateRelease(t, "0.2.0", map[string]string{testAppImage: "new version"}, nil, nil)
	s.http, s.baseURL = server.Client(), server.URL
	var steps []string
	s.relaunch = func(installation appInstallation) error {
		steps = append(steps, "relaunch "+installation.Method)
		return nil
	}
	s.quit = func() { steps = append(steps, "quit") }

	// Nothing installed yet.
	if err := s.RestartApp(); err == nil {
		t.Error("restarted without a new version in place")
	}
	if err := s.InstallAppUpdate(); err != nil {
		t.Fatal(err)
	}

	// Quitting would interrupt an operation in progress.
	if err := s.inst.beginOperation("mgmt", opStarting); err != nil {
		t.Fatal(err)
	}
	if err := s.RestartApp(); err == nil || !strings.Contains(err.Error(), "in progress") {
		t.Errorf("restart during an operation: %v", err)
	}
	s.inst.endOperation("mgmt")
	if len(steps) != 0 {
		t.Fatalf("something was started although the restart was refused: %v", steps)
	}

	if err := s.RestartApp(); err != nil {
		t.Fatalf("RestartApp: %v", err)
	}
	// The new version is started before this one quits.
	if strings.Join(steps, ", ") != "relaunch appimage, quit" {
		t.Errorf("steps = %v", steps)
	}
}

// Installing can move the app: a copy from before the bundle was renamed ends up under the new
// name. The restart then starts it from where it is now.
func TestRestartAfterTheAppMoved(t *testing.T) {
	s, _ := newTestUpdater(t)
	server := updateRelease(t, "0.2.0", map[string]string{testAppImage: "new version"}, nil, nil)
	s.http, s.baseURL = server.Client(), server.URL
	const moved = "/Applications/Lima Desktop.app"
	s.apply = func(_ context.Context, installation appInstallation, _ string) (appInstallation, error) {
		installation.Target = moved
		return installation, nil
	}
	var relaunched string
	s.relaunch = func(installation appInstallation) error {
		relaunched = installation.Target
		return nil
	}
	s.quit = func() {}

	if err := s.InstallAppUpdate(); err != nil {
		t.Fatal(err)
	}
	if err := s.RestartApp(); err != nil {
		t.Fatal(err)
	}
	if relaunched != moved {
		t.Errorf("restarted %q, want the app where it was installed, %q", relaunched, moved)
	}
}

// The real thing on macOS: a disk image with a new bundle replaces an installed one.
func TestInstallFromDMG(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("disk images are a macOS thing")
	}
	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip("hdiutil is not available")
	}
	makeBundle := func(dir, name, version string) string {
		bundle := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Join(bundle, "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundle, "Contents", "MacOS", "lima-desktop"), []byte(version), 0o755); err != nil {
			t.Fatal(err)
		}
		return bundle
	}
	// Building an image takes a few seconds, so each distinct one is built once.
	images := map[string]string{}
	makeDMG := func(bundleName string) string {
		if dmg, ok := images[bundleName]; ok {
			return dmg
		}
		source := t.TempDir()
		makeBundle(source, bundleName, "new version")
		dmg := filepath.Join(t.TempDir(), "update.dmg")
		if out, err := exec.Command("hdiutil", "create", "-srcfolder", source, "-volname", "Lima Desktop", "-format", "UDZO", dmg).CombinedOutput(); err != nil {
			t.Skipf("cannot create a disk image here: %v: %s", err, out)
		}
		images[bundleName] = dmg
		return dmg
	}
	installed := func(bundle string) string {
		data, err := os.ReadFile(filepath.Join(bundle, "Contents", "MacOS", "lima-desktop"))
		if err != nil {
			return "missing: " + err.Error()
		}
		return string(data)
	}
	ctx := context.Background()

	// names lists what is in a directory, hidden leftovers included.
	names := func(dir string) string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var list []string
		for _, entry := range entries {
			list = append(list, entry.Name())
		}
		return strings.Join(list, ", ")
	}

	// The usual case: the image has the app under the name it is installed under.
	apps := t.TempDir()
	bundle := makeBundle(apps, appBundleName, "old version")
	got, err := installFromDMG(ctx, makeDMG(appBundleName), bundle)
	if err != nil {
		t.Fatalf("installFromDMG: %v", err)
	}
	if got != bundle || installed(bundle) != "new version" {
		t.Errorf("installed at %q with %q; want the new version at %q", got, installed(got), bundle)
	}
	if left := names(apps); left != appBundleName {
		t.Errorf("in the directory of the app: %s", left)
	}

	// An image without the app changes nothing.
	if _, err := installFromDMG(ctx, makeDMG("something-else.app"), bundle); err == nil {
		t.Error("an image without the app was accepted")
	}
	if installed(bundle) != "new version" || names(apps) != appBundleName {
		t.Errorf("after a failed install: %q in %s", installed(bundle), names(apps))
	}

	// A copy from before the bundle was renamed updates itself: the app arrives under the new
	// name, and the copy under the old name is gone, so that only one app is left to open.
	apps = t.TempDir()
	renamed := filepath.Join(apps, appBundleName)
	oldBundle := makeBundle(apps, oldAppBundleName, "old version")
	got, err = installFromDMG(ctx, makeDMG(appBundleName), oldBundle)
	if err != nil {
		t.Fatalf("installFromDMG over the old name: %v", err)
	}
	if got != renamed || installed(renamed) != "new version" {
		t.Errorf("installed at %q with %q; want the new version at %q", got, installed(got), renamed)
	}
	if left := names(apps); left != appBundleName {
		t.Errorf("in the directory of the app after the rename: %s", left)
	}

	// An image of an older release still has the old name; it is installed under that name.
	apps = t.TempDir()
	oldBundle = makeBundle(apps, oldAppBundleName, "old version")
	got, err = installFromDMG(ctx, makeDMG(oldAppBundleName), oldBundle)
	if err != nil || got != oldBundle || installed(oldBundle) != "new version" || names(apps) != oldAppBundleName {
		t.Errorf("old name over old name: %q, %v, %q in %s", got, err, installed(oldBundle), names(apps))
	}
}
