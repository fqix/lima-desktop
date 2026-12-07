// Package limatest provides a fake limactl, so that tests can check the commands that are run
// without touching real VMs.
package limatest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The fake limactl is controlled by the files in its own directory:
//
//	list.json         standard output of `list`
//	events.ndjson     standard output of `watch`
//	watch-block       when present, `watch` does not exit after printing the events
//	stdout            standard output of every other command
//	                  (`shell <instance>` without a command is an interactive echo program,
//	                  for testing the embedded terminal)
//	fail              when present, commands other than --version / list / watch exit with
//	                  status 1 and the content of the file goes to standard error
//	fail-<subcommand> the same, for that one subcommand only (for example fail-create)
//	calls.log         gets one line of arguments per call
//	stdin.log         what the latest call read from standard input
const script = `#!/bin/sh
dir=$(dirname "$0")
echo "$*" >> "$dir/calls.log"
[ "$1" = "--tty=false" ] && shift
sub=$1
generic() {
  cat > "$dir/stdin.log"
  for f in "$dir/fail" "$dir/fail-$sub"; do
    if [ -f "$f" ]; then
      cat "$f" >&2
      exit 1
    fi
  done
  [ -f "$dir/stdout" ] && cat "$dir/stdout"
  return 0
}
case "$1" in
  --version)
    echo "limactl version 9.9.9"
    ;;
  list)
    [ -f "$dir/list.json" ] && cat "$dir/list.json"
    ;;
  watch)
    echo "Watching for events..."
    [ -f "$dir/events.ndjson" ] && cat "$dir/events.ndjson"
    [ -f "$dir/watch-block" ] && exec sleep 60
    ;;
  shell)
    if [ $# -le 2 ]; then
      echo "fake shell for $2"
      while IFS= read -r line; do
        [ "$line" = "exit" ] && break
        echo "got:$line"
      done
      exit 0
    fi
    generic
    ;;
  *)
    generic
    ;;
esac
exit 0
`

// Fake is a fake limactl installed in a temporary directory.
type Fake struct {
	t   testing.TB
	dir string
}

// New creates the fake limactl in a temporary directory that is removed when the test ends.
// The fake limactl is a shell script, which Windows cannot run; tests that need it are skipped
// there.
func New(t testing.TB) *Fake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake limactl is a shell script and cannot run on Windows")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake limactl: %v", err)
	}
	return &Fake{t: t, dir: dir}
}

// Binary returns the path of the fake limactl.
func (f *Fake) Binary() string { return filepath.Join(f.dir, "limactl") }

// SetList sets the output of `list`.
func (f *Fake) SetList(content string) { f.write("list.json", content) }

// SetEvents sets the output of `watch`.
func (f *Fake) SetEvents(content string) { f.write("events.ndjson", content) }

// BlockWatch keeps `watch` running after it has printed the events, like the real long-running
// process.
func (f *Fake) BlockWatch() { f.write("watch-block", "") }

// Fail makes commands other than --version / list / watch fail and writes stderr to standard
// error.
func (f *Fake) Fail(stderr string) { f.write("fail", stderr) }

// FailOn makes only the given subcommand (for example "create") fail and writes stderr to
// standard error.
func (f *Fake) FailOn(subcommand, stderr string) { f.write("fail-"+subcommand, stderr) }

// ClearFailure undoes what FailOn set for a subcommand.
func (f *Fake) ClearFailure(subcommand string) {
	f.t.Helper()
	if err := os.Remove(filepath.Join(f.dir, "fail-"+subcommand)); err != nil && !os.IsNotExist(err) {
		f.t.Fatalf("clear failure of %s: %v", subcommand, err)
	}
}

// SetStdout sets the standard output of commands other than --version / list / watch.
func (f *Fake) SetStdout(content string) { f.write("stdout", content) }

// Stdin returns what the latest call read from standard input.
func (f *Fake) Stdin() string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "stdin.log"))
	if err != nil {
		f.t.Fatalf("read stdin.log: %v", err)
	}
	return string(data)
}

// Calls returns the arguments of every call so far, one element per call.
func (f *Fake) Calls() []string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "calls.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatalf("read calls.log: %v", err)
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

func (f *Fake) write(name, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(content), 0o644); err != nil {
		f.t.Fatalf("write %s: %v", name, err)
	}
}
