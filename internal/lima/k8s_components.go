package lima

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The kinds of components.
const (
	ComponentCNI     = "cni"
	ComponentCSI     = "csi"
	ComponentIngress = "ingress"
)

// The fixed options of the component catalog.
const (
	// ComponentNone means nothing is installed (only valid for CSI and Ingress).
	ComponentNone = "none"
	// ComponentCustom means the user supplies manifest URLs, installed with kubectl apply.
	ComponentCustom = "custom"

	cniFlannel = "flannel"
	cniCilium  = "cilium"
	cniCalico  = "calico"

	csiLocalPath = "local-path"

	ingressTraefik      = "traefik"
	ingressEnvoyGateway = "envoy-gateway"
)

var (
	// Component versions, for example 1.20.5, v3.33.1, v0.28.9.
	componentVersionRE = regexp.MustCompile(`^v?[0-9]+(?:\.[0-9]+){1,2}(?:[-.][0-9A-Za-z.]+)?$`)
	// Manifest URLs end up in a script that runs inside the VM, so only https and characters that
	// need no escaping are allowed.
	manifestURLRE = regexp.MustCompile(`^https://[A-Za-z0-9._~:/?#@!&=+,;%-]+$`)

	// The part of the k8s template that installs flannel:
	//     {{if eq .Param.flannelVersion "latest" }}
	//     kubectl apply -f …/latest/download/kube-flannel.yml
	//     {{else}}
	//     kubectl apply -f …/download/{{.Param.flannelVersion}}/kube-flannel.yml
	//     {{end}}
	flannelBlockRE = regexp.MustCompile(`(?m)^([ \t]*)\{\{\s*if eq \.Param\.flannelVersion "latest"\s*\}\}[ \t]*\n(?:.*\n)*?[ \t]*\{\{\s*end\s*\}\}[ \t]*\n`)
	// The definition of flannelVersion in the param section, together with the comment line above
	// it.
	flannelParamRE = regexp.MustCompile(`(?m)^(?:[ \t]*#[^\n]*flannel[^\n]*\n)?[ \t]*flannelVersion:[^\n]*\n`)
	// The default value of flannelVersion.
	flannelVersionRE = regexp.MustCompile(`(?m)^[ \t]*flannelVersion:[ \t]*"?([^"\s]+)"?[ \t]*$`)
)

// Text is user-facing text in both languages; the UI takes the one for the current language.
type Text struct {
	ZH string `json:"zh"`
	EN string `json:"en"`
}

// same is for text that needs no translation, such as product names.
func same(text string) Text {
	return Text{ZH: text, EN: text}
}

// Component is one option of the component catalog.
type Component struct {
	ID          string `json:"id"`
	Name        Text   `json:"name"`
	Description Text   `json:"description"`
	// An empty DefaultVersion means this option has no version to choose.
	DefaultVersion string `json:"defaultVersion"`
	// DefaultDataDir is where the component keeps its volumes on a node by default. It is only set
	// for components whose data directory can be chosen (see ComponentChoice.DataDir).
	DefaultDataDir string `json:"defaultDataDir"`
}

// ComponentCatalog holds the components that can be chosen when creating a cluster.
type ComponentCatalog struct {
	CNI     []Component `json:"cni"`
	CSI     []Component `json:"csi"`
	Ingress []Component `json:"ingress"`
}

// ComponentChoice is what the user chose for one kind of component.
type ComponentChoice struct {
	ID string `json:"id"`
	// An empty Version means the default version of the catalog.
	Version string `json:"version"`
	// Manifests is only used when ID is ComponentCustom: the manifest URLs to kubectl apply.
	Manifests []string `json:"manifests"`
	// DataDir and HostDir are only used by local-path-provisioner.
	//
	// DataDir is the directory on the nodes that volumes are kept in. NormalizeComponents fills in
	// LocalPathDefaultDir for a new cluster; in the record of a cluster created before the
	// directory could be chosen it is empty, which means the directory of the official manifest.
	//
	// HostDir, when not empty, is a directory on the host that every node mounts writable at
	// DataDir. Volumes are then kept on the host, shared by all nodes: they can be used from any
	// node (ReadWriteMany included) and outlive the cluster. When empty, each node keeps its
	// volumes on its own disk and a volume can only be used on the node it was created on.
	//
	// Tested with Lima 2.3.0 by TestE2EClusterSharedStorage, on macOS (vz, virtiofs) and on Linux
	// (QEMU, 9p): pods on two nodes read each other's files, also when not running as root. File
	// ownership is not kept on such a mount. On macOS every file shows as 0:0 in the guest and
	// chown succeeds without changing anything; on Linux files show the uid of the host user and
	// chown fails with "Operation not permitted". Workloads that insist on owning their data
	// directory do not work on it.
	DataDir string `json:"dataDir"`
	HostDir string `json:"hostDir"`
}

