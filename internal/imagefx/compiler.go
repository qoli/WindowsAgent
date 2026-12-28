package imagefx

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"text/scanner"

	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

// FX v1 accepts only immutable local integers, fixed-offset samples, and
// arithmetic. In particular, no user token is copied into native HLSL.
type compiler struct {
	s      scanner.Scanner
	tok    rune
	word   string
	err    error
	prog   Program
	vars   map[string]int
	used   map[string]bool
	ranges []interval
	regs   map[Instruction]int
}
type interval struct{ lo, hi int64 }

func compile(pass Pass, data []byte) (Program, error) {
	if len(data) == 0 || len(data) > MaxSourceBytes {
		return Program{}, fmt.Errorf("expected 1..%d bytes", MaxSourceBytes)
	}
	c := compiler{prog: Program{Pass: pass, SourceSHA256: ruleinventory.Hash(data)}, vars: map[string]int{}, used: map[string]bool{}, regs: map[Instruction]int{}}
	c.s.Init(bytes.NewReader(data))
	c.s.Mode = scanner.ScanIdents | scanner.ScanInts | scanner.ScanComments | scanner.SkipComments
	c.s.Error = func(s *scanner.Scanner, msg string) { c.fail("%s", msg) }
	c.next()
	color := c.accept("int3")
	if color {
		c.expect("filter")
	} else {
		c.expect("int")
		c.expect("score")
	}
	c.expect("(")
	c.expect("int3")
	c.expect("c")
	c.expect(")")
	c.expect("{")
	for c.accept("int") {
		name := c.name()
		_, declared := c.vars[name]
		switch name {
		case "c", "p", "int", "int3", "return", "filter", "score", "min", "max", "red", "green", "blue", "percentile":
			c.fail("reserved local %q", name)
		}
		if declared {
			c.fail("invalid or duplicate local %q", name)
		}
		c.expect("=")
		c.vars[name] = c.expr(0, 0)
		c.expect(";")
	}
	c.expect("return")
	if color {
		c.expect("int3")
		c.expect("(")
		for i := range c.prog.Output {
			if i > 0 {
				c.expect(",")
			}
			c.prog.Output[i] = c.expr(0, 0)
		}
		c.expect(")")
	} else {
		r := c.expr(0, 0)
		c.prog.Output = [3]int{r, r, r}
	}
	c.expect(";")
	c.expect("}")
	if c.tok != scanner.EOF {
		c.fail("unexpected token %q", c.word)
	}
	for k := range pass.Parameters {
		if !c.used[k] {
			c.fail("unused parameter %q", k)
		}
	}
	if c.err != nil {
		return Program{}, c.err
	}
	return c.prog, nil
}

func (c *compiler) fail(format string, args ...any) {
	if c.err == nil {
		c.err = fmt.Errorf("%d:%d: %s", c.s.Line, c.s.Column, fmt.Sprintf(format, args...))
	}
}
func (c *compiler) next() { c.tok = c.s.Scan(); c.word = c.s.TokenText() }
func (c *compiler) accept(token string) bool {
	if c.err != nil || c.word != token {
		return false
	}
	c.next()
	return true
}
func (c *compiler) expect(token string) {
	if !c.accept(token) {
		c.fail("expected %q, got %q", token, c.word)
	}
}
func (c *compiler) name() string {
	name := c.word
	if c.tok != scanner.Ident || !identifier.MatchString(name) {
		c.fail("expected identifier, got %q", name)
		return ""
	}
	c.next()
	return name
}
func (c *compiler) literal(low, high int) int {
	sign := 1
	if c.accept("-") {
		sign = -1
	}
	n, err := strconv.Atoi(c.word)
	if c.tok != scanner.Int || err != nil || len(c.word) > 1 && c.word[0] == '0' || n*sign < low || n*sign > high {
		c.fail("expected decimal integer in %d..%d", low, high)
		return 0
	}
	c.next()
	return n * sign
}

