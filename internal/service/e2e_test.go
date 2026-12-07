//go:build e2e

// End-to-end tests: they create, start, operate and delete VMs with the real limactl, and are
// not part of a plain `go test`.
//
//	go test -tags e2e -run E2E -v -timeout 30m ./internal/service/
//
// Every instance is created in a temporary LIMA_HOME (/tmp/lde2e-*), which neither sees nor
// touches the instances under ~/.lima. The image cache (~/Library/Caches/lima) is shared, so
// images are only downloaded the first time. When the tests end normally (failures included)
// the instances and the directory are deleted; if the test process is killed, clean up by hand:
//
//	LIMA_HOME=/tmp/lde2e-xxxx limactl list
//	LIMA_HOME=/tmp/lde2e-xxxx limactl delete --force <instance>
//
// Environment variables:
//
//	LIMA_E2E_TEMPLATE              template for the instance tests, ubuntu-lts by default
//	LIMA_E2E_KEEP=1                keep the instances and LIMA_HOME after the tests, for debugging
//	LIMA_E2E_K8S=1                 also run the Kubernetes cluster test (about 15 to 25 minutes; use -timeout 60m)
//	LIMA_E2E_K8S_WORKERS           number of workers in the cluster test, 1 by default
//	LIMA_E2E_K8S_STORAGE=1         also run the shared storage test: a two-node cluster with its volumes in a host directory
//	LIMA_E2E_K8S_STORAGE_DATA_DIR  data directory on the nodes in the shared storage test; the default of local-path when unset
//	LIMA_E2E_K8S_IMAGE_REPOSITORY  core image repository for the cluster test (image mirror); the official one by default
package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
)

const (
	gib = int64(1) << 30

	e2eStartTimeout   = 20 * time.Minute
	e2eClusterTimeout = 45 * time.Minute
)

// e2eEnv is a set of services connected to the real limactl, with all instances in a LIMA_HOME
// of their own.
type e2eEnv struct {
	svc  *InstanceService
	rec  *recorder
	home string
}

// newE2E prepares a separate LIMA_HOME and starts the background loops of the service; when
// the test ends, every instance in it is deleted.
func newE2E(t *testing.T) *e2eEnv {
	t.Helper()
	if _, err := lima.FindBinary(""); err != nil {
		t.Skipf("limactl is not installed: %v", err)
	}

	// Lima creates unix sockets in the instance directory, and their path length is limited; the
	// directory t.TempDir() gives is too deep.
	home, err := os.MkdirTemp("/tmp", "lde2e-")
	if err != nil {
		t.Fatalf("create LIMA_HOME: %v", err)
	}
	t.Setenv("LIMA_HOME", home)
	keep := os.Getenv("LIMA_E2E_KEEP") != ""

	client, err := lima.NewClient("")
	if err != nil {
		t.Fatalf("find limactl: %v", err)
	}
	ctx := context.Background()

	// A new LIMA_HOME has to be empty. If it is not, the isolation is not working and the cleanup
	// below would hit other instances.
	existing, err := client.List(ctx)
	if err != nil {
		t.Fatalf("list instances: %v", err)
	}
	if len(existing) != 0 {
		_ = os.Remove(home)
		t.Fatalf("LIMA_HOME=%s is not isolated: found %d existing instances", home, len(existing))
	}

	rec := newRecorder()
	svc := NewInstanceService()
	svc.emit = rec.emit
	svc.openTerminal = func([]string) error { return nil }
	svc.startLoops(ctx, client)

	t.Cleanup(func() {
		_ = svc.ServiceShutdown()
		if keep {
			t.Logf("LIMA_E2E_KEEP is set, keeping LIMA_HOME=%s", home)
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		instances, err := client.List(cleanupCtx)
		if err != nil {
			t.Errorf("cleanup: list instances: %v", err)
		}
		for _, inst := range instances {
			// A protected instance cannot be deleted, so remove the protection first.
			_ = client.Protect(cleanupCtx, inst.Name, false)
			if err := client.Delete(cleanupCtx, inst.Name, true); err != nil {
				t.Errorf("cleanup: delete %s: %v", inst.Name, err)
			}
		}
		if err := os.RemoveAll(home); err != nil {
			t.Errorf("cleanup: remove %s: %v", home, err)
		}
	})
	return &e2eEnv{svc: svc, rec: rec, home: home}
}

// step prints a progress line with the time taken; the returned function is called when the
// step ends.
func step(t *testing.T, name string) func() {
	t.Helper()
	t.Logf("⏳ %s ...", name)
	start := time.Now()
	return func() {
		t.Helper()
		if !t.Failed() {
			t.Logf("✅ %s  %s", name, time.Since(start).Round(time.Second))
		}
	}
}

// eventually checks cond at intervals until it holds or the timeout expires. The string cond
// returns is the current state, printed on timeout.
func eventually(t *testing.T, timeout time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ok, state := cond()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s; last state: %s", timeout, what, state)
		}
		time.Sleep(time.Second)
	}
}

