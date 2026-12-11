<p align="center">
  <img src="build/appicon.png" alt="Lima Desktop" width="128" />
</p>

<h1 align="center">Lima Desktop</h1>

<p align="center">
  <a href="https://lima-vm.io/">Lima</a> 虚拟机的桌面客户端，也用来管理搭在这些虚拟机上的 Kubernetes 集群。
</p>

<p align="center">
  <a href="README.md">English</a> · <strong>简体中文</strong>
</p>

<p align="center">
  <a href="https://github.com/fqix/lima-desktop/actions/workflows/ci.yml"><img src="https://github.com/fqix/lima-desktop/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT" /></a>
  <img src="https://img.shields.io/github/go-mod/go-version/fqix/lima-desktop" alt="Go version" />
  <img src="https://img.shields.io/badge/platform-macOS-lightgrey.svg" alt="Platform: macOS" />
  <a href="https://marketplace.visualstudio.com/items?itemName=fqix.lima-desktop-vscode"><img src="https://vsmarketplacebadges.dev/version-short/fqix.lima-desktop-vscode.svg?label=VS%20Code%20Marketplace" alt="VS Code Marketplace" /></a>
  <a href="https://open-vsx.org/extension/fqix/lima-desktop-vscode"><img src="https://img.shields.io/open-vsx/v/fqix/lima-desktop-vscode?label=Open%20VSX" alt="Open VSX" /></a>
</p>

<p align="center">
  <img src="docs/images/instances.zh-CN.png" alt="实例列表" width="820" />
</p>

