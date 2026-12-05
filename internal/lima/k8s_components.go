package lima

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// 组件的种类。
const (
	ComponentCNI     = "cni"
	ComponentCSI     = "csi"
	ComponentIngress = "ingress"
)

// 组件目录里的固定选项。
const (
	// ComponentNone 表示不安装（只对 CSI 和 Ingress 有效）。
	ComponentNone = "none"
	// ComponentCustom 表示由用户提供清单地址，用 kubectl apply 安装。
	ComponentCustom = "custom"

	cniFlannel = "flannel"
	cniCilium  = "cilium"
	cniCalico  = "calico"

	csiLocalPath = "local-path"

	ingressTraefik      = "traefik"
	ingressEnvoyGateway = "envoy-gateway"
)

var (
	// 组件版本，例如 1.20.5、v3.33.1、v0.28.9。
	componentVersionRE = regexp.MustCompile(`^v?[0-9]+(?:\.[0-9]+){1,2}(?:[-.][0-9A-Za-z.]+)?$`)
	// 清单地址会被写进在虚拟机里执行的脚本，只允许 https 和不需要转义的字符。
	manifestURLRE = regexp.MustCompile(`^https://[A-Za-z0-9._~:/?#@!&=+,;%-]+$`)

	// k8s 模板里安装 flannel 的那一段：
	//     {{if eq .Param.flannelVersion "latest" }}
	//     kubectl apply -f …/latest/download/kube-flannel.yml
	//     {{else}}
	//     kubectl apply -f …/download/{{.Param.flannelVersion}}/kube-flannel.yml
	//     {{end}}
	flannelBlockRE = regexp.MustCompile(`(?m)^([ \t]*)\{\{\s*if eq \.Param\.flannelVersion "latest"\s*\}\}[ \t]*\n(?:.*\n)*?[ \t]*\{\{\s*end\s*\}\}[ \t]*\n`)
	// param 段里 flannelVersion 的定义，连同它上面的注释行。
	flannelParamRE = regexp.MustCompile(`(?m)^(?:[ \t]*#[^\n]*flannel[^\n]*\n)?[ \t]*flannelVersion:[^\n]*\n`)
	// flannelVersion 的默认值。
	flannelVersionRE = regexp.MustCompile(`(?m)^[ \t]*flannelVersion:[ \t]*"?([^"\s]+)"?[ \t]*$`)
)

// Text 是给用户看的双语文案，界面按当前语言取其中一份。
type Text struct {
	ZH string `json:"zh"`
	EN string `json:"en"`
}

// same 用于产品名这类不需要翻译的文案。
func same(text string) Text {
	return Text{ZH: text, EN: text}
}

// Component 是组件目录里的一个选项。
type Component struct {
	ID          string `json:"id"`
	Name        Text   `json:"name"`
	Description Text   `json:"description"`
	// DefaultVersion 为空表示这个选项没有可调的版本号。
	DefaultVersion string `json:"defaultVersion"`
}

// ComponentCatalog 是创建集群时可以选择的组件。
type ComponentCatalog struct {
	CNI     []Component `json:"cni"`
	CSI     []Component `json:"csi"`
	Ingress []Component `json:"ingress"`
}

// ComponentChoice 是用户对某一类组件的选择。
type ComponentChoice struct {
	ID string `json:"id"`
	// Version 为空时用目录里的默认版本。
	Version string `json:"version"`
	// Manifests 只在 ID 为 ComponentCustom 时使用：要 kubectl apply 的清单地址。
	Manifests []string `json:"manifests"`
}

// ClusterComponents 是一个集群选用的全部组件。
type ClusterComponents struct {
	CNI     ComponentChoice `json:"cni"`
	CSI     ComponentChoice `json:"csi"`
	Ingress ComponentChoice `json:"ingress"`
}

// K8sComponentCatalog 返回组件目录。flannelVersion 是本机 k8s 模板默认的 flannel 版本。
//
// 各组件的安装方式和默认版本取自它们的官方文档（2026-12 核对）：
// Cilium 用 cilium CLI，Calico 用 calico.yaml 清单，local-path-provisioner 用仓库里的清单，
// Traefik 和 Envoy Gateway 官方只提供 Helm 安装。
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
			// 版本号是 Helm chart 的版本（43.0.0 对应 Traefik v3.8.0）。chart 的参数结构随版本变化，所以固定版本。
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

