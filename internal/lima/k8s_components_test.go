package lima

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

// 摘自 Lima 2.3.0 的 k8s.yaml：控制面初始化脚本里安装 flannel 的部分，以及 param 段。
const k8sTemplateExcerpt = `provision:
- mode: system
  script: |
    #!/bin/bash
    set -eux -o pipefail
    export KUBECONFIG=/etc/kubernetes/admin.conf
    kubeadm init --config /etc/kubeadm-config.yaml

    {{if not ( and .Param.url .Param.token )}}
    # Installing a Pod network add-on
    {{if eq .Param.flannelVersion "latest" }}
    kubectl apply -f https://github.com/flannel-io/flannel/releases/latest/download/kube-flannel.yml
    {{else}}
    kubectl apply -f https://github.com/flannel-io/flannel/releases/download/{{.Param.flannelVersion}}/kube-flannel.yml
    {{end}}
    # Control plane node isolation
    kubectl taint nodes --all node-role.kubernetes.io/control-plane-
    {{end}}
param:
  release: "v1.37"
  # The flannel version is either "latest" or "v0.xx.y"
  flannelVersion: "v0.28.9"
  url: ""
`

func TestK8sControlPlaneTemplate(t *testing.T) {
	t.Run("flannel keeps the stock template", func(t *testing.T) {
		got, err := K8sControlPlaneTemplate(k8sTemplateExcerpt, ComponentChoice{ID: "flannel", Version: "v0.28.9"})
		if err != nil || got != "" {
			t.Errorf("got %q, %v; want empty (use template:k8s)", got, err)
		}
	})

	t.Run("calico replaces the flannel step", func(t *testing.T) {
		got, err := K8sControlPlaneTemplate(k8sTemplateExcerpt, ComponentChoice{ID: "calico", Version: "v3.33.1"})
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Replace(k8sTemplateExcerpt, `    {{if eq .Param.flannelVersion "latest" }}
    kubectl apply -f https://github.com/flannel-io/flannel/releases/latest/download/kube-flannel.yml
    {{else}}
    kubectl apply -f https://github.com/flannel-io/flannel/releases/download/{{.Param.flannelVersion}}/kube-flannel.yml
    {{end}}
`, `    # CNI: calico (replaced by Lima Desktop)
    kubectl apply -f https://raw.githubusercontent.com/projectcalico/calico/v3.33.1/manifests/calico.yaml
`, 1)
		// 没人引用的 flannelVersion 参数连同注释一起去掉，其余内容原样保留。
		want = strings.Replace(want, `  # The flannel version is either "latest" or "v0.xx.y"
  flannelVersion: "v0.28.9"
`, "", 1)
		if got != want {
			t.Errorf("patched template mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
		}
	})

	t.Run("cilium uses the documented CLI install", func(t *testing.T) {
		got, err := K8sControlPlaneTemplate(k8sTemplateExcerpt, ComponentChoice{ID: "cilium", Version: "v1.20.5"})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			// 没有 HOME 时 cilium install 会直接失败，必须在它之前设置。
			"    export HOME=/root\n",
			"    sha256sum --check cilium-linux-${CLI_ARCH}.tar.gz.sha256sum\n",
			// cilium install 的版本号不带 v 前缀。
			"    cilium install --version 1.20.5\n",
			"    # Control plane node isolation\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("patched template is missing %q", want)
			}
		}
		if strings.Contains(got, "flannel") {
			t.Errorf("flannel is still mentioned:\n%s", got)
		}
		if strings.Index(got, "export HOME=/root") > strings.Index(got, "cilium install") {
			t.Error("HOME must be set before cilium install runs")
		}
	})

	t.Run("custom manifests", func(t *testing.T) {
		got, err := K8sControlPlaneTemplate(k8sTemplateExcerpt, ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/cni.yaml"}})
		if err != nil || !strings.Contains(got, "    kubectl apply -f 'https://example.com/cni.yaml'\n") {
			t.Errorf("got %v\n%s", err, got)
		}
	})

	// 模板的写法变了、认不出 flannel 那一段时，宁可报错也不要生成一个没有 CNI 的集群。
	t.Run("unrecognized template", func(t *testing.T) {
		_, err := K8sControlPlaneTemplate("provision: []\n", ComponentChoice{ID: "calico", Version: "v3.33.1"})
		if err == nil || !strings.Contains(err.Error(), "cannot be replaced") {
			t.Errorf("err = %v", err)
		}
	})
}

