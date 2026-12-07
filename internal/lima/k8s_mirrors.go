package lima

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// DefaultRegistryMirror is the name that stands for "every registry without a mirror of its
// own" when mirrors are configured per registry. It corresponds to the _default directory under
// the certs.d of containerd.
const DefaultRegistryMirror = "_default"

var (
	// An image repository looks like registry.cn-hangzhou.aliyuncs.com/google_containers, without
	// a scheme.
	imageRepositoryRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(?::[0-9]+)?(?:/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)
	// The host name of a registry, for example docker.io, quay.io, registry.example.com:5000.
	registryHostRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(?::[0-9]+)?$`)
	// The address of a mirror. A mirror running on the host is usually reached from the VM as
	// http://host.lima.internal:<port>, so http is allowed as well.
	mirrorURLRE = regexp.MustCompile(`^https?://[A-Za-z0-9._~:/?#@!&=+,;%-]+$`)

	// The part of the template that sets the registry config directory of containerd only takes
	// effect when the mirror param is used:
	//     {{- if .Param.mirror }}
	//         [plugins."io.containerd.grpc.v1.cri".registry]
	//           config_path = "/etc/containerd/certs.d"
	//     {{- end}}
	registryConfigBlockRE = regexp.MustCompile(`(?m)^[ \t]*\{\{-?\s*if \.Param\.mirror\s*\}\}[ \t]*\n((?:[ \t]*[^{\n][^\n]*\n)*?[ \t]*config_path[^\n]*\n)[ \t]*\{\{-?\s*end\s*\}\}[ \t]*\n`)
	// The line that restarts containerd once the configuration is written; the per-registry mirror
	// configuration has to be written before it.
	restartContainerdRE = regexp.MustCompile(`(?m)^([ \t]*)systemctl restart containerd[ \t]*\n`)
	// The version line of the kubeadm configuration; imageRepository is added after it.
	kubernetesVersionRE = regexp.MustCompile(`(?m)^([ \t]*)kubernetesVersion:[^\n]*\n`)
)

const (
	imagesListCommand = "kubeadm config images list"
	imagesPullCommand = "kubeadm config images pull"
)

// RegistryMirror gives a registry a mirror: images of Registry are pulled through Mirror
// first.
type RegistryMirror struct {
	// Registry is the host name of the registry (docker.io, quay.io, …), or DefaultRegistryMirror
	// for all the others.
	Registry string `json:"registry"`
	// Mirror is the address of the mirror, with http:// or https://.
	Mirror string `json:"mirror"`
}

// ImageMirrors holds the image mirror settings of a cluster. The zero value means no mirrors.
type ImageMirrors struct {
	// Repository replaces the repository of the Kubernetes core images (apiserver, etcd, coredns,
	// pause and so on), like --image-repository of minikube. Empty means the official
	// registry.k8s.io.
	Repository string `json:"repository"`
	// Registries are the per-registry mirrors of containerd; they apply to every image pulled on
	// the node.
	Registries []RegistryMirror `json:"registries"`
}

// IsZero reports whether there are no mirror settings at all.
func (m ImageMirrors) IsZero() bool {
	return m.Repository == "" && len(m.Registries) == 0
}

// Validate checks the mirror settings. The values end up in a script that runs inside the VM,
// so only forms that need no escaping are allowed.
func (m ImageMirrors) Validate() error {
	if m.Repository != "" && !imageRepositoryRE.MatchString(m.Repository) {
		return fmt.Errorf("invalid image repository %q (expected host/path without a scheme)", m.Repository)
	}
	seen := map[string]bool{}
	for _, r := range m.Registries {
		if r.Registry != DefaultRegistryMirror && !registryHostRE.MatchString(r.Registry) {
			return fmt.Errorf("invalid registry %q (expected a host name such as docker.io)", r.Registry)
		}
		if !mirrorURLRE.MatchString(r.Mirror) {
			return fmt.Errorf("invalid mirror URL %q for registry %s", r.Mirror, r.Registry)
		}
		if seen[r.Registry] {
			return fmt.Errorf("registry %s is listed more than once", r.Registry)
		}
		seen[r.Registry] = true
	}
	return nil
}

