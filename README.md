<p align="center">
  <img src="build/appicon.png" alt="Lima Desktop" width="128" />
</p>

<h1 align="center">Lima Desktop</h1>

<p align="center">
  A desktop client for <a href="https://lima-vm.io/">Lima</a> virtual machines and the Kubernetes clusters you build on them.
</p>

<p align="center">
  <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a>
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
  <img src="docs/images/instances.png" alt="Instance list" width="820" />
</p>

Lima Desktop is a graphical front end for `limactl`. Instance state is visible at a glance, creating a VM is a guided wizard, starting one shows its progress and logs, and several VMs can be grouped and managed as one Kubernetes cluster. A [VS Code extension](#vs-code-extension) brings the same instances and clusters into the editor.

The app keeps no VM state of its own. Everything goes through the `limactl` on your machine, so you can mix it freely with the command line.

## Features

- **Instances** – live list and status; a creation wizard (built-in templates or custom YAML, validated by `limactl` before you commit); start, stop, restart, delete, clone, rename, edit, protect, start at login, factory reset and snapshots.
- **Instance details** – overview, live logs, an embedded terminal and the instance's `lima.yaml`; open a shell in the system terminal, copy the SSH command, copy files, set up a SOCKS tunnel, take a screenshot.
- **Kubernetes** – multi-node clusters on Lima's own `k8s` template (kubeadm), with a choice of CNI (flannel, Cilium, Calico), CSI and Ingress, image mirrors and editable node templates; add or remove workers, start, stop, reset and delete a cluster, and export a ready-to-use kubeconfig.
- **Disks and networks** – the equivalents of `limactl disk` and `limactl network`.
- **Diagnostics** – `limactl info`, the sudoers check and cache pruning.
- **English and Chinese** – follows the system language and can be switched from the sidebar.
- **VS Code extension** – the instances and clusters in the VS Code activity bar: create, start, stop, edit, clone, rename and snapshot instances, start and stop clusters, open a shell, connect with Remote - SSH and open a terminal with a cluster's `KUBECONFIG`. See [VS Code extension](#vs-code-extension).

<p align="center">
  <img src="docs/images/kubernetes.png" alt="A Kubernetes cluster" width="410" />
  <img src="docs/images/cluster-wizard.png" alt="Choosing cluster components" width="410" />
</p>

## Requirements

- macOS is the primary platform; development and testing happen on Apple silicon only so far.
- Packages for Linux and Windows are built as well but have not been tested yet. On Windows, where Lima itself is still experimental, the embedded terminal and "Open in system terminal" are not available.
- [Lima](https://lima-vm.io/docs/installation/), for example `brew install lima`. Tested with Lima 2.3.0. The app looks for `limactl` in `PATH` and in the usual install locations such as `/opt/homebrew/bin` and `/usr/local/bin`. If there is none, it can [download Lima](#downloading-lima) for you.

## Installation

### One-line install

macOS and Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.ps1 | iex
```

The scripts download the package for your platform from the latest release, check it against `SHA256SUMS` and install it:

- **macOS** – the app is copied to `/Applications` as `Lima Desktop.app`. Installed this way, macOS does not block the first launch.
- **Linux** – the `.deb`, `.rpm` or `.pkg.tar.zst` is installed with `apt-get`, `dnf` / `yum` / `zypper` or `pacman`, which asks for `sudo`. On other distributions the AppImage is put into `~/.local/bin`.
- **Windows** – the installer runs silently; Windows asks for administrator rights.

Run the same command again to upgrade. To install a particular version, set `LIMA_DESKTOP_VERSION`:

```bash
curl -fsSL https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.sh | LIMA_DESKTOP_VERSION=v0.1.0 sh
```

The other options are listed at the top of [`scripts/install.sh`](scripts/install.sh) and [`scripts/install.ps1`](scripts/install.ps1). If you would rather read a script before running it, download it first and run the file.

### Download

To install by hand instead, take a package from the [releases page](https://github.com/fqix/lima-desktop/releases):

| Platform | Files |
|---|---|
| macOS, Apple silicon / Intel | `lima-desktop-<version>-macos-arm64.dmg` / `-macos-amd64.dmg` |
| Linux, amd64 / arm64 | `.AppImage`, `.deb`, `.rpm` and `.pkg.tar.zst` |
| Windows, amd64 | `lima-desktop-<version>-windows-amd64-installer.exe` |

`SHA256SUMS` in the same release lists the checksum of every file.

The macOS builds are signed ad hoc and not notarized, so macOS blocks the first launch. Allow it under **System Settings → Privacy & Security**, or remove the quarantine attribute after copying the app to `/Applications`:

```bash
xattr -dr com.apple.quarantine "/Applications/Lima Desktop.app"
```

### VS Code extension

**Lima Desktop for VS Code** puts the instances and the clusters in the activity bar of VS Code. Install it from the [VS Code Marketplace](https://marketplace.visualstudio.com/items?itemName=fqix.lima-desktop-vscode), or from [Open VSX](https://open-vsx.org/extension/fqix/lima-desktop-vscode) for VSCodium, Cursor and other editors built on VS Code. From the command line (`codium` or `cursor` instead of `code` for those):

```bash
code --install-extension fqix.lima-desktop-vscode
```

The VSIX is also attached to every [`vscode-v*` release](https://github.com/fqix/lima-desktop/releases?q=vscode-v&expanded=true). It needs VS Code 1.90 or later and `limactl`, and works without the app; the clusters it shows are the ones created in the app. Connecting to an instance needs Remote - SSH (Open Remote - SSH in VSCodium). Its features, settings and development are described in [its README](vscode-extension/README.md).

### Build from source

On macOS you need the Xcode Command Line Tools (`xcode-select --install`), Go (the version in `go.mod`), Node.js 22 and the `wails3` CLI that matches the Wails version in `go.mod`:

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

```bash
git clone https://github.com/fqix/lima-desktop.git
```

```bash
cd lima-desktop && wails3 package
```

This produces `bin/Lima Desktop.app`, signed ad hoc. Open it directly or move it to `/Applications`.

## Usage

1. Open the app. The sidebar footer shows the `limactl` it found; if none is found, the instance page offers to download Lima and explains how to install it yourself.
2. **Instances → New instance** walks through template, resources, mounts and network, then creates and optionally starts the VM. Progress and logs are shown while it boots.
3. **Kubernetes → New cluster** creates a control plane and any number of workers. Nodes are named `<cluster>-cp` and `<cluster>-worker-N`. When the cluster is up, **Connect** shows the exported kubeconfig and the commands to use it.

   Storage is local-path-provisioner by default. Each node keeps its volumes on its own disk, so a volume can only be used on the node it was created on. If you give the wizard a host directory, every node mounts that directory instead and the volumes are shared: any node can read and write them (`ReadWriteMany`), and the data stays on your machine when the cluster is deleted. A shared directory does not keep file ownership (`chown` is ignored on macOS and refused on Linux), so it is not for programs such as PostgreSQL that insist on owning their data directory. This option is tested on macOS and Linux; it has not been tried on Windows.
4. Change the language from **Language** at the bottom of the sidebar.

Things worth knowing:

- The app keeps its own files in `_desktop/` inside the Lima home (`~/.lima/_desktop/`, or `$LIMA_HOME/_desktop/` when that variable is set): `settings.json` holds the settings, `clusters.json` records which instances form which cluster, and `kubeconfigs/` holds the exported kubeconfigs. Those contain the cluster admin certificate and are readable by the current user only. Lima ignores directories whose name starts with `_`, so this one is never taken for an instance. Versions up to 0.4.0 kept these files in the configuration directory of the system (`~/Library/Application Support/lima-desktop/` on macOS, `~/.config/lima-desktop/` on Linux, `%AppData%\lima-desktop\` on Windows); those files are left where they are and are not read any more. After upgrading from such a version the app starts with default settings and lists no clusters, while the instances themselves are untouched. To keep the settings and the cluster records, quit the app and copy `settings.json` and `clusters.json` into the new directory. Exported kubeconfigs are written to the new path the next time you open **Connect**: update `KUBECONFIG` if you set it to the old one.
- A cluster owns the instances recorded as its nodes. Deleting a cluster deletes all of them, and their names cannot be used by other instances while the cluster exists.
- Resetting a cluster deletes all its instances and creates them again under the same names with the settings the cluster has (version, number and size of the nodes, components, API port). Everything in the cluster is lost and its certificates change: the kubeconfig file the app exported is written again, a copy kept elsewhere has to be exported again. Volume data kept in a host directory is not cleaned up.
- Error messages from `limactl` are shown verbatim, in English, so that they can be searched for.

### Downloading Lima

When no `limactl` is found, **Download Lima** on the instance page fetches it for you:

- The app downloads the official release archive of the Lima version it is tested with (currently 2.3.0) from GitHub, checks it against the SHA-256 checksum built into the app and unpacks it to `lima/<version>/` in its data directory: `~/Library/Application Support/lima-desktop/` on macOS, `~/.local/share/lima-desktop/` on Linux and `%LocalAppData%\lima-desktop\` on Windows. No administrator rights are needed and nothing else on the system is changed. The app starts using it right away.
- A Lima you installed yourself always takes precedence. The downloaded copy is only used when no other `limactl` is found.
- On Linux, Lima also needs QEMU, and on Windows it needs WSL2. The app does not install those.
- The download honours the `HTTPS_PROXY` environment variable. To download from a mirror, or to use another Lima version, start the app with `LIMA_DESKTOP_LIMA_RELEASE` set to the path of a JSON file like the one below. Files are fetched from `<baseURL>/v<version>/<name>`, and the keys under `assets` are `<os>/<arch>` as Go names them (`darwin`, `linux`, `windows`; `arm64`, `amd64`).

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

### Settings

**Settings** in the sidebar holds two things. They are saved in `settings.json` in the configuration directory of the app.

- **limactl location.** By default the app finds `limactl` itself: in `PATH`, in the usual install locations, then the copy it downloaded. You can instead give the path of the one to use, for example another Lima version you built yourself. The change applies at once; it is refused while an instance or cluster operation is running.
- **Updates.** When it starts, at most once a day, the app looks for a newer release of Lima Desktop and of Lima, and marks the Settings entry when there is one. The check only asks github.com where `releases/latest` of the two repositories points to; nothing about you or your machine is sent. You can turn it off, or check by hand with **Check now**. When there is a newer Lima Desktop, **Download and install** fetches it, checks it against the `SHA256SUMS` of the release and replaces the running copy; the new version is used after a restart. That works for the app in `/Applications` on macOS, for the AppImage on Linux and, by running the installer, on Windows. A copy installed from a `.deb`, `.rpm` or pacman package needs administrator rights to be replaced, so there the app shows the one-line install command to run instead. To look somewhere else, such as a mirror, start the app with `LIMA_DESKTOP_UPDATE_BASE_URL` set to the address that replaces `https://github.com`.

## Development

Run in development mode with hot reload for both the frontend and the Go backend:

```bash
wails3 dev
```

Build the binary to `bin/lima-desktop`:

```bash
wails3 build
```

`main.go` embeds `frontend/dist`, which is not checked in. On a fresh clone run `wails3 build` once (it generates the bindings and bundles the frontend) before using `go build`, `go vet` or `go test` on the root package or `./...`. The packages under `internal/` do not depend on it.

`frontend/bindings/` is generated by Wails from the Go services. After changing a service method or type, regenerate it (`wails3 build` does) and commit the result.

### Releasing

Pushing a tag such as `v0.2.0` runs the [release workflow](.github/workflows/release.yml). It takes the version from the tag, packages the app for macOS, Linux and Windows, and creates a draft release with the packages and their checksums. Check the packages, then publish the draft on GitHub. The workflow can also be started by hand from the Actions tab to try the packaging without creating a release.

The VS Code extension is released separately, with tags such as `vscode-v0.1.0`; see [its README](vscode-extension/README.md#releasing).

The version, bundle identifier and other metadata of the packages come from `build/config.yml`; the platform files under `build/` are generated from it with `wails3 task update:build-assets`.

### Project layout

| Path | Contents |
|---|---|
| `main.go` | Entry point: registers the services and creates the window |
| `internal/lima/` | The `limactl` wrapper, the only place that talks to Lima |
| `internal/service/` | Services exposed to the frontend: instances, clusters, terminal, disks, networks, diagnostics |
| `frontend/src/pages/` | The pages of the UI |
| `frontend/src/i18n/` | Message tables (`zh.tsx` defines the structure, `en.tsx` must match its keys) |
| `frontend/e2e/` | UI end-to-end tests and the fake `limactl` they run against |
| `build/` | Wails build configuration, packaging files and the app icon |
| `scripts/` | The install scripts |
| `vscode-extension/` | The VS Code extension, a separate npm package |

## Testing

Unit tests run against a fake `limactl` and never touch a VM:

```bash
go test -race ./internal/...
```

UI end-to-end tests (Playwright) drive the server build of the app in headless Chromium, again against a fake `limactl`. Download Chromium once:

```bash
(cd frontend && npm run e2e:install)
```

```bash
wails3 task test:e2e:ui
```

End-to-end tests against the real `limactl` create, start, operate and delete an actual VM (about a minute once the image is cached). Everything happens in a temporary `LIMA_HOME` under `/tmp`, so your existing instances are never touched:

```bash
wails3 task test:e2e
```

Add `K8S=true` to also build a real kubeadm cluster, which takes considerably longer. `IMAGE_REPOSITORY` selects the registry for the Kubernetes core images:

```bash
wails3 task test:e2e K8S=true IMAGE_REPOSITORY=registry.example.com/k8s
```

If such a run is killed half way, its temporary `LIMA_HOME` is left behind; the comment at the top of `internal/service/e2e_test.go` explains how to clean it up.

The VS Code extension has its own tests in `vscode-extension/`: unit tests, and integration tests that run in a real VS Code against a fake `limactl` (macOS and Linux; on Linux without a display, run them under `xvfb-run -a`). CI also runs the type check:

```bash
(cd vscode-extension && npm ci && npm run check && npm test && npm run test:integration)
```

## Contributing

Issues and pull requests are welcome. Before opening a pull request, please:

- run `gofmt`, `go vet ./...`, the unit tests and `wails3 task test:e2e:ui`;
- regenerate and commit `frontend/bindings/` if you changed a Go service;
- add every new UI string to both `frontend/src/i18n/zh.tsx` and `en.tsx`;
- write commit messages in the [Conventional Commits](https://www.conventionalcommits.org/) style.

## License

[MIT](LICENSE)

## Acknowledgements

Lima Desktop builds on [Lima](https://github.com/lima-vm/lima), [Wails](https://github.com/wailsapp/wails), [shadcn/ui](https://ui.shadcn.com/) and [xterm.js](https://xtermjs.org/).

It is an independent project and is not affiliated with or endorsed by the Lima project.
