package service

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
)

// statesOf turns a list written as "instance=state" into the state table planResume takes.
func statesOf(pairs ...string) map[string]string {
	states := map[string]string{}
	for _, pair := range pairs {
		name, state, _ := strings.Cut(pair, "=")
		states[name] = state
	}
	return states
}

func TestPlanResume(t *testing.T) {
	localPath := lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path", Version: "v0.0.38"}}
	tests := []struct {
		name    string
		cluster Cluster
		states  map[string]string
		want    []string
		// The following are only checked when relevant.
		wantStart, wantJoin, wantFresh []string
	}{
		{
			// The app quit before the control plane had finished installing: the VM finished on its own,
			// and nobody installed the components.
			name:    "control plane running, storage component missing",
			cluster: Cluster{Name: "dev", ControlPlane: "dev-cp", Components: localPath},
			states:  statesOf("dev-cp=Running"),
			want:    []string{"wait-control-plane(dev-cp)", "install-addon(csi)"},
		},
		{
			name:    "control plane stopped",
			cluster: Cluster{Name: "dev", ControlPlane: "dev-cp"},
			states:  statesOf("dev-cp=Stopped"),
			want:    []string{"start-control-plane(dev-cp)"},
		},
		{
			name:    "control plane never created",
			cluster: Cluster{Name: "dev", ControlPlane: "dev-cp", Pending: &CreateSettings{}},
			states:  statesOf(),
			want:    []string{"create-control-plane(dev-cp)"},
		},
		{
			name:    "nothing left but to confirm it is up",
			cluster: Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}},
			states:  statesOf("dev-cp=Running", "dev-worker-1=Running"),
			want:    []string{"wait-control-plane(dev-cp)"},
		},
		{
			// Of the three registered workers one has no instance, one is stopped and one is running; two
			// more are still to be created.
			name: "workers in every state",
			cluster: Cluster{
				Name: "dev", ControlPlane: "dev-cp",
				Workers: []string{"dev-worker-1", "dev-worker-2", "dev-worker-3"},
				Pending: &CreateSettings{Workers: 5},
			},
			states: statesOf("dev-cp=Running", "dev-worker-2=Stopped", "dev-worker-3=Running"),
			want: []string{
				"wait-control-plane(dev-cp)",
				"start-workers(dev-worker-2)",
				"request-join-token",
				"join-workers(dev-worker-1,dev-worker-4,dev-worker-5)",
			},
			wantStart: []string{"dev-worker-2"},
			wantJoin:  []string{"dev-worker-1", "dev-worker-4", "dev-worker-5"},
			wantFresh: []string{"dev-worker-4", "dev-worker-5"},
		},
		{
			// The recorded number is lower than what exists (nodes were added by hand later): nothing is
			// deleted and nothing is added.
			name: "more workers than were asked for",
			cluster: Cluster{
				Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1", "dev-worker-2"},
				Pending: &CreateSettings{Workers: 1},
			},
			states: statesOf("dev-cp=Running", "dev-worker-1=Running", "dev-worker-2=Running"),
			want:   []string{"wait-control-plane(dev-cp)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			work, plan, err := planResume(tt.cluster, tt.states)
			if err != nil {
				t.Fatalf("planResume: %v", err)
			}
			if got := planIDs(plan); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("plan = %q, want %q", got, tt.want)
			}
			if !reflect.DeepEqual(work.startWorkers, tt.wantStart) || !reflect.DeepEqual(work.joinWorkers, tt.wantJoin) || !reflect.DeepEqual(work.freshWorkers, tt.wantFresh) {
				t.Errorf("work: start %q, join %q, fresh %q; want %q, %q, %q",
					work.startWorkers, work.joinWorkers, work.freshWorkers, tt.wantStart, tt.wantJoin, tt.wantFresh)
			}
		})
	}

	// The control plane instance does not exist and the settings of the creation were not
	// recorded: an identical one cannot be created, so the user has to recreate the cluster.
	_, _, err := planResume(Cluster{Name: "dev", ControlPlane: "dev-cp"}, statesOf())
	if err == nil || !strings.Contains(err.Error(), "create it again") {
		t.Errorf("planResume without the control plane or its settings = %v", err)
	}
}

