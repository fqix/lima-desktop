package lima

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// archiveEntry is one entry of a test archive; a non-empty link makes it a symlink, hard set
// to true a hard link.
type archiveEntry struct {
	name    string
	content string
	mode    int64
	link    string
	hard    bool
}

const fakeLimactl = "#!/bin/sh\necho limactl version 9.9.9\n"

// limaLayout mimics the layout of the official archive: entries have a ./ prefix, and the
// documentation directory has a symlink to the templates directory.
func limaLayout() []archiveEntry {
	return []archiveEntry{
		{name: "./"},
		{name: "./bin/"},
		{name: "./bin/" + executableName(runtime.GOOS), content: fakeLimactl, mode: 0o755},
		{name: "./share/lima/templates/default.yaml", content: "images: []\n", mode: 0o644},
		{name: "./share/doc/lima/templates", link: "../../lima/templates"},
	}
}

func tarGz(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for _, e := range entries {
		header := &tar.Header{Name: e.name, Mode: e.mode}
		switch {
		case e.hard:
			header.Typeflag, header.Linkname = tar.TypeLink, e.link
		case e.link != "":
			header.Typeflag, header.Linkname = tar.TypeSymlink, e.link
		case strings.HasSuffix(e.name, "/"):
			header.Typeflag, header.Mode = tar.TypeDir, 0o755
		default:
			header.Typeflag, header.Size = tar.TypeReg, int64(len(e.content))
		}
		if err := w.WriteHeader(header); err != nil {
			t.Fatalf("write tar header %q: %v", e.name, err)
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := w.Write([]byte(e.content)); err != nil {
				t.Fatalf("write tar entry %q: %v", e.name, err)
			}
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

func zipArchive(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		content := e.content
		switch {
		case e.link != "":
			header.SetMode(os.ModeSymlink | 0o777)
			content = e.link
		case strings.HasSuffix(e.name, "/"):
			header.SetMode(os.ModeDir | 0o755)
		default:
			header.SetMode(os.FileMode(e.mode))
		}
		out, err := w.CreateHeader(header)
		if err != nil {
			t.Fatalf("write zip entry %q: %v", e.name, err)
		}
		if _, err := out.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry %q: %v", e.name, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// releaseFor returns release information for the current platform only, with the file served
// by server.
func releaseFor(server *httptest.Server, name string, data []byte) Release {
	sum := sha256.Sum256(data)
	return Release{
		Version: "9.9.9",
		BaseURL: server.URL,
		Assets: map[string]Asset{
			runtime.GOOS + "/" + runtime.GOARCH: {Name: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))},
		},
	}
}

func serve(t *testing.T, data []byte) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(data)
	}))
	t.Cleanup(server.Close)
	return server
}

// assertNothingInstalled checks that a failed install left no version directory and no
// temporary files behind.
func assertNothingInstalled(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read %s: %v", root, err)
	}
	for _, entry := range entries {
		t.Errorf("left behind after a failed install: %s", entry.Name())
	}
	if bin, ok := InstalledBinary(root); ok {
		t.Errorf("InstalledBinary found %s after a failed install", bin)
	}
}

func TestInstallTarGz(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake limactl is a shell script")
	}
	data := tarGz(t, limaLayout())
	var requested string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.Path
		_, _ = w.Write(data)
	}))
	defer server.Close()
	release := releaseFor(server, "lima-9.9.9-Test.tar.gz", data)
	root := filepath.Join(t.TempDir(), "with space", "lima")

	var progress []InstallProgress
	bin, err := Install(context.Background(), release, root, func(p InstallProgress) { progress = append(progress, p) })
	if err != nil {
		t.Fatalf("Install: %v", err)
	}

	if want := "/v9.9.9/lima-9.9.9-Test.tar.gz"; requested != want {
		t.Errorf("requested %q, want %q", requested, want)
	}
	if want := filepath.Join(root, "9.9.9", "bin", "limactl"); bin != want {
		t.Errorf("Install returned %q, want %q", bin, want)
	}
	version, err := NewClientWithBinary(bin).Version(context.Background())
	if err != nil || version != "9.9.9" {
		t.Errorf("running the installed limactl: version %q, err %v", version, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "9.9.9", "share", "doc", "lima", "templates", "default.yaml")); err != nil || string(got) != "images: []\n" {
		t.Errorf("reading a template through the symlink: %q, %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(root, "9.9.9", "share", "lima", "templates", "default.yaml")); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("template file: %v, %v", info, err)
	}
	if found, ok := InstalledBinary(root); !ok || found != bin {
		t.Errorf("InstalledBinary = %q, %v", found, ok)
	}

	// Progress: the download goes from 0 to the file size, then extraction begins.
	if len(progress) < 3 {
		t.Fatalf("progress = %+v", progress)
	}
	first, last := progress[0], progress[len(progress)-1]
	if first.Phase != InstallDownloading || first.Done != 0 || first.Total != int64(len(data)) {
		t.Errorf("first progress = %+v", first)
	}
	if last.Phase != InstallExtracting {
		t.Errorf("last progress = %+v", last)
	}
	if done := progress[len(progress)-2]; done.Phase != InstallDownloading || done.Done != int64(len(data)) {
		t.Errorf("final download progress = %+v", done)
	}

	// After the install the directory holds the version directory only, and no temporary files.
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 || entries[0].Name() != "9.9.9" {
		t.Errorf("entries under root = %v", entries)
	}
}