Lima Desktop 是 `limactl` 的图形界面：实例的状态一眼可见，创建虚拟机有向导，启动过程能看到进度和日志，还能把几台虚拟机组成一个 Kubernetes 集群来管理。另有 [VS Code 扩展](#vs-code-扩展)，在编辑器里管理同样的实例和集群。

应用本身不保存虚拟机的任何状态，所有操作都通过本机的 `limactl` 完成，和命令行可以混用。

## 功能

- **实例**：列表与实时状态；新建向导（内置模板或自定义 YAML，可以先让 `limactl` 校验）；启动、停止、重启、删除、克隆、重命名、编辑配置、保护、开机自启、恢复出厂设置、快照。
- **实例详情**：概览、实时日志、内嵌终端、实例的 `lima.yaml`；也可以在系统终端里打开 shell、复制 SSH 命令、拷贝文件、建立 SOCKS 隧道、截图。
- **Kubernetes**：用 Lima 自带的 `k8s` 模板（kubeadm）创建多节点集群，可选 CNI（flannel、Cilium、Calico）、CSI 和 Ingress，支持镜像加速和编辑节点模板；增减工作节点，启动、停止、重置、删除集群，导出可以直接使用的 kubeconfig。
- **磁盘与网络**：对应 `limactl disk` 和 `limactl network`。
- **诊断与维护**：`limactl info`、sudoers 检查、清理缓存。
- **中文与英文**：默认跟随系统语言，可以在侧边栏切换。
- **VS Code 扩展**：在 VS Code 活动栏里管理实例和集群：新建、启停、编辑配置、克隆、重命名、快照，整个集群启停，打开 shell、通过 Remote - SSH 连接，打开带集群 `KUBECONFIG` 的终端。见 [VS Code 扩展](#vs-code-扩展)。

<p align="center">
  <img src="docs/images/kubernetes.zh-CN.png" alt="一个 Kubernetes 集群" width="410" />
  <img src="docs/images/cluster-wizard.zh-CN.png" alt="选择集群组件" width="410" />
</p>

## 运行环境

- 以 macOS 为主，目前只在 Apple 芯片的 macOS 上开发和测试过。
- Linux 和 Windows 的安装包也会构建，但还没有测试过。Lima 在 Windows 上本身还是实验性的，内嵌终端和"在系统终端中打开"在 Windows 上不可用。
- [Lima](https://lima-vm.io/docs/installation/)，例如 `brew install lima`。在 Lima 2.3.0 上测试。应用会在 `PATH` 和常见的安装位置（如 `/opt/homebrew/bin`、`/usr/local/bin`）查找 `limactl`；都找不到时，可以让应用[代为下载](#下载-lima)。

## 安装

### 一键安装

macOS 和 Linux：

```bash
curl -fsSL https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.sh | sh
```

Windows（PowerShell）：

```powershell
irm https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.ps1 | iex
```

脚本会从最新的 Release 下载当前平台的安装包，用 `SHA256SUMS` 核对后安装：

- **macOS**：把应用拷到 `/Applications`，名字是 `Lima Desktop.app`。这样安装的应用第一次打开不会被系统拦下。
- **Linux**：用 `apt-get`、`dnf` / `yum` / `zypper` 或 `pacman` 安装对应的 `.deb`、`.rpm` 或 `.pkg.tar.zst`，会要求 `sudo`。其他发行版则把 AppImage 放到 `~/.local/bin`。
- **Windows**：静默运行安装程序，系统会请求管理员权限。

再执行一次同样的命令就是升级。要安装指定的版本，设置 `LIMA_DESKTOP_VERSION`：

```bash
curl -fsSL https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.sh | LIMA_DESKTOP_VERSION=v0.1.0 sh
```

其余选项写在 [`scripts/install.sh`](scripts/install.sh) 和 [`scripts/install.ps1`](scripts/install.ps1) 的开头。如果想先看看脚本再运行，可以先把它下载下来，再执行文件。

### 下载

也可以自己从 [Releases 页面](https://github.com/fqix/lima-desktop/releases) 取安装包手动安装：

| 平台 | 文件 |
|---|---|
| macOS，Apple 芯片 / Intel | `lima-desktop-<版本>-macos-arm64.dmg` / `-macos-amd64.dmg` |
| Linux，amd64 / arm64 | `.AppImage`、`.deb`、`.rpm` 和 `.pkg.tar.zst` |
| Windows，amd64 | `lima-desktop-<版本>-windows-amd64-installer.exe` |

同一个版本下的 `SHA256SUMS` 列出了每个文件的校验和。

macOS 的安装包只做了临时签名，没有经过公证，所以第一次打开会被系统拦下。在 **系统设置 → 隐私与安全性** 里放行，或者把应用拷到 `/Applications` 后去掉隔离属性：

```bash
xattr -dr com.apple.quarantine "/Applications/Lima Desktop.app"
```

### VS Code 扩展

**Lima Desktop for VS Code** 把实例和集群放进 VS Code 的活动栏。可以从 [VS Code Marketplace](https://marketplace.visualstudio.com/items?itemName=fqix.lima-desktop-vscode) 安装；VSCodium、Cursor 等基于 VS Code 的编辑器可以从 [Open VSX](https://open-vsx.org/extension/fqix/lima-desktop-vscode) 安装。也可以用命令行安装（在这些编辑器里把 `code` 换成 `codium` 或 `cursor`）：

```bash
code --install-extension fqix.lima-desktop-vscode
```

每个 [`vscode-v*` Release](https://github.com/fqix/lima-desktop/releases?q=vscode-v&expanded=true) 也附带了 VSIX 文件。扩展需要 VS Code 1.90 或更高版本和 `limactl`，不装桌面应用也能用；它显示的集群是在桌面应用里创建的那些。连接实例还需要 Remote - SSH（VSCodium 用 Open Remote - SSH）。功能、设置和开发说明见[扩展的 README](vscode-extension/README.zh-CN.md)。

### 从源码构建

在 macOS 上准备好 Xcode 命令行工具（`xcode-select --install`）、Go（版本见 `go.mod`）、Node.js 22，以及与 `go.mod` 里 Wails 版本一致的 `wails3` 命令行：

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

```bash
git clone https://github.com/fqix/lima-desktop.git
```

```bash
cd lima-desktop && wails3 package
```

产物是 `bin/Lima Desktop.app`（临时签名）。直接打开，或者移到 `/Applications`。

## 使用

1. 打开应用。侧边栏底部显示找到的 `limactl`；找不到时，实例页可以代为下载 Lima，也会说明怎样自己安装。
2. **实例 → 新建实例**：依次选择模板、规格、挂载与网络，然后创建并（可选）启动虚拟机，启动过程中可以看到进度和日志。
3. **Kubernetes → 新建集群**：创建一个控制面和若干工作节点，节点命名为 `<集群名>-cp` 和 `<集群名>-worker-N`。集群就绪后，**连接** 会给出导出的 kubeconfig 和使用它的命令。

   存储默认是 local-path-provisioner，每个节点把卷放在自己的磁盘上，所以一个卷只能在创建它的那个节点上使用。如果在向导里填了宿主机目录，所有节点会改为挂载这个目录，卷就是共享的：任何节点都能读写（`ReadWriteMany`），删除集群后数据仍留在本机。共享目录不保留文件属主（`chown` 在 macOS 上被忽略，在 Linux 上报错），不适合 PostgreSQL 这类要求数据目录归自己所有的程序。这个选项在 macOS 和 Linux 上实测过，Windows 上没有验证。
4. 在侧边栏底部的 **语言** 里切换界面语言。

几点说明：

- 应用自己的文件放在 Lima 主目录下的 `_desktop/` 里（`~/.lima/_desktop/`；设置了 `LIMA_HOME` 时是 `$LIMA_HOME/_desktop/`）：`settings.json` 是设置，`clusters.json` 记录哪些实例组成了哪个集群，`kubeconfigs/` 存放导出的 kubeconfig。kubeconfig 里有集群管理员的证书，只有当前用户可读。Lima 会忽略名字以 `_` 开头的目录，所以它不会被当成实例。0.4.0 及更早的版本把这些文件放在系统的配置目录里（macOS 是 `~/Library/Application Support/lima-desktop/`，Linux 是 `~/.config/lima-desktop/`，Windows 是 `%AppData%\lima-desktop\`），这些旧文件会原样留在那里，新版本不再读取。从这些版本升级后，应用会以默认设置启动，集群列表是空的，实例本身不受影响。想保留设置和集群记录，先退出应用，再把 `settings.json` 和 `clusters.json` 拷到新目录。导出的 kubeconfig 会在下次打开 **连接** 时写到新路径：如果你把 `KUBECONFIG` 设成了旧路径，需要改一下。
- 集群拥有登记为它节点的那些实例：删除集群会把它们全部删掉；集群存在期间，其他实例不能使用这些名字。
- 重置集群会删掉它的全部实例，再按原来的设置（版本、节点数量和规格、组件、API 端口）用同样的名字重新创建：集群里的数据全部丢失，集群的证书也会更换：应用导出的 kubeconfig 文件会自动更新，复制到别处的内容需要重新导出。挂载自宿主机目录的卷数据不会被清理。
- `limactl` 的报错按英文原文显示，方便搜索。

### 下载 Lima

找不到 `limactl` 时，点实例页上的 **下载 Lima** 就可以让应用把它装好：

- 应用从 GitHub 下载官方发布的压缩包，版本是应用测试时用的那个（目前是 2.3.0），用应用内置的 SHA-256 校验和核对后，解压到数据目录下的 `lima/<版本>/`：macOS 是 `~/Library/Application Support/lima-desktop/`，Linux 是 `~/.local/share/lima-desktop/`，Windows 是 `%LocalAppData%\lima-desktop\`。不需要管理员权限，不改动系统的其他位置，装好后立即可用，不用重启应用。
- 你自己安装的 Lima 始终优先；只有找不到别的 `limactl` 时，才会用应用下载的这一份。
- Linux 上 Lima 还需要 QEMU，Windows 上需要 WSL2，这些应用不会代装。
- 下载会使用 `HTTPS_PROXY` 环境变量指定的代理。要从镜像下载，或者换一个 Lima 版本，可以在启动应用时把 `LIMA_DESKTOP_LIMA_RELEASE` 设成一个 JSON 文件的路径，内容如下。文件从 `<baseURL>/v<version>/<name>` 下载；`assets` 的键是 Go 的 `<系统>/<架构>` 写法（`darwin`、`linux`、`windows`；`arm64`、`amd64`）。

```json
{
  "version": "2.3.0",
  "baseURL": "https://mirror.example.com/lima-vm/lima/releases/download",
  "assets": {
    "darwin/arm64": {
      "name": "lima-2.3.0-Darwin-arm64.tar.gz",
      "sha256": "b7af444bd8f91d3c307477e562f2cf3bd7595d62b9429185e4fa841563578cfc",
      "size": 50317981
    }
  }
}
```

### 设置

侧边栏的 **设置** 里有两项，保存在应用配置目录下的 `settings.json` 中。

- **limactl 位置**：默认由应用自己查找 `limactl`，依次是 `PATH`、常见的安装位置、应用自己下载的那份。也可以指定要用的那一个，比如你自己编译的另一个版本的 Lima。修改立即生效；有实例或集群操作在进行时会被拒绝。
- **更新**：应用启动时（每天最多一次）会查看 Lima Desktop 和 Lima 有没有更新的发布，有的话在「设置」入口上标出来。检查只是向 github.com 询问这两个仓库的 `releases/latest` 指向哪个版本，不会发送任何关于你或你的机器的信息。可以关掉，也可以点 **立即检查** 手动查。Lima Desktop 有新版本时，**下载并安装** 会把它下载下来，用发布页的 `SHA256SUMS` 核对后替换正在运行的这一份，重启应用后生效。这适用于 macOS 上 `/Applications` 里的应用、Linux 上的 AppImage，以及 Windows（通过运行安装程序）。用 `.deb`、`.rpm` 或 pacman 包安装的那份需要管理员权限才能替换，这时应用会给出一键安装命令让你在终端里运行。想换个地方查（比如镜像），启动应用时把 `LIMA_DESKTOP_UPDATE_BASE_URL` 设成用来代替 `https://github.com` 的地址。

## 开发

开发模式，前端和 Go 后端的改动都会热重载：

```bash
wails3 dev
```

构建可执行文件到 `bin/lima-desktop`：

```bash
wails3 build
```

`main.go` 通过 `go:embed` 嵌入 `frontend/dist`，这个目录不在版本库里。新克隆的仓库要先执行一次 `wails3 build`（它会生成 bindings 并打包前端），之后才能对根目录的包或 `./...` 使用 `go build`、`go vet`、`go test`。`internal/` 下的包不依赖它。

`frontend/bindings/` 是 Wails 根据 Go 服务生成的。改了服务的方法或类型后要重新生成（`wails3 build` 会做这件事）并一起提交。

### 发布

推送 `v0.2.0` 这样的标签会触发[发布工作流](.github/workflows/release.yml)：它以标签作为版本号，为 macOS、Linux 和 Windows 打包，并创建一个带有安装包和校验和的草稿 Release。检查安装包没问题后，在 GitHub 上把草稿发布出去。也可以在 Actions 页面手动触发这个工作流，只试跑打包、不创建 Release。

VS Code 扩展单独发布，标签形如 `vscode-v0.1.0`，见[扩展的 README](vscode-extension/README.zh-CN.md#发布)。

安装包的版本号、包标识等元数据来自 `build/config.yml`；`build/` 下各平台的文件由 `wails3 task update:build-assets` 根据它生成。

### 目录结构

| 路径 | 内容 |
|---|---|
| `main.go` | 应用入口：注册服务、创建窗口 |
| `internal/lima/` | 对 `limactl` 的封装，是访问 Lima 的唯一入口 |
| `internal/service/` | 提供给前端的服务：实例、集群、终端、磁盘、网络、诊断 |
| `frontend/src/pages/` | 界面的各个页面 |
| `frontend/src/i18n/` | 文案表（`zh.tsx` 定义结构，`en.tsx` 必须与它的键一致） |
| `frontend/e2e/` | 界面端到端测试和它们使用的假 `limactl` |
| `build/` | Wails 的构建配置、打包文件和应用图标 |
| `scripts/` | 一键安装脚本 |
| `vscode-extension/` | VS Code 扩展，是一个独立的 npm 包 |

## 测试

单元测试使用假的 `limactl`，不接触任何虚拟机：

```bash
go test -race ./internal/...
```

界面端到端测试（Playwright）在无头 Chromium 里驱动 server 模式的应用，背后同样是假的 `limactl`。第一次运行前先下载 Chromium：

```bash
(cd frontend && npm run e2e:install)
```

```bash
wails3 task test:e2e:ui
```

针对真实 `limactl` 的端到端测试会真的创建、启动、操作并删除一台虚拟机（镜像已缓存时约一分钟）。全部发生在 `/tmp` 下临时的 `LIMA_HOME` 里，不会碰已有的实例：

```bash
wails3 task test:e2e
```

加上 `K8S=true` 还会搭一个真实的 kubeadm 集群，耗时明显更长。`IMAGE_REPOSITORY` 指定 Kubernetes 核心镜像的仓库：

```bash
wails3 task test:e2e K8S=true IMAGE_REPOSITORY=registry.cn-hangzhou.aliyuncs.com/google_containers
```

这类测试如果被中途杀掉，临时的 `LIMA_HOME` 会留下来；`internal/service/e2e_test.go` 开头的注释说明了怎样清理。

VS Code 扩展在 `vscode-extension/` 里有自己的测试：单元测试，以及在真实 VS Code 里对着假 `limactl` 跑的集成测试（macOS 和 Linux；没有图形界面的 Linux 上要用 `xvfb-run -a` 运行）。CI 还会做类型检查：

```bash
(cd vscode-extension && npm ci && npm run check && npm test && npm run test:integration)
```

## 参与贡献

欢迎提 issue 和 pull request。提交 pull request 之前请：

- 运行 `gofmt`、`go vet ./...`、单元测试和 `wails3 task test:e2e:ui`；
- 改了 Go 服务的话，重新生成并提交 `frontend/bindings/`；
- 新增的界面文案同时写进 `frontend/src/i18n/zh.tsx` 和 `en.tsx`；
- 提交信息遵循 [Conventional Commits](https://www.conventionalcommits.org/zh-hans/)。

## 许可证

[MIT](LICENSE)

## 致谢

Lima Desktop 建立在 [Lima](https://github.com/lima-vm/lima)、[Wails](https://github.com/wailsapp/wails)、[shadcn/ui](https://ui.shadcn.com/) 和 [xterm.js](https://xtermjs.org/) 之上。

本项目是独立项目，与 Lima 项目没有隶属或背书关系。
