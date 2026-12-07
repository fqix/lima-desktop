package lima

import (
	"os"
	"strings"
	"testing"
)

// Excerpt from the k8s.yaml of Lima 2.3.0: the containerd configuration, pulling images and
// initialising with kubeadm, and the "images are pulled" start-up check.
const k8sMirrorExcerpt = `provision:
- mode: system
  script: |
    #!/bin/bash
    cat <<EOF >/etc/containerd/conf.d/k8s.toml
    version = 2
    [plugins]
      [plugins."io.containerd.grpc.v1.cri"]
        sandbox_image = "$(kubeadm config images list | grep pause | sort -r | head -n1)"
    {{- if .Param.mirror }}
        [plugins."io.containerd.grpc.v1.cri".registry]
          config_path = "/etc/containerd/certs.d"
    {{- end}}
      [plugins."io.containerd.cri.v1.runtime".cni]
        bin_dirs = ["/usr/local/libexec/cni","/opt/cni/bin"]
    EOF
    {{if .Param.mirror }}
    mkdir -p /etc/containerd/certs.d/_default
    cat <<EOF >/etc/containerd/certs.d/_default/hosts.toml
    [host."{{.Param.mirror}}"]
      capabilities = ["pull", "resolve"]
    EOF
    {{end}}
    systemctl restart containerd
- mode: system
  script: |
    #!/bin/bash
    VERSION="{{.Param.version}}"
    kubeadm config images list --kubernetes-version="${VERSION}"
    kubeadm config images pull --kubernetes-version="${VERSION}" --cri-socket=unix:///run/containerd/containerd.sock
    systemctl start kubelet
    cat <<EOF >/etc/kubeadm-config.yaml
    kind: ClusterConfiguration
    apiVersion: kubeadm.k8s.io/v1beta4
    kubernetesVersion: "${VERSION}"
    apiServer:
      certSANs:
      - "127.0.0.1"
    EOF
    kubeadm init --config /etc/kubeadm-config.yaml
probes:
- description: "kubernetes images to be pulled"
  script: |
    if ! timeout 30s bash -c "images=\"$(kubeadm config images list)\"; until for image in \$images; do sudo ctr -n k8s.io image inspect \$image >/dev/null; done; do sleep 3; done"; then
      exit 1
    fi
param:
  mirror: ""
  version: "stable"
`

const aliyunRepository = "registry.cn-hangzhou.aliyuncs.com/google_containers"

func TestApplyImageMirrorsNothingToDo(t *testing.T) {
	got, err := ApplyImageMirrors(k8sMirrorExcerpt, ImageMirrors{})
	if err != nil || got != k8sMirrorExcerpt {
		t.Errorf("zero value should leave the template untouched (err %v)", err)
	}
	if !(ImageMirrors{}).IsZero() || (ImageMirrors{Repository: "x"}).IsZero() {
		t.Error("IsZero is wrong")
	}
}

func TestApplyImageRepository(t *testing.T) {
	got, err := ApplyImageMirrors(k8sMirrorExcerpt, ImageMirrors{Repository: aliyunRepository})
	if err != nil {
		t.Fatal(err)
	}

	flag := " --image-repository=" + aliyunRepository
	for _, want := range []string{
		// The pause image: the sandbox configuration of containerd follows to the new repository.
		`sandbox_image = "$(kubeadm config images list` + flag + ` | grep pause | sort -r | head -n1)"`,
		`kubeadm config images list` + flag + ` --kubernetes-version="${VERSION}"`,
		`kubeadm config images pull` + flag + ` --kubernetes-version="${VERSION}" --cri-socket=`,
		// The image names in the start-up check have to match too, or the check never passes.
		`images=\"$(kubeadm config images list` + flag + `)\"`,
		// Only with the same indentation as kubernetesVersion is it a field of the same YAML document.
		"    kubernetesVersion: \"${VERSION}\"\n    imageRepository: \"" + aliyunRepository + "\"\n    apiServer:\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("patched template is missing:\n%s", want)
		}
	}

	// No kubeadm config images command may be left without the repository flag.
	stripped := strings.ReplaceAll(got, flag, "")
	if stripped != k8sMirrorExcerpt && !strings.Contains(stripped, "imageRepository") {
		t.Error("unexpected changes besides the repository flag")
	}
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "kubeadm config images") && !strings.Contains(line, "--image-repository=") {
			t.Errorf("command without the repository flag: %s", line)
		}
	}
	// Without per-registry mirrors the registry section of containerd stays as it is (still
	// controlled by the mirror param).
	if !strings.Contains(got, "{{- if .Param.mirror }}") {
		t.Error("the registry section should be untouched when only the repository changes")
	}
}

