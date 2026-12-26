package runtime

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// lockedWriteCloser синхронизирует запись из stdout/stderr pump и закрытие stdin при завершении процесса.
type lockedWriteCloser struct {
	mu     sync.Mutex
	w      io.WriteCloser
	closed bool
}

func (l *lockedWriteCloser) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.w == nil {
		return 0, io.ErrClosedPipe
	}
	return l.w.Write(p)
}

func (l *lockedWriteCloser) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.w == nil {
		return nil
	}
	l.closed = true
	return l.w.Close()
}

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
	spec           ProcessSpec
	log            *RingLog
	mu             sync.Mutex
	cmd            *exec.Cmd
	stdin          *lockedWriteCloser
	pid            int
	running        bool
	done           chan struct{}
	fatalTriggered atomic.Bool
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
		_ = stdout.Close()
		return fmt.Errorf("stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return fmt.Errorf("start %s: %w", p.spec.Binary, err)
	}

	safeStdin := &lockedWriteCloser{w: stdin}
	p.cmd = cmd
	p.stdin = safeStdin
	p.pid = cmd.Process.Pid
	p.running = true
	p.done = make(chan struct{})
	p.fatalTriggered.Store(false)

	var pumpWG sync.WaitGroup
	pumpWG.Add(2)
	go func() {
		defer pumpWG.Done()
		p.pump(stdout, safeStdin)
	}()
	go func() {
		defer pumpWG.Done()
		p.pump(stderr, safeStdin)
	}()
	go p.wait(cmd, &pumpWG)
	return nil
}

func (p *ManagedProcess) pump(r io.Reader, stdin io.Writer) {
	const maxLine = 64 << 10
	reader := bufio.NewReaderSize(r, 16<<10)
	var pending []byte
	var dropping bool
	for {
		part, more, err := reader.ReadLine()
		if err != nil {
			if err != io.EOF && p.log != nil {
				p.log.Append("[keenloom] Ошибка чтения журнала: " + err.Error())
			}
			return
		}
		if dropping || len(pending)+len(part) > maxLine {
			if !dropping && p.log != nil {
				p.log.Append("[keenloom] Пропущена строка журнала длиннее 64 КиБ")
			}
			dropping = more
			pending = nil
			continue
		}
		if more {
			pending = append(pending, part...)
			continue
		}
		if pending != nil {
			part = append(pending, part...)
			pending = nil
		}
		line := string(part)
		if p.log != nil {
			p.log.Append(line)
		}
		if p.spec.OnLine != nil {
			p.spec.OnLine(line, stdin)
		}
		if MatchFatalSignature(line, p.spec.FatalSignatures) && p.fatalTriggered.CompareAndSwap(false, true) {
			if p.log != nil {
				p.log.Append("[watchdog] обнаружена фатальная ошибка, перезапуск процесса")
			}
			_ = p.SignalTerminate()
		}
	}
}

func (p *ManagedProcess) wait(cmd *exec.Cmd, pumpWG *sync.WaitGroup) {
	// По контракту os/exec дожидаемся завершения чтения stdout/stderr до вызова cmd.Wait(),
	// чтобы не потерять последние строки лога перед OnExit.
	pumpWG.Wait()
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

func (p *ManagedProcess) SignalTerminate() error {
	p.mu.Lock()
	cmd := p.cmd
	running := p.running
	p.mu.Unlock()
	if !running || cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		if goruntime.GOOS == "windows" {
			return cmd.Process.Kill()
		}
		return err
	}
	return nil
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
