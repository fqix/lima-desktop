# Lima Desktop for VS Code

**English** · [简体中文](README.zh-CN.md)

Manage [Lima](https://lima-vm.io/) virtual machines, and the Kubernetes clusters built with
[Lima Desktop](https://github.com/fqix/lima-desktop), without leaving VS Code.

Like the desktop app, the extension keeps no state of its own: everything goes through the
`limactl` on your machine, and the clusters are the ones Lima Desktop records in
`~/.lima/_desktop/clusters.json`.

## Features

- **Instances** view in the activity bar: status, CPUs and memory, and the cluster an instance
  belongs to. It follows `limactl watch`, so instances started or stopped elsewhere update on
  their own.
- **Start, stop, force stop, restart and delete** an instance. A start shows the progress of
  `limactl start`, and everything limactl prints goes to the *Lima* output channel. Protected
  instances and cluster nodes cannot be deleted from here.
- **New instance** wizard: pick a built-in template, grouped and starred the way Lima Desktop shows
  them, or a YAML file; name it; set CPUs, memory and disk (empty keeps the template's values);
  create it, or create and start it.
- **Instance maintenance**, in the context menu: edit the configuration (CPUs, memory, disk),
  clone, rename, snapshots (QEMU only; Lima does not implement them for vz), protect and
  unprotect. Clone, rename and edit need the instance to be stopped; cluster nodes cannot be
  cloned or renamed.
- **Open a shell** (`limactl shell`) in the integrated terminal.
- **Connect with Remote - SSH**, in this window or a new one. The first time, the extension
  offers to add `Include ~/.lima/*/ssh.config` to the top of `~/.ssh/config` (or the file set in
  `remote.SSH.configFile`), so that the `lima-<name>` host of every instance is known to ssh. It
  asks before it writes anything.
- **Kubernetes Clusters** view: the clusters created with Lima Desktop and their nodes. Start a
  cluster (the control plane, then the workers) or stop it (the workers, then the control plane),
  show its nodes (`kubectl get nodes -o wide`), open a terminal with `KUBECONFIG` set to the
  cluster, copy the kubeconfig path or open the file.
- **Open Lima Desktop** for what the extension does not do: creating clusters and adding or
  removing their nodes, mounts and networks of an instance, disks, networks, diagnostics.
- English and Chinese, following the language of VS Code.

## Requirements

- [Lima](https://lima-vm.io/docs/installation/). The extension uses, in this order, the
  `lima.limactlPath` setting, the limactl set in Lima Desktop, `limactl` in `PATH`, the usual
  install locations (`/opt/homebrew/bin`, `/usr/local/bin`, ...) and the Lima downloaded by Lima
  Desktop.
- [Remote - SSH](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-ssh)
  to connect to an instance.
- VS Code 1.90 or later.

## Settings

| Setting | Description |
|---|---|
| `lima.limactlPath` | Path of the `limactl` to use; empty to find it as described above. |
| `lima.remote.defaultFolder` | Folder to open in the instance when connecting; empty to be asked, with the home directory in the instance as the suggestion. |
| `lima.desktopApp.path` | Path of Lima Desktop; empty to look in the usual install locations. |

## Development

```bash
cd vscode-extension
npm ci
npm run check     # type check
npm test          # unit tests (node --test)
npm run test:integration  # in a real VS Code, against a fake limactl (macOS and Linux)
npm run build     # bundle into dist/
npm run package   # build lima-desktop-vscode.vsix
```

Press <kbd>F5</kbd> with `vscode-extension` open to start an Extension Development Host, or install
the `.vsix` with `code --install-extension lima-desktop-vscode.vsix`.

## Releasing

CI ([`vscode-extension.yml`](../.github/workflows/vscode-extension.yml)) runs the type check, the
unit tests and, on macOS and Linux, the integration tests in a real VS Code, and packages the
VSIX, for every push to `main` and every pull request that touches `vscode-extension/`.

To release version X.Y.Z:

1. Set `version` in `package.json` to X.Y.Z (`npm version X.Y.Z --no-git-tag-version`).
2. In `CHANGELOG.md`, rename `[Unreleased]` to `[X.Y.Z] - <date>` and start a new empty
   `[Unreleased]` above it.
3. Commit, then push a tag `vscode-vX.Y.Z` on that commit.

The tag starts [`vscode-extension-release.yml`](../.github/workflows/vscode-extension-release.yml):
it runs CI again, checks the tag against `package.json`, publishes the VSIX to the VS Code
Marketplace and Open VSX, and creates a GitHub release with the VSIX and the changelog section.
That release is never marked as the latest one, because the install scripts and the update check
of the desktop app read the latest release.

If the release fails for a reason outside the repository (the Azure or Open VSX setup, a secret,
the network), fix it and re-run the failed job: `gh run rerun <run id> --failed`. The VSIX built
by the first attempt is reused, and both publish steps skip a version that is already in their
store. The artifact is kept for 14 days; after that, push the tag again. A re-run checks out the
tagged commit again, so for a cause in the repository (`CHANGELOG.md`, `package.json`, the
workflow) commit the fix, delete the tag and push it again on the new commit.

### One-time setup

Publishing needs no stored token, but this setup once:

- **Marketplace.** The secrets `AZURE_CLIENT_ID` and `AZURE_TENANT_ID` (on the repository or on
  the `marketplace-publish` environment) of a managed identity that is a member of the `fqix`
  publisher. The identity needs a federated credential, added with the scenario "Other" so that
  the subject can be entered exactly:
  - issuer `https://token.actions.githubusercontent.com`, audience `api://AzureADTokenExchange`;
  - subject `repo:fqix@10048504/lima-desktop@1484384613:environment:marketplace-publish`. GitHub
    puts the numeric IDs of the owner and the repository into the subject of this repository; a
    credential for `repo:fqix/lima-desktop:...` does not match. The "Sign in to Azure" step logs
    the subject it presents.
- **Environment.** GitHub creates `marketplace-publish` on the first run if it does not exist.
  Add required reviewers to it to approve every publish by hand.
- **Open VSX.** Trusted publishers are registered per extension, and only for one that exists,
  so the first release fails at "Publish to Open VSX". Then:
  1. Publish that version by hand with a personal access token of an account that is a member of
     the `fqix` namespace (it exists already; elsewhere create it first with
     `npx ovsx@1.2.0 create-namespace <name>`), using the VSIX of the release run:

     ```bash
     gh run download <run id> --repo fqix/lima-desktop -n lima-desktop-vscode -D /tmp/vsix
     printf 'OVSX_PAT: '; read -rs OVSX_PAT; echo; export OVSX_PAT
     npx --yes ovsx@1.2.0 publish /tmp/vsix/lima-desktop-vscode.vsix
     ```

  2. Register the trusted publisher for `fqix.lima-desktop-vscode` at
     [open-vsx.org/user-settings/trusted-publishers](https://open-vsx.org/user-settings/trusted-publishers):
     repository `fqix/lima-desktop`, workflow `vscode-extension-release.yml`, environment
     `marketplace-publish`.
  3. Re-run the failed job of the release run, which then creates the GitHub release.
