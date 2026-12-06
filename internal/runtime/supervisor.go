package runtime

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type ProcessSpec struct {
	ID              string
	Binary          string
	Args            []string
	Env             []string
	WorkDir         string
	FatalSignatures []string
	OnLine          func(line string, stdin io.Writer)
	OnExit          func(err error)
}

// ManagedProcess управляет одним дочерним процессом туннеля с кольцевым логом и watchdog.
type ManagedProcess struct {
	spec    ProcessSpec
	log     *RingLog
	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	pid     int
	running bool
	done    chan struct{}
}

func NewManagedProcess(spec ProcessSpec, ringLog *RingLog) *ManagedProcess {
	return &ManagedProcess{
		spec: spec,
		log:  ringLog,
	}
}

func (p *ManagedProcess) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running {
		return nil
	}

	cmd := exec.Command(p.spec.Binary, p.spec.Args...)
	cmd.Dir = p.spec.WorkDir
	cmd.Env = append(os.Environ(), p.spec.Env...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fmt.Errorf("start %s: %w", p.spec.Binary, err)
	}

	p.cmd = cmd
	p.stdin = stdin
	p.pid = cmd.Process.Pid
	p.running = true
	p.done = make(chan struct{})

	go p.pump(stdout, stdin)
	go p.pump(stderr, stdin)
	go p.wait(cmd)
	return nil
}

func (p *ManagedProcess) pump(r io.Reader, stdin io.Writer) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 16*1024), 64*1024)
	for sc.Scan() {
		line := sc.Text()
		if p.log != nil {
			p.log.Append(line)
		}
		if p.spec.OnLine != nil {
			p.spec.OnLine(line, stdin)
		}
		if MatchFatalSignature(line, p.spec.FatalSignatures) {
			if p.log != nil {
				p.log.Append("[watchdog] обнаружена фатальная ошибка, перезапуск процесса")
			}
			_ = p.SignalTerminate()
		}
	}
}

func (p *ManagedProcess) wait(cmd *exec.Cmd) {
	err := cmd.Wait()
	p.mu.Lock()
	p.running = false
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	done := p.done
	p.mu.Unlock()
	close(done)

	if p.spec.OnExit != nil {
		p.spec.OnExit(err)
	}
}

func (p *ManagedProcess) WriteStdin(line string) error {
	p.mu.Lock()
	stdin := p.stdin
	p.mu.Unlock()
	if stdin == nil {
		return io.ErrClosedPipe
	}
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	_, err := io.WriteString(stdin, line)
	return err
}

func (p *ManagedProcess) SignalTerminate() error {
	p.mu.Lock()
	cmd := p.cmd
	running := p.running
	p.mu.Unlock()
	if !running || cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Signal(syscall.SIGTERM)
}

func (p *ManagedProcess) Stop(ctx context.Context) {
	p.mu.Lock()
	if !p.running || p.cmd == nil {
		p.mu.Unlock()
		return
	}
	cmd := p.cmd
	done := p.done
	p.mu.Unlock()

	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
	}
}

func (p *ManagedProcess) PID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return 0
	}
	return p.pid
}

func (p *ManagedProcess) Running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running
}

// MatchFatalSignature проверяет, содержит ли строка лога фатальную сигнатуру.
func MatchFatalSignature(line string, sigs []string) bool {
	for _, s := range sigs {
		if s != "" && strings.Contains(line, s) {
			return true
		}
	}
	return false
}
