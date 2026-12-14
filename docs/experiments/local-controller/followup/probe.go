// Disposable fixture only. Built with the instrumented SQLite copy in run.py.
package main

import (
	"database/sql"
	"fmt"
	_ "modernc.org/sqlite"
	sqlite "modernc.org/sqlite/lib"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func check(ok bool) {
	if !ok {
		panic("unexpected observation")
	}
}
func put(file, value string)               { must(os.WriteFile(file, []byte(value), 0600)) }
func read(file string) string              { b, err := os.ReadFile(file); must(err); return string(b) }
func run(d *sql.DB, q string, args ...any) { _, err := d.Exec(q, args...); must(err) }
func database(file string) *sql.DB {
	d, err := sql.Open("sqlite", file)
	must(err)
	d.SetMaxOpenConns(1)
	return d
}

var markers = []string{"PAYLOAD_781", "ERROR_782", "KEY_783", "VALUE_784"}

func observe(mode string, leak bool) {
	counts := map[string]int{}
	hits := map[string]int{}
	clean := map[string]int{}
	inspect := func(path string, data []byte) {
		name := filepath.Base(path)
		counts[name]++
		for _, s := range markers {
			if strings.Contains(string(data), s) {
				hits[name]++
			}
		}
		if strings.Contains(string(data), "[filtered]") {
			clean[name]++
		}
	}
	sqlite.ObserveFixtureWrite = inspect
	defer func() { sqlite.ObserveFixtureWrite = nil }()
	d := database("probe.db")
	var actual string
	must(d.QueryRow("pragma journal_mode=" + mode).Scan(&actual))
	check(actual == mode)
	run(d, "pragma wal_autocheckpoint=0")
	run(d, "create table records(payload, error, cache_key, cache_value)")
	run(d, "create table facts(value)")
	save := func(fail bool) {
		values := make([]any, 4)
		for i, s := range markers {
			if !leak {
				s = strings.ReplaceAll(s, markers[i], "[filtered]")
			}
			values[i] = s
		}
		b := []byte(fmt.Sprint(values...))
		inspect("stage.tmp", b)
		must(os.WriteFile("stage.tmp", b, 0600))
		tx, err := d.Begin()
		must(err)
		_, err = tx.Exec("insert into records values(?,?,?,?)", values...)
		must(err)
		if fail {
			must(tx.Rollback())
		} else {
			must(tx.Commit())
		}
	}
	save(false)
	save(true)
	// Rewriting the page puts the old row into a rollback journal in DELETE mode.
	run(d, "update records set payload='safe replacement'")
	if mode == "wal" {
		run(d, "pragma wal_checkpoint(truncate)")
	}
	var n int
	must(d.QueryRow("select count(*) from records").Scan(&n))
	check(n == 1)
	must(d.Close())
	side := "probe.db-journal"
	if mode == "wal" {
		side = "probe.db-wal"
	}
	for _, name := range []string{"stage.tmp", "probe.db", side} {
		check(counts[name] > 0)
		if leak {
			check(hits[name] > 0)
		} else {
			check(clean[name] > 0)
		}
	}
	if !leak {
		check(len(hits) == 0)
	}
	fmt.Printf("%s rawControl=%v buffers=%v markerHits=%v filteredBuffers=%v\n", mode, leak, counts, hits, clean)
}

// A fresh process exits at a named boundary, without running deferred cleanup.
func stopAt(stage string) {
	switch stage {
	case "redact":
		d := database("index.db")
		run(d, "create table facts(note)")
		run(d, "insert into facts values('safe fact')")
		run(d, "create table records(payload)")
		input := strings.Join(markers, ":")
		check(strings.Contains(input, markers[0]))
		_ = strings.ReplaceAll(input, markers[0], "[filtered]")
	case "expired-cleanup":
		check(read("clock") == "12" && read("expires") == "11")
		put("pending", "unlink diagnostic")
	case "publish":
		put("a.tmp", "safe A")
	case "selective":
		d := database("index.db")
		run(d, "update entries set allowed=0 where id='a'")
		must(os.Remove("a.file"))
	case "complete":
		d := database("index.db")
		run(d, "update entries set allowed=0")
		must(os.Remove("b.file"))
	default:
		panic(stage)
	}
	os.Exit(73)
}
func interrupt(stage string) {
	exe, err := os.Executable()
	must(err)
	cmd := exec.Command(exe, stage)
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	check(cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 73 && err != nil)
}
func inventory(want string) {
	names, err := filepath.Glob("*")
	must(err)
	check(strings.Join(names, " ") == want)
	fmt.Println("files:", names)
}
func cleanup() {
	interrupt("redact")
	d := database("index.db")
	var fact string
	var n int
	must(d.QueryRow("select note from facts").Scan(&fact))
	must(d.QueryRow("select count(*) from records").Scan(&n))
	check(fact == "safe fact" && n == 0)
	fmt.Println("redactor exited mid-filter: safe fact retained; zero payload rows")
	run(d, "create table entries(id primary key,allowed)")
	interrupt("publish")
	inventory("a.tmp index.db")
	must(d.QueryRow("select count(*) from entries").Scan(&n))
	check(n == 0)
	check(read("a.tmp") == "safe A")
	must(os.Rename("a.tmp", "a.file"))
	put("b.file", "safe B")
	run(d, "insert into entries values ('a',1),('b',1)")
	must(d.Close())
	// Deliberately stale SQLite snapshot plus two managed recovery files.
	put("recovery.db", read("index.db"))
	put("a.copy", read("a.file"))
	put("b.copy", read("b.file"))
	allowed := func(file, id string) bool {
		db := database(file)
		defer db.Close()
		var v int
		must(db.QueryRow("select allowed from entries where id=?", id).Scan(&v))
		return v == 1
	}
	interrupt("selective")
	inventory("a.copy b.copy b.file index.db recovery.db")
	check(!allowed("index.db", "a") && allowed("index.db", "b") && allowed("recovery.db", "a") && read("a.copy") == "safe A")
	fmt.Println("selective incomplete: current index denies A; stale snapshot permits A and A copy survives; B accessible")
	must(os.Remove("recovery.db"))
	must(os.Remove("a.copy"))
	inventory("b.copy b.file index.db")
	check(!allowed("index.db", "a") && read("b.file") == "safe B")
	interrupt("complete")
	inventory("b.copy index.db")
	check(!allowed("index.db", "b"))
	check(read("b.copy") == "safe B")
	fmt.Println("full deletion incomplete: B revoked; index and B copy survive")
	must(os.Remove("b.copy"))
	must(os.Remove("index.db"))
	inventory("")
}

// Each request gets a fresh server process. The client keeps its original
// view and both grants in memory, even while no server is running.
func serve() {
	var session, view, diagnostic string
	_, err := fmt.Scan(&session, &view, &diagnostic)
	must(err)
	var now, expires int
	_, err = fmt.Sscan(read("clock"), &now)
	must(err)
	_, err = fmt.Sscan(read("expires"), &expires)
	must(err)
	if now >= expires || session != read("session") {
		fmt.Print("denied denied")
		return
	}
	if view == read("view") {
		fmt.Print("safe ")
	} else {
		fmt.Print("denied ")
	}
	if diagnostic == read("diagnostic") {
		fmt.Print(read("raw"))
	} else {
		fmt.Print("denied")
	}
}
func expiry() {
	dir, err := os.Getwd()
	must(err)
	must(os.Mkdir("session-test", 0700))
	must(os.Chdir("session-test"))
	defer func() { must(os.Chdir(dir)); must(os.RemoveAll("session-test")) }()
	put("session", "A")
	put("view", "V")
	put("diagnostic", "D")
	put("clock", "10")
	put("expires", "11")
	put("raw", "synthetic")
	exe, err := os.Executable()
	must(err)
	request := func(grants string) string {
		cmd := exec.Command(exe, "read")
		cmd.Stdin = strings.NewReader(grants)
		out, err := cmd.Output()
		must(err)
		return string(out)
	}
	current := "A V D"
	delivered := request(current)
	check(delivered == "safe synthetic")
	check(request("B V D") == "denied denied" && request("A V V") == "safe denied")
	put("clock", "12")
	interrupt("expired-cleanup")
	check(read("pending") == "unlink diagnostic" && request(current) == "denied denied" && read("raw") == "synthetic")
	fmt.Println("same client after downtime: both reads denied before unlink; already delivered:", delivered)
	must(os.Remove("raw"))
	must(os.Remove("pending"))
	check(request(current) == "denied denied")
}
func main() {
	if len(os.Args) > 1 && os.Args[1] == "read" {
		serve()
		return
	}
	if len(os.Args) > 1 {
		stopAt(os.Args[1])
		return
	}
	fmt.Println(runtime.GOOS, runtime.GOARCH, runtime.Version())
	dir, err := os.MkdirTemp("", "fixture")
	must(err)
	defer os.RemoveAll(dir)
	must(os.Chdir(dir))
	for _, mode := range []string{"delete", "wal"} {
		for _, leak := range []bool{true, false} {
			sub, err := os.MkdirTemp(dir, "arm")
			must(err)
			must(os.Chdir(sub))
			observe(mode, leak)
			must(os.Chdir(dir))
			must(os.RemoveAll(sub))
		}
	}
	expiry()
	cleanup()
}