// 用本机真实的 k8s 模板验证补丁：设置 LIMA_K8S_TEMPLATE 指向模板文件、LIMA_PATCHED_OUT 指向输出路径后运行。
func TestPatchRealTemplate(t *testing.T) {
	source, out := os.Getenv("LIMA_K8S_TEMPLATE"), os.Getenv("LIMA_PATCHED_OUT")
	if source == "" || out == "" {
		t.Skip("LIMA_K8S_TEMPLATE / LIMA_PATCHED_OUT not set")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	patched, err := K8sControlPlaneTemplate(string(data), ComponentChoice{ID: "cilium", Version: "1.20.5"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(patched), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeComponents(t *testing.T) {
	catalog := K8sComponentCatalog("v0.28.9")

	// 什么都不选：flannel（模板默认版本），不装 CSI 和 Ingress。
	got, err := NormalizeComponents(ClusterComponents{}, catalog)
	want := ClusterComponents{
		CNI:     ComponentChoice{ID: "flannel", Version: "v0.28.9"},
		CSI:     ComponentChoice{ID: "none"},
		Ingress: ComponentChoice{ID: "none"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("defaults = %+v, %v; want %+v", got, err, want)
	}

	got, err = NormalizeComponents(ClusterComponents{
		CNI: ComponentChoice{ID: "cilium"},
		// 预设组件不接受清单地址，传了也要丢掉。
		CSI:     ComponentChoice{ID: "local-path", Version: "v0.0.30", Manifests: []string{"https://example.com/x.yaml"}},
		Ingress: ComponentChoice{ID: "custom", Version: "ignored", Manifests: []string{"https://example.com/ingress.yaml"}},
	}, catalog)
	want = ClusterComponents{
		CNI:     ComponentChoice{ID: "cilium", Version: "1.20.5"},
		CSI:     ComponentChoice{ID: "local-path", Version: "v0.0.30"},
		Ingress: ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/ingress.yaml"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("explicit = %+v, %v; want %+v", got, err, want)
	}

	bad := map[string]ClusterComponents{
		"unknown cni":         {CNI: ComponentChoice{ID: "weave"}},
		"cni cannot be none":  {CNI: ComponentChoice{ID: "none"}},
		"version injection":   {CNI: ComponentChoice{ID: "calico", Version: "v3.33.1; rm -rf /"}},
		"version with slash":  {CSI: ComponentChoice{ID: "local-path", Version: "../../evil"}},
		"custom without urls": {Ingress: ComponentChoice{ID: "custom"}},
		"http url":            {Ingress: ComponentChoice{ID: "custom", Manifests: []string{"http://example.com/a.yaml"}}},
		"url with quote":      {CSI: ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/a.yaml'; reboot; '"}}},
		"url with subshell":   {CSI: ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/$(id).yaml"}}},
		"url with space":      {CNI: ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/a.yaml -f /etc/shadow"}}},
		"unknown ingress":     {Ingress: ComponentChoice{ID: "ingress-nginx"}},
	}
	for name, components := range bad {
		if got, err := NormalizeComponents(components, catalog); err == nil {
			t.Errorf("%s: accepted %+v", name, got)
		}
	}
}

func TestAddonInstallScript(t *testing.T) {
	none, err := AddonInstallScript(ComponentCSI, ComponentChoice{ID: "none"})
	if err != nil || none != "" {
		t.Errorf("none = %q, %v", none, err)
	}

	localPath, err := AddonInstallScript(ComponentCSI, ComponentChoice{ID: "local-path", Version: "v0.0.38"})
	if err != nil {
		t.Fatal(err)
	}
	want := `set -euo pipefail
export HOME="${HOME:-/root}"
export KUBECONFIG=/etc/kubernetes/admin.conf
kubectl apply -f https://raw.githubusercontent.com/rancher/local-path-provisioner/v0.0.38/deploy/local-path-storage.yaml
kubectl patch storageclass local-path -p '{"metadata":{"annotations":{"storageclass.kubernetes.io/is-default-class":"true"}}}'
`
	if localPath != want {
		t.Errorf("local-path script =\n%s\nwant\n%s", localPath, want)
	}

	traefik, err := AddonInstallScript(ComponentIngress, ComponentChoice{ID: "traefik", Version: "43.0.0"})
	if err != nil || !strings.Contains(traefik, "snap install helm --classic") ||
		// chart 43 的服务类型参数是 service.spec.type，并且要固定 chart 版本。
		!strings.Contains(traefik, "helm upgrade --install traefik traefik/traefik --version 43.0.0 --namespace traefik --create-namespace --set service.spec.type=NodePort") {
		t.Errorf("traefik script = %q, %v", traefik, err)
	}

	envoy, err := AddonInstallScript(ComponentIngress, ComponentChoice{ID: "envoy-gateway", Version: "v1.10.0"})
	if err != nil || !strings.Contains(envoy, "oci://docker.io/envoyproxy/gateway-helm --version v1.10.0") {
		t.Errorf("envoy gateway script = %q, %v", envoy, err)
	}

	custom, err := AddonInstallScript(ComponentIngress, ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/a.yaml", "https://example.com/b.yaml"}})
	if err != nil || !strings.HasSuffix(custom, "kubectl apply -f 'https://example.com/a.yaml'\nkubectl apply -f 'https://example.com/b.yaml'\n") {
		t.Errorf("custom script = %q, %v", custom, err)
	}

	// 组件和种类对不上时报错，而不是悄悄什么都不装。
	if _, err := AddonInstallScript(ComponentCSI, ComponentChoice{ID: "traefik"}); err == nil {
		t.Error("accepted an ingress component as CSI")
	}
}

func TestK8sFlannelVersion(t *testing.T) {
	if got := K8sFlannelVersion(k8sTemplateExcerpt); got != "v0.28.9" {
		t.Errorf("K8sFlannelVersion = %q", got)
	}
	if got := K8sFlannelVersion("param: {}\n"); got != "" {
		t.Errorf("K8sFlannelVersion without the param = %q", got)
	}
}

func TestShellScriptPassesScriptOnStdin(t *testing.T) {
	fake := limatest.New(t)
	fake.SetStdout("deployment.apps/x created\n")
	c := NewClientWithBinary(fake.Binary())

	out, err := c.ShellScript(context.Background(), "dev-cp", "kubectl apply -f x\n")
	if err != nil || !strings.Contains(out, "created") {
		t.Fatalf("ShellScript = %q, %v", out, err)
	}
	if calls := fake.Calls(); !reflect.DeepEqual(calls, []string{"--tty=false shell dev-cp sudo bash -s"}) {
		t.Errorf("calls = %q", calls)
	}
	if got := fake.Stdin(); got != "kubectl apply -f x\n" {
		t.Errorf("stdin = %q", got)
	}

	if _, err := c.ShellScript(context.Background(), "dev-cp", "  \n"); err == nil {
		t.Error("ShellScript accepted an empty script")
	}
	if _, err := c.ShellScript(context.Background(), "--x", "true"); err == nil {
		t.Error("ShellScript accepted an invalid instance name")
	}
}

func TestK8sNodeCreateOptionsWithCustomTemplate(t *testing.T) {
	const template = "provision:\n- script: echo {{.Param.release}}\n"
	opts, err := K8sNodeCreateOptions(K8sNodeOptions{Name: "dev-cp", TemplateYAML: template, APIPort: 16443, Release: "v1.36"})
	if err != nil {
		t.Fatal(err)
	}
	args, stdin, err := createArgs(opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"create", "--name=dev-cp", "--network=lima:user-v2",
		`--set=.portForwards += [{"guestPort": 6443, "hostPort": 16443}]`,
		"--param=release=v1.36",
		// 模板内容走标准输入。
		"-",
	}
	if !reflect.DeepEqual(args, want) || stdin == nil {
		t.Errorf("args = %q (stdin nil: %v), want %q", args, stdin == nil, want)
	}

	// 模板里没有引用的参数不能传：Lima 会拒绝模板没有声明的参数。
	bare, err := K8sNodeCreateOptions(K8sNodeOptions{Name: "dev-cp", TemplateYAML: "provision: []\n", Release: "v1.36", FlannelVersion: "v0.28.11"})
	if err != nil || len(bare.Params) != 0 {
		t.Errorf("params for a template without parameters = %v, %v", bare.Params, err)
	}

	flannel, err := K8sNodeCreateOptions(K8sNodeOptions{Name: "dev-cp", FlannelVersion: "v0.28.11"})
	if err != nil || flannel.Params["flannelVersion"] != "v0.28.11" || flannel.Template != "k8s" {
		t.Errorf("flannel override = %+v, %v", flannel, err)
	}
	if _, err := K8sNodeCreateOptions(K8sNodeOptions{Name: "dev-cp", FlannelVersion: "latest; id"}); err == nil {
		t.Error("accepted an invalid flannel version")
	}
}

// 把 CSI 和 Ingress 的安装脚本写到 LIMA_ADDON_SCRIPTS_DIR，用于在真实集群上手动验证。
func TestWriteAddonScripts(t *testing.T) {
	dir := os.Getenv("LIMA_ADDON_SCRIPTS_DIR")
	if dir == "" {
		t.Skip("LIMA_ADDON_SCRIPTS_DIR not set")
	}
	for name, script := range map[string]struct {
		kind   string
		choice ComponentChoice
	}{
		"local-path.sh": {ComponentCSI, ComponentChoice{ID: "local-path", Version: "v0.0.38"}},
		"traefik.sh":    {ComponentIngress, ComponentChoice{ID: "traefik", Version: "43.0.0"}},
	} {
		text, err := AddonInstallScript(script.kind, script.choice)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+"/"+name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
