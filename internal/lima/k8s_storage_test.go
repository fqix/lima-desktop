package lima

import (
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// absHostDir returns an absolute host path for the current system: on Windows an absolute path
// needs a drive letter.
func absHostDir(elem ...string) string {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	return filepath.Join(append([]string{root}, elem...)...)
}

func TestNormalizeStorageDirs(t *testing.T) {
	catalog := K8sComponentCatalog("v0.28.9")
	host := absHostDir("Users", "me", "k8s data")

	// A custom data directory and a host directory are kept; the host directory in its shortest form.
	got, err := NormalizeComponents(ClusterComponents{
		CSI: ComponentChoice{ID: "local-path", DataDir: "/var/lib/volumes", HostDir: host + string(filepath.Separator)},
	}, catalog)
	want := ComponentChoice{ID: "local-path", Version: "v0.0.38", DataDir: "/var/lib/volumes", HostDir: host}
	if err != nil || !reflect.DeepEqual(got.CSI, want) {
		t.Errorf("local-path = %+v, %v; want %+v", got.CSI, err, want)
	}

	// The directories belong to local-path only: on any other component they are dropped.
	got, err = NormalizeComponents(ClusterComponents{
		CNI:     ComponentChoice{ID: "flannel", DataDir: "/data", HostDir: host},
		CSI:     ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/csi.yaml"}, DataDir: "/data", HostDir: host},
		Ingress: ComponentChoice{ID: "none", DataDir: "/data", HostDir: host},
	}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	for kind, choice := range map[string]ComponentChoice{"cni": got.CNI, "csi": got.CSI, "ingress": got.Ingress} {
		if choice.DataDir != "" || choice.HostDir != "" {
			t.Errorf("%s kept storage directories: %+v", kind, choice)
		}
	}

	// The data directory ends up in a script that runs as root in the VM and can become a mount
	// point there.
	for name, dir := range map[string]string{
		"relative":         "data",
		"root":             "/",
		"quote":            "/data'; reboot; '",
		"subshell":         "/data/$(id)",
		"space":            "/my data",
		"parent segment":   "/data/../etc",
		"trailing slash":   "/data/",
		"system directory": "/etc",
		"below system dir": "/usr/local/volumes",
		"shared directory": "/var/lib",
		"kubelet state":    "/var/lib/kubelet",
		"below cni dir":    "/opt/cni/volumes",
		"container logs":   "/var/log",
		"opt itself":       "/opt",
	} {
		if got, err := NormalizeComponents(ClusterComponents{CSI: ComponentChoice{ID: "local-path", DataDir: dir}}, catalog); err == nil {
			t.Errorf("data directory, %s: accepted %+v", name, got.CSI)
		}
	}
	for name, dir := range map[string]string{
		"relative":          "data",
		"home shorthand":    "~/data",
		"root":              absHostDir(),
		"control character": absHostDir("data") + "\n",
	} {
		if got, err := NormalizeComponents(ClusterComponents{CSI: ComponentChoice{ID: "local-path", HostDir: dir}}, catalog); err == nil {
			t.Errorf("host directory, %s: accepted %+v", name, got.CSI)
		}
	}
}

func TestLocalPathInstallScript(t *testing.T) {
	const apply = "kubectl apply -f https://raw.githubusercontent.com/rancher/local-path-provisioner/v0.0.38/deploy/local-path-storage.yaml\n"
	const makeDefault = `kubectl patch storageclass local-path -p '{"metadata":{"annotations":{"storageclass.kubernetes.io/is-default-class":"true"}}}'` + "\n"
	const restart = "kubectl -n local-path-storage rollout restart deployment/local-path-provisioner\n" +
		"kubectl -n local-path-storage rollout status deployment/local-path-provisioner --timeout=10m\n"

	for name, tt := range map[string]struct {
		choice ComponentChoice
		want   string
	}{
		// The default of the app is not the directory of the manifest, so the ConfigMap is changed.
		"defaults": {
			ComponentChoice{ID: "local-path", Version: "v0.0.38", DataDir: LocalPathDefaultDir},
			apply +
				`kubectl -n local-path-storage patch configmap local-path-config --type merge -p '{"data":{"config.json":"{\"nodePathMap\":[{\"node\":\"DEFAULT_PATH_FOR_NON_LISTED_NODES\",\"paths\":[\"/mnt/local-path\"]}]}"}}'` + "\n" +
				restart + makeDefault,
		},
		// A record from before the directories existed has none: its volumes are where the manifest
		// puts them, and the manifest is used as it is.
		"old record": {
			ComponentChoice{ID: "local-path", Version: "v0.0.38"},
			apply + makeDefault,
		},
		// The directory of the manifest, chosen explicitly, needs no change either.
		"manifest directory": {
			ComponentChoice{ID: "local-path", Version: "v0.0.38", DataDir: "/opt/local-path-provisioner"},
			apply + makeDefault,
		},
		// Another directory on each node's own disk: still one volume per node.
		"custom data directory": {
			ComponentChoice{ID: "local-path", Version: "v0.0.38", DataDir: "/var/lib/volumes"},
			apply +
				`kubectl -n local-path-storage patch configmap local-path-config --type merge -p '{"data":{"config.json":"{\"nodePathMap\":[{\"node\":\"DEFAULT_PATH_FOR_NON_LISTED_NODES\",\"paths\":[\"/var/lib/volumes\"]}]}"}}'` + "\n" +
				restart + makeDefault,
		},
		// A host directory is mounted on every node, so it is configured as a shared filesystem;
		// nodePathMap has to be empty then.
		"host directory": {
			ComponentChoice{ID: "local-path", Version: "v0.0.38", DataDir: LocalPathDefaultDir, HostDir: absHostDir("data")},
			apply +
				`kubectl -n local-path-storage patch configmap local-path-config --type merge -p '{"data":{"config.json":"{\"nodePathMap\":[],\"sharedFileSystemPath\":\"/mnt/local-path\"}"}}'` + "\n" +
				restart + makeDefault,
		},
	} {
		script, err := AddonInstallScript(ComponentCSI, tt.choice)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !strings.HasSuffix(script, tt.want) {
			t.Errorf("%s: script =\n%s\nwant it to end with\n%s", name, script, tt.want)
		}
	}

	// A record read back from disk is not trusted: a bad directory is refused here as well.
	if script, err := AddonInstallScript(ComponentCSI, ComponentChoice{ID: "local-path", Version: "v0.0.38", DataDir: "/data'; reboot; '"}); err == nil {
		t.Errorf("accepted an unsafe data directory:\n%s", script)
	}
}

func TestStorageMounts(t *testing.T) {
	host := absHostDir("data")
	// A record read back from disk is not trusted here either.
	for name, csi := range map[string]ComponentChoice{
		"system data directory":   {ID: "local-path", DataDir: "/etc", HostDir: host},
		"relative host directory": {ID: "local-path", HostDir: "data"},
	} {
		if got, err := StorageMounts(csi); err == nil {
			t.Errorf("%s: accepted, mounts = %+v", name, got)
		}
	}

	for name, tt := range map[string]struct {
		csi  ComponentChoice
		want []NodeMount
	}{
		"no host directory":   {ComponentChoice{ID: "local-path", DataDir: "/data/volumes"}, nil},
		"host directory":      {ComponentChoice{ID: "local-path", DataDir: "/data/volumes", HostDir: host}, []NodeMount{{HostPath: host, GuestPath: "/data/volumes"}}},
		"old record":          {ComponentChoice{ID: "local-path", HostDir: host}, []NodeMount{{HostPath: host, GuestPath: "/opt/local-path-provisioner"}}},
		"not local-path":      {ComponentChoice{ID: "custom", HostDir: host}, nil},
		"no storage selected": {ComponentChoice{ID: "none"}, nil},
	} {
		if got, err := StorageMounts(tt.csi); err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: mounts = %+v, %v; want %+v", name, got, err, tt.want)
		}
	}
}

func TestK8sNodeCreateOptionsWithMounts(t *testing.T) {
	// The path is written as a JSON string: quotes and backslashes are escaped, everything else,
	// spaces and & included, stays as it is.
	mounts := []NodeMount{{HostPath: `/Users/me/k8s "data" & more`, GuestPath: "/mnt/local-path"}}
	mountSet := `--set=.mounts += [{"location": "/Users/me/k8s \"data\" & more", "mountPoint": "/mnt/local-path", "writable": true}]`

	controlPlane, err := K8sNodeCreateOptions(K8sNodeOptions{Name: "dev-cp", APIPort: 16443, Mounts: mounts})
	if err != nil {
		t.Fatal(err)
	}
	args, _, err := createArgs(controlPlane)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"create", "--name=dev-cp", "--network=lima:user-v2",
		`--set=.portForwards += [{"guestPort": 6443, "hostPort": 16443}]`,
		mountSet,
		"template:k8s",
	}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("control plane args mismatch\n got: %q\nwant: %q", args, want)
	}

	// Workers mount it too: a volume has to be reachable from whichever node a pod lands on.
	join := &JoinInfo{URL: "https://192.168.104.3:6443", Token: "abcdef.0123456789abcdef", CACertHash: "sha256:feed"}
	worker, err := K8sNodeCreateOptions(K8sNodeOptions{Name: "dev-worker-1", Join: join, Mounts: mounts})
	if err != nil {
		t.Fatal(err)
	}
	args, _, err = createArgs(worker)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{
		"create", "--name=dev-worker-1", "--network=lima:user-v2",
		mountSet,
		"--param=discoveryTokenCaCertHash=sha256:feed",
		"--param=token=abcdef.0123456789abcdef",
		"--param=url=https://192.168.104.3:6443",
		"template:k8s",
	}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("worker args mismatch\n got: %q\nwant: %q", args, want)
	}
}
