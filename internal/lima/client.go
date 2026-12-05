package lima

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const binaryName = "limactl"

// 从 Finder 启动的应用拿不到 shell 里配置的 PATH，这里列出 limactl 的常见安装位置作为兜底，
// 同时也补进子进程的 PATH，保证 limactl 能找到 ssh 等依赖。
var unixFallbackDirs = []string{
	"/opt/homebrew/bin",
	"/usr/local/bin",
	"/usr/bin",
	"/bin",
	"/usr/sbin",
	"/sbin",
}

// fallbackDirs 返回指定系统上的兜底目录。Windows 上图形程序拿到的就是完整的 PATH，不需要兜底。
func fallbackDirs(goos string) []string {
	if goos == "windows" {
		return nil
	}
	return unixFallbackDirs
}

// ErrNotFound 表示在 PATH、常见安装位置和应用自己的下载目录里都没有找到 limactl。
var ErrNotFound = errors.New("limactl not found")

// 实例名规则与 Lima 自身一致：字母数字开头结尾，中间允许用 . _ - 分隔。
// 校验后再传给 limactl，避免以 - 开头的名字被当成命令行参数。
var instanceNameRE = regexp.MustCompile(`^[A-Za-z0-9]+(?:[._-][A-Za-z0-9]+)*$`)

// StartTimeout 是等待实例启动完成的最长时间，会原样传给 `limactl start --timeout`。
const StartTimeout = 30 * time.Minute

// stderr 只保留末尾这么多字节用于报错。
const stderrTailBytes = 4096

// Client 通过 limactl 可执行文件操作 Lima。
type Client struct {
	bin string
	env []string
}

// NewClient 查找 limactl（见 FindBinary）并返回可用的 Client；找不到时返回 ErrNotFound。
func NewClient(managedDir string) (*Client, error) {
	bin, err := FindBinary(managedDir)
	if err != nil {
		return nil, err
	}
	return NewClientWithBinary(bin), nil
}

// NewClientWithBinary 使用指定路径的 limactl。
func NewClientWithBinary(bin string) *Client {
	return &Client{bin: bin, env: buildEnv(os.Environ(), filepath.Dir(bin))}
}

// Binary 返回正在使用的 limactl 路径。
func (c *Client) Binary() string { return c.bin }

// Env 返回运行 limactl 时使用的环境变量（已经补全了 PATH）的副本。
func (c *Client) Env() []string { return append([]string(nil), c.env...) }

// FindBinary 依次在 PATH、常见安装位置和 managedDir 里查找 limactl。
// managedDir 是应用自己下载的 Lima 所在的目录（见 Install），为空时不查；
// 排在最后，是为了让用户自己安装的 Lima 始终优先。
func FindBinary(managedDir string) (string, error) {
	if p, err := exec.LookPath(binaryName); err == nil {
		return p, nil
	}
	for _, dir := range fallbackDirs(runtime.GOOS) {
		if p := filepath.Join(dir, executableName(runtime.GOOS)); isExecutable(p) {
			return p, nil
		}
	}
	if p, ok := InstalledBinary(managedDir); ok {
		return p, nil
	}
	return "", ErrNotFound
}

// buildEnv 在原有环境变量基础上，把 limactl 所在目录和兜底目录补进 PATH（已有的不重复添加）。
func buildEnv(environ []string, binDir string) []string {
	return buildEnvFor(runtime.GOOS, environ, binDir)
}

func buildEnvFor(goos string, environ []string, binDir string) []string {
	const prefix = "PATH="
	var current string
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		key, value, _ := strings.Cut(kv, "=")
		// Windows 的环境变量名不区分大小写，系统里通常写作 Path。
		if key == "PATH" || (goos == "windows" && strings.EqualFold(key, "PATH")) {
			current = value
			continue
		}
		env = append(env, kv)
	}

	seen := map[string]bool{}
	var dirs []string
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	for _, dir := range filepath.SplitList(current) {
		add(dir)
	}
	add(binDir)
	for _, dir := range fallbackDirs(goos) {
		add(dir)
	}
	return append(env, prefix+strings.Join(dirs, string(os.PathListSeparator)))
}

// ValidateName 检查实例名是否合法。
func ValidateName(name string) error {
	if !instanceNameRE.MatchString(name) {
		return fmt.Errorf("invalid instance name %q", name)
	}
	return nil
}

