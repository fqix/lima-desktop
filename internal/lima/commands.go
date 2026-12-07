package lima

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// How directories are mounted: as the template says, not at all, or only the listed ones.
const (
	MountDefault = ""
	MountNone    = "none"
	MountCustom  = "custom"
)

var (
	// Template names look like docker, fedora-45, experimental/rke2.
	templateNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(?:/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)
	// Enumerated values such as vmType, arch, mountType and the containerd mode.
	tokenRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+.-]*$`)
	// Network names look like vzNAT, lima:shared.
	networkRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:_.-]*$`)
	// Port forwards look like 8080:80, 127.0.0.1:9090:9090,static=true.
	portForwardRE = regexp.MustCompile(`^[A-Za-z0-9.:\[\],=_-]+$`)
	paramKeyRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// Names of disks and networks.
	resourceNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// Sizes look like 10G, 10GiB, 512M.
	sizeRE = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?[A-Za-z]{0,3}$`)
	// The mode, gateway (such as 192.168.42.1/24) and interface name of a network.
	networkValueRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)
)

// Mount is a host directory to mount into the VM.
type Mount struct {
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
}

// Tuning holds the size and mount settings shared by create, edit and clone; zero values leave
// a setting unchanged.
type Tuning struct {
	CPUs      int     `json:"cpus"`
	MemoryGiB float64 `json:"memoryGiB"`
	DiskGiB   float64 `json:"diskGiB"`
	// MountMode is MountDefault, MountNone or MountCustom; Mounts is used with MountCustom.
	MountMode string  `json:"mountMode"`
	Mounts    []Mount `json:"mounts"`
	MountType string  `json:"mountType"`
	// Networks are additional networks, for example vzNAT, lima:shared.
	Networks []string `json:"networks"`
	// Set holds yq expressions, passed as --set.
	Set []string `json:"set"`
}

// CreateOptions describes the instance to create. Template and YAML are mutually exclusive.
type CreateOptions struct {
	Name string `json:"name"`
	// Template is the name of a built-in template, for example docker.
	Template string `json:"template"`
	// YAML is the full content of a custom template, handed to limactl on standard input.
	YAML string `json:"yaml"`
	Tuning
	VMType       string            `json:"vmType"`
	Arch         string            `json:"arch"`
	Containerd   string            `json:"containerd"`
	Rosetta      bool              `json:"rosetta"`
	Plain        bool              `json:"plain"`
	PortForwards []string          `json:"portForwards"`
	Params       map[string]string `json:"params"`
}

// Template is one of the templates that ship with limactl.
type Template struct {
	Name     string `json:"name"`
	Location string `json:"location"`
	// Category and Description come from the README that Lima ships with its templates; they are
	// empty when it cannot be found.
	Category    string `json:"category"`
	Description string `json:"description"`
	// Recommended reports that the README lists the template as well supported (Tier 1).
	Recommended bool `json:"recommended"`
}

// CreateDefaults is what the create wizard needs to know about the environment.
type CreateDefaults struct {
	Templates []Template `json:"templates"`
	VMTypes   []string   `json:"vmTypes"`
	HostArch  string     `json:"hostArch"`
	CPUs      int        `json:"cpus"`
	MemoryGiB float64    `json:"memoryGiB"`
	DiskGiB   float64    `json:"diskGiB"`
}

// Disk is one row of `limactl disk list --json`.
type Disk struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	Format     string `json:"format"`
	Dir        string `json:"dir"`
	Instance   string `json:"instance"`
	MountPoint string `json:"mountPoint"`
}

// Network is one row of `limactl network list --json`.
type Network struct {
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	Gateway   string `json:"gateway"`
	Netmask   string `json:"netmask"`
	DHCPEnd   string `json:"dhcpEnd"`
	Interface string `json:"interface"`
}

// NetworkOptions describes the network to create.
type NetworkOptions struct {
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	Gateway   string `json:"gateway"`
	Interface string `json:"interface"`
}

// ---- Creating instances ----

// Create creates an instance without starting it.
func (c *Client) Create(ctx context.Context, opts CreateOptions) error {
	args, stdin, err := createArgs(opts)
	if err != nil {
		return err
	}
	_, err = c.runInput(ctx, stdin, args...)
	return err
}

// Validate has limactl check that the template (together with --param / --set) is valid, and
// returns its output.
func (c *Client) Validate(ctx context.Context, opts CreateOptions) (string, error) {
	args := []string{"validate"}
	args, err := appendParams(args, opts.Params)
	if err != nil {
		return "", err
	}
	for _, expr := range opts.Set {
		args = append(args, "--set="+expr)
	}

	locator, err := templateLocator(opts.Template)
	if opts.YAML != "" {
		// validate only takes a file or a URL, so custom content goes to a temporary file first.
		file, ferr := writeTemp("lima-validate-*.yaml", opts.YAML)
		if ferr != nil {
			return "", ferr
		}
		defer os.Remove(file)
		locator, err = file, nil
	}
	if err != nil {
		return "", err
	}
	out, err := c.runCombined(ctx, append(args, locator)...)
	return out, err
}

// TemplateYAML returns the content of a built-in template.
func (c *Client) TemplateYAML(ctx context.Context, name string) (string, error) {
	locator, err := templateLocator(name)
	if err != nil {
		return "", err
	}
	out, err := c.run(ctx, "template", "copy", locator, "-")
	return string(out), err
}

// CreateDefaults reads the template list, the available drivers and the default sizes from
// `limactl info`.
func (c *Client) CreateDefaults(ctx context.Context) (CreateDefaults, error) {
	out, err := c.run(ctx, "info")
	if err != nil {
		return CreateDefaults{}, err
	}
	defaults, err := parseCreateDefaults(out)
	if err != nil {
		return CreateDefaults{}, fmt.Errorf("limactl info: %w", err)
	}
	describeTemplates(defaults.Templates)
	return defaults, nil
}

func createArgs(opts CreateOptions) (args []string, stdin io.Reader, err error) {
	if err := ValidateName(opts.Name); err != nil {
		return nil, nil, err
	}
	if (opts.Template == "") == (opts.YAML == "") {
		return nil, nil, errors.New("exactly one of template and yaml must be set")
	}

	args = []string{"create", "--name=" + opts.Name}
	if args, err = appendTuning(args, opts.Tuning); err != nil {
		return nil, nil, err
	}
	for flag, value := range map[string]string{"--vm-type": opts.VMType, "--arch": opts.Arch, "--containerd": opts.Containerd} {
		if value == "" {
			continue
		}
		if !tokenRE.MatchString(value) {
			return nil, nil, fmt.Errorf("invalid value %q for %s", value, flag)
		}
	}
	// Appended in a fixed order, so that the generated command line is stable.
	if opts.VMType != "" {
		args = append(args, "--vm-type="+opts.VMType)
	}
	if opts.Arch != "" {
		args = append(args, "--arch="+opts.Arch)
	}
	if opts.Containerd != "" {
		args = append(args, "--containerd="+opts.Containerd)
	}
	if opts.Rosetta {
		args = append(args, "--rosetta")
	}
	if opts.Plain {
		args = append(args, "--plain")
	}
	for _, forward := range opts.PortForwards {
		if !portForwardRE.MatchString(forward) {
			return nil, nil, fmt.Errorf("invalid port forward %q", forward)
		}
		args = append(args, "--port-forward="+forward)
	}
	if args, err = appendParams(args, opts.Params); err != nil {
		return nil, nil, err
	}

	if opts.YAML != "" {
		return append(args, "-"), strings.NewReader(opts.YAML), nil
	}
	locator, err := templateLocator(opts.Template)
	if err != nil {
		return nil, nil, err
	}
	return append(args, locator), nil, nil
}

// appendTuning turns the size and mount settings into command-line arguments. Every value is
// written as --flag=value, so that a value starting with - is not taken for another flag.
func appendTuning(args []string, t Tuning) ([]string, error) {
	if t.CPUs < 0 || t.MemoryGiB < 0 || t.DiskGiB < 0 {
		return nil, errors.New("cpus, memory and disk must not be negative")
	}
	if t.CPUs > 0 {
		args = append(args, "--cpus="+strconv.Itoa(t.CPUs))
	}
	if t.MemoryGiB > 0 {
		args = append(args, "--memory="+formatFloat(t.MemoryGiB))
	}
	if t.DiskGiB > 0 {
		args = append(args, "--disk="+formatFloat(t.DiskGiB))
	}

	switch t.MountMode {
	case MountDefault:
	case MountNone:
		args = append(args, "--mount-none")
	case MountCustom:
		if len(t.Mounts) == 0 {
			return nil, errors.New("custom mount mode needs at least one directory")
		}
		for _, m := range t.Mounts {
			spec, err := mountSpec(m)
			if err != nil {
				return nil, err
			}
			args = append(args, "--mount-only="+spec)
		}
	default:
		return nil, fmt.Errorf("invalid mount mode %q", t.MountMode)
	}

	if t.MountType != "" {
		if !tokenRE.MatchString(t.MountType) {
			return nil, fmt.Errorf("invalid mount type %q", t.MountType)
		}
		args = append(args, "--mount-type="+t.MountType)
	}
	for _, network := range t.Networks {
		if !networkRE.MatchString(network) {
			return nil, fmt.Errorf("invalid network %q", network)
		}
		args = append(args, "--network="+network)
	}
	for _, expr := range t.Set {
		if strings.TrimSpace(expr) == "" {
			return nil, errors.New("empty --set expression")
		}
		args = append(args, "--set="+expr)
	}
	return args, nil
}

func mountSpec(m Mount) (string, error) {
	path := m.Path
	if !filepath.IsAbs(path) && path != "~" && !strings.HasPrefix(path, "~/") {
		return "", fmt.Errorf("mount path %q must be absolute or start with ~", path)
	}
	// --mount-only is a comma-separated list, so a comma in a path would split it; the colon
	// separates the :w suffix.
	if strings.ContainsAny(path, ",:") {
		return "", fmt.Errorf("mount path %q must not contain ',' or ':'", path)
	}
	if m.Writable {
		return path + ":w", nil
	}
	return path, nil
}

func appendParams(args []string, params map[string]string) ([]string, error) {
	keys := make([]string, 0, len(params))
	for key := range params {
		if !paramKeyRE.MatchString(key) {
			return nil, fmt.Errorf("invalid template parameter name %q", key)
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		args = append(args, "--param="+key+"="+params[key])
	}
	return args, nil
}

func templateLocator(name string) (string, error) {
	if !templateNameRE.MatchString(name) {
		return "", fmt.Errorf("invalid template name %q", name)
	}
	return "template:" + name, nil
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func parseCreateDefaults(data []byte) (CreateDefaults, error) {
	var info struct {
		Templates       []Template `json:"templates"`
		VMTypes         []string   `json:"vmTypes"`
		HostArch        string     `json:"hostArch"`
		DefaultTemplate struct {
			CPUs   int    `json:"cpus"`
			Memory string `json:"memory"`
			Disk   string `json:"disk"`
		} `json:"defaultTemplate"`
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return CreateDefaults{}, err
	}

	defaults := CreateDefaults{
		Templates: []Template{},
		VMTypes:   info.VMTypes,
		HostArch:  info.HostArch,
		CPUs:      info.DefaultTemplate.CPUs,
		MemoryGiB: parseGiB(info.DefaultTemplate.Memory),
		DiskGiB:   parseGiB(info.DefaultTemplate.Disk),
	}
	if defaults.VMTypes == nil {
		defaults.VMTypes = []string{}
	}
	for _, t := range info.Templates {
		// Names starting with _ are fragments for other templates to include (_default/mounts,
		// _images/...); no instance can be created from them alone.
		if strings.HasPrefix(t.Name, "_") {
			continue
		}
		defaults.Templates = append(defaults.Templates, t)
	}
	return defaults, nil
}

// parseGiB converts a size such as "4GiB" or "512MiB" to GiB; it returns 0 for what it cannot
// parse.
func parseGiB(s string) float64 {
	units := []struct {
		suffix string
		factor float64
	}{{"TiB", 1024}, {"GiB", 1}, {"MiB", 1.0 / 1024}, {"KiB", 1.0 / (1024 * 1024)}}
	for _, u := range units {
		if number, ok := strings.CutSuffix(s, u.suffix); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
			if err != nil {
				return 0
			}
			return v * u.factor
		}
	}
	return 0
}

// ---- Other operations on an instance ----

// Protect protects the instance, which makes `limactl delete` refuse to delete it; enable set
// to false removes the protection.
func (c *Client) Protect(ctx context.Context, name string, enable bool) error {
	sub := "protect"
	if !enable {
		sub = "unprotect"
	}
	return c.runNamed(ctx, sub, name)
}

// Clone copies oldName into a new instance called newName.
func (c *Client) Clone(ctx context.Context, oldName, newName string) error {
	return c.runNamed(ctx, "clone", oldName, newName)
}

// Rename renames the instance.
func (c *Client) Rename(ctx context.Context, oldName, newName string) error {
	return c.runNamed(ctx, "rename", oldName, newName)
}

// FactoryReset returns the instance to the state it was created in; every change on its disk
// is lost.
func (c *Client) FactoryReset(ctx context.Context, name string) error {
	return c.runNamed(ctx, "factory-reset", name)
}

// Autostart sets whether the instance starts when the user logs in.
func (c *Client) Autostart(ctx context.Context, name string, enable bool) error {
	action := "enable"
	if !enable {
		action = "disable"
	}
	if err := ValidateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "autostart", action, name)
	return err
}

// Edit changes the size and mounts of the instance, which has to be stopped.
func (c *Client) Edit(ctx context.Context, name string, t Tuning) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	args, err := appendTuning([]string{"edit"}, t)
	if err != nil {
		return err
	}
	if len(args) == 1 {
		return errors.New("nothing to change")
	}
	_, err = c.run(ctx, append(args, name)...)
	return err
}

// Tunnel opens a SOCKS tunnel into the network of the instance and returns the instructions
// limactl prints. The tunnel is kept up by a background ssh process that limactl starts; it
// ends when the instance stops.
func (c *Client) Tunnel(ctx context.Context, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	out, err := c.run(ctx, "tunnel", name)
	return string(out), err
}

// Screenshot saves what the display of the instance shows as a PNG file.
func (c *Client) Screenshot(ctx context.Context, name, output string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if !filepath.IsAbs(output) || filepath.Ext(output) != ".png" {
		return fmt.Errorf("screenshot output %q must be an absolute .png path", output)
	}
	_, err := c.run(ctx, "screenshot", "--output="+output, name)
	return err
}

// Copy copies files between the host and instances; a path inside an instance is written as
// "instance:path".
func (c *Client) Copy(ctx context.Context, sources []string, target string, recursive bool) (string, error) {
	if len(sources) == 0 || target == "" {
		return "", errors.New("copy needs at least one source and a target")
	}
	args := []string{"copy"}
	if recursive {
		args = append(args, "--recursive")
	}
	// Everything after -- is a path, so a file name starting with - is not taken for a flag.
	args = append(args, "--")
	for _, path := range append(append([]string{}, sources...), target) {
		if path == "" {
			return "", errors.New("copy paths must not be empty")
		}
		args = append(args, path)
	}
	return c.runCombined(ctx, args...)
}

// ShellCommand returns the full command line that opens an interactive shell in the instance,
// for an external terminal to run.
func (c *Client) ShellCommand(name string) ([]string, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	return []string{c.bin, "shell", name}, nil
}

// ---- Snapshots ----

// SnapshotList returns the table printed by `limactl snapshot list`.
func (c *Client) SnapshotList(ctx context.Context, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	out, err := c.run(ctx, "snapshot", "list", name)
	return string(out), err
}

// SnapshotTags returns the names of the snapshots the instance has.
func (c *Client) SnapshotTags(ctx context.Context, name string) ([]string, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	out, err := c.run(ctx, "snapshot", "list", "--quiet", name)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// Snapshot runs create, apply or delete on a snapshot.
func (c *Client) Snapshot(ctx context.Context, action, name, tag string) error {
	switch action {
	case "create", "apply", "delete":
	default:
		return fmt.Errorf("invalid snapshot action %q", action)
	}
	if err := ValidateName(name); err != nil {
		return err
	}
	if !resourceNameRE.MatchString(tag) {
		return fmt.Errorf("invalid snapshot tag %q", tag)
	}
	_, err := c.run(ctx, "snapshot", action, "--tag="+tag, name)
	return err
}

// ---- Disks ----

// Disks returns the standalone disks that Lima manages.
func (c *Client) Disks(ctx context.Context) ([]Disk, error) {
	out, err := c.run(ctx, "disk", "list", "--json")
	if err != nil {
		return nil, err
	}
	disks := []Disk{}
	if err := decodeStream(out, &disks); err != nil {
		return nil, fmt.Errorf("limactl disk list: %w", err)
	}
	return disks, nil
}

// DiskCreate creates a disk; an empty format means the default of limactl.
func (c *Client) DiskCreate(ctx context.Context, name, size, format string) error {
	if err := validateResource("disk", name); err != nil {
		return err
	}
	if !sizeRE.MatchString(size) {
		return fmt.Errorf("invalid disk size %q", size)
	}
	args := []string{"disk", "create", "--size=" + size}
	if format != "" {
		if !tokenRE.MatchString(format) {
			return fmt.Errorf("invalid disk format %q", format)
		}
		args = append(args, "--format="+format)
	}
	_, err := c.run(ctx, append(args, name)...)
	return err
}

// DiskResize changes the size of a disk.
func (c *Client) DiskResize(ctx context.Context, name, size string) error {
	if err := validateResource("disk", name); err != nil {
		return err
	}
	if !sizeRE.MatchString(size) {
		return fmt.Errorf("invalid disk size %q", size)
	}
	_, err := c.run(ctx, "disk", "resize", "--size="+size, name)
	return err
}

// DiskDelete deletes a disk; with force it is deleted even while an instance uses it.
func (c *Client) DiskDelete(ctx context.Context, name string, force bool) error {
	if err := validateResource("disk", name); err != nil {
		return err
	}
	args := []string{"disk", "delete"}
	if force {
		args = append(args, "--force")
	}
	_, err := c.run(ctx, append(args, name)...)
	return err
}

// DiskUnlock removes a stale in-use lock from a disk.
func (c *Client) DiskUnlock(ctx context.Context, name string) error {
	if err := validateResource("disk", name); err != nil {
		return err
	}
	_, err := c.run(ctx, "disk", "unlock", name)
	return err
}

// DiskImport imports an existing disk image file as a Lima disk.
func (c *Client) DiskImport(ctx context.Context, name, file string) error {
	if err := validateResource("disk", name); err != nil {
		return err
	}
	if !filepath.IsAbs(file) {
		return fmt.Errorf("disk image path %q must be absolute", file)
	}
	_, err := c.run(ctx, "disk", "import", name, file)
	return err
}

// ---- Networks ----

// Networks returns the networks defined in Lima.
func (c *Client) Networks(ctx context.Context) ([]Network, error) {
	out, err := c.run(ctx, "network", "list", "--json")
	if err != nil {
		return nil, err
	}
	networks := []Network{}
	if err := decodeStream(out, &networks); err != nil {
		return nil, fmt.Errorf("limactl network list: %w", err)
	}
	return networks, nil
}

// NetworkCreate creates a network.
func (c *Client) NetworkCreate(ctx context.Context, opts NetworkOptions) error {
	if err := validateResource("network", opts.Name); err != nil {
		return err
	}
	args := []string{"network", "create"}
	for _, kv := range []struct{ flag, value string }{
		{"--mode", opts.Mode}, {"--gateway", opts.Gateway}, {"--interface", opts.Interface},
	} {
		if kv.value == "" {
			continue
		}
		if !networkValueRE.MatchString(kv.value) {
			return fmt.Errorf("invalid value %q for %s", kv.value, kv.flag)
		}
		args = append(args, kv.flag+"="+kv.value)
	}
	_, err := c.run(ctx, append(args, opts.Name)...)
	return err
}

// NetworkDelete deletes a network. limactl currently insists on --force.
func (c *Client) NetworkDelete(ctx context.Context, name string) error {
	if err := validateResource("network", name); err != nil {
		return err
	}
	_, err := c.run(ctx, "network", "delete", "--force", name)
	return err
}

// ---- Maintenance and diagnostics ----

// Prune removes objects that are no longer needed, such as the download cache; with
// keepReferred, objects that an instance or a template still refers to are kept.
func (c *Client) Prune(ctx context.Context, keepReferred bool) (string, error) {
	args := []string{"prune"}
	if keepReferred {
		args = append(args, "--keep-referred")
	}
	return c.runCombined(ctx, args...)
}

// InfoJSON returns the raw JSON of `limactl info`.
func (c *Client) InfoJSON(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "info")
	return string(out), err
}

// Sudoers returns the content that belongs in /etc/sudoers.d/lima.
func (c *Client) Sudoers(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "sudoers")
	return string(out), err
}

// SudoersCheck checks whether the existing sudoers file matches the network configuration, and
// returns the output of limactl.
func (c *Client) SudoersCheck(ctx context.Context) (string, error) {
	return c.runCombined(ctx, "sudoers", "--check")
}

// ---- Helpers ----

func (c *Client) runNamed(ctx context.Context, sub string, names ...string) error {
	for _, name := range names {
		if err := ValidateName(name); err != nil {
			return err
		}
	}
	_, err := c.run(ctx, append([]string{sub}, names...)...)
	return err
}

// runInput is run with stdin connected to the standard input of the child process.
func (c *Client) runInput(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := c.command(ctx, args...)
	var stdout bytes.Buffer
	stderr := &tailBuffer{max: stderrTailBytes}
	cmd.Stdin = stdin
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("limactl %s: %w", args[0], ctx.Err())
		}
		return nil, commandError(args[0], err, stderr.String())
	}
	return stdout.Bytes(), nil
}

// runCombined is for commands whose result is mostly in their log: on success it returns
// standard output and standard error together.
func (c *Client) runCombined(ctx context.Context, args ...string) (string, error) {
	cmd := c.command(ctx, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("limactl %s: %w", args[0], ctx.Err())
		}
		return out.String(), commandError(args[0], err, tail(out.String(), stderrTailBytes))
	}
	return out.String(), nil
}

func validateResource(kind, name string) error {
	if !resourceNameRE.MatchString(name) {
		return fmt.Errorf("invalid %s name %q", kind, name)
	}
	return nil
}

// decodeStream decodes a sequence of JSON objects into *[]T.
func decodeStream[T any](data []byte, out *[]T) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var item T
		err := dec.Decode(&item)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		*out = append(*out, item)
	}
}

func writeTemp(pattern, content string) (string, error) {
	file, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("create temp file: %w", err)
	}
	defer file.Close()
	if _, err := file.WriteString(content); err != nil {
		os.Remove(file.Name())
		return "", fmt.Errorf("write temp file: %w", err)
	}
	return file.Name(), nil
}

func tail(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}
