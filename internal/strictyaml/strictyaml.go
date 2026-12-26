package strictyaml

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const (
	maxAliasExpansions = 64
	maxExpandedNodes   = 10_000
	maxNestingDepth    = 64
)

func Decode(data []byte, v any) error {
	raw, err := ToJSON(data, false)
	if err != nil {
		return err
	}
	return strictjson.Decode(raw, v)
}

func DecodeOptional(data []byte, v any) error {
	raw, err := ToJSON(data, true)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	return strictjson.Decode(raw, v)
}

func ToJSON(data []byte, allowEmpty bool) ([]byte, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("not valid UTF-8")
	}
	if err := checkDoubleQuotedSurrogates(string(data)); err != nil {
		return nil, err
	}
	if isBlankOrComments(data) {
		if allowEmpty {
			return nil, nil
		}
		return nil, errors.New("no YAML document")
	}
	file, err := parser.ParseBytes(data, 0)
	if err != nil {
		return nil, formatParseError(err)
	}
	if len(file.Docs) == 0 {
		if allowEmpty {
			return nil, nil
		}
		return nil, errors.New("no YAML document")
	}
	var realDocs []*ast.DocumentNode
	for _, doc := range file.Docs {
		if dir, ok := doc.Body.(*ast.DirectiveNode); ok {
			if isYAMLVersionDirective(dir) {
				continue
			}
			return nil, fmt.Errorf("unsafe YAML directive %q isn't allowed", strings.TrimSpace(dir.String()))
		}
		realDocs = append(realDocs, doc)
	}
	if len(realDocs) == 0 {
		if allowEmpty {
			return nil, nil
		}
		return nil, errors.New("no YAML document")
	}
	if len(realDocs) > 1 {
		return nil, errors.New("multiple YAML documents aren't supported")
	}
	body := realDocs[0].Body
	if body == nil {
		if allowEmpty {
			return nil, nil
		}
		return nil, errors.New("empty YAML document")
	}
	c := &converter{
		anchors:   map[string]ast.Node{},
		resolving: map[string]bool{},
	}
	val, err := c.convert(body, 0)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(val); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func isYAMLVersionDirective(dir *ast.DirectiveNode) bool {
	if dir == nil {
		return false
	}
	text := strings.TrimSpace(dir.String())
	rest, ok := strings.CutPrefix(text, "%YAML")
	if !ok {
		return false
	}
	fields := strings.Fields(rest)
	return len(fields) == 1 && (fields[0] == "1.1" || fields[0] == "1.2")
}

func isBlankOrComments(data []byte) bool {
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			return false
		}
	}
	return true
}

func formatParseError(err error) error {
	var dup *yaml.DuplicateKeyError
	if errors.As(err, &dup) {
		return fmt.Errorf("duplicate key in YAML: %s", dup.Message)
	}
	msg := err.Error()
	if strings.Contains(msg, "already defined") {
		return fmt.Errorf("duplicate key in YAML: %s", msg)
	}
	return err
}

func checkDoubleQuotedSurrogates(src string) error {
	lineStarts := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}
	for _, tk := range lexer.Tokenize(src) {
		if tk.Type != token.DoubleQuoteType {
			continue
		}
		raw := tk.Origin
		if tk.Position != nil {
			if extracted, ok := extractRawDoubleQuoted(src, lineStarts, tk.Position.Line, tk.Position.Column); ok {
				raw = extracted
			}
		}
		if err := checkYAMLSurrogates(raw); err != nil {
			return err
		}
	}
	return nil
}

func extractRawDoubleQuoted(src string, lineStarts []int, line, col int) (string, bool) {
	if line < 1 || line > len(lineStarts) || col < 1 {
		return "", false
	}
	idx := lineStarts[line-1]
	for c := 1; c < col && idx < len(src); c++ {
		_, size := utf8.DecodeRuneInString(src[idx:])
		idx += size
	}
	if idx >= len(src) || src[idx] != '"' {
		return "", false
	}
	start := idx + 1
	for i := start; i < len(src); i++ {
		if src[i] == '\\' {
			i++
			continue
		}
		if src[i] == '"' {
			return src[start:i], true
		}
	}
	return src[start:], true
}

