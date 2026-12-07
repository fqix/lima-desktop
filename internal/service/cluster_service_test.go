package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

const joinOutput = "kubeadm join 192.168.104.3:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:feed\n"

// lifecycleCalls returns the calls the fake limactl received, without the queries (list,
// reading the template).
func lifecycleCalls(fake *limatest.Fake) []string {
	var calls []string
	for _, call := range fake.Calls() {
		if strings.Contains(call, " list ") || strings.Contains(call, " template copy ") {
			continue
		}
		calls = append(calls, strings.TrimPrefix(call, "--tty=false "))
	}
	return calls
}

// newTestClusters returns a cluster service connected to the fake limactl, with its data in a
// temporary directory.
func newTestClusters(t *testing.T) (*ClusterService, *InstanceService, *limatest.Fake, *recorder) {
	t.Helper()
	inst, fake, rec := newTestService(t)
	c := NewClusterService(inst)
	c.portFree = func(int) bool { return true }
	// The list of the fake limactl is fixed, and tests put the instances to be created into it in
	// advance so that the existence check before start passes. The "node names must not be taken"
	// check is therefore off by default; the tests that are about it turn it on with
	// c.takenInstance.
	c.taken = func(context.Context, []string) (string, error) { return "", nil }
	c.init(context.Background(), t.TempDir())
	t.Cleanup(func() { _ = c.ServiceShutdown() })
	return c, inst, fake, rec
}

