//go:build e2e

// 端到端测试：用真实的 limactl 创建、启动、操作并删除虚拟机，默认不参与 `go test`。
//
//	go test -tags e2e -run E2E -v -timeout 30m ./internal/service/
//
// 所有实例都建在一个临时的 LIMA_HOME 里（/tmp/lde2e-*），看不到也碰不到 ~/.lima 下已有的实例；
// 镜像缓存（~/Library/Caches/lima）是共用的，所以只有第一次需要下载镜像。
// 测试正常结束（包括失败）时会删掉里面的实例和目录；如果测试进程被强行中断，手动清理：
//
//	LIMA_HOME=/tmp/lde2e-xxxx limactl list
//	LIMA_HOME=/tmp/lde2e-xxxx limactl delete --force <实例>
//
// 环境变量：
//
//	LIMA_E2E_TEMPLATE              实例测试用的模板，默认 ubuntu-lts
//	LIMA_E2E_KEEP=1                测试结束后保留实例和 LIMA_HOME，便于排查
//	LIMA_E2E_K8S=1                 同时运行 Kubernetes 集群测试（约 15～25 分钟，建议 -timeout 60m）
//	LIMA_E2E_K8S_WORKERS           集群测试的工作节点数，默认 1
//	LIMA_E2E_K8S_IMAGE_REPOSITORY  集群测试的核心镜像仓库（镜像加速），默认用官方仓库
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

// e2eEnv 是接到真实 limactl 上的一套服务，实例都在独立的 LIMA_HOME 里。
type e2eEnv struct {
	svc  *InstanceService
	rec  *recorder
	home string
}

// newE2E 准备独立的 LIMA_HOME 并启动服务的后台循环；测试结束时删掉里面的全部实例。
func newE2E(t *testing.T) *e2eEnv {
	t.Helper()
	if _, err := lima.FindBinary(""); err != nil {
		t.Skipf("limactl is not installed: %v", err)
	}

	// Lima 在实例目录下创建 unix socket，路径总长有上限，t.TempDir() 给的目录太深。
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

	// 新的 LIMA_HOME 里必须是空的；不是的话说明隔离没有生效，后面的清理会误伤别的实例。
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
			// 受保护的实例删不掉，先解除保护。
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

// step 打印带耗时的进度行，返回的函数在这一步结束时调用。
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

// eventually 每隔一段时间检查 cond，直到成立或超时。cond 返回的字符串是当前状态，超时时打印出来。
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

// terminalOutput 把某个终端会话到目前为止的输出拼起来。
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

// TestE2EInstanceLifecycle 走一遍单个实例的完整生命周期：
// 创建 → 改规格 → 启动 → shell / 日志 / 拷贝 / 内嵌终端 → 保护 → 停止 → 改名 → 克隆 → 删除。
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
		// 不装 nerdctl，省掉一次下载和解压。
		Containerd: "none",
	}

	done := step(t, "检查 limactl 与模板")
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

	done = step(t, "创建实例（不启动）")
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

	done = step(t, "停机状态下修改规格")
	if err := svc.Edit(ctx, name, lima.Tuning{CPUs: 2, MountMode: lima.MountNone}); err != nil {
		t.Fatalf("Edit: %v", err)
	}
	if detail, err = svc.Detail(ctx, name); err != nil || detail.CPUs != 2 {
		t.Fatalf("after Edit: cpus=%d err=%v, want 2", detail.CPUs, err)
	}
	done()

	done = step(t, "启动实例")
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
	// 启动进度来自 `limactl watch --json`，验证事件流真的接上了。
	progress := 0
	for _, ev := range e.rec.named(eventInstanceProgress) {
		if p, ok := ev.data.(Progress); ok && p.Instance == name && p.Total > 0 {
			progress++
		}
	}
	if progress == 0 {
		t.Errorf("no %s events were emitted while starting", eventInstanceProgress)
	}
	// 状态变化要推送给前端，而不是只能靠主动查询。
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

	done = step(t, "在实例里执行命令、读取日志")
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
	// 从上次的位置接着读，不应该报错，也不应该要求清空。
	if next, err := svc.ReadLog(ctx, name, "ha.stderr.log", chunk.Offset); err != nil || next.Reset {
		t.Errorf("ReadLog from offset %d: reset=%v err=%v", chunk.Offset, next.Reset, err)
	}
	done()

	done = step(t, "宿主机与实例之间拷贝文件")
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

	done = step(t, "内嵌终端")
	termID, err := svc.TerminalOpen(name, 100, 30)
	if err != nil {
		t.Fatalf("TerminalOpen: %v", err)
	}
	if err := svc.TerminalResize(termID, 120, 40); err != nil {
		t.Errorf("TerminalResize: %v", err)
	}
	// 回显里是字面的 $((6*7))，只有 shell 真的执行了才会出现 42。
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

	done = step(t, "保护实例后删除应当被拒绝")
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

	done = step(t, "停止实例")
	if err := svc.Stop(ctx, name, false); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	e.requireStatus(t, name, lima.StatusStopped)
	done()

	done = step(t, "改名与克隆")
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

	done = step(t, "删除实例")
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

// TestE2EResources 覆盖不依赖实例的资源：独立磁盘、网络和诊断信息。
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

	done := step(t, "磁盘：创建、扩容、删除")
	// 不检查格式：limactl 2.3.0 即使指定 --format=raw，生成并报告的仍然是 qcow2。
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

	done = step(t, "网络与诊断信息")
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

// TestE2ECluster 用 kubeadm 建一个真实的多节点集群，从宿主机访问 apiserver 确认节点就绪，再整个删掉。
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
	// waitIdle 等后台操作结束，期间把阶段变化打印出来。
	waitIdle := func(timeout time.Duration) (Cluster, bool) {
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

	done := step(t, fmt.Sprintf("创建集群（1 个控制面 + %d 个工作节点）", workers))
	port := clusters.SuggestAPIPort()
	err := clusters.Create(ClusterOptions{
		Name:         name,
		Workers:      workers,
		APIPort:      port,
		ControlPlane: NodeSize{CPUs: 2, MemoryGiB: 4, DiskGiB: 20},
		Worker:       NodeSize{CPUs: 2, MemoryGiB: 2, DiskGiB: 20},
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
	if len(cluster.Workers) != workers || cluster.APIPort != port {
		t.Fatalf("cluster: workers=%v apiPort=%d, want %d workers on port %d", cluster.Workers, cluster.APIPort, workers, port)
	}
	for _, node := range append([]string{cluster.ControlPlane}, cluster.Workers...) {
		e.requireStatus(t, node, lima.StatusRunning)
	}
	done()

	done = step(t, "从宿主机访问 apiserver，等待全部节点 Ready")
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

	done = step(t, "删除集群")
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

var kubeconfigFieldRE = regexp.MustCompile(`(?m)^\s*(certificate-authority-data|client-certificate-data|client-key-data):\s*(\S+)\s*$`)

// kubeClient 用 kubeconfig 里的 CA 和管理员证书构造 HTTP 客户端。
// 这里只需要三个 base64 字段，用正则取出来，免得为测试引入 YAML 依赖。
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

// readyNodes 通过 apiserver 查询节点，返回 Ready 的数量和总数。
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