func (c *compiler) expr(minPrec, depth int) int {
	if c.err != nil {
		return 0
	}
	if depth > 24 {
		c.fail("expression nesting exceeds 24")
		return 0
	}
	left := c.atom(depth)
	for c.err == nil {
		op := c.word
		prec := 0
		switch op {
		case "+", "-":
			prec = 1
		case "*", "/":
			prec = 2
		default:
			return left
		}
		if prec < minPrec {
			return left
		}
		c.next()
		right := c.expr(prec+1, depth+1)
		left = c.binary(op, left, right)
	}
	return left
}

func (c *compiler) atom(depth int) int {
	if c.accept("(") {
		r := c.expr(0, depth+1)
		c.expect(")")
		return r
	}
	if c.tok == scanner.Int || c.word == "-" {
		v := c.literal(-65535, 65535)
		return c.constant(v)
	}
	name := c.name()
	switch name {
	case "c":
		c.expect(".")
		ch := c.name()
		if ch != "r" && ch != "g" && ch != "b" {
			c.fail("unknown RGB channel %q", ch)
		}
		return c.emit(ch, 0, 0, interval{0, 255})
	case "p":
		c.expect(".")
		k := c.name()
		v, ok := c.prog.Parameters[k]
		if !ok {
			c.fail("missing parameter %q", k)
		}
		c.used[k] = true
		return c.constant(v)
	case "min", "max":
		c.expect("(")
		a := c.expr(0, depth+1)
		c.expect(",")
		b := c.expr(0, depth+1)
		c.expect(")")
		return c.binary(name, a, b)
	case "red", "green", "blue":
		c.expect("(")
		x := c.literal(-2, 2)
		c.expect(",")
		y := c.literal(-2, 2)
		c.expect(")")
		return c.emit(name[:1], x, y, interval{0, 255})
	case "percentile":
		c.expect("(")
		q := c.literal(1, 100)
		c.expect(")")
		return c.emit(name, q, 0, interval{0, 255})
	default:
		r, ok := c.vars[name]
		if !ok {
			c.fail("unknown variable or function %q", name)
		}
		return r
	}
}

func (c *compiler) constant(n int) int { return c.emit("const", n, 0, interval{int64(n), int64(n)}) }
func (c *compiler) emit(op string, a, b int, r interval) int {
	if c.err != nil {
		return 0
	}
	ins := Instruction{op, a, b}
	if id, ok := c.regs[ins]; ok {
		return id
	}
	if len(c.prog.Code) >= MaxInstructions {
		c.fail("exceeds %d operations", MaxInstructions)
		return 0
	}
	if r.lo < math.MinInt32 || r.hi > math.MaxInt32 {
		c.fail("possible signed integer overflow in %s", op)
		return 0
	}
	id := len(c.prog.Code)
	c.regs[ins] = id
	c.prog.Code = append(c.prog.Code, ins)
	c.ranges = append(c.ranges, r)
	return id
}

func (c *compiler) binary(op string, a, b int) int {
	if c.err != nil {
		return 0
	}
	x, y := c.ranges[a], c.ranges[b]
	var r interval
	switch op {
	case "min":
		r = interval{min(x.lo, y.lo), min(x.hi, y.hi)}
	case "max":
		r = interval{max(x.lo, y.lo), max(x.hi, y.hi)}
	case "+":
		r = interval{x.lo + y.lo, x.hi + y.hi}
	case "-":
		r = interval{x.lo - y.hi, x.hi - y.lo}
	case "*":
		r = interval{min(x.lo*y.lo, x.lo*y.hi, x.hi*y.lo, x.hi*y.hi), max(x.lo*y.lo, x.lo*y.hi, x.hi*y.lo, x.hi*y.hi)}
	case "/":
		if y.lo < 1 {
			c.fail("divisor must be provably positive; use max(1, value)")
			return 0
		}
		r = interval{min(x.lo/y.lo, x.lo/y.hi), max(x.hi/y.lo, x.hi/y.hi)}
	}
	return c.emit(op, a, b, r)
}
