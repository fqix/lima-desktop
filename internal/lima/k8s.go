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

// The template and the network that Kubernetes clusters use. How a multi-node cluster is put
// together is described at the top of the k8s.yaml template: every node joins the lima:user-v2
// network, and a worker joins through the url, token and discoveryTokenCaCertHash params.
const (
	K8sTemplate = "k8s"
	K8sNetwork  = "lima:user-v2"
	// The port the apiserver listens on inside the VM.
	K8sGuestAPIPort = 6443
)

var (
	// The output of `kubeadm token create --print-join-command` looks like:
	//   kubeadm join 192.168.104.3:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:…
	joinCommandRE = regexp.MustCompile(`kubeadm join\s+(\S+)\s+--token\s+(\S+)\s+--discovery-token-ca-cert-hash\s+(\S+)`)
	// A Kubernetes release branch, for example v1.37.
	k8sReleaseRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+$`)
	// The server line of a kubeconfig.
	// The end of the line matches spaces and tabs only: \s would swallow the newline as well.
	kubeconfigServerRE = regexp.MustCompile(`(?m)^([ \t]*server:[ \t]*https://[^:\s]+):[0-9]+[ \t]*$`)
)

// How many release branches the user can choose from: the default of the template plus the
// minor versions just before it.
const k8sReleaseChoices = 4

// The default release branch in the template, in the form `  release: "v1.37"`.
var k8sDefaultReleaseRE = regexp.MustCompile(`(?m)^[ \t]*release:[ \t]*"?(v[0-9]+)\.([0-9]+)"?[ \t]*$`)

// K8sReleases holds the Kubernetes release branches that can be chosen.
type K8sReleases struct {
	// Default is the branch the template uses by default.
	Default string `json:"default"`
	// Options is ordered from newest to oldest; the first one is Default.
	Options []string `json:"options"`
}

// K8sReleases reads the default release branch from the k8s template and lists it together
// with the minor versions just before it.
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

// JoinInfo is what a worker needs to join the cluster. Token is a credential: keep it out of
// logs.
type JoinInfo struct {
	URL        string
	Token      string
	CACertHash string
}

// K8sNodeOptions describes one node of a cluster.
type K8sNodeOptions struct {
	Name      string
	CPUs      int
	MemoryGiB float64
	DiskGiB   float64
	// Release is the Kubernetes release branch (v1.xx); empty means the default of the template.
	Release string
	// APIPort only matters for the control plane: port 6443 of the VM is forwarded to this port on
	// the host.
	APIPort int
	// TemplateYAML, when not empty, replaces the k8s template that ships with Lima (used when the
	// control plane gets another CNI).
	TemplateYAML string
	// FlannelVersion, when not empty, overrides the default flannel version of the template.
	FlannelVersion string
	// Join, when not nil, makes the node join an existing cluster as a worker.
	Join *JoinInfo
	// Mounts are host directories mounted writable into the node.
	Mounts []NodeMount
}

// ValidateK8sRelease checks how a release branch is written; an empty string means the default
// of the template.
func ValidateK8sRelease(release string) error {
	if release != "" && !k8sReleaseRE.MatchString(release) {
		return fmt.Errorf("invalid kubernetes release %q (expected v1.xx)", release)
	}
	return nil
}

// K8sNodeCreateOptions turns the description of a node into arguments for limactl create.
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
	// A custom template may have dropped a param. Lima rejects params that the template does not
	// declare, so only the ones the template uses are passed.
	uses := func(param string) bool {
		return node.TemplateYAML == "" || strings.Contains(node.TemplateYAML, ".Param."+param)
	}
	if node.Release != "" && uses("release") {
		opts.Params["release"] = node.Release
	}

	// The k8s template has `mounts: []`; these are added to whatever the template in use has.
	var mounts []string
	for _, mount := range node.Mounts {
		expr, err := mount.setExpression()
		if err != nil {
			return CreateOptions{}, err
		}
		mounts = append(mounts, expr)
	}

	if node.Join != nil {
		if node.Join.URL == "" || node.Join.Token == "" || node.Join.CACertHash == "" {
			return CreateOptions{}, errors.New("incomplete join information")
		}
		opts.Params["url"] = node.Join.URL
		opts.Params["token"] = node.Join.Token
		opts.Params["discoveryTokenCaCertHash"] = node.Join.CACertHash
		opts.Set = mounts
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
		// The k8s template has no portForwards rules of its own, so the one appended here is the only
		// explicit rule. Without it Lima forwards to the same port, and several clusters would collide
		// on port 6443 of the host.
		opts.Set = []string{fmt.Sprintf(`.portForwards += [{"guestPort": %d, "hostPort": %d}]`, K8sGuestAPIPort, node.APIPort)}
	}
	opts.Set = append(opts.Set, mounts...)
	return opts, nil
}

// Shell runs a command in the instance and returns its standard output.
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

// K8sJoinInfo has the control plane create a new join token.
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
		// The output may contain the token; do not put it in the error message as is.
		return JoinInfo{}, errors.New("unexpected output from `kubeadm token create --print-join-command`")
	}
	return JoinInfo{URL: "https://" + match[1], Token: match[2], CACertHash: match[3]}, nil
}

// k8sWaitReadyScript waits until the control plane is usable: kubeadm has written admin.conf
// and CoreDNS is ready. That is the same condition as the last probe of the k8s template. While
// the VM is still installing kubectl the command fails; just keep waiting.
const k8sWaitReadyScript = `set -u
export KUBECONFIG=/etc/kubernetes/admin.conf
until test -f "$KUBECONFIG" && kubectl wait -n kube-system --for=condition=available deploy/coredns --timeout=10s >/dev/null 2>&1; do
  sleep 5
done
`

// K8sWaitReady waits until Kubernetes on the control plane is installed and usable, for as
// long as ctx lasts. It is for a control-plane VM that is already running but may not have
// finished installing (for example a creation that started before the app was restarted).
func (c *Client) K8sWaitReady(ctx context.Context, controlPlane string) error {
	_, err := c.ShellScript(ctx, controlPlane, k8sWaitReadyScript)
	return err
}

// K8sNodes returns the output of `kubectl get nodes -o wide`.
func (c *Client) K8sNodes(ctx context.Context, controlPlane string) (string, error) {
	return c.Shell(ctx, controlPlane, "sudo", "kubectl", "--kubeconfig=/etc/kubernetes/admin.conf", "get", "nodes", "-o", "wide")
}

// K8sHasNode reports whether a node called nodeName is in the cluster already (has joined).
// nodeName is the hostname of the instance.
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

// K8sDeleteNode removes a node from the cluster. nodeName is the name of the node in
// Kubernetes, which is the hostname of the instance.
func (c *Client) K8sDeleteNode(ctx context.Context, controlPlane, nodeName string) error {
	if !resourceNameRE.MatchString(nodeName) {
		return fmt.Errorf("invalid node name %q", nodeName)
	}
	_, err := c.Shell(ctx, controlPlane, "sudo", "kubectl", "--kubeconfig=/etc/kubernetes/admin.conf", "delete", "node", nodeName, "--ignore-not-found")
	return err
}

// KubeconfigPath returns where Lima copies the kubeconfig of the control plane to on the host.
func KubeconfigPath(instanceDir string) string {
	return filepath.Join(instanceDir, "copied-from-guest", "kubeconfig.yaml")
}

// ReadKubeconfig reads the kubeconfig of the control plane and replaces the port of server
// with the one actually forwarded on the host. The kubeconfig the template generates always
// says 6443, while every cluster uses a port of its own on the host.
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
