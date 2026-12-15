package managed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/gateway"
)

var stopped = errors.New("daemon unavailable")

func operator() (*os.File, error) {
	root, err := config.StateDir()
	if err != nil || !trustedParent(root) || !private(root) || !private(root+"/operator") {
		return nil, invalid
	}
	return os.Open(root + "/operator")
}

// Use the open directory to stay within Linux's short socket path limit.
func socket(dir *os.File) string { return fmt.Sprintf("/proc/self/fd/%d/control", dir.Fd()) }
func lock(dir *os.File) error    { return syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }

func Start(ctx context.Context) error {
	dir, err := operator()
	if err != nil {
		return err
	}
	defer dir.Close()
	if lock(dir) != nil {
		return errors.New("daemon already running or starting")
	}
	exe, err := os.Executable()
	if err != nil {
		return invalid
	}
	r, w, err := os.Pipe()
	if err != nil {
		return invalid
	}
	defer r.Close()
	cmd := exec.Command(exe, "_daemon")
	// Hand the directory lock to the child before it touches stale sockets.
	cmd.ExtraFiles = []*os.File{w, dir}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	w.Close()
	if err != nil {
		return stopped
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	interrupt := context.AfterFunc(ctx, func() { r.Close() })
	var ready [1]byte
	_, err = io.ReadFull(r, ready[:])
	interrupt()
	if err != nil || ready[0] != 1 || ctx.Err() != nil {
		// Give the daemon a chance to cancel pending credential helpers
		// and release sockets before enforcing the shutdown bound.
		cmd.Process.Signal(syscall.SIGTERM)
		force := time.AfterFunc(8*time.Second, func() { cmd.Process.Kill() })
		cmd.Wait()
		force.Stop()
		return errors.New("startup failed or timed out")
	}
	return cmd.Process.Release()
}

func owner(c *net.UnixConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	err = raw.Control(func(fd uintptr) {
		u, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		ok = e == nil && u.Uid == uint32(os.Getuid())
	})
	return err == nil && ok
}

func Control(stop bool) error {
	dir, err := operator()
	if err != nil {
		return stopped
	}
	defer dir.Close()
	if lock(dir) == nil {
		return stopped
	}
	conn, err := net.DialTimeout("unix", socket(dir), time.Second)
	if err != nil {
		return stopped
	}
	defer conn.Close()
	if !owner(conn.(*net.UnixConn)) {
		return stopped
	}
	conn.SetDeadline(time.Now().Add(8 * time.Second))
	op := byte(1)
	if stop {
		op = 2
	}
	var ack [1]byte
	if _, err = conn.Write([]byte{op}); err != nil {
		return stopped
	}
	if _, err = io.ReadFull(conn, ack[:]); err != nil || ack[0] != op {
		return stopped
	}
	if stop {
		deadline := time.Now().Add(8 * time.Second)
		for lock(dir) != nil {
			if time.Now().After(deadline) {
				return errors.New("shutdown timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return nil
}

func Daemon() error {
	ready := os.NewFile(3, "ready")
	dir := os.NewFile(4, "operator")
	if ready == nil || dir == nil {
		return invalid
	}
	defer dir.Close()
	defer ready.Close()
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	root, err := config.StateDir()
	if err != nil {
		return invalid
	}
	m, err := load(root)
	if err != nil {
		return err
	}
	info, err := dir.Stat()
	want, e := os.Stat(root + "/operator")
	if err != nil || e != nil || !os.SameFile(info, want) || lock(dir) != nil {
		return invalid
	}
	if os.Chdir(m.Directory) != nil {
		return invalid
	}
	b, err := os.ReadFile(m.Config)
	if err != nil || sha256.Sum256(b) != m.Digest {
		return invalid
	}
	modes, err := config.ReadManaged(bytes.NewReader(b), config.Defaults{KeyringPrefix: m.Prefix})
	if err != nil {
		return err
	}
	path := socket(dir)
	if stat, err := os.Lstat(path); err == nil {
		if stat.Mode()&os.ModeSocket == 0 {
			return invalid
		}
		// A lock alone does not establish that an unrelated socket is stale.
		probe, probeErr := net.DialTimeout("unix", path, time.Second)
		if probeErr == nil {
			probe.Close()
			return invalid
		}
		if !errors.Is(probeErr, syscall.ECONNREFUSED) || os.Remove(path) != nil {
			return invalid
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return invalid
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return invalid
	}
	defer ln.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-ctx.Done()
		ln.Close()
		time.Sleep(7 * time.Second)
		os.Exit(1)
	}()
	log, err := os.OpenFile(root+"/operator/audit.log", os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return invalid
	}
	defer log.Close()
	if info, err := log.Stat(); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return invalid
	}
	return gateway.RunReady(ctx, modes, slog.New(slog.NewJSONHandler(log, nil)), func() {
		if _, err := ready.Write([]byte{1}); err != nil {
			cancel()
			return
		}
		ready.Close()
		go serveControl(ln, cancel)
	})
}

func serveControl(ln *net.UnixListener, cancel context.CancelFunc) {
	for {
		c, err := ln.AcceptUnix()
		if err != nil {
			cancel()
			return
		}
		c.SetDeadline(time.Now().Add(time.Second))
		var op [1]byte
		if owner(c) {
			if _, err := io.ReadFull(c, op[:]); err == nil && (op[0] == 1 || op[0] == 2) {
				c.Write(op[:])
				if op[0] == 2 {
					cancel()
				}
			}
		}
		c.Close()
	}
}