func TestInstallZip(t *testing.T) {
	entries := []archiveEntry{
		{name: "bin/"},
		{name: "bin/" + executableName(runtime.GOOS), content: fakeLimactl, mode: 0o755},
		{name: "share/lima/templates/default.yaml", content: "images: []\n", mode: 0o644},
		{name: "share/doc/lima/templates", link: "../../lima/templates"},
	}
	data := zipArchive(t, entries)
	release := releaseFor(serve(t, data), "lima-9.9.9-Test.zip", data)
	root := t.TempDir()

	bin, err := Install(context.Background(), release, root, nil)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !isExecutable(bin) {
		t.Errorf("%s is not executable", bin)
	}
	if _, err := os.Stat(filepath.Join(root, "9.9.9", "share", "lima", "templates", "default.yaml")); err != nil {
		t.Errorf("template missing: %v", err)
	}
}

func TestInstallReplacesExistingVersion(t *testing.T) {
	data := tarGz(t, limaLayout())
	release := releaseFor(serve(t, data), "lima.tar.gz", data)
	root := t.TempDir()
	// A directory of the same version left by an earlier run, without limactl in it.
	if err := os.MkdirAll(filepath.Join(root, "9.9.9", "leftover"), 0o755); err != nil {
		t.Fatal(err)
	}

	bin, err := Install(context.Background(), release, root, nil)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !isExecutable(bin) {
		t.Errorf("%s is not executable", bin)
	}
	if _, err := os.Stat(filepath.Join(root, "9.9.9", "leftover")); !os.IsNotExist(err) {
		t.Errorf("the old directory was not replaced: %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 {
		t.Errorf("entries under root = %v", entries)
	}
}

func TestInstallRejectsWrongChecksum(t *testing.T) {
	data := tarGz(t, limaLayout())
	release := releaseFor(serve(t, data), "lima.tar.gz", data)
	asset := release.Assets[runtime.GOOS+"/"+runtime.GOARCH]
	asset.SHA256 = strings.Repeat("0", 64)
	release.Assets[runtime.GOOS+"/"+runtime.GOARCH] = asset
	root := t.TempDir()

	_, err := Install(context.Background(), release, root, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("Install = %v, want a checksum mismatch", err)
	}
	assertNothingInstalled(t, root)
}

func TestInstallRejectsOversizedDownload(t *testing.T) {
	data := tarGz(t, limaLayout())
	release := releaseFor(serve(t, data), "lima.tar.gz", data)
	asset := release.Assets[runtime.GOOS+"/"+runtime.GOARCH]
	asset.Size = 10
	release.Assets[runtime.GOOS+"/"+runtime.GOARCH] = asset
	root := t.TempDir()

	_, err := Install(context.Background(), release, root, nil)
	if err == nil || !strings.Contains(err.Error(), "larger than the expected") {
		t.Fatalf("Install = %v, want a size error", err)
	}
	assertNothingInstalled(t, root)
}

func TestInstallReportsHTTPStatus(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	release := releaseFor(server, "lima.tar.gz", nil)
	root := t.TempDir()

	_, err := Install(context.Background(), release, root, nil)
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), server.URL) {
		t.Fatalf("Install = %v, want the status and the address", err)
	}
	assertNothingInstalled(t, root)
}

// slowServer sends part of the content and then never sends the rest, until the request is
// cancelled.
func slowServer(t *testing.T, data []byte, started chan<- struct{}) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		_, _ = w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		if started != nil {
			close(started)
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	return server
}

func TestInstallCanBeCancelled(t *testing.T) {
	data := tarGz(t, limaLayout())
	started := make(chan struct{})
	release := releaseFor(slowServer(t, data, started), "lima.tar.gz", data)
	root := t.TempDir()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	_, err := Install(ctx, release, root, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Install = %v, want context.Canceled", err)
	}
	assertNothingInstalled(t, root)
}

func TestInstallDetectsStalledDownload(t *testing.T) {
	old := downloadStallTimeout
	downloadStallTimeout = 200 * time.Millisecond
	t.Cleanup(func() { downloadStallTimeout = old })

	data := tarGz(t, limaLayout())
	release := releaseFor(slowServer(t, data, nil), "lima.tar.gz", data)
	root := t.TempDir()

	_, err := Install(context.Background(), release, root, nil)
	if !errors.Is(err, errDownloadStalled) {
		t.Fatalf("Install = %v, want errDownloadStalled", err)
	}
	assertNothingInstalled(t, root)
}

