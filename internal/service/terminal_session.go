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

// 内嵌终端的事件：输出和退出。
const (
	eventTerminalData = "terminal:data"
	eventTerminalExit = "terminal:exit"
)

// 终端窗口的行列数上限，防止前端传来离谱的值。
const maxTerminalSize = 1000

func init() {
	application.RegisterEvent[TerminalData](eventTerminalData)
	application.RegisterEvent[TerminalExit](eventTerminalExit)
}

// TerminalData 是终端的一段输出。
type TerminalData struct {
	ID string `json:"id"`
	// Data 是 base64 编码的原始字节：终端输出不一定在字符边界上分块，不能直接当字符串传。
	Data string `json:"data"`
}

// TerminalExit 表示终端里的 shell 已经退出。
type TerminalExit struct {
	ID string `json:"id"`
	// Error 为空表示正常退出。
	Error string `json:"error"`
}

type terminalSession struct {
	cmd *exec.Cmd
	pty *os.File
}

// terminals 管理所有打开着的内嵌终端。
type terminals struct {
	mu       sync.Mutex
	sessions map[string]*terminalSession
	wg       sync.WaitGroup
}

// TerminalOpen 在伪终端里启动 `limactl shell <实例>`，返回会话 ID。
// 之后的输出通过 terminal:data 事件推送，shell 退出时发 terminal:exit。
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

// TerminalWrite 把用户的输入写进终端。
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

// TerminalResize 在界面尺寸变化时同步终端的行列数。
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

// TerminalClose 结束终端会话；会话已经不存在时什么都不做。
func (s *InstanceService) TerminalClose(id string) error {
	s.terms.mu.Lock()
	session := s.terms.sessions[id]
	s.terms.mu.Unlock()
	if session != nil {
		session.kill()
	}
	return nil
}

// pumpTerminal 把终端输出转成事件，直到 shell 退出。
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
	// 被我们主动结束的会话以信号退出，这不算错误；只报告 shell 自己的非零退出。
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

// closeAll 结束所有终端会话并等它们退出，应用关闭时调用。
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

// kill 结束 shell 进程。关掉伪终端会让读循环返回，随后 pumpTerminal 负责收尾。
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
