package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const baselinePath = "tools/comments/baseline.txt"

var (
	exempt        = []string{".agents/**", ".claude/**", "tools/modules/*.txt", "**/*.md", "LICENSE", "go.sum", "go.mod", "**/testdata/**", baselinePath}
	goDirective   = regexp.MustCompile(`^//(go:|nolint|line |export |extern |#cgo)`)
	hashDirective = regexp.MustCompile(`^#\s*(!|shellcheck |yaml-language-server:|v\d+\.\d+\.\d+$)`)
	hashComment   = regexp.MustCompile(`(^|\s)#.*$`)
)

type comment struct {
	file string
	line int
	text string
}

func main() {
	list := flag.Bool("list", false, "print every comment line as file:line: text")
	update := flag.Bool("update", false, "rewrite the baseline; counts may only fall")
	flag.Parse()

	files, err := trackedFiles()
	if err != nil {
		fail(err)
	}
	counts := map[string]int{}
	for _, f := range files {
		cs, err := comments(f)
		if err != nil {
			fail(err)
		}
		for _, c := range cs {
			counts[c.file]++
			if *list {
				fmt.Printf("%s:%d: %s\n", c.file, c.line, c.text)
			}
		}
	}
	if *list {
		return
	}
	baseline, err := readBaseline()
	if os.IsNotExist(err) && *update {
		if err := writeBaseline(counts); err != nil {
			fail(err)
		}
		return
	}
	if err != nil {
		fail(err)
	}
	var over []string
	for f, n := range counts {
		if n > baseline[f] {
			over = append(over, fmt.Sprintf("%s: %d comment lines, baseline allows %d", f, n, baseline[f]))
		}
	}
	sort.Strings(over)
	if len(over) > 0 {
		for _, o := range over {
			fmt.Fprintln(os.Stderr, o)
		}
		fmt.Fprintln(os.Stderr, "Delete the comments (see docs/agents/comments.md).")
		os.Exit(1)
	}
	if *update {
		if err := writeBaseline(counts); err != nil {
			fail(err)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(2)
}

func trackedFiles() ([]string, error) {
	out, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	var files []string
	for _, f := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if f != "" && !isExempt(f) {
			files = append(files, f)
		}
	}
	return files, nil
}

func isExempt(f string) bool {
	for _, g := range exempt {
		switch {
		case strings.HasSuffix(g, "/**") && strings.HasPrefix(f, strings.TrimSuffix(g, "**")):
			return true
		case strings.HasPrefix(g, "**/") && strings.Contains(g, "/**"):
			if strings.Contains("/"+f, "/"+strings.Trim(g, "*/")+"/") {
				return true
			}
		case strings.HasPrefix(g, "**/"):
			if ok, _ := path.Match(strings.TrimPrefix(g, "**/"), path.Base(f)); ok {
				return true
			}
		default:
			if ok, _ := path.Match(g, f); ok {
				return true
			}
		}
	}
	return false
}

func comments(f string) ([]comment, error) {
	src, err := os.ReadFile(f) //nolint:gosec // G304: f comes from git ls-files in the maintainer's own checkout.
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(f, ".go") {
		return goComments(f, src)
	}
	switch path.Ext(f) {
	case ".sh", ".yml", ".yaml", ".toml", ".txt", "":
		return hashComments(f, src), nil
	}
	return nil, nil
}

func goComments(f string, src []byte) ([]comment, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, f, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	lines := map[int]string{}
	for _, g := range file.Comments {
		for _, c := range g.List {
			if goDirective.MatchString(c.Text) {
				continue
			}
			start := fset.Position(c.Pos()).Line
			for i, l := range strings.Split(c.Text, "\n") {
				lines[start+i] = strings.TrimSpace(l)
			}
		}
	}
	var cs []comment
	for n, t := range lines {
		cs = append(cs, comment{f, n, t})
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].line < cs[j].line })
	return cs, nil
}

func hashComments(f string, src []byte) []comment {
	var cs []comment
	s := bufio.NewScanner(bytes.NewReader(src))
	s.Buffer(nil, 1<<20)
	for n := 1; s.Scan(); n++ {
		line := s.Text()
		m := hashComment.FindString(line)
		if m == "" || strings.Contains(m, "${{") || inQuotes(line, len(line)-len(m)) {
			continue
		}
		text := strings.TrimSpace(m)
		if hashDirective.MatchString(text) {
			continue
		}
		cs = append(cs, comment{f, n, text})
	}
	return cs
}

func inQuotes(line string, at int) bool {
	single, double := false, false
	for i := 0; i < at; i++ {
		switch line[i] {
		case '\'':
			if !double {
				single = !single
			}
		case '"':
			if !single {
				double = !double
			}
		}
	}
	return single || double
}

func readBaseline() (map[string]int, error) {
	data, err := os.ReadFile(baselinePath)
	if err != nil {
		return nil, err
	}
	b := map[string]int{}
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		n, f, ok := strings.Cut(l, " ")
		if !ok {
			continue
		}
		v, err := strconv.Atoi(n)
		if err != nil {
			return nil, fmt.Errorf("%s: %q: %w", baselinePath, l, err)
		}
		b[f] = v
	}
	return b, nil
}

func writeBaseline(counts map[string]int) error {
	var files []string
	for f, n := range counts {
		if n > 0 {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	var buf bytes.Buffer
	for _, f := range files {
		fmt.Fprintf(&buf, "%d %s\n", counts[f], f)
	}
	return os.WriteFile(baselinePath, buf.Bytes(), 0o600)
}