func TestInstallRejectsUnsafeArchives(t *testing.T) {
	limactl := archiveEntry{name: "bin/" + executableName(runtime.GOOS), content: fakeLimactl, mode: 0o755}
	cases := map[string][]archiveEntry{
		"parent path":         {limactl, {name: "../escaped", content: "x", mode: 0o644}},
		"nested parent path":  {limactl, {name: "share/../../escaped", content: "x", mode: 0o644}},
		"absolute path":       {limactl, {name: "/tmp/lima-desktop-escaped", content: "x", mode: 0o644}},
		"absolute symlink":    {limactl, {name: "link", link: "/etc"}},
		"escaping symlink":    {limactl, {name: "share/link", link: "../../outside"}},
		"write through link":  {limactl, {name: "link", link: ".."}, {name: "link/escaped", content: "x", mode: 0o644}},
		"hard link":           {limactl, {name: "hard", link: "bin/limactl", hard: true}},
		"no limactl":          {{name: "share/readme", content: "x", mode: 0o644}},
		"limactl not runable": {{name: "bin/limactl", content: fakeLimactl, mode: 0o644}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && name == "limactl not runable" {
				t.Skip("Windows has no executable bit")
			}
			data := tarGz(t, entries)
			release := releaseFor(serve(t, data), "lima.tar.gz", data)
			parent := t.TempDir()
			root := filepath.Join(parent, "lima")

			if _, err := Install(context.Background(), release, root, nil); err == nil {
				t.Fatal("Install succeeded")
			}
			assertNothingInstalled(t, root)
			// Nothing may appear outside the extraction directory.
			if entries, _ := os.ReadDir(parent); len(entries) != 1 {
				t.Errorf("entries next to the install root = %v", entries)
			}
		})
	}
}

func TestInstallUnsupportedPlatform(t *testing.T) {
	release := Release{Version: "9.9.9", BaseURL: "https://example.invalid", Assets: map[string]Asset{}}
	root := filepath.Join(t.TempDir(), "lima")
	_, err := Install(context.Background(), release, root, nil)
	if err == nil || !strings.Contains(err.Error(), runtime.GOOS+"/"+runtime.GOARCH) {
		t.Fatalf("Install = %v, want an error naming the platform", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("root was created: %v", err)
	}
}

func TestInstalledBinaryPicksHighestVersion(t *testing.T) {
	root := t.TempDir()
	put := func(dir string, mode os.FileMode) {
		t.Helper()
		bin := filepath.Join(root, dir, "bin", executableName(runtime.GOOS))
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, []byte(fakeLimactl), mode); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := InstalledBinary(root); ok {
		t.Error("found a binary in an empty directory")
	}
	if _, ok := InstalledBinary(""); ok {
		t.Error("found a binary without a directory")
	}
	if _, ok := InstalledBinary(filepath.Join(root, "missing")); ok {
		t.Error("found a binary in a missing directory")
	}

	put("2.9.0", 0o755)
	put("2.10.0", 0o755)
	// The temporary directory of a half-finished install does not count.
	put(".extract-123", 0o755)
	if err := os.MkdirAll(filepath.Join(root, "3.0.0", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, ok := InstalledBinary(root)
	want := filepath.Join(root, "2.10.0", "bin", executableName(runtime.GOOS))
	if !ok || got != want {
		t.Errorf("InstalledBinary = %q, %v; want %q", got, ok, want)
	}
}

func TestFindBinaryPrefersSystemOverManaged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake limactl is a shell script")
	}
	old := unixFallbackDirs
	t.Cleanup(func() { unixFallbackDirs = old })

	put := func(dir string) string {
		t.Helper()
		bin := filepath.Join(dir, "limactl")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, []byte(fakeLimactl), 0o755); err != nil {
			t.Fatal(err)
		}
		return bin
	}
	empty := t.TempDir()
	managedRoot := t.TempDir()
	t.Setenv("PATH", empty)
	unixFallbackDirs = nil

	if _, err := FindBinary(managedRoot); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindBinary with nothing installed = %v, want ErrNotFound", err)
	}
	if _, err := FindBinary(""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindBinary without a managed directory = %v, want ErrNotFound", err)
	}

	managed := put(filepath.Join(managedRoot, "9.9.9", "bin"))
	if got, err := FindBinary(managedRoot); err != nil || got != managed {
		t.Errorf("FindBinary = %q, %v; want the managed copy %q", got, err, managed)
	}

	fallback := put(t.TempDir())
	unixFallbackDirs = []string{filepath.Dir(fallback)}
	if got, err := FindBinary(managedRoot); err != nil || got != fallback {
		t.Errorf("FindBinary = %q, %v; want the one in a usual location %q", got, err, fallback)
	}

	onPath := put(t.TempDir())
	t.Setenv("PATH", filepath.Dir(onPath))
	if got, err := FindBinary(managedRoot); err != nil || got != onPath {
		t.Errorf("FindBinary = %q, %v; want the one on PATH %q", got, err, onPath)
	}
}

