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

// Release 描述一个可以由应用下载的 Lima 版本。
type Release struct {
	// Version 不带前缀 v，例如 "2.3.0"；也是安装目录的名字。
	Version string `json:"version"`
	// BaseURL 是发布文件所在的地址，文件的完整地址是 BaseURL/v<Version>/<文件名>。
	BaseURL string `json:"baseURL"`
	// Assets 以 "GOOS/GOARCH"（例如 "darwin/arm64"）为键。
	Assets map[string]Asset `json:"assets"`
}

// Asset 是某个平台的压缩包。
type Asset struct {
	// Name 是文件名，以 .tar.gz 或 .zip 结尾。
	Name string `json:"name"`
	// SHA256 是文件内容的校验和（十六进制）。下载的内容与它不一致时不会安装。
	SHA256 string `json:"sha256"`
	// Size 是文件的字节数；为 0 表示未知。
	Size int64 `json:"size"`
}

// DefaultRelease 是应用下载的 Lima 版本，也是应用测试时使用的版本。
// 校验和取自该版本发布页上的 SHA256SUMS，大小取自发布文件列表；升级版本时两者都要更新。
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

// 安装过程的阶段，取值会原样给到前端。
const (
	InstallDownloading = "downloading"
	InstallExtracting  = "extracting"
)

// InstallProgress 是安装过程中的一次进展。
type InstallProgress struct {
	Phase string
	// Done 和 Total 是下载的字节数；Total 为 0 表示总大小未知。解压阶段两者都是 0。
	Done  int64
	Total int64
}

// 这么久没有收到任何数据，就认为下载卡住了。是变量而不是常量，测试里会调小。
var downloadStallTimeout = 60 * time.Second

const (
	// 压缩包和解压后内容的大小上限，防止来源异常时把磁盘写满。Lima 2.3.0 的压缩包约 50 MB，解压后约 130 MB。
	maxArchiveBytes   = 512 << 20
	maxExtractedBytes = 2 << 30
	// 上次安装中断后留下的临时文件，超过这么久才清理，避免误删另一个进程正在用的文件。
	staleTempAge = time.Hour
)

var (
	errDownloadStalled = errors.New("the download stalled: the server stopped sending data")

	// 版本号会用作目录名，只接受不会引起歧义的字符。
	releaseVersionRE = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)
	sha256RE         = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// installHTTPClient 沿用默认的 Transport（会读取 HTTPS_PROXY 等环境变量），另外限制等待响应头的时间；
// 整个下载不设总时长上限，由 downloadStallTimeout 判断是否卡住。
var installHTTPClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: transport}
}()

// Validate 检查发布信息是否完整、能否安全使用。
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

// Asset 返回适用于指定平台的压缩包。
func (r Release) Asset(goos, goarch string) (Asset, bool) {
	asset, ok := r.Assets[goos+"/"+goarch]
	return asset, ok
}

// URL 返回压缩包的下载地址。
func (r Release) URL(asset Asset) string {
	return strings.TrimRight(r.BaseURL, "/") + "/v" + r.Version + "/" + asset.Name
}

// Install 下载 release 中适用于当前平台的压缩包，校验后解压到 root/<版本号>，返回其中 limactl 的路径。
// 只有校验和一致、压缩包里确实有 limactl 时才会出现这个目录；中途失败或取消不会留下半成品。
// report 可以为 nil。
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
	// 成功时 staging 已经被改名，这里什么也删不到。
	defer os.RemoveAll(staging)
	// MkdirTemp 建出来的目录只有所有者能进，换成普通目录的权限。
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
		// 同一个版本已经有一份（多半是坏的，否则不会再装一次）：先挪开再删，保证目标位置上始终是完整的目录。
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

// InstalledBinary 在 root 下查找应用自己下载的 limactl；有多个版本时取版本号最高的。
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
		// 以点开头的是安装过程中的临时目录。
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
	slices.SortFunc(versions, compareVersions)
	latest := versions[len(versions)-1]
	return filepath.Join(root, latest, "bin", executableName(runtime.GOOS)), true
}

const (
	tempDownloadPrefix = ".download-"
	tempExtractPrefix  = ".extract-"
	tempOldPrefix      = ".old-"
)

// removeStaleTemp 清理以前的安装中断后留下的临时文件。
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

// download 把 url 的内容存成 dir 下的临时文件并返回路径；校验和不一致时返回错误，不留下文件。
func download(ctx context.Context, url string, asset Asset, dir string, report func(InstallProgress)) (_ string, err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// 读取被取消打断时，报告取消的原因（例如"卡住了"），而不是笼统的 context canceled。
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

// extract 把压缩包解压到 dest。所有写入都通过 os.Root 限制在 dest 之内，
// 压缩包里的 ../ 路径、绝对路径或指向外部的符号链接都逃不出去。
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
			// 只携带元数据，没有对应的文件。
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
	// 符号链接的目标就是条目的内容，正常情况下很短。
	target, err := io.ReadAll(io.LimitReader(content, 4096))
	if err != nil {
		return err
	}
	return w.symlink(entry.Name, string(target))
}

// local 把压缩包里的条目名转成 dest 下的相对路径；"./" 这样指向根目录本身的条目返回空。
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
	// 只保留"是否可执行"这一点：所有者总是可读写，不沿用压缩包里的 setuid 等特殊位。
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
	// 目标必须是相对路径，并且解析后仍在解压目录之内。
	slashTarget := filepath.ToSlash(target)
	if rel == "" || target == "" || path.IsAbs(slashTarget) ||
		!filepath.IsLocal(filepath.Join(filepath.Dir(rel), filepath.FromSlash(slashTarget))) {
		return fmt.Errorf("unsafe symbolic link %q -> %q in archive", name, target)
	}
	if runtime.GOOS == "windows" {
		// Windows 上创建符号链接需要额外的权限。Lima 的压缩包里只有文档目录用到了符号链接，跳过不影响使用。
		return nil
	}
	if err := w.root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return err
	}
	return w.root.Symlink(filepath.FromSlash(slashTarget), rel)
}

// executableName 返回 limactl 可执行文件在指定系统上的文件名。
func executableName(goos string) string {
	if goos == "windows" {
		return binaryName + ".exe"
	}
	return binaryName
}

// isExecutable 判断 path 是不是一个可以执行的普通文件。Windows 上没有可执行权限位，存在即可。
func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode()&0o111 != 0
}

// compareVersions 逐段比较 "2.10.0" 这样的版本号：每段先比开头的数字，数字相同再看后缀，
// 没有后缀的更大（"2.4.0" 大于 "2.4.0-rc1"）；前面各段都相同时，段数多的更大。
func compareVersions(a, b string) int {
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

// splitVersionPart 把版本号的一段拆成开头的数字和其余部分："0-rc1" -> 0, "-rc1"。没有数字开头时数字按 0 算。
func splitVersionPart(part string) (int, string) {
	end := 0
	for end < len(part) && part[end] >= '0' && part[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(part[:end])
	return n, part[end:]
}