// The most common case: the app restarted during a creation, the control plane VM finished
// installing on its own, and nobody did the remaining steps.
func TestResumeFinishesAnInterruptedCreate(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	seedCluster(t, c, Cluster{
		Name: "dev", ControlPlane: "dev-cp", Incomplete: true,
		Components: lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path", Version: "v0.0.38"}},
	})
	fake.SetList(listJSON("dev-cp"))

	if err := c.Resume("dev"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete || cluster.Pending != nil {
		t.Fatalf("cluster after resuming: %+v", cluster)
	}

	// Only two things are done: waiting for the control plane to be ready and installing the
	// storage component. No VM is recreated or restarted.
	want := []string{"shell dev-cp sudo bash -s", "shell dev-cp sudo bash -s"}
	if got := lifecycleCalls(fake); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
	if script := fake.Stdin(); !strings.Contains(script, "local-path-provisioner/v0.0.38") {
		t.Errorf("the last script was not the storage component's:\n%s", script)
	}

	states := clusterStates(rec, "dev")
	if got, wantPlan := planIDs(states[0].Plan), []string{"wait-control-plane(dev-cp)", "install-addon(csi)"}; !reflect.DeepEqual(got, wantPlan) {
		t.Errorf("plan = %q, want %q", got, wantPlan)
	}
	if states[0].Phase != phaseCreating {
		t.Errorf("phase while resuming = %q, want %q", states[0].Phase, phaseCreating)
	}

	// The completed state was written to the file.
	reloaded := NewClusterService(c.inst)
	reloaded.init(context.Background(), filepath.Dir(c.path))
	defer reloaded.ServiceShutdown()
	if got := reloaded.List(); len(got) != 1 || got[0].Incomplete || got[0].Pending != nil {
		t.Errorf("reloaded cluster = %+v", got)
	}

	if err := c.Resume("dev"); err == nil || !strings.Contains(err.Error(), "already complete") {
		t.Errorf("Resume on a complete cluster = %v", err)
	}
}

func TestResumeStartsTheControlPlaneAndAddsMissingWorkers(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{
		Name: "dev", ControlPlane: "dev-cp", Incomplete: true, Workers: []string{},
		WorkerSize: NodeSize{CPUs: 1, MemoryGiB: 2, DiskGiB: 20},
		Pending:    &CreateSettings{Workers: 1},
	})
	// The control plane was created but is not running. dev-worker-1 is in the list only to pass
	// the existence check before start.
	fake.SetList(`{"name":"dev-cp","hostname":"lima-dev-cp","status":"Stopped","dir":"/tmp/dev-cp"}` + "\n" + listJSON("dev-worker-1"))
	fake.SetStdout(joinOutput)

	if err := c.Resume("dev"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete || !reflect.DeepEqual(cluster.Workers, []string{"dev-worker-1"}) {
		t.Fatalf("cluster after resuming: %+v", cluster)
	}

	want := []string{
		"start --timeout=30m0s dev-cp",
		"shell dev-cp sudo kubeadm token create --print-join-command",
		"create --name=dev-worker-1 --cpus=1 --memory=2 --disk=20 --network=lima:user-v2 --param=discoveryTokenCaCertHash=sha256:feed --param=token=abcdef.0123456789abcdef --param=url=https://192.168.104.3:6443 template:k8s",
		"start --timeout=30m0s dev-worker-1",
	}
	if got := lifecycleCalls(fake); !reflect.DeepEqual(got, want) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// When the control plane instance was never created, it is created again from the recorded
// settings.
func TestResumeRecreatesTheControlPlaneFromItsSettings(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	cluster := Cluster{
		Name: "dev", ControlPlane: "dev-cp", Incomplete: true, APIPort: 26443, Release: "v1.35",
		Pending: &CreateSettings{
			ControlPlane:   NodeSize{CPUs: 4, MemoryGiB: 8, DiskGiB: 60},
			FlannelVersion: "v0.27.0",
		},
	}
	seedCluster(t, c, cluster)
	// planResume would see "does not exist" (covered by TestPlanResume); here the work it computes
	// is carried out directly, and the list of the fake limactl has to contain the instance so
	// that the start after the create passes the existence check.
	fake.SetList(listJSON("dev-cp"))

	if err := c.resume(context.Background(), cluster, resumeWork{createControlPlane: true}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	want := []string{
		`create --name=dev-cp --cpus=4 --memory=8 --disk=60 --network=lima:user-v2 --set=.portForwards += [{"guestPort": 6443, "hostPort": 26443}] --param=flannelVersion=v0.27.0 --param=release=v1.35 template:k8s`,
		"start --timeout=30m0s dev-cp",
	}
	if got := lifecycleCalls(fake); !reflect.DeepEqual(got, want) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got, _ := c.get("dev"); got.Incomplete || got.Pending != nil {
		t.Errorf("cluster after resuming: %+v", got)
	}
}

func TestResumeFailureLeavesTheClusterResumable(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	seedCluster(t, c, Cluster{
		Name: "dev", ControlPlane: "dev-cp", Incomplete: true,
		Components: lima.ClusterComponents{CSI: lima.ComponentChoice{ID: "local-path", Version: "v0.0.38"}},
		Pending:    &CreateSettings{Workers: 0},
	})
	fake.SetList(listJSON("dev-cp"))
	old := waitRetryInterval
	waitRetryInterval = 10 * time.Millisecond
	t.Cleanup(func() { waitRetryInterval = old })

	// The VM cannot be reached: the step that waits for the control plane keeps retrying, and the
	// connection is restored here while it does.
	fake.FailOn("shell", "ssh: connect to host 127.0.0.1 port 60022: Connection refused\n")
	if err := c.Resume("dev"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if err := c.Resume("dev"); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("second Resume while the first is running = %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(fake.Calls()) < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	fake.ClearFailure("shell")
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete {
		t.Fatalf("cluster after the connection came back: %+v", cluster)
	}

	// Installing a component fails: the cluster stays "incomplete" and the settings are kept, so
	// it can be resumed once more.
	seedCluster(t, c, Cluster{
		Name: "again", ControlPlane: "again-cp", Incomplete: true,
		Components: lima.ClusterComponents{Ingress: lima.ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/ingress.yaml"}}},
		Pending:    &CreateSettings{Workers: 2},
	})
	fake.SetList(listJSON("again-cp"))
	c.inst.client = lima.NewClientWithBinary(failingAfterWait(t))
	if err := c.Resume("again"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	failed := waitIdle(t, c, "again")
	if failed.Error == "" || !failed.Incomplete || failed.Pending == nil || failed.Pending.Workers != 2 {
		t.Errorf("cluster after a failed resume: %+v", failed)
	}
	if got := planIDs(failed.Plan); failed.StepIndex != 1 || got[1] != "install-addon(ingress)" {
		t.Errorf("failed at %q index %d, want the ingress step", got, failed.StepIndex)
	}
}

func TestResumeRejectsUnknownClusters(t *testing.T) {
	c, _, _, _ := newTestClusters(t)
	if err := c.Resume("nope"); err == nil {
		t.Error("Resume succeeded for a cluster that does not exist")
	}
}

// The settings of a create request are saved together with the "incomplete" cluster and
// cleared when the creation succeeds.
func TestCreateRecordsItsRequestUntilComplete(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.FailOn("create", "FATA[0000] failed to download the image\n")

	err := c.Create(ClusterOptions{Name: "dev", Workers: 2, ControlPlane: NodeSize{CPUs: 4, MemoryGiB: 8, DiskGiB: 60}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	failed := waitIdle(t, c, "dev")
	want := CreateSettings{Workers: 2, ControlPlane: NodeSize{CPUs: 4, MemoryGiB: 8, DiskGiB: 60}}
	if !failed.Incomplete || failed.Pending == nil || *failed.Pending != want {
		t.Fatalf("pending after a failed create = %+v, want %+v", failed.Pending, want)
	}

	// Still there after the app restarts: this is exactly what "resume" needs.
	reloaded := NewClusterService(c.inst)
	reloaded.init(context.Background(), filepath.Dir(c.path))
	defer reloaded.ServiceShutdown()
	if got := reloaded.List(); len(got) != 1 || got[0].Pending == nil || *got[0].Pending != want {
		t.Errorf("reloaded cluster = %+v", got)
	}

	fake.ClearFailure("create")
	fake.SetList(listJSON("ok-cp"))
	if err := c.Create(ClusterOptions{Name: "ok"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if done := waitIdle(t, c, "ok"); done.Incomplete || done.Pending != nil || done.Error != "" {
		t.Errorf("cluster after a successful create: %+v", done)
	}
}

// failingAfterWait returns a fake limactl whose list contains again-cp, where the first script
// run in the instance (waiting for the control plane to be ready) succeeds and every later
// script (installing components) fails.
func failingAfterWait(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
dir=$(dirname "$0")
[ "$1" = "--tty=false" ] && shift
case "$1" in
  --version) echo "limactl version 9.9.9" ;;
  list) cat "$dir/list.json" ;;
  shell)
    cat > /dev/null
    if [ -f "$dir/waited" ]; then
      echo "error: the manifest could not be applied" >&2
      exit 1
    fi
    touch "$dir/waited"
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "list.json"), []byte(listJSON("again-cp")), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "limactl")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// scriptedLimactl returns a fake limactl: list prints the content of list.json, the output of
// `shell` is decided by shellCase (branches of an sh case statement matched against the whole
// command line), and every other command does nothing. Each call is recorded in calls.log.
func scriptedLimactl(t *testing.T, list, shellCase string) (bin string, calls func() []string) {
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
case "$1" in
  shell)
    case "$*" in
` + shellCase + `
    esac
    ;;
esac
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

const stoppedWorkers = `{"name":"dev-cp","hostname":"lima-dev-cp","status":"Running","dir":"/tmp/dev-cp"}
{"name":"dev-worker-1","hostname":"lima-dev-worker-1","status":"Stopped","dir":"/tmp/dev-worker-1"}
{"name":"dev-worker-2","hostname":"lima-dev-worker-2","status":"Stopped","dir":"/tmp/dev-worker-2"}
`

// Stopped workers: one that has joined the cluster is simply started; one that never joined
// holds an expired token and has to be deleted and recreated with a new one.
func TestResumeRebuildsWorkersThatNeverJoined(t *testing.T) {
	c, inst, _, _ := newTestClusters(t)
	// dev-worker-1 is in the cluster, dev-worker-2 is not.
	bin, calls := scriptedLimactl(t, stoppedWorkers, `
      *"get node lima-dev-worker-1 "*) echo "node/lima-dev-worker-1" ;;
      *"get node lima-dev-worker-2 "*) ;;
      *"kubeadm token create"*) echo "`+strings.TrimSpace(joinOutput)+`" ;;
      *"bash -s"*) cat > /dev/null ;;`)
	inst.client = lima.NewClientWithBinary(bin)
	seedCluster(t, c, Cluster{
		Name: "dev", ControlPlane: "dev-cp", Incomplete: true,
		Workers: []string{"dev-worker-1", "dev-worker-2"},
		Pending: &CreateSettings{Workers: 2},
	})

	if err := c.Resume("dev"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	cluster := waitIdle(t, c, "dev")
	if cluster.Error != "" || cluster.Incomplete {
		t.Fatalf("cluster after resuming: %+v", cluster)
	}
	if !reflect.DeepEqual(cluster.Workers, []string{"dev-worker-1", "dev-worker-2"}) {
		t.Errorf("workers = %q", cluster.Workers)
	}

	got := calls()
	want := []string{
		"shell dev-cp sudo bash -s",
		"shell dev-cp sudo kubectl --kubeconfig=/etc/kubernetes/admin.conf get node lima-dev-worker-1 --ignore-not-found -o name",
		"shell dev-cp sudo kubectl --kubeconfig=/etc/kubernetes/admin.conf get node lima-dev-worker-2 --ignore-not-found -o name",
		"delete --force dev-worker-2",
		"start --timeout=30m0s dev-worker-1",
		"shell dev-cp sudo kubeadm token create --print-join-command",
		"create --name=dev-worker-2 --network=lima:user-v2 --param=discoveryTokenCaCertHash=sha256:feed --param=token=abcdef.0123456789abcdef --param=url=https://192.168.104.3:6443 template:k8s",
		"start --timeout=30m0s dev-worker-2",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