// ClusterComponents holds all the components chosen for a cluster.
type ClusterComponents struct {
	CNI     ComponentChoice `json:"cni"`
	CSI     ComponentChoice `json:"csi"`
	Ingress ComponentChoice `json:"ingress"`
}

// K8sComponentCatalog returns the component catalog. flannelVersion is the default flannel
// version of the k8s template on this machine.
//
// How each component is installed and its default version come from its official documentation
// (checked in 2026-12): Cilium with the cilium CLI, Calico with the calico.yaml manifest,
// local-path-provisioner with the manifest in its repository; Traefik and Envoy Gateway are
// officially installed with Helm only.
func K8sComponentCatalog(flannelVersion string) ComponentCatalog {
	none := Text{ZH: "不安装", EN: "None"}
	custom := Component{
		ID:   ComponentCustom,
		Name: Text{ZH: "自定义清单", EN: "Custom manifests"},
		Description: Text{
			ZH: "填写清单地址，用 kubectl apply 安装",
			EN: "Provide manifest URLs; they are installed with kubectl apply",
		},
	}
	return ComponentCatalog{
		CNI: []Component{
			{
				ID: cniFlannel, Name: same("flannel"), DefaultVersion: flannelVersion,
				Description: Text{
					ZH: "Lima 模板默认的网络插件，简单的 VXLAN 覆盖网络",
					EN: "The default network plugin of the Lima template: a simple VXLAN overlay network",
				},
			},
			{
				ID: cniCilium, Name: same("Cilium"), DefaultVersion: "1.20.5",
				Description: Text{
					ZH: "基于 eBPF 的网络、网络策略与可观测性，用 cilium CLI 安装",
					EN: "eBPF-based networking, network policy and observability, installed with the cilium CLI",
				},
			},
			{
				ID: cniCalico, Name: same("Calico"), DefaultVersion: "v3.33.1",
				Description: Text{
					ZH: "支持网络策略，用官方 calico.yaml 清单安装（适合 50 个节点以内）",
					EN: "Supports network policy; installed from the official calico.yaml manifest (for up to 50 nodes)",
				},
			},
			custom,
		},
		CSI: []Component{
			{
				ID: ComponentNone, Name: none,
				Description: Text{
					ZH: "集群里没有 StorageClass，PVC 需要手动提供 PV",
					EN: "The cluster has no StorageClass; PVs for PVCs have to be provided manually",
				},
			},
			{
				ID: csiLocalPath, Name: same("local-path-provisioner"), DefaultVersion: "v0.0.38",
				DefaultDataDir: LocalPathDefaultDir,
				Description: Text{
					ZH: "用节点本地目录动态供给 PV，并设为默认 StorageClass",
					EN: "Dynamically provisions PVs from local directories on the nodes and becomes the default StorageClass",
				},
			},
			custom,
		},
		Ingress: []Component{
			{
				ID: ComponentNone, Name: none,
				Description: Text{ZH: "不部署入口控制器", EN: "No ingress controller is deployed"},
			},
			// The version is that of the Helm chart (43.0.0 is Traefik v3.8.0). The structure of the chart
			// values changes between versions, so the version is pinned.
			{
				ID: ingressTraefik, Name: same("Traefik"), DefaultVersion: "43.0.0",
				Description: Text{
					ZH: "同时支持 Ingress 和 Gateway API，用 Helm 安装，以 NodePort 暴露；版本号是 chart 版本",
					EN: "Supports both Ingress and the Gateway API; installed with Helm and exposed as a NodePort. The version is the chart version",
				},
			},
			{
				ID: ingressEnvoyGateway, Name: same("Envoy Gateway"), DefaultVersion: "v1.10.0",
				Description: Text{ZH: "Gateway API 的实现，用 Helm 安装", EN: "An implementation of the Gateway API, installed with Helm"},
			},
			custom,
		},
	}
}

