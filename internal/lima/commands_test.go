package lima

import (
	"context"
	"io"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

func TestCreateArgs(t *testing.T) {
	tests := []struct {
		name      string
		opts      CreateOptions
		want      []string
		wantStdin string
	}{
		{
			name: "template with defaults",
			opts: CreateOptions{Name: "dev", Template: "docker"},
			want: []string{"create", "--name=dev", "template:docker"},
		},
		{
			name: "every option",
			opts: CreateOptions{
				Name:     "k8s-node1",
				Template: "experimental/rke2",
				Tuning: Tuning{
					CPUs: 4, MemoryGiB: 2.5, DiskGiB: 60,
					MountMode: MountCustom,
					Mounts:    []Mount{{Path: "/Users/me/src", Writable: true}, {Path: "~/data"}},
					MountType: "virtiofs",
					Networks:  []string{"vzNAT", "lima:shared"},
					Set:       []string{`.ssh.forwardAgent = true`},
				},
				VMType: "vz", Arch: "aarch64", Containerd: "user+system",
				Rosetta: true, Plain: true,
				PortForwards: []string{"8080:80", "9090:9090,static=true"},
				Params:       map[string]string{"release": "v1.35", "mirror": "http://m.example:8080"},
			},
			want: []string{
				"create", "--name=k8s-node1",
				"--cpus=4", "--memory=2.5", "--disk=60",
				"--mount-only=/Users/me/src:w", "--mount-only=~/data",
				"--mount-type=virtiofs",
				"--network=vzNAT", "--network=lima:shared",
				"--set=.ssh.forwardAgent = true",
				"--vm-type=vz", "--arch=aarch64", "--containerd=user+system",
				"--rosetta", "--plain",
				"--port-forward=8080:80", "--port-forward=9090:9090,static=true",
				// Params are sorted by name, so that the command line is stable.
				"--param=mirror=http://m.example:8080", "--param=release=v1.35",
				"template:experimental/rke2",
			},
		},
		{
			name:      "yaml goes through stdin",
			opts:      CreateOptions{Name: "custom", YAML: "images: []\n", Tuning: Tuning{MountMode: MountNone}},
			want:      []string{"create", "--name=custom", "--mount-none", "-"},
			wantStdin: "images: []\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && len(tt.opts.Mounts) > 0 {
				// An absolute path on Windows has a drive letter (C:\...), and the colon separates the :w
				// suffix in --mount-only, so no custom mount path passes validation there.
				t.Skip("custom mounts take Unix-style host paths")
			}
			got, stdin, err := createArgs(tt.opts)
			if err != nil {
				t.Fatalf("createArgs: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("args mismatch\n got: %q\nwant: %q", got, tt.want)
			}
			var gotStdin string
			if stdin != nil {
				data, _ := io.ReadAll(stdin)
				gotStdin = string(data)
			}
			if gotStdin != tt.wantStdin {
				t.Errorf("stdin = %q, want %q", gotStdin, tt.wantStdin)
			}
		})
	}
}

func TestCreateArgsRejectsInvalidInput(t *testing.T) {
	base := func() CreateOptions { return CreateOptions{Name: "dev", Template: "docker"} }
	tests := map[string]func(o *CreateOptions){
		"invalid name":              func(o *CreateOptions) { o.Name = "--force" },
		"neither template nor yaml": func(o *CreateOptions) { o.Template = "" },
		"both template and yaml":    func(o *CreateOptions) { o.YAML = "x: 1" },
		"template path traversal":   func(o *CreateOptions) { o.Template = "../../etc/passwd" },
		"template looks like flag":  func(o *CreateOptions) { o.Template = "-x" },
		"negative cpus":             func(o *CreateOptions) { o.CPUs = -1 },
		"unknown mount mode":        func(o *CreateOptions) { o.MountMode = "everything" },
		"custom mounts but empty":   func(o *CreateOptions) { o.MountMode = MountCustom },
		"relative mount path": func(o *CreateOptions) {
			o.MountMode, o.Mounts = MountCustom, []Mount{{Path: "src"}}
		},
		// A comma would make limactl split one path into two mounts.
		"mount path with comma": func(o *CreateOptions) {
			o.MountMode, o.Mounts = MountCustom, []Mount{{Path: "/a,/etc"}}
		},
		"mount path with colon": func(o *CreateOptions) {
			o.MountMode, o.Mounts = MountCustom, []Mount{{Path: "/a:w"}}
		},
		"vm type with space":      func(o *CreateOptions) { o.VMType = "vz --plain" },
		"network with space":      func(o *CreateOptions) { o.Networks = []string{"lima shared"} },
		"port forward with space": func(o *CreateOptions) { o.PortForwards = []string{"8080:80 --x"} },
		"param key with equals":   func(o *CreateOptions) { o.Params = map[string]string{"a=b": "c"} },
		"blank set expression":    func(o *CreateOptions) { o.Set = []string{"  "} },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			opts := base()
			mutate(&opts)
			if args, _, err := createArgs(opts); err == nil {
				t.Errorf("createArgs accepted invalid input: %q", args)
			}
		})
	}
}