// ApplyImageMirrors writes the mirror settings into a k8s template; the templates of the
// control plane and of the workers both need it. Without any setting the template is returned
// unchanged. When the template is not written the way this code expects, it returns an error
// and not a template that is only half changed.
func ApplyImageMirrors(template string, mirrors ImageMirrors) (string, error) {
	if err := mirrors.Validate(); err != nil {
		return "", err
	}
	if mirrors.Repository != "" {
		patched, err := applyImageRepository(template, mirrors.Repository)
		if err != nil {
			return "", err
		}
		template = patched
	}
	if len(mirrors.Registries) > 0 {
		patched, err := applyRegistryMirrors(template, mirrors.Registries)
		if err != nil {
			return "", err
		}
		template = patched
	}
	return template, nil
}

// applyImageRepository makes kubeadm take the core images from the given repository. Three
// kinds of places in the template have to change together:
//   - `kubeadm config images list`: used to list the images to pull, to work out the pause
//     image (written into the sandbox configuration of containerd) and for the "images are
//     pulled" start-up check; miss one of them and the image names that are checked no longer
//     match the ones that were pulled
//   - `kubeadm config images pull`: the actual pull
//   - the ClusterConfiguration of kubeadm: with imageRepository added, so that the static Pods
//     of the control plane use the repository too
func applyImageRepository(template, repository string) (string, error) {
	flag := " --image-repository=" + repository
	if !strings.Contains(template, imagesListCommand) || !strings.Contains(template, imagesPullCommand) {
		return "", errors.New("this Lima version's k8s template has no recognizable `kubeadm config images` steps, so the image repository cannot be changed")
	}
	if len(kubernetesVersionRE.FindAllStringIndex(template, -1)) != 1 {
		return "", errors.New("this Lima version's k8s template has no recognizable kubeadm ClusterConfiguration, so the image repository cannot be changed")
	}

	template = strings.ReplaceAll(template, imagesListCommand, imagesListCommand+flag)
	template = strings.ReplaceAll(template, imagesPullCommand, imagesPullCommand+flag)
	template = kubernetesVersionRE.ReplaceAllString(template, "${0}${1}imageRepository: \""+repository+"\"\n")
	return template, nil
}

// applyRegistryMirrors generates a containerd hosts.toml for every registry and turns on the
// certs.d config directory.
func applyRegistryMirrors(template string, registries []RegistryMirror) (string, error) {
	// containerd does not read certs.d by default (on 2.4.2 the effective config_path was observed
	// to be empty), and the template only turns it on when the mirror param is used. The condition
	// is removed here so that it is always on.
	block := registryConfigBlockRE.FindStringSubmatchIndex(template)
	if block == nil {
		return "", errors.New("this Lima version's k8s template has no recognizable containerd registry section, so registry mirrors cannot be configured")
	}
	template = template[:block[0]] + template[block[2]:block[3]] + template[block[1]:]

	restart := restartContainerdRE.FindStringSubmatchIndex(template)
	if restart == nil {
		return "", errors.New("this Lima version's k8s template does not restart containerd where expected, so registry mirrors cannot be configured")
	}
	indent := template[restart[2]:restart[3]]

	var script strings.Builder
	script.WriteString(indent + "# Registry mirrors (added by Lima Desktop)\n")
	for _, r := range registries {
		dir := "/etc/containerd/certs.d/" + r.Registry
		script.WriteString(indent + "mkdir -p " + dir + "\n")
		// The delimiter is quoted, so the shell does not expand variables in the content.
		script.WriteString(indent + "cat <<'EOF' >" + dir + "/hosts.toml\n")
		script.WriteString(indent + `[host."` + r.Mirror + `"]` + "\n")
		script.WriteString(indent + `  capabilities = ["pull", "resolve"]` + "\n")
		script.WriteString(indent + "EOF\n")
	}
	return template[:restart[0]] + script.String() + template[restart[0]:], nil
}