func checkYAMLSurrogates(raw string) error {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' || i+1 >= len(raw) {
			continue
		}
		switch raw[i+1] {
		case 'u':
			if i+6 > len(raw) {
				return errors.New("truncated Unicode escape in YAML string")
			}
			unit, err := strconv.ParseUint(raw[i+2:i+6], 16, 16)
			if err != nil {
				return fmt.Errorf("invalid Unicode escape in YAML string: %w", err)
			}
			if unit >= 0xd800 && unit <= 0xdfff {
				if unit >= 0xdc00 || i+12 > len(raw) || raw[i+6] != '\\' || raw[i+7] != 'u' {
					return errors.New("unpaired UTF-16 surrogate in YAML string")
				}
				low, err := strconv.ParseUint(raw[i+8:i+12], 16, 16)
				if err != nil || low < 0xdc00 || low > 0xdfff {
					return errors.New("unpaired UTF-16 surrogate in YAML string")
				}
				i += 11
			} else {
				i += 5
			}
		case 'U':
			if i+10 > len(raw) {
				return errors.New("truncated Unicode escape in YAML string")
			}
			cp, err := strconv.ParseUint(raw[i+2:i+10], 16, 32)
			if err != nil {
				return fmt.Errorf("invalid Unicode escape in YAML string: %w", err)
			}
			if cp >= 0xd800 && cp <= 0xdfff {
				return errors.New("unpaired UTF-16 surrogate in YAML string")
			}
			i += 9
		default:
			i++
		}
	}
	return nil
}

type converter struct {
	anchors   map[string]ast.Node
	resolving map[string]bool
	aliases   int
	nodes     int
}

