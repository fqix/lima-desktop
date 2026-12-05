package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// launchTerminal 在系统终端里执行 argv。
//
// macOS 上的做法是写一个 .command 脚本再交给 `open`：Terminal 会新开窗口执行它，
// 不需要 AppleScript，也就不会弹出自动化权限的授权框。脚本第一行会把自己删掉。
func launchTerminal(argv []string) error {
	if len(argv) == 0 {
		return errors.New("empty command")
	}
	switch runtime.GOOS {
	case "darwin":
		file, err := os.CreateTemp("", "lima-shell-*.command")
		if err != nil {
			return fmt.Errorf("create terminal script: %w", err)
		}
		path := file.Name()
		_, werr := file.WriteString(terminalScript(argv))
		cerr := file.Close()
		if err := errors.Join(werr, cerr, os.Chmod(path, 0o700)); err != nil {
			os.Remove(path)
			return fmt.Errorf("write terminal script: %w", err)
		}
		if out, err := exec.Command("open", path).CombinedOutput(); err != nil {
			os.Remove(path)
			return fmt.Errorf("open terminal: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "linux":
		terminal, err := exec.LookPath("x-terminal-emulator")
		if err != nil {
			return errors.New("no terminal emulator found (x-terminal-emulator)")
		}
		return exec.Command(terminal, append([]string{"-e"}, argv...)...).Start()
	default:
		return fmt.Errorf("opening a terminal is not supported on %s", runtime.GOOS)
	}
}

// terminalScript 生成执行 argv 的 shell 脚本，每个参数都加了引号。
func terminalScript(argv []string) string {
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = shellQuote(arg)
	}
	return "#!/bin/sh\nrm -f \"$0\"\nexec " + strings.Join(quoted, " ") + "\n"
}

// shellQuote 用单引号包住参数；参数里的单引号要先结束引号、转义、再重新开始引号。
func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}
