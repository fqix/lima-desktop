package lima

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

// The structure comes from real `list --format json <instance>` output of limactl 2.3.0, with
// unrelated fields removed.
const detailOutput = `{"name":"mgmt","hostname":"lima-mgmt","status":"Running","dir":"/h/.lima/mgmt","vmType":"vz","arch":"aarch64","cpus":4,"memory":4294967296,"disk":42949672960,
"message":"\nTo run kubectl on the host:\n  export KUBECONFIG=...\n","sshLocalPort":63119,"sshAddress":"127.0.0.1","hostAgentPID":43819,"driverPID":43820,"limaVersion":"2.3.0",
"param":{"token":"secret"},
"config":{"os":"Linux","mountType":"virtiofs","user":{"name":"me","home":"/home/me.guest"},
 "mounts":[{"location":"~","writable":false},{"location":"/tmp/lima","mountPoint":"/mnt/tmp","writable":true}],
 "portForwards":[{"guestIPMustBeZero":false,"guestIP":"127.0.0.1","guestPort":6443,"guestPortRange":[6443,6443],"hostIP":"127.0.0.1","hostPort":16443,"hostPortRange":[16443,16443],"proto":"any"},
                 {"guestSocket":"/run/docker.sock","hostSocket":"/h/.lima/mgmt/sock/docker.sock","proto":"tcp"}],
 "networks":[{"lima":"user-v2","macAddress":"52:55:55:76:7a:10","interface":"lima0","metric":100},{"vzNAT":true,"interface":"lima1"}],
 "additionalDisks":["data",{"name":"scratch","format":true}]}}`

func TestParseDetail(t *testing.T) {
	got, err := parseDetail([]byte(detailOutput))
	if err != nil {
		t.Fatalf("parseDetail: %v", err)
	}

	if got.Name != "mgmt" || got.Status != StatusRunning || got.CPUs != 4 || got.Dir != "/h/.lima/mgmt" {
		t.Errorf("basic fields wrong: %+v", got.Instance)
	}
	if got.Message != "To run kubectl on the host:\n  export KUBECONFIG=..." {
		t.Errorf("message = %q", got.Message)
	}
	if got.HostAgentPID != 43819 || got.DriverPID != 43820 || got.OS != "Linux" || got.MountType != "virtiofs" {
		t.Errorf("runtime fields wrong: %+v", got)
	}
	if got.GuestUser != "me" || got.GuestHome != "/home/me.guest" {
		t.Errorf("guest user = %q %q", got.GuestUser, got.GuestHome)
	}

	wantMounts := []DetailMount{
		// Without a mount point it is the same as the host path.
		{Location: "~", MountPoint: "~"},
		{Location: "/tmp/lima", MountPoint: "/mnt/tmp", Writable: true},
	}
	if !reflect.DeepEqual(got.Mounts, wantMounts) {
		t.Errorf("mounts = %+v, want %+v", got.Mounts, wantMounts)
	}

	if len(got.PortForwards) != 2 {
		t.Fatalf("port forwards = %+v", got.PortForwards)
	}
	if rule := got.PortForwards[0]; rule.GuestPort != 6443 || rule.HostPort != 16443 || rule.HostIP != "127.0.0.1" || rule.Proto != "any" {
		t.Errorf("first rule = %+v", rule)
	}
	if rule := got.PortForwards[1]; rule.GuestSocket != "/run/docker.sock" || rule.HostSocket == "" {
		t.Errorf("socket rule = %+v", rule)
	}

	wantNetworks := []DetailNetwork{
		{Lima: "user-v2", MacAddress: "52:55:55:76:7a:10", Interface: "lima0"},
		{VZNAT: true, Interface: "lima1"},
	}
	if !reflect.DeepEqual(got.Networks, wantNetworks) {
		t.Errorf("networks = %+v, want %+v", got.Networks, wantNetworks)
	}

	// An additional disk is either a name or an object.
	if !reflect.DeepEqual(got.AdditionalDisks, []string{"data", "scratch"}) {
		t.Errorf("additional disks = %q", got.AdditionalDisks)
	}
}