func (c *converter) convert(node ast.Node, depth int) (any, error) {
	if depth > maxNestingDepth {
		return nil, fmt.Errorf("YAML nesting exceeds limit of %d", maxNestingDepth)
	}
	c.nodes++
	if c.nodes > maxExpandedNodes {
		return nil, fmt.Errorf("excessive YAML aliases or nodes (limit %d exceeded)", maxExpandedNodes)
	}
	if node == nil {
		return nil, nil
	}
	switch n := node.(type) {
	case *ast.DirectiveNode:
		return nil, fmt.Errorf("unsafe YAML directive %q isn't allowed", strings.TrimSpace(n.String()))
	case *ast.AnchorNode:
		name := nodeName(n.Name)
		if name == "" {
			return nil, errors.New("empty YAML anchor name")
		}
		if c.resolving[name] {
			return nil, fmt.Errorf("YAML alias cycle involving anchor %q", name)
		}
		c.anchors[name] = n.Value
		c.resolving[name] = true
		val, err := c.convert(n.Value, depth+1)
		delete(c.resolving, name)
		return val, err
	case *ast.AliasNode:
		name := nodeName(n.Value)
		if name == "" {
			return nil, errors.New("empty YAML alias name")
		}
		if c.resolving[name] {
			return nil, fmt.Errorf("YAML alias cycle involving anchor %q", name)
		}
		target, ok := c.anchors[name]
		if !ok {
			return nil, fmt.Errorf("unknown YAML alias %q", "*"+name)
		}
		c.aliases++
		if c.aliases > maxAliasExpansions {
			return nil, fmt.Errorf("excessive YAML aliases (limit %d exceeded)", maxAliasExpansions)
		}
		c.resolving[name] = true
		val, err := c.convert(target, depth+1)
		delete(c.resolving, name)
		return val, err
	case *ast.TagNode:
		return c.convertTag(n, depth)
	case *ast.MappingNode:
		return c.convertMapping(n.Values, depth)
	case *ast.MappingValueNode:
		return c.convertMapping([]*ast.MappingValueNode{n}, depth)
	case *ast.SequenceNode:
		out := make([]any, 0, len(n.Values))
		for _, elem := range n.Values {
			v, err := c.convert(elem, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case *ast.StringNode:
		return n.Value, nil
	case *ast.LiteralNode:
		if n.Value == nil {
			return "", nil
		}
		return n.Value.Value, nil
	case *ast.IntegerNode:
		return n.Value, nil
	case *ast.FloatNode:
		if math.IsNaN(n.Value) || math.IsInf(n.Value, 0) {
			return nil, errors.New("non-finite YAML number isn't allowed")
		}
		return n.Value, nil
	case *ast.InfinityNode, *ast.NanNode:
		return nil, errors.New("non-finite YAML number isn't allowed")
	case *ast.BoolNode:
		return n.Value, nil
	case *ast.NullNode:
		return nil, nil
	case *ast.MappingKeyNode:
		return c.convert(n.Value, depth+1)
	default:
		return nil, fmt.Errorf("unsupported YAML node type %s", node.Type())
	}
}

func (c *converter) convertTag(n *ast.TagNode, depth int) (any, error) {
	if n.Directive != nil {
		return nil, fmt.Errorf("unsafe YAML tag directive %q", strings.TrimSpace(n.Directive.String()))
	}
	tag := ""
	if n.Start != nil {
		tag = n.Start.Value
	}
	switch tag {
	case "!!str", "tag:yaml.org,2002:str":
		val, err := c.convert(n.Value, depth+1)
		if err != nil {
			return nil, err
		}
		s, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("YAML tag %q requires a string", tag)
		}
		return s, nil
	case "!!int", "tag:yaml.org,2002:int":
		val, err := c.convert(n.Value, depth+1)
		if err != nil {
			return nil, err
		}
		switch v := val.(type) {
		case int64, uint64:
			return v, nil
		default:
			return nil, fmt.Errorf("YAML tag %q requires an integer", tag)
		}
	case "!!float", "tag:yaml.org,2002:float":
		val, err := c.convert(n.Value, depth+1)
		if err != nil {
			return nil, err
		}
		switch v := val.(type) {
		case float64:
			return v, nil
		case int64:
			return float64(v), nil
		case uint64:
			return float64(v), nil
		default:
			return nil, fmt.Errorf("YAML tag %q requires a number", tag)
		}
	case "!!bool", "tag:yaml.org,2002:bool":
		val, err := c.convert(n.Value, depth+1)
		if err != nil {
			return nil, err
		}
		b, ok := val.(bool)
		if !ok {
			return nil, fmt.Errorf("YAML tag %q requires a boolean", tag)
		}
		return b, nil
	case "!!seq", "tag:yaml.org,2002:seq":
		val, err := c.convert(n.Value, depth+1)
		if err != nil {
			return nil, err
		}
		if _, ok := val.([]any); !ok {
			return nil, fmt.Errorf("YAML tag %q requires a sequence", tag)
		}
		return val, nil
	case "!!map", "tag:yaml.org,2002:map":
		val, err := c.convert(n.Value, depth+1)
		if err != nil {
			return nil, err
		}
		if _, ok := val.(map[string]any); !ok {
			return nil, fmt.Errorf("YAML tag %q requires a mapping", tag)
		}
		return val, nil
	case "!!null", "tag:yaml.org,2002:null":
		val, err := c.convert(n.Value, depth+1)
		if err != nil {
			return nil, err
		}
		if val != nil {
			return nil, fmt.Errorf("YAML tag %q requires null", tag)
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("unsafe YAML tag %q isn't allowed", tag)
	}
}

func (c *converter) convertMapping(entries []*ast.MappingValueNode, depth int) (map[string]any, error) {
	out := make(map[string]any, len(entries))
	explicit := make(map[string]bool, len(entries))
	var mergeNode ast.Node
	sawMerge := false
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		if isMergeKey(entry.Key) {
			if sawMerge {
				return nil, errors.New(`duplicate key "<<" in YAML mapping`)
			}
			sawMerge = true
			mergeNode = entry.Value
			continue
		}
		keyVal, err := c.convert(entry.Key, depth+1)
		if err != nil {
			return nil, err
		}
		key, ok := keyVal.(string)
		if !ok {
			return nil, fmt.Errorf("YAML mapping key must be a string, not %T", keyVal)
		}
		if explicit[key] {
			return nil, fmt.Errorf("duplicate key %q in YAML mapping", key)
		}
		explicit[key] = true
		val, err := c.convert(entry.Value, depth+1)
		if err != nil {
			return nil, err
		}
		out[key] = val
	}
	if sawMerge {
		if err := c.applyMerge(out, explicit, mergeNode, depth+1); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (c *converter) applyMerge(out map[string]any, explicit map[string]bool, node ast.Node, depth int) error {
	val, err := c.convert(node, depth)
	if err != nil {
		return err
	}
	switch v := val.(type) {
	case map[string]any:
		mergeMap(out, explicit, v)
		return nil
	case []any:
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				return errors.New(`YAML merge key "<<" sequence must contain only mappings`)
			}
			mergeMap(out, explicit, m)
		}
		return nil
	default:
		return errors.New(`YAML merge key "<<" requires a mapping or sequence of mappings`)
	}
}

func mergeMap(out map[string]any, explicit map[string]bool, src map[string]any) {
	for k, mv := range src {
		if !explicit[k] {
			if _, exists := out[k]; !exists {
				out[k] = mv
			}
		}
	}
}

func isMergeKey(k ast.MapKeyNode) bool {
	if k == nil {
		return false
	}
	if _, ok := k.(*ast.MergeKeyNode); ok {
		return true
	}
	return k.IsMergeKey()
}

func nodeName(n ast.Node) string {
	if n == nil {
		return ""
	}
	if s, ok := n.(*ast.StringNode); ok {
		return s.Value
	}
	return strings.TrimSpace(n.String())
}
