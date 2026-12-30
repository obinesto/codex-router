package codex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"codex-router/internal/appserver"
	"codex-router/internal/process"

	"github.com/coder/websocket"
	"golang.org/x/sys/windows"
)

const (
	remoteConnectTimeout = 20 * time.Second
	remoteShutdownGrace  = 8 * time.Second
)

func canLaunchRemote(args []string) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &mode) == nil &&
		windows.GetConsoleMode(windows.Handle(os.Stdout.Fd()), &mode) == nil && interactiveArgs(args)
}

func launchRemote(client *exec.Cmd, options appserver.Options) (code int, result error) {
	options.ShutdownGrace = remoteShutdownGrace
	dir, err := privateSocketDirectory()
	if err != nil {
		return 1, fmt.Errorf("create private Codex endpoint: %w", err)
	}
	socket := filepath.Join(dir, "s")
	defer func() {
		for _, path := range []string{socket, dir} {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				result = errors.Join(result, fmt.Errorf("remove private Codex endpoint: %w", err))
				if code == 0 {
					code = 1
				}
			}
		}
	}()
	listener, err := listenRemoteSocket(socket)
	if err != nil {
		return 1, fmt.Errorf("listen on private Codex endpoint: %w", err)
	}
	defer listener.Close()

	job, err := newProcessJob()
	if err != nil {
		return 1, fmt.Errorf("create Codex process job: %w", err)
	}
	defer windows.CloseHandle(job)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	active := make(chan struct{}, 1)
	connected := make(chan struct{})
	backendFailed := make(chan error, 1)
	var first sync.Once
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    8 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/daemon/shutdown" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Authorization")) != 0 {
				http.Error(w, "private Codex endpoint", http.StatusForbidden)
				return
			}
			select {
			case active <- struct{}{}:
				defer func() { <-active }()
			default:
				http.Error(w, "Codex client already connected", http.StatusServiceUnavailable)
				return
			}
			if ctx.Err() != nil {
				http.Error(w, "Codex endpoint shutting down", http.StatusServiceUnavailable)
				return
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			first.Do(func() { close(connected) })
			bridgeRemote(ctx, conn, client.Path, options, func(cmd *exec.Cmd) error {
				err := startInJob(cmd, job, windows.CREATE_NO_WINDOW)
				if err != nil {
					select {
					case backendFailed <- err:
					default:
					}
				}
				return err
			})
		}),
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	defer func() {
		cancel()
		_ = server.Close()
		// Wait for the hijacked connection, which http.Server.Close does not own.
		select {
		case active <- struct{}{}:
		case <-time.After(remoteShutdownGrace + 2*time.Second):
			result = errors.Join(result, errors.New("timed out stopping the Codex App Server"))
			if code == 0 {
				code = 1
			}
		}
	}()
	client.Args = slices.Insert(client.Args, 1, "--remote", "unix://"+socket)
	// The attached native TUI receives console interrupts and decides whether
	// to cancel a turn or exit. Keep the supervisor alive to clean up either way.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	if err := startInJob(client, job, 0); err != nil {
		return 1, fmt.Errorf("start native Codex client: %w", err)
	}
	clientDone := make(chan error, 1)
	go func() { clientDone <- client.Wait() }()
	connectTimer := time.NewTimer(remoteConnectTimeout)
	defer connectTimer.Stop()
	var startupErr error
	select {
	case err := <-clientDone:
		return process.Result(err)
	case <-connected:
		select {
		case err := <-clientDone:
			return process.Result(err)
		case startupErr = <-serveDone:
		case err := <-backendFailed:
			startupErr = fmt.Errorf("start native App Server: %w", err)
		}
	case startupErr = <-serveDone:
	case <-connectTimer.C:
		startupErr = errors.New("native Codex did not connect; run codex directly to check the client")
	}
	_ = windows.TerminateJobObject(job, 1)
	select {
	case <-clientDone:
	case <-time.After(remoteShutdownGrace):
		startupErr = errors.Join(startupErr, errors.New("timed out waiting for Codex client exit"))
	}
	return 1, fmt.Errorf("Codex remote launch: %w", startupErr)
}

func bridgeRemote(parent context.Context, conn *websocket.Conn, original string, options appserver.Options, start func(*exec.Cmd) error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)
	reader, writer := io.Pipe()
	defer reader.Close()
	go func() {
		defer writer.Close()
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil || kind != websocket.MessageText || bytes.ContainsAny(data, "\r\n") {
				return
			}
			if _, err := writer.Write(append(data, '\n')); err != nil {
				return
			}
		}
	}()
	cmd := exec.Command(original, "app-server")
	if options.Intelligence.Enabled() {
		cmd.Env = options.Intelligence.NativeEnv(os.Environ())
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = reader, websocketOutput{ctx, conn}, os.Stderr
	options.Start = start
	_, err := appserver.Relay(cmd, options)
	if err != nil && parent.Err() == nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "codex-router: local App Server connection ended")
	}
}

type websocketOutput struct {
	ctx  context.Context
	conn *websocket.Conn
}

func (out websocketOutput) Write(data []byte) (int, error) {
	ctx, cancel := context.WithTimeout(out.ctx, remoteShutdownGrace)
	defer cancel()
	if err := out.conn.Write(ctx, websocket.MessageText, bytes.TrimSuffix(data, []byte{'\n'})); err != nil {
		return 0, err
	}
	return len(data), nil
}