func TestParseDetailMinimal(t *testing.T) {
	got, err := parseDetail([]byte(`{"name":"bare","status":"Stopped"}`))
	if err != nil {
		t.Fatalf("parseDetail: %v", err)
	}
	// The frontend treats these fields as arrays; they must not be null.
	if got.Mounts == nil || got.PortForwards == nil || got.Networks == nil || got.AdditionalDisks == nil {
		t.Errorf("nil slices in %+v", got)
	}

	if _, err := parseDetail(nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("empty output should mean not found, got %v", err)
	}
	if _, err := parseDetail([]byte("oops")); err == nil {
		t.Error("expected error for malformed output")
	}
}

func TestClientDetail(t *testing.T) {
	fake := limatest.New(t)
	fake.SetList(detailOutput)
	c := NewClientWithBinary(fake.Binary())

	got, err := c.Detail(context.Background(), "mgmt")
	if err != nil || got.Name != "mgmt" {
		t.Fatalf("Detail = %+v, %v", got, err)
	}
	if calls := fake.Calls(); !reflect.DeepEqual(calls, []string{"--tty=false list --format json mgmt"}) {
		t.Errorf("calls = %q", calls)
	}
	if _, err := c.Detail(context.Background(), "--all"); err == nil {
		t.Error("Detail accepted an invalid name")
	}
}

func TestReadConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lima.yaml"), []byte("cpus: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadConfig(dir); err != nil || got != "cpus: 2\n" {
		t.Errorf("ReadConfig = %q, %v", got, err)
	}
	if _, err := ReadConfig(t.TempDir()); err == nil {
		t.Error("expected error when lima.yaml is missing")
	}
}

func TestListLogs(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"ha.stderr.log": "12345", "serialv.log": "", "ha.stdout.log": "x",
		// These are not logs and should not be listed.
		"lima.yaml": "a", "disk": "b", "ha.sock": "", "notes.log.bak": "c",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "dir.log"), 0o755); err != nil {
		t.Fatal(err)
	}

	logs, err := ListLogs(dir)
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	var names []string
	for _, l := range logs {
		names = append(names, l.Name)
	}
	if !reflect.DeepEqual(names, []string{"ha.stderr.log", "ha.stdout.log", "serialv.log"}) {
		t.Errorf("logs = %q", names)
	}
	if logs[0].Size != 5 || logs[0].Modified.IsZero() {
		t.Errorf("metadata not filled: %+v", logs[0])
	}

	empty, err := ListLogs(t.TempDir())
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty dir: %#v, %v", empty, err)
	}
}

func TestReadLogFollowsAppendedContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ha.stderr.log")
	write := func(content string, flag int) {
		t.Helper()
		f, err := os.OpenFile(path, flag|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(content); err != nil {
			t.Fatal(err)
		}
	}

	write("line1\nline2\n", os.O_TRUNC)
	first, err := ReadLog(dir, "ha.stderr.log", -1, 1024)
	if err != nil {
		t.Fatalf("ReadLog: %v", err)
	}
	if first.Data != "line1\nline2\n" || first.Offset != 12 || first.Size != 12 || first.Reset {
		t.Errorf("first read = %+v", first)
	}

	// With nothing new, the data is empty and the position stays where it is.
	idle, err := ReadLog(dir, "ha.stderr.log", first.Offset, 1024)
	if err != nil || idle.Data != "" || idle.Offset != first.Offset {
		t.Errorf("idle read = %+v, %v", idle, err)
	}

	write("line3\n", os.O_APPEND)
	next, err := ReadLog(dir, "ha.stderr.log", first.Offset, 1024)
	if err != nil || next.Data != "line3\n" || next.Offset != 18 {
		t.Errorf("follow read = %+v, %v", next, err)
	}

	// The log is recreated when the instance restarts, and the file is shorter than the position
	// of the last read: read from the start and tell the caller to clear the screen.
	write("fresh\n", os.O_TRUNC)
	reset, err := ReadLog(dir, "ha.stderr.log", next.Offset, 1024)
	if err != nil || !reset.Reset || reset.Data != "fresh\n" || reset.Offset != 6 {
		t.Errorf("read after truncation = %+v, %v", reset, err)
	}
}

