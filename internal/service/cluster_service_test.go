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

// lifecycleCalls 返回假 limactl 收到的调用，去掉查询类的（list、读取模板）。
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

// newTestClusters 返回接到假 limactl 上的集群服务，数据写在临时目录里。
func newTestClusters(t *testing.T) (*ClusterService, *InstanceService, *limatest.Fake, *recorder) {
	t.Helper()
	inst, fake, rec := newTestService(t)
	c := NewClusterService(inst)
	c.portFree = func(int) bool { return true }
	// 假 limactl 的 list 是固定的，测试为了让 start 前的存在性检查通过，会事先把要创建的实例放进去；
	// 所以默认关掉"节点名不能已被占用"的检查，专门的测试再用 c.takenInstance 打开。
	c.taken = func(context.Context, []string) (string, error) { return "", nil }
	c.init(context.Background(), t.TempDir())
	t.Cleanup(func() { _ = c.ServiceShutdown() })
	return c, inst, fake, rec
}

// waitIdle 等集群的后台操作结束。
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
	// 假 limactl 的 list 一开始就包含这些实例，这样 start 前的存在性检查能通过。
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
	// 顺序要求：控制面建好并启动 -> 取加入令牌 -> 工作节点（彼此并行，顺序不定）。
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

	// 写进文件的只有持久字段，重新读入后能还原。
	reloaded := NewClusterService(c.inst)
	reloaded.init(context.Background(), filepath.Dir(c.path))
	defer reloaded.ServiceShutdown()
	got := reloaded.List()
	if len(got) != 1 || got[0].Name != "dev" || got[0].APIPort != apiPortBase || len(got[0].Workers) != 2 || got[0].Phase != "" {
		t.Errorf("reloaded clusters = %+v", got)
	}
}

// 控制面创建失败时要把原因记下来，并保留"创建未完成"的标记，方便用户清理。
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
	// 16443 被别的程序占着，16444 空闲。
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

	// 第二个集群自动避开第一个集群的端口。
	if err := c.Create(ClusterOptions{Name: "b"}); err != nil {
		t.Fatal(err)
	}
	if second := waitIdle(t, c, "b"); second.APIPort != apiPortBase+2 {
		t.Errorf("second cluster port = %d", second.APIPort)
	}

	// 手动指定时，与已有集群冲突或被占用都要拒绝。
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

// 集群会整个删掉自己名下的实例，所以不能把一个已有的、不是它创建的实例登记成节点。
func TestClusterNeverAdoptsExistingInstances(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	c.taken = c.takenInstance
	fake.SetStdout(joinOutput)

	// 新建：控制面或任何一个工作节点的名字被占用都要拒绝，并且不留下集群记录。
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

	// 增加节点：下一个序号的名字被别的实例占用时要失败，这个实例不能被登记进集群。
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

// 集群按名字记录节点，所以集群的节点不能在实例页被重命名；不属于集群的实例不受影响。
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

	// 集群节点的名字也不能被别的实例占用：dev-worker-2 登记在集群里，但它的虚拟机已经不在了。
	// 如果让别的实例用上这个名字，集群就会把它当成自己的节点，删除集群时一并删掉。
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

	// 只移除集群记录之后，原来的节点就是普通实例了，名字也不再保留。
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

// 步骤的文案在前端的文案表里（k8s.step）。这里保证后端的每个步骤代号在中英文两份表里都有对应的分支，
// 否则界面上会直接显示代号。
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
		// 序号接在最大的后面，不回填中间被删掉的空位，避免和刚删除的节点重名。
		{[]string{"dev-worker-1", "dev-worker-4"}, 2, []string{"dev-worker-5", "dev-worker-6"}},
		{[]string{"something-else"}, 1, []string{"dev-worker-1"}},
	}
	for _, tt := range tests {
		if got := nextWorkerNames("dev", tt.existing, tt.count); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("nextWorkerNames(%q, %d) = %q, want %q", tt.existing, tt.count, got, tt.want)
		}
	}
}

// seedCluster 直接放入一个已经建好的集群。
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
	// 上一个操作还没结束时，同一个集群不能再开始别的操作。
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
		// 节点名用的是实例列表里的主机名。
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
	// gone-already 不在实例列表里（已经被别的途径删掉），不应该再对它执行 delete。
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

	// 全部在运行：停止时先工作节点、后控制面。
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

	// 已经在运行的节点不需要再启动。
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

	// 控制面还没把 kubeconfig 拷出来时给出明确的报错。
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
	// 里面有管理员凭据，只能当前用户读写。
	if info, err := os.Stat(got.Path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("kubeconfig mode = %v, %v", info.Mode().Perm(), err)
	}
}

