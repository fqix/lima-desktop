package service

import (
	"context"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/fqix/lima-desktop/internal/lima"
)

func TestCreateThenStart(t *testing.T) {
	s, fake, _ := newTestService(t)
	// Start checks that the instance exists first; the list output of the fake limactl already has
	// it.
	fake.SetList(`{"name":"dev","status":"Stopped"}` + "\n")

	opts := lima.CreateOptions{Name: "dev", Template: "docker", Tuning: lima.Tuning{CPUs: 2}}
	if err := s.Create(context.Background(), opts, true); err != nil {
		t.Fatalf("Create: %v", err)
	}

	want := []string{
		"--tty=false create --name=dev --cpus=2 template:docker",
		"--tty=false list --format json",
		"--tty=false start --timeout=30m0s dev",
	}
	if got := fake.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
	assertNoOperations(t, s)
}

func TestCreateWithoutStart(t *testing.T) {
	s, fake, _ := newTestService(t)
	if err := s.Create(context.Background(), lima.CreateOptions{Name: "dev", Template: "docker"}, false); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := fake.Calls(); !reflect.DeepEqual(got, []string{"--tty=false create --name=dev template:docker"}) {
		t.Errorf("calls = %q", got)
	}
}

// A failed create should not go on to start, and the busy state has to be cleared.
func TestCreateFailureSkipsStart(t *testing.T) {
	s, fake, _ := newTestService(t)
	fake.Fail("FATA[0000] instance \"dev\" already exists\n")

	err := s.Create(context.Background(), lima.CreateOptions{Name: "dev", Template: "docker"}, true)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("Create = %v, want error carrying stderr", err)
	}
	for _, call := range fake.Calls() {
		if strings.Contains(call, " start ") {
			t.Errorf("start was invoked after a failed create: %q", call)
		}
	}
	assertNoOperations(t, s)
}

func TestCloneLocksBothNames(t *testing.T) {
	s, fake, _ := newTestService(t)

	// While the target name is busy (for example another create has not finished), a clone cannot
	// begin.
	if err := s.beginOperation("dev-copy", opCreating); err != nil {
		t.Fatal(err)
	}
	if err := s.Clone(context.Background(), "dev", "dev-copy"); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("Clone onto a busy name = %v, want busy error", err)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("limactl was invoked: %q", calls)
	}
	s.endOperation("dev-copy")

	if err := s.Clone(context.Background(), "dev", "dev-copy"); err != nil {
		t.Fatalf("Clone: %v", err)
	}
	if got := fake.Calls(); !reflect.DeepEqual(got, []string{"--tty=false clone dev dev-copy"}) {
		t.Errorf("calls = %q", got)
	}
	assertNoOperations(t, s)
}

func TestInstanceActionCommandLines(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		run  func(s *InstanceService) error
		want string
	}{
		{"rename", func(s *InstanceService) error { return s.Rename(ctx, "dev", "prod") }, "rename dev prod"},
		{"factory reset", func(s *InstanceService) error { return s.FactoryReset(ctx, "dev") }, "factory-reset dev"},
		{"protect", func(s *InstanceService) error { return s.SetProtected(ctx, "dev", true) }, "protect dev"},
		{"unprotect", func(s *InstanceService) error { return s.SetProtected(ctx, "dev", false) }, "unprotect dev"},
		{"autostart", func(s *InstanceService) error { return s.SetAutostart(ctx, "dev", true) }, "autostart enable dev"},
		{"edit", func(s *InstanceService) error { return s.Edit(ctx, "dev", lima.Tuning{DiskGiB: 80}) }, "edit --disk=80 dev"},
		{"snapshot", func(s *InstanceService) error { return s.Snapshot(ctx, "dev", "create", "s1") }, "snapshot create --tag=s1 dev"},
		{"disk create", func(s *InstanceService) error { return s.DiskCreate(ctx, "data", "10GiB", "") }, "disk create --size=10GiB data"},
		{"network delete", func(s *InstanceService) error { return s.NetworkDelete(ctx, "lab") }, "network delete --force lab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, fake, _ := newTestService(t)
			if err := tt.run(s); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := fake.Calls(); !reflect.DeepEqual(got, []string{"--tty=false " + tt.want}) {
				t.Errorf("calls = %q, want [%q]", got, "--tty=false "+tt.want)
			}
			assertNoOperations(t, s)
		})
	}
}

// hostPath turns an absolute path written the Unix way into an absolute path on the current
// system: on Windows an absolute path needs a drive letter.
func hostPath(path string) string {
	if runtime.GOOS == "windows" {
		return `C:` + filepath.FromSlash(path)
	}
	return path
}