// Version 返回 limactl 的版本号，例如 "2.3.0"。
func (c *Client) Version(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "--version")
	if err != nil {
		return "", err
	}
	// 输出形如 "limactl version 2.3.0"
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", fmt.Errorf("limactl --version: empty output")
	}
	return fields[len(fields)-1], nil
}

// List 返回所有实例；没有实例时返回空切片。
func (c *Client) List(ctx context.Context) ([]Instance, error) {
	out, err := c.run(ctx, "list", "--format", "json")
	if err != nil {
		return nil, err
	}
	instances, err := parseInstances(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("limactl list: %w", err)
	}
	return instances, nil
}

// Start 启动一个已存在的实例。
// `limactl start NAME` 在实例不存在时会用默认模板新建一个，所以这里先确认实例存在。
func (c *Client) Start(ctx context.Context, name string) error {
	if err := c.requireExisting(ctx, name); err != nil {
		return err
	}
	// limactl 自己默认只等 10 分钟；首次启动要下载镜像、跑 provision 脚本，经常不够。
	_, err := c.run(ctx, "start", "--timeout="+StartTimeout.String(), name)
	return err
}

// Stop 停止实例；force 为 true 时强制停止。
func (c *Client) Stop(ctx context.Context, name string, force bool) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, withForce("stop", force, name)...)
	return err
}

// Restart 重启实例。
func (c *Client) Restart(ctx context.Context, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "restart", name)
	return err
}

// Delete 删除实例及其磁盘；force 为 true 时会先强制结束仍在运行的进程。
func (c *Client) Delete(ctx context.Context, name string, force bool) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, withForce("delete", force, name)...)
	return err
}

// Watch 运行 `limactl watch --json` 并把每个事件交给 handler，直到进程退出或 ctx 取消。
// ctx 取消时返回 ctx.Err()。
func (c *Client) Watch(ctx context.Context, handler func(Event)) error {
	cmd := c.command(ctx, "watch", "--json")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("limactl watch: %w", err)
	}
	stderr := &tailBuffer{max: stderrTailBytes}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("limactl watch: %w", err)
	}

	readErr := readEvents(stdout, handler)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if readErr != nil {
		return fmt.Errorf("limactl watch: %w", readErr)
	}
	if waitErr != nil {
		return commandError("watch", waitErr, stderr.String())
	}
	return nil
}

func (c *Client) requireExisting(ctx context.Context, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	instances, err := c.List(ctx)
	if err != nil {
		return err
	}
	for _, inst := range instances {
		if inst.Name == name {
			return nil
		}
	}
	return fmt.Errorf("instance %q does not exist", name)
}

// command 构造 limactl 子进程；--tty=false 关闭所有交互式提示。
func (c *Client) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.bin, append([]string{"--tty=false"}, args...)...)
	cmd.Env = c.env
	// ctx 取消后进程会被杀掉；WaitDelay 防止残留的子进程占着管道导致 Wait 一直不返回。
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	return c.runInput(ctx, nil, args...)
}

func withForce(sub string, force bool, name string) []string {
	if force {
		return []string{sub, "--force", name}
	}
	return []string{sub, name}
}

func commandError(sub string, err error, stderr string) error {
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return fmt.Errorf("limactl %s: %w", sub, err)
	}
	return fmt.Errorf("limactl %s: %w: %s", sub, err, stderr)
}

// parseInstances 解析 `limactl list --format json` 的输出：每个实例一个 JSON 对象，依次排列。
// 单个对象带着完整 config，可能很长，所以用 Decoder 流式解析而不是按行扫描。
func parseInstances(r io.Reader) ([]Instance, error) {
	instances := []Instance{}
	dec := json.NewDecoder(r)
	for {
		var inst Instance
		err := dec.Decode(&inst)
		if errors.Is(err, io.EOF) {
			return instances, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode instance: %w", err)
		}
		instances = append(instances, inst)
	}
}

// readEvents 逐行读取事件流。非 JSON 的行（例如 "Watching for events..."）和无法解析的行直接跳过。
func readEvents(r io.Reader, handler func(Event)) error {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if ev, ok := parseEvent(line); ok {
			handler(ev)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func parseEvent(line []byte) (Event, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return Event{}, false
	}
	var ev Event
	if err := json.Unmarshal(line, &ev); err != nil || ev.Instance == "" {
		return Event{}, false
	}
	return ev, true
}

// tailBuffer 是只保留末尾 max 字节的 io.Writer，用来截取 stderr 的最后一段。
type tailBuffer struct {
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.buf) }
