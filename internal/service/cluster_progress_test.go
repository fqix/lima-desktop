package service

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fqix/lima-desktop/internal/lima"
)

// planIDs 返回步骤清单的代号，带参数的写成 "代号(参数,参数)"。
func planIDs(plan []ClusterStep) []string {
	ids := make([]string, len(plan))
	for i, step := range plan {
		ids[i] = step.ID
		if len(step.Args) > 0 {
			ids[i] += "(" + strings.Join(step.Args, ",") + ")"
		}
	}
	return ids
}

// clusterStates 返回某个集群在历次 clusters:changed 事件里的样子，按发出的顺序。
func clusterStates(rec *recorder, name string) []Cluster {
	var states []Cluster
	for _, event := range rec.named(eventClustersChanged) {
		for _, cluster := range event.data.([]Cluster) {
			if cluster.Name == name {
				states = append(states, cluster)
			}
		}
	}
	return states
}

// stepsSeen 返回操作进行中依次经过的步骤（相邻重复的合并）。
func stepsSeen(states []Cluster) []string {
	var seen []string
	for _, state := range states {
		if state.Phase == "" {
			continue
		}
		if len(seen) == 0 || seen[len(seen)-1] != state.Step {
			seen = append(seen, state.Step)
		}
	}
	return seen
}

