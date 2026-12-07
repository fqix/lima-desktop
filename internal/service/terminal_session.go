package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"

	"github.com/creack/pty"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Events of the embedded terminal: output and exit.
const (
	eventTerminalData = "terminal:data"
	eventTerminalExit = "terminal:exit"
)

// Upper bound for the rows and columns of a terminal, against absurd values from the frontend.
const maxTerminalSize = 1000

func init() {
	application.RegisterEvent[TerminalData](eventTerminalData)
	application.RegisterEvent[TerminalExit](eventTerminalExit)
}

// TerminalData is a piece of terminal output.
type TerminalData struct {
	ID string `json:"id"`
	// Data is the raw bytes in base64: terminal output is not necessarily split at character
	// boundaries and cannot be passed as a string.
	Data string `json:"data"`
}

// TerminalExit reports that the shell in the terminal has exited.
type TerminalExit struct {
	ID string `json:"id"`
	// An empty Error means a normal exit.
	Error string `json:"error"`
}

type terminalSession struct {
	cmd *exec.Cmd
	pty *os.File
}

// terminals manages all the embedded terminals that are open.
type terminals struct {
	mu       sync.Mutex
	sessions map[string]*terminalSession
	wg       sync.WaitGroup
}

// TerminalOpen starts `limactl shell <instance>` in a pseudo-terminal and returns the session
// ID. Output is then pushed through the terminal:data event, and terminal:exit is sent when
// the shell exits.
func (s *InstanceService) TerminalOpen(name string, cols, rows int) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	argv, err := s.client.ShellCommand(name)
	if err != nil {
		return "", err
	}
	size, err := terminalSize(cols, rows)
	if err != nil {
		return "", err
	}
	id, err := newSessionID()
	if err != nil {
		return "", err
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(s.client.Env(), "TERM=xterm-256color")
	file, err := pty.StartWithSize(cmd, size)
	if err != nil {
		return "", fmt.Errorf("start terminal: %w", err)
	}

	session := &terminalSession{cmd: cmd, pty: file}
	s.terms.mu.Lock()
	s.terms.sessions[id] = session
	s.terms.mu.Unlock()

	s.terms.wg.Add(1)
	go func() {
		defer s.terms.wg.Done()
		s.pumpTerminal(id, session)
	}()
	return id, nil
}

// TerminalWrite writes what the user typed into the terminal.
func (s *InstanceService) TerminalWrite(id, data string) error {
	session, err := s.terminal(id)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(session.pty, data); err != nil {
		return fmt.Errorf("write terminal: %w", err)
	}
	return nil
}

// TerminalResize brings the rows and columns of the terminal in line with the UI when its size
// changes.
func (s *InstanceService) TerminalResize(id string, cols, rows int) error {
	session, err := s.terminal(id)
	if err != nil {
		return err
	}
	size, err := terminalSize(cols, rows)
	if err != nil {
		return err
	}
	if err := pty.Setsize(session.pty, size); err != nil {
		return fmt.Errorf("resize terminal: %w", err)
	}
	return nil
}

// TerminalClose ends a terminal session; it does nothing when the session no longer exists.
func (s *InstanceService) TerminalClose(id string) error {
	s.terms.mu.Lock()
	session := s.terms.sessions[id]
	s.terms.mu.Unlock()
	if session != nil {
		session.kill()
	}
	return nil
}

// pumpTerminal turns terminal output into events until the shell exits.
func (s *InstanceService) pumpTerminal(id string, session *terminalSession) {
	buf := make([]byte, 32*1024)
	for {
		n, err := session.pty.Read(buf)
		if n > 0 {
			s.emit(eventTerminalData, TerminalData{ID: id, Data: base64.StdEncoding.EncodeToString(buf[:n])})
		}
		if err != nil {
			break
		}
	}

	waitErr := session.cmd.Wait()
	session.pty.Close()
	s.terms.mu.Lock()
	delete(s.terms.sessions, id)
	s.terms.mu.Unlock()

	exit := TerminalExit{ID: id}
	// A session that we ended ourselves exits on a signal, which is not an error; only a non-zero
	// exit of the shell itself is reported.
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) && exitErr.ExitCode() > 0 {
		exit.Error = waitErr.Error()
	}
	s.emit(eventTerminalExit, exit)
}

func (s *InstanceService) terminal(id string) (*terminalSession, error) {
	s.terms.mu.Lock()
	defer s.terms.mu.Unlock()
	session := s.terms.sessions[id]
	if session == nil {
		return nil, fmt.Errorf("terminal session %q is closed", id)
	}
	return session, nil
}

// closeAll ends all terminal sessions and waits for them to exit; it is called when the app
// closes.
func (t *terminals) closeAll(ctx context.Context) {
	t.mu.Lock()
	sessions := make([]*terminalSession, 0, len(t.sessions))
	for _, session := range t.sessions {
		sessions = append(sessions, session)
	}
	t.mu.Unlock()
	for _, session := range sessions {
		session.kill()
	}

	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// kill ends the shell process. Closing the pseudo-terminal makes the read loop return, after
// which pumpTerminal cleans up.
func (ts *terminalSession) kill() {
	if ts.cmd.Process != nil {
		_ = ts.cmd.Process.Kill()
	}
	_ = ts.pty.Close()
}

func terminalSize(cols, rows int) (*pty.Winsize, error) {
	if cols < 1 || rows < 1 || cols > maxTerminalSize || rows > maxTerminalSize {
		return nil, fmt.Errorf("invalid terminal size %dx%d", cols, rows)
	}
	return &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}, nil
}

func newSessionID() (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return hex.EncodeToString(raw), nil
}
