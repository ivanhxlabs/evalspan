package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type strictJSONAllowEntry struct {
	path    string
	symbols []string
	reason  string
}

var strictJSONAllowlist = []strictJSONAllowEntry{
	{
		path:    "internal/strictjson/",
		symbols: []string{"Unmarshal", "NewDecoder"},
		reason:  "implements internal/strictjson validation and decoding helpers",
	},
	{
		path:    "internal/fakemodel/",
		symbols: []string{"Unmarshal"},
		reason:  "fake Anthropic/OpenAI HTTP wire-format service for offline tests and adapter checks",
	},
	{
		path:    "internal/claudecode/translate.go",
		symbols: []string{"Unmarshal"},
		reason:  "translates Claude Code stream-json wire records after strictjson.DecodeOpen",
	},
	{
		path:    "internal/pi/translate.go",
		symbols: []string{"Unmarshal"},
		reason:  "translates Pi JSONL wire records after strictjson.DecodeOpen",
	},
	{
		path:    "internal/events/events.go",
		symbols: []string{"Unmarshal"},
		reason:  "decodes typed fields and structs only after strictjson.Decode and schema validation",
	},
	{
		path:    "internal/compat/builtin.go",
		symbols: []string{"Unmarshal"},
		reason:  "inspects raw built-in harness stdout during offline compatibility checks",
	},
	{
		path:    "internal/compat/eval.go",
		symbols: []string{"Unmarshal"},
		reason:  "checks non-empty JSON objects and compares raw run vs translated event JSON values structurally during compatibility checks",
	},
	{
		path:    "internal/compat/probe.go",
		symbols: []string{"Unmarshal"},
		reason:  "compares already-validated EquivalentInput maps against fake-model probe turns",
	},
	{
		path:    "internal/compat/run.go",
		symbols: []string{"Unmarshal"},
		reason:  "reads fake-model JSONL logs and peeks at streaming start events before events.Read",
	},
	{
		path:    "internal/check/tool.go",
		symbols: []string{"NewDecoder"},
		reason:  "uses json.NewDecoder with UseNumber to reformat validated json.RawMessage",
	},
	{
		path:    "cmd/fake-model/main.go",
		symbols: []string{"Unmarshal"},
		reason:  "standalone fake-model helper binary reading --tool-calls JSON fixture",
	},
	{
		path:    "cmd/scripted-adapter/main.go",
		symbols: []string{"Unmarshal"},
		reason:  "standalone test-helper adapter decoding stdin request and verbatim string fixtures",
	},
}

func main() {
	root := flag.String("root", ".", "repository root to inspect")
	listAllowlist := flag.Bool("list-allowlist", false, "print the documented strict-JSON allowlist and exit")
	flag.Parse()

	if flag.NArg() != 0 {
		fail(errors.New("usage: invariants [--root DIR] [--list-allowlist]"))
	}
	if *listAllowlist {
		for _, e := range strictJSONAllowlist {
			fmt.Printf("%s [%s]: %s\n", e.path, strings.Join(e.symbols, ","), e.reason)
		}
		return
	}
	violations, err := checkRepo(*root)
	if err != nil {
		fail(err)
	}
	if len(violations) > 0 {
		for _, v := range violations {
			fmt.Fprintln(os.Stderr, v)
		}
		os.Exit(1)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(2)
}

func checkRepo(root string) ([]string, error) {
	modulePath, err := readModulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}

	var violations []string
	scanned := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			name := d.Name()
			if name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		scanned++

		if strings.HasSuffix(rel, "_test.go") && !isAllowedTestPath(rel) {
			violations = append(violations, fmt.Sprintf("%s: test file outside e2e/ and tools/", rel))
		}

		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}

		if strings.HasPrefix(rel, "e2e/") {
			impViolations, err := checkE2EImports(fset, rel, modulePath, file)
			if err != nil {
				return err
			}
			violations = append(violations, impViolations...)
		}
		if isStrictJSONScope(rel) {
			jsonViolations, err := checkStrictJSON(fset, rel, file)
			if err != nil {
				return err
			}
			violations = append(violations, jsonViolations...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if scanned == 0 {
		return nil, errors.New("no Go files found to check")
	}
	slices.Sort(violations)
	return violations, nil
}

func isAllowedTestPath(rel string) bool {
	return strings.HasPrefix(rel, "e2e/") || strings.HasPrefix(rel, "tools/")
}

func isStrictJSONScope(rel string) bool {
	return strings.HasPrefix(rel, "internal/") || strings.HasPrefix(rel, "cmd/")
}

func isInternalImport(modulePath, impPath string) bool {
	prefix := modulePath + "/internal"
	return impPath == prefix || strings.HasPrefix(impPath, prefix+"/")
}

func checkE2EImports(fset *token.FileSet, rel, modulePath string, file *ast.File) ([]string, error) {
	var violations []string
	for _, imp := range file.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid import %s: %w", rel, imp.Path.Value, err)
		}
		if isInternalImport(modulePath, impPath) {
			line := fset.Position(imp.Pos()).Line
			violations = append(violations, fmt.Sprintf("%s:%d: e2e package imports internal package %q", rel, line, impPath))
		}
	}
	return violations, nil
}

