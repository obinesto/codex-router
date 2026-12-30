package appserver

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"codex-router/internal/config"
	"codex-router/internal/intelligence"
	"codex-router/internal/process"
	"codex-router/internal/routing"
)

type Options struct {
	Routes        map[string]routing.Route
	Adaptive      routing.Config
	Intelligence  config.Intelligence
	VSCode        bool
	ShutdownGrace time.Duration
	Start         func(*exec.Cmd) error
}

// Relay supervises a native App Server and adapts its JSONL streams.
func Relay(cmd *exec.Cmd, options Options) (int, error) {
	start := options.Start
	if start == nil {
		start = (*exec.Cmd).Start
	}
	// Own the pipe ends so Wait cannot discard stdout buffered by a dying child.
	fromChild, childOutput, err := os.Pipe()
	if err != nil {
		return 1, err
	}
	defer fromChild.Close()
	defer childOutput.Close()
	childInput, toChild, err := os.Pipe()
	if err != nil {
		return 1, err
	}
	defer childInput.Close()
	defer toChild.Close()

	clientInput, clientOutput := cmd.Stdin, &serialWriter{writer: cmd.Stdout}
	cmd.Stdin, cmd.Stdout = childInput, childOutput
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	if err := start(cmd); err != nil {
		return 1, err
	}
	_ = childInput.Close()
	_ = childOutput.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	protocol := adapter{routes: options.Routes, adaptive: options.Adaptive, diagnostics: cmd.Stderr,
		vscode: options.VSCode, privatePrefix: "codex-router-" + rand.Text() + "-"}
	if options.Intelligence.Enabled() {
		protocol.hosted = options.Intelligence
		protocol.assessor = intelligence.New(options.Intelligence)
	}
	inDone, outDone, childDone := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	go func() {
		err := protocol.relayClient(ctx, clientInput, toChild, clientOutput)
		_ = toChild.Close()
		inDone <- err
	}()
	go func() {
		outDone <- relayLines(fromChild, func(line []byte) error {
			return protocol.serverLine(line, clientOutput)
		})
	}()
	go func() { childDone <- cmd.Wait() }()

	var relayErr, shutdownErr error
	var shutdownTimer *time.Timer
	var shutdownDeadline <-chan time.Time
	defer func() {
		if shutdownTimer != nil {
			shutdownTimer.Stop()
		}
	}()
	for {
		select {
		case err := <-inDone:
			inDone = nil
			if err != nil && !errors.Is(err, syscall.EPIPE) {
				relayErr = err
			}
		case err := <-outDone:
			outDone = nil
			cancel()
			if err != nil {
				relayErr = err
				_ = cmd.Process.Kill()
			}
		case sig := <-interrupts:
			process.ForwardSignal(cmd.Process, sig)
		case <-shutdownDeadline:
			shutdownDeadline = nil
			if err := cmd.Process.Kill(); err == nil {
				shutdownErr = errors.New("Codex did not exit after its protocol stream closed")
			} else if !errors.Is(err, os.ErrProcessDone) {
				return 1, err
			}
		case err := <-childDone:
			cancel()
			if outDone != nil {
				select {
				case outputErr := <-outDone:
					if relayErr == nil {
						relayErr = outputErr
					}
				case <-time.After(2 * time.Second):
					relayErr = errors.New("timed out draining Codex stdout")
				}
			}
			code, waitErr := process.Result(err)
			if shutdownErr != nil {
				return 1, shutdownErr
			}
			if code != 0 {
				return code, waitErr
			}
			if relayErr != nil {
				return 1, relayErr
			}
			return 0, nil
		}
		// Allow a normal exit and a final response after EOF. Only arm this
		// deadline once a protocol stream has ended.
		if shutdownTimer == nil && (inDone == nil || outDone == nil) {
			shutdownTimer = time.NewTimer(options.ShutdownGrace)
			shutdownDeadline = shutdownTimer.C
		}
	}
}

type serialWriter struct {
	mu     sync.Mutex
	writer io.Writer
}

func (w *serialWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writer.Write(p)
}

func relayLines(src io.Reader, forward func([]byte) error) error {
	reader := bufio.NewReaderSize(src, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) != 0 {
			if writeErr := forward(line); writeErr != nil {
				return writeErr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