// NormalizeComponents 校验用户的选择，并把空缺补成默认值：CNI 默认 flannel，CSI 和 Ingress 默认不安装。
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

// cniInstallScript 返回在控制面初始化脚本里安装 CNI 的命令（flannel 由模板自己安装，不走这里）。
// 脚本运行时身份是 root，KUBECONFIG 已经指向 admin.conf。
func cniInstallScript(choice ComponentChoice) ([]string, error) {
	switch choice.ID {
	case cniCilium:
		// 取自 Cilium 文档的 "Install the Cilium CLI" 一节。
		return []string{
			// 初始化脚本的环境里没有 HOME，而 cilium CLI 需要它来放缓存，否则直接报错退出
			//（实测报 "neither $XDG_CACHE_HOME nor $HOME are defined"）。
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
		// Calico 在 kubeadm 集群上会自动识别 Pod 网段，不需要改 CALICO_IPV4POOL_CIDR。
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

// K8sControlPlaneTemplate 返回建控制面要用的模板内容。
// CNI 是 flannel 时返回空字符串，表示直接用 Lima 自带的 k8s 模板；
// 其他 CNI 则把模板里安装 flannel 的那一段换成所选 CNI 的安装命令。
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

	// flannelVersion 参数已经没有地方引用了；Lima 不允许模板里留着没用到的参数。
	patched = flannelParamRE.ReplaceAllString(patched, "")
	if strings.Contains(patched, ".Param.flannelVersion") {
		return "", errors.New("the k8s template still references flannelVersion after patching")
	}
	return patched, nil
}

// AddonInstallScript 返回在控制面上安装 CSI 或 Ingress 的脚本；选择"不安装"时返回空字符串。
// 脚本通过 `limactl shell <控制面> sudo bash -s` 执行。
func AddonInstallScript(kind string, choice ComponentChoice) (string, error) {
	var lines []string
	switch {
	case choice.ID == ComponentNone:
		return "", nil
	case choice.ID == ComponentCustom:
		lines = applyManifests(choice.Manifests)
	case kind == ComponentCSI && choice.ID == csiLocalPath:
		lines = []string{
			`kubectl apply -f https://raw.githubusercontent.com/rancher/local-path-provisioner/` + choice.Version + `/deploy/local-path-storage.yaml`,
			// 设为默认 StorageClass，没有指定 storageClassName 的 PVC 才能自动绑定。
			`kubectl patch storageclass local-path -p '{"metadata":{"annotations":{"storageclass.kubernetes.io/is-default-class":"true"}}}'`,
		}
	case kind == ComponentIngress && choice.ID == ingressTraefik:
		lines = append(ensureHelm(),
			`helm repo add traefik https://traefik.github.io/charts`,
			`helm repo update`,
			// 裸集群没有 LoadBalancer，用 NodePort 暴露。chart 43 里服务类型的参数是 service.spec.type
			//（旧版本的 service.type 会被 chart 的 schema 拒绝，实测确认）。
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
		// helm 等工具需要 HOME；经 sudo 执行时一般已有，这里只在缺失时兜底。
		`export HOME="${HOME:-/root}"`,
		"export KUBECONFIG=/etc/kubernetes/admin.conf",
	}
	return strings.Join(append(header, lines...), "\n") + "\n", nil
}

// Traefik 和 Envoy Gateway 官方只提供 Helm 安装；虚拟机里没有 helm 时先装上。
func ensureHelm() []string {
	return []string{`command -v helm >/dev/null 2>&1 || snap install helm --classic`}
}

// K8sFlannelVersion 从 k8s 模板里读出默认的 flannel 版本；读不到时返回空字符串。
func K8sFlannelVersion(template string) string {
	match := flannelVersionRE.FindStringSubmatch(template)
	if match == nil {
		return ""
	}
	return match[1]
}

// ShellScript 把脚本通过标准输入交给实例里的 `sudo bash -s` 执行，返回合并后的输出。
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
