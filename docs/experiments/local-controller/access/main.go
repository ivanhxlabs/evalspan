// Disposable experiment. No production data, credential, service or adapter.
package main

import (
	"bufio"
	"database/sql"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)

const token = "fixture-session-A"
const marker = "synthetic-redacted-result"

func check(ok bool, label string) {
	if !ok {
		panic(label)
	}
}
func must[T any](v T, e error) T {
	if e != nil {
		panic(e)
	}
	return v
}
func done(e error) {
	if e != nil {
		panic(e)
	}
}
func event(s string) { fmt.Println(s) }
func openDashboard() string {
	ln := must(net.Listen("tcp4", "127.0.0.1:0"))
	host := ln.Addr().String()
	var writes atomic.Int64
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.Header.Get("Origin") != "http://"+host || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method == "POST" {
			writes.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprintf(w, "%s writes=%d", marker, writes.Load())
	})
	go http.Serve(ln, handler)
	return host
}

func serve(dir, mode string) {
	syscall.Umask(0077)
	lock := must(os.OpenFile(filepath.Join(dir, "owner.lock"), os.O_CREATE|os.O_RDWR, 0600))
	defer lock.Close()
	if e := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); e == unix.EWOULDBLOCK || e == unix.EAGAIN {
		event("busy")
		return
	} else {
		done(e)
	}
	event("owner")
	if mode == "stall" {
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		return
	}
	socket := filepath.Join(dir, "s")
	if e := os.Remove(socket); e != nil && !os.IsNotExist(e) {
		done(e)
	}
	listener := must(net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"}))
	defer listener.Close()
	done(os.Chmod(socket, 0600))
	db := must(sql.Open("sqlite", filepath.Join(dir, "store.db")))
	defer db.Close()
	_, e := db.Exec("CREATE TABLE IF NOT EXISTS evidence (body TEXT NOT NULL)")
	done(e)
	_, e = db.Exec("INSERT INTO evidence SELECT ? WHERE NOT EXISTS (SELECT 1 FROM evidence)", marker)
	done(e)
	event("ready: http=off")
	host := ""
	for {
		done(listener.SetDeadline(time.Now().Add(1600 * time.Millisecond)))
		conn, e := listener.AcceptUnix()
		if ne, ok := e.(net.Error); ok && ne.Timeout() {
			if mode == "drain" {
				done(listener.Close())
				event("idle socket closed; lock held")
				_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
			}
			event("idle exit")
			return
		}
		done(e)
		func() {
			defer conn.Close()
			done(conn.SetDeadline(time.Now().Add(5 * time.Second)))
			uid := must(peerUID(conn))
			want := uint32(os.Geteuid())
			if mode == "mismatch" {
				want++
			}
			if uid != want {
				fmt.Fprintln(conn, "denied-peer")
				return
			}
			var cmd, grant string
			fmt.Fscan(conn, &cmd, &grant)
			switch cmd {
			case "read":
				if grant != token {
					fmt.Fprintln(conn, "denied-session")
					return
				}
				var data string
				done(db.QueryRow("SELECT body FROM evidence").Scan(&data))
				fmt.Fprintln(conn, data)
			case "status":
				if host == "" {
					fmt.Fprintln(conn, "http-off")
				} else {
					fmt.Fprintln(conn, host)
				}
			case "dashboard":
				if grant != token {
					fmt.Fprintln(conn, "denied-session")
					return
				}
				if host == "" {
					host = openDashboard()
				}
				fmt.Fprintln(conn, host)
			default:
				fmt.Fprintln(conn, "invalid")
			}
		}()
	}
}

func sock(dir, request string) string {
	c, e := net.DialTimeout("unix", filepath.Join(dir, "s"), 300*time.Millisecond)
	if e != nil {
		return "socket-unavailable"
	}
	defer c.Close()
	done(c.SetDeadline(time.Now().Add(4 * time.Second)))
	fmt.Fprintln(c, request)
	s, _ := bufio.NewReader(c).ReadString('\n')
	return strings.TrimSpace(s)
}