func TestParseCreateDefaults(t *testing.T) {
	const info = `{"version":"2.3.0","templates":[
		{"name":"_default/mounts","location":"/s/_default/mounts.yaml"},
		{"name":"_images/ubuntu","location":"/s/_images/ubuntu.yaml"},
		{"name":"default","location":"/s/default.yaml"},
		{"name":"experimental/rke2","location":"/s/experimental/rke2.yaml"}],
		"defaultTemplate":{"cpus":4,"memory":"4GiB","disk":"100GiB","arch":"aarch64"},
		"vmTypes":["vz","qemu"],"hostArch":"aarch64","limaHome":"/home/u/.lima"}`

	got, err := parseCreateDefaults([]byte(info))
	if err != nil {
		t.Fatalf("parseCreateDefaults: %v", err)
	}
	want := CreateDefaults{
		// Fragment templates starting with _ cannot create an instance on their own and are filtered
		// out.
		Templates: []Template{
			{Name: "default", Location: "/s/default.yaml"},
			{Name: "experimental/rke2", Location: "/s/experimental/rke2.yaml"},
		},
		VMTypes: []string{"vz", "qemu"}, HostArch: "aarch64",
		CPUs: 4, MemoryGiB: 4, DiskGiB: 100,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mismatch\n got: %+v\nwant: %+v", got, want)
	}

	empty, err := parseCreateDefaults([]byte(`{}`))
	if err != nil || empty.Templates == nil || empty.VMTypes == nil {
		t.Errorf("empty info should give non-nil slices, got %+v, %v", empty, err)
	}
	if _, err := parseCreateDefaults([]byte(`not json`)); err == nil {
		t.Error("expected error for malformed info")
	}
}

