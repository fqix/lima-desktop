package lima

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

// Excerpt from the k8s.yaml of Lima 2.3.0: the part of the control-plane init script that
// installs flannel, and the param section.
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
		// The flannelVersion param that nothing refers to is removed together with its comment; the
		// rest is kept as it is.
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
			// Without HOME, cilium install fails outright, so it has to be set before it.
			"    export HOME=/root\n",
			"    sha256sum --check cilium-linux-${CLI_ARCH}.tar.gz.sha256sum\n",
			// The version passed to cilium install has no v prefix.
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

	// When the template is written differently and the flannel part is not recognised, an error is
	// better than generating a cluster without a CNI.
	t.Run("unrecognized template", func(t *testing.T) {
		_, err := K8sControlPlaneTemplate("provision: []\n", ComponentChoice{ID: "calico", Version: "v3.33.1"})
		if err == nil || !strings.Contains(err.Error(), "cannot be replaced") {
			t.Errorf("err = %v", err)
		}
	})
}

// Checks the patch against the real k8s template of this machine: run it with LIMA_K8S_TEMPLATE
// pointing to the template file and LIMA_PATCHED_OUT to the output path.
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

	// Nothing chosen: flannel (default version of the template), no CSI and no Ingress.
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
		// Preset components take no manifest URLs; any that are passed are dropped.
		CSI:     ComponentChoice{ID: "local-path", Version: "v0.0.30", Manifests: []string{"https://example.com/x.yaml"}},
		Ingress: ComponentChoice{ID: "custom", Version: "ignored", Manifests: []string{"https://example.com/ingress.yaml"}},
	}, catalog)
	want = ClusterComponents{
		CNI: ComponentChoice{ID: "cilium", Version: "1.20.5"},
		// local-path gets its default data directory written out.
		CSI:     ComponentChoice{ID: "local-path", Version: "v0.0.30", DataDir: "/opt/local-path-provisioner"},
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
		// In chart 43 the value for the service type is service.spec.type, and the chart version has
		// to be pinned.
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

	// A component that does not match the kind is an error, not a silent "install nothing".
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
		// The template content goes through standard input.
		"-",
	}
	if !reflect.DeepEqual(args, want) || stdin == nil {
		t.Errorf("args = %q (stdin nil: %v), want %q", args, stdin == nil, want)
	}

	// Params the template does not refer to must not be passed: Lima rejects params that the
	// template does not declare.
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

// Writes the CSI and Ingress install scripts to LIMA_ADDON_SCRIPTS_DIR, for checking them by
// hand on a real cluster.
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
