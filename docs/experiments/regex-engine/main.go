// Throwaway probe. modes: compile <patterns.json> | sample <sample.json> | slow | big <patterns.json> | yaml <suite> <patterns.json>
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/auvred/regonaut"
	rx1 "github.com/dlclark/regexp2"
	rx2 "github.com/dlclark/regexp2/v2"
	"github.com/dop251/goja"
	goccy "github.com/goccy/go-yaml"
	yaml3 "go.yaml.in/yaml/v3"
	yaml4 "go.yaml.in/yaml/v4"
	"modernc.org/quickjs"
)

const js = `(p,f,s)=>{const r=new RegExp(p,f+"g"),o=[];let m;while((m=r.exec(s))!==null){o.push(m.index,m.index+m[0].length);if(m[0]==="")r.lastIndex++}return JSON.stringify(o)}`

var stack = envInt("STACK", 100000)

func envInt(k string, d int) int {
	if v := os.Getenv(k); v != "" {
		fmt.Sscan(v, &d)
	}
	return d
}

var errUnsupported = errors.New("compile")

type engine struct {
	name string
	find func(p, f, s string, limit time.Duration) (string, error)
}

func enc(v []int) string {
	if v == nil {
		v = []int{}
	}
	b, _ := json.Marshal(v)
	return string(b)
}
func units(s string) []rune {
	u := utf16.Encode([]rune(s))
	r := make([]rune, len(u))
	for i, c := range u {
		r[i] = rune(c)
	}
	return r
}
// js16 rewrites characters outside the BMP as two \\u escapes, which is how JavaScript reads them without the u flag.
func js16(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r > 0xFFFF {
			h, l := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04X\u%04X`, h, l)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}

func engines() []engine {
	vm, err := quickjs.NewVM()
	must(err)
	_, err = vm.Eval("globalThis.__m="+js+";0", quickjs.EvalGlobal)
	must(err)
	return []engine{
		{"Go regexp (RE2)", func(p, f, s string, _ time.Duration) (string, error) {
			if f != "" {
				p = "(?" + f + ")" + p
			}
			re, err := regexp.Compile(p)
			if err != nil {
				return "", fmt.Errorf("%w: %v", errUnsupported, err)
			}
			var o []int
			for _, m := range re.FindAllStringIndex(s, -1) {
				o = append(o, len(units(s[:m[0]])), len(units(s[:m[1]])))
			}
			return enc(o), nil
		}},
		{"regexp2 v1.12.0", func(p, f, s string, d time.Duration) (string, error) {
			o := rx1.RegexOptions(rx1.ECMAScript)
			if strings.Contains(f, "i") {
				o |= rx1.IgnoreCase
			}
			if strings.Contains(f, "m") {
				o |= rx1.Multiline
			}
			re, err := rx1.Compile(p, o)
			if err != nil {
				return "", fmt.Errorf("%w: %v", errUnsupported, err)
			}
			re.MatchTimeout = d
			var out []int
			m, err := re.FindRunesMatch(units(s))
			for ; m != nil && err == nil; m, err = re.FindNextMatch(m) {
				out = append(out, m.Index, m.Index+m.Length)
			}
			return enc(out), err
		}},
		{"regexp2 v2.14.0", func(p, f, s string, d time.Duration) (string, error) {
			o := rx2.ECMAScript
			if strings.Contains(f, "i") {
				o |= rx2.IgnoreCase
			}
			if strings.Contains(f, "m") {
				o |= rx2.Multiline
			}
			re, err := rx2.Compile(js16(p), o, rx2.OptionMaxBacktrackingStackSize(stack))
			if err != nil {
				return "", fmt.Errorf("%w: %v", errUnsupported, err)
			}
			re.MatchTimeout = d
			var out []int
			m, err := re.FindRunesMatch(units(s))
			for ; m != nil && err == nil; m, err = re.FindNextMatch(m) {
				out = append(out, m.RuneIndex, m.RuneIndex+m.RuneLength)
			}
			return enc(out), err
		}},
		{"goja 9017140e7b25", func(p, f, s string, d time.Duration) (string, error) {
			r := goja.New()
			v, err := r.RunString(js)
			must(err)
			fn, _ := goja.AssertFunction(v)
			t := time.AfterFunc(d, func() { r.Interrupt("timeout") })
			defer t.Stop()
			x, err := fn(goja.Undefined(), r.ToValue(p), r.ToValue(f), r.ToValue(s))
			if err != nil {
				if strings.Contains(err.Error(), "SyntaxError") {
					err = fmt.Errorf("%w: %v", errUnsupported, err)
				}
				return "", err
			}
			return x.String(), nil
		}},
		{"regonaut v0.0.1", func(p, f, s string, _ time.Duration) (string, error) {
			fl := regonaut.FlagAnnexB
			if strings.Contains(f, "i") {
				fl |= regonaut.FlagIgnoreCase
			}
			if strings.Contains(f, "m") {
				fl |= regonaut.FlagMultiline
			}
			re, err := regonaut.CompileUtf16(utf16.Encode([]rune(p)), fl)
			if err != nil {
				return "", fmt.Errorf("%w: %v", errUnsupported, err)
			}
			var o []int
			for m := re.FindMatch(utf16.Encode([]rune(s))); m != nil; m = re.FindNextMatch(m) {
				o = append(o, m.Groups[0].Start, m.Groups[0].End)
			}
			return enc(o), nil
		}},
		{"modernc quickjs v0.28.0", func(p, f, s string, d time.Duration) (string, error) {
			must(vm.SetEvalTimeout(d))
			r, err := vm.Call("__m", p, f, s)
			if err != nil {
				if strings.Contains(err.Error(), "SyntaxError") {
					err = fmt.Errorf("%w: %v", errUnsupported, err)
				}
				return "", err
			}
			return r.(string), nil
		}},
	}
}

type pat struct{ F, Kind, P, Flags, Target string }

func load(f string, v any) {
	b, err := os.ReadFile(f)
	must(err)
	must(json.Unmarshal(b, v))
}

// safe turns panics into errors and abandons a search that outlives its own limit by 3 s.
func safe(e engine, p, f, s string, d time.Duration) (string, error, time.Duration) {
	type r struct {
		s string
		e error
	}
	c := make(chan r, 1)
	t := time.Now()
	go func() {
		defer func() {
			if x := recover(); x != nil {
				c <- r{"", fmt.Errorf("PANIC %v", x)}
			}
		}()
		s, err := e.find(p, f, s, d)
		c <- r{s, err}
	}()
	select {
	case v := <-c:
		return v.s, v.e, time.Since(t)
	case <-time.After(d + 3*time.Second):
		return "", errors.New("STILL RUNNING after limit + 3 s"), time.Since(t)
	}
}

func main() {
	es := engines()
	switch os.Args[1] {
	case "compile":
		var ps []pat
		load(os.Args[2], &ps)
		for _, e := range es {
			if o := os.Getenv("ONLY"); o != "" && !strings.Contains(e.name, o) {
				continue
			}
			n := map[string]int{}
			cases := map[string]bool{}
			for _, p := range ps {
				n[p.Kind+" total"]++
				if _, err, _ := safe(e, p.P, p.Flags, "", time.Second); err != nil {
					n[p.Kind+" rejected"]++
					cases[p.F] = true
					if !errors.Is(err, errUnsupported) {
						n["other error"]++
						fmt.Printf("    %.60v\n", err)
					}
				}
			}
			fmt.Printf("%-26s regex %d/%d compile, tool-input %d/%d compile, cases with a rejection %d, other errors %d\n", e.name, n["regex total"]-n["regex rejected"], n["regex total"], n["tool total"]-n["tool rejected"], n["tool total"], len(cases), n["other error"])
		}
	case "sample":
		var ss []struct {
			Name, P, Flags string
			Inputs, Want   []string
		}
		load(os.Args[2], &ss)
		for _, e := range es {
			ok, tot := 0, 0
			var bad []string
			for _, s := range ss {
				for i, in := range s.Inputs {
					tot++
					got, err, _ := safe(e, s.P, s.Flags, in, time.Second)
					if err == nil && got == s.Want[i] {
						ok++
					} else if err != nil {
						bad = append(bad, fmt.Sprintf("    %s [%d]: error %.90v", s.Name, i, err))
					} else {
						bad = append(bad, fmt.Sprintf("    %s [%d]: got %s want %s", s.Name, i, got, s.Want[i]))
					}
				}
			}
			fmt.Printf("%-26s %d/%d match Node\n%s\n", e.name, ok, tot, strings.Join(bad, "\n"))
		}
	case "slow":
		for _, e := range es {
			for _, c := range [][3]string{{"nested", `^(a+)+$`, strings.Repeat("a", 40) + "!"}, {"lookahead", `^(?=(a|aa)+$)b`, strings.Repeat("a", 60) + "!"}} {
				g := runtime.NumGoroutine()
				_, err, d := safe(e, c[1], "", c[2], 500*time.Millisecond)
				got, err2, d2 := safe(e, "b", "", "abc", 500*time.Millisecond)
				fmt.Printf("%-26s %-9s limit 500ms: returned in %v err=%.80v | next search %s err=%v in %v | goroutines %+d\n", e.name, c[0], d.Round(time.Millisecond), err, got, err2, d2.Round(time.Millisecond), runtime.NumGoroutine()-g)
			}
		}
	case "big": // every suite pattern against one invented 2 MB trace; engines compared with each other, not with Node
		var ps []pat
		load(os.Args[2], &ps)
		var b strings.Builder
		for i := 0; b.Len() < envInt("KB", 2048)<<10; i++ {
			fmt.Fprintf(&b, "{\"type\":\"assistant\",\"n\":%d,\"name\":\"%s\",\"input\":{\"command\":\"echo \\\"step %d\\\"\",\"file_path\":\"src/a%d.txt\"}}\n", i, []string{"Bash", "Read", "Edit", "Write"}[i%4], i, i)
		}
		in := b.String()
		seen := map[string]bool{}
		res := map[string][]string{}
		for _, e := range es {
			if strings.HasPrefix(e.name, "regonaut") || strings.HasPrefix(e.name, "goja") || strings.HasPrefix(e.name, "Go ") || strings.Contains(e.name, "v1.12") || (os.Getenv("ONLY") != "" && !strings.Contains(e.name, os.Getenv("ONLY"))) {
				continue
			}
			clear(seen)
			var ds []time.Duration
			errs := map[string]int{}
			for _, p := range ps {
				if os.Getenv("TRACE") != "" && p.Target != "trace" {
					continue
				}
				if seen[p.P+"\x00"+p.Flags] {
					continue
				}
				seen[p.P+"\x00"+p.Flags] = true
				got, err, d := safe(e, p.P, p.Flags, in, 2*time.Second)
				if err != nil {
					got = "ERR"
					errs[fmt.Sprintf("%.60v", err)]++
				}
				ds = append(ds, d)
				res[e.name] = append(res[e.name], got)
			}
			sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
			fmt.Printf("%-26s %d patterns, median %v p95 %v max %v errors %v\n", e.name, len(ds), ds[len(ds)/2].Round(time.Millisecond), ds[len(ds)*95/100].Round(time.Millisecond), ds[len(ds)-1].Round(time.Millisecond), errs)
		}
		if os.Getenv("ONLY") != "" {
			return
		}
		a, c := res["regexp2 v2.14.0"], res["modernc quickjs v0.28.0"]
		same, diff, err := 0, 0, 0
		for i := range a {
			if a[i] == "ERR" || c[i] == "ERR" {
				err++
			} else if a[i] == c[i] {
				same++
			} else {
				diff++
			}
		}
		fmt.Printf("regexp2 v2 vs quickjs: same %d, different %d, at least one error %d\n", same, diff, err)
	case "yaml":
		var ps []pat
		load(os.Args[3], &ps)
		want := map[string][]string{}
		for _, p := range ps {
			if p.Kind == "regex" {
				want[p.F] = append(want[p.F], p.P)
			}
		}
		for _, l := range []struct {
			n string
			u func([]byte, any) error
		}{{"go.yaml.in/yaml v3.0.6", yaml3.Unmarshal}, {"go.yaml.in/yaml v4.0.0", func(b []byte, v any) error { return yaml4.Unmarshal(b, v) }}, {"goccy/go-yaml v1.19.2", func(b []byte, v any) error { return goccy.Unmarshal(b, v) }}} {
			same, n := 0, 0
			bad := map[string]int{}
			for f, w := range want {
				n++
				raw, err := os.ReadFile(filepath.Join(os.Args[2], f))
				must(err)
				var c struct {
					Graders []struct {
						Type    string
						Pattern string
					}
				}
				if err := l.u(raw, &c); err != nil {
					k := "parse error"
					if strings.ContainsRune(string(raw), 0xFFFF) {
						k += " (the U+FFFF case): " + fmt.Sprintf("%.70v", err)
					}
					bad[k]++
					continue
				}
				var got []string
				for _, g := range c.Graders {
					if g.Type == "regex" {
						got = append(got, g.Pattern)
					}
				}
				if enc2(got) == enc2(w) {
					same++
				} else {
					bad["patterns differ from Node's parser"]++
				}
			}
			fmt.Printf("%-24s %d/%d cases give the same regex patterns as Node's yaml; %v\n", l.n, same, n, bad)
		}
	}
}
func enc2(v []string) string { b, _ := json.Marshal(v); return string(b) }