func TestCreateClusterReportsItsPlan(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2"))
	fake.SetStdout(templateAndJoin)

	err := c.Create(ClusterOptions{
		Name: "dev", Workers: 2,
		Components: lima.ClusterComponents{
			CSI:     lima.ComponentChoice{ID: "local-path"},
			Ingress: lima.ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/ingress.yaml"}},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	final := waitIdle(t, c, "dev")
	if final.Error != "" {
		t.Fatalf("create failed: %s", final.Error)
	}

	states := clusterStates(rec, "dev")
	wantPlan := []string{
		"prepare-control-plane",
		"create-control-plane(dev-cp)",
		"install-addon(csi)",
		"install-addon(ingress)",
		"request-join-token",
		"join-workers(dev-worker-1,dev-worker-2)",
	}
	var busy int
	for _, state := range states {
		if state.Phase == "" {
			continue
		}
		busy++
		// 清单从头到尾不变，当前步骤始终是清单里 StepIndex 指的那一项。
		if got := planIDs(state.Plan); !reflect.DeepEqual(got, wantPlan) {
			t.Fatalf("plan = %q, want %q", got, wantPlan)
		}
		current := state.Plan[state.StepIndex]
		if current.ID != state.Step || !reflect.DeepEqual(current.Args, state.StepArgs) {
			t.Errorf("step %s %q does not match plan[%d] = %+v", state.Step, state.StepArgs, state.StepIndex, current)
		}
		if state.PhaseStartedAt == nil || state.StepStartedAt == nil || state.StepStartedAt.Before(*state.PhaseStartedAt) {
			t.Errorf("timestamps while busy: phase %v, step %v", state.PhaseStartedAt, state.StepStartedAt)
		}
	}
	if busy == 0 {
		t.Fatal("no event showed the cluster while it was being created")
	}
	// 每一步都经过了，顺序和清单一致。
	wantSteps := []string{"prepare-control-plane", "create-control-plane", "install-addon", "request-join-token", "join-workers"}
	if got := stepsSeen(states); !reflect.DeepEqual(got, wantSteps) {
		t.Errorf("steps seen = %q, want %q", got, wantSteps)
	}

	// 成功后不留下任何进行中的痕迹。
	if final.Plan != nil || final.StepIndex != 0 || final.Step != "" || final.PhaseStartedAt != nil || final.StepStartedAt != nil {
		t.Errorf("runtime state after success: %+v", final)
	}
}

func TestCreateClusterPlanOmitsWhatWasNotChosen(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	fake.SetList(listJSON("dev-cp"))

	if err := c.Create(ClusterOptions{Name: "dev"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitIdle(t, c, "dev")

	states := clusterStates(rec, "dev")
	want := []string{"prepare-control-plane", "create-control-plane(dev-cp)"}
	if got := planIDs(states[0].Plan); !reflect.DeepEqual(got, want) {
		t.Errorf("plan without components and workers = %q, want %q", got, want)
	}
}

// 失败后清单和停下的位置要留着：界面靠它标出是哪一步出的错。
func TestFailedOperationKeepsItsPlan(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.FailOn("create", "FATA[0000] failed to download the image\n")

	if err := c.Create(ClusterOptions{Name: "dev", Workers: 1}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	failed := waitIdle(t, c, "dev")

	if failed.Error == "" || failed.Phase != "" || failed.Step != "" {
		t.Fatalf("cluster after a failed create: %+v", failed)
	}
	want := []string{"prepare-control-plane", "create-control-plane(dev-cp)", "request-join-token", "join-workers(dev-worker-1)"}
	if got := planIDs(failed.Plan); !reflect.DeepEqual(got, want) || failed.StepIndex != 1 {
		t.Errorf("plan = %q at index %d, want %q at index 1", got, failed.StepIndex, want)
	}
	if failed.PhaseStartedAt != nil || failed.StepStartedAt != nil {
		t.Errorf("timestamps kept after the failure: %v, %v", failed.PhaseStartedAt, failed.StepStartedAt)
	}

	// 这些都不写进文件：重新读入后是干净的。
	reloaded := NewClusterService(c.inst)
	reloaded.init(context.Background(), filepath.Dir(c.path))
	defer reloaded.ServiceShutdown()
	if got := reloaded.List(); len(got) != 1 || got[0].Plan != nil || got[0].Error != "" || got[0].StepIndex != 0 {
		t.Errorf("reloaded cluster = %+v", got)
	}

	// 下一次操作开始时换成新的清单，旧的错误也清掉。
	fake.ClearFailure("create")
	fake.SetList(listJSON("dev-cp"))
	if err := c.Stop("dev"); err != nil {
		t.Fatal(err)
	}
	stopped := waitIdle(t, c, "dev")
	if stopped.Error != "" || stopped.Plan != nil {
		t.Errorf("cluster after a later successful operation: error %q, plan %q", stopped.Error, planIDs(stopped.Plan))
	}
}

func TestStartStopAndDeletePlans(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1", "dev-worker-2"}})
	seedCluster(t, c, Cluster{Name: "solo", ControlPlane: "solo-cp"})
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2", "solo-cp"))

	// lastPlan 执行一次操作，返回它登记的清单和经过的步骤。
	lastPlan := func(name string, run func(string) error) ([]string, []string) {
		t.Helper()
		before := len(clusterStates(rec, name))
		if err := run(name); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, c, name)
		states := clusterStates(rec, name)[before:]
		if len(states) == 0 || states[0].Phase == "" {
			t.Fatalf("no busy state was reported for %s", name)
		}
		return planIDs(states[0].Plan), stepsSeen(states)
	}

	plan, steps := lastPlan("dev", c.Stop)
	if want := []string{"stop-workers(dev-worker-1,dev-worker-2)", "stop-control-plane(dev-cp)"}; !reflect.DeepEqual(plan, want) {
		t.Errorf("stop plan = %q, want %q", plan, want)
	}
	if want := []string{"stop-workers", "stop-control-plane"}; !reflect.DeepEqual(steps, want) {
		t.Errorf("stop steps = %q, want %q", steps, want)
	}

	plan, steps = lastPlan("dev", c.Start)
	if want := []string{"start-control-plane(dev-cp)", "start-workers(dev-worker-1,dev-worker-2)"}; !reflect.DeepEqual(plan, want) {
		t.Errorf("start plan = %q, want %q", plan, want)
	}
	if want := []string{"start-control-plane", "start-workers"}; !reflect.DeepEqual(steps, want) {
		t.Errorf("start steps = %q, want %q", steps, want)
	}

	// 没有工作节点的集群：清单里只有控制面那一步，也不会多出一步来。
	plan, steps = lastPlan("solo", c.Stop)
	if want := []string{"stop-control-plane(solo-cp)"}; !reflect.DeepEqual(plan, want) || !reflect.DeepEqual(steps, []string{"stop-control-plane"}) {
		t.Errorf("stop plan without workers = %q (steps %q), want %q", plan, steps, want)
	}
	plan, steps = lastPlan("solo", c.Start)
	if want := []string{"start-control-plane(solo-cp)"}; !reflect.DeepEqual(plan, want) || !reflect.DeepEqual(steps, []string{"start-control-plane"}) {
		t.Errorf("start plan without workers = %q (steps %q), want %q", plan, steps, want)
	}

	before := len(clusterStates(rec, "dev"))
	if err := c.Delete("dev"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, c, "dev")
	deleting := clusterStates(rec, "dev")[before:]
	if want := []string{"delete-instances(dev-worker-1,dev-worker-2,dev-cp)"}; len(deleting) == 0 || !reflect.DeepEqual(planIDs(deleting[0].Plan), want) {
		t.Errorf("delete plan = %+v, want %q", deleting, want)
	}
}

func TestAddWorkersPlan(t *testing.T) {
	c, _, fake, rec := newTestClusters(t)
	seedCluster(t, c, Cluster{Name: "dev", ControlPlane: "dev-cp", Workers: []string{"dev-worker-1"}})
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2", "dev-worker-3"))
	fake.SetStdout(joinOutput)

	if err := c.AddWorkers("dev", 2); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, c, "dev")
	states := clusterStates(rec, "dev")
	want := []string{"prepare-workers", "request-join-token", "join-workers(dev-worker-2,dev-worker-3)"}
	if got := planIDs(states[0].Plan); !reflect.DeepEqual(got, want) {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, wantSteps := stepsSeen(states), []string{"prepare-workers", "request-join-token", "join-workers"}; !reflect.DeepEqual(got, wantSteps) {
		t.Errorf("steps = %q, want %q", got, wantSteps)
	}
}

func TestAdvanceStep(t *testing.T) {
	cluster := &Cluster{}
	startPlan(cluster, phaseCreating, []ClusterStep{
		newStep("a"), newStep("addon", "csi"), newStep("addon", "ingress"), newStep("z", "guess"),
	})
	started := *cluster.StepStartedAt

	// 停在原地：同一步、同样的参数，不动任何东西。
	advanceStep(cluster, "a", nil)
	if cluster.StepIndex != 0 || !cluster.StepStartedAt.Equal(started) {
		t.Errorf("advancing to the current step moved it: index %d", cluster.StepIndex)
	}

	// 同一个代号出现两次时，按参数选。
	advanceStep(cluster, "addon", []string{"ingress"})
	if cluster.StepIndex != 2 || cluster.Step != "addon" || !reflect.DeepEqual(cluster.StepArgs, []string{"ingress"}) {
		t.Errorf("after advancing to addon(ingress): index %d, step %s %q", cluster.StepIndex, cluster.Step, cluster.StepArgs)
	}

	// 清单里没有的步骤插在当前步骤后面，后面的顺延。
	advanceStep(cluster, "surprise", []string{"x"})
	if got, want := planIDs(cluster.Plan), []string{"a", "addon(csi)", "addon(ingress)", "surprise(x)", "z(guess)"}; !reflect.DeepEqual(got, want) || cluster.StepIndex != 3 {
		t.Errorf("plan = %q at index %d, want %q at index 3", got, cluster.StepIndex, want)
	}

	// 真正执行时的参数替换掉预估的。
	advanceStep(cluster, "z", []string{"actual-1", "actual-2"})
	if got, want := planIDs(cluster.Plan)[4], "z(actual-1,actual-2)"; got != want || cluster.StepIndex != 4 {
		t.Errorf("last step = %q at index %d, want %q at index 4", got, cluster.StepIndex, want)
	}

	// 已经是最后一步时，没见过的步骤接在末尾。
	advanceStep(cluster, "tail", nil)
	if cluster.StepIndex != 5 || len(cluster.Plan) != 6 || cluster.Plan[5].ID != "tail" {
		t.Errorf("plan = %q at index %d", planIDs(cluster.Plan), cluster.StepIndex)
	}
}

// 启动进展要一直留到操作结束：安装软件、拉镜像的步骤一停就是几分钟，其间没有新事件。
func TestSnapshotKeepsProgressWhileBusy(t *testing.T) {
	s, fake, _ := newTestService(t)
	fake.SetList(listJSON("dev-cp", "other"))
	ctx := context.Background()
	progressEvent := func(instance string, step int) lima.Event {
		return lima.Event{Instance: instance, Event: lima.EventPayload{Status: lima.EventStatus{
			RequirementProgress: &lima.RequirementProgress{Step: step, Total: 12, Description: "Kubeadm to be installed"},
		}}}
	}

	if err := s.beginOperation("dev-cp", opStarting); err != nil {
		t.Fatal(err)
	}
	s.handleEvent(progressEvent("dev-cp", 6))
	// 不是本应用在操作的实例：进度事件照常转发，但不记下来。
	s.handleEvent(progressEvent("other", 2))

	snap, err := s.snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Progress{"dev-cp": {Instance: "dev-cp", Step: 6, Total: 12, Description: "Kubeadm to be installed"}}
	if !reflect.DeepEqual(snap.Progress, want) {
		t.Errorf("progress while busy = %+v, want %+v", snap.Progress, want)
	}

	s.endOperation("dev-cp")
	snap, err = s.snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Progress == nil || len(snap.Progress) != 0 {
		t.Errorf("progress after the operation ended = %#v, want an empty map", snap.Progress)
	}

	// 下一次操作从头开始，不沿用上一次的进展。
	if err := s.beginOperation("dev-cp", opStarting); err != nil {
		t.Fatal(err)
	}
	if snap, _ = s.snapshot(ctx); len(snap.Progress) != 0 {
		t.Errorf("progress at the start of the next operation = %+v", snap.Progress)
	}
}