func TestReleaseValidate(t *testing.T) {
	if err := DefaultRelease.Validate(); err != nil {
		t.Errorf("DefaultRelease: %v", err)
	}
	for _, platform := range []string{"darwin/arm64", "darwin/amd64", "linux/arm64", "linux/amd64", "windows/amd64", "windows/arm64"} {
		goos, goarch, _ := strings.Cut(platform, "/")
		asset, ok := DefaultRelease.Asset(goos, goarch)
		if !ok {
			t.Errorf("DefaultRelease has no asset for %s", platform)
			continue
		}
		if !strings.Contains(asset.Name, DefaultRelease.Version) || asset.Size <= 0 {
			t.Errorf("asset for %s = %+v", platform, asset)
		}
	}
	asset, _ := DefaultRelease.Asset("darwin", "arm64")
	if got, want := DefaultRelease.URL(asset), "https://github.com/lima-vm/lima/releases/download/v2.3.0/lima-2.3.0-Darwin-arm64.tar.gz"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}

	valid := func() Release {
		return Release{Version: "1.2.3", BaseURL: "https://example.com/dl/", Assets: map[string]Asset{
			"linux/amd64": {Name: "lima.tar.gz", SHA256: strings.Repeat("a", 64)},
		}}
	}
	if err := valid().Validate(); err != nil {
		t.Errorf("valid release: %v", err)
	}
	if got, want := valid().URL(valid().Assets["linux/amd64"]), "https://example.com/dl/v1.2.3/lima.tar.gz"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
	invalid := map[string]func(*Release){
		"empty version":      func(r *Release) { r.Version = "" },
		"version with slash": func(r *Release) { r.Version = "../1.2.3" },
		"version with dots":  func(r *Release) { r.Version = "1..2" },
		"hidden version":     func(r *Release) { r.Version = ".1" },
		"file address":       func(r *Release) { r.BaseURL = "file:///tmp" },
		"name with directory": func(r *Release) {
			r.Assets["linux/amd64"] = Asset{Name: "a/lima.tar.gz", SHA256: strings.Repeat("a", 64)}
		},
		"unknown archive": func(r *Release) { r.Assets["linux/amd64"] = Asset{Name: "lima.exe", SHA256: strings.Repeat("a", 64)} },
		"short checksum":  func(r *Release) { r.Assets["linux/amd64"] = Asset{Name: "lima.tar.gz", SHA256: "abc"} },
		"uppercase checksum": func(r *Release) {
			r.Assets["linux/amd64"] = Asset{Name: "lima.tar.gz", SHA256: strings.Repeat("A", 64)}
		},
	}
	for name, mutate := range invalid {
		release := valid()
		mutate(&release)
		if err := release.Validate(); err == nil {
			t.Errorf("%s: Validate accepted %+v", name, release)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	ordered := []string{"1.9.9", "2.0.0", "2.3.0", "2.3.1", "2.4.0-beta1", "2.4.0-rc1", "2.4.0", "2.10.0", "2.10.0.1", "10.0.0"}
	for i := range ordered {
		for j := range ordered {
			got := compareVersions(ordered[i], ordered[j])
			switch {
			case i < j && got >= 0, i > j && got <= 0, i == j && got != 0:
				t.Errorf("compareVersions(%q, %q) = %d", ordered[i], ordered[j], got)
			}
		}
	}
}

func TestBuildEnvOnWindows(t *testing.T) {
	// No drive letters in the directory names: the test also runs on Unix, where the separator is
	// a colon.
	sep := string(os.PathListSeparator)
	env := buildEnvFor("windows", []string{"SystemRoot=\\Windows", "Path=\\tools" + sep + "\\bin"}, "\\lima\\bin")
	var paths []string
	for _, kv := range env {
		if key, _, _ := strings.Cut(kv, "="); strings.EqualFold(key, "PATH") {
			paths = append(paths, kv)
		}
	}
	// There may be only one PATH: the original Path is replaced, not kept next to it, and the Unix
	// fallback directories are not mixed in.
	want := "PATH=\\tools" + sep + "\\bin" + sep + "\\lima\\bin"
	if len(paths) != 1 || paths[0] != want {
		t.Errorf("PATH entries = %q, want [%q]", paths, want)
	}
	if env[0] != "SystemRoot=\\Windows" {
		t.Errorf("other variables changed: %q", env)
	}
}
