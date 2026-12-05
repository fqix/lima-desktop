# Lima Desktop

[Lima](https://lima-vm.io/) 虚拟机的桌面客户端。它是 `limactl` 的图形界面：实例的状态一眼可见，创建有向导，启动过程能看到进度和日志，还能把几台虚拟机组成一个 Kubernetes 集群来管理。

基于 [Wails v3](https://v3.wails.io/)（Go）和 React + shadcn/ui。应用本身不保存虚拟机的任何状态，所有操作都通过本机的 `limactl` 完成，和命令行可以混用。

## 功能

- **实例**：列表与实时状态；新建向导（内置模板或自定义 YAML，可先让 limactl 校验）；启动、停止、重启、删除、克隆、重命名、编辑配置、保护、开机自启、恢复出厂设置、快照。
- **实例详情**：概览、实时日志、内嵌终端、`lima.yaml`；也可以在系统终端里打开 shell、复制 SSH 命令、拷贝文件、建立 SOCKS 隧道、截图。
- **Kubernetes**：用 Lima 自带的 k8s 模板（kubeadm）创建多节点集群；可选 CNI（flannel、Cilium、Calico）、CSI、Ingress，支持镜像加速和编辑节点模板；增减工作节点、启停、删除，导出可直接使用的 kubeconfig。
- **磁盘与网络**：对应 `limactl disk` 和 `limactl network`。
- **诊断与维护**：`limactl info`、sudoers 检查、清理缓存。
- **中文 / English**：默认跟随系统语言，在侧边栏底部切换。

## 运行环境

- macOS。目前只在 Apple 芯片的 macOS 上开发和验证过。
- 已安装 Lima，例如 `brew install lima`。在 Lima 2.3.0 上验证。应用会在 `PATH` 和常见的安装位置（如 `/opt/homebrew/bin`、`/usr/local/bin`）查找 `limactl`。

应用自己的数据在 `~/Library/Application Support/lima-desktop/`：`clusters.json` 记录集群与实例的对应关系，`kubeconfigs/` 存放导出的 kubeconfig（内含管理员证书，仅当前用户可读）。

## 开发

需要 Go（版本见 `go.mod`）、Node.js 22 和与 `go.mod` 里 Wails 版本一致的 `wails3` 命令行：

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

开发模式，前后端改动都会热重载：

```bash
wails3 dev
```

构建，产物是 `bin/lima-desktop`：

```bash
wails3 build
```

`main.go` 通过 `go:embed` 嵌入 `frontend/dist`，这个目录不在版本库里，所以新克隆的仓库要先执行一次 `wails3 build`（它会生成 bindings 并打包前端），之后才能对根目录的包或 `./...` 直接用 `go build` / `go vet` / `go test`。`internal/` 下的包不依赖它，下面的单元测试可以直接跑。

`frontend/bindings/` 是 Wails 根据 Go 接口生成的，改了服务的方法或类型后要重新生成（`wails3 build` 会做这件事）并一起提交。

### 目录

| 路径 | 内容 |
|---|---|
| `main.go` | 应用入口：注册服务、创建窗口 |
| `internal/lima/` | 对 `limactl` 命令行的封装，是访问 Lima 的唯一入口 |
| `internal/service/` | 提供给前端的服务：实例、集群、终端、磁盘、网络、诊断 |
| `frontend/src/pages/` | 各个页面 |
| `frontend/src/i18n/` | 中英文文案表（`zh.tsx` 定义结构，`en.tsx` 必须与它的键一致） |
| `frontend/e2e/` | 界面端到端测试和它使用的假 `limactl` |

## 测试

单元测试，用假的 `limactl`，不接触任何虚拟机：

```bash
go test -race ./internal/...
```

界面端到端测试（Playwright）。浏览器访问 server 模式的应用，背后是 `frontend/e2e/fake/limactl`，同样不接触虚拟机。第一次运行前先下载 Chromium：

```bash
(cd frontend && npm run e2e:install)
```

```bash
wails3 task test:e2e:ui
```

真实 `limactl` 的端到端测试。会真的创建、启动、操作并删除一台虚拟机（镜像已缓存时约一分钟），全部发生在 `/tmp` 下临时的 `LIMA_HOME` 里，不会碰已有的实例：

```bash
wails3 task test:e2e
```

加上 `K8S=true` 还会搭一个真实的 kubeadm 集群，耗时明显更长；`IMAGE_REPOSITORY` 可以指定核心镜像的仓库：

```bash
wails3 task test:e2e K8S=true IMAGE_REPOSITORY=registry.cn-hangzhou.aliyuncs.com/google_containers
```

这类测试如果被中途杀掉，临时的 `LIMA_HOME` 会留下来，按测试文件开头的说明手动清理。
