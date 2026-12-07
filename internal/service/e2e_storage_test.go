//go:build e2e

package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
)

// TestE2EClusterSharedStorage creates a real two-node cluster whose local-path volumes are kept
// in a host directory, and checks what that is for: a ReadWriteMany volume written from one node
// can be read on the other, also by a container that does not run as root, the files are on the
// host, and they are still there when the cluster is gone.
//
// It runs with LIMA_E2E_K8S_STORAGE=1 and takes about as long as TestE2ECluster.
func TestE2EClusterSharedStorage(t *testing.T) {
	if os.Getenv("LIMA_E2E_K8S_STORAGE") == "" {
		t.Skip("set LIMA_E2E_K8S_STORAGE=1 to run the shared storage test (takes 15-25 minutes)")
	}

	e := newE2E(t)
	ctx := context.Background()
	clusters := NewClusterService(e.svc)
	clusters.init(ctx, t.TempDir())
	t.Cleanup(func() { _ = clusters.ServiceShutdown() })

	// Next to LIMA_HOME and not inside it: the directory is not something Lima owns.
	hostDir, err := os.MkdirTemp("/tmp", "lde2e-volumes-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if os.Getenv("LIMA_E2E_KEEP") != "" {
			t.Logf("LIMA_E2E_KEEP is set, keeping the volumes in %s", hostDir)
			return
		}
		if err := os.RemoveAll(hostDir); err != nil {
			t.Errorf("cleanup: remove %s: %v", hostDir, err)
		}
	})
	// The app creates the directory itself; start without it.
	if err := os.Remove(hostDir); err != nil {
		t.Fatal(err)
	}

	const name = "e2e"
	// A custom data directory makes Lima mount at a path that does not exist in the image.
	dataDir := os.Getenv("LIMA_E2E_K8S_STORAGE_DATA_DIR")
	if dataDir == "" {
		dataDir = lima.LocalPathDefaultDir
	}
	waitIdle := func(timeout time.Duration) (Cluster, bool) {
		t.Helper()
		return waitClusterIdle(t, clusters, name, timeout)
	}

	done := step(t, "create a cluster (1 control plane + 1 worker) with volumes in a host directory")
	err = clusters.Create(ClusterOptions{
		Name:         name,
		Workers:      1,
		APIPort:      clusters.SuggestAPIPort(),
		ControlPlane: NodeSize{CPUs: 2, MemoryGiB: 4, DiskGiB: 20},
		Worker:       NodeSize{CPUs: 2, MemoryGiB: 2, DiskGiB: 20},
		Components:   lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path", DataDir: dataDir, HostDir: hostDir}},
		Mirrors:      lima.ImageMirrors{Repository: os.Getenv("LIMA_E2E_K8S_IMAGE_REPOSITORY")},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster, exists := waitIdle(e2eClusterTimeout)
	if !exists {
		t.Fatal("cluster record disappeared while creating")
	}
	if cluster.Error != "" || cluster.Incomplete {
		t.Fatalf("cluster creation failed: incomplete=%v error=%s", cluster.Incomplete, cluster.Error)
	}
	if len(cluster.Workers) != 1 {
		t.Fatalf("workers = %v, want one", cluster.Workers)
	}
	done()

	done = step(t, "write a ReadWriteMany volume on one node and read it on the other")
	script := strings.NewReplacer(
		"@CONTROL_PLANE@", "lima-"+cluster.ControlPlane,
		"@WORKER@", "lima-"+cluster.Workers[0],
		"@DATA_DIR@", dataDir,
	).Replace(sharedStorageScript)
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	out, err := e.svc.client.ShellScript(checkCtx, cluster.ControlPlane, script)
	cancel()
	t.Logf("storage check output:\n%s", out)
	if err != nil {
		t.Fatalf("storage check: %v", err)
	}
	for _, want := range []string{
		// local-path was switched to the shared filesystem mode.
		fmt.Sprintf(`CONFIG={"nodePathMap":[],"sharedFileSystemPath":%q}`, dataDir),
		`ACCESS_MODES=["ReadWriteMany"]`,
		// Each pod reads what the pod on the other node wrote; the first writer does not run as root.
		"WORKER_READS=written-on-control-plane-as-uid-1000",
		"CONTROL_PLANE_READS=written-on-worker-as-uid-0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("storage check output lacks %q", want)
		}
	}
	done()

	done = step(t, "the volume is on the host")
	files, err := filepath.Glob(filepath.Join(hostDir, "*", "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Errorf("files of the volume on the host = %v, want the two files the pods wrote", files)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		t.Logf("%s: %q (err=%v)", file, strings.TrimSpace(string(data)), err)
	}
	done()

	done = step(t, "delete the cluster; the volume stays on the host")
	if err := clusters.Delete(name); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if cluster, exists = waitIdle(10 * time.Minute); exists {
		t.Fatalf("cluster still exists after Delete: error=%s", cluster.Error)
	}
	for _, file := range files {
		if _, err := os.Stat(file); err != nil {
			t.Errorf("%s did not outlive the cluster: %v", file, err)
		}
	}
	done()
}

// sharedStorageScript runs on the control plane through `sudo bash -s`, after @CONTROL_PLANE@ and
// @WORKER@ are replaced with the node names and @DATA_DIR@ with the data directory. The pods are
// bound to their nodes with a node selector and not with nodeName: the StorageClass waits for
// the first consumer, and only a pod that goes through the scheduler counts as one.
const sharedStorageScript = `set -euo pipefail
export KUBECONFIG=/etc/kubernetes/admin.conf

echo "CONFIG=$(kubectl -n local-path-storage get configmap local-path-config -o jsonpath='{.data.config\.json}')"

kubectl apply -f - <<'MANIFEST'
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: shared
spec:
  accessModes: [ReadWriteMany]
  resources:
    requests:
      storage: 16Mi
---
apiVersion: v1
kind: Pod
metadata:
  name: on-control-plane
spec:
  nodeSelector:
    kubernetes.io/hostname: @CONTROL_PLANE@
  restartPolicy: Never
  securityContext:
    runAsUser: 1000
    runAsGroup: 1000
  containers:
  - name: main
    image: busybox:1.36
    command: [sh, -c, "echo written-on-control-plane-as-uid-$(id -u) > /data/control-plane.txt && sleep 3600"]
    volumeMounts:
    - name: data
      mountPath: /data
  volumes:
  - name: data
    persistentVolumeClaim:
      claimName: shared
---
apiVersion: v1
kind: Pod
metadata:
  name: on-worker
spec:
  nodeSelector:
    kubernetes.io/hostname: @WORKER@
  restartPolicy: Never
  containers:
  - name: main
    image: busybox:1.36
    command: [sh, -c, "echo written-on-worker-as-uid-$(id -u) > /data/worker.txt && sleep 3600"]
    volumeMounts:
    - name: data
      mountPath: /data
  volumes:
  - name: data
    persistentVolumeClaim:
      claimName: shared
MANIFEST

if ! kubectl wait --for=condition=Ready pod/on-control-plane pod/on-worker --timeout=10m; then
  kubectl get pvc,pv,pods -o wide || true
  kubectl describe pvc/shared pod/on-control-plane pod/on-worker | tail -60 || true
  exit 1
fi

echo "ACCESS_MODES=$(kubectl get pvc shared -o jsonpath='{.status.accessModes}')"
echo "PV_NODE_AFFINITY=$(kubectl get pv -o jsonpath='{.items[0].spec.nodeAffinity}')"
echo "WORKER_READS=$(kubectl exec on-worker -- cat /data/control-plane.txt)"
echo "CONTROL_PLANE_READS=$(kubectl exec on-control-plane -- cat /data/worker.txt)"
# How ownership behaves on the shared mount, for the record: some workloads insist on owning their
# data directory.
echo "OWNERS=$(kubectl exec on-worker -- sh -c 'stat -c %n=%u:%g /data /data/control-plane.txt /data/worker.txt' | tr '\n' ' ')"
echo "CHOWN=$(kubectl exec on-worker -- sh -c 'chown 999:999 /data/worker.txt 2>&1 && stat -c %u:%g /data/worker.txt' | tr '\n' ' ' || true)"
echo "MOUNT=$(findmnt -n -o SOURCE,FSTYPE,OPTIONS --target @DATA_DIR@ | tr '\n' ' ' || true)"
`
