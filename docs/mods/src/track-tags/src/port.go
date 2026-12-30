package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"track-tags/web"
)

// 0.41.0 (another mod, F2F Link, used our one port): the helper takes the first free port of this list and the
// QML (ccPorts, the same list) looks for it there. Below 32768 (no port the system hands out by itself); not 17834-17847,
// 17890, 17899 (EngineX's mods) nor F2F Link's 28461, 23461, 19461, 14861.
var ports = []int{21861, 24861, 27861, 30861}

// markHeader is on every answer of this helper: the QML trusts no answer without it. appName is in GET /status.
const (
	markHeader = "X-Track-Tags: 1"
	appName    = modID
	portRetry  = 5 * time.Second
)

// errWaiting: the helper runs, but every port is taken; it keeps trying.
var errWaiting = errors.New("every port of Track Tags is taken by another program; the helper keeps trying")

func ownHosts() map[string]bool {
	ok := map[string]bool{}
	for _, p := range ports {
		ok["127.0.0.1:"+strconv.Itoa(p)], ok["localhost:"+strconv.Itoa(p)] = true, true
	}
	return ok
}

// listen takes the first free port, trying again until one is free or quit closes (then nil, 0). Who holds a port is
// logged when it changes. tell gets 0 while it waits.
func listen(quit <-chan struct{}, retry time.Duration, tell func(port int)) (net.Listener, int) {
	last, waiting := "", false
	for {
		var held []string
		for _, p := range ports {
			ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
			if err == nil {
				if len(held) > 0 && strings.Join(held, "; ") != last {
					logf("%s", strings.Join(held, "; "))
				}
				logf("listening on port %d", p)
				tell(p)
				return ln, p
			}
			if errors.Is(err, syscall.EADDRINUSE) {
				held = append(held, fmt.Sprintf("port %d is taken by %s", p, portHolder(p)))
			} else {
				held = append(held, fmt.Sprintf("port %d: %v", p, err))
			}
		}
		if now := strings.Join(held, "; "); now != last {
			logf("%s. No port left, trying again every %v", now, retry)
			last = now
		}
		if !waiting {
			waiting = true
			tell(0)
		}
		select {
		case <-quit:
			return nil, 0
		case <-time.After(retry):
		}
	}
}

func logf(f string, a ...any) {
	fmt.Fprintln(os.Stderr, time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(f, a...))
}

// portHolder names the program that listens on a TCP port: its socket in /proc/net/tcp, then who has that socket open.
func portHolder(port int) string {
	inode := ""
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, _ := os.ReadFile(f)
		if inode = listenInode(string(b), port); inode != "" {
			break
		}
	}
	if inode == "" {
		return "an unknown program"
	}
	fds, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range fds {
		if to, err := os.Readlink(fd); err != nil || to != "socket:["+inode+"]" {
			continue
		}
		pid := strings.Split(fd, "/")[2]
		cmd, _ := os.ReadFile("/proc/" + pid + "/cmdline")
		name := strings.TrimSpace(strings.ReplaceAll(string(cmd), "\x00", " "))
		if len(name) > 200 {
			name = name[:200]
		}
		return fmt.Sprintf("%q (pid %s)", name, pid)
	}
	return "an unknown program"
}

// listenInode finds the listening socket for a port in the text of /proc/net/tcp.
func listenInode(table string, port int) string {
	want := fmt.Sprintf(":%04X", port)
	for _, l := range strings.Split(table, "\n") {
		f := strings.Fields(l)
		if len(f) > 9 && strings.HasSuffix(f[1], want) && f[3] == "0A" {
			return f[9]
		}
	}
	return ""
}

// lockState makes sure only one helper uses the settings folder (until 0.40 the one port did that).
func lockState(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "helper.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	for i := 0; ; i++ {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || i == 20 {
			f.Close()
			return nil, fmt.Errorf("another Track Tags helper is using %s: %v", dir, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// helper.port says "<pid> <port>", port 0 while every port is taken.
func portFile() string { return filepath.Join(stateDir(), "helper.port") }

func tellPort(port int) {
	tmp := portFile() + ".new"
	if os.WriteFile(tmp, fmt.Appendf(nil, "%d %d\n", os.Getpid(), port), 0o644) == nil {
		_ = os.Rename(tmp, portFile())
	}
}

// health waits (up to about 5 s) for the helper that start.sh just started to answer as Track Tags, with the
// process number it wrote down itself. Another program's answer never counts. errWaiting: it runs, without a port.
func health() error {
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		pid, port := 0, 0
		b, _ := os.ReadFile(portFile())
		if n, _ := fmt.Sscanf(string(b), "%d %d", &pid, &port); n != 2 || !runs(pid, modID, "") {
			continue
		}
		if port == 0 {
			return errWaiting
		}
		code, _, ans, err := web.Do("GET", "http://127.0.0.1:"+strconv.Itoa(port)+"/status", "", nil, 500*time.Millisecond, 4096)
		var st struct {
			App string `json:"app"`
			Pid int    `json:"pid"`
		}
		if err == nil && code == 200 && json.Unmarshal(ans, &st) == nil && st.App == appName && st.Pid == pid {
			return nil
		}
	}
	if b, err := os.ReadFile(filepath.Join(stateDir(), "helper.pid")); err == nil {
		if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); runs(pid, modID, "serve") {
			return errSlow
		}
	}
	return errors.New("the helper did not become ready")
}

// errSlow: it runs but doesn't answer yet (a busy deck at start-up).
var errSlow = errors.New("the helper runs but doesn't answer yet")

// runs tells whether pid is a process of the mod id (with word on its command line).
func runs(pid int, id, word string) bool {
	if pid <= 1 {
		return false
	}
	cmd, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	return strings.Contains(string(cmd), id) && strings.Contains(string(cmd), word)
}

// stopGuard ends start.sh's guard loop first, so that it doesn't start the helper again. The guard has a session of its
// own, so a helper it is starting right now gets the signal too.
func stopGuard(dir, id string) {
	f := filepath.Join(dir, "guard.pid")
	b, err := os.ReadFile(f)
	if err != nil {
		return
	}
	if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); runs(pid, id, "guard") {
		if g, err := syscall.Getpgid(pid); err == nil && g == pid {
			_ = syscall.Kill(-pid, syscall.SIGTERM)
		} else {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	os.Remove(f)
}
