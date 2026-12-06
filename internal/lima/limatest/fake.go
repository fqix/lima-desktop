// Package limatest 提供一个假的 limactl，供测试在不接触真实虚拟机的情况下验证命令调用。
package limatest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 假 limactl 的行为由它所在目录里的文件控制：
//
//	list.json      `list` 的标准输出
//	events.ndjson  `watch` 的标准输出
//	watch-block    存在时，`watch` 输出完事件后不退出
//	stdout         其余命令的标准输出
//	（`shell <实例>` 不带命令时是一个交互式的回显程序，用来测试内嵌终端）
//	fail           存在时，除 --version / list / watch 之外的命令以状态码 1 退出，文件内容写到标准错误
//	fail-<子命令>  同上，但只影响这一个子命令（例如 fail-create）
//	calls.log      每次调用追加一行参数
//	stdin.log      最近一次调用从标准输入读到的内容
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

// Fake 是安装在临时目录里的假 limactl。
type Fake struct {
	t   testing.TB
	dir string
}

// New 在临时目录里生成假 limactl，测试结束后自动清理。
// 假 limactl 是 shell 脚本，Windows 上执行不了，用到它的测试在那里跳过。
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

// Binary 返回假 limactl 的路径。
func (f *Fake) Binary() string { return filepath.Join(f.dir, "limactl") }

// SetList 设置 `list` 的输出。
func (f *Fake) SetList(content string) { f.write("list.json", content) }

// SetEvents 设置 `watch` 的输出。
func (f *Fake) SetEvents(content string) { f.write("events.ndjson", content) }

// BlockWatch 让 `watch` 输出完事件后保持运行，模拟真实的常驻进程。
func (f *Fake) BlockWatch() { f.write("watch-block", "") }

// Fail 让 --version / list / watch 之外的命令失败，并把 stderr 写到标准错误。
func (f *Fake) Fail(stderr string) { f.write("fail", stderr) }

// FailOn 只让指定的子命令（例如 "create"）失败，并把 stderr 写到标准错误。
func (f *Fake) FailOn(subcommand, stderr string) { f.write("fail-"+subcommand, stderr) }

// ClearFailure 撤销 FailOn 对某个子命令的设置。
func (f *Fake) ClearFailure(subcommand string) {
	f.t.Helper()
	if err := os.Remove(filepath.Join(f.dir, "fail-"+subcommand)); err != nil && !os.IsNotExist(err) {
		f.t.Fatalf("clear failure of %s: %v", subcommand, err)
	}
}

// SetStdout 设置 --version / list / watch 之外的命令的标准输出。
func (f *Fake) SetStdout(content string) { f.write("stdout", content) }

// Stdin 返回最近一次调用从标准输入读到的内容。
func (f *Fake) Stdin() string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "stdin.log"))
	if err != nil {
		f.t.Fatalf("read stdin.log: %v", err)
	}
	return string(data)
}

// Calls 返回到目前为止每次调用的参数，一次调用一个元素。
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