// waitIdle waits for the background operation of a cluster to end.
func waitIdle(t *testing.T, c *ClusterService, name string) Cluster {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		cluster, ok := c.get(name)
		if !ok {
			return Cluster{}
		}
		if cluster.Phase == "" {
			return cluster
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("cluster %s did not become idle", name)
	return Cluster{}
}

func listJSON(names ...string) string {
	var b strings.Builder
	for _, name := range names {
		b.WriteString(`{"name":"` + name + `","hostname":"lima-` + name + `","status":"Running","dir":"/tmp/` + name + `"}` + "\n")
	}
	return b.String()
}

func TestCreateClusterRunsKubeadmFlow(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	// The list of the fake limactl contains these instances from the start, so that the existence
	// check before start passes.
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2"))
	fake.SetStdout(joinOutput)

	err := c.Create(ClusterOptions{
		Name: "dev", Workers: 2, Release: "v1.35",
		ControlPlane: NodeSize{CPUs: 2, MemoryGiB: 4, DiskGiB: 40},
		Worker:       NodeSize{CPUs: 1, MemoryGiB: 2, DiskGiB: 20},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster := waitIdle(t, c, "dev")

	if cluster.Error != "" || cluster.Incomplete {
		t.Fatalf("cluster not healthy: %+v", cluster)
	}
	if cluster.ControlPlane != "dev-cp" || cluster.APIPort != apiPortBase {
		t.Errorf("cluster = %+v", cluster)
	}
	workers := append([]string{}, cluster.Workers...)
	sort.Strings(workers)
	if !reflect.DeepEqual(workers, []string{"dev-worker-1", "dev-worker-2"}) {
		t.Errorf("workers = %q", cluster.Workers)
	}

	lifecycle := lifecycleCalls(fake)
	// Required order: control plane created and started -> join token fetched -> workers (in
	// parallel with each other, in any order).
	wantPrefix := []string{
		`create --name=dev-cp --cpus=2 --memory=4 --disk=40 --network=lima:user-v2 --set=.portForwards += [{"guestPort": 6443, "hostPort": 16443}] --param=release=v1.35 template:k8s`,
		"start --timeout=30m0s dev-cp",
		"shell dev-cp sudo kubeadm token create --print-join-command",
	}
	if len(lifecycle) != 7 || !reflect.DeepEqual(lifecycle[:3], wantPrefix) {
		t.Fatalf("calls =\n%s", strings.Join(lifecycle, "\n"))
	}
	rest := append([]string{}, lifecycle[3:]...)
	sort.Strings(rest)
	wantRest := []string{
		"create --name=dev-worker-1 --cpus=1 --memory=2 --disk=20 --network=lima:user-v2 --param=discoveryTokenCaCertHash=sha256:feed --param=release=v1.35 --param=token=abcdef.0123456789abcdef --param=url=https://192.168.104.3:6443 template:k8s",
		"create --name=dev-worker-2 --cpus=1 --memory=2 --disk=20 --network=lima:user-v2 --param=discoveryTokenCaCertHash=sha256:feed --param=release=v1.35 --param=token=abcdef.0123456789abcdef --param=url=https://192.168.104.3:6443 template:k8s",
		"start --timeout=30m0s dev-worker-1",
		"start --timeout=30m0s dev-worker-2",
	}
	if !reflect.DeepEqual(rest, wantRest) {
		t.Errorf("worker calls =\n%s", strings.Join(rest, "\n"))
	}

	if len(rec.named(eventClustersChanged)) == 0 {
		t.Error("no clusters:changed event was emitted")
	}

	// Only the persistent fields are written to the file, and reading it back restores them.
	reloaded := NewClusterService(c.inst)
	reloaded.init(context.Background(), filepath.Dir(c.path))
	defer reloaded.ServiceShutdown()
	got := reloaded.List()
	if len(got) != 1 || got[0].Name != "dev" || got[0].APIPort != apiPortBase || len(got[0].Workers) != 2 || got[0].Phase != "" {
		t.Errorf("reloaded clusters = %+v", got)
	}
}

// When creating the control plane fails the reason has to be recorded, and the "creation
// incomplete" mark kept, so that the user can clean up.
func TestCreateClusterFailureIsRecorded(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.FailOn("create", "FATA[0000] failed to download the image\n")

	if err := c.Create(ClusterOptions{Name: "dev"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if !cluster.Incomplete || !strings.Contains(cluster.Error, "failed to download the image") {
		t.Errorf("cluster = %+v", cluster)
	}
	for _, call := range fake.Calls() {
		if strings.Contains(call, " shell ") || strings.Contains(call, "worker") {
			t.Errorf("flow continued after the control plane failed: %q", call)
		}
	}
}

func TestCreateClusterValidation(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	bad := map[string]ClusterOptions{
		"invalid name":     {Name: "-x"},
		"name too long":    {Name: strings.Repeat("a", maxClusterNameLength+1)},
		"too many workers": {Name: "a", Workers: maxWorkers + 1},
		"negative workers": {Name: "a", Workers: -1},
		"bad release":      {Name: "a", Release: "latest"},
		"privileged port":  {Name: "a", APIPort: 80},
		"negative size":    {Name: "a", Worker: NodeSize{CPUs: -1}},
	}
	for name, opts := range bad {
		if err := c.Create(opts); err == nil {
			t.Errorf("%s: Create accepted %+v", name, opts)
		}
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("limactl was invoked: %q", calls)
	}
	if len(c.List()) != 0 {
		t.Errorf("clusters were recorded: %+v", c.List())
	}
}

func TestAPIPortAllocation(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("a-cp", "b-cp"))
	// 16443 is taken by another program, 16444 is free.
	c.portFree = func(port int) bool { return port != apiPortBase }

	if got := c.SuggestAPIPort(); got != apiPortBase+1 {
		t.Errorf("SuggestAPIPort = %d, want %d", got, apiPortBase+1)
	}
	if err := c.Create(ClusterOptions{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	first := waitIdle(t, c, "a")
	if first.APIPort != apiPortBase+1 {
		t.Errorf("first cluster port = %d", first.APIPort)
	}

	// The second cluster avoids the port of the first one automatically.
	if err := c.Create(ClusterOptions{Name: "b"}); err != nil {
		t.Fatal(err)
	}
	if second := waitIdle(t, c, "b"); second.APIPort != apiPortBase+2 {
		t.Errorf("second cluster port = %d", second.APIPort)
	}

	// A port given by hand is refused both when it collides with an existing cluster and when it
	// is in use.
	if err := c.Create(ClusterOptions{Name: "c", APIPort: apiPortBase + 1}); err == nil || !strings.Contains(err.Error(), `cluster "a"`) {
		t.Errorf("port clash with another cluster: %v", err)
	}
	if err := c.Create(ClusterOptions{Name: "c", APIPort: apiPortBase}); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("port in use on the machine: %v", err)
	}
	if err := c.Create(ClusterOptions{Name: "a"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("duplicate cluster name: %v", err)
	}
}

// A cluster deletes the instances under its names outright, so an existing instance that it
// did not create must not be registered as a node.
func TestClusterNeverAdoptsExistingInstances(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	c.taken = c.takenInstance
	fake.SetStdout(joinOutput)

	// Creating: a taken name, of the control plane or of any worker, is refused, and no cluster
	// record is left behind.
	for _, occupied := range []string{"dev-cp", "dev-worker-2"} {
		fake.SetList(listJSON(occupied))
		err := c.Create(ClusterOptions{Name: "dev", Workers: 2})
		if err == nil || !strings.Contains(err.Error(), occupied) {
			t.Errorf("Create with %s taken = %v, want an error naming it", occupied, err)
		}
	}
	if len(c.List()) != 0 {
		t.Fatalf("a cluster was recorded: %+v", c.List())
	}

	// Adding nodes: when another instance has the name with the next number it has to fail, and
	// that instance must not be registered in the cluster.
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}, APIPort: 16443})
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2"))
	if err := c.AddWorkers("dev", 1); err != nil {
		t.Fatalf("AddWorkers: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if !strings.Contains(cluster.Error, `"dev-worker-2" already exists`) {
		t.Errorf("error = %q, want it to name the occupied instance", cluster.Error)
	}
	if !reflect.DeepEqual(cluster.Workers, []string{"dev-worker-1"}) {
		t.Errorf("workers = %q, the occupied instance must not be adopted", cluster.Workers)
	}
	for _, call := range lifecycleCalls(fake) {
		if strings.HasPrefix(call, "create ") || strings.HasPrefix(call, "delete ") {
			t.Errorf("unexpected call: %s", call)
		}
	}
}

// A cluster records its nodes by name, so the nodes of a cluster cannot be renamed on the
// instances page; instances outside a cluster are not affected.
func TestRenameRejectsClusterNodes(t *testing.T) {
	c, inst, fake, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}, APIPort: 16443})
	ctx := context.Background()

	for _, node := range []string{"dev-cp", "dev-worker-1"} {
		err := inst.Rename(ctx, node, "renamed")
		if err == nil || !strings.Contains(err.Error(), `cluster "dev"`) {
			t.Errorf("Rename(%s) = %v, want an error naming the cluster", node, err)
		}
	}
	if calls := lifecycleCalls(fake); len(calls) != 0 {
		t.Fatalf("limactl was invoked: %q", calls)
	}

	if err := inst.Rename(ctx, "standalone", "renamed"); err != nil {
		t.Fatalf("Rename of an unrelated instance: %v", err)
	}
	if calls := lifecycleCalls(fake); !reflect.DeepEqual(calls, []string{"rename standalone renamed"}) {
		t.Errorf("calls = %q", calls)
	}

	// Another instance cannot take the name of a cluster node either: dev-worker-2 is registered
	// in the cluster but its VM is gone. If another instance got that name, the cluster would take
	// it for its own node and delete it together with the cluster.
	c.update("dev", func(cl *Cluster) { cl.Workers = append(cl.Workers, "dev-worker-2") })
	before := len(lifecycleCalls(fake))
	taking := map[string]error{
		"rename": inst.Rename(ctx, "standalone", "dev-worker-2"),
		"clone":  inst.Clone(ctx, "standalone", "dev-worker-2"),
		"create": inst.Create(ctx, lima.CreateOptions{Name: "dev-worker-2", Template: "default"}, false),
	}
	for action, err := range taking {
		if err == nil || !strings.Contains(err.Error(), `cluster "dev"`) {
			t.Errorf("%s to a cluster node name = %v, want an error naming the cluster", action, err)
		}
	}
	if calls := lifecycleCalls(fake); len(calls) != before {
		t.Errorf("limactl was invoked: %q", calls[before:])
	}

	// Once only the cluster record is removed, the former nodes are ordinary instances and their
	// names are no longer reserved.
	if err := c.Forget("dev"); err != nil {
		t.Fatal(err)
	}
	if err := inst.Rename(ctx, "dev-worker-1", "freed"); err != nil {
		t.Errorf("Rename after Forget: %v", err)
	}
	if err := inst.Rename(ctx, "standalone", "dev-worker-2"); err != nil {
		t.Errorf("Rename to a released name: %v", err)
	}
}

// The text of the steps is in the message tables of the frontend (k8s.step). This makes sure
// every step ID of the backend has a branch in both the Chinese and the English table;
// otherwise the UI would show the bare ID.
func TestStepCodesHaveMessages(t *testing.T) {
	source, err := os.ReadFile("cluster_service.go")
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`(?m)^\tstep[A-Za-z]+\s*=\s*"([a-z-]+)"`).FindAllStringSubmatch(string(source), -1)
	if len(matches) < 10 {
		t.Fatalf("found only %d step constants; has their declaration changed?", len(matches))
	}
	for _, file := range []string{"zh.tsx", "en.tsx"} {
		table, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "i18n", file))
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range matches {
			if !strings.Contains(string(table), "case '"+match[1]+"':") {
				t.Errorf("%s has no message for step %q", file, match[1])
			}
		}
	}
}

