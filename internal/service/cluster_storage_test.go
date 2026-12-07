package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fqix/lima-desktop/internal/lima"
)

// With a host directory for volumes, every node mounts that one directory at the data directory:
// the control plane, the workers created with the cluster, and the workers added later.
func TestClusterNodesMountTheStorageHostDir(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2"))
	fake.SetStdout(joinOutput)

	// The directory does not exist yet; creating it is part of creating the nodes.
	host := filepath.Join(t.TempDir(), "k8s volumes")
	err := c.Create(ClusterOptions{
		Name: "dev", Workers: 1,
		Components: lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path", DataDir: "/data/volumes", HostDir: host}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete {
		t.Fatalf("cluster not healthy: %+v", cluster)
	}
	if info, err := os.Stat(host); err != nil || !info.IsDir() {
		t.Fatalf("the host directory was not created: %v", err)
	}
	if got := cluster.Components.CSI; got.DataDir != "/data/volumes" || got.HostDir != host {
		t.Errorf("recorded CSI choice = %+v", got)
	}

	if err := c.AddWorkers("dev", 1); err != nil {
		t.Fatalf("AddWorkers: %v", err)
	}
	if cluster = waitIdle(t, c, "dev"); cluster.Error != "" {
		t.Fatalf("adding a worker failed: %s", cluster.Error)
	}

	// The temporary directory has no characters that JSON escapes, so the path appears as it is.
	mount := `.mounts += [{"location": "` + host + `", "mountPoint": "/data/volumes", "writable": true}]`
	created := map[string]string{}
	for _, call := range lifecycleCalls(fake) {
		if name, ok := strings.CutPrefix(call, "create --name="); ok {
			created[strings.Fields(name)[0]] = call
		}
	}
	for _, node := range []string{"dev-cp", "dev-worker-1", "dev-worker-2"} {
		if call, ok := created[node]; !ok || !strings.Contains(call, "--set="+mount) {
			t.Errorf("%s was created without the storage mount: %q", node, call)
		}
	}
	// The API port forward of the control plane is still there next to the mount.
	if !strings.Contains(created["dev-cp"], "--set=.portForwards += ") {
		t.Errorf("the control plane lost its port forward: %q", created["dev-cp"])
	}
}

// Without a host directory nothing is mounted, whatever the data directory is.
func TestClusterNodesWithoutStorageHostDir(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("solo-cp"))
	fake.SetStdout(joinOutput)

	err := c.Create(ClusterOptions{
		Name:       "solo",
		Components: lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path", DataDir: "/data/volumes"}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if cluster := waitIdle(t, c, "solo"); cluster.Error != "" || cluster.Incomplete {
		t.Fatalf("cluster not healthy: %+v", cluster)
	}
	for _, call := range lifecycleCalls(fake) {
		if strings.Contains(call, ".mounts") {
			t.Errorf("a mount was added without a host directory: %q", call)
		}
	}
	// The data directory still reaches local-path, as a per-node path.
	if script := fake.Stdin(); !strings.Contains(script, `\"paths\":[\"/data/volumes\"]`) || strings.Contains(script, "sharedFileSystemPath") {
		t.Errorf("install script does not set the per-node data directory:\n%s", script)
	}
}

// A host directory that cannot be created fails the node, with a reason that names the directory.
func TestClusterStorageHostDirCannotBeCreated(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("bad-cp"))
	fake.SetStdout(joinOutput)

	// A regular file where a parent directory would have to be.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err := c.Create(ClusterOptions{
		Name:       "bad",
		Components: lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path", HostDir: filepath.Join(blocker, "volumes")}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster := waitIdle(t, c, "bad")
	if !strings.Contains(cluster.Error, "host directory for volumes") || !cluster.Incomplete {
		t.Errorf("cluster = %+v; want a failure about the host directory", cluster)
	}
	for _, call := range lifecycleCalls(fake) {
		if strings.HasPrefix(call, "create ") {
			t.Errorf("a node was created although its mount source is missing: %q", call)
		}
	}
}
