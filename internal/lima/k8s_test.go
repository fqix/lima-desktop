package lima

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

func TestK8sNodeCreateOptions(t *testing.T) {
	t.Run("control plane", func(t *testing.T) {
		opts, err := K8sNodeCreateOptions(K8sNodeOptions{Name: "dev-cp", CPUs: 2, MemoryGiB: 4, DiskGiB: 40, Release: "v1.35", APIPort: 16443})
		if err != nil {
			t.Fatal(err)
		}
		args, stdin, err := createArgs(opts)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			"create", "--name=dev-cp", "--cpus=2", "--memory=4", "--disk=40",
			"--network=lima:user-v2",
			`--set=.portForwards += [{"guestPort": 6443, "hostPort": 16443}]`,
			"--param=release=v1.35",
			"template:k8s",
		}
		if !reflect.DeepEqual(args, want) || stdin != nil {
			t.Errorf("args mismatch\n got: %q\nwant: %q", args, want)
		}
	})

	t.Run("worker joins with the three template parameters", func(t *testing.T) {
		join := &JoinInfo{URL: "https://192.168.104.3:6443", Token: "abcdef.0123456789abcdef", CACertHash: "sha256:feed"}
		// A worker needs no API port forward; no rule should be generated even when a port is passed.
		opts, err := K8sNodeCreateOptions(K8sNodeOptions{Name: "dev-worker-1", Join: join, APIPort: 16443})
		if err != nil {
			t.Fatal(err)
		}
		args, _, err := createArgs(opts)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			"create", "--name=dev-worker-1", "--network=lima:user-v2",
			"--param=discoveryTokenCaCertHash=sha256:feed",
			"--param=token=abcdef.0123456789abcdef",
			"--param=url=https://192.168.104.3:6443",
			"template:k8s",
		}
		if !reflect.DeepEqual(args, want) {
			t.Errorf("args mismatch\n got: %q\nwant: %q", args, want)
		}
	})

	t.Run("invalid input", func(t *testing.T) {
		for name, node := range map[string]K8sNodeOptions{
			"release":         {Name: "a", Release: "1.35"},
			"release patch":   {Name: "a", Release: "v1.35.2"},
			"privileged port": {Name: "a", APIPort: 443},
			"port too large":  {Name: "a", APIPort: 70000},
			"incomplete join": {Name: "a", Join: &JoinInfo{URL: "https://x:6443"}},
		} {
			if _, err := K8sNodeCreateOptions(node); err == nil {
				t.Errorf("%s: accepted invalid node %+v", name, node)
			}
		}
	})
}

func TestParseJoinCommand(t *testing.T) {
	// The real output format of `kubeadm token create --print-join-command` (with a trailing space
	// and newline).
	out := "kubeadm join 192.168.104.3:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:1f2e3d \n"
	got, err := parseJoinCommand(out)
	want := JoinInfo{URL: "https://192.168.104.3:6443", Token: "abcdef.0123456789abcdef", CACertHash: "sha256:1f2e3d"}
	if err != nil || got != want {
		t.Errorf("parseJoinCommand = %+v, %v; want %+v", got, err, want)
	}

	// It is found with warning lines in front of it too.
	if _, err := parseJoinCommand("W1204 preflight: something\n" + out); err != nil {
		t.Errorf("join command after a warning line: %v", err)
	}

	// When it is not recognised an error is returned, and the output, which may contain a token,
	// must not end up in the error message.
	_, err = parseJoinCommand("error: token abcdef.SECRET could not be created")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error = %v; want a generic error without the output", err)
	}
}

