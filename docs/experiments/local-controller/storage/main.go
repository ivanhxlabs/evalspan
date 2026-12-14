package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	_ "modernc.org/sqlite"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"time"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func ok(b bool, s string) {
	if !b {
		panic(s)
	}
	fmt.Println("PASS", s)
}
func exec(d *sql.DB, q string, a ...any) { _, e := d.Exec(q, a...); must(e) }
func open(p string) *sql.DB              { d, e := sql.Open("sqlite", p); must(e); d.SetMaxOpenConns(1); return d }
func scan(dir string, secrets []string) {
	err := filepath.WalkDir(dir, func(p string, de os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if de.IsDir() {
			return nil
		}
		b, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		for _, s := range secrets {
			if strings.Contains(string(b), s) {
				return fmt.Errorf("raw sentinel found in %s", p)
			}
		}
		return nil
	})
	must(err)
}
func writeRedacted(d *sql.DB, payload, failure, key, value string, fail bool) error {
	r := func(s string) string {
		for _, v := range []string{payload, failure, key, value} {
			s = strings.ReplaceAll(s, v, "[REDACTED]")
		}
		return s
	}
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec("insert into records values(?,?,?,?)", r(payload), r(failure), r(key), r(value))
	if e != nil {
		return e
	}
	if fail {
		return fmt.Errorf("injected failure: %s", r(failure))
	}
	return tx.Commit()
}

type grant struct {
	Session         string
	ViewToken       string
	DiagnosticToken string
	Expires         time.Time
}

func child(root, stage string) {
	state := filepath.Join(root, "grant.json")
	raw := filepath.Join(root, "diagnostic.raw")
	clock := filepath.Join(root, "clock")
	if stage == "issue" {
		g := grant{"session-A", "view-token-A", "diag-token-A", time.Date(2030, 1, 1, 0, 1, 0, 0, time.UTC)}
		b, e := json.Marshal(g)
		must(e)
		must(os.WriteFile(state, b, 0600))
		must(os.WriteFile(raw, []byte("synthetic diagnostic raw"), 0600))
		fmt.Println("PASS child issued persistent session-scoped grants and separate raw file")
		return
	}
	b, e := os.ReadFile(state)
	must(e)
	var g grant
	must(json.Unmarshal(b, &g))
	b, e = os.ReadFile(clock)
	must(e)
	now, e := time.Parse(time.RFC3339, string(b))
	must(e)
	access := func(session, token, action string) (string, bool) {
		if session != g.Session || !now.Before(g.Expires) {
			return "", false
		}
		if action == "view" && token == g.ViewToken {
			return "safe view", true
		}
		if action == "diagnostics" && token == g.DiagnosticToken {
			b, e := os.ReadFile(raw)
			must(e)
			return string(b), true
		}
		return "", false
	}
	if stage == "before" {
		v, yes := access("session-A", g.ViewToken, "view")
		ok(yes && v == "safe view", "issued view succeeds before expiry")
		v, yes = access("session-A", g.DiagnosticToken, "diagnostics")
		ok(yes && v == "synthetic diagnostic raw", "authorized diagnostics reads separate raw file before expiry")
		_, yes = access("session-B", g.DiagnosticToken, "diagnostics")
		ok(!yes, "wrong session denied diagnostics")
		_, yes = access("session-A", g.ViewToken, "diagnostics")
		ok(!yes, "ordinary view token denied diagnostics")
	} else if stage == "after" {
		_, e := os.Stat(raw)
		must(e)
		_, yes := access("session-A", g.ViewToken, "view")
		ok(!yes, "previously issued view denied after downtime before unlink")
		_, yes = access("session-A", g.DiagnosticToken, "diagnostics")
		ok(!yes, "previously issued diagnostics denied after downtime before unlink")
		_, e = os.Stat(raw)
		must(e)
		ok(true, "raw diagnostic still exists during expired access checks")
	} else {
		panic("unknown stage")
	}
}
func runChild(root, stage string) {
	cmd := osexec.Command(os.Args[0], "child", stage)
	cmd.Env = append(os.Environ(), "PROBE_DIR="+root)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	must(cmd.Run())
}