func TestApplyRegistryMirrors(t *testing.T) {
	got, err := ApplyImageMirrors(k8sMirrorExcerpt, ImageMirrors{Registries: []RegistryMirror{
		{Registry: "docker.io", Mirror: "https://mirror.example.com"},
		{Registry: "_default", Mirror: "http://host.lima.internal:8080"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	// The certs.d directory setting no longer depends on the mirror param.
	wantConfig := `        sandbox_image = "$(kubeadm config images list | grep pause | sort -r | head -n1)"
        [plugins."io.containerd.grpc.v1.cri".registry]
          config_path = "/etc/containerd/certs.d"
      [plugins."io.containerd.cri.v1.runtime".cni]
`
	if !strings.Contains(got, wantConfig) {
		t.Errorf("registry config_path is not unconditional:\n%s", got)
	}

	// hosts.toml is written before containerd is restarted, indented like the script.
	wantScript := `    # Registry mirrors (added by Lima Desktop)
    mkdir -p /etc/containerd/certs.d/docker.io
    cat <<'EOF' >/etc/containerd/certs.d/docker.io/hosts.toml
    [host."https://mirror.example.com"]
      capabilities = ["pull", "resolve"]
    EOF
    mkdir -p /etc/containerd/certs.d/_default
    cat <<'EOF' >/etc/containerd/certs.d/_default/hosts.toml
    [host."http://host.lima.internal:8080"]
      capabilities = ["pull", "resolve"]
    EOF
    systemctl restart containerd
`
	if !strings.Contains(got, wantScript) {
		t.Errorf("mirror script is wrong:\n%s", got)
	}
	// The part of the template for its own mirror param is still there and was not removed by
	// mistake.
	if !strings.Contains(got, `[host."{{.Param.mirror}}"]`) {
		t.Error("the template's own mirror block was removed")
	}
	// Only the registry mirrors changed, so the kubeadm commands should be untouched.
	if strings.Contains(got, "--image-repository") || strings.Contains(got, "imageRepository") {
		t.Error("image repository was changed although none was requested")
	}
}

func TestApplyBothMirrorsAfterCNIPatch(t *testing.T) {
	// The control plane template first gets its CNI replaced and then the image mirrors; the two
	// rewrites have to work on top of each other.
	patched, err := ApplyImageMirrors(k8sMirrorExcerpt, ImageMirrors{
		Repository: aliyunRepository,
		Registries: []RegistryMirror{{Registry: "quay.io", Mirror: "https://quay.example.com"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(patched, "imageRepository: \""+aliyunRepository+"\"") || !strings.Contains(patched, "/etc/containerd/certs.d/quay.io/hosts.toml") {
		t.Errorf("combined patch is incomplete:\n%s", patched)
	}
}

func TestApplyImageMirrorsUnrecognizedTemplate(t *testing.T) {
	// A template that is not recognised has to be an error: a half-changed template would create a
	// cluster that cannot pull its images, or whose start-up check never passes.
	for name, tt := range map[string]struct {
		template string
		mirrors  ImageMirrors
	}{
		"no kubeadm steps":      {"provision: []\n", ImageMirrors{Repository: aliyunRepository}},
		"no cluster config":     {"script: |\n  kubeadm config images list\n  kubeadm config images pull\n", ImageMirrors{Repository: aliyunRepository}},
		"no registry section":   {"script: |\n  systemctl restart containerd\n", ImageMirrors{Registries: []RegistryMirror{{Registry: "docker.io", Mirror: "https://m.example.com"}}}},
		"no containerd restart": {strings.ReplaceAll(k8sMirrorExcerpt, "systemctl restart containerd", "true"), ImageMirrors{Registries: []RegistryMirror{{Registry: "docker.io", Mirror: "https://m.example.com"}}}},
	} {
		if got, err := ApplyImageMirrors(tt.template, tt.mirrors); err == nil {
			t.Errorf("%s: expected an error, got:\n%s", name, got)
		}
	}
}

func TestImageMirrorsValidate(t *testing.T) {
	valid := []ImageMirrors{
		{},
		{Repository: aliyunRepository},
		{Repository: "registry.example.com:5000/k8s"},
		{Repository: "k8s.m.daocloud.io"},
		{Registries: []RegistryMirror{{Registry: "docker.io", Mirror: "https://mirror.example.com/v2/proxy"}}},
		{Registries: []RegistryMirror{{Registry: "registry.example.com:5000", Mirror: "http://host.lima.internal:8080"}, {Registry: "_default", Mirror: "https://m.example.com"}}},
	}
	for _, m := range valid {
		if err := m.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v", m, err)
		}
	}

	// These values end up in a script that runs inside the VM, so anything that could break out of
	// the quoting or the command has to be rejected.
	invalid := map[string]ImageMirrors{
		"repository with scheme":   {Repository: "https://registry.example.com/k8s"},
		"repository with space":    {Repository: "registry.example.com/k8s --dry-run"},
		"repository with subshell": {Repository: "registry.example.com/$(id)"},
		"repository with quote":    {Repository: `registry.example.com/k8s"; reboot; "`},
		"registry with path":       {Registries: []RegistryMirror{{Registry: "docker.io/library", Mirror: "https://m.example.com"}}},
		"registry traversal":       {Registries: []RegistryMirror{{Registry: "../../etc", Mirror: "https://m.example.com"}}},
		"empty registry":           {Registries: []RegistryMirror{{Registry: "", Mirror: "https://m.example.com"}}},
		"mirror without scheme":    {Registries: []RegistryMirror{{Registry: "docker.io", Mirror: "m.example.com"}}},
		"mirror with quote":        {Registries: []RegistryMirror{{Registry: "docker.io", Mirror: `https://m.example.com"]` + "\nEOF\nreboot"}}},
		"mirror with space":        {Registries: []RegistryMirror{{Registry: "docker.io", Mirror: "https://m.example.com x"}}},
		"duplicate registry":       {Registries: []RegistryMirror{{Registry: "docker.io", Mirror: "https://a.example.com"}, {Registry: "docker.io", Mirror: "https://b.example.com"}}},
	}
	for name, m := range invalid {
		if err := m.Validate(); err == nil {
			t.Errorf("%s: Validate accepted %+v", name, m)
		}
		if _, err := ApplyImageMirrors(k8sMirrorExcerpt, m); err == nil {
			t.Errorf("%s: ApplyImageMirrors accepted %+v", name, m)
		}
	}
}

// Checks the rewrite against the real k8s template of this machine: run it with
// LIMA_K8S_TEMPLATE pointing to the template file and LIMA_MIRROR_OUT to the output path.
func TestApplyImageMirrorsToRealTemplate(t *testing.T) {
	source, out := os.Getenv("LIMA_K8S_TEMPLATE"), os.Getenv("LIMA_MIRROR_OUT")
	if source == "" || out == "" {
		t.Skip("LIMA_K8S_TEMPLATE / LIMA_MIRROR_OUT not set")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	// Same order as for a real control plane: replace the CNI first, then add the image mirrors.
	template, err := K8sControlPlaneTemplate(string(data), ComponentChoice{ID: "cilium", Version: "1.20.5"})
	if err != nil {
		t.Fatal(err)
	}
	patched, err := ApplyImageMirrors(template, ImageMirrors{
		Repository: aliyunRepository,
		Registries: []RegistryMirror{
			{Registry: "docker.io", Mirror: "https://docker.example.com"},
			{Registry: "quay.io", Mirror: "https://quay.example.com"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(patched), 0o644); err != nil {
		t.Fatal(err)
	}
}