func TestCopyArgs(t *testing.T) {
	a, b, out := hostPath("/a"), hostPath("/b"), hostPath("/out")
	tests := []struct {
		name        string
		req         CopyRequest
		wantSources []string
		wantTarget  string
		wantErr     bool
	}{
		{
			name:        "upload several files",
			req:         CopyRequest{Instance: "dev", Upload: true, HostPaths: []string{a, b}, GuestPath: "/tmp/"},
			wantSources: []string{a, b},
			wantTarget:  "dev:/tmp/",
		},
		{
			name:        "download",
			req:         CopyRequest{Instance: "dev", HostPaths: []string{out}, GuestPath: "log.txt"},
			wantSources: []string{"dev:log.txt"},
			wantTarget:  out,
		},
		{name: "invalid instance", req: CopyRequest{Instance: "-x", HostPaths: []string{a}, GuestPath: "b"}, wantErr: true},
		{name: "relative host path", req: CopyRequest{Instance: "dev", HostPaths: []string{"a"}, GuestPath: "b"}, wantErr: true},
		{name: "no host path", req: CopyRequest{Instance: "dev", GuestPath: "b"}, wantErr: true},
		{name: "no guest path", req: CopyRequest{Instance: "dev", HostPaths: []string{a}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sources, target, err := copyArgs(tt.req)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if !reflect.DeepEqual(sources, tt.wantSources) || target != tt.wantTarget {
				t.Errorf("got %q -> %q, want %q -> %q", sources, target, tt.wantSources, tt.wantTarget)
			}
		})
	}
}

func TestOpenShellUsesTerminalLauncher(t *testing.T) {
	s, fake, _ := newTestService(t)
	var launched []string
	s.openTerminal = func(argv []string) error {
		launched = argv
		return nil
	}

	if err := s.OpenShell("dev"); err != nil {
		t.Fatalf("OpenShell: %v", err)
	}
	if want := []string{fake.Binary(), "shell", "dev"}; !reflect.DeepEqual(launched, want) {
		t.Errorf("launched %q, want %q", launched, want)
	}

	launched = nil
	if err := s.OpenShell("dev; rm -rf /"); err == nil || launched != nil {
		t.Errorf("OpenShell accepted an invalid name (err=%v, launched=%q)", err, launched)
	}
}

func TestTerminalScriptQuotesArguments(t *testing.T) {
	got := terminalScript([]string{"/opt/my tools/limactl", "shell", "it's"})
	want := "#!/bin/sh\nrm -f \"$0\"\nexec '/opt/my tools/limactl' 'shell' 'it'\\''s'\n"
	if got != want {
		t.Errorf("terminalScript =\n%q\nwant\n%q", got, want)
	}
}

func TestValidateTemplateReportsProblemsAsResult(t *testing.T) {
	s, fake, _ := newTestService(t)
	ctx := context.Background()

	ok, err := s.ValidateTemplate(ctx, lima.CreateOptions{Template: "docker"})
	if err != nil || !ok.OK {
		t.Errorf("ValidateTemplate = %+v, %v; want OK", ok, err)
	}

	// An invalid template is a normal result and not a failed call; the reason goes into Output
	// for the UI to show.
	fake.Fail("FATA[0000] field `images` must be set\n")
	bad, err := s.ValidateTemplate(ctx, lima.CreateOptions{Template: "docker"})
	if err != nil || bad.OK || !strings.Contains(bad.Output, "field `images` must be set") {
		t.Errorf("ValidateTemplate = %+v, %v; want a failed result carrying the reason", bad, err)
	}
}

// Without socket_vmnet the sudoers commands fail; the diagnostics page still has to show the
// rest.
func TestDiagnosticsToleratesSudoersFailure(t *testing.T) {
	s, fake, _ := newTestService(t)
	fake.Fail("FATA[0000] socket_vmnet has to be installed\n")

	// info fails as well, and only then does the whole call fail.
	if _, err := s.Diagnostics(context.Background()); err == nil {
		t.Error("Diagnostics should fail when `limactl info` fails")
	}

	s2, fake2, _ := newTestService(t)
	fake2.SetStdout(`{"version":"9.9.9"}`)
	d, err := s2.Diagnostics(context.Background())
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if d.Info != `{"version":"9.9.9"}` || !d.SudoersOK || d.Sudoers == "" {
		t.Errorf("unexpected diagnostics: %+v", d)
	}
}

func TestActionsRequireLimactl(t *testing.T) {
	s := NewInstanceService()
	s.initErr = lima.ErrNotFound
	ctx := context.Background()

	checks := map[string]error{
		"Create":      s.Create(ctx, lima.CreateOptions{Name: "dev", Template: "docker"}, false),
		"Clone":       s.Clone(ctx, "dev", "dev2"),
		"OpenShell":   s.OpenShell("dev"),
		"DiskCreate":  s.DiskCreate(ctx, "d", "1G", ""),
		"NetworkDel":  s.NetworkDelete(ctx, "n"),
		"FactoryRst":  s.FactoryReset(ctx, "dev"),
		"SetProtect":  s.SetProtected(ctx, "dev", true),
		"SnapshotAct": s.Snapshot(ctx, "dev", "create", "s"),
	}
	for name, err := range checks {
		if err == nil {
			t.Errorf("%s succeeded without limactl", name)
		}
	}
	if _, err := s.Disks(ctx); err == nil {
		t.Error("Disks succeeded without limactl")
	}
	if _, err := s.CreateDefaults(ctx); err == nil {
		t.Error("CreateDefaults succeeded without limactl")
	}
}

func assertNoOperations(t *testing.T, s *InstanceService) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.operations) != 0 {
		t.Errorf("operations left behind: %v", s.operations)
	}
}