func TestParseGiB(t *testing.T) {
	tests := map[string]float64{
		"4GiB": 4, "100GiB": 100, "512MiB": 0.5, "1TiB": 1024, "2.5GiB": 2.5,
		"": 0, "4": 0, "GiB": 0, "fourGiB": 0,
	}
	for in, want := range tests {
		if got := parseGiB(in); got != want {
			t.Errorf("parseGiB(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestClientCreatePassesYAMLOnStdin(t *testing.T) {
	fake := limatest.New(t)
	c := NewClientWithBinary(fake.Binary())

	if err := c.Create(context.Background(), CreateOptions{Name: "custom", YAML: "cpus: 2\n"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := fake.Calls(); !reflect.DeepEqual(got, []string{"--tty=false create --name=custom -"}) {
		t.Errorf("calls = %q", got)
	}
	if got := fake.Stdin(); got != "cpus: 2\n" {
		t.Errorf("stdin = %q", got)
	}
}

// Every wrapper method should generate a deterministic command line.
func TestClientCommandLines(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		run  func(c *Client) error
		want string
	}{
		{"protect", func(c *Client) error { return c.Protect(ctx, "dev", true) }, "protect dev"},
		{"unprotect", func(c *Client) error { return c.Protect(ctx, "dev", false) }, "unprotect dev"},
		{"clone", func(c *Client) error { return c.Clone(ctx, "dev", "dev-copy") }, "clone dev dev-copy"},
		{"rename", func(c *Client) error { return c.Rename(ctx, "dev", "prod") }, "rename dev prod"},
		{"factory reset", func(c *Client) error { return c.FactoryReset(ctx, "dev") }, "factory-reset dev"},
		{"autostart on", func(c *Client) error { return c.Autostart(ctx, "dev", true) }, "autostart enable dev"},
		{"autostart off", func(c *Client) error { return c.Autostart(ctx, "dev", false) }, "autostart disable dev"},
		{
			"edit",
			func(c *Client) error {
				return c.Edit(ctx, "dev", Tuning{CPUs: 8, MemoryGiB: 16, MountMode: MountNone})
			},
			"edit --cpus=8 --memory=16 --mount-none dev",
		},
		{"tunnel", func(c *Client) error { _, err := c.Tunnel(ctx, "dev"); return err }, "tunnel dev"},
		{
			"screenshot",
			func(c *Client) error { return c.Screenshot(ctx, "dev", "/tmp/shot.png") },
			"screenshot --output=/tmp/shot.png dev",
		},
		{
			"copy upload",
			func(c *Client) error {
				_, err := c.Copy(ctx, []string{"/host/a.txt", "/host/-b"}, "dev:/tmp/", true)
				return err
			},
			"copy --recursive -- /host/a.txt /host/-b dev:/tmp/",
		},
		{
			"copy download",
			func(c *Client) error { _, err := c.Copy(ctx, []string{"dev:log.txt"}, "/host/out", false); return err },
			"copy -- dev:log.txt /host/out",
		},
		{"snapshot create", func(c *Client) error { return c.Snapshot(ctx, "create", "dev", "s1") }, "snapshot create --tag=s1 dev"},
		{"snapshot apply", func(c *Client) error { return c.Snapshot(ctx, "apply", "dev", "s1") }, "snapshot apply --tag=s1 dev"},
		{"snapshot delete", func(c *Client) error { return c.Snapshot(ctx, "delete", "dev", "s1") }, "snapshot delete --tag=s1 dev"},
		{"snapshot list", func(c *Client) error { _, err := c.SnapshotList(ctx, "dev"); return err }, "snapshot list dev"},
		{"disk create", func(c *Client) error { return c.DiskCreate(ctx, "data", "10GiB", "raw") }, "disk create --size=10GiB --format=raw data"},
		{"disk create default format", func(c *Client) error { return c.DiskCreate(ctx, "data", "10G", "") }, "disk create --size=10G data"},
		{"disk resize", func(c *Client) error { return c.DiskResize(ctx, "data", "20GiB") }, "disk resize --size=20GiB data"},
		{"disk delete", func(c *Client) error { return c.DiskDelete(ctx, "data", false) }, "disk delete data"},
		{"disk delete force", func(c *Client) error { return c.DiskDelete(ctx, "data", true) }, "disk delete --force data"},
		{"disk unlock", func(c *Client) error { return c.DiskUnlock(ctx, "data") }, "disk unlock data"},
		{"disk import", func(c *Client) error { return c.DiskImport(ctx, "data", "/img/d.qcow2") }, "disk import data /img/d.qcow2"},
		{
			"network create",
			func(c *Client) error {
				return c.NetworkCreate(ctx, NetworkOptions{Name: "lab", Mode: "shared", Gateway: "192.168.42.1/24"})
			},
			"network create --mode=shared --gateway=192.168.42.1/24 lab",
		},
		{
			"network create bridged",
			func(c *Client) error {
				return c.NetworkCreate(ctx, NetworkOptions{Name: "br", Mode: "bridged", Interface: "en0"})
			},
			"network create --mode=bridged --interface=en0 br",
		},
		{"network delete", func(c *Client) error { return c.NetworkDelete(ctx, "lab") }, "network delete --force lab"},
		{"prune", func(c *Client) error { _, err := c.Prune(ctx, false); return err }, "prune"},
		{"prune keep referred", func(c *Client) error { _, err := c.Prune(ctx, true); return err }, "prune --keep-referred"},
		{"sudoers", func(c *Client) error { _, err := c.Sudoers(ctx); return err }, "sudoers"},
		{"sudoers check", func(c *Client) error { _, err := c.SudoersCheck(ctx); return err }, "sudoers --check"},
		{"template yaml", func(c *Client) error { _, err := c.TemplateYAML(ctx, "docker"); return err }, "template copy template:docker -"},
		{
			"validate template",
			func(c *Client) error {
				_, err := c.Validate(ctx, CreateOptions{Template: "k8s", Params: map[string]string{"release": "v1.35"}, Tuning: Tuning{Set: []string{".cpus = 2"}}})
				return err
			},
			"validate --param=release=v1.35 --set=.cpus = 2 template:k8s",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := limatest.New(t)
			c := NewClientWithBinary(fake.Binary())
			if err := tt.run(c); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			want := []string{"--tty=false " + tt.want}
			if got := fake.Calls(); !reflect.DeepEqual(got, want) {
				t.Errorf("calls = %q, want %q", got, want)
			}
		})
	}
}

func TestClientRejectsInvalidArgumentsWithoutRunning(t *testing.T) {
	ctx := context.Background()
	fake := limatest.New(t)
	c := NewClientWithBinary(fake.Binary())

	tests := map[string]func() error{
		"clone to invalid name":    func() error { return c.Clone(ctx, "dev", "--force") },
		"rename from invalid name": func() error { return c.Rename(ctx, "a b", "c") },
		"edit without changes":     func() error { return c.Edit(ctx, "dev", Tuning{}) },
		"edit invalid name":        func() error { return c.Edit(ctx, "-x", Tuning{CPUs: 2}) },
		"screenshot relative path": func() error { return c.Screenshot(ctx, "dev", "shot.png") },
		"screenshot wrong ext":     func() error { return c.Screenshot(ctx, "dev", "/tmp/shot.sh") },
		"copy without sources":     func() error { _, err := c.Copy(ctx, nil, "dev:/tmp", false); return err },
		"copy empty target":        func() error { _, err := c.Copy(ctx, []string{"/a"}, "", false); return err },
		"snapshot bad action":      func() error { return c.Snapshot(ctx, "destroy", "dev", "s1") },
		"snapshot bad tag":         func() error { return c.Snapshot(ctx, "create", "dev", "--all") },
		"disk bad name":            func() error { return c.DiskCreate(ctx, "-d", "10G", "") },
		"disk bad size":            func() error { return c.DiskCreate(ctx, "d", "lots", "") },
		"disk resize bad size":     func() error { return c.DiskResize(ctx, "d", "--size") },
		"disk import relative":     func() error { return c.DiskImport(ctx, "d", "disk.img") },
		"network bad name":         func() error { return c.NetworkCreate(ctx, NetworkOptions{Name: "a b"}) },
		"network bad gateway":      func() error { return c.NetworkCreate(ctx, NetworkOptions{Name: "n", Gateway: "1.2.3.4 --x"}) },
		"network delete bad name":  func() error { return c.NetworkDelete(ctx, "--force") },
		"template bad name":        func() error { _, err := c.TemplateYAML(ctx, "../x"); return err },
		"shell bad name": func() error {
			_, err := c.ShellCommand("; rm -rf /")
			return err
		},
	}
	for name, run := range tests {
		if err := run(); err == nil {
			t.Errorf("%s: accepted invalid arguments", name)
		}
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("limactl was invoked: %q", calls)
	}
}

func TestShellCommand(t *testing.T) {
	c := NewClientWithBinary("/opt/homebrew/bin/limactl")
	got, err := c.ShellCommand("dev")
	want := []string{"/opt/homebrew/bin/limactl", "shell", "dev"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ShellCommand = %q, %v; want %q", got, err, want)
	}
}

func TestDisksAndNetworks(t *testing.T) {
	ctx := context.Background()

	t.Run("disks", func(t *testing.T) {
		fake := limatest.New(t)
		// The field names come from pkg/store/disk.go of Lima v2.3.0.
		fake.SetStdout(`{"name":"data","size":10737418240,"format":"qcow2","dir":"/h/.lima/_disks/data","instance":"dev","instanceDir":"/h/.lima/dev","mountPoint":"/mnt/lima-data"}` + "\n")
		got, err := NewClientWithBinary(fake.Binary()).Disks(ctx)
		want := []Disk{{Name: "data", Size: 10737418240, Format: "qcow2", Dir: "/h/.lima/_disks/data", Instance: "dev", MountPoint: "/mnt/lima-data"}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Disks = %+v, %v; want %+v", got, err, want)
		}
		if calls := fake.Calls(); !reflect.DeepEqual(calls, []string{"--tty=false disk list --json"}) {
			t.Errorf("calls = %q", calls)
		}
	})

	t.Run("no disks", func(t *testing.T) {
		fake := limatest.New(t)
		got, err := NewClientWithBinary(fake.Binary()).Disks(ctx)
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("Disks = %#v, %v; want empty non-nil slice", got, err)
		}
	})

	t.Run("networks", func(t *testing.T) {
		fake := limatest.New(t)
		// Taken from real `network list --json` output of limactl 2.3.0.
		fake.SetStdout(`{"name":"bridged","mode":"bridged","interface":"en0"}
{"name":"shared","mode":"shared","gateway":"192.168.105.1","dhcpEnd":"192.168.105.254","netmask":"255.255.255.0"}
`)
		got, err := NewClientWithBinary(fake.Binary()).Networks(ctx)
		want := []Network{
			{Name: "bridged", Mode: "bridged", Interface: "en0"},
			{Name: "shared", Mode: "shared", Gateway: "192.168.105.1", DHCPEnd: "192.168.105.254", Netmask: "255.255.255.0"},
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Networks = %+v, %v; want %+v", got, err, want)
		}
	})
}

func TestSnapshotTags(t *testing.T) {
	fake := limatest.New(t)
	fake.SetStdout("before-upgrade\nclean\n")
	got, err := NewClientWithBinary(fake.Binary()).SnapshotTags(context.Background(), "dev")
	if err != nil || !reflect.DeepEqual(got, []string{"before-upgrade", "clean"}) {
		t.Errorf("SnapshotTags = %q, %v", got, err)
	}
	if calls := fake.Calls(); !reflect.DeepEqual(calls, []string{"--tty=false snapshot list --quiet dev"}) {
		t.Errorf("calls = %q", calls)
	}
}

// Custom YAML is written to a temporary file before it is handed to validate, and the file is
// deleted afterwards.
func TestValidateYAMLUsesTemporaryFile(t *testing.T) {
	fake := limatest.New(t)
	c := NewClientWithBinary(fake.Binary())

	if _, err := c.Validate(context.Background(), CreateOptions{YAML: "cpus: 2\n"}); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %q", calls)
	}
	path := strings.TrimPrefix(calls[0], "--tty=false validate ")
	if path == calls[0] || !strings.HasSuffix(path, ".yaml") {
		t.Fatalf("validate was not given a yaml file: %q", calls[0])
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("temporary file %s was not removed (stat err: %v)", path, err)
	}
}

func TestValidateReportsFailure(t *testing.T) {
	fake := limatest.New(t)
	fake.Fail("FATA[0000] field `images` must be set\n")
	_, err := NewClientWithBinary(fake.Binary()).Validate(context.Background(), CreateOptions{Template: "docker"})
	if err == nil || !strings.Contains(err.Error(), "field `images` must be set") {
		t.Errorf("Validate = %v, want error carrying limactl's message", err)
	}
}

// Commands such as prune and copy write their result to the log (standard error), which has to
// be returned to the UI as well.
func TestRunCombinedReturnsStderrOnSuccess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake limactl is a shell script")
	}
	dir := t.TempDir()
	bin := dir + "/limactl"
	script := "#!/bin/sh\necho 'INFO[0000] Pruning \"/cache/x\"' >&2\necho done\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := NewClientWithBinary(bin).Prune(context.Background(), false)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	for _, want := range []string{`Pruning "/cache/x"`, "done"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q does not contain %q", out, want)
		}
	}
}