func (e *e2eEnv) instance(t *testing.T, name string) (lima.Instance, bool) {
	t.Helper()
	snap, err := e.svc.List(context.Background())
	if err != nil {
		t.Fatalf("list instances: %v", err)
	}
	for _, inst := range snap.Instances {
		if inst.Name == name {
			return inst, true
		}
	}
	return lima.Instance{}, false
}

func (e *e2eEnv) requireStatus(t *testing.T, name, want string) lima.Instance {
	t.Helper()
	inst, ok := e.instance(t, name)
	if !ok {
		t.Fatalf("instance %s does not exist", name)
	}
	if inst.Status != want {
		t.Fatalf("instance %s: status %q, want %q", name, inst.Status, want)
	}
	return inst
}

// terminalOutput joins the output of a terminal session so far.
func (e *e2eEnv) terminalOutput(id string) string {
	var out strings.Builder
	for _, ev := range e.rec.named(eventTerminalData) {
		data, ok := ev.data.(TerminalData)
		if !ok || data.ID != id {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(data.Data)
		if err != nil {
			continue
		}
		out.Write(raw)
	}
	return out.String()
}

// TestE2EInstanceLifecycle goes through the whole life of one instance:
// create → resize → start → shell / logs / copy / embedded terminal → protect → stop → rename →
// clone → delete.
func TestE2EInstanceLifecycle(t *testing.T) {
	e := newE2E(t)
	svc := e.svc
	ctx := context.Background()

	template := os.Getenv("LIMA_E2E_TEMPLATE")
	if template == "" {
		template = "ubuntu-lts"
	}
	const (
		name    = "e2e-vm"
		renamed = "e2e-renamed"
		clone   = "e2e-clone"
	)
	opts := lima.CreateOptions{
		Name:     name,
		Template: template,
		Tuning:   lima.Tuning{CPUs: 1, MemoryGiB: 1, DiskGiB: 5, MountMode: lima.MountNone},
		// No nerdctl, which saves a download and an extraction.
		Containerd: "none",
	}

	done := step(t, "check limactl and the template")
	info := svc.Info(ctx)
	if !info.Available || info.Version == "" {
		t.Fatalf("limactl unavailable: %+v", info)
	}
	t.Logf("limactl %s (%s), LIMA_HOME=%s, template=%s", info.Version, info.Binary, e.home, template)
	defaults, err := svc.CreateDefaults(ctx)
	if err != nil {
		t.Fatalf("CreateDefaults: %v", err)
	}
	found := false
	for _, tpl := range defaults.Templates {
		found = found || tpl.Name == template
	}
	if !found {
		t.Fatalf("template %q is not in the template list (%d templates)", template, len(defaults.Templates))
	}
	if yaml, err := svc.TemplateYAML(ctx, template); err != nil || strings.TrimSpace(yaml) == "" {
		t.Fatalf("TemplateYAML: %q, %v", yaml, err)
	}
	if res, err := svc.ValidateTemplate(ctx, opts); err != nil || !res.OK {
		t.Fatalf("ValidateTemplate: %+v, %v", res, err)
	}
	done()

	done = step(t, "create the instance (without starting it)")
	if err := svc.Create(ctx, opts, false); err != nil {
		t.Fatalf("Create: %v", err)
	}
	e.requireStatus(t, name, lima.StatusStopped)
	detail, err := svc.Detail(ctx, name)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if detail.CPUs != 1 || detail.Memory != gib || detail.Disk != 5*gib {
		t.Errorf("detail: cpus=%d memory=%d disk=%d, want 1 / 1GiB / 5GiB", detail.CPUs, detail.Memory, detail.Disk)
	}
	if len(detail.Mounts) != 0 {
		t.Errorf("detail: mounts = %+v, want none", detail.Mounts)
	}
	if config, err := svc.Config(ctx, name); err != nil || !strings.Contains(config, "images:") {
		t.Errorf("Config: unexpected content (err=%v)", err)
	}
	done()

	done = step(t, "resize while stopped")
	if err := svc.Edit(ctx, name, lima.Tuning{CPUs: 2, MountMode: lima.MountNone}); err != nil {
		t.Fatalf("Edit: %v", err)
	}
	if detail, err = svc.Detail(ctx, name); err != nil || detail.CPUs != 2 {
		t.Fatalf("after Edit: cpus=%d err=%v, want 2", detail.CPUs, err)
	}
	done()

	done = step(t, "start the instance")
	startCtx, cancel := context.WithTimeout(ctx, e2eStartTimeout)
	err = svc.Start(startCtx, name)
	cancel()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	running := e.requireStatus(t, name, lima.StatusRunning)
	if running.SSHLocalPort == 0 {
		t.Errorf("running instance has no SSH port: %+v", running)
	}
	// Start progress comes from `limactl watch --json`; this checks that the event stream is
	// really connected.
	progress := 0
	for _, ev := range e.rec.named(eventInstanceProgress) {
		if p, ok := ev.data.(Progress); ok && p.Instance == name && p.Total > 0 {
			progress++
		}
	}
	if progress == 0 {
		t.Errorf("no %s events were emitted while starting", eventInstanceProgress)
	}
	// State changes have to be pushed to the frontend, not only be available on request.
	eventually(t, 30*time.Second, "a pushed snapshot with the running instance", func() (bool, string) {
		events := e.rec.named(eventInstancesChanged)
		if len(events) == 0 {
			return false, "no snapshot pushed"
		}
		snap, _ := events[len(events)-1].data.(Snapshot)
		for _, inst := range snap.Instances {
			if inst.Name == name {
				return inst.Status == lima.StatusRunning, "status " + inst.Status
			}
		}
		return false, "instance missing from the last snapshot"
	})
	done()

	done = step(t, "run a command in the instance and read the logs")
	out, err := svc.client.Shell(ctx, name, "uname", "-s")
	if err != nil || strings.TrimSpace(out) != "Linux" {
		t.Fatalf("uname -s: %q, %v", out, err)
	}
	if out, err = svc.client.Shell(ctx, name, "nproc"); err != nil || strings.TrimSpace(out) != "2" {
		t.Errorf("nproc: %q, %v, want 2 (set by Edit)", out, err)
	}
	logs, err := svc.Logs(ctx, name)
	if err != nil {
		t.Fatalf("Logs: %v", err)
	}
	hasHostAgentLog := false
	for _, file := range logs {
		hasHostAgentLog = hasHostAgentLog || file.Name == "ha.stderr.log"
	}
	if !hasHostAgentLog {
		t.Fatalf("ha.stderr.log is not listed: %+v", logs)
	}
	chunk, err := svc.ReadLog(ctx, name, "ha.stderr.log", -1)
	if err != nil || chunk.Data == "" || chunk.Offset == 0 {
		t.Fatalf("ReadLog: offset=%d size=%d err=%v", chunk.Offset, chunk.Size, err)
	}
	// Reading on from the last position should neither fail nor ask for a reset.
	if next, err := svc.ReadLog(ctx, name, "ha.stderr.log", chunk.Offset); err != nil || next.Reset {
		t.Errorf("ReadLog from offset %d: reset=%v err=%v", chunk.Offset, next.Reset, err)
	}
	done()

	done = step(t, "copy files between the host and the instance")
	hostDir := t.TempDir()
	upload := filepath.Join(hostDir, "upload.txt")
	const payload = "lima-desktop e2e payload\n"
	if err := os.WriteFile(upload, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Copy(ctx, CopyRequest{Instance: name, Upload: true, HostPaths: []string{upload}, GuestPath: "/tmp/e2e-upload.txt"}); err != nil {
		t.Fatalf("Copy (upload): %v", err)
	}
	if out, err = svc.client.Shell(ctx, name, "cat", "/tmp/e2e-upload.txt"); err != nil || out != payload {
		t.Fatalf("uploaded file: %q, %v", out, err)
	}
	download := filepath.Join(hostDir, "download.txt")
	if _, err := svc.Copy(ctx, CopyRequest{Instance: name, HostPaths: []string{download}, GuestPath: "/tmp/e2e-upload.txt"}); err != nil {
		t.Fatalf("Copy (download): %v", err)
	}
	if got, err := os.ReadFile(download); err != nil || string(got) != payload {
		t.Fatalf("downloaded file: %q, %v", got, err)
	}
	done()

	done = step(t, "embedded terminal")
	termID, err := svc.TerminalOpen(name, 100, 30)
	if err != nil {
		t.Fatalf("TerminalOpen: %v", err)
	}
	if err := svc.TerminalResize(termID, 120, 40); err != nil {
		t.Errorf("TerminalResize: %v", err)
	}
	// The echo of the input contains the literal $((6*7)); 42 only appears if the shell really ran
	// it.
	if err := svc.TerminalWrite(termID, "echo lde2e-$((6*7))\n"); err != nil {
		t.Fatalf("TerminalWrite: %v", err)
	}
	eventually(t, time.Minute, "terminal output", func() (bool, string) {
		output := e.terminalOutput(termID)
		return strings.Contains(output, "lde2e-42"), fmt.Sprintf("%d bytes of output", len(output))
	})
	if err := svc.TerminalWrite(termID, "exit\n"); err != nil {
		t.Fatalf("TerminalWrite(exit): %v", err)
	}
	eventually(t, 30*time.Second, "terminal exit event", func() (bool, string) {
		for _, ev := range e.rec.named(eventTerminalExit) {
			if exit, ok := ev.data.(TerminalExit); ok && exit.ID == termID {
				return true, ""
			}
		}
		return false, "no exit event"
	})
	if err := svc.TerminalWrite(termID, "x"); err == nil {
		t.Error("TerminalWrite succeeded on a closed session")
	}
	done()

	done = step(t, "deleting a protected instance is refused")
	if err := svc.SetProtected(ctx, name, true); err != nil {
		t.Fatalf("SetProtected(true): %v", err)
	}
	if inst, _ := e.instance(t, name); !inst.Protected {
		t.Errorf("instance is not reported as protected: %+v", inst)
	}
	if err := svc.Delete(ctx, name, true); err == nil {
		t.Fatal("Delete succeeded on a protected instance")
	}
	e.requireStatus(t, name, lima.StatusRunning)
	if err := svc.SetProtected(ctx, name, false); err != nil {
		t.Fatalf("SetProtected(false): %v", err)
	}
	done()

	done = step(t, "stop the instance")
	if err := svc.Stop(ctx, name, false); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	e.requireStatus(t, name, lima.StatusStopped)
	done()

	done = step(t, "rename and clone")
	if err := svc.Rename(ctx, name, renamed); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, ok := e.instance(t, name); ok {
		t.Errorf("old name %s still exists after Rename", name)
	}
	e.requireStatus(t, renamed, lima.StatusStopped)
	if err := svc.Clone(ctx, renamed, clone); err != nil {
		t.Fatalf("Clone: %v", err)
	}
	e.requireStatus(t, clone, lima.StatusStopped)
	done()

	done = step(t, "delete the instance")
	for _, victim := range []string{clone, renamed} {
		if err := svc.Delete(ctx, victim, false); err != nil {
			t.Fatalf("Delete %s: %v", victim, err)
		}
		if _, ok := e.instance(t, victim); ok {
			t.Fatalf("%s still exists after Delete", victim)
		}
	}
	done()
}

// TestE2EResources covers the resources that do not depend on an instance: standalone disks,
// networks and the diagnostics.
func TestE2EResources(t *testing.T) {
	e := newE2E(t)
	svc := e.svc
	ctx := context.Background()
	const disk = "e2e-data"

	findDisk := func() (lima.Disk, bool) {
		t.Helper()
		disks, err := svc.Disks(ctx)
		if err != nil {
			t.Fatalf("Disks: %v", err)
		}
		for _, d := range disks {
			if d.Name == disk {
				return d, true
			}
		}
		return lima.Disk{}, false
	}

	done := step(t, "disks: create, resize, delete")
	// The format is not checked: limactl 2.3.0 creates and reports qcow2 even with --format=raw.
	if err := svc.DiskCreate(ctx, disk, "1GiB", ""); err != nil {
		t.Fatalf("DiskCreate: %v", err)
	}
	created, ok := findDisk()
	if !ok || created.Size != gib || created.Instance != "" {
		t.Fatalf("after DiskCreate: %+v (found=%v), want an unused 1GiB disk", created, ok)
	}
	if err := svc.DiskResize(ctx, disk, "2GiB"); err != nil {
		t.Fatalf("DiskResize: %v", err)
	}
	if resized, _ := findDisk(); resized.Size != 2*gib {
		t.Errorf("after DiskResize: size=%d, want 2GiB", resized.Size)
	}
	if err := svc.DiskDelete(ctx, disk, false); err != nil {
		t.Fatalf("DiskDelete: %v", err)
	}
	if _, ok := findDisk(); ok {
		t.Errorf("disk %s still exists after DiskDelete", disk)
	}
	done()

	done = step(t, "networks and diagnostics")
	networks, err := svc.Networks(ctx)
	if err != nil {
		t.Fatalf("Networks: %v", err)
	}
	hasUserV2 := false
	for _, network := range networks {
		hasUserV2 = hasUserV2 || network.Name == "user-v2"
	}
	if !hasUserV2 {
		t.Errorf("user-v2 (used by Kubernetes clusters) is not in the network list: %+v", networks)
	}
	diag, err := svc.Diagnostics(ctx)
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if !json.Valid([]byte(diag.Info)) {
		t.Errorf("Diagnostics.Info is not valid JSON: %.200s", diag.Info)
	}
	done()
}

// waitClusterIdle waits for the background operation of a cluster to end and prints the phase
// changes meanwhile. It returns the cluster, and false when its record is gone.
func waitClusterIdle(t *testing.T, clusters *ClusterService, name string, timeout time.Duration) (Cluster, bool) {
	t.Helper()
	var last string
	var cluster Cluster
	var exists bool
	eventually(t, timeout, "cluster "+name+" to become idle", func() (bool, string) {
		cluster, exists = clusters.get(name)
		if !exists {
			return true, ""
		}
		if state := cluster.Phase + " › " + cluster.Step; state != last && cluster.Phase != "" {
			t.Logf("⏳ %s", state)
			last = state
		}
		return cluster.Phase == "", last
	})
	return cluster, exists
}

// TestE2ECluster creates a real multi-node cluster with kubeadm, reaches the apiserver from
// the host to confirm the nodes are ready, then deletes the whole cluster.
func TestE2ECluster(t *testing.T) {
	if os.Getenv("LIMA_E2E_K8S") == "" {
		t.Skip("set LIMA_E2E_K8S=1 to run the Kubernetes cluster test (takes 15-25 minutes)")
	}
	workers := 1
	if raw := os.Getenv("LIMA_E2E_K8S_WORKERS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			t.Fatalf("invalid LIMA_E2E_K8S_WORKERS %q", raw)
		}
		workers = n
	}

	e := newE2E(t)
	ctx := context.Background()
	clusters := NewClusterService(e.svc)
	clusters.init(ctx, t.TempDir())
	t.Cleanup(func() { _ = clusters.ServiceShutdown() })

	const name = "e2e"
	waitIdle := func(timeout time.Duration) (Cluster, bool) {
		t.Helper()
		return waitClusterIdle(t, clusters, name, timeout)
	}

	done := step(t, fmt.Sprintf("create the cluster (1 control plane + %d workers)", workers))
	port := clusters.SuggestAPIPort()
	err := clusters.Create(ClusterOptions{
		Name:         name,
		Workers:      workers,
		APIPort:      port,
		ControlPlane: NodeSize{CPUs: 2, MemoryGiB: 4, DiskGiB: 20},
		Worker:       NodeSize{CPUs: 2, MemoryGiB: 2, DiskGiB: 20},
		// What the wizard selects by default: local-path with its volumes on each node's own disk.
		Components: lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path"}},
		Mirrors:    lima.ImageMirrors{Repository: os.Getenv("LIMA_E2E_K8S_IMAGE_REPOSITORY")},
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
	if len(cluster.Workers) != workers || cluster.APIPort != port {
		t.Fatalf("cluster: workers=%v apiPort=%d, want %d workers on port %d", cluster.Workers, cluster.APIPort, workers, port)
	}
	for _, node := range append([]string{cluster.ControlPlane}, cluster.Workers...) {
		e.requireStatus(t, node, lima.StatusRunning)
	}
	done()

	done = step(t, "reach the apiserver from the host and wait for every node to be Ready")
	kubeconfig, err := clusters.Kubeconfig(ctx, name)
	if err != nil {
		t.Fatalf("Kubeconfig: %v", err)
	}
	if want := "https://127.0.0.1:" + strconv.Itoa(port); kubeconfig.Server != want {
		t.Errorf("kubeconfig server = %s, want %s", kubeconfig.Server, want)
	}
	if stat, err := os.Stat(kubeconfig.Path); err != nil || stat.Mode().Perm() != 0o600 {
		t.Errorf("exported kubeconfig %s: mode=%v err=%v, want 0600", kubeconfig.Path, stat, err)
	}
	api, err := kubeClient(kubeconfig.Content)
	if err != nil {
		t.Fatalf("build API client from kubeconfig: %v", err)
	}
	eventually(t, 10*time.Minute, "all nodes to be Ready", func() (bool, string) {
		ready, total, err := readyNodes(ctx, api, kubeconfig.Server)
		if err != nil {
			return false, err.Error()
		}
		return total == workers+1 && ready == total, fmt.Sprintf("%d/%d nodes ready, want %d", ready, total, workers+1)
	})
	nodes, err := clusters.Nodes(ctx, name)
	if err != nil {
		t.Fatalf("Nodes: %v", err)
	}
	t.Logf("kubectl get nodes -o wide:\n%s", nodes)
	done()

	done = step(t, "a volume in the default data directory of local-path")
	// The pod goes to a worker when there is one, so that the volume is not on the node the check
	// is run from.
	target := cluster.ControlPlane
	if len(cluster.Workers) > 0 {
		target = cluster.Workers[len(cluster.Workers)-1]
	}
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	out, err := e.svc.client.ShellScript(checkCtx, cluster.ControlPlane, strings.ReplaceAll(localStorageScript, "@NODE@", "lima-"+target))
	cancel()
	t.Logf("storage check output:\n%s", out)
	if err != nil {
		t.Fatalf("storage check: %v", err)
	}
	for _, want := range []string{
		// The data directory of the app replaced the one of the manifest.
		fmt.Sprintf(`CONFIG={"nodePathMap":[{"node":"DEFAULT_PATH_FOR_NON_LISTED_NODES","paths":[%q]}]}`, lima.LocalPathDefaultDir),
		"POD_READS=written-to-a-node-local-volume",
		// The volume is tied to the node the pod ran on.
		"PV_NODE=lima-" + target,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("storage check output lacks %q", want)
		}
	}
	// The file is on the disk of that node, below the data directory.
	nodeCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	onNode, err := e.svc.client.ShellScript(nodeCtx, target, "cat "+lima.LocalPathDefaultDir+"/*/node-local.txt\n")
	cancel()
	if err != nil || strings.TrimSpace(onNode) != "written-to-a-node-local-volume" {
		t.Errorf("the volume on %s: %q, %v; want the file the pod wrote under %s", target, onNode, err, lima.LocalPathDefaultDir)
	}
	done()

	done = step(t, "delete the cluster")
	if err := clusters.Delete(name); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if cluster, exists = waitIdle(10 * time.Minute); exists {
		t.Fatalf("cluster still exists after Delete: error=%s", cluster.Error)
	}
	snap, err := e.svc.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(snap.Instances) != 0 {
		t.Errorf("instances left behind after deleting the cluster: %+v", snap.Instances)
	}
	if _, err := os.Stat(kubeconfig.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("exported kubeconfig %s was not removed (err=%v)", kubeconfig.Path, err)
	}
	done()
}

// localStorageScript runs on the control plane through `sudo bash -s`, after @NODE@ is replaced
// with the name of the node the pod has to run on. It creates a volume of the default
// StorageClass and has a pod write to it.
const localStorageScript = `set -euo pipefail
export KUBECONFIG=/etc/kubernetes/admin.conf

echo "CONFIG=$(kubectl -n local-path-storage get configmap local-path-config -o jsonpath='{.data.config\.json}')"

kubectl apply -f - <<'MANIFEST'
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: node-local
spec:
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 16Mi
---
apiVersion: v1
kind: Pod
metadata:
  name: on-node
spec:
  nodeSelector:
    kubernetes.io/hostname: @NODE@
  restartPolicy: Never
  containers:
  - name: main
    image: busybox:1.36
    command: [sh, -c, "echo written-to-a-node-local-volume > /data/node-local.txt && sleep 3600"]
    volumeMounts:
    - name: data
      mountPath: /data
  volumes:
  - name: data
    persistentVolumeClaim:
      claimName: node-local
MANIFEST

if ! kubectl wait --for=condition=Ready pod/on-node --timeout=10m; then
  kubectl get pvc,pv,pods -o wide || true
  kubectl describe pvc/node-local pod/on-node | tail -60 || true
  exit 1
fi

echo "POD_READS=$(kubectl exec on-node -- cat /data/node-local.txt)"
echo "PV_NODE=$(kubectl get pv -o jsonpath='{.items[0].spec.nodeAffinity.required.nodeSelectorTerms[0].matchExpressions[0].values[0]}')"
`

var kubeconfigFieldRE = regexp.MustCompile(`(?m)^\s*(certificate-authority-data|client-certificate-data|client-key-data):\s*(\S+)\s*$`)

// kubeClient builds an HTTP client from the CA and the administrator certificate in the
// kubeconfig. Only three base64 fields are needed, so they are taken with regular expressions
// to avoid a YAML dependency just for the tests.
func kubeClient(kubeconfig string) (*http.Client, error) {
	fields := map[string][]byte{}
	for _, match := range kubeconfigFieldRE.FindAllStringSubmatch(kubeconfig, -1) {
		data, err := base64.StdEncoding.DecodeString(match[2])
		if err != nil {
			return nil, fmt.Errorf("decode %s: %w", match[1], err)
		}
		fields[match[1]] = data
	}
	for _, key := range []string{"certificate-authority-data", "client-certificate-data", "client-key-data"} {
		if len(fields[key]) == 0 {
			return nil, fmt.Errorf("kubeconfig has no %s", key)
		}
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(fields["certificate-authority-data"]) {
		return nil, errors.New("kubeconfig CA is not valid PEM")
	}
	cert, err := tls.X509KeyPair(fields["client-certificate-data"], fields["client-key-data"])
	if err != nil {
		return nil, fmt.Errorf("load client certificate: %w", err)
	}
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{cert}}},
	}, nil
}

// readyNodes queries the nodes through the apiserver and returns how many are Ready and how
// many there are.
func readyNodes(ctx context.Context, client *http.Client, server string) (ready, total int, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/api/v1/nodes", nil)
	if err != nil {
		return 0, 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("GET /api/v1/nodes: %s: %.200s", resp.Status, body)
	}
	var list struct {
		Items []struct {
			Status struct {
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return 0, 0, fmt.Errorf("decode node list: %w", err)
	}
	for _, node := range list.Items {
		for _, cond := range node.Status.Conditions {
			if cond.Type == "Ready" && cond.Status == "True" {
				ready++
			}
		}
	}
	return ready, len(list.Items), nil
}
