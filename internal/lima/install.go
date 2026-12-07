package lima

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Release describes a Lima version that the app can download.
type Release struct {
	// Version has no v prefix, for example "2.3.0"; it is also the name of the install directory.
	Version string `json:"version"`
	// BaseURL is where the release files are; the full address of a file is
	// BaseURL/v<Version>/<file name>.
	BaseURL string `json:"baseURL"`
	// Assets is keyed by "GOOS/GOARCH", for example "darwin/arm64".
	Assets map[string]Asset `json:"assets"`
}

// Asset is the archive for one platform.
type Asset struct {
	// Name is the file name, ending in .tar.gz or .zip.
	Name string `json:"name"`
	// SHA256 is the checksum of the file content, in hex. A download that does not match it is not
	// installed.
	SHA256 string `json:"sha256"`
	// Size is the file size in bytes; 0 means unknown.
	Size int64 `json:"size"`
}

// DefaultRelease is the Lima version the app downloads, and the one the app is tested with.
// The checksums come from SHA256SUMS on the release page of that version and the sizes from its
// list of release files; both have to be updated when the version is raised.
var DefaultRelease = Release{
	Version: "2.3.0",
	BaseURL: "https://github.com/lima-vm/lima/releases/download",
	Assets: map[string]Asset{
		"darwin/arm64":  {Name: "lima-2.3.0-Darwin-arm64.tar.gz", SHA256: "b7af444bd8f91d3c307477e562f2cf3bd7595d62b9429185e4fa841563578cfc", Size: 50317981},
		"darwin/amd64":  {Name: "lima-2.3.0-Darwin-x86_64.tar.gz", SHA256: "d58bc7d6b8158d638720d8c8fdb17eb58527dfead6a29a5b60f48a35ee4a65a6", Size: 37793345},
		"linux/arm64":   {Name: "lima-2.3.0-Linux-aarch64.tar.gz", SHA256: "7e295d243d9b9439fa05628500daff4371a6861cc7e995ac4af4a0781f736cc6", Size: 33648446},
		"linux/amd64":   {Name: "lima-2.3.0-Linux-x86_64.tar.gz", SHA256: "cc8ba97f1c801b899f7c9eda9919dfc4ce4fa2c140c53e5add15aa2d0a1936f9", Size: 37520217},
		"windows/amd64": {Name: "lima-2.3.0-Windows-AMD64.zip", SHA256: "fbd49036909ba3833ea8618743bd3a051eb21049c80c0772452f79ed45af99dc", Size: 36521982},
		"windows/arm64": {Name: "lima-2.3.0-Windows-ARM64.zip", SHA256: "3796ddd6da734c3edd3ae3cea182bc8655df03e8b08cbd4c647e4664481e25e7", Size: 32578343},
	},
}

// The phases of an install. The values go to the frontend as they are.
const (
	InstallDownloading = "downloading"
	InstallExtracting  = "extracting"
)

// InstallProgress is one progress report of an install.
type InstallProgress struct {
	Phase string
	// Done and Total are downloaded bytes; a Total of 0 means the size is unknown. Both are 0
	// while extracting.
	Done  int64
	Total int64
}

// After this long without receiving any data the download counts as stalled. A variable and
// not a constant, so that tests can lower it.
var downloadStallTimeout = 60 * time.Second

const (
	// Upper bounds for the archive and for what it extracts to, so that a broken source cannot
	// fill the disk. The Lima 2.3.0 archive is about 50 MB and extracts to about 130 MB.
	maxArchiveBytes   = 512 << 20
	maxExtractedBytes = 2 << 30
	// Temporary files left by an interrupted install are removed only when they are older than
	// this, so that a file another process is still using is not deleted.
	staleTempAge = time.Hour
)

var (
	errDownloadStalled = errors.New("the download stalled: the server stopped sending data")

	// The version is used as a directory name, so only unambiguous characters are accepted.
	releaseVersionRE = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)
	sha256RE         = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// installHTTPClient keeps the default Transport (which honours HTTPS_PROXY and the like) and
// adds a limit on the wait for the response headers. The download as a whole has no time limit;
// downloadStallTimeout decides whether it is stalled.
var installHTTPClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: transport}
}()

