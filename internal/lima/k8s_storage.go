package lima

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// LocalPathDefaultDir is where local-path-provisioner keeps its volumes on a node unless the
// user chooses another directory.
const LocalPathDefaultDir = "/mnt/local-path"

// localPathManifestDir is the directory in the local-path-config ConfigMap of the official
// manifest. It was the default before the directory could be chosen, so a cluster record
// without a data directory means this one, and it is the one directory that needs no change to
// the ConfigMap.
const localPathManifestDir = "/opt/local-path-provisioner"

// Names used by the official local-path-provisioner manifest.
const (
	localPathNamespace  = "local-path-storage"
	localPathConfigMap  = "local-path-config"
	localPathDeployment = "local-path-provisioner"
)

// A directory inside a node ends up in a script that runs as root in the VM and can become a
// mount point there, so only plain path segments are allowed.
var nodeDirRE = regexp.MustCompile(`^(?:/[A-Za-z0-9._-]+)+$`)

// Directories of the guest system, and the ones Kubernetes and the container runtime keep their
// own state in. Volumes are not kept in them or below them: a host directory mounted over one of
// them would hide what the node needs to run.
var systemNodeDirs = []string{
	"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/proc", "/root", "/run", "/sbin", "/sys", "/usr",
	"/opt/cni", "/opt/containerd",
	"/var/lib/cni", "/var/lib/containerd", "/var/lib/docker", "/var/lib/etcd", "/var/lib/kubelet",
	"/var/log", "/var/run",
}

// Directories that hold other things as well: fine to keep volumes below them, but not in them.
var sharedNodeDirs = []string{"/home", "/media", "/mnt", "/opt", "/srv", "/tmp", "/var", "/var/lib"}

const maxDirLength = 1024

// validateNodeDir checks a directory inside a node that volumes are kept in.
func validateNodeDir(dir string) error {
	if len(dir) > maxDirLength || !nodeDirRE.MatchString(dir) || path.Clean(dir) != dir {
		return fmt.Errorf("invalid data directory %q (an absolute path made of letters, digits, . _ and -)", dir)
	}
	for _, system := range systemNodeDirs {
		if dir == system || strings.HasPrefix(dir, system+"/") {
			return fmt.Errorf("the data directory %q is inside the system directory %s", dir, system)
		}
	}
	for _, shared := range sharedNodeDirs {
		if dir == shared {
			return fmt.Errorf("the data directory cannot be %s itself; use a directory below it", dir)
		}
	}
	return nil
}

// cleanHostDir checks a directory on the host that is mounted into the nodes, and returns it in
// its shortest form.
func cleanHostDir(dir string) (string, error) {
	if len(dir) > maxDirLength || !filepath.IsAbs(dir) {
		return "", fmt.Errorf("invalid host directory %q (an absolute path is required)", dir)
	}
	for _, r := range dir {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("the host directory contains a control character")
		}
	}
	cleaned := filepath.Clean(dir)
	if cleaned == filepath.VolumeName(cleaned)+string(filepath.Separator) {
		return "", fmt.Errorf("the host directory cannot be the root directory %s", cleaned)
	}
	return cleaned, nil
}

// normalizeStorageDirs validates and completes the directories of a CSI choice. Only
// local-path-provisioner has them; for every other component they are dropped.
func normalizeStorageDirs(kind string, choice ComponentChoice) (ComponentChoice, error) {
	if kind != ComponentCSI || choice.ID != csiLocalPath {
		choice.DataDir, choice.HostDir = "", ""
		return choice, nil
	}
	if choice.DataDir == "" {
		choice.DataDir = LocalPathDefaultDir
	}
	if err := validateNodeDir(choice.DataDir); err != nil {
		return ComponentChoice{}, err
	}
	if choice.HostDir != "" {
		cleaned, err := cleanHostDir(choice.HostDir)
		if err != nil {
			return ComponentChoice{}, err
		}
		choice.HostDir = cleaned
	}
	return choice, nil
}

// NodeMount is a host directory mounted writable into a node.
type NodeMount struct {
	HostPath  string
	GuestPath string
}