func TestNextWorkerNames(t *testing.T) {
	tests := []struct {
		existing []string
		count    int
		want     []string
	}{
		{nil, 2, []string{"dev-worker-1", "dev-worker-2"}},
		// Numbers continue after the highest one and do not fill gaps left by deleted nodes, so that a
		// new node never gets the name of one that was just deleted.
		{[]string{"dev-worker-1", "dev-worker-4"}, 2, []string{"dev-worker-5", "dev-worker-6"}},
		{[]string{"something-else"}, 1, []string{"dev-worker-1"}},
	}
	for _, tt := range tests {
		if got := nextWorkerNames("dev", tt.existing, tt.count); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("nextWorkerNames(%q, %d) = %q, want %q", tt.existing, tt.count, got, tt.want)
		}
	}
}

// seedCluster puts a finished cluster in place directly.
func seedCluster(t *testing.T, c *ClusterService, cluster Cluster) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	copied := cluster
	c.clusters[cluster.Name] = &copied
	if err := c.saveLocked(); err != nil {
		t.Fatal(err)
	}
}

func TestAddAndRemoveWorkers(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}, APIPort: 16443, WorkerSize: NodeSize{CPUs: 2}})
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2"))
	fake.SetStdout(joinOutput)

	if err := c.AddWorkers("dev", 1); err != nil {
		t.Fatalf("AddWorkers: %v", err)
	}
	// While one operation has not ended, no other can start on the same cluster.
	if err := c.Stop("dev"); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("Stop while scaling = %v, want busy error", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || !reflect.DeepEqual(cluster.Workers, []string{"dev-worker-1", "dev-worker-2"}) {
		t.Fatalf("after AddWorkers: %+v", cluster)
	}

	if err := c.RemoveWorker("dev", "dev-cp"); err == nil {
		t.Error("RemoveWorker accepted the control plane")
	}
	if err := c.RemoveWorker("dev", "dev-worker-1"); err != nil {
		t.Fatalf("RemoveWorker: %v", err)
	}
	cluster = waitIdle(t, c, "dev")
	if cluster.Error != "" || !reflect.DeepEqual(cluster.Workers, []string{"dev-worker-2"}) {
		t.Fatalf("after RemoveWorker: %+v", cluster)
	}

	var calls []string
	for _, call := range fake.Calls() {
		if strings.Contains(call, "delete") {
			calls = append(calls, strings.TrimPrefix(call, "--tty=false "))
		}
	}
	want := []string{
		// The node name is the hostname from the instance list.
		"shell dev-cp sudo kubectl --kubeconfig=/etc/kubernetes/admin.conf delete node lima-dev-worker-1 --ignore-not-found",
		"delete --force dev-worker-1",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("removal calls = %q, want %q", calls, want)
	}
}

