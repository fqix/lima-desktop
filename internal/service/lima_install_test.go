package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

// limaArchive builds an archive laid out like the official release, in which limactl is a fake
// script for the tests.
func limaArchive(t *testing.T) []byte {
	t.Helper()
	script, err := os.ReadFile(limatest.New(t).Binary())
	if err != nil {
		t.Fatalf("read the fake limactl: %v", err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	files := []struct {
		name    string
		content []byte
		mode    int64
	}{
		{"./bin/limactl", script, 0o755},
		// Makes watch of the fake limactl never exit, like the real one.
		{"./bin/watch-block", nil, 0o644},
	}
	for _, f := range files {
		if err := w.WriteHeader(&tar.Header{Name: f.name, Typeflag: tar.TypeReg, Mode: f.mode, Size: int64(len(f.content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// newServiceWithoutLimactl returns a service that finds no limactl, with the download address
// pointing at handler.
func newServiceWithoutLimactl(t *testing.T, archive []byte, handler http.HandlerFunc) (*InstanceService, *recorder) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake limactl is a shell script")
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	sum := sha256.Sum256(archive)

	rec := newRecorder()
	s := NewInstanceService()
	s.emit = rec.emit
	s.initErr = lima.ErrNotFound
	s.limaDir = filepath.Join(t.TempDir(), "lima")
	s.release = lima.Release{
		Version: "9.9.9",
		BaseURL: server.URL,
		Assets: map[string]lima.Asset{
			runtime.GOOS + "/" + runtime.GOARCH: {Name: "lima-9.9.9-Test.tar.gz", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(archive))},
		},
	}
	t.Cleanup(func() {
		if err := s.ServiceShutdown(); err != nil {
			t.Errorf("ServiceShutdown = %v", err)
		}
	})
	return s, rec
}

func installPhases(rec *recorder) []string {
	var phases []string
	for _, e := range rec.named(eventLimaInstall) {
		phase := e.data.(LimaInstallProgress).Phase
		if len(phases) == 0 || phases[len(phases)-1] != phase {
			phases = append(phases, phase)
		}
	}
	return phases
}

func TestInstallLimaStartsUsingTheDownload(t *testing.T) {
	archive := limaArchive(t)
	s, rec := newServiceWithoutLimactl(t, archive, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	ctx := context.Background()

	before := s.Info(ctx)
	wantDownload := LimaDownload{
		Version: "9.9.9",
		Size:    int64(len(archive)),
		URL:     s.release.BaseURL + "/v9.9.9/lima-9.9.9-Test.tar.gz",
		Dir:     filepath.Join(s.limaDir, "9.9.9"),
	}
	if before.Available || before.Installing || before.Download == nil || *before.Download != wantDownload {
		t.Fatalf("Info before the install = %+v (download %+v), want download %+v", before, before.Download, wantDownload)
	}
	if before.Platform != runtime.GOOS+"/"+runtime.GOARCH {
		t.Errorf("Platform = %q", before.Platform)
	}

	if err := s.InstallLima(ctx); err != nil {
		t.Fatalf("InstallLima: %v", err)
	}

	if got, want := installPhases(rec), []string{lima.InstallDownloading, lima.InstallExtracting, installDone}; !equalStrings(got, want) {
		t.Errorf("install phases = %v, want %v", got, want)
	}
	// The progress report of the finished download is always pushed, so that the progress bar in
	// the UI reaches the end.
	var sawComplete bool
	for _, e := range rec.named(eventLimaInstall) {
		p := e.data.(LimaInstallProgress)
		if p.Phase == lima.InstallDownloading && p.Total == int64(len(archive)) && p.Done == p.Total {
			sawComplete = true
		}
	}
	if !sawComplete {
		t.Error("no progress event reported the finished download")
	}

	after := s.Info(ctx)
	wantBinary := filepath.Join(s.limaDir, "9.9.9", "bin", "limactl")
	if !after.Available || after.Binary != wantBinary || after.Version != "9.9.9" || after.Error != "" || after.Installing {
		t.Errorf("Info after the install = %+v", after)
	}
	// The service works without a restart: the list can be read and the background loops are
	// already pushing.
	if _, err := s.List(ctx); err != nil {
		t.Errorf("List after the install: %v", err)
	}
	rec.waitFor(t, "the first snapshot", func() bool { return len(rec.named(eventInstancesChanged)) >= 1 })

	if err := s.InstallLima(ctx); err == nil {
		t.Error("InstallLima succeeded although limactl is already available")
	}
}

// putManagedLimactl puts a limactl of the given version into the download directory.
func putManagedLimactl(t *testing.T, s *InstanceService, version string, script []byte) string {
	t.Helper()
	bin := filepath.Join(s.limaDir, version, "bin", "limactl")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, script, 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestInstallLimaAdoptsAnExistingDownload(t *testing.T) {
	var requests atomic.Int32
	s, rec := newServiceWithoutLimactl(t, nil, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "must not be downloaded again", http.StatusInternalServerError)
	})
	// After the app started, another process installed Lima.
	script, err := os.ReadFile(limatest.New(t).Binary())
	if err != nil {
		t.Fatal(err)
	}
	existing := putManagedLimactl(t, s, "9.9.9", script)
	if err := os.WriteFile(filepath.Join(filepath.Dir(existing), "watch-block"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := s.InstallLima(context.Background()); err != nil {
		t.Fatalf("InstallLima: %v", err)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("downloaded %d time(s) although a working copy was already there", n)
	}
	if info := s.Info(context.Background()); !info.Available || info.Binary != existing {
		t.Errorf("Info = %+v, want the existing copy %s", info, existing)
	}
	if got, want := installPhases(rec), []string{installDone}; !equalStrings(got, want) {
		t.Errorf("install phases = %v, want %v", got, want)
	}
}

func TestInstallLimaReplacesABrokenDownload(t *testing.T) {
	archive := limaArchive(t)
	s, _ := newServiceWithoutLimactl(t, archive, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	// The directory of the same version exists, but the limactl in it does not run.
	broken := putManagedLimactl(t, s, "9.9.9", []byte("#!/bin/sh\nexit 1\n"))

	if err := s.InstallLima(context.Background()); err != nil {
		t.Fatalf("InstallLima: %v", err)
	}
	if info := s.Info(context.Background()); !info.Available || info.Binary != broken || info.Version != "9.9.9" {
		t.Errorf("Info = %+v, want the freshly downloaded limactl at %s", info, broken)
	}
}

func TestInstallLimaFailureCanBeRetried(t *testing.T) {
	archive := limaArchive(t)
	var broken atomic.Bool
	broken.Store(true)
	s, rec := newServiceWithoutLimactl(t, archive, func(w http.ResponseWriter, r *http.Request) {
		if broken.Load() {
			http.Error(w, "boom", http.StatusBadGateway)
			return
		}
		_, _ = w.Write(archive)
	})
	ctx := context.Background()

	err := s.InstallLima(ctx)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("InstallLima = %v, want the HTTP status", err)
	}
	events := rec.named(eventLimaInstall)
	last := events[len(events)-1].data.(LimaInstallProgress)
	if last.Phase != installFailed || last.Error != err.Error() {
		t.Errorf("last event = %+v, want failed with %q", last, err)
	}
	if info := s.Info(ctx); info.Available || info.Installing || info.Download == nil {
		t.Errorf("Info after a failed install = %+v", info)
	}
	if _, err := s.List(ctx); !errors.Is(err, lima.ErrNotFound) {
		t.Errorf("List after a failed install = %v, want ErrNotFound", err)
	}

	broken.Store(false)
	if err := s.InstallLima(ctx); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if info := s.Info(ctx); !info.Available {
		t.Errorf("Info after the retry = %+v", info)
	}
}

func TestInstallLimaCancel(t *testing.T) {
	archive := limaArchive(t)
	s, rec := newServiceWithoutLimactl(t, archive, func(w http.ResponseWriter, r *http.Request) {
		// Send half and then stall until the request is cancelled.
		_, _ = w.Write(archive[:len(archive)/2])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx := context.Background()

	result := make(chan error, 1)
	go func() { result <- s.InstallLima(ctx) }()
	rec.waitFor(t, "the download to start", func() bool { return len(rec.named(eventLimaInstall)) >= 1 })

	if info := s.Info(ctx); !info.Installing {
		t.Errorf("Info during the download = %+v, want installing", info)
	}
	if err := s.InstallLima(ctx); err == nil || !strings.Contains(err.Error(), "already being downloaded") {
		t.Errorf("second InstallLima = %v, want a refusal", err)
	}

	s.CancelLimaInstall()
	select {
	case err := <-result:
		if err != nil {
			t.Errorf("InstallLima after cancelling = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("InstallLima did not return after cancelling")
	}

	events := rec.named(eventLimaInstall)
	if last := events[len(events)-1].data.(LimaInstallProgress); last.Phase != installCancelled {
		t.Errorf("last event = %+v, want cancelled", last)
	}
	if info := s.Info(ctx); info.Available || info.Installing {
		t.Errorf("Info after cancelling = %+v", info)
	}
	if entries, _ := os.ReadDir(s.limaDir); len(entries) != 0 {
		t.Errorf("left behind after cancelling: %v", entries)
	}
	// Cancelling while no download is in progress does nothing.
	s.CancelLimaInstall()
}

func TestShutdownCancelsInstall(t *testing.T) {
	archive := limaArchive(t)
	s, rec := newServiceWithoutLimactl(t, archive, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive[:len(archive)/2])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})

	result := make(chan error, 1)
	go func() { result <- s.InstallLima(context.Background()) }()
	rec.waitFor(t, "the download to start", func() bool { return len(rec.named(eventLimaInstall)) >= 1 })

	if err := s.ServiceShutdown(); err != nil {
		t.Errorf("ServiceShutdown = %v", err)
	}
	select {
	case <-result:
	case <-time.After(10 * time.Second):
		t.Fatal("InstallLima did not return after shutdown")
	}
	if err := s.InstallLima(context.Background()); err == nil {
		t.Error("InstallLima succeeded after shutdown")
	}
}

func TestInstallLimaRefusedWithoutDownload(t *testing.T) {
	s, _, _ := newTestService(t)
	if err := s.InstallLima(context.Background()); err == nil || !strings.Contains(err.Error(), "already available") {
		t.Errorf("InstallLima with limactl present = %v", err)
	}

	missing := NewInstanceService()
	missing.initErr = lima.ErrNotFound
	missing.limaDir = t.TempDir()
	missing.releaseErr = errors.New("bad release file")
	if info := missing.Info(context.Background()); info.Download != nil || !strings.Contains(info.Error, "bad release file") {
		t.Errorf("Info with a broken release file = %+v", info)
	}
	if err := missing.InstallLima(context.Background()); err == nil || !strings.Contains(err.Error(), "bad release file") {
		t.Errorf("InstallLima with a broken release file = %v", err)
	}

	// When there is no file for the current platform, no download is offered.
	missing.releaseErr = nil
	missing.release = lima.Release{Version: "9.9.9", BaseURL: "https://example.invalid", Assets: map[string]lima.Asset{}}
	if info := missing.Info(context.Background()); info.Download != nil {
		t.Errorf("Info without an asset for this platform = %+v", info.Download)
	}
}

func TestFindClientCanIgnoreSystemLima(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake limactl is a shell script")
	}
	system := limatest.New(t)
	t.Setenv("PATH", filepath.Dir(system.Binary()))

	s := NewInstanceService()
	s.limaDir = t.TempDir()
	client, err := s.findClient()
	if err != nil || client.Binary() != system.Binary() {
		t.Fatalf("findClient = %v, %v; want the one on PATH", client, err)
	}
	s.ignoreSystemLima = true
	if _, err := s.findClient(); !errors.Is(err, lima.ErrNotFound) {
		t.Fatalf("findClient ignoring the system = %v, want ErrNotFound", err)
	}

	managed := filepath.Join(s.limaDir, "1.0.0", "bin", "limactl")
	if err := os.MkdirAll(filepath.Dir(managed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(managed, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	client, err = s.findClient()
	if err != nil || client.Binary() != managed {
		t.Errorf("findClient ignoring the system = %v, %v; want %s", client, err, managed)
	}
}

func TestLimaInstallDir(t *testing.T) {
	home := t.TempDir()
	// os.UserHomeDir reads HOME on Unix and USERPROFILE on Windows.
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	if got, want := mustInstallDir(t, "linux"), filepath.Join(home, "data", "lima-desktop", "lima"); got != want {
		t.Errorf("linux with XDG_DATA_HOME = %q, want %q", got, want)
	}
	for _, invalid := range []string{"", "relative/data"} {
		t.Setenv("XDG_DATA_HOME", invalid)
		if got, want := mustInstallDir(t, "linux"), filepath.Join(home, ".local", "share", "lima-desktop", "lima"); got != want {
			t.Errorf("linux with XDG_DATA_HOME=%q = %q, want %q", invalid, got, want)
		}
	}

	t.Setenv("LocalAppData", filepath.Join(home, "AppData", "Local"))
	if got, want := mustInstallDir(t, "windows"), filepath.Join(home, "AppData", "Local", "lima-desktop", "lima"); got != want {
		t.Errorf("windows = %q, want %q", got, want)
	}

	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mustInstallDir(t, "darwin"), filepath.Join(config, "lima-desktop", "lima"); got != want {
		t.Errorf("darwin = %q, want %q", got, want)
	}
}

func mustInstallDir(t *testing.T, goos string) string {
	t.Helper()
	dir, err := limaInstallDir(goos)
	if err != nil {
		t.Fatalf("limaInstallDir(%s): %v", goos, err)
	}
	return dir
}

func TestConfigureLimaReadsEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	write := func(content string) string {
		t.Helper()
		path := filepath.Join(dir, "release.json")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	custom := lima.Release{
		Version: "1.2.3",
		BaseURL: "https://mirror.example.com/lima",
		Assets:  map[string]lima.Asset{"linux/amd64": {Name: "lima.tar.gz", SHA256: strings.Repeat("a", 64), Size: 7}},
	}
	data, err := json.Marshal(custom)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(envLimaRelease, "")
	t.Setenv(envIgnoreSystemLima, "")
	s := NewInstanceService()
	s.configureLima()
	if s.release.Version != lima.DefaultRelease.Version || s.releaseErr != nil || s.ignoreSystemLima || s.limaDir == "" {
		t.Errorf("defaults: release %q, err %v, ignore %v, dir %q", s.release.Version, s.releaseErr, s.ignoreSystemLima, s.limaDir)
	}

	t.Setenv(envLimaRelease, write(string(data)))
	t.Setenv(envIgnoreSystemLima, "1")
	s = NewInstanceService()
	s.configureLima()
	if s.releaseErr != nil || s.release.Version != "1.2.3" || s.release.BaseURL != custom.BaseURL || s.release.Assets["linux/amd64"] != custom.Assets["linux/amd64"] || !s.ignoreSystemLima {
		t.Errorf("custom release: %+v, err %v, ignore %v", s.release, s.releaseErr, s.ignoreSystemLima)
	}

	for name, content := range map[string]string{
		"not JSON":        "{",
		"invalid release": `{"version":"../x","baseURL":"https://example.com","assets":{}}`,
	} {
		t.Setenv(envLimaRelease, write(content))
		s = NewInstanceService()
		s.configureLima()
		if s.releaseErr == nil || !strings.Contains(s.releaseErr.Error(), envLimaRelease) {
			t.Errorf("%s: releaseErr = %v", name, s.releaseErr)
		}
	}

	t.Setenv(envLimaRelease, filepath.Join(dir, "missing.json"))
	s = NewInstanceService()
	s.configureLima()
	if s.releaseErr == nil {
		t.Error("a missing release file was accepted")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
