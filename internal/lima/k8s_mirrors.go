package lima

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// DefaultRegistryMirror 是按仓库配置镜像代理时表示"所有没有单独配置的仓库"的名字，
// 对应 containerd certs.d 下的 _default 目录。
const DefaultRegistryMirror = "_default"

var (
	// 镜像仓库形如 registry.cn-hangzhou.aliyuncs.com/google_containers，不带协议。
	imageRepositoryRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(?::[0-9]+)?(?:/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)
	// 仓库的主机名，例如 docker.io、quay.io、registry.example.com:5000。
	registryHostRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(?::[0-9]+)?$`)
	// 镜像代理的地址。虚拟机里访问宿主机上的代理常用 http://host.lima.internal:端口，所以也允许 http。
	mirrorURLRE = regexp.MustCompile(`^https?://[A-Za-z0-9._~:/?#@!&=+,;%-]+$`)

	// 模板里设置 containerd 镜像仓库配置目录的那一段只在使用 mirror 参数时才生效：
	//     {{- if .Param.mirror }}
	//         [plugins."io.containerd.grpc.v1.cri".registry]
	//           config_path = "/etc/containerd/certs.d"
	//     {{- end}}
	registryConfigBlockRE = regexp.MustCompile(`(?m)^[ \t]*\{\{-?\s*if \.Param\.mirror\s*\}\}[ \t]*\n((?:[ \t]*[^{\n][^\n]*\n)*?[ \t]*config_path[^\n]*\n)[ \t]*\{\{-?\s*end\s*\}\}[ \t]*\n`)
	// 配置写完后重启 containerd 的那一行，按仓库的代理配置要写在它前面。
	restartContainerdRE = regexp.MustCompile(`(?m)^([ \t]*)systemctl restart containerd[ \t]*\n`)
	// kubeadm 配置里的版本行，imageRepository 加在它后面。
	kubernetesVersionRE = regexp.MustCompile(`(?m)^([ \t]*)kubernetesVersion:[^\n]*\n`)
)

const (
	imagesListCommand = "kubeadm config images list"
	imagesPullCommand = "kubeadm config images pull"
)

// RegistryMirror 给一个镜像仓库指定代理：拉取 Registry 上的镜像时先访问 Mirror。
type RegistryMirror struct {
	// Registry 是仓库的主机名（docker.io、quay.io……），或 DefaultRegistryMirror 表示其余所有仓库。
	Registry string `json:"registry"`
	// Mirror 是代理的地址，带 http:// 或 https://。
	Mirror string `json:"mirror"`
}

// ImageMirrors 是集群的镜像加速设置。零值表示不加速。
type ImageMirrors struct {
	// Repository 替换 Kubernetes 核心镜像（apiserver、etcd、coredns、pause 等）的仓库，
	// 相当于 minikube 的 --image-repository。为空时用官方的 registry.k8s.io。
	Repository string `json:"repository"`
	// Registries 是 containerd 按仓库配置的镜像代理，对节点上拉取的所有镜像生效。
	Registries []RegistryMirror `json:"registries"`
}

// IsZero 报告是否没有任何加速设置。
func (m ImageMirrors) IsZero() bool {
	return m.Repository == "" && len(m.Registries) == 0
}

// Validate 检查镜像加速设置。这些值会被写进在虚拟机里执行的脚本，只允许不需要转义的写法。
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

// ApplyImageMirrors 把镜像加速设置写进 k8s 模板，控制面和工作节点的模板都要处理。
// 没有任何设置时原样返回。模板的写法认不出来时报错，而不是生成一个只改了一半的模板。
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

// applyImageRepository 让 kubeadm 从指定仓库取核心镜像。模板里有四类位置要一起改：
//   - `kubeadm config images list`：既用于列出要拉的镜像，也用于得出 pause 镜像（写进 containerd 的 sandbox 配置）
//     和"镜像已拉取"的启动检查；漏掉任何一处，检查的镜像名就和实际拉到的对不上
//   - `kubeadm config images pull`：实际拉取
//   - kubeadm 的 ClusterConfiguration：加上 imageRepository，控制面的静态 Pod 才会用这个仓库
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

// applyRegistryMirrors 为每个仓库生成 containerd 的 hosts.toml，并打开 certs.d 配置目录。
func applyRegistryMirrors(template string, registries []RegistryMirror) (string, error) {
	// containerd 默认不读 certs.d（实测 2.4.2 生效的 config_path 是空的），模板只在用 mirror 参数时才打开，
	// 这里去掉那个条件，让它始终生效。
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
		// 定界符加了引号，脚本不会对内容做变量替换。
		script.WriteString(indent + "cat <<'EOF' >" + dir + "/hosts.toml\n")
		script.WriteString(indent + `[host."` + r.Mirror + `"]` + "\n")
		script.WriteString(indent + `  capabilities = ["pull", "resolve"]` + "\n")
		script.WriteString(indent + "EOF\n")
	}
	return template[:restart[0]] + script.String() + template[restart[0]:], nil
}
