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

// An app started from Finder does not get the PATH configured in the shell, so the usual
// places limactl is installed in are listed here as a fallback. They are also added to the PATH
// of child processes, so that limactl finds ssh and its other dependencies.
var unixFallbackDirs = []string{
	"/opt/homebrew/bin",
	"/usr/local/bin",
	"/usr/bin",
	"/bin",
	"/usr/sbin",
	"/sbin",
}

// fallbackDirs returns the fallback directories for an operating system. On Windows a GUI
// program gets the complete PATH and needs no fallback.
func fallbackDirs(goos string) []string {
	if goos == "windows" {
		return nil
	}
	return unixFallbackDirs
}

// ErrNotFound reports that limactl is not in PATH, not in the usual install locations and not
// in the directory the app downloads Lima to.
var ErrNotFound = errors.New("limactl not found")

// Instance names follow Lima's own rule: they start and end with a letter or digit, with . _ -
// allowed as separators in between. A name is validated before it is passed to limactl, so that
// one starting with - is not taken for a command-line flag.
var instanceNameRE = regexp.MustCompile(`^[A-Za-z0-9]+(?:[._-][A-Za-z0-9]+)*$`)

// StartTimeout is how long to wait for an instance to finish starting; it is passed as is to
// `limactl start --timeout`.
const StartTimeout = 30 * time.Minute

// Only this many trailing bytes of stderr are kept for error messages.
const stderrTailBytes = 4096

// Client operates Lima through the limactl executable.
type Client struct {
	bin string
	env []string
}

// NewClient looks for limactl (see FindBinary) and returns a working Client, or ErrNotFound
// when there is none.
func NewClient(managedDir string) (*Client, error) {
	bin, err := FindBinary(managedDir)
	if err != nil {
		return nil, err
	}
	return NewClientWithBinary(bin), nil
}

// NewClientWithBinary uses the limactl at the given path.
func NewClientWithBinary(bin string) *Client {
	return &Client{bin: bin, env: buildEnv(os.Environ(), filepath.Dir(bin))}
}

// Binary returns the path of the limactl in use.
func (c *Client) Binary() string { return c.bin }

// Env returns a copy of the environment limactl is run with (PATH already completed).
func (c *Client) Env() []string { return append([]string(nil), c.env...) }

// FindBinary looks for limactl in PATH, then in the usual install locations, then in
// managedDir. managedDir is the directory holding the Lima that the app downloaded itself (see
// Install); it is skipped when empty. It comes last so that a Lima the user installed always
// wins.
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

// buildEnv adds the directory of limactl and the fallback directories to PATH in the given
// environment, skipping the ones already there.
func buildEnv(environ []string, binDir string) []string {
	return buildEnvFor(runtime.GOOS, environ, binDir)
}

func buildEnvFor(goos string, environ []string, binDir string) []string {
	const prefix = "PATH="
	var current string
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		key, value, _ := strings.Cut(kv, "=")
		// Environment variable names are case-insensitive on Windows, where it is usually spelled
		// Path.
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

// ValidateName checks that an instance name is valid.
func ValidateName(name string) error {
	if !instanceNameRE.MatchString(name) {
		return fmt.Errorf("invalid instance name %q", name)
	}
	return nil
}

// Version returns the version of limactl, for example "2.3.0".
func (c *Client) Version(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "--version")
	if err != nil {
		return "", err
	}
	// The output looks like "limactl version 2.3.0".
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", fmt.Errorf("limactl --version: empty output")
	}
	return fields[len(fields)-1], nil
}

// List returns all instances, or an empty slice when there are none.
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

// Start starts an existing instance. `limactl start NAME` would create one from the default
// template if it did not exist, so the instance is checked to exist first.
func (c *Client) Start(ctx context.Context, name string) error {
	if err := c.requireExisting(ctx, name); err != nil {
		return err
	}
	// limactl itself waits 10 minutes by default. A first start downloads the image and runs the
	// provision scripts, which often takes longer.
	_, err := c.run(ctx, "start", "--timeout="+StartTimeout.String(), name)
	return err
}

// Stop stops the instance; with force it is stopped forcibly.
func (c *Client) Stop(ctx context.Context, name string, force bool) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, withForce("stop", force, name)...)
	return err
}

// Restart restarts the instance.
func (c *Client) Restart(ctx context.Context, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "restart", name)
	return err
}

// Delete deletes the instance and its disk; with force, processes that are still running are
// killed first.
func (c *Client) Delete(ctx context.Context, name string, force bool) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, withForce("delete", force, name)...)
	return err
}

// Watch runs `limactl watch --json` and hands every event to handler until the process exits
// or ctx is cancelled, in which case it returns ctx.Err().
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

// command builds a limactl child process; --tty=false turns off every interactive prompt.
func (c *Client) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.bin, append([]string{"--tty=false"}, args...)...)
	cmd.Env = c.env
	// The process is killed when ctx is cancelled; WaitDelay keeps Wait from blocking forever on a
	// leftover child process that holds the pipes open.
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

// parseInstances parses the output of `limactl list --format json`: one JSON object per
// instance, one after another. An object carries the whole config and can be long, so it is
// decoded as a stream with a Decoder and not scanned line by line.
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

// readEvents reads the event stream line by line. Lines that are not JSON (for example
// "Watching for events...") and lines that cannot be parsed are skipped.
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

// tailBuffer is an io.Writer that keeps only the last max bytes; it captures the end of
// stderr.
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
