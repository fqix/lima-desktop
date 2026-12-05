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
	// envLimaRelease 指向一个 JSON 文件，用来替换应用内置的 Lima 下载信息（lima.Release 的 JSON 形式）：
	// 可以把下载地址换成镜像，或者换一个 Lima 版本。校验和同样由这个文件给出。
	envLimaRelease = "LIMA_DESKTOP_LIMA_RELEASE"
	// envIgnoreSystemLima 非空时不使用系统里安装的 limactl，只使用应用自己下载的那份。
	envIgnoreSystemLima = "LIMA_DESKTOP_IGNORE_SYSTEM_LIMA"
)

// 下载进度事件的阶段。前两个与 lima.InstallDownloading / InstallExtracting 一致，后面是结束状态。
const (
	installDone      = "done"
	installFailed    = "failed"
	installCancelled = "cancelled"
)

// 下载过程中推送进度的最小间隔，免得事件太密。
const installProgressInterval = 100 * time.Millisecond

func init() {
	application.RegisterEvent[LimaInstallProgress](eventLimaInstall)
}

// LimaDownload 描述应用可以代为下载的 Lima。
type LimaDownload struct {
	Version string `json:"version"`
	// Size 是压缩包的字节数；未知时为 0。
	Size int64 `json:"size"`
	// URL 是压缩包的地址。下载失败时界面会给出它，方便手动下载。
	URL string `json:"url"`
	// Dir 是下载后存放的目录。
	Dir string `json:"dir"`
}

// LimaInstallProgress 是下载、安装 Lima 过程中的一次进展。
type LimaInstallProgress struct {
	// Phase 取值：downloading、extracting，以及表示结束的 done、failed、cancelled。
	Phase string `json:"phase"`
	// Done 和 Total 是已下载和总共的字节数；Total 为 0 表示总大小未知。
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
	// Error 只在 failed 时有值。
	Error string `json:"error"`
}

// configureLima 确定下载目录，并读取环境变量里与 Lima 有关的设置。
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

// limaInstallDir 返回应用下载的 Lima 存放的目录。
// 这是可执行文件而不是配置，所以放在各系统存放应用数据的位置：
// macOS 是 ~/Library/Application Support，Linux 是 XDG 数据目录，Windows 是不随账户漫游的 LocalAppData。
func limaInstallDir(goos string) (string, error) {
	var base string
	switch goos {
	case "darwin":
		// 与 os.UserConfigDir 相同，由下面的兜底处理。
	case "windows":
		base = os.Getenv("LocalAppData")
	default:
		base = os.Getenv("XDG_DATA_HOME")
		// 按 XDG 规范，相对路径无效，按没有设置处理。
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

// findClient 查找 limactl：系统里安装的优先，其次是应用自己下载的。
func (s *InstanceService) findClient() (*lima.Client, error) {
	if s.ignoreSystemLima {
		bin, ok := lima.InstalledBinary(s.limaDir)
		if !ok {
			return nil, lima.ErrNotFound
		}
		return lima.NewClientWithBinary(bin), nil
	}
	return lima.NewClient(s.limaDir)
}

// limaDownload 返回当前平台可以下载的 Lima；没有时返回 nil。
func (s *InstanceService) limaDownload() *LimaDownload {
	if s.releaseErr != nil || s.limaDir == "" {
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

// InstallLima 下载 Lima 并开始使用其中的 limactl，阻塞到完成、失败或被取消；进度通过事件推送。
// 只在找不到 limactl 时可用。下载属于应用而不是发起它的那个窗口，所以不随调用方的 ctx 取消，
// 要取消请调用 CancelLimaInstall；被取消不算失败，返回 nil。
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

// CancelLimaInstall 取消正在进行的下载；没有下载在进行时什么也不做。
func (s *InstanceService) CancelLimaInstall() {
	s.mu.Lock()
	cancel := s.installCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *InstanceService) installLima(ctx context.Context) error {
	// 下载目录里已经有一份能用的（比如另一个应用进程刚装好）：直接启用。
	// 重新下载不仅多余，替换目录还会打断正在使用它的那个进程。
	if bin, ok := lima.InstalledBinary(s.limaDir); ok {
		client := lima.NewClientWithBinary(bin)
		if err := s.limactlRuns(client); err == nil {
			return s.adoptClient(client)
		}
	}

	var last time.Time
	var lastPhase string
	report := func(p lima.InstallProgress) {
		// 阶段变化和下载完成一定推送，其余的按间隔节流。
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
	// 文件已经装好，从这里开始不再理会取消：否则磁盘上有了 Lima，应用却不用它。
	client := lima.NewClientWithBinary(bin)
	if err := s.limactlRuns(client); err != nil {
		return fmt.Errorf("the downloaded limactl does not run: %w", err)
	}
	return s.adoptClient(client)
}

// limactlRuns 确认 limactl 能够执行。只随应用退出而中止，不受取消下载的影响。
func (s *InstanceService) limactlRuns(client *lima.Client) error {
	ctx, cancel := context.WithTimeout(s.baseCtx, listTimeout)
	defer cancel()
	_, err := client.Version(ctx)
	return err
}

// adoptClient 开始使用 client，并启动后台循环。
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
