package lima

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

// Taken from real `list --format json` output of limactl 2.3.0, with the content of config cut
// down and the local paths replaced.
const listOutput = `{"name":"mgmt","hostname":"lima-mgmt","status":"Running","dir":"/home/u/.lima/mgmt","vmType":"vz","arch":"aarch64","cpus":4,"memory":4294967296,"disk":42949672960,"message":"hint","network":[{"lima":"user-v2","interface":"lima0"}],"sshLocalPort":63119,"sshConfigFile":"/home/u/.lima/mgmt/ssh.config","hostAgentPID":43819,"driverPID":43819,"sshAddress":"127.0.0.1","protected":false,"limaVersion":"2.3.0","param":{"token":"secret"},"config":{"vmType":"vz","images":[{"location":"https://example.invalid/a.img"}]}}
{"name":"worker-01","hostname":"lima-worker-01","status":"Stopped","dir":"/home/u/.lima/worker-01","vmType":"qemu","arch":"x86_64","cpus":2,"memory":6442450944,"disk":26843545600,"sshLocalPort":0,"sshAddress":"127.0.0.1","protected":true,"limaVersion":"2.3.0","errors":["disk is broken"]}
`

func TestParseInstances(t *testing.T) {
	got, err := parseInstances(strings.NewReader(listOutput))
	if err != nil {
		t.Fatalf("parseInstances: %v", err)
	}
	want := []Instance{
		{
			Name: "mgmt", Hostname: "lima-mgmt", Status: StatusRunning, Dir: "/home/u/.lima/mgmt",
			VMType: "vz", Arch: "aarch64", CPUs: 4, Memory: 4294967296, Disk: 42949672960,
			SSHLocalPort: 63119, SSHAddress: "127.0.0.1", SSHConfigFile: "/home/u/.lima/mgmt/ssh.config",
			LimaVersion: "2.3.0",
		},
		{
			Name: "worker-01", Hostname: "lima-worker-01", Status: StatusStopped, Dir: "/home/u/.lima/worker-01",
			VMType: "qemu", Arch: "x86_64", CPUs: 2, Memory: 6442450944, Disk: 26843545600,
			SSHAddress: "127.0.0.1", Protected: true, LimaVersion: "2.3.0", Errors: []string{"disk is broken"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseInstances mismatch\n got: %+v\nwant: %+v", got, want)
	}
}

func TestParseInstancesEmpty(t *testing.T) {
	got, err := parseInstances(strings.NewReader(""))
	if err != nil {
		t.Fatalf("parseInstances: %v", err)
	}
	// It has to be an empty slice and not nil, or the frontend would get null.
	if got == nil || len(got) != 0 {
		t.Errorf("got %#v, want empty non-nil slice", got)
	}
}

func TestParseInstancesInvalid(t *testing.T) {
	if _, err := parseInstances(strings.NewReader(`{"name":"a"} not-json`)); err == nil {
		t.Error("expected error for malformed output")
	}
}

func TestParseEvent(t *testing.T) {
	tests := []struct {
		name   string
		line   string
		wantOK bool
		check  func(t *testing.T, ev Event)
	}{
		{
			name:   "requirement progress",
			line:   `{"instance":"mgmt","event":{"time":"2026-12-04T16:35:30.677009+08:00","status":{"sshLocalPort":63119,"requirementProgress":{"step":1,"total":11,"description":"SSH connection","suffix":" (essential)"}}}}`,
			wantOK: true,
			check: func(t *testing.T, ev Event) {
				p := ev.Event.Status.RequirementProgress
				if ev.Instance != "mgmt" || p == nil || p.Step != 1 || p.Total != 11 || p.Description != "SSH connection" || p.Done {
					t.Errorf("unexpected event: %+v progress=%+v", ev, p)
				}
				if ev.Event.Time.IsZero() {
					t.Error("event time was not parsed")
				}
			},
		},
		{
			name:   "running with unknown fields",
			line:   `{"instance":"mgmt","event":{"time":"2026-12-04T16:35:43.345125+08:00","status":{"running":true,"sshLocalPort":63119,"portForward":{"type":"forwarding","protocol":"tcp"}}}}` + "\n",
			wantOK: true,
			check: func(t *testing.T, ev Event) {
				if !ev.Event.Status.Running || ev.Event.Status.SSHLocalPort != 63119 || ev.Event.Status.RequirementProgress != nil {
					t.Errorf("unexpected status: %+v", ev.Event.Status)
				}
			},
		},
		{name: "banner line", line: "2026-12-04 17:57:18 Watching for events...", wantOK: false},
		{name: "blank line", line: "   \n", wantOK: false},
		{name: "truncated json", line: `{"instance":"mgmt","event":{`, wantOK: false},
		{name: "missing instance", line: `{"event":{"status":{"running":true}}}`, wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev, ok := parseEvent([]byte(tt.line))
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if tt.check != nil {
				tt.check(t, ev)
			}
		})
	}
}

func TestValidateName(t *testing.T) {
	valid := []string{"default", "kamaji-mgmt", "worker-01", "a.b_c-d", "A1"}
	invalid := []string{"", "-rf", "--force", "a b", "a/b", "../x", "a-", ".hidden", "a--b", "名字"}
	for _, name := range valid {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range invalid {
		if err := ValidateName(name); err == nil {
			t.Errorf("ValidateName(%q) = nil, want error", name)
		}
	}
}

func TestBuildEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix paths and the Unix PATH separator; see TestBuildEnvOnWindows")
	}
	env := buildEnv([]string{"HOME=/home/u", "PATH=/usr/bin:/custom/bin", "LANG=C"}, "/opt/lima/bin")

	var path string
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			if path != "" {
				t.Fatalf("PATH appears more than once: %v", env)
			}
			path = strings.TrimPrefix(kv, "PATH=")
		}
	}
	dirs := strings.Split(path, ":")
	// The original order stays in front, followed by the directory of limactl and then the
	// fallback directories; /usr/bin does not appear twice.
	wantPrefix := []string{"/usr/bin", "/custom/bin", "/opt/lima/bin", "/opt/homebrew/bin", "/usr/local/bin"}
	if len(dirs) < len(wantPrefix) || !reflect.DeepEqual(dirs[:len(wantPrefix)], wantPrefix) {
		t.Errorf("PATH = %v, want prefix %v", dirs, wantPrefix)
	}
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			t.Errorf("PATH contains %q twice: %v", d, dirs)
		}
		seen[d] = true
	}
	if !contains(env, "HOME=/home/u") || !contains(env, "LANG=C") {
		t.Errorf("other variables were dropped: %v", env)
	}
}

