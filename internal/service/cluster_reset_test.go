package service

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
)

// indexOf returns the position of the first call that starts with prefix, or -1.
func indexOf(calls []string, prefix string) int {
	for i, call := range calls {
		if strings.HasPrefix(call, prefix) {
			return i
		}
	}
	return -1
}

func TestResetRebuildsTheClusterFromItsSettings(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	created := time.Now().Add(-48 * time.Hour)
	seedCluster(t, c, Cluster{
		Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1", "dev-worker-3"},
		APIPort: 26443, Release: "v1.35", WorkerSize: NodeSize{CPUs: 1}, CreatedAt: created,
		Components: lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path", Version: "v0.0.38"}},
		// Workers is what was asked for at creation; one worker was added and one removed since.
		Created: &CreateSettings{Workers: 1, ControlPlane: NodeSize{CPUs: 4, MemoryGiB: 8, DiskGiB: 60}, FlannelVersion: "v0.27.0"},
	})
	// The control plane copies its kubeconfig into its instance directory; the app had exported
	// the one of the old cluster.
	dir := t.TempDir()
	fake.SetList(strings.Replace(listJSON("dev-cp", "dev-worker-1", "dev-worker-3"), `"/tmp/dev-cp"`, strconv.Quote(dir), 1))
	fake.SetStdout(joinOutput)
	source := lima.KubeconfigPath(dir)
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("    server: https://127.0.0.1:6443\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(c.kubeconfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.kubeconfigPath("dev"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := c.Reset("dev"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete || cluster.Pending != nil {
		t.Fatalf("cluster after the reset: %+v", cluster)
	}
	want := CreateSettings{Workers: 2, ControlPlane: NodeSize{CPUs: 4, MemoryGiB: 8, DiskGiB: 60}, FlannelVersion: "v0.27.0"}
	if cluster.Created == nil || *cluster.Created != want {
		t.Errorf("settings after the reset = %+v, want %+v", cluster.Created, want)
	}
	workers := append([]string{}, cluster.Workers...)
	sort.Strings(workers)
	if !reflect.DeepEqual(workers, []string{"dev-worker-1", "dev-worker-3"}) {
		t.Errorf("workers = %q; the nodes keep their names", cluster.Workers)
	}
	if !cluster.CreatedAt.After(created) {
		t.Errorf("created at %v, not moved on from %v", cluster.CreatedAt, created)
	}
	// The exported kubeconfig is that of the new cluster, at the path it had.
	if data, err := os.ReadFile(c.kubeconfigPath("dev")); err != nil || string(data) != "    server: https://127.0.0.1:26443\n" {
		t.Errorf("exported kubeconfig after the reset = %q, %v", data, err)
	}

	// Everything is deleted, the control plane last, before anything is created; then the cluster
	// is built the way a creation does it.
	calls := lifecycleCalls(fake)
	deleted := append([]string{}, calls[:3]...)
	sort.Strings(deleted[:2])
	if !reflect.DeepEqual(deleted, []string{"delete --force dev-worker-1", "delete --force dev-worker-3", "delete --force dev-cp"}) {
		t.Errorf("first calls = %q; want the workers deleted, then the control plane", calls[:3])
	}
	wantControlPlane := `create --name=dev-cp --cpus=4 --memory=8 --disk=60 --network=lima:user-v2 --set=.portForwards += [{"guestPort": 6443, "hostPort": 26443}] --param=flannelVersion=v0.27.0 --param=release=v1.35 template:k8s`
	if calls[3] != wantControlPlane || calls[4] != "start --timeout=30m0s dev-cp" {
		t.Errorf("control plane calls =\n%s\n%s\nwant\n%s", calls[3], calls[4], wantControlPlane)
	}
	for _, worker := range []string{"dev-worker-1", "dev-worker-3"} {
		if at := indexOf(calls, "create --name="+worker+" --cpus=1 "); at < 5 {
			t.Errorf("%s was not created after the control plane (call %d):\n%s", worker, at, strings.Join(calls, "\n"))
		}
	}

	states := clusterStates(rec, "dev")
	wantPlan := []string{
		"delete-instances(dev-worker-1,dev-worker-3,dev-cp)", "create-control-plane(dev-cp)", "install-addon(csi)",
		"request-join-token", "join-workers(dev-worker-1,dev-worker-3)",
	}
	if got := planIDs(states[0].Plan); !reflect.DeepEqual(got, wantPlan) {
		t.Errorf("plan = %q, want %q", got, wantPlan)
	}
	if states[0].Phase != phaseResetting || !states[0].Incomplete {
		t.Errorf("while resetting: phase %q, incomplete %v", states[0].Phase, states[0].Incomplete)
	}
	wantSteps := []string{"delete-instances", "create-control-plane", "install-addon", "request-join-token", "join-workers"}
	if got := stepsSeen(states); !reflect.DeepEqual(got, wantSteps) {
		t.Errorf("steps = %q, want %q", got, wantSteps)
	}
}