// NormalizeComponents validates what the user chose and fills the gaps with defaults: flannel
// for the CNI, nothing for CSI and Ingress.
func NormalizeComponents(components ClusterComponents, catalog ComponentCatalog) (ClusterComponents, error) {
	var err error
	if components.CNI, err = normalizeChoice(ComponentCNI, components.CNI, catalog.CNI, cniFlannel); err != nil {
		return ClusterComponents{}, err
	}
	if components.CSI, err = normalizeChoice(ComponentCSI, components.CSI, catalog.CSI, ComponentNone); err != nil {
		return ClusterComponents{}, err
	}
	if components.Ingress, err = normalizeChoice(ComponentIngress, components.Ingress, catalog.Ingress, ComponentNone); err != nil {
		return ClusterComponents{}, err
	}
	return components, nil
}

func normalizeChoice(kind string, choice ComponentChoice, options []Component, fallback string) (ComponentChoice, error) {
	if choice.ID == "" {
		choice.ID = fallback
	}
	var option *Component
	for i := range options {
		if options[i].ID == choice.ID {
			option = &options[i]
		}
	}
	if option == nil {
		return ComponentChoice{}, fmt.Errorf("unknown %s component %q", kind, choice.ID)
	}
	choice, err := normalizeStorageDirs(kind, choice)
	if err != nil {
		return ComponentChoice{}, err
	}

	if choice.ID == ComponentCustom {
		if len(choice.Manifests) == 0 {
			return ComponentChoice{}, fmt.Errorf("custom %s component needs at least one manifest URL", kind)
		}
		for _, url := range choice.Manifests {
			if !manifestURLRE.MatchString(url) {
				return ComponentChoice{}, fmt.Errorf("invalid manifest URL %q (must be a plain https URL)", url)
			}
		}
		choice.Version = ""
		return choice, nil
	}

	choice.Manifests = nil
	if option.DefaultVersion == "" {
		choice.Version = ""
		return choice, nil
	}
	if choice.Version == "" {
		choice.Version = option.DefaultVersion
	}
	if !componentVersionRE.MatchString(choice.Version) {
		return ComponentChoice{}, fmt.Errorf("invalid %s version %q", kind, choice.Version)
	}
	return choice, nil
}

// cniInstallScript returns the commands that install the CNI in the init script of the control
// plane (flannel is installed by the template itself and does not come through here). The
// script runs as root with KUBECONFIG already pointing at admin.conf.
func cniInstallScript(choice ComponentChoice) ([]string, error) {
	switch choice.ID {
	case cniCilium:
		// From the "Install the Cilium CLI" section of the Cilium documentation.
		return []string{
			// The init script runs without HOME, which the cilium CLI needs for its cache; without it the
			// CLI exits with an error (observed: "neither $XDG_CACHE_HOME nor $HOME are defined").
			`export HOME=/root`,
			`cd "$(mktemp -d)"`,
			`CILIUM_CLI_VERSION=$(curl -s https://raw.githubusercontent.com/cilium/cilium-cli/main/stable.txt)`,
			`CLI_ARCH=amd64`,
			`if [ "$(uname -m)" = "aarch64" ]; then CLI_ARCH=arm64; fi`,
			`curl -L --fail --remote-name-all https://github.com/cilium/cilium-cli/releases/download/${CILIUM_CLI_VERSION}/cilium-linux-${CLI_ARCH}.tar.gz{,.sha256sum}`,
			`sha256sum --check cilium-linux-${CLI_ARCH}.tar.gz.sha256sum`,
			`tar xzvfC cilium-linux-${CLI_ARCH}.tar.gz /usr/local/bin`,
			`rm cilium-linux-${CLI_ARCH}.tar.gz{,.sha256sum}`,
			`cilium install --version ` + strings.TrimPrefix(choice.Version, "v"),
		}, nil
	case cniCalico:
		// On a kubeadm cluster Calico detects the Pod CIDR by itself; CALICO_IPV4POOL_CIDR does not
		// have to be changed.
		return []string{
			`kubectl apply -f https://raw.githubusercontent.com/projectcalico/calico/` + choice.Version + `/manifests/calico.yaml`,
		}, nil
	case ComponentCustom:
		return applyManifests(choice.Manifests), nil
	default:
		return nil, fmt.Errorf("no install script for CNI %q", choice.ID)
	}
}

func applyManifests(urls []string) []string {
	lines := make([]string, len(urls))
	for i, url := range urls {
		lines[i] = `kubectl apply -f '` + url + `'`
	}
	return lines
}

