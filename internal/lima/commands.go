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

// 挂载方式：沿用模板默认、不挂载、只挂载指定目录。
const (
	MountDefault = ""
	MountNone    = "none"
	MountCustom  = "custom"
)

var (
	// 模板名形如 docker、fedora-45、experimental/rke2。
	templateNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(?:/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)
	// vmType、arch、mountType、containerd 模式这类枚举值。
	tokenRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+.-]*$`)
	// 网络名形如 vzNAT、lima:shared。
	networkRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:_.-]*$`)
	// 端口转发形如 8080:80、127.0.0.1:9090:9090,static=true。
	portForwardRE = regexp.MustCompile(`^[A-Za-z0-9.:\[\],=_-]+$`)
	paramKeyRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// 磁盘和网络的名字。
	resourceNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// 容量形如 10G、10GiB、512M。
	sizeRE = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?[A-Za-z]{0,3}$`)
	// 网络的模式、网关（形如 192.168.42.1/24）和网卡名。
	networkValueRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)
)

// Mount 是要挂载进虚拟机的一个宿主机目录。
type Mount struct {
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
}

// Tuning 是 create / edit / clone 共用的规格与挂载参数；零值表示不修改。
type Tuning struct {
	CPUs      int     `json:"cpus"`
	MemoryGiB float64 `json:"memoryGiB"`
	DiskGiB   float64 `json:"diskGiB"`
	// MountMode 取 MountDefault / MountNone / MountCustom；为 MountCustom 时使用 Mounts。
	MountMode string  `json:"mountMode"`
	Mounts    []Mount `json:"mounts"`
	MountType string  `json:"mountType"`
	// Networks 是额外的网络，例如 vzNAT、lima:shared。
	Networks []string `json:"networks"`
	// Set 是 yq 表达式，对应 --set。
	Set []string `json:"set"`
}

// CreateOptions 描述要新建的实例。Template 和 YAML 二选一。
type CreateOptions struct {
	Name string `json:"name"`
	// Template 是内置模板名，例如 docker。
	Template string `json:"template"`
	// YAML 是自定义模板的完整内容，经标准输入交给 limactl。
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

// Template 是 limactl 自带的一个模板。
type Template struct {
	Name     string `json:"name"`
	Location string `json:"location"`
	// Category 和 Description 取自 Lima 随模板附带的 README；找不到时为空。
	Category    string `json:"category"`
	Description string `json:"description"`
	// Recommended 表示 README 把它标成了重点支持的模板（Tier 1）。
	Recommended bool `json:"recommended"`
}

// CreateDefaults 是新建向导需要的环境信息。
type CreateDefaults struct {
	Templates []Template `json:"templates"`
	VMTypes   []string   `json:"vmTypes"`
	HostArch  string     `json:"hostArch"`
	CPUs      int        `json:"cpus"`
	MemoryGiB float64    `json:"memoryGiB"`
	DiskGiB   float64    `json:"diskGiB"`
}

// Disk 是 `limactl disk list --json` 的一行。
type Disk struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	Format     string `json:"format"`
	Dir        string `json:"dir"`
	Instance   string `json:"instance"`
	MountPoint string `json:"mountPoint"`
}

// Network 是 `limactl network list --json` 的一行。
type Network struct {
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	Gateway   string `json:"gateway"`
	Netmask   string `json:"netmask"`
	DHCPEnd   string `json:"dhcpEnd"`
	Interface string `json:"interface"`
}

// NetworkOptions 描述要新建的网络。
type NetworkOptions struct {
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	Gateway   string `json:"gateway"`
	Interface string `json:"interface"`
}

// ---- 新建实例 ----

// Create 新建实例但不启动。
func (c *Client) Create(ctx context.Context, opts CreateOptions) error {
	args, stdin, err := createArgs(opts)
	if err != nil {
		return err
	}
	_, err = c.runInput(ctx, stdin, args...)
	return err
}

// Validate 让 limactl 检查模板（连同 --param / --set）是否合法，返回它的输出。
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
		// validate 只接受文件或 URL，自定义内容先落到临时文件。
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

// TemplateYAML 返回内置模板的内容。
func (c *Client) TemplateYAML(ctx context.Context, name string) (string, error) {
	locator, err := templateLocator(name)
	if err != nil {
		return "", err
	}
	out, err := c.run(ctx, "template", "copy", locator, "-")
	return string(out), err
}

// CreateDefaults 从 `limactl info` 里取出模板列表、可用驱动和默认规格。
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
	// 按固定顺序追加，保证生成的命令行稳定。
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

// appendTuning 把规格与挂载参数转成命令行参数。所有值都用 --flag=value 的形式，
// 这样即使值以 - 开头也不会被当成另一个参数。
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
	// --mount-only 是逗号分隔的列表，路径里的逗号会被拆开；冒号用来分隔 :w 后缀。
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
		// 以 _ 开头的是给其他模板引用的片段（_default/mounts、_images/...），不能单独创建实例。
		if strings.HasPrefix(t.Name, "_") {
			continue
		}
		defaults.Templates = append(defaults.Templates, t)
	}
	return defaults, nil
}

// parseGiB 把 "4GiB"、"512MiB" 这样的容量换算成 GiB；无法识别时返回 0。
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

// ---- 实例上的其他操作 ----

// Protect 保护实例，使 `limactl delete` 拒绝删除它；enable 为 false 时取消保护。
func (c *Client) Protect(ctx context.Context, name string, enable bool) error {
	sub := "protect"
	if !enable {
		sub = "unprotect"
	}
	return c.runNamed(ctx, sub, name)
}

// Clone 把 oldName 复制成一个新实例 newName。
func (c *Client) Clone(ctx context.Context, oldName, newName string) error {
	return c.runNamed(ctx, "clone", oldName, newName)
}

// Rename 重命名实例。
func (c *Client) Rename(ctx context.Context, oldName, newName string) error {
	return c.runNamed(ctx, "rename", oldName, newName)
}

// FactoryReset 把实例恢复到刚创建时的状态，磁盘上的改动全部丢失。
func (c *Client) FactoryReset(ctx context.Context, name string) error {
	return c.runNamed(ctx, "factory-reset", name)
}

// Autostart 设置实例是否随系统登录自动启动。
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

// Edit 修改实例的规格与挂载；实例需要处于停止状态。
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

// Tunnel 建立到实例网络的 SOCKS 隧道，返回 limactl 给出的使用说明。
// 隧道由 limactl 拉起的后台 ssh 进程维持，实例停止后自动结束。
func (c *Client) Tunnel(ctx context.Context, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	out, err := c.run(ctx, "tunnel", name)
	return string(out), err
}

// Screenshot 把实例显示器的画面保存为 PNG 文件。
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

// Copy 在宿主机和实例之间拷贝文件；实例里的路径写成 "实例名:路径"。
func (c *Client) Copy(ctx context.Context, sources []string, target string, recursive bool) (string, error) {
	if len(sources) == 0 || target == "" {
		return "", errors.New("copy needs at least one source and a target")
	}
	args := []string{"copy"}
	if recursive {
		args = append(args, "--recursive")
	}
	// -- 之后的内容一律按路径处理，避免以 - 开头的文件名被当成参数。
	args = append(args, "--")
	for _, path := range append(append([]string{}, sources...), target) {
		if path == "" {
			return "", errors.New("copy paths must not be empty")
		}
		args = append(args, path)
	}
	return c.runCombined(ctx, args...)
}

// ShellCommand 返回进入实例交互式 shell 的完整命令行，供外部终端执行。
func (c *Client) ShellCommand(name string) ([]string, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	return []string{c.bin, "shell", name}, nil
}

// ---- 快照 ----

// SnapshotList 返回 `limactl snapshot list` 的表格输出。
func (c *Client) SnapshotList(ctx context.Context, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	out, err := c.run(ctx, "snapshot", "list", name)
	return string(out), err
}

// SnapshotTags 返回实例已有的快照名。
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

// Snapshot 对快照执行 create / apply / delete。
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

// ---- 磁盘 ----

// Disks 返回 Lima 管理的独立磁盘。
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

// DiskCreate 新建磁盘；format 为空时用 limactl 的默认格式。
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

// DiskResize 调整磁盘容量。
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

// DiskDelete 删除磁盘；force 为 true 时即使被实例占用也删除。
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

// DiskUnlock 解除磁盘上残留的占用锁。
func (c *Client) DiskUnlock(ctx context.Context, name string) error {
	if err := validateResource("disk", name); err != nil {
		return err
	}
	_, err := c.run(ctx, "disk", "unlock", name)
	return err
}

// DiskImport 把已有的磁盘镜像文件导入为 Lima 磁盘。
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

// ---- 网络 ----

// Networks 返回 Lima 的网络定义。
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

// NetworkCreate 新建网络。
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

// NetworkDelete 删除网络。limactl 目前要求必须带 --force。
func (c *Client) NetworkDelete(ctx context.Context, name string) error {
	if err := validateResource("network", name); err != nil {
		return err
	}
	_, err := c.run(ctx, "network", "delete", "--force", name)
	return err
}

// ---- 维护与诊断 ----

// Prune 清理下载缓存等不再需要的对象；keepReferred 为 true 时保留仍被实例或模板引用的对象。
func (c *Client) Prune(ctx context.Context, keepReferred bool) (string, error) {
	args := []string{"prune"}
	if keepReferred {
		args = append(args, "--keep-referred")
	}
	return c.runCombined(ctx, args...)
}

// InfoJSON 返回 `limactl info` 的原始 JSON。
func (c *Client) InfoJSON(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "info")
	return string(out), err
}

// Sudoers 返回应写入 /etc/sudoers.d/lima 的内容。
func (c *Client) Sudoers(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "sudoers")
	return string(out), err
}

// SudoersCheck 检查现有的 sudoers 文件是否与网络配置一致，返回 limactl 的输出。
func (c *Client) SudoersCheck(ctx context.Context) (string, error) {
	return c.runCombined(ctx, "sudoers", "--check")
}

// ---- 辅助 ----

func (c *Client) runNamed(ctx context.Context, sub string, names ...string) error {
	for _, name := range names {
		if err := ValidateName(name); err != nil {
			return err
		}
	}
	_, err := c.run(ctx, append([]string{sub}, names...)...)
	return err
}

// runInput 与 run 相同，但把 stdin 接到子进程的标准输入。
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

// runCombined 用于结果主要写在日志里的命令：成功时把标准输出和标准错误一起返回。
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

// decodeStream 把依次排列的 JSON 对象解码进 *[]T。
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