func TestReadLogTailSkipsPartialLine(t *testing.T) {
	dir := t.TempDir()
	content := "first line is long\nsecond\nthird\n"
	if err := os.WriteFile(filepath.Join(dir, "serial.log"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// Taking only the last 16 bytes cuts somewhere after "first…"; the line that was cut is
	// dropped.
	chunk, err := ReadLog(dir, "serial.log", -1, 16)
	if err != nil {
		t.Fatalf("ReadLog: %v", err)
	}
	if chunk.Data != "second\nthird\n" && chunk.Data != "third\n" {
		t.Errorf("tail = %q, want whole lines only", chunk.Data)
	}
	if chunk.Offset != int64(len(content)) {
		t.Errorf("offset = %d, want %d", chunk.Offset, len(content))
	}

	// A large file is read in chunks: at most maxBytes at a time, continued through Offset.
	var all string
	offset := int64(0)
	for i := 0; i < 20; i++ {
		part, err := ReadLog(dir, "serial.log", offset, 7)
		if err != nil {
			t.Fatal(err)
		}
		if part.Data == "" {
			break
		}
		all += part.Data
		offset = part.Offset
	}
	if all != content {
		t.Errorf("chunked read = %q, want %q", all, content)
	}
}

// When a read ends in the middle of a multi-byte character, the incomplete bytes are left for
// the next read, so that no garbled text shows up in the UI.
func TestReadLogKeepsMultibyteCharactersWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "serial.log")
	full := "启动完成\n"
	// Write only up to the first two bytes of the fourth character at first.
	cut := len("启动完") + 2
	if err := os.WriteFile(path, []byte(full[:cut]), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := ReadLog(dir, "serial.log", 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if first.Data != "启动完" || first.Offset != int64(len("启动完")) {
		t.Fatalf("first chunk = %q, offset %d", first.Data, first.Offset)
	}

	if err := os.WriteFile(path, []byte(full), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := ReadLog(dir, "serial.log", first.Offset, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if second.Data != "成\n" || second.Offset != int64(len(full)) {
		t.Errorf("second chunk = %q, offset %d", second.Data, second.Offset)
	}

	// Bytes that are invalid in themselves do not count as "not fully written" and are read
	// through as usual.
	if err := os.WriteFile(path, []byte("ok\xff\xfe"), 0o644); err != nil {
		t.Fatal(err)
	}
	invalid, err := ReadLog(dir, "serial.log", 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if invalid.Offset != 4 {
		t.Errorf("offset after invalid bytes = %d, want 4", invalid.Offset)
	}
}

// File names come straight from the UI, so path traversal has to be blocked.
func TestReadLogRejectsUnsafeNames(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(filepath.Dir(dir), "secret.log")
	if err := os.WriteFile(secret, []byte("top secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(secret)

	for _, name := range []string{"../secret.log", "/etc/hosts", "lima.yaml", "sub/ha.log", "", ".log", "a.log/../../secret.log", "ha.stderr.log\x00"} {
		if chunk, err := ReadLog(dir, name, -1, 1024); err == nil {
			t.Errorf("ReadLog(%q) succeeded with %q", name, chunk.Data)
		}
	}
	if _, err := ReadLog(dir, "ha.stderr.log", -1, 0); err == nil {
		t.Error("ReadLog accepted maxBytes = 0")
	}
	if _, err := ReadLog(dir, "missing.log", -1, 1024); err == nil {
		t.Error("ReadLog succeeded for a missing file")
	}
}

// Excerpt from templates/README.md of Lima 2.3.0 that keeps every form of entry.
const templateReadme = "## Quick usage\n\n" +
	"- [`not-a-template`](./x.yaml): this section is not the list\n\n" +
	"## Template list\n\n### Default\n\n" +
	"- [`default`](./default.yaml) (⭐Ubuntu, with containerd/nerdctl)\n\n" +
	"### Linux distributions\n\n" +
	"- [`alpine-3.24`](./alpine-3.24.yaml), `alpine`: ☆Alpine Linux 3.24\n" +
	"- [`fedora-43`](./fedora-43.yaml), Fedora 43\n" +
	"- [`ubuntu-26.04`](./ubuntu-26.04.yaml), `ubuntu-lts`: Ubuntu 26.04 (Resolute Raccoon)\n" +
	"- [`experimental/gentoo`](./experimental/gentoo.yaml): Gentoo\n\n" +
	"### Containers\n\n#### Container orchestration\n\n" +
	"- [`k8s`](./k8s.yaml): ⭐[Kubernetes](https://lima-vm.io/docs/examples/containers/kubernetes/) via kubeadm\n" +
	"- [`experimental/u7s`](./experimental/u7s.yaml): [Usernetes](https://github.com/rootless-containers/usernetes): Rootless Kubernetes\n\n" +
	"## Tier\n\n" +
	"- [`after-the-list`](./y.yaml): should be ignored\n"

func TestParseTemplateReadme(t *testing.T) {
	got := parseTemplateReadme(templateReadme)
	want := map[string]templateInfo{
		"default":             {category: "Default", description: "Ubuntu, with containerd/nerdctl", recommended: true},
		"alpine-3.24":         {category: "Linux distributions", description: "Alpine Linux 3.24"},
		"alpine":              {category: "Linux distributions", description: "Alpine Linux 3.24"},
		"fedora-43":           {category: "Linux distributions", description: "Fedora 43"},
		"ubuntu-26.04":        {category: "Linux distributions", description: "Ubuntu 26.04 (Resolute Raccoon)"},
		"ubuntu-lts":          {category: "Linux distributions", description: "Ubuntu 26.04 (Resolute Raccoon)"},
		"experimental/gentoo": {category: "Linux distributions", description: "Gentoo"},
		"k8s":                 {category: "Container orchestration", description: "Kubernetes via kubeadm", recommended: true},
		"experimental/u7s":    {category: "Container orchestration", description: "Usernetes: Rootless Kubernetes"},
	}
	if !reflect.DeepEqual(got, want) {
		for name, info := range want {
			if got[name] != info {
				t.Errorf("%s = %+v, want %+v", name, got[name], info)
			}
		}
		for name := range got {
			if _, ok := want[name]; !ok {
				t.Errorf("unexpected entry %q: %+v", name, got[name])
			}
		}
	}
}

func TestDescribeTemplatesReadsReadmeNextToTemplates(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(templateReadme), 0o644); err != nil {
		t.Fatal(err)
	}
	templates := []Template{
		{Name: "default", Location: filepath.Join(root, "default.yaml")},
		{Name: "experimental/gentoo", Location: filepath.Join(root, "experimental", "gentoo.yaml")},
		{Name: "mystery", Location: filepath.Join(root, "mystery.yaml")},
		// When the location does not match the name, the root directory cannot be worked out and the
		// template is skipped.
		{Name: "odd", Location: "/somewhere/else.yaml"},
	}
	describeTemplates(templates)

	if templates[0].Category != "Default" || !templates[0].Recommended || templates[0].Description == "" {
		t.Errorf("default = %+v", templates[0])
	}
	if templates[1].Category != "Linux distributions" || templates[1].Description != "Gentoo" {
		t.Errorf("gentoo = %+v", templates[1])
	}
	if templates[2].Category != "" || templates[2].Description != "" {
		t.Errorf("unknown template should stay undescribed: %+v", templates[2])
	}

	// Without a README nothing happens, and no error is reported either.
	bare := []Template{{Name: "default", Location: filepath.Join(t.TempDir(), "default.yaml")}}
	describeTemplates(bare)
	if bare[0].Description != "" {
		t.Errorf("unexpected description: %+v", bare[0])
	}
}
