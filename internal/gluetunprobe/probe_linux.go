//go:build linux && !release

// Package gluetunprobe checks the data path independently of Gluetun's
// cached health status. Only the host administrator chooses the TLS peer.
package gluetunprobe

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Two whitespace-separated fields: a numeric IPv4 address and the name
// on its publicly trusted certificate. No DNS, proxy, URL or command.
const configPath = "/etc/pulse-gluetun-probe"

// ValidTarget checks the same input accepted by the runtime before installation.
func ValidTarget(raw []byte) bool {
	_, _, ok := target(string(raw))
	return len(raw) <= 512 && ok
}

func target(raw string) (string, string, bool) {
	fields := strings.Fields(raw)
	if len(fields) != 2 || len(fields[1]) > 253 || strings.ContainsAny(fields[1], "/:[]@%*") {
		return "", "", false
	}
	ip, err := netip.ParseAddr(fields[0])
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
		return "", "", false
	}
	return net.JoinHostPort(ip.String(), "443"), fields[1], true
}

func endpoint() (string, string, bool) {
	f, err := os.OpenFile(configPath, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return "", "", false
	}
	raw, err := io.ReadAll(io.LimitReader(f, 513))
	if err != nil || len(raw) > 512 {
		return "", "", false
	}
	return target(string(raw))
}

func namespace(pid int) string {
	return "/proc/" + strconv.Itoa(pid) + "/ns/net"
}

func same(path string, expected os.FileInfo) bool {
	info, err := os.Stat(path)
	return err == nil && os.SameFile(info, expected)
}

// Check pins the provider namespace before dialing. Clients must already
// share it. Never enter the host namespace or reuse an earlier connection.
func Check(ctx context.Context, provider int, clients ...int) bool {
	if provider <= 0 || ctx.Err() != nil {
		return false
	}
	addr, name, ok := endpoint()
	if !ok {
		return false
	}
	f, err := os.Open(namespace(provider))
	if err != nil {
		return false
	}
	defer f.Close()
	ns, err := f.Stat()
	host, hostErr := os.Stat("/proc/self/ns/net")
	if err != nil || hostErr != nil || os.SameFile(ns, host) {
		return false
	}
	matches := func() bool {
		for _, pid := range clients {
			if pid <= 0 || !same(namespace(pid), ns) {
				return false
			}
		}
		return same(namespace(provider), ns)
	}
	if !matches() {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ok = onProbeThread(func() bool {
		return unix.Setns(int(f.Fd()), unix.CLONE_NEWNET) == nil && handshake(probe, ns, addr, name)
	})
	return ok && probe.Err() == nil && matches()
}

// Linux exposes the thread group leader's namespace through /proc/self/ns/net.
// Go parks that thread instead of destroying it when a locked goroutine exits.
// Keep the leader in the host namespace for this and all subsequent checks.
func onProbeThread(run func() bool) bool {
	done := make(chan bool, 1)
	go func() {
		runtime.LockOSThread()
		if unix.Gettid() == os.Getpid() {
			// Holding the leader guarantees the next worker is a different
			// thread. Only the leader can take this branch, at most once.
			defer runtime.UnlockOSThread()
			done <- onProbeThread(run)
			return
		}
		// Exit locked so this worker can never run other agent code.
		done <- run()
	}()
	return <-done
}

func handshake(ctx context.Context, ns os.FileInfo, addr, name string) bool {
	dev, err := net.InterfaceByName("tun0")
	const required = net.FlagUp | net.FlagPointToPoint
	if err != nil || dev.Flags&required != required {
		return false
	}
	dialer := net.Dialer{Control: func(_, _ string, c syscall.RawConn) error {
		if !same("/proc/thread-self/ns/net", ns) {
			return unix.EPERM
		}
		var bindErr error
		if err := c.Control(func(fd uintptr) { bindErr = unix.BindToDevice(int(fd), "tun0") }); err != nil {
			return err
		}
		return bindErr
	}}
	conn, err := dialer.DialContext(ctx, "tcp4", addr)
	if err != nil {
		return false
	}
	defer conn.Close()
	client := tls.Client(conn, &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12})
	return client.HandshakeContext(ctx) == nil
}