// setExpression returns the yq expression for --set that adds the mount to a template. The
// paths are written as JSON strings, which yq reads back unchanged whatever they contain.
func (m NodeMount) setExpression() (string, error) {
	host, err := jsonString(m.HostPath)
	if err != nil {
		return "", err
	}
	guest, err := jsonString(m.GuestPath)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`.mounts += [{"location": %s, "mountPoint": %s, "writable": true}]`, host, guest), nil
}

// jsonString encodes s as a JSON string without the HTML escaping of json.Marshal, which would
// turn & and < into \u escapes.
func jsonString(s string) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// StorageMounts returns the mounts that every node of a cluster needs for its CSI choice: with
// a host directory, local-path-provisioner keeps its volumes there, and all nodes mount that
// one directory at the data directory. Without one there is nothing to mount.
//
// The choice usually comes from a cluster record read back from disk, so its directories are
// checked again here.
func StorageMounts(csi ComponentChoice) ([]NodeMount, error) {
	if csi.ID != csiLocalPath || csi.HostDir == "" {
		return nil, nil
	}
	dataDir := csi.DataDir
	if dataDir == "" {
		dataDir = localPathManifestDir
	}
	if err := validateNodeDir(dataDir); err != nil {
		return nil, err
	}
	hostDir, err := cleanHostDir(csi.HostDir)
	if err != nil {
		return nil, err
	}
	return []NodeMount{{HostPath: hostDir, GuestPath: dataDir}}, nil
}

// localPathConfig returns the config.json for local-path-provisioner that the choice calls for,
// or an empty string when the one in the official manifest is right.
//
// Without a host directory every node keeps volumes on its own disk (nodePathMap); a volume then
// lives on one node and only pods on that node can use it. With a host directory all nodes mount
// the same directory, which is what sharedFileSystemPath is for: volumes are not tied to a node
// and ReadWriteMany works. The two settings are mutually exclusive, and nodePathMap has to be
// empty when sharedFileSystemPath is used (README of local-path-provisioner, "config.json").
func localPathConfig(choice ComponentChoice) (string, error) {
	dataDir := choice.DataDir
	if dataDir == "" {
		dataDir = localPathManifestDir
	}
	// The directory goes into a script that runs as root; a cluster record read back from disk is
	// not trusted to hold a valid one.
	if err := validateNodeDir(dataDir); err != nil {
		return "", err
	}
	var config any
	switch {
	case choice.HostDir != "":
		config = map[string]any{"nodePathMap": []any{}, "sharedFileSystemPath": dataDir}
	case dataDir != localPathManifestDir:
		config = map[string]any{"nodePathMap": []any{
			map[string]any{"node": "DEFAULT_PATH_FOR_NON_LISTED_NODES", "paths": []string{dataDir}},
		}}
	default:
		return "", nil
	}
	data, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// localPathInstallScript returns the commands that install local-path-provisioner.
func localPathInstallScript(choice ComponentChoice) ([]string, error) {
	config, err := localPathConfig(choice)
	if err != nil {
		return nil, err
	}
	lines := []string{
		`kubectl apply -f https://raw.githubusercontent.com/rancher/local-path-provisioner/` + choice.Version + `/deploy/local-path-storage.yaml`,
	}
	if config != "" {
		patch, err := json.Marshal(map[string]any{"data": map[string]string{"config.json": config}})
		if err != nil {
			return nil, err
		}
		// The data directory is restricted to characters that need no quoting, so the patch holds no
		// single quote. The provisioner picks up a changed ConfigMap by itself, but only after a
		// delay; restarting it makes the new configuration effective before the script returns.
		lines = append(lines,
			`kubectl -n `+localPathNamespace+` patch configmap `+localPathConfigMap+` --type merge -p '`+string(patch)+`'`,
			`kubectl -n `+localPathNamespace+` rollout restart deployment/`+localPathDeployment,
			`kubectl -n `+localPathNamespace+` rollout status deployment/`+localPathDeployment+` --timeout=10m`,
		)
	}
	// Make it the default StorageClass; only then are PVCs without a storageClassName bound
	// automatically.
	lines = append(lines, `kubectl patch storageclass local-path -p '{"metadata":{"annotations":{"storageclass.kubernetes.io/is-default-class":"true"}}}'`)
	return lines, nil
}