// 配置文件里即使混进了运行期状态或非法名字，也不能带进内存。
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

	// 文件损坏时不崩溃，当作没有集群。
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

	// shell 自己退出后发 exit 事件，会话随之清理。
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

	// 主动关闭一个；关闭不存在的会话不算错误。
	if err := s.TerminalClose(first); err != nil {
		t.Errorf("TerminalClose: %v", err)
	}
	if err := s.TerminalClose("nope"); err != nil {
		t.Errorf("TerminalClose(unknown) = %v", err)
	}
	rec.waitFor(t, "first session exit", func() bool { return len(rec.named(eventTerminalExit)) >= 1 })

	// 应用退出时剩下的会话也要结束，不能留下孤儿进程。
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
	// 实例目录已经缓存，读日志和配置不应该再去调用 limactl。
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

// 假 limactl 对所有命令返回同一段输出，这里同时放进模板片段和 join 命令，两边各取所需。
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

	// 记录下来的是补全默认版本之后的选择。
	want := lima.ClusterComponents{
		CNI:     lima.ComponentChoice{ID: "calico", Version: "v3.33.1"},
		CSI:     lima.ComponentChoice{ID: "local-path", Version: "v0.0.38"},
		Ingress: lima.ComponentChoice{ID: "custom", Manifests: []string{"https://example.com/ingress.yaml"}},
	}
	if !reflect.DeepEqual(cluster.Components, want) {
		t.Errorf("components = %+v, want %+v", cluster.Components, want)
	}

	calls := lifecycleCalls(fake)
	wantCalls := []string{
		// 换了 CNI：控制面用改过的模板（走标准输入），而不是 template:k8s。
		`create --name=dev-cp --network=lima:user-v2 --set=.portForwards += [{"guestPort": 6443, "hostPort": 16443}] -`,
		"start --timeout=30m0s dev-cp",
		// CSI 和 Ingress 各执行一次安装脚本，在工作节点加入之前。
		"shell dev-cp sudo bash -s",
		"shell dev-cp sudo bash -s",
		"shell dev-cp sudo kubeadm token create --print-join-command",
		// 工作节点不需要 CNI 的安装步骤，仍然用自带模板。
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

// 模板里认不出 flannel 那一段时，换 CNI 的请求要在创建任何东西之前被拒绝。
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

	// flannel 不需要改模板，仍然可以创建。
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
	// CSI 和 Ingress 的第一项是"不安装"。
	if catalog.CSI[0].ID != "none" || catalog.Ingress[0].ID != "none" {
		t.Errorf("optional components should start with none: %+v / %+v", catalog.CSI[0], catalog.Ingress[0])
	}
}

func TestPreviewTemplates(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetStdout(templateAndJoin)
	ctx := context.Background()

	// flannel：两类节点都是 Lima 自带的模板。
	flannel, err := c.PreviewTemplates(ctx, lima.ClusterComponents{}, lima.ImageMirrors{})
	if err != nil || flannel.ControlPlane != templateAndJoin || flannel.Worker != templateAndJoin {
		t.Errorf("flannel preview differs from the stock template (err %v)", err)
	}

	// 换成 calico：控制面的模板里是 calico 的安装步骤，工作节点不变。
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

// 用户编辑过的模板要原样用于创建，并且工作节点的模板在以后增加节点时沿用。
func TestCreateClusterWithEditedTemplates(t *testing.T) {
	c, _, fake, _ := newTestClusters(t)
	fake.SetList(listJSON("dev-cp", "dev-worker-1", "dev-worker-2"))
	fake.SetStdout(templateAndJoin)

	// 编辑后的控制面模板不再引用 release 参数，所以 release 不应该再作为参数传给 limactl。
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

// 带完整 kubeadm 与 containerd 段落的模板片段，镜像加速要改写的位置都在里面；末尾附上 join 命令供假 limactl 复用。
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
	// 两类节点都要拉镜像，所以都带上加速配置；CNI 的替换只在控制面。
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

// 配了镜像加速后，控制面和工作节点都用改写过的模板，并且以后增加的节点也沿用。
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
	// 三次创建都走标准输入里的模板（以 - 结尾），而不是 template:k8s。
	if len(creates) != 3 {
		t.Fatalf("creates = %q", creates)
	}
	for _, call := range creates {
		if !strings.HasSuffix(call, " -") {
			t.Errorf("node was not created from the patched template: %q", call)
		}
	}

	// 非法的加速设置在创建任何东西之前就被拒绝。
	bad := lima.ImageMirrors{Registries: []lima.RegistryMirror{{Registry: "docker.io", Mirror: "ftp://x"}}}
	if err := c.Create(ClusterOptions{Name: "bad", Mirrors: bad}); err == nil {
		t.Error("Create accepted an invalid mirror URL")
	}
}

// 默认的 flannel 配上镜像加速时，控制面用的是改写过的模板，flannel 的版本仍然可以通过参数覆盖。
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
