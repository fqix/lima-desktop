package lima

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Kubernetes 集群用到的模板和网络。多节点的组法见模板 k8s.yaml 开头的说明：
// 所有节点接入 lima:user-v2 网络，工作节点通过 url / token / discoveryTokenCaCertHash 三个参数加入。
const (
	K8sTemplate = "k8s"
	K8sNetwork  = "lima:user-v2"
	// apiserver 在虚拟机里监听的端口。
	K8sGuestAPIPort = 6443
)

var (
	// `kubeadm token create --print-join-command` 的输出形如：
	//   kubeadm join 192.168.104.3:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:…
	joinCommandRE = regexp.MustCompile(`kubeadm join\s+(\S+)\s+--token\s+(\S+)\s+--discovery-token-ca-cert-hash\s+(\S+)`)
	// Kubernetes 发行分支，例如 v1.37。
	k8sReleaseRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+$`)
	// kubeconfig 里的 server 行。
	// 行尾只匹配空格和制表符：用 \s 会把换行也吃掉。
	kubeconfigServerRE = regexp.MustCompile(`(?m)^([ \t]*server:[ \t]*https://[^:\s]+):[0-9]+[ \t]*$`)
)

// 提供给用户选择的发行分支数量：模板默认的那个，加上它之前的几个小版本。
const k8sReleaseChoices = 4

// 模板里的默认发行分支，形如 `  release: "v1.37"`。
var k8sDefaultReleaseRE = regexp.MustCompile(`(?m)^[ \t]*release:[ \t]*"?(v[0-9]+)\.([0-9]+)"?[ \t]*$`)

// K8sReleases 是可供选择的 Kubernetes 发行分支。
type K8sReleases struct {
	// Default 是模板默认使用的分支。
	Default string `json:"default"`
	// Options 从新到旧排列，第一个就是 Default。
	Options []string `json:"options"`
}

// K8sReleases 读取 k8s 模板里的默认发行分支，并列出它和它之前的几个小版本。
func (c *Client) K8sReleases(ctx context.Context) (K8sReleases, error) {
	text, err := c.TemplateYAML(ctx, K8sTemplate)
	if err != nil {
		return K8sReleases{}, err
	}
	return parseK8sReleases(text)
}

func parseK8sReleases(template string) (K8sReleases, error) {
	match := k8sDefaultReleaseRE.FindStringSubmatch(template)
	if match == nil {
		return K8sReleases{}, errors.New("the k8s template does not declare a default release")
	}
	minor, err := strconv.Atoi(match[2])
	if err != nil {
		return K8sReleases{}, fmt.Errorf("parse release: %w", err)
	}
	releases := K8sReleases{Default: match[1] + "." + match[2]}
	for i := 0; i < k8sReleaseChoices && minor-i >= 0; i++ {
		releases.Options = append(releases.Options, match[1]+"."+strconv.Itoa(minor-i))
	}
	return releases, nil
}

// JoinInfo 是工作节点加入集群所需的信息。Token 属于凭据，不要写进日志。
type JoinInfo struct {
	URL        string
	Token      string
	CACertHash string
}

// K8sNodeOptions 描述集群里的一个节点。
type K8sNodeOptions struct {
	Name      string
	CPUs      int
	MemoryGiB float64
	DiskGiB   float64
	// Release 是 Kubernetes 发行分支（v1.xx）；为空时用模板默认值。
	Release string
	// APIPort 只对控制面有意义：把虚拟机里的 6443 转发到宿主机的这个端口。
	APIPort int
	// TemplateYAML 不为空时用这份模板内容代替 Lima 自带的 k8s 模板（控制面换 CNI 时用）。
	TemplateYAML string
	// FlannelVersion 不为空时覆盖模板默认的 flannel 版本。
	FlannelVersion string
	// Join 不为 nil 时作为工作节点加入已有集群。
	Join *JoinInfo
}

// ValidateK8sRelease 检查发行分支的写法；空字符串表示用模板默认值。
func ValidateK8sRelease(release string) error {
	if release != "" && !k8sReleaseRE.MatchString(release) {
		return fmt.Errorf("invalid kubernetes release %q (expected v1.xx)", release)
	}
	return nil
}

// K8sNodeCreateOptions 把节点描述转成 limactl create 的参数。
func K8sNodeCreateOptions(node K8sNodeOptions) (CreateOptions, error) {
	if err := ValidateK8sRelease(node.Release); err != nil {
		return CreateOptions{}, err
	}
	opts := CreateOptions{
		Name:     node.Name,
		Template: K8sTemplate,
		Tuning: Tuning{
			CPUs:      node.CPUs,
			MemoryGiB: node.MemoryGiB,
			DiskGiB:   node.DiskGiB,
			Networks:  []string{K8sNetwork},
		},
		Params: map[string]string{},
	}
	if node.TemplateYAML != "" {
		opts.Template, opts.YAML = "", node.TemplateYAML
	}
	// 自定义模板可能已经删掉了某个参数；Lima 不接受模板里没有声明的参数，所以只传模板用得到的。
	uses := func(param string) bool {
		return node.TemplateYAML == "" || strings.Contains(node.TemplateYAML, ".Param."+param)
	}
	if node.Release != "" && uses("release") {
		opts.Params["release"] = node.Release
	}

	if node.Join != nil {
		if node.Join.URL == "" || node.Join.Token == "" || node.Join.CACertHash == "" {
			return CreateOptions{}, errors.New("incomplete join information")
		}
		opts.Params["url"] = node.Join.URL
		opts.Params["token"] = node.Join.Token
		opts.Params["discoveryTokenCaCertHash"] = node.Join.CACertHash
		return opts, nil
	}

	if node.FlannelVersion != "" {
		if !componentVersionRE.MatchString(node.FlannelVersion) {
			return CreateOptions{}, fmt.Errorf("invalid flannel version %q", node.FlannelVersion)
		}
		if uses("flannelVersion") {
			opts.Params["flannelVersion"] = node.FlannelVersion
		}
	}
	if node.APIPort != 0 {
		if node.APIPort < 1024 || node.APIPort > 65535 {
			return CreateOptions{}, fmt.Errorf("invalid API port %d", node.APIPort)
		}
		// k8s 模板自己没有 portForwards 规则，这里追加的就是唯一一条显式规则；
		// 没有它时 Lima 会按同端口转发，多个集群就会在宿主机的 6443 上冲突。
		opts.Set = []string{fmt.Sprintf(`.portForwards += [{"guestPort": %d, "hostPort": %d}]`, K8sGuestAPIPort, node.APIPort)}
	}
	return opts, nil
}

// Shell 在实例里执行一条命令并返回标准输出。
func (c *Client) Shell(ctx context.Context, name string, command ...string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	if len(command) == 0 {
		return "", errors.New("empty command")
	}
	out, err := c.run(ctx, append([]string{"shell", name}, command...)...)
	return string(out), err
}

// K8sJoinInfo 让控制面生成一个新的加入令牌。
func (c *Client) K8sJoinInfo(ctx context.Context, controlPlane string) (JoinInfo, error) {
	out, err := c.Shell(ctx, controlPlane, "sudo", "kubeadm", "token", "create", "--print-join-command")
	if err != nil {
		return JoinInfo{}, err
	}
	return parseJoinCommand(out)
}

func parseJoinCommand(output string) (JoinInfo, error) {
	match := joinCommandRE.FindStringSubmatch(output)
	if match == nil {
		// 输出里可能带着令牌，不要原样放进错误信息。
		return JoinInfo{}, errors.New("unexpected output from `kubeadm token create --print-join-command`")
	}
	return JoinInfo{URL: "https://" + match[1], Token: match[2], CACertHash: match[3]}, nil
}

// k8sWaitReadyScript 一直等到控制面可用：kubeadm 已经生成 admin.conf，并且 CoreDNS 就绪。
// 这和 k8s 模板自己的最后一个探针是同一个条件。虚拟机还在安装 kubectl 时命令会失败，继续等就行。
const k8sWaitReadyScript = `set -u
export KUBECONFIG=/etc/kubernetes/admin.conf
until test -f "$KUBECONFIG" && kubectl wait -n kube-system --for=condition=available deploy/coredns --timeout=10s >/dev/null 2>&1; do
  sleep 5
done
`

// K8sWaitReady 等控制面上的 Kubernetes 装好并可用，一直等到 ctx 结束。
// 用在控制面的虚拟机已经在运行、但不确定里面装完没有的时候（比如应用重启前开始的创建）。
func (c *Client) K8sWaitReady(ctx context.Context, controlPlane string) error {
	_, err := c.ShellScript(ctx, controlPlane, k8sWaitReadyScript)
	return err
}

// K8sNodes 返回 `kubectl get nodes -o wide` 的输出。
func (c *Client) K8sNodes(ctx context.Context, controlPlane string) (string, error) {
	return c.Shell(ctx, controlPlane, "sudo", "kubectl", "--kubeconfig=/etc/kubernetes/admin.conf", "get", "nodes", "-o", "wide")
}

// K8sHasNode 判断名为 nodeName 的节点是否已经在集群里（加入过）。nodeName 是实例的主机名。
func (c *Client) K8sHasNode(ctx context.Context, controlPlane, nodeName string) (bool, error) {
	if !resourceNameRE.MatchString(nodeName) {
		return false, fmt.Errorf("invalid node name %q", nodeName)
	}
	out, err := c.Shell(ctx, controlPlane, "sudo", "kubectl", "--kubeconfig=/etc/kubernetes/admin.conf", "get", "node", nodeName, "--ignore-not-found", "-o", "name")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// K8sDeleteNode 把节点从集群里摘掉。nodeName 是 Kubernetes 里的节点名，也就是实例的主机名。
func (c *Client) K8sDeleteNode(ctx context.Context, controlPlane, nodeName string) error {
	if !resourceNameRE.MatchString(nodeName) {
		return fmt.Errorf("invalid node name %q", nodeName)
	}
	_, err := c.Shell(ctx, controlPlane, "sudo", "kubectl", "--kubeconfig=/etc/kubernetes/admin.conf", "delete", "node", nodeName, "--ignore-not-found")
	return err
}

// KubeconfigPath 返回 Lima 从控制面拷到宿主机的 kubeconfig 的位置。
func KubeconfigPath(instanceDir string) string {
	return filepath.Join(instanceDir, "copied-from-guest", "kubeconfig.yaml")
}

// ReadKubeconfig 读取控制面的 kubeconfig，并把 server 的端口换成宿主机上实际转发的端口。
// 模板生成的 kubeconfig 固定写着 6443，而每个集群在宿主机上用的是各自的端口。
func ReadKubeconfig(instanceDir string, apiPort int) (string, error) {
	data, err := os.ReadFile(KubeconfigPath(instanceDir))
	if err != nil {
		return "", fmt.Errorf("read kubeconfig: %w", err)
	}
	return rewriteKubeconfigPort(string(data), apiPort), nil
}

func rewriteKubeconfigPort(kubeconfig string, apiPort int) string {
	if apiPort == 0 {
		return kubeconfig
	}
	return kubeconfigServerRE.ReplaceAllString(kubeconfig, "${1}:"+strconv.Itoa(apiPort))
}