// Validate checks that the release information is complete and safe to use.
func (r Release) Validate() error {
	if !releaseVersionRE.MatchString(r.Version) || strings.Contains(r.Version, "..") {
		return fmt.Errorf("invalid Lima version %q", r.Version)
	}
	if !strings.HasPrefix(r.BaseURL, "https://") && !strings.HasPrefix(r.BaseURL, "http://") {
		return fmt.Errorf("invalid download address %q", r.BaseURL)
	}
	for platform, asset := range r.Assets {
		if asset.Name == "" || asset.Name != path.Base(asset.Name) || strings.ContainsAny(asset.Name, `\:`) {
			return fmt.Errorf("invalid file name %q for %s", asset.Name, platform)
		}
		if !strings.HasSuffix(asset.Name, ".tar.gz") && !strings.HasSuffix(asset.Name, ".zip") {
			return fmt.Errorf("unsupported archive type %q for %s", asset.Name, platform)
		}
		if !sha256RE.MatchString(asset.SHA256) {
			return fmt.Errorf("invalid SHA-256 checksum for %s", platform)
		}
	}
	return nil
}

// Asset returns the archive for the given platform.
func (r Release) Asset(goos, goarch string) (Asset, bool) {
	asset, ok := r.Assets[goos+"/"+goarch]
	return asset, ok
}

// URL returns the address the archive is downloaded from.
func (r Release) URL(asset Asset) string {
	return strings.TrimRight(r.BaseURL, "/") + "/v" + r.Version + "/" + asset.Name
}

// Install downloads the archive of release for the current platform, verifies it, extracts it
// to root/<version> and returns the path of the limactl in it. That directory only appears when
// the checksum matches and the archive really contains limactl; a failure or a cancellation on
// the way leaves nothing half-done behind. report may be nil.
func Install(ctx context.Context, release Release, root string, report func(InstallProgress)) (string, error) {
	if err := release.Validate(); err != nil {
		return "", err
	}
	asset, ok := release.Asset(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return "", fmt.Errorf("Lima %s has no download for %s/%s", release.Version, runtime.GOOS, runtime.GOARCH)
	}
	if report == nil {
		report = func(InstallProgress) {}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", root, err)
	}
	removeStaleTemp(root)

	archive, err := download(ctx, release.URL(asset), asset, root, report)
	if err != nil {
		return "", err
	}
	defer os.Remove(archive)

	report(InstallProgress{Phase: InstallExtracting})
	staging, err := os.MkdirTemp(root, tempExtractPrefix)
	if err != nil {
		return "", fmt.Errorf("create staging directory: %w", err)
	}
	// On success staging has been renamed and there is nothing here to remove.
	defer os.RemoveAll(staging)
	// A directory made by MkdirTemp can only be entered by its owner; give it the permissions of
	// an ordinary directory.
	if err := os.Chmod(staging, 0o755); err != nil {
		return "", fmt.Errorf("prepare staging directory: %w", err)
	}
	if err := extract(ctx, archive, asset.Name, staging); err != nil {
		return "", fmt.Errorf("extract %s: %w", asset.Name, err)
	}
	relBin := filepath.Join("bin", executableName(runtime.GOOS))
	if !isExecutable(filepath.Join(staging, relBin)) {
		return "", fmt.Errorf("extract %s: the archive does not contain %s", asset.Name, filepath.ToSlash(relBin))
	}

	target := filepath.Join(root, release.Version)
	if _, err := os.Lstat(target); err == nil {
		// There already is a copy of this version (most likely a broken one, or it would not be
		// installed again): move it aside before deleting it, so that the destination always holds a
		// complete directory.
		old, err := os.MkdirTemp(root, tempOldPrefix)
		if err != nil {
			return "", fmt.Errorf("replace %s: %w", target, err)
		}
		defer os.RemoveAll(old)
		if err := os.Rename(target, filepath.Join(old, release.Version)); err != nil {
			return "", fmt.Errorf("replace %s: %w", target, err)
		}
	}
	if err := os.Rename(staging, target); err != nil {
		return "", fmt.Errorf("install to %s: %w", target, err)
	}
	return filepath.Join(target, relBin), nil
}

// InstalledBinary looks under root for a limactl the app downloaded itself; with several
// versions it takes the highest one.
func InstalledBinary(root string) (string, bool) {
	if root == "" {
		return "", false
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", false
	}
	var versions []string
	for _, entry := range entries {
		// Names starting with a dot are temporary directories of an install in progress.
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if isExecutable(filepath.Join(root, entry.Name(), "bin", executableName(runtime.GOOS))) {
			versions = append(versions, entry.Name())
		}
	}
	if len(versions) == 0 {
		return "", false
	}
	slices.SortFunc(versions, CompareVersions)
	latest := versions[len(versions)-1]
	return filepath.Join(root, latest, "bin", executableName(runtime.GOOS)), true
}

