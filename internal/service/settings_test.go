package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/fqix/lima-desktop/internal/lima"
	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

func TestLoadSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lima-desktop", "settings.json")

	// No file yet: the defaults, with the update check on.
	got, err := loadSettings(path)
	if err != nil || got != defaultSettings() || !got.AutoCheckUpdates {
		t.Fatalf("without a file: %+v, %v; want the defaults", got, err)
	}

	// What is saved comes back, and the directory is created on the way.
	want := Settings{LimactlPath: "/opt/lima/bin/limactl", AutoCheckUpdates: false, Updates: UpdateState{
		CheckedAt: time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC), App: "0.2.0", Lima: "2.4.0",
	}}
	if err := saveSettings(path, want); err != nil {
		t.Fatal(err)
	}
	if got, err = loadSettings(path); err != nil || got != want {
		t.Errorf("after saving: %+v, %v; want %+v", got, err, want)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("temporary files left next to the settings: %v", entries)
	}

	// A file from a version that knew fewer settings keeps the defaults for the rest.
	if err := os.WriteFile(path, []byte(`{"limactlPath": "/x/limactl"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err = loadSettings(path); err != nil || got.LimactlPath != "/x/limactl" || !got.AutoCheckUpdates {
		t.Errorf("partial file: %+v, %v; want the path and the default for the rest", got, err)
	}

	// A damaged file is reported, and the defaults apply.
	if err := os.WriteFile(path, []byte(`{broken`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err = loadSettings(path); err == nil || got != defaultSettings() {
		t.Errorf("damaged file: %+v, %v; want an error and the defaults", got, err)
	}
}

// newTestSettings returns a settings service on top of a started instance service: the
// background loops run, as they do in the app, and the settings are saved in a temporary
// directory.
func newTestSettings(t *testing.T) (*SettingsService, *InstanceService, *limatest.Fake) {
	t.Helper()
	inst, fake, rec := newTestService(t)
	fake.BlockWatch()
	inst.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	inst.startLoops(context.Background(), inst.client)
	t.Cleanup(func() { _ = inst.ServiceShutdown() })

	clusters := NewClusterService(inst)
	clusters.init(context.Background(), t.TempDir())
	s := NewSettingsService(inst, clusters, "0.1.0")
	s.emit = rec.emit
	return s, inst, fake
}

func TestSetLimactlPath(t *testing.T) {
	s, inst, first := newTestSettings(t)
	ctx := context.Background()

	if got := s.Get(ctx); got.Limactl.Binary != first.Binary() || got.LimactlSource != limactlSourceSystem || got.AppVersion != "0.1.0" {
		t.Fatalf("before: %+v", got)
	}

	// Another limactl: it is used at once, the choice is saved, and the background loops are
	// running again on the new one.
	second := limatest.New(t)
	second.BlockWatch()
	second.SetList(listRunning)
	if err := s.SetLimactlPath(second.Binary()); err != nil {
		t.Fatalf("SetLimactlPath: %v", err)
	}
	got := s.Get(ctx)
	if got.Limactl.Binary != second.Binary() || !got.Limactl.Available || got.LimactlSource != limactlSourceCustom || got.Settings.LimactlPath != second.Binary() {
		t.Errorf("after choosing a limactl: %+v", got)
	}
	if saved, err := loadSettings(inst.settingsPath); err != nil || saved.LimactlPath != second.Binary() {
		t.Errorf("saved settings: %+v, %v", saved, err)
	}
	if snap, err := inst.List(ctx); err != nil || len(snap.Instances) != 1 {
		t.Errorf("instances of the new limactl: %+v, %v", snap, err)
	}
	// With a limactl chosen here, the app does not offer to download Lima even when the chosen
	// one stops working: a download would not be used on the next start.
	if inst.limaDir = t.TempDir(); inst.limaDownload() != nil {
		t.Error("a Lima download is offered although a limactl is chosen in the settings")
	}
	eventually := time.Now().Add(5 * time.Second)
	for !strings.Contains(strings.Join(second.Calls(), "\n"), "watch --json") {
		if time.Now().After(eventually) {
			t.Fatalf("the event stream was not restarted on the new limactl; calls: %q", second.Calls())
		}
		time.Sleep(20 * time.Millisecond)
	}

	// A path that cannot be used changes nothing.
	for name, path := range map[string]string{
		"relative":       "limactl",
		"missing":        filepath.Join(t.TempDir(), "limactl"),
		"a directory":    t.TempDir(),
		"not executable": writeFile(t, "limactl", "#!/bin/sh\nexit 0\n", 0o644),
		"does not run":   writeFile(t, "limactl", "#!/bin/sh\nexit 3\n", 0o755),
	} {
		if err := s.SetLimactlPath(path); err == nil {
			t.Errorf("%s: accepted %q", name, path)
		}
		if got := s.Get(ctx); got.Limactl.Binary != second.Binary() || got.Settings.LimactlPath != second.Binary() {
			t.Errorf("%s: the limactl in use changed to %+v", name, got)
		}
	}

	// Nor does a change while an operation is in progress.
	if err := inst.beginOperation("mgmt", opStarting); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLimactlPath(first.Binary()); err == nil || !strings.Contains(err.Error(), "in progress") {
		t.Errorf("switching during an operation: %v; want a refusal", err)
	}
	inst.endOperation("mgmt")

	// Back to finding it automatically, when there is none to find: refused, and the current
	// one stays.
	inst.ignoreSystemLima, inst.limaDir = true, t.TempDir()
	if err := s.SetLimactlPath(""); err == nil || !strings.Contains(err.Error(), "stays in use") {
		t.Errorf("automatic with nothing to find: %v; want a refusal", err)
	}
	if got := s.Get(ctx); got.Limactl.Binary != second.Binary() || !got.Limactl.Available {
		t.Errorf("the app lost its limactl: %+v", got)
	}
	// The service still works after all of that.
	if err := inst.ready(); err != nil {
		t.Errorf("ready: %v", err)
	}
}

// writeFile puts a file into a new temporary directory and returns its path.
func writeFile(t *testing.T, name, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// The managed copy is told apart from one found on the system by where it is.
func TestLimactlSource(t *testing.T) {
	inst, fake, _ := newTestService(t)
	inst.limaDir = filepath.Join(t.TempDir(), "lima")
	managed := filepath.Join(inst.limaDir, "2.3.0", "bin", "limactl")
	for bin, want := range map[string]string{
		"":            "",
		fake.Binary(): limactlSourceSystem,
		managed:       limactlSourceManaged,
	} {
		if got := inst.limactlSource(bin); got != want {
			t.Errorf("limactlSource(%q) = %q, want %q", bin, got, want)
		}
	}
	inst.settings.LimactlPath = managed
	if got := inst.limactlSource(managed); got != limactlSourceCustom {
		t.Errorf("a chosen limactl inside the download directory = %q, want custom", got)
	}
}

// releaseServer answers like github.com does for <repository>/releases/latest: a redirect to
// the page of the latest tag. tags maps a repository to its tag; an empty tag redirects to the
// list of releases, as a repository without releases does.
func releaseServer(t *testing.T, tags map[string]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repository, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/releases/latest")
		tag, known := tags[repository]
		switch {
		case !ok || !known:
			http.NotFound(w, r)
		case tag == "":
			http.Redirect(w, r, "/"+repository+"/releases", http.StatusFound)
		default:
			http.Redirect(w, r, "/"+repository+"/releases/tag/"+tag, http.StatusFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestLatestRelease(t *testing.T) {
	server := releaseServer(t, map[string]string{
		"fqix/lima-desktop": "v0.2.0",
		"lima-vm/lima":      "v2.4.0-rc.1",
		"some/empty":        "",
		"some/odd":          "nightly",
	})
	ctx := context.Background()
	for repository, want := range map[string]string{"fqix/lima-desktop": "0.2.0", "lima-vm/lima": "2.4.0-rc.1"} {
		if got, err := latestRelease(ctx, server.Client(), server.URL, repository); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", repository, got, err, want)
		}
	}
	for name, repository := range map[string]string{"no releases": "some/empty", "tag is not a version": "some/odd", "unknown repository": "some/missing"} {
		if got, err := latestRelease(ctx, server.Client(), server.URL, repository); err == nil {
			t.Errorf("%s: got %q, want an error", name, got)
		}
	}

	// A server that is down is an error, not a hang.
	server.Close()
	if got, err := latestRelease(ctx, &http.Client{}, server.URL, "fqix/lima-desktop"); err == nil {
		t.Errorf("server down: got %q, want an error", got)
	}
}

func TestCheckUpdates(t *testing.T) {
	s, inst, _ := newTestSettings(t)
	ctx := context.Background()
	limactl, err := inst.client.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	// Nothing has been looked up yet.
	if got := s.Updates(ctx); got.App.Current != "0.1.0" || got.App.Latest != "" || got.App.Available || got.CheckedAt != nil || got.Lima.Current != limactl {
		t.Fatalf("before the first check: %+v", got)
	}

	// A newer app, and Lima at the version in use.
	server := releaseServer(t, map[string]string{appRepository: "v0.2.0", limaRepository: "v" + limactl})
	s.http, s.baseURL = server.Client(), server.URL
	got, err := s.CheckUpdates()
	if err != nil {
		t.Fatalf("CheckUpdates: %v", err)
	}
	if !got.App.Available || got.App.Latest != "0.2.0" || got.App.URL != server.URL+"/fqix/lima-desktop/releases/tag/v0.2.0" {
		t.Errorf("app: %+v", got.App)
	}
	if got.Lima.Available || got.Lima.Latest != limactl {
		t.Errorf("lima: %+v", got.Lima)
	}
	if got.CheckedAt == nil || !got.CheckedAt.Equal(now) || got.Checking || got.Error != "" {
		t.Errorf("status: %+v", got)
	}
	// It is remembered: a restart shows it without asking again.
	if saved, err := loadSettings(inst.settingsPath); err != nil || saved.Updates.App != "0.2.0" || !saved.Updates.CheckedAt.Equal(now) {
		t.Errorf("saved: %+v, %v", saved, err)
	}

	// A failed lookup keeps what was known, and says why it failed.
	failing := releaseServer(t, map[string]string{appRepository: "v0.3.0"})
	s.http, s.baseURL = failing.Client(), failing.URL
	later := now.Add(time.Hour)
	s.now = func() time.Time { return later }
	got, err = s.CheckUpdates()
	if err == nil || got.Error == "" {
		t.Errorf("one lookup failing: %+v, %v; want an error", got, err)
	}
	if got.App.Latest != "0.3.0" || got.Lima.Latest != limactl || got.CheckedAt == nil || !got.CheckedAt.Equal(now) {
		t.Errorf("after a partial failure: %+v", got)
	}
}

// The check at start-up runs when automatic checks are on and the latest one is a day old.
func TestAutomaticUpdateCheck(t *testing.T) {
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	for name, tt := range map[string]struct {
		auto      bool
		checkedAt time.Time
		want      bool
	}{
		"never checked":   {true, time.Time{}, true},
		"a day ago":       {true, now.Add(-24 * time.Hour), true},
		"an hour ago":     {true, now.Add(-time.Hour), false},
		"turned off":      {false, time.Time{}, false},
		"off and overdue": {false, now.Add(-72 * time.Hour), false},
	} {
		s, inst, _ := newTestSettings(t)
		var asked int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked++
			http.Redirect(w, r, strings.TrimSuffix(r.URL.Path, "/latest")+"/tag/v9.9.9", http.StatusFound)
		}))
		s.http, s.baseURL = server.Client(), server.URL
		s.now = func() time.Time { return now }
		if err := inst.updateSettings(func(settings *Settings) {
			settings.AutoCheckUpdates = tt.auto
			settings.Updates.CheckedAt = tt.checkedAt
		}); err != nil {
			t.Fatal(err)
		}

		if err := s.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
			t.Fatal(err)
		}
		_ = s.ServiceShutdown()
		server.Close()
		if (asked > 0) != tt.want {
			t.Errorf("%s: %d lookups, want a check: %v", name, asked, tt.want)
		}
	}
}

func TestSetAutoCheckUpdates(t *testing.T) {
	s, inst, _ := newTestSettings(t)
	if err := s.SetAutoCheckUpdates(false); err != nil {
		t.Fatal(err)
	}
	if saved, err := loadSettings(inst.settingsPath); err != nil || saved.AutoCheckUpdates {
		t.Errorf("saved: %+v, %v", saved, err)
	}

	// A change that cannot be saved is not applied either.
	inst.settingsPath = filepath.Join(writeFile(t, "file", "", 0o644), "settings.json")
	if err := s.SetAutoCheckUpdates(true); err == nil {
		t.Error("saving below a regular file succeeded")
	}
	if s.Get(context.Background()).Settings.AutoCheckUpdates {
		t.Error("the setting changed although it could not be saved")
	}
}

// The version is read from the real build/config.yml the way the binary embeds it.
func TestAppVersion(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "build", "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	version := AppVersion(string(data))
	if !releaseTagRE.MatchString(version) {
		t.Errorf("version read from build/config.yml = %q, want something like 1.2.3", version)
	}
	if lima.CompareVersions(version, version) != 0 {
		t.Errorf("%q does not compare equal to itself", version)
	}
	if got := AppVersion("version: '3'\ninfo:\n  productName: \"x\"\n"); got != "" {
		t.Errorf("without a version: %q", got)
	}
}