func TestDeleteClusterRemovesInstancesAndRecord(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1", "gone-already"}, APIPort: 16443})
	// gone-already is not in the instance list (it was deleted some other way), so no delete
	// should be run for it.
	fake.SetList(listJSON("dev-cp", "dev-worker-1"))

	if err := c.Delete("dev"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	waitIdle(t, c, "dev")
	if len(c.List()) != 0 {
		t.Errorf("cluster record still present: %+v", c.List())
	}

	var deleted []string
	for _, call := range fake.Calls() {
		if strings.Contains(call, " delete ") {
			deleted = append(deleted, strings.TrimPrefix(call, "--tty=false delete --force "))
		}
	}
	sort.Strings(deleted)
	if !reflect.DeepEqual(deleted, []string{"dev-cp", "dev-worker-1"}) {
		t.Errorf("deleted = %q", deleted)
	}

	data, err := os.ReadFile(c.path)
	if err != nil || strings.TrimSpace(string(data)) != "[]" {
		t.Errorf("clusters file = %q, %v", data, err)
	}
}

func TestForgetKeepsInstances(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{}})

	if err := c.Forget("dev"); err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if len(c.List()) != 0 || len(fake.Calls()) != 0 {
		t.Errorf("Forget touched instances or left the record: %+v, %q", c.List(), fake.Calls())
	}
	if err := c.Forget("dev"); err == nil {
		t.Error("Forget succeeded for an unknown cluster")
	}
}

func TestStartAndStopOrder(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}})

	// Everything is running: a stop takes the workers first, then the control plane.
	fake.SetList(listJSON("dev-cp", "dev-worker-1"))
	if err := c.Stop("dev"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, c, "dev")
	var stops []string
	for _, call := range fake.Calls() {
		if strings.Contains(call, " stop ") {
			stops = append(stops, strings.TrimPrefix(call, "--tty=false stop "))
		}
	}
	if !reflect.DeepEqual(stops, []string{"dev-worker-1", "dev-cp"}) {
		t.Errorf("stop order = %q", stops)
	}

	// Nodes that are already running do not need to be started again.
	if err := c.Start("dev"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, c, "dev")
	for _, call := range fake.Calls() {
		if strings.Contains(call, " start ") {
			t.Errorf("start was invoked for a running node: %q", call)
		}
	}
}

func TestKubeconfigIsRewrittenAndPrivate(t *testing.T) {
	c, inst, _, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{}, APIPort: 26443})

	// A clear error is given while the control plane has not copied the kubeconfig out yet.
	dir := t.TempDir()
	inst.rememberDir("dev-cp", dir)
	if _, err := c.Kubeconfig(context.Background(), "dev"); err == nil || !strings.Contains(err.Error(), "must be running") {
		t.Errorf("Kubeconfig without a source file = %v", err)
	}

	source := lima.KubeconfigPath(dir)
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("    server: https://127.0.0.1:6443\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := c.Kubeconfig(context.Background(), "dev")
	if err != nil {
		t.Fatalf("Kubeconfig: %v", err)
	}
	const want = "    server: https://127.0.0.1:26443\n"
	data, err := os.ReadFile(got.Path)
	if err != nil || string(data) != want || got.Content != want {
		t.Errorf("exported kubeconfig = %q / %q, %v", data, got.Content, err)
	}
	if got.Server != "https://127.0.0.1:26443" {
		t.Errorf("server = %q", got.Server)
	}
	// It holds administrator credentials, so only the current user may read and write it.
	if info, err := os.Stat(got.Path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("kubeconfig mode = %v, %v", info.Mode().Perm(), err)
	}
}

