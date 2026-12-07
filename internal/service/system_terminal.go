package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// launchTerminal runs argv in the system terminal.
//
// On macOS it writes a .command script and hands it to `open`: Terminal opens a new window to
// run it. No AppleScript is involved, so no automation permission prompt comes up. The first
// line of the script deletes the script itself.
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

// terminalScript generates a shell script that runs argv, with every argument quoted.
func terminalScript(argv []string) string {
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = shellQuote(arg)
	}
	return "#!/bin/sh\nrm -f \"$0\"\nexec " + strings.Join(quoted, " ") + "\n"
}

// shellQuote wraps an argument in single quotes; for a single quote inside the argument the
// quoting is closed, the quote escaped, and the quoting opened again.
func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}
