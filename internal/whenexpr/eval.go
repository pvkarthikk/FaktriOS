// Package whenexpr provides a safe, zero-eval recursive-descent evaluator for
// stage `when` and dependency `when` expressions and nested JSONPath lookups (P0.6).
package whenexpr

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// ResolveJSONPath traverses a dotted/indexed path such as "$.payload.a.b[0].c",
// "payload.a.b", or "inputs.flag" against root. Returns (value, true) if found.
func ResolveJSONPath(path string, root any) (any, bool) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, false
	}
	p = strings.TrimPrefix(p, "$.")
	p = strings.TrimPrefix(p, "$")
	if p == "" {
		return root, true
	}

	segs, err := parsePathSegments(p)
	if err != nil {
		return nil, false
	}
	cur := root
	for _, seg := range segs {
		if seg.isIndex {
			arr, ok := toSlice(cur)
			if !ok || seg.index < 0 || seg.index >= len(arr) {
				return nil, false
			}
			cur = arr[seg.index]
		} else {
			m, ok := cur.(map[string]any)
			if !ok {
				return nil, false
			}
			v, exists := m[seg.key]
			if !exists {
				return nil, false
			}
			cur = v
		}
	}
	return cur, true
}

type pathSeg struct {
	key     string
	index   int
	isIndex bool
}

func parsePathSegments(p string) ([]pathSeg, error) {
	var segs []pathSeg
	i := 0
	n := len(p)
	for i < n {
		if p[i] == '.' {
			i++
			continue
		}
		if p[i] == '[' {
			end := strings.IndexByte(p[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("unclosed '[' in path %q", p)
			}
			raw := strings.TrimSpace(p[i+1 : i+end])
			if (strings.HasPrefix(raw, "'") && strings.HasSuffix(raw, "'")) ||
				(strings.HasPrefix(raw, "\"") && strings.HasSuffix(raw, "\"")) {
				segs = append(segs, pathSeg{key: raw[1 : len(raw)-1]})
			} else {
				idx, err := strconv.Atoi(raw)
				if err != nil {
					return nil, fmt.Errorf("invalid index %q in path %q", raw, p)
				}
				segs = append(segs, pathSeg{index: idx, isIndex: true})
			}
			i += end + 1
			continue
		}
		start := i
		for i < n && p[i] != '.' && p[i] != '[' {
			i++
		}
		key := strings.TrimSpace(p[start:i])
		if key != "" {
			segs = append(segs, pathSeg{key: key})
		}
	}
	return segs, nil
}

func toSlice(v any) ([]any, bool) {
	switch t := v.(type) {
	case []any:
		return t, true
	case []string:
		out := make([]any, len(t))
		for i, s := range t {
			out[i] = s
		}
		return out, true
	default:
		return nil, false
	}
}

// Eval evaluates a boolean condition expression against vars without any dynamic
// code execution. Empty expressions evaluate to true. Syntax errors fail closed
// by returning (false, err).
func Eval(expr string, vars map[string]any) (bool, error) {
	s := strings.TrimSpace(expr)
	if s == "" {
		return true, nil
	}
	toks, err := tokenize(s)
	if err != nil {
		return false, err
	}
	p := &parser{toks: toks, vars: vars}
	val, err := p.parseOr()
	if err != nil {
		return false, err
	}
	if p.pos < len(p.toks) {
		return false, fmt.Errorf("unexpected token %q in expression %q", p.toks[p.pos].val, expr)
	}
	return isTruthy(val), nil
}

type tokKind int

const (
	tokEOF tokKind = iota
	tokLParen
	tokRParen
	tokLBracket
	tokRBracket
	tokComma
	tokAnd
	tokOr
	tokNot
	tokOp
	tokString
	tokNumber
	tokIdent
)

type token struct {
	kind tokKind
	val  string
}

func tokenize(s string) ([]token, error) {
	var out []token
	i := 0
	n := len(s)
	for i < n {
		c := s[i]
		if unicode.IsSpace(rune(c)) {
			i++
			continue
		}
		switch c {
		case '(':
			out = append(out, token{kind: tokLParen, val: "("})
			i++
		case ')':
			out = append(out, token{kind: tokRParen, val: ")"})
			i++
		case '[':
			out = append(out, token{kind: tokLBracket, val: "["})
			i++
		case ']':
			out = append(out, token{kind: tokRBracket, val: "]"})
			i++
		case ',':
			out = append(out, token{kind: tokComma, val: ","})
			i++
		case '&':
			if i+1 < n && s[i+1] == '&' {
				out = append(out, token{kind: tokAnd, val: "&&"})
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '&' in %q", s)
			}
		case '|':
			if i+1 < n && s[i+1] == '|' {
				out = append(out, token{kind: tokOr, val: "||"})
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '|' in %q", s)
			}
		case '!':
			if i+1 < n && s[i+1] == '=' {
				out = append(out, token{kind: tokOp, val: "!="})
				i += 2
			} else {
				out = append(out, token{kind: tokNot, val: "!"})
				i++
			}
		case '=':
			if i+1 < n && s[i+1] == '=' {
				out = append(out, token{kind: tokOp, val: "=="})
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '=' (use '==') in %q", s)
			}
		case '<':
			if i+1 < n && s[i+1] == '=' {
				out = append(out, token{kind: tokOp, val: "<="})
				i += 2
			} else {
				out = append(out, token{kind: tokOp, val: "<"})
				i++
			}
		case '>':
			if i+1 < n && s[i+1] == '=' {
				out = append(out, token{kind: tokOp, val: ">="})
				i += 2
			} else {
				out = append(out, token{kind: tokOp, val: ">"})
				i++
			}
		case '\'', '"':
			quote := c
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				if s[i] == '\\' && i+1 < n {
					i++
					sb.WriteByte(s[i])
					i++
					continue
				}
				if s[i] == quote {
					i++
					closed = true
					break
				}
				sb.WriteByte(s[i])
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string literal in %q", s)
			}
			out = append(out, token{kind: tokString, val: sb.String()})
		default:
			if c == '-' && i+1 < n && unicode.IsDigit(rune(s[i+1])) || unicode.IsDigit(rune(c)) {
				start := i
				if c == '-' {
					i++
				}
				for i < n && (unicode.IsDigit(rune(s[i])) || s[i] == '.') {
					i++
				}
				out = append(out, token{kind: tokNumber, val: s[start:i]})
			} else if isIdentStart(c) {
				start := i
				for i < n && isIdentPart(s[i]) {
					// Include bracket index suffixes like items[0].name inside a single path token.
					if s[i] == '[' {
						end := strings.IndexByte(s[i:], ']')
						if end < 0 {
							return nil, fmt.Errorf("unclosed '[' in %q", s)
						}
						i += end + 1
						continue
					}
					i++
				}
				raw := s[start:i]
				switch raw {
				case "and":
					out = append(out, token{kind: tokAnd, val: raw})
				case "or":
					out = append(out, token{kind: tokOr, val: raw})
				case "not":
					out = append(out, token{kind: tokNot, val: raw})
				case "contains", "startsWith", "endsWith", "in":
					out = append(out, token{kind: tokOp, val: raw})
				default:
					out = append(out, token{kind: tokIdent, val: raw})
				}
			} else {
				return nil, fmt.Errorf("unexpected character %q in %q", c, s)
			}
		}
	}
	return out, nil
}