const (
	tempDownloadPrefix = ".download-"
	tempExtractPrefix  = ".extract-"
	tempOldPrefix      = ".old-"
)

// removeStaleTemp removes the temporary files left behind by earlier, interrupted installs.
func removeStaleTemp(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, tempDownloadPrefix) && !strings.HasPrefix(name, tempExtractPrefix) && !strings.HasPrefix(name, tempOldPrefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) < staleTempAge {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, name))
	}
}

// Download saves the content of url as a temporary file in dir and returns its path, reporting
// progress on the way. The content has to match asset.SHA256; when it does not, or when the
// download stalls or is larger than expected, it returns an error and leaves no file behind.
// report may be nil.
func Download(ctx context.Context, url string, asset Asset, dir string, report func(InstallProgress)) (string, error) {
	if report == nil {
		report = func(InstallProgress) {}
	}
	return download(ctx, url, asset, dir, report)
}

// download saves the content of url as a temporary file in dir and returns its path; when the
// checksum does not match it returns an error and leaves no file behind.
func download(ctx context.Context, url string, asset Asset, dir string, report func(InstallProgress)) (_ string, err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// When a read is interrupted by a cancellation, report why it was cancelled (for example
	// "stalled") and not a bare context canceled.
	fail := func(err error) error {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		return fmt.Errorf("download %s: %w", url, err)
	}

	stall := time.AfterFunc(downloadStallTimeout, func() { cancel(errDownloadStalled) })
	defer stall.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fail(err)
	}
	resp, err := installHTTPClient.Do(req)
	if err != nil {
		return "", fail(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fail(fmt.Errorf("unexpected status %s", resp.Status))
	}

	limit := int64(maxArchiveBytes)
	total := resp.ContentLength
	if asset.Size > 0 {
		limit, total = asset.Size, asset.Size
	}
	if total < 0 {
		total = 0
	}

	file, err := os.CreateTemp(dir, tempDownloadPrefix+"*")
	if err != nil {
		return "", fmt.Errorf("create temporary file: %w", err)
	}
	defer func() {
		file.Close()
		if err != nil {
			os.Remove(file.Name())
		}
	}()

	hash := sha256.New()
	out := io.MultiWriter(file, hash)
	buf := make([]byte, 128<<10)
	var done int64
	report(InstallProgress{Phase: InstallDownloading, Total: total})
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(downloadStallTimeout)
			done += int64(n)
			if done > limit {
				return "", fail(fmt.Errorf("the file is larger than the expected %d bytes", limit))
			}
			if _, err := out.Write(buf[:n]); err != nil {
				return "", fmt.Errorf("write %s: %w", file.Name(), err)
			}
			report(InstallProgress{Phase: InstallDownloading, Done: done, Total: total})
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", fail(readErr)
		}
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("write %s: %w", file.Name(), err)
	}
	if sum := hex.EncodeToString(hash.Sum(nil)); sum != asset.SHA256 {
		return "", fail(fmt.Errorf("checksum mismatch: got sha256 %s, want %s", sum, asset.SHA256))
	}
	return file.Name(), nil
}

// extract unpacks the archive into dest. Every write goes through an os.Root that confines it
// to dest, so a ../ path, an absolute path or a symlink pointing outside cannot escape.
func extract(ctx context.Context, archive, name, dest string) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	w := &extractor{ctx: ctx, root: root}
	if strings.HasSuffix(name, ".zip") {
		return w.zip(archive)
	}
	return w.tarGz(archive)
}

type extractor struct {
	ctx     context.Context
	root    *os.Root
	written int64
}

func (w *extractor) tarGz(archive string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()

	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			err = w.dir(header.Name)
		case tar.TypeReg:
			err = w.file(header.Name, header.FileInfo().Mode(), reader)
		case tar.TypeSymlink:
			err = w.symlink(header.Name, header.Linkname)
		case tar.TypeXGlobalHeader:
			// Carries metadata only; there is no file for it.
		default:
			err = fmt.Errorf("unsupported entry %q (type %q)", header.Name, header.Typeflag)
		}
		if err != nil {
			return err
		}
	}
}