func TestTailBuffer(t *testing.T) {
	b := &tailBuffer{max: 5}
	for _, chunk := range []string{"ab", "cdef", "g"} {
		if n, err := b.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", chunk, n, err)
		}
	}
	if got := b.String(); got != "cdefg" {
		t.Errorf("tail = %q, want %q", got, "cdefg")
	}
}

func TestClientVersionAndList(t *testing.T) {
	fake := limatest.New(t)
	fake.SetList(listOutput)
	c := NewClientWithBinary(fake.Binary())
	ctx := context.Background()

	version, err := c.Version(ctx)
	if err != nil || version != "9.9.9" {
		t.Errorf("Version = %q, %v; want 9.9.9", version, err)
	}

	instances, err := c.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(instances) != 2 || instances[0].Name != "mgmt" || instances[1].Name != "worker-01" {
		t.Errorf("List = %+v", instances)
	}

	wantCalls := []string{"--tty=false --version", "--tty=false list --format json"}
	if got := fake.Calls(); !reflect.DeepEqual(got, wantCalls) {
		t.Errorf("calls = %q, want %q", got, wantCalls)
	}
}

func TestClientListNoInstances(t *testing.T) {
	fake := limatest.New(t)
	c := NewClientWithBinary(fake.Binary())
	instances, err := c.List(context.Background())
	if err != nil || instances == nil || len(instances) != 0 {
		t.Errorf("List = %#v, %v; want empty non-nil slice", instances, err)
	}
}