func req(method, host, reqHost, origin, credential string, client *http.Client) (int, string) {
	r := must(http.NewRequest(method, "http://"+host+"/evidence", nil))
	r.Host = reqHost
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if credential != "" {
		r.Header.Set("Authorization", "Bearer "+credential)
	}
	response := must(client.Do(r))
	defer response.Body.Close()
	return response.StatusCode, string(must(io.ReadAll(response.Body)))
}

type child struct {
	cmd *exec.Cmd
	out *bufio.Scanner
}

func start(dir, mode string) *child {
	c := exec.Command(os.Args[0], "serve", dir, mode)
	c.Stderr = os.Stderr
	out := bufio.NewScanner(must(c.StdoutPipe()))
	done(c.Start())
	return &child{c, out}
}
func (c child) next() string { check(c.out.Scan(), "child missing expected line"); return c.out.Text() }
func mode(path string, m os.FileMode, d bool) {
	st := must(os.Stat(path))
	check(st.Mode().Perm() == m && st.IsDir() == d, "mode")
	check(st.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid()), "owner")
}

func exercise(dir string) {
	// A process holds the lock but stalls before binding. No time-based takeover.
	blocked := exec.Command(os.Args[0], "serve", dir, "stall")
	blocked.Stderr = os.Stderr
	stdin := must(blocked.StdinPipe())
	bout := bufio.NewScanner(must(blocked.StdoutPipe()))
	done(blocked.Start())
	check(bout.Scan() && bout.Text() == "owner", "stall lock held")
	time.Sleep(1700 * time.Millisecond)
	check(sock(dir, "read "+token) == "socket-unavailable", "no direct database fallback while stalled")
	busy := start(dir, "normal")
	check(busy.next() == "busy", "no takeover")
	done(busy.cmd.Wait())
	done(stdin.Close())
	done(blocked.Wait())
	event("stalled owner: no listener, no takeover after idle interval")
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			deadline := time.Now().Add(4 * time.Second)
			for {
				if sock(dir, "read "+token) == marker {
					return
				}
				check(time.Now().Before(deadline), "offline read did not reattach after first bind")
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
	var owners []*child
	for range 8 {
		owners = append(owners, start(dir, "normal"))
	}
	var winner *child
	for _, c := range owners {
		switch c.next() {
		case "owner":
			check(winner == nil, "one owner")
			winner = c
			check(c.next() == "ready: http=off", "no dashboard at startup")
		case "busy":
			done(c.cmd.Wait())
		default:
			panic("unexpected contender response")
		}
	}
	check(winner != nil, "no owner")
	mode(dir, 0700, true)
	mode(filepath.Join(dir, "s"), 0600, false)
	mode(filepath.Join(dir, "store.db"), 0600, false)
	wg.Wait()
	check(sock(dir, "status unused") == "http-off", "no dashboard on read")
	check(sock(dir, "read wrong-session") == "denied-session", "wrong session over Unix socket")
	event("8 contenders/1 owner; 12 read RPCs; private modes; wrong session denied; read did not start HTTP")
	host := sock(dir, "dashboard "+token)
	check(strings.HasPrefix(host, "127.0.0.1:"), "not IPv4 loopback")
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	var state string
	for _, method := range []string{"GET", "POST"} {
		good := []string{host, "http://" + host, token}
		code, body := req(method, host, good[0], good[1], good[2], client)
		check(method == "GET" && code == 200 && body == marker+" writes=0" || method == "POST" && code == 204, "positive HTTP control")
		for _, bad := range [][3]string{{host, good[1], ""}, {host, good[1], "fixture-session-B"}, {"example.invalid", good[1], token}, {host, "http://foreign.invalid", token}, {host, "", token}} {
			code, body = req(method, host, bad[0], bad[1], bad[2], client)
			check(code == 403 && body == "", "HTTP denial")
		}
		state += method + " accepted with expected scope; 5 denied; "
	}
	code, body := req("GET", host, host, "http://"+host, token, client)
	check(code == 200 && body == marker+" writes=1", "unauthorized POST mutated state")
	event("on-demand IPv4 loopback; " + state + "only authorized POST mutated fake state")
	// Keep actual session attached past first idle interval, then disconnect.
	attached := must(net.Dial("unix", filepath.Join(dir, "s")))
	time.Sleep(1800 * time.Millisecond)
	fmt.Fprintln(attached, "read "+token)
	check(must(bufio.NewReader(attached).ReadString('\n')) == marker+"\n", "active session must survive idle")
	done(attached.Close())
	check(winner.next() == "idle exit", "exit when idle")
	done(winner.cmd.Wait())
	check(sock(dir, "read "+token) == "socket-unavailable", "no offline fallback despite existing DB")
	event("attached request survived idle interval; idle exit; reads fail closed with SQLite still present")
	drain := exec.Command(os.Args[0], "serve", dir, "drain")
	drain.Stderr = os.Stderr
	drainIn := must(drain.StdinPipe())
	drainOut := bufio.NewScanner(must(drain.StdoutPipe()))
	done(drain.Start())
	check(drainOut.Scan() && drainOut.Text() == "owner", "drain owner")
	check(drainOut.Scan() && drainOut.Text() == "ready: http=off", "drain ready")
	check(drainOut.Scan() && drainOut.Text() == "idle socket closed; lock held", "idle drain hold")
	busy = start(dir, "normal")
	check(sock(dir, "read "+token) == "socket-unavailable", "drain fail closed")
	check(busy.next() == "busy", "new owner overlapped draining owner")
	done(busy.cmd.Wait())
	done(drainIn.Close())
	check(drainOut.Scan() && drainOut.Text() == "idle exit", "drain exit")
	done(drain.Wait())
	event("idle drain: offline reattach could not bypass retiring lock holder; new owner only after exit")
	verdict := start(dir, "mismatch")
	check(verdict.next() == "owner" && verdict.next() == "ready: http=off", "peer control owner")
	check(sock(dir, "read "+token) == "denied-peer", "expected UID mismatch refused")
	check(verdict.next() == "idle exit", "peer control exit")
	done(verdict.cmd.Wait())
	event("real kernel peer credential rejected under deliberately mismatched UID policy; same-UID normal control passed")
}
func exerciseOtherUID(dir string) {
	check(os.Geteuid() == 0, "UID-drop control needs disposable Linux container root")
	c := start(dir, "normal")
	check(c.next() == "owner" && c.next() == "ready: http=off", "other UID owner")
	other := func(expected string) {
		proc := exec.Command(os.Args[0], "peer", dir, expected)
		proc.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
		proc.Stdout = os.Stdout
		proc.Stderr = os.Stderr
		done(proc.Run())
	}
	other("socket-unavailable")
	done(os.Chmod(dir, 0711))
	done(os.Chmod(filepath.Join(dir, "s"), 0666))
	other("denied-peer")
	check(sock(dir, "read "+token) == marker, "normal UID read")
	done(os.Chmod(dir, 0700))
	check(c.next() == "idle exit", "exit")
	done(c.cmd.Wait())
}
func main() {
	switch os.Args[1] {
	case "serve":
		serve(os.Args[2], os.Args[3])
	case "exercise":
		d := must(os.MkdirTemp("/tmp", "ec-"))
		defer os.RemoveAll(d)
		exercise(d)
	case "other-uid":
		d := must(os.MkdirTemp("/tmp", "ec-"))
		defer os.RemoveAll(d)
		exerciseOtherUID(d)
	case "peer":
		check(os.Getuid() == 65534, "alternate UID")
		if s := sock(os.Args[2], "read "+token); s == os.Args[3] {
			event("alternate UID: " + s)
		} else {
			panic(s)
		}
	}
}