// A creation that ran to the end keeps what it was created from, also across a restart of the
// app: that is what a reset builds the cluster from.
func TestCreateKeepsItsSettingsForAReset(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("dev-cp", "dev-worker-1"))
	fake.SetStdout(joinOutput)

	err := c.Create(ClusterOptions{Name: "dev", Workers: 1, ControlPlane: NodeSize{CPUs: 4, MemoryGiB: 8, DiskGiB: 60}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	want := CreateSettings{Workers: 1, ControlPlane: NodeSize{CPUs: 4, MemoryGiB: 8, DiskGiB: 60}}
	if cluster.Incomplete || cluster.Pending != nil || cluster.Created == nil || *cluster.Created != want {
		t.Fatalf("cluster after the creation: %+v (created %+v)", cluster, cluster.Created)
	}

	reloaded := NewClusterService(c.inst)
	reloaded.init(context.Background(), filepath.Dir(c.path))
	defer reloaded.ServiceShutdown()
	if got := reloaded.List(); len(got) != 1 || got[0].Created == nil || *got[0].Created != want {
		t.Errorf("reloaded cluster = %+v", got)
	}
}

// Records written before the settings were kept: the size is read from the control plane
// instance.
func TestResetWorksOutTheSettingsOfOlderRecords(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", APIPort: 26443})
	fake.SetList(`{"name":"dev-cp","hostname":"lima-dev-cp","status":"Stopped","dir":"/tmp/dev-cp","cpus":4,"memory":8589934592,"disk":64424509440}` + "\n")

	if err := c.Reset("dev"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete {
		t.Fatalf("cluster after the reset: %+v", cluster)
	}
	want := CreateSettings{ControlPlane: NodeSize{CPUs: 4, MemoryGiB: 8, DiskGiB: 60}}
	if cluster.Created == nil || *cluster.Created != want {
		t.Errorf("settings = %+v, want %+v", cluster.Created, want)
	}
	calls := lifecycleCalls(fake)
	if at := indexOf(calls, "create --name=dev-cp --cpus=4 --memory=8 --disk=60 "); at != 1 || calls[0] != "delete --force dev-cp" {
		t.Errorf("calls =\n%s\nwant the control plane deleted, then created with the size it had", strings.Join(calls, "\n"))
	}

	// With the instance gone as well there is nothing to go by, and nothing is touched.
	seedCluster(t, c, Cluster{Name: "lost", ControlPlane: "lost-cp", Workers: []string{"lost-worker-1"}, APIPort: 26444})
	if err := c.Reset("lost"); err == nil || !strings.Contains(err.Error(), "settings were not recorded") {
		t.Errorf("Reset without settings or an instance = %v", err)
	}
	if got, _ := c.get("lost"); got.Incomplete || got.Pending != nil || got.Phase != "" {
		t.Errorf("cluster after a refused reset: %+v", got)
	}
}

// A reset that could not delete every instance must not be finished as if it were a creation:
// the instance that is left belongs to the old cluster. Resume runs the reset again.
func TestResumeRunsAResetAgainThatDidNotDeleteEverything(t *testing.T) {
	c, inst, _, rec := newTestClusters(t)
	bin, calls := deletingLimactl(t, listJSON("dev-cp", "dev-worker-1"), "", "dev-worker-1")
	inst.client = lima.NewClientWithBinary(bin)
	settings := CreateSettings{Workers: 1, ControlPlane: NodeSize{CPUs: 2}}
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}, APIPort: 16443, Created: &settings})

	if err := c.Reset("dev"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	failed := waitIdle(t, c, "dev")
	if !strings.Contains(failed.Error, "instance is protected") || !failed.Incomplete || failed.Pending == nil || !failed.Pending.Wipe {
		t.Fatalf("cluster after a reset that could not delete a worker: %+v (pending %+v)", failed, failed.Pending)
	}
	if failed.StepIndex != 0 || failed.Plan[0].ID != stepDeleteInstances {
		t.Errorf("failed at step %d of %q, want the deletion", failed.StepIndex, planIDs(failed.Plan))
	}
	if got := strings.Join(calls(), "\n"); strings.Contains(got, "create ") {
		t.Errorf("something was created although an instance of the old cluster is left:\n%s", got)
	}

	// The same after a restart of the app.
	reloaded := NewClusterService(c.inst)
	reloaded.init(context.Background(), filepath.Dir(c.path))
	defer reloaded.ServiceShutdown()
	if got := reloaded.List(); len(got) != 1 || !got[0].Incomplete || got[0].Pending == nil || !got[0].Pending.Wipe {
		t.Errorf("reloaded cluster = %+v", got)
	}

	before := len(clusterStates(rec, "dev"))
	if err := c.Resume("dev"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	waitIdle(t, c, "dev")
	first := clusterStates(rec, "dev")[before]
	if first.Phase != phaseResetting || first.Plan[0].ID != stepDeleteInstances {
		t.Errorf("resume began with phase %q and plan %q, want the reset again", first.Phase, planIDs(first.Plan))
	}
}

// Once the instances are gone, what is left of a reset is a creation like any other.
func TestResetThatFailsWhileCreatingIsResumed(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	seedCluster(t, c, Cluster{
		Name: "dev", ControlPlane: "dev-cp", APIPort: 16443,
		Created: &CreateSettings{ControlPlane: NodeSize{CPUs: 2}},
	})
	fake.SetList(listJSON("dev-cp"))
	fake.FailOn("create", "FATA[0000] failed to download the image\n")

	if err := c.Reset("dev"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	failed := waitIdle(t, c, "dev")
	if failed.Error == "" || !failed.Incomplete || failed.Pending == nil || failed.Pending.Wipe {
		t.Fatalf("cluster after a reset that could not create: %+v (pending %+v)", failed, failed.Pending)
	}
	if got := planIDs(failed.Plan); failed.StepIndex != 1 || got[1] != "create-control-plane(dev-cp)" {
		t.Errorf("failed at step %d of %q, want the creation of the control plane", failed.StepIndex, got)
	}

	fake.ClearFailure("create")
	before := len(clusterStates(rec, "dev"))
	if err := c.Resume("dev"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	done := waitIdle(t, c, "dev")
	if done.Error != "" || done.Incomplete || done.Created == nil || done.Created.ControlPlane.CPUs != 2 {
		t.Errorf("cluster after resuming: %+v (created %+v)", done, done.Created)
	}
	if first := clusterStates(rec, "dev")[before]; first.Phase != phaseCreating {
		t.Errorf("resume ran as %q, want an ordinary resume", first.Phase)
	}
}

// A reset that could not delete anything has changed nothing, and the record says so: the
// cluster is not turned into an unfinished reset.
func TestResetThatDeletesNothingLeavesTheClusterAsItWas(t *testing.T) {
	c, inst, _, _ := newTestClusters(t)
	bin, calls := deletingLimactl(t, listJSON("dev-cp", "dev-worker-1"), "", "dev-cp dev-worker-1")
	inst.client = lima.NewClientWithBinary(bin)
	created := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	settings := CreateSettings{Workers: 1, ControlPlane: NodeSize{CPUs: 2}}
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}, APIPort: 16443, CreatedAt: created, Created: &settings})
	if err := os.MkdirAll(c.kubeconfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.kubeconfigPath("dev"), []byte("current"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := c.Reset("dev"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if !strings.Contains(cluster.Error, "instance is protected") {
		t.Errorf("cluster error = %q; want the reason limactl gave", cluster.Error)
	}
	if cluster.Incomplete || cluster.Pending != nil || cluster.Created == nil || *cluster.Created != settings || !cluster.CreatedAt.Equal(created) {
		t.Errorf("cluster after a reset that deleted nothing: %+v (created %+v)", cluster, cluster.Created)
	}
	if data, _ := os.ReadFile(c.kubeconfigPath("dev")); string(data) != "current" {
		t.Errorf("exported kubeconfig = %q; the cluster it belongs to is still there", data)
	}
	if got := strings.Join(calls(), "\n"); strings.Contains(got, "create ") {
		t.Errorf("something was created:\n%s", got)
	}

	reloaded := NewClusterService(c.inst)
	reloaded.init(context.Background(), filepath.Dir(c.path))
	defer reloaded.ServiceShutdown()
	if got := reloaded.List(); len(got) != 1 || got[0].Incomplete || got[0].Pending != nil || got[0].Created == nil {
		t.Errorf("reloaded cluster = %+v", got)
	}
}

// A cluster whose creation never finished is reset to what was asked for, not to what there
// happened to be.
func TestResetOfAnUnfinishedCreationCreatesAllItsWorkers(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	seedCluster(t, c, Cluster{
		Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}, APIPort: 16443, Incomplete: true,
		Pending: &CreateSettings{Workers: 3, ControlPlane: NodeSize{CPUs: 2}},
	})
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2", "dev-worker-3"))
	fake.SetStdout(joinOutput)

	if err := c.Reset("dev"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete || cluster.Created == nil || cluster.Created.Workers != 3 {
		t.Fatalf("cluster after the reset: %+v (created %+v)", cluster, cluster.Created)
	}
	workers := append([]string{}, cluster.Workers...)
	sort.Strings(workers)
	if !reflect.DeepEqual(workers, []string{"dev-worker-1", "dev-worker-2", "dev-worker-3"}) {
		t.Errorf("workers = %q", cluster.Workers)
	}
	// Only what was registered is deleted; the two workers that never existed are not touched
	// before they are created.
	plan := planIDs(clusterStates(rec, "dev")[0].Plan)
	if plan[0] != "delete-instances(dev-worker-1,dev-cp)" || plan[len(plan)-1] != "join-workers(dev-worker-1,dev-worker-2,dev-worker-3)" {
		t.Errorf("plan = %q", plan)
	}
}

func TestResetRejectsUnknownAndBusyClusters(t *testing.T) {
	c, _, _, _ := newTestClusters(t)
	if err := c.Reset("nope"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("Reset of an unknown cluster = %v", err)
	}

	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Created: &CreateSettings{}, Phase: phaseStopping})
	if err := c.Reset("dev"); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("Reset of a busy cluster = %v", err)
	}
	if got, _ := c.get("dev"); got.Incomplete || got.Pending != nil || got.Created == nil {
		t.Errorf("cluster after a refused reset: %+v", got)
	}
}