// K8sControlPlaneTemplate returns the template content to create the control plane from. With
// flannel as the CNI it returns an empty string, which means the k8s template that ships with
// Lima is used as is; for any other CNI the part of the template that installs flannel is
// replaced with the commands that install the chosen one.
func K8sControlPlaneTemplate(stock string, cni ComponentChoice) (string, error) {
	if cni.ID == cniFlannel {
		return "", nil
	}
	script, err := cniInstallScript(cni)
	if err != nil {
		return "", err
	}

	match := flannelBlockRE.FindStringSubmatchIndex(stock)
	if match == nil {
		return "", errors.New("this Lima version's k8s template has no recognizable flannel step, so the CNI cannot be replaced")
	}
	indent := stock[match[2]:match[3]]
	var block strings.Builder
	block.WriteString(indent + "# CNI: " + cni.ID + " (replaced by Lima Desktop)\n")
	for _, line := range script {
		block.WriteString(indent + line + "\n")
	}
	patched := stock[:match[0]] + block.String() + stock[match[1]:]

	// Nothing refers to the flannelVersion param any more, and Lima does not allow an unused param
	// to stay in the template.
	patched = flannelParamRE.ReplaceAllString(patched, "")
	if strings.Contains(patched, ".Param.flannelVersion") {
		return "", errors.New("the k8s template still references flannelVersion after patching")
	}
	return patched, nil
}

// AddonInstallScript returns the script that installs CSI or Ingress on the control plane, or
// an empty string when "none" is chosen. The script is run through
// `limactl shell <control plane> sudo bash -s`.
func AddonInstallScript(kind string, choice ComponentChoice) (string, error) {
	var lines []string
	switch {
	case choice.ID == ComponentNone:
		return "", nil
	case choice.ID == ComponentCustom:
		lines = applyManifests(choice.Manifests)
	case kind == ComponentCSI && choice.ID == csiLocalPath:
		var err error
		if lines, err = localPathInstallScript(choice); err != nil {
			return "", err
		}
	case kind == ComponentIngress && choice.ID == ingressTraefik:
		lines = append(ensureHelm(),
			`helm repo add traefik https://traefik.github.io/charts`,
			`helm repo update`,
			// A bare cluster has no LoadBalancer, so the service is exposed as a NodePort. In chart 43 the
			// value for the service type is service.spec.type (the service.type of older versions is
			// rejected by the schema of the chart; confirmed by running it).
			`helm upgrade --install traefik traefik/traefik --version `+strings.TrimPrefix(choice.Version, "v")+` --namespace traefik --create-namespace --set service.spec.type=NodePort --wait --timeout 10m`,
		)
	case kind == ComponentIngress && choice.ID == ingressEnvoyGateway:
		lines = append(ensureHelm(),
			`helm upgrade --install eg oci://docker.io/envoyproxy/gateway-helm --version `+choice.Version+` -n envoy-gateway-system --create-namespace`,
			`kubectl wait --timeout=5m -n envoy-gateway-system deployment/envoy-gateway --for=condition=Available`,
		)
	default:
		return "", fmt.Errorf("no install script for %s component %q", kind, choice.ID)
	}

	header := []string{
		"set -euo pipefail",
		// helm and similar tools need HOME. It is usually set when running through sudo; this is only
		// a fallback for when it is missing.
		`export HOME="${HOME:-/root}"`,
		"export KUBECONFIG=/etc/kubernetes/admin.conf",
	}
	return strings.Join(append(header, lines...), "\n") + "\n", nil
}

// Traefik and Envoy Gateway are officially installed with Helm only; helm is installed first
// when the VM does not have it.
func ensureHelm() []string {
	return []string{`command -v helm >/dev/null 2>&1 || snap install helm --classic`}
}

// K8sFlannelVersion reads the default flannel version from the k8s template; it returns an
// empty string when there is none to read.
func K8sFlannelVersion(template string) string {
	match := flannelVersionRE.FindStringSubmatch(template)
	if match == nil {
		return ""
	}
	return match[1]
}

// ShellScript hands the script to `sudo bash -s` in the instance on standard input and returns
// the combined output.
func (c *Client) ShellScript(ctx context.Context, name, script string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	if strings.TrimSpace(script) == "" {
		return "", errors.New("empty script")
	}
	cmd := c.command(ctx, "shell", name, "sudo", "bash", "-s")
	out := &tailBuffer{max: 64 * 1024}
	cmd.Stdin = strings.NewReader(script)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("limactl shell: %w", ctx.Err())
		}
		return out.String(), commandError("shell", err, tail(out.String(), stderrTailBytes))
	}
	return out.String(), nil
}
