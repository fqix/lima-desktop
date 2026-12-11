# Lima Desktop for VS Code

[English](README.md) · **简体中文**

在 VS Code 里管理 [Lima](https://lima-vm.io/) 虚拟机，以及用
[Lima Desktop](https://github.com/fqix/lima-desktop) 搭建的 Kubernetes 集群。

和桌面应用一样，扩展自己不保存状态：所有操作都通过本机的 `limactl` 完成，集群信息来自 Lima Desktop
记录在 `~/.lima/_desktop/clusters.json` 里的内容。

## 功能

- 活动栏里的**实例**视图：状态、CPU 和内存、所属集群。跟随 `limactl watch` 实时刷新，在别处启动或停止的实例也会自动更新。
- **启动、停止、强制停止、重启、删除**实例。启动时显示 `limactl start` 的进度，limactl 的所有输出都写到 *Lima* 输出面板。受保护的实例和集群节点不能在这里删除。
- **新建实例**向导：选内置模板（分类和推荐标记与 Lima Desktop 一致）或 YAML 文件，填名称，设置 CPU、内存、磁盘（留空沿用模板的值），然后只创建或创建并启动。
- **实例维护**（右键菜单）：编辑配置（CPU、内存、磁盘）、克隆、重命名、快照（仅 QEMU，Lima 没有为 vz 实现快照）、保护与取消保护。克隆、重命名、编辑配置需要实例先停止；集群节点不能克隆或重命名。
- 在集成终端里**打开 shell**（`limactl shell`）。
- **通过 Remote - SSH 连接**，可以在当前窗口或新窗口中打开。第一次连接时，扩展会提议在 `~/.ssh/config`（或 `remote.SSH.configFile` 指定的文件）开头加上 `Include ~/.lima/*/ssh.config`，让 ssh 认识每个实例的 `lima-<名称>` 主机；写入前会先征得同意。
- **Kubernetes 集群**视图：用 Lima Desktop 创建的集群和节点。可以启动集群（先控制面再工作节点）、停止集群（先工作节点再控制面）、查看节点（`kubectl get nodes -o wide`）、打开带 `KUBECONFIG` 的终端、复制 kubeconfig 路径或打开文件。
- 扩展不做的事（创建集群和增减节点、实例的挂载与网络、磁盘、网络、诊断）可以一键**打开 Lima Desktop** 完成。
- 中英文界面，跟随 VS Code 的语言。

## 依赖

- [Lima](https://lima-vm.io/docs/installation/)。扩展按以下顺序查找 limactl：设置项 `lima.limactlPath`、Lima Desktop 里设置的 limactl、`PATH` 中的 `limactl`、常见安装位置（`/opt/homebrew/bin`、`/usr/local/bin` 等），以及 Lima Desktop 下载的 Lima。
- 连接实例需要 [Remote - SSH](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-ssh)。
- VS Code 1.90 或更高版本。

## 设置

| 设置项 | 说明 |
|---|---|
| `lima.limactlPath` | 要使用的 `limactl` 路径；留空时按上面的顺序查找。 |
| `lima.remote.defaultFolder` | 连接时在实例里打开的目录；留空时每次询问，默认填入实例里的主目录。 |
| `lima.desktopApp.path` | Lima Desktop 的路径；留空时在常见安装位置查找。 |

## 开发

```bash
cd vscode-extension
npm ci
npm run check     # 类型检查
npm test          # 单元测试（node --test）
npm run test:integration  # 在真实 VS Code 里对着假 limactl 跑（macOS 和 Linux）
npm run build     # 打包到 dist/
npm run package   # 生成 lima-desktop-vscode.vsix
```

在 VS Code 里打开 `vscode-extension` 目录后按 <kbd>F5</kbd> 可以启动扩展开发宿主；也可以用
`code --install-extension lima-desktop-vscode.vsix` 安装打好的 `.vsix`。

## 发布

每次推送到 `main` 或者改动了 `vscode-extension/` 的 PR，CI（[`vscode-extension.yml`](../.github/workflows/vscode-extension.yml)）都会做类型检查、单元测试，在 macOS 和 Linux 上用真实的 VS Code 跑集成测试，并打出 VSIX。

发布 X.Y.Z 版本：

1. 把 `package.json` 的 `version` 改成 X.Y.Z（`npm version X.Y.Z --no-git-tag-version`）。
2. 在 `CHANGELOG.md` 里把 `[Unreleased]` 改成 `[X.Y.Z] - <日期>`，并在上面新开一个空的 `[Unreleased]`。
3. 提交，然后在这个提交上推送标签 `vscode-vX.Y.Z`。

标签会触发 [`vscode-extension-release.yml`](../.github/workflows/vscode-extension-release.yml)：重新跑一遍 CI，核对标签和 `package.json` 的版本号，把 VSIX 发布到 VS Code Marketplace 和 Open VSX，并创建附带 VSIX 和更新日志的 GitHub Release。这个 Release 不会被标为 latest，因为桌面版的安装脚本和更新检查读的是 latest release。

发布失败的原因如果在仓库之外（Azure 或 Open VSX 的配置、secret、网络），修好后重跑失败的任务即可：`gh run rerun <run id> --failed`。重跑会沿用第一次打出的 VSIX，两个发布步骤遇到商店里已有的版本会跳过。这个 artifact 只保留 14 天，过期后要重新推送标签。重跑时检出的仍是打标签的那个提交，所以原因在仓库里（`CHANGELOG.md`、`package.json`、工作流）时，要先提交修复，删掉标签，再在新提交上重新推送。

### 一次性配置

发布不需要保存任何 token，但需要先配置一次：

- **Marketplace**：在仓库或 `marketplace-publish` 环境里放 `AZURE_CLIENT_ID` 和 `AZURE_TENANT_ID` 两个 secret，对应的托管身份要是 Marketplace 上 `fqix` 发布者的成员。给这个身份添加联合凭据时，方案选「其他」，这样才能原样填写使用者标识符：
  - 颁发者 `https://token.actions.githubusercontent.com`，受众 `api://AzureADTokenExchange`；
  - 使用者标识符 `repo:fqix@10048504/lima-desktop@1484384613:environment:marketplace-publish`。这个仓库的 subject 里带有账号和仓库的数字 ID，写成 `repo:fqix/lima-desktop:...` 的凭据匹配不上。「Sign in to Azure」这一步的日志会打印实际的 subject。
- **环境**：`marketplace-publish` 不存在时，GitHub 会在第一次运行时自动创建。想每次发布前人工批准，可以给它加上 Required reviewers。
- **Open VSX**：trusted publisher 按扩展登记，而且只能给已经存在的扩展登记，所以第一次发版会在「Publish to Open VSX」这一步失败。之后：
  1. 用 `fqix` 命名空间成员账号的个人 access token，手动发布这个版本。这个命名空间已经存在；换到别处时，先用 `npx ovsx@1.2.0 create-namespace <名称>` 创建。用发版运行打出的 VSIX：

     ```bash
     gh run download <run id> --repo fqix/lima-desktop -n lima-desktop-vscode -D /tmp/vsix
     printf 'OVSX_PAT: '; read -rs OVSX_PAT; echo; export OVSX_PAT
     npx --yes ovsx@1.2.0 publish /tmp/vsix/lima-desktop-vscode.vsix
     ```

  2. 在 [open-vsx.org/user-settings/trusted-publishers](https://open-vsx.org/user-settings/trusted-publishers) 为 `fqix.lima-desktop-vscode` 登记：仓库 `fqix/lima-desktop`，工作流 `vscode-extension-release.yml`，环境 `marketplace-publish`。
  3. 重跑发版运行里失败的任务，这次会创建 GitHub Release。