func TestK8sShellCommands(t *testing.T) {
	ctx := context.Background()

	t.Run("join info", func(t *testing.T) {
		fake := limatest.New(t)
		fake.SetStdout("kubeadm join 10.0.0.2:6443 --token t.oken --discovery-token-ca-cert-hash sha256:abc\n")
		got, err := NewClientWithBinary(fake.Binary()).K8sJoinInfo(ctx, "dev-cp")
		if err != nil || got.URL != "https://10.0.0.2:6443" || got.Token != "t.oken" || got.CACertHash != "sha256:abc" {
			t.Errorf("K8sJoinInfo = %+v, %v", got, err)
		}
		want := []string{"--tty=false shell dev-cp sudo kubeadm token create --print-join-command"}
		if calls := fake.Calls(); !reflect.DeepEqual(calls, want) {
			t.Errorf("calls = %q", calls)
		}
	})

	t.Run("nodes", func(t *testing.T) {
		fake := limatest.New(t)
		fake.SetStdout("NAME STATUS\nlima-dev-cp Ready\n")
		out, err := NewClientWithBinary(fake.Binary()).K8sNodes(ctx, "dev-cp")
		if err != nil || !strings.Contains(out, "lima-dev-cp") {
			t.Errorf("K8sNodes = %q, %v", out, err)
		}
		want := []string{"--tty=false shell dev-cp sudo kubectl --kubeconfig=/etc/kubernetes/admin.conf get nodes -o wide"}
		if calls := fake.Calls(); !reflect.DeepEqual(calls, want) {
			t.Errorf("calls = %q", calls)
		}
	})

	t.Run("delete node", func(t *testing.T) {
		fake := limatest.New(t)
		c := NewClientWithBinary(fake.Binary())
		if err := c.K8sDeleteNode(ctx, "dev-cp", "lima-dev-worker-1"); err != nil {
			t.Fatal(err)
		}
		want := []string{"--tty=false shell dev-cp sudo kubectl --kubeconfig=/etc/kubernetes/admin.conf delete node lima-dev-worker-1 --ignore-not-found"}
		if calls := fake.Calls(); !reflect.DeepEqual(calls, want) {
			t.Errorf("calls = %q", calls)
		}
		// The node name is put into a command that runs inside the VM, so it has to be a well-formed
		// name.
		if err := c.K8sDeleteNode(ctx, "dev-cp", "--all"); err == nil {
			t.Error("K8sDeleteNode accepted --all")
		}
		if err := c.K8sDeleteNode(ctx, "dev-cp", "a; rm -rf /"); err == nil {
			t.Error("K8sDeleteNode accepted a shell injection")
		}
	})

	t.Run("shell validation", func(t *testing.T) {
		fake := limatest.New(t)
		c := NewClientWithBinary(fake.Binary())
		if _, err := c.Shell(ctx, "--start", "true"); err == nil {
			t.Error("Shell accepted an invalid instance name")
		}
		if _, err := c.Shell(ctx, "dev"); err == nil {
			t.Error("Shell accepted an empty command")
		}
		if calls := fake.Calls(); len(calls) != 0 {
			t.Errorf("limactl was invoked: %q", calls)
		}
	})
}

func TestRewriteKubeconfigPort(t *testing.T) {
	const kubeconfig = `apiVersion: v1
clusters:
- cluster:
    certificate-authority-data: LS0tLS1CRUdJTg==
    server: https://127.0.0.1:6443
  name: kubernetes
users:
- name: kubernetes-admin
`
	got := rewriteKubeconfigPort(kubeconfig, 16443)
	if !strings.Contains(got, "    server: https://127.0.0.1:16443\n") {
		t.Errorf("server port was not rewritten:\n%s", got)
	}
	// Only the server line is touched.
	if strings.Replace(got, ":16443", ":6443", 1) != kubeconfig {
		t.Errorf("other lines changed:\n%s", got)
	}
	if rewriteKubeconfigPort(kubeconfig, 0) != kubeconfig {
		t.Error("port 0 should leave the kubeconfig untouched")
	}
}

func TestReadKubeconfig(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadKubeconfig(dir, 16443); err == nil {
		t.Error("expected error when the kubeconfig has not been copied yet")
	}

	path := KubeconfigPath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("    server: https://127.0.0.1:6443\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadKubeconfig(dir, 26443)
	if err != nil || got != "    server: https://127.0.0.1:26443\n" {
		t.Errorf("ReadKubeconfig = %q, %v", got, err)
	}
}

func TestValidateK8sRelease(t *testing.T) {
	for _, ok := range []string{"", "v1.35", "v1.9", "v2.0"} {
		if err := ValidateK8sRelease(ok); err != nil {
			t.Errorf("ValidateK8sRelease(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"1.35", "v1", "v1.35.1", "stable", "v1.35 --x", "latest"} {
		if err := ValidateK8sRelease(bad); err == nil {
			t.Errorf("ValidateK8sRelease(%q) accepted", bad)
		}
	}
}

func TestParseK8sReleases(t *testing.T) {
	// Excerpt from the k8s.yaml of Lima 2.3.0.
	const template = `param:
  # The release can be either "stable" or "v1.xx" (branch)
  release: "v1.37"
  # The k8s version can be either "stable" or "v1.xx.y"
  version: "stable"
`
	got, err := parseK8sReleases(template)
	want := K8sReleases{Default: "v1.37", Options: []string{"v1.37", "v1.36", "v1.35", "v1.34"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseK8sReleases = %+v, %v; want %+v", got, err, want)
	}

	// With a very low minor version no negative numbers are listed.
	early, err := parseK8sReleases("release: v2.1\n")
	if err != nil || !reflect.DeepEqual(early.Options, []string{"v2.1", "v2.0"}) {
		t.Errorf("early release = %+v, %v", early, err)
	}

	if _, err := parseK8sReleases("release: stable\n"); err == nil {
		t.Error("expected error when the template has no v1.xx default")
	}
}