func (w *extractor) zip(archive string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()

	for _, entry := range reader.File {
		mode := entry.Mode()
		switch {
		case mode.IsDir():
			err = w.dir(entry.Name)
		case mode&fs.ModeSymlink != 0:
			err = w.zipSymlink(entry)
		case mode.IsRegular():
			err = w.zipFile(entry)
		default:
			err = fmt.Errorf("unsupported entry %q (mode %s)", entry.Name, mode)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *extractor) zipFile(entry *zip.File) error {
	content, err := entry.Open()
	if err != nil {
		return err
	}
	defer content.Close()
	return w.file(entry.Name, entry.Mode(), content)
}

func (w *extractor) zipSymlink(entry *zip.File) error {
	content, err := entry.Open()
	if err != nil {
		return err
	}
	defer content.Close()
	// The target of a symlink is the content of the entry, and normally short.
	target, err := io.ReadAll(io.LimitReader(content, 4096))
	if err != nil {
		return err
	}
	return w.symlink(entry.Name, string(target))
}

// local turns the name of an archive entry into a path relative to dest; an entry such as "./"
// that names the root itself gives an empty string.
func local(name string) (string, error) {
	clean := path.Clean(strings.TrimPrefix(name, "./"))
	if clean == "." {
		return "", nil
	}
	rel := filepath.FromSlash(clean)
	if strings.Contains(name, `\`) || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("unsafe path %q in archive", name)
	}
	return rel, nil
}

func (w *extractor) dir(name string) error {
	rel, err := local(name)
	if err != nil || rel == "" {
		return err
	}
	return w.root.MkdirAll(rel, 0o755)
}

func (w *extractor) file(name string, mode fs.FileMode, content io.Reader) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	rel, err := local(name)
	if err != nil {
		return err
	}
	if rel == "" {
		return fmt.Errorf("unsafe path %q in archive", name)
	}
	if err := w.root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return err
	}
	// Only "is it executable" is kept: the owner can always read and write, and special bits of
	// the archive such as setuid are not carried over.
	perm := fs.FileMode(0o644)
	if mode.Perm()&0o111 != 0 {
		perm = 0o755
	}
	out, err := w.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	remaining := maxExtractedBytes - w.written
	n, err := io.Copy(out, io.LimitReader(content, remaining+1))
	w.written += n
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	if n > remaining {
		return fmt.Errorf("the archive expands to more than %d bytes", int64(maxExtractedBytes))
	}
	return nil
}

func (w *extractor) symlink(name, target string) error {
	rel, err := local(name)
	if err != nil {
		return err
	}
	// The target has to be a relative path that still resolves to a place inside the extraction
	// directory.
	slashTarget := filepath.ToSlash(target)
	if rel == "" || target == "" || path.IsAbs(slashTarget) ||
		!filepath.IsLocal(filepath.Join(filepath.Dir(rel), filepath.FromSlash(slashTarget))) {
		return fmt.Errorf("unsafe symbolic link %q -> %q in archive", name, target)
	}
	if runtime.GOOS == "windows" {
		// Creating a symlink needs extra privileges on Windows. In the Lima archive only the
		// documentation directory uses symlinks, so skipping them does no harm.
		return nil
	}
	if err := w.root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return err
	}
	return w.root.Symlink(filepath.FromSlash(slashTarget), rel)
}

// executableName returns the file name of the limactl executable on the given system.
func executableName(goos string) string {
	if goos == "windows" {
		return binaryName + ".exe"
	}
	return binaryName
}

// isExecutable reports whether path is a regular file that can be executed. Windows has no
// executable permission bit, so there it only has to exist.
func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode()&0o111 != 0
}

// CompareVersions compares version numbers such as "2.10.0" part by part: the leading number
// of each part first, then the suffix when the numbers are equal, where no suffix is the larger
// one ("2.4.0" is greater than "2.4.0-rc1"); when all shared parts are equal, the version with
// more parts is the larger one.
func CompareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		an, aSuffix := splitVersionPart(as[i])
		bn, bSuffix := splitVersionPart(bs[i])
		switch {
		case an != bn:
			if an < bn {
				return -1
			}
			return 1
		case aSuffix == bSuffix:
		case aSuffix == "":
			return 1
		case bSuffix == "":
			return -1
		default:
			return strings.Compare(aSuffix, bSuffix)
		}
	}
	return len(as) - len(bs)
}

// splitVersionPart splits one part of a version into its leading number and the rest: "0-rc1"
// -> 0, "-rc1". A part that does not start with a number counts as 0.
func splitVersionPart(part string) (int, string) {
	end := 0
	for end < len(part) && part[end] >= '0' && part[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(part[:end])
	return n, part[end:]
}