func isIdentStart(c byte) bool {
	return c == '$' || c == '_' || unicode.IsLetter(rune(c))
}

func isIdentPart(c byte) bool {
	return c == '$' || c == '_' || c == '.' || c == '-' || c == '[' || unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))
}

type parser struct {
	toks []token
	pos  int
	vars map[string]any
}

func (p *parser) peek() token {
	if p.pos >= len(p.toks) {
		return token{kind: tokEOF}
	}
	return p.toks[p.pos]
}

func (p *parser) next() token {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

func (p *parser) parseOr() (any, error) {
	lhs, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		p.next()
		rhs, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		lhs = isTruthy(lhs) || isTruthy(rhs)
	}
	return lhs, nil
}

func (p *parser) parseAnd() (any, error) {
	lhs, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		rhs, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		lhs = isTruthy(lhs) && isTruthy(rhs)
	}
	return lhs, nil
}

func (p *parser) parseUnary() (any, error) {
	if p.peek().kind == tokNot {
		p.next()
		v, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return !isTruthy(v), nil
	}
	return p.parseComparison()
}

func (p *parser) parseComparison() (any, error) {
	lhs, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	if p.peek().kind == tokOp {
		op := p.next().val
		rhs, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		return evalOp(op, lhs, rhs), nil
	}
	return lhs, nil
}