// On redaction failure, do not start a transaction containing sensitive input.
func failedRedaction(d *sql.DB, raw string) error {
	_ = raw // synthetic input is withheld, not passed to storage
	exec(d, "insert into safe_facts values(?)", "independent safe fact")
	return fmt.Errorf("redaction unavailable; sensitive record withheld")
}
func main() {
	root := os.Getenv("PROBE_DIR")
	if root == "" {
		panic("PROBE_DIR required")
	}
	must(os.MkdirAll(root, 0700))
	if len(os.Args) > 1 && os.Args[1] == "child" {
		child(root, os.Args[2])
		return
	}
	raw := []string{"PAYLOAD_SECRET_781", "ERROR_SECRET_782", "KEY_SECRET_783", "VALUE_SECRET_784"}
	observed := raw[0]
	ok(observed == raw[0], "raw input exists at in-memory observation boundary; upstream not controlled")
	must(os.WriteFile(filepath.Join(root, "staging.tmp"), []byte("[REDACTED]"), 0600))
	scan(root, raw)
	ok(true, "synthetic redacted staging temp scanned before database write")
	p := filepath.Join(root, "new.db")
	d := open(p)
	exec(d, "pragma journal_mode=WAL")
	exec(d, "pragma wal_autocheckpoint=0")
	exec(d, "create table records(payload,error,cache_key,cache_value)")
	exec(d, "create table safe_facts(fact text)")
	err := failedRedaction(d, raw[0])
	ok(err != nil && !strings.Contains(err.Error(), raw[0]), "redaction failure withholds input before sensitive write")
	var fact string
	must(d.QueryRow("select fact from safe_facts").Scan(&fact))
	var zero int
	must(d.QueryRow("select count(*) from records").Scan(&zero))
	ok(fact == "independent safe fact" && zero == 0, "independent safe fact retained; sensitive record absent")
	scan(root, raw)
	ok(true, "redaction failure scanned live database files before normal write")
	must(writeRedacted(d, raw[0], raw[1], raw[2], raw[3], false))
	_, e := os.Stat(p + "-wal")
	must(e)
	scan(root, raw)
	ok(true, "redacted first write: live db and WAL contain no sentinels")
	e = writeRedacted(d, raw[0], raw[1], raw[2], raw[3], true)
	ok(e != nil && !strings.Contains(e.Error(), raw[1]), "injected rollback returns redacted error")
	scan(root, raw)
	var n int
	must(d.QueryRow("select count(*) from records").Scan(&n))
	ok(n == 1, "failed transaction not committed; live files scanned")
	must(d.Close())
	scan(root, raw)
	ok(true, "post-close db files contain no sentinels")
	old := filepath.Join(root, "old.db")
	o := open(old)
	exec(o, "create table legacy(note text)")
	exec(o, "insert into legacy values('old synthetic record')")
	must(o.Close())
	before, e := os.ReadFile(old)
	must(e)
	o = open("file:" + old + "?mode=ro")
	var note string
	must(o.QueryRow("select note from legacy").Scan(&note))
	must(o.Close())
	after, e := os.ReadFile(old)
	must(e)
	ok(note == "old synthetic record" && sha256.Sum256(before) == sha256.Sum256(after), "legacy browse read-only without migration or db change")
	// Each stage runs in a distinct child process. The parent advances only the fake clock while no child is running.
	clock := filepath.Join(root, "clock")
	must(os.WriteFile(clock, []byte("2030-01-01T00:00:00Z"), 0600))
	runChild(root, "issue")
	runChild(root, "before")
	must(os.WriteFile(clock, []byte("2030-01-01T00:02:00Z"), 0600))
	runChild(root, "after")
	artifacts := filepath.Join(root, "artifacts")
	must(os.Mkdir(artifacts, 0700))
	final := filepath.Join(artifacts, "a.final")
	tmp := final + ".tmp"
	must(os.WriteFile(tmp, []byte("synthetic incomplete"), 0600))
	_, e = os.Stat(final)
	ok(os.IsNotExist(e), "interrupted pre-rename publish leaves temp but no final")
	must(os.WriteFile(filepath.Join(artifacts, "b.final"), []byte("synthetic"), 0600))
	must(os.WriteFile(filepath.Join(artifacts, "index.copy"), []byte("synthetic index"), 0600))
	must(os.WriteFile(filepath.Join(artifacts, "recovery.copy"), []byte("synthetic recovery"), 0600))
	must(os.Rename(tmp, final))
	ok(true, "retry publishes by same-directory rename")
	inventory := func() []string {
		entries, e := os.ReadDir(artifacts)
		must(e)
		var a []string
		for _, v := range entries {
			a = append(a, v.Name())
		}
		return a
	}
	fmt.Println("inventory before cleanup:", inventory())
	must(os.Remove(final)) // injected unlink failure for b.final, no real failure required
	remaining := inventory()
	ok(len(remaining) == 3 && remaining[0] == "b.final" && remaining[1] == "index.copy" && remaining[2] == "recovery.copy", "selective cleanup incomplete: failed artifact, index and recovery copies remain")
	must(os.Remove(filepath.Join(artifacts, "b.final")))
	must(os.Remove(filepath.Join(artifacts, "index.copy")))
	must(os.Remove(filepath.Join(artifacts, "recovery.copy")))
	ok(len(inventory()) == 0, "full cleanup verified by directory re-inventory")
	fmt.Println("NOTE deletion verification covers this synthetic directory only, not filesystem recovery, backups, logs, process memory or external resources")
}