// Even when runtime state or invalid names have found their way into the configuration file,
// they must not be taken into memory.
func TestLoadIgnoresRuntimeStateAndBadEntries(t *testing.T) {
	dir := t.TempDir()
	stored := []Cluster{
		{Name: "ok", ControlPlane: "ok-cp", Phase: phaseCreating, Step: "x", Error: "old"},
		{Name: "--evil", ControlPlane: "x"},
	}
	data, _ := json.Marshal(stored)
	if err := os.WriteFile(filepath.Join(dir, "clusters.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	inst, _, _ := newTestService(t)
	c := NewClusterService(inst)
	c.init(context.Background(), dir)
	defer c.ServiceShutdown()

	got := c.List()
	if len(got) != 1 || got[0].Name != "ok" || got[0].Phase != "" || got[0].Error != "" || got[0].Workers == nil {
		t.Errorf("loaded clusters = %+v", got)
	}

	// A damaged file does not crash the app; it counts as no clusters.
	if err := os.WriteFile(filepath.Join(dir, "clusters.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := NewClusterService(inst)
	broken.init(context.Background(), dir)
	defer broken.ServiceShutdown()
	if len(broken.List()) != 0 {
		t.Errorf("clusters from a broken file: %+v", broken.List())
	}
}

func TestTerminalSession(t *testing.T) {
	s, _, rec := newTestService(t)

	id, err := s.TerminalOpen("dev", 80, 24)
	if err != nil {
		t.Fatalf("TerminalOpen: %v", err)
	}
	output := func() string {
		var b strings.Builder
		for _, e := range rec.named(eventTerminalData) {
			data := e.data.(TerminalData)
			if data.ID != id {
				t.Errorf("data for unexpected session %q", data.ID)
			}
			raw, err := base64.StdEncoding.DecodeString(data.Data)
			if err != nil {
				t.Errorf("data is not base64: %v", err)
			}
			b.Write(raw)
		}
		return b.String()
	}

	rec.waitFor(t, "shell banner", func() bool { return strings.Contains(output(), "fake shell for dev") })

	if err := s.TerminalResize(id, 120, 40); err != nil {
		t.Errorf("TerminalResize: %v", err)
	}
	if err := s.TerminalResize(id, 0, 40); err == nil {
		t.Error("TerminalResize accepted a zero width")
	}
	if err := s.TerminalWrite(id, "hello\n"); err != nil {
		t.Fatalf("TerminalWrite: %v", err)
	}
	rec.waitFor(t, "echoed input", func() bool { return strings.Contains(output(), "got:hello") })

	// When the shell exits by itself the exit event is sent and the session is cleaned up.
	if err := s.TerminalWrite(id, "exit\n"); err != nil {
		t.Fatalf("TerminalWrite: %v", err)
	}
	rec.waitFor(t, "exit event", func() bool { return len(rec.named(eventTerminalExit)) == 1 })
	if exit := rec.named(eventTerminalExit)[0].data.(TerminalExit); exit.ID != id || exit.Error != "" {
		t.Errorf("exit = %+v", exit)
	}
	if err := s.TerminalWrite(id, "x"); err == nil {
		t.Error("TerminalWrite succeeded on a closed session")
	}
}

func TestTerminalCloseAndShutdown(t *testing.T) {
	s, _, rec := newTestService(t)

	first, err := s.TerminalOpen("dev", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TerminalOpen("dev", 80, 24); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TerminalOpen("--help", 80, 24); err == nil {
		t.Error("TerminalOpen accepted an invalid instance name")
	}
	if _, err := s.TerminalOpen("dev", 5000, 24); err == nil {
		t.Error("TerminalOpen accepted an absurd size")
	}

	// Close one of them explicitly; closing a session that does not exist is not an error.
	if err := s.TerminalClose(first); err != nil {
		t.Errorf("TerminalClose: %v", err)
	}
	if err := s.TerminalClose("nope"); err != nil {
		t.Errorf("TerminalClose(unknown) = %v", err)
	}
	rec.waitFor(t, "first session exit", func() bool { return len(rec.named(eventTerminalExit)) >= 1 })

	// The remaining sessions have to end when the app quits; no orphan processes may be left.
	if err := s.ServiceShutdown(); err != nil {
		t.Errorf("ServiceShutdown: %v", err)
	}
	s.terms.mu.Lock()
	remaining := len(s.terms.sessions)
	s.terms.mu.Unlock()
	if remaining != 0 {
		t.Errorf("%d terminal sessions left after shutdown", remaining)
	}
}

func TestDetailAndLogsThroughService(t *testing.T) {
	s, fake, _ := newTestService(t)
	dir := t.TempDir()
	fake.SetList(`{"name":"dev","status":"Running","dir":"` + dir + `"}` + "\n")
	if err := os.WriteFile(filepath.Join(dir, "ha.stderr.log"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lima.yaml"), []byte("cpus: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	detail, err := s.Detail(ctx, "dev")
	if err != nil || detail.Name != "dev" || detail.Dir != dir {
		t.Fatalf("Detail = %+v, %v", detail, err)
	}
	before := len(fake.Calls())

	logs, err := s.Logs(ctx, "dev")
	if err != nil || len(logs) != 1 || logs[0].Name != "ha.stderr.log" {
		t.Errorf("Logs = %+v, %v", logs, err)
	}
	chunk, err := s.ReadLog(ctx, "dev", "ha.stderr.log", -1)
	if err != nil || chunk.Data != "one\ntwo\n" {
		t.Errorf("ReadLog = %+v, %v", chunk, err)
	}
	config, err := s.Config(ctx, "dev")
	if err != nil || config != "cpus: 2\n" {
		t.Errorf("Config = %q, %v", config, err)
	}
	// The instance directory is cached, so reading logs and the configuration should not call
	// limactl again.
	if after := len(fake.Calls()); after != before {
		t.Errorf("limactl was invoked %d more times for cached lookups", after-before)
	}

	if _, err := s.ReadLog(ctx, "dev", "../lima.yaml", -1); err == nil {
		t.Error("ReadLog accepted a path traversal")
	}
	if _, err := s.Logs(ctx, "--bad"); err == nil {
		t.Error("Logs accepted an invalid instance name")
	}
}

// The fake limactl returns the same output for every command, so the template excerpt and the
// join command are both in here; each side takes what it needs.
const templateAndJoin = `provision:
- mode: system
  script: |
    #!/bin/bash
    kubeadm init
    {{if eq .Param.flannelVersion "latest" }}
    kubectl apply -f https://github.com/flannel-io/flannel/releases/latest/download/kube-flannel.yml
    {{else}}
    kubectl apply -f https://github.com/flannel-io/flannel/releases/download/{{.Param.flannelVersion}}/kube-flannel.yml
    {{end}}
param:
  release: "v1.37"
  flannelVersion: "v0.28.9"
# ` + joinOutput

func TestCreateClusterWithSelectedComponents(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("dev-cp", "dev-worker-1"))
	fake.SetStdout(templateAndJoin)

	err := c.Create(ClusterOptions{
		Name: "dev", Workers: 1,
		Components: lima.ClusterComponents{
			CNI:     lima.ComponentChoice{ID: "calico"},
			CSI:     lima.ComponentChoice{ID: "local-path"},
			Ingress: lima.ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/ingress.yaml"}},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete {
		t.Fatalf("cluster not healthy: %+v", cluster)
	}

	// What gets recorded is the choice with the default versions filled in.
	want := lima.ClusterComponents{
		CNI:     lima.ComponentChoice{ID: "calico", Version: "v3.33.1"},
		CSI:     lima.ComponentChoice{ID: "local-path", Version: "v0.0.38", DataDir: lima.LocalPathDefaultDir},
		Ingress: lima.ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/ingress.yaml"}},
	}
	if !reflect.DeepEqual(cluster.Components, want) {
		t.Errorf("components = %+v, want %+v", cluster.Components, want)
	}

	calls := lifecycleCalls(fake)
	wantCalls := []string{
		// With another CNI the control plane uses the changed template (through standard input), not
		// template:k8s.
		`create --name=dev-cp --network=lima:user-v2 --set=.portForwards += [{"guestPort": 6443, "hostPort": 16443}] -`,
		"start --timeout=30m0s dev-cp",
		// The install script runs once for CSI and once for Ingress, before the workers join.
		"shell dev-cp sudo bash -s",
		"shell dev-cp sudo bash -s",
		"shell dev-cp sudo kubeadm token create --print-join-command",
		// Workers need no CNI install steps and still use the stock template.
		"create --name=dev-worker-1 --network=lima:user-v2 --param=discoveryTokenCaCertHash=sha256:feed --param=token=abcdef.0123456789abcdef --param=url=https://192.168.104.3:6443 template:k8s",
		"start --timeout=30m0s dev-worker-1",
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(calls, "\n"), strings.Join(wantCalls, "\n"))
	}
}

func TestCreateClusterRejectsBadComponents(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetStdout(templateAndJoin)

	for name, components := range map[string]lima.ClusterComponents{
		"unknown cni":      {CNI: lima.ComponentChoice{ID: "weave"}},
		"script injection": {CSI: lima.ComponentChoice{ID: "custom", Manifests: []string{"https://x.example/a.yaml'; rm -rf / #"}}},
	} {
		if err := c.Create(ClusterOptions{Name: "dev", Components: components}); err == nil {
			t.Errorf("%s: Create accepted %+v", name, components)
		}
	}
	if calls := lifecycleCalls(fake); len(calls) != 0 {
		t.Errorf("limactl was invoked: %q", calls)
	}
	if len(c.List()) != 0 {
		t.Errorf("clusters were recorded: %+v", c.List())
	}
}

// When the flannel part of the template is not recognised, a request for another CNI has to be
// refused before anything is created.
func TestCreateClusterNeedsPatchableTemplateForOtherCNI(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetStdout("provision: []\n")

	err := c.Create(ClusterOptions{Name: "dev", Components: lima.ClusterComponents{CNI: lima.ComponentChoice{ID: "cilium"}}})
	if err == nil || !strings.Contains(err.Error(), "cannot be replaced") {
		t.Errorf("Create = %v", err)
	}
	if calls := lifecycleCalls(fake); len(calls) != 0 {
		t.Errorf("limactl was invoked: %q", calls)
	}

	// flannel needs no change to the template, so creating still works.
	fake.SetList(listJSON("ok-cp"))
	if err := c.Create(ClusterOptions{Name: "ok"}); err != nil {
		t.Errorf("flannel cluster: %v", err)
	}
	waitIdle(t, c, "ok")
}

func TestComponentsCatalogUsesTemplateFlannelVersion(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetStdout(templateAndJoin)
	catalog, err := c.Components(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.CNI) == 0 || catalog.CNI[0].ID != "flannel" || catalog.CNI[0].DefaultVersion != "v0.28.9" {
		t.Errorf("CNI catalog = %+v", catalog.CNI)
	}
	// The first option of CSI and of Ingress is "none".
	if catalog.CSI[0].ID != "none" || catalog.Ingress[0].ID != "none" {
		t.Errorf("optional components should start with none: %+v / %+v", catalog.CSI[0], catalog.Ingress[0])
	}
}

func TestPreviewTemplates(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetStdout(templateAndJoin)
	ctx := context.Background()

	// flannel: both kinds of nodes use the template that ships with Lima.
	flannel, err := c.PreviewTemplates(ctx, lima.ClusterComponents{}, lima.ImageMirrors{})
	if err != nil || flannel.ControlPlane != templateAndJoin || flannel.Worker != templateAndJoin {
		t.Errorf("flannel preview differs from the stock template (err %v)", err)
	}

	// With calico: the control plane template has the calico install steps; the workers are
	// unchanged.
	calico, err := c.PreviewTemplates(ctx, lima.ClusterComponents{CNI: lima.ComponentChoice{ID: "calico"}}, lima.ImageMirrors{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(calico.ControlPlane, "projectcalico/calico/v3.33.1/manifests/calico.yaml") || strings.Contains(calico.ControlPlane, "flannel") {
		t.Errorf("control plane template was not patched:\n%s", calico.ControlPlane)
	}
	if calico.Worker != templateAndJoin {
		t.Error("worker template should stay stock")
	}

	if _, err := c.PreviewTemplates(ctx, lima.ClusterComponents{CNI: lima.ComponentChoice{ID: "weave"}}, lima.ImageMirrors{}); err == nil {
		t.Error("PreviewTemplates accepted an unknown CNI")
	}
}

// A template edited by the user is used for creating as it is, and the worker template is used
// again when nodes are added later.
func TestCreateClusterWithEditedTemplates(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2"))
	fake.SetStdout(templateAndJoin)

	// The edited control plane template no longer refers to the release param, so release should
	// not be passed to limactl as a param any more.
	const editedControlPlane = "provision:\n- mode: system\n  script: echo edited-control-plane\n"
	const editedWorker = "provision:\n- mode: system\n  script: echo {{.Param.url}} {{.Param.token}} {{.Param.discoveryTokenCaCertHash}}\n"
	err := c.Create(ClusterOptions{
		Name: "dev", Workers: 1, Release: "v1.36",
		ControlPlaneYAML: editedControlPlane, WorkerYAML: editedWorker,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.WorkerTemplate != editedWorker {
		t.Fatalf("cluster = %+v", cluster)
	}

	if err := c.AddWorkers("dev", 1); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, c, "dev")

	var creates []string
	for _, call := range lifecycleCalls(fake) {
		if strings.HasPrefix(call, "create ") {
			creates = append(creates, call)
		}
	}
	const joinParams = "--param=discoveryTokenCaCertHash=sha256:feed --param=token=abcdef.0123456789abcdef --param=url=https://192.168.104.3:6443"
	want := []string{
		`create --name=dev-cp --network=lima:user-v2 --set=.portForwards += [{"guestPort": 6443, "hostPort": 16443}] -`,
		"create --name=dev-worker-1 --network=lima:user-v2 " + joinParams + " -",
		"create --name=dev-worker-2 --network=lima:user-v2 " + joinParams + " -",
	}
	if !reflect.DeepEqual(creates, want) {
		t.Errorf("creates =\n%s\nwant\n%s", strings.Join(creates, "\n"), strings.Join(want, "\n"))
	}

	huge := strings.Repeat("#", maxTemplateBytes+1)
	if err := c.Create(ClusterOptions{Name: "big", ControlPlaneYAML: huge}); err == nil {
		t.Error("Create accepted an oversized template")
	}
}

// A template excerpt with the complete kubeadm and containerd parts, which has every place the
// image mirrors rewrite; the join command is appended for the fake limactl to reuse.
const mirrorTemplateAndJoin = `provision:
- mode: system
  script: |
    #!/bin/bash
    cat <<EOF >/etc/containerd/conf.d/k8s.toml
        sandbox_image = "$(kubeadm config images list | grep pause | sort -r | head -n1)"
    {{- if .Param.mirror }}
        [plugins."io.containerd.grpc.v1.cri".registry]
          config_path = "/etc/containerd/certs.d"
    {{- end}}
    EOF
    systemctl restart containerd
- mode: system
  script: |
    #!/bin/bash
    kubeadm config images pull --kubernetes-version="${VERSION}"
    cat <<EOF >/etc/kubeadm-config.yaml
    kubernetesVersion: "${VERSION}"
    EOF
    {{if eq .Param.flannelVersion "latest" }}
    kubectl apply -f https://github.com/flannel-io/flannel/releases/latest/download/kube-flannel.yml
    {{else}}
    kubectl apply -f https://github.com/flannel-io/flannel/releases/download/{{.Param.flannelVersion}}/kube-flannel.yml
    {{end}}
    echo {{.Param.release}} {{.Param.url}} {{.Param.token}} {{.Param.discoveryTokenCaCertHash}} {{.Param.mirror}}
param:
  release: "v1.37"
  flannelVersion: "v0.28.9"
# ` + joinOutput

func TestPreviewTemplatesWithImageMirrors(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetStdout(mirrorTemplateAndJoin)
	mirrors := lima.ImageMirrors{
		Repository: "registry.cn-hangzhou.aliyuncs.com/google_containers",
		Registries: []lima.RegistryMirror{{Registry: "docker.io", Mirror: "https://mirror.example.com"}},
	}

	got, err := c.PreviewTemplates(context.Background(), lima.ClusterComponents{CNI: lima.ComponentChoice{ID: "calico"}}, mirrors)
	if err != nil {
		t.Fatal(err)
	}
	// Both kinds of nodes pull images, so both get the mirror configuration; the CNI replacement
	// is only in the control plane.
	for role, template := range map[string]string{"control plane": got.ControlPlane, "worker": got.Worker} {
		for _, want := range []string{
			"kubeadm config images pull --image-repository=registry.cn-hangzhou.aliyuncs.com/google_containers",
			`imageRepository: "registry.cn-hangzhou.aliyuncs.com/google_containers"`,
			"/etc/containerd/certs.d/docker.io/hosts.toml",
		} {
			if !strings.Contains(template, want) {
				t.Errorf("%s template is missing %q", role, want)
			}
		}
	}
	if !strings.Contains(got.ControlPlane, "projectcalico/calico") || strings.Contains(got.Worker, "projectcalico/calico") {
		t.Error("the CNI replacement should be in the control plane template only")
	}

	if _, err := c.PreviewTemplates(context.Background(), lima.ClusterComponents{}, lima.ImageMirrors{Repository: "https://bad"}); err == nil {
		t.Error("PreviewTemplates accepted an invalid repository")
	}
}

// With image mirrors, the control plane and the workers both use the rewritten templates, and
// so do nodes added later.
func TestCreateClusterWithImageMirrors(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2"))
	fake.SetStdout(mirrorTemplateAndJoin)
	mirrors := lima.ImageMirrors{Repository: "registry.example.com/k8s"}

	if err := c.Create(ClusterOptions{Name: "dev", Workers: 1, Mirrors: mirrors}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || !reflect.DeepEqual(cluster.Mirrors, mirrors) {
		t.Fatalf("cluster = %+v", cluster)
	}
	if !strings.Contains(cluster.WorkerTemplate, "--image-repository=registry.example.com/k8s") {
		t.Errorf("worker template was not recorded with the mirror settings")
	}

	if err := c.AddWorkers("dev", 1); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, c, "dev")

	var creates []string
	for _, call := range lifecycleCalls(fake) {
		if strings.HasPrefix(call, "create ") {
			creates = append(creates, call)
		}
	}
	// All three creates take the template from standard input (they end in -), not template:k8s.
	if len(creates) != 3 {
		t.Fatalf("creates = %q", creates)
	}
	for _, call := range creates {
		if !strings.HasSuffix(call, " -") {
			t.Errorf("node was not created from the patched template: %q", call)
		}
	}

	// Invalid mirror settings are refused before anything is created.
	bad := lima.ImageMirrors{Registries: []lima.RegistryMirror{{Registry: "docker.io", Mirror: "ftp://x"}}}
	if err := c.Create(ClusterOptions{Name: "bad", Mirrors: bad}); err == nil {
		t.Error("Create accepted an invalid mirror URL")
	}
}

// With the default flannel plus image mirrors, the control plane uses the rewritten template
// and the flannel version can still be overridden through the param.
func TestCreateClusterMirrorsKeepFlannelVersionOverride(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("dev-cp"))
	fake.SetStdout(mirrorTemplateAndJoin)

	err := c.Create(ClusterOptions{
		Name:       "dev",
		Components: lima.ClusterComponents{CNI: lima.ComponentChoice{ID: "flannel", Version: "v0.28.11"}},
		Mirrors:    lima.ImageMirrors{Repository: "registry.example.com/k8s"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if cluster := waitIdle(t, c, "dev"); cluster.Error != "" {
		t.Fatalf("cluster error: %s", cluster.Error)
	}
	calls := lifecycleCalls(fake)
	want := `create --name=dev-cp --network=lima:user-v2 --set=.portForwards += [{"guestPort": 6443, "hostPort": 16443}] --param=flannelVersion=v0.28.11 -`
	if len(calls) == 0 || calls[0] != want {
		t.Errorf("first call = %q, want %q", calls, want)
	}
}

// deletingLimactl returns a fake limactl whose list is the content of list.json and whose
// `delete --force NAME` really removes NAME from that list. Deleting an instance whose name is
// in failAfterDelete exits with an error after the instance is gone, the way limactl does when
// stopping the network daemon fails; deleting one in refuse fails without deleting anything.
func deletingLimactl(t *testing.T, list, failAfterDelete, refuse string) (bin string, calls func() []string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
dir=$(dirname "$0")
[ "$1" = "--tty=false" ] && shift
case "$1" in
  --version) echo "limactl version 9.9.9"; exit 0 ;;
  list) cat "$dir/list.json"; exit 0 ;;
esac
echo "$*" >> "$dir/calls.log"
if [ "$1" = "delete" ]; then
  for name in "$@"; do :; done
  case " ` + refuse + ` " in *" $name "*)
    echo 'level=fatal msg="instance is protected"' >&2; exit 1 ;;
  esac
  # Workers are deleted in parallel; take turns editing the list.
  until mkdir "$dir/lock" 2>/dev/null; do sleep 0.01; done
  grep -v "\"name\":\"$name\"" "$dir/list.json" > "$dir/list.tmp"; mv "$dir/list.tmp" "$dir/list.json"
  rmdir "$dir/lock"
  case " ` + failAfterDelete + ` " in *" $name "*)
    echo 'level=fatal msg="failed to stop usernet user-v2: Get \"http://lima/services/dhcp/leases\": EOF"' >&2; exit 1 ;;
  esac
fi
`
	if err := os.WriteFile(filepath.Join(dir, "list.json"), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(dir, "limactl")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, func() []string {
		data, err := os.ReadFile(filepath.Join(dir, "calls.log"))
		if err != nil {
			return nil
		}
		return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	}
}

// limactl can report an error although it deleted the instance. The cluster is deleted all the
// same, and the control plane is deleted after the workers, never together with them.
func TestDeleteClusterToleratesErrorAfterInstanceIsGone(t *testing.T) {
	c, inst, _, _ := newTestClusters(t)
	bin, calls := deletingLimactl(t, listJSON("dev-cp", "dev-worker-1", "dev-worker-2"), "dev-cp dev-worker-2", "")
	inst.client = lima.NewClientWithBinary(bin)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1", "dev-worker-2"}, APIPort: 16443})

	if err := c.Delete("dev"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	waitIdle(t, c, "dev")
	if len(c.List()) != 0 {
		t.Errorf("cluster record still present: %+v", c.List())
	}
	var deleted []string
	for _, call := range calls() {
		if name, ok := strings.CutPrefix(call, "delete --force "); ok {
			deleted = append(deleted, name)
		}
	}
	if len(deleted) != 3 || deleted[2] != "dev-cp" {
		t.Errorf("deleted in order %q; want both workers, then dev-cp", deleted)
	}
}

// A delete that fails with the instance still there is a failure: the record stays, with the
// reason, so that the user can try again.
func TestDeleteClusterReportsInstanceThatIsStillThere(t *testing.T) {
	c, inst, _, _ := newTestClusters(t)
	bin, calls := deletingLimactl(t, listJSON("dev-cp", "dev-worker-1"), "", "dev-worker-1")
	inst.client = lima.NewClientWithBinary(bin)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}, APIPort: 16443})

	if err := c.Delete("dev"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if !strings.Contains(cluster.Error, "instance is protected") {
		t.Errorf("cluster error = %q; want the reason limactl gave", cluster.Error)
	}
	if len(c.List()) != 1 {
		t.Errorf("cluster record was removed although an instance is left: %+v", c.List())
	}
	// The control plane is deleted all the same; only the node that failed is left.
	if got := strings.Join(calls(), "\n"); !strings.Contains(got, "delete --force dev-cp") {
		t.Errorf("the control plane was not deleted after a worker failed:\n%s", got)
	}
}