func (p *parser) parsePrimary() (any, error) {
	t := p.peek()
	switch t.kind {
	case tokLParen:
		p.next()
		v, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("expected ')'")
		}
		p.next()
		return v, nil
	case tokLBracket:
		p.next()
		var list []any
		if p.peek().kind != tokRBracket {
			for {
				item, err := p.parsePrimary()
				if err != nil {
					return nil, err
				}
				list = append(list, item)
				if p.peek().kind == tokComma {
					p.next()
					continue
				}
				break
			}
		}
		if p.peek().kind != tokRBracket {
			return nil, fmt.Errorf("expected ']'")
		}
		p.next()
		return list, nil
	case tokString:
		p.next()
		return t.val, nil
	case tokNumber:
		p.next()
		if strings.ContainsRune(t.val, '.') {
			return strconv.ParseFloat(t.val, 64)
		}
		return strconv.ParseInt(t.val, 10, 64)
	case tokIdent:
		p.next()
		switch t.val {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null", "nil":
			return nil, nil
		default:
			return resolveVar(t.val, p.vars), nil
		}
	default:
		return nil, fmt.Errorf("unexpected token %q", t.val)
	}
}

func resolveVar(name string, vars map[string]any) any {
	if vars == nil {
		return nil
	}
	// Exact flat key match first (e.g. "run.event", "trigger.type", "stage.build.status").
	if v, ok := vars[name]; ok {
		return v
	}
	// JSONPath lookup against "$" root when name starts with "$." or "$".
	if strings.HasPrefix(name, "$.") || strings.HasPrefix(name, "$[") {
		if root, ok := vars["$"]; ok {
			if v, found := ResolveJSONPath(name, root); found {
				return v
			}
		}
		if payload, ok := vars["payload"]; ok {
			if v, found := ResolveJSONPath(strings.TrimPrefix(name, "$.payload."), payload); found {
				return v
			}
			if v, found := ResolveJSONPath(name, payload); found {
				return v
			}
		}
		return nil
	}
	// Dotted path traversal against top-level vars map.
	if v, ok := ResolveJSONPath(name, vars); ok {
		return v
	}
	return nil
}

func evalOp(op string, lhs, rhs any) bool {
	switch op {
	case "==":
		return valuesEqual(lhs, rhs)
	case "!=":
		return !valuesEqual(lhs, rhs)
	case "<", "<=", ">", ">=":
		lf, lok := toFloat(lhs)
		rf, rok := toFloat(rhs)
		if lok && rok {
			switch op {
			case "<":
				return lf < rf
			case "<=":
				return lf <= rf
			case ">":
				return lf > rf
			case ">=":
				return lf >= rf
			}
		}
		ls, rs := asString(lhs), asString(rhs)
		switch op {
		case "<":
			return ls < rs
		case "<=":
			return ls <= rs
		case ">":
			return ls > rs
		case ">=":
			return ls >= rs
		}
	case "contains":
		if arr, ok := toSlice(lhs); ok {
			for _, item := range arr {
				if valuesEqual(item, rhs) {
					return true
				}
			}
			return false
		}
		if lhs == nil || rhs == nil {
			return false
		}
		return strings.Contains(asString(lhs), asString(rhs))
	case "startsWith":
		if lhs == nil || rhs == nil {
			return false
		}
		return strings.HasPrefix(asString(lhs), asString(rhs))
	case "endsWith":
		if lhs == nil || rhs == nil {
			return false
		}
		return strings.HasSuffix(asString(lhs), asString(rhs))
	case "in":
		if arr, ok := toSlice(rhs); ok {
			for _, item := range arr {
				if valuesEqual(lhs, item) {
					return true
				}
			}
			return false
		}
		if lhs == nil || rhs == nil {
			return false
		}
		return strings.Contains(asString(rhs), asString(lhs))
	}
	return false
}

func valuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if ab, ok := a.(bool); ok {
		if bb, ok := b.(bool); ok {
			return ab == bb
		}
		return false
	}
	if _, ok := b.(bool); ok {
		return false
	}
	if af, aok := toFloat(a); aok {
		if bf, bok := toFloat(b); bok {
			return math.Abs(af-bf) < 1e-12
		}
		return false
	}
	return asString(a) == asString(b)
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f, true
		}
		return 0, false
	default:
		return 0, false
	}
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", v)
}

func isTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "false"
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}