func checkStrictJSON(fset *token.FileSet, rel string, file *ast.File) ([]string, error) {
	jsonAliases := map[string]string{}
	dotV1, dotV2 := false, false
	for _, imp := range file.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid import %s: %w", rel, imp.Path.Value, err)
		}
		if impPath != "encoding/json" && impPath != "encoding/json/v2" {
			continue
		}
		switch {
		case imp.Name == nil:
			jsonAliases["json"] = impPath
		case imp.Name.Name == "_":
		case imp.Name.Name == ".":
			if impPath == "encoding/json" {
				dotV1 = true
			} else {
				dotV2 = true
			}
		default:
			jsonAliases[imp.Name.Name] = impPath
		}
	}
	if len(jsonAliases) == 0 && !dotV1 && !dotV2 {
		return nil, nil
	}

	skipIdent := map[*ast.Ident]bool{}
	var violations []string
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.SelectorExpr:
			skipIdent[n.Sel] = true
			if x, ok := n.X.(*ast.Ident); ok && x.Obj == nil {
				if pkg, ok := jsonAliases[x.Name]; ok && isForbiddenJSONSymbol(pkg, n.Sel.Name) && !isAllowlistedJSON(rel, n.Sel.Name) {
					line := fset.Position(n.Sel.Pos()).Line
					violations = append(violations, fmt.Sprintf("%s:%d: raw %s.%s is forbidden here; use internal/strictjson", rel, line, pkg, n.Sel.Name))
				}
			}
		case *ast.KeyValueExpr:
			if id, ok := n.Key.(*ast.Ident); ok {
				skipIdent[id] = true
			}
		case *ast.FuncDecl:
			skipIdent[n.Name] = true
		case *ast.TypeSpec:
			skipIdent[n.Name] = true
		case *ast.ValueSpec:
			for _, id := range n.Names {
				skipIdent[id] = true
			}
		case *ast.Field:
			for _, id := range n.Names {
				skipIdent[id] = true
			}
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, expr := range n.Lhs {
					if id, ok := expr.(*ast.Ident); ok {
						skipIdent[id] = true
					}
				}
			}
		case *ast.LabeledStmt:
			skipIdent[n.Label] = true
		case *ast.BranchStmt:
			if n.Label != nil {
				skipIdent[n.Label] = true
			}
		case *ast.Ident:
			if (!dotV1 && !dotV2) || skipIdent[n] || n.Obj != nil {
				return true
			}
			if dotV1 && isForbiddenJSONSymbol("encoding/json", n.Name) && !isAllowlistedJSON(rel, n.Name) {
				line := fset.Position(n.Pos()).Line
				violations = append(violations, fmt.Sprintf("%s:%d: raw encoding/json.%s is forbidden here; use internal/strictjson", rel, line, n.Name))
			}
			if dotV2 && isForbiddenJSONSymbol("encoding/json/v2", n.Name) && !isAllowlistedJSON(rel, n.Name) {
				line := fset.Position(n.Pos()).Line
				violations = append(violations, fmt.Sprintf("%s:%d: raw encoding/json/v2.%s is forbidden here; use internal/strictjson", rel, line, n.Name))
			}
		}
		return true
	})
	return violations, nil
}

func isForbiddenJSONSymbol(pkg, sym string) bool {
	if pkg == "encoding/json" {
		return sym == "Unmarshal" || sym == "NewDecoder"
	}
	if pkg == "encoding/json/v2" {
		return strings.HasPrefix(sym, "Unmarshal")
	}
	return false
}

func isAllowlistedJSON(rel, sym string) bool {
	for _, e := range strictJSONAllowlist {
		matched := false
		if strings.HasSuffix(e.path, "/") {
			matched = strings.HasPrefix(rel, e.path)
		} else {
			matched = rel == e.path
		}
		if matched && slices.Contains(e.symbols, sym) {
			return true
		}
	}
	return false
}

func readModulePath(goModPath string) (string, error) {
	f, err := os.Open(goModPath) //nolint:gosec // G304: goModPath is <root>/go.mod passed by the caller.
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "module" {
			mod := strings.Trim(fields[1], `"`)
			if mod != "" {
				return mod, nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%s: missing module directive", goModPath)
}