func TestClientLifecycleCommands(t *testing.T) {
	tests := []struct {
		name     string
		run      func(c *Client) error
		wantCall string
	}{
		{"stop", func(c *Client) error { return c.Stop(context.Background(), "mgmt", false) }, "--tty=false stop mgmt"},
		{"stop force", func(c *Client) error { return c.Stop(context.Background(), "mgmt", true) }, "--tty=false stop --force mgmt"},
		{"restart", func(c *Client) error { return c.Restart(context.Background(), "mgmt") }, "--tty=false restart mgmt"},
		{"delete", func(c *Client) error { return c.Delete(context.Background(), "mgmt", false) }, "--tty=false delete mgmt"},
		{"delete force", func(c *Client) error { return c.Delete(context.Background(), "mgmt", true) }, "--tty=false delete --force mgmt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := limatest.New(t)
			c := NewClientWithBinary(fake.Binary())
			if err := tt.run(c); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := fake.Calls(); !reflect.DeepEqual(got, []string{tt.wantCall}) {
				t.Errorf("calls = %q, want [%q]", got, tt.wantCall)
			}
		})
	}
}

func TestClientStart(t *testing.T) {
	fake := limatest.New(t)
	fake.SetList(listOutput)
	c := NewClientWithBinary(fake.Binary())

	if err := c.Start(context.Background(), "worker-01"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := []string{"--tty=false list --format json", "--tty=false start --timeout=30m0s worker-01"}
	if got := fake.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

// `limactl start NAME` creates an instance for a name that does not exist; Start has to stop
// that before calling it.
func TestClientStartUnknownInstanceDoesNotCreate(t *testing.T) {
	fake := limatest.New(t)
	fake.SetList(listOutput)
	c := NewClientWithBinary(fake.Binary())

	err := c.Start(context.Background(), "typo")
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("Start = %v, want does-not-exist error", err)
	}
	for _, call := range fake.Calls() {
		if strings.Contains(call, " start ") {
			t.Errorf("limactl start was invoked: %q", call)
		}
	}
}

func TestClientRejectsInvalidNameWithoutRunning(t *testing.T) {
	fake := limatest.New(t)
	c := NewClientWithBinary(fake.Binary())
	ctx := context.Background()

	for name, run := range map[string]func() error{
		"start":   func() error { return c.Start(ctx, "--force") },
		"stop":    func() error { return c.Stop(ctx, "--force", false) },
		"restart": func() error { return c.Restart(ctx, "-x") },
		"delete":  func() error { return c.Delete(ctx, "a b", true) },
	} {
		if err := run(); err == nil {
			t.Errorf("%s accepted an invalid name", name)
		}
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("limactl was invoked for invalid names: %q", calls)
	}
}

func TestClientCommandFailureIncludesStderr(t *testing.T) {
	fake := limatest.New(t)
	fake.Fail("FATA[0000] instance is protected\n")
	c := NewClientWithBinary(fake.Binary())

	err := c.Delete(context.Background(), "mgmt", false)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"limactl delete", "exit status 1", "instance is protected"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func TestClientMissingBinary(t *testing.T) {
	c := NewClientWithBinary(t.TempDir() + "/limactl")
	if _, err := c.List(context.Background()); err == nil {
		t.Error("expected error when the binary does not exist")
	}
}

const eventsOutput = `{"instance":"mgmt","event":{"time":"2026-12-04T16:35:30.677009+08:00","status":{"sshLocalPort":63119,"requirementProgress":{"step":1,"total":11,"description":"SSH connection"}}}}
not json at all
{"instance":"mgmt","event":{"time":"2026-12-04T16:35:43.047834+08:00","status":{"running":true,"sshLocalPort":63119}}}
`

func TestWatchDeliversEventsUntilExit(t *testing.T) {
	fake := limatest.New(t)
	fake.SetEvents(eventsOutput)
	c := NewClientWithBinary(fake.Binary())

	var events []Event
	if err := c.Watch(context.Background(), func(ev Event) { events = append(events, ev) }); err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}
	if events[0].Event.Status.RequirementProgress == nil || !events[1].Event.Status.Running {
		t.Errorf("unexpected events: %+v", events)
	}
	if got := fake.Calls(); !reflect.DeepEqual(got, []string{"--tty=false watch --json"}) {
		t.Errorf("calls = %q", got)
	}
}

func TestWatchStopsOnCancel(t *testing.T) {
	fake := limatest.New(t)
	fake.SetEvents(eventsOutput)
	fake.BlockWatch()
	c := NewClientWithBinary(fake.Binary())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan Event, 8)
	done := make(chan error, 1)
	go func() { done <- c.Watch(ctx, func(ev Event) { got <- ev }) }()

	// Make sure the event stream is working before cancelling.
	for i := 0; i < 2; i++ {
		select {
		case <-got:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for events")
		}
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Watch = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Watch did not return after cancel")
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
