package budgetsapi

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	MaxPatternLength       = 256
	MaxPatternInstructions = 1000
	withoutOnePassPrefix   = "()"
)

type Pattern struct {
	text  string
	exact string
	full  *regexp.Regexp
}

func ParsePattern(text string) (Pattern, error) {
	if utf8.RuneCountInString(text) > MaxPatternLength {
		return Pattern{}, fmt.Errorf("model_pattern must have at most %d characters", MaxPatternLength)
	}
	p := Pattern{text: strings.TrimSpace(text)}
	if p.text == "" {
		return Pattern{}, errors.New("model_pattern must not be blank")
	}
	expression, written := strings.CutPrefix(p.text, modelkey.ExpressionPrefix)
	if !written && !strings.Contains(p.text, "*") {
		p.exact = modelkey.Normalize(p.text)
		return p, nil
	}
	if written {
		if expression == "" {
			return Pattern{}, fmt.Errorf("model_pattern has nothing after %s", modelkey.ExpressionPrefix)
		}
		if _, err := syntax.Parse(expression, syntax.Perl); err != nil {
			return Pattern{}, fmt.Errorf("model_pattern does not compile: %w", err)
		}
	}
	full := modelkey.PatternExpression(p.text)
	size, err := instructions(full)
	if err != nil {
		return Pattern{}, fmt.Errorf("model_pattern does not compile as a whole name: %w", err)
	}
	if size > MaxPatternInstructions {
		return Pattern{}, fmt.Errorf("model_pattern compiles to more than %d instructions", MaxPatternInstructions)
	}
	if p.full, err = regexp.Compile(withoutOnePassPrefix + full); err != nil {
		return Pattern{}, fmt.Errorf("model_pattern does not compile as a whole name: %w", err)
	}
	return p, nil
}

const cappedInstructions = MaxPatternInstructions + 1

type patternShape struct {
	op     syntax.Op
	greedy bool
	size   int
}

func instructions(expression string) (int, error) {
	parsed, err := syntax.Parse(expression, syntax.Perl)
	if err != nil {
		return 0, fmt.Errorf("parse: %w", err)
	}
	if lower := simplifiedShape(parsed).size; lower > MaxPatternInstructions {
		return lower, nil
	}
	program, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return 0, fmt.Errorf("compile: %w", err)
	}
	return len(program.Inst), nil
}

func capAdd(a, b int) int {
	if a >= cappedInstructions || b >= cappedInstructions || a > cappedInstructions-b {
		return cappedInstructions
	}
	return a + b
}

func capMul(a, b int) int {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a >= cappedInstructions || b >= cappedInstructions || a > cappedInstructions/b {
		return cappedInstructions
	}
	return a * b
}

func unaryShape(op syntax.Op, greedy bool, sub patternShape) patternShape {
	if sub.op == syntax.OpEmptyMatch || sub.op == op && sub.greedy == greedy {
		return sub
	}
	return patternShape{op: op, greedy: greedy, size: capAdd(sub.size, 1)}
}

func simplifiedShape(re *syntax.Regexp) patternShape {
	greedy := re.Flags&syntax.NonGreedy == 0
	switch re.Op {
	case syntax.OpLiteral:
		return patternShape{op: re.Op, greedy: greedy, size: min(cappedInstructions, max(1, len(re.Rune)))}
	case syntax.OpCapture:
		return patternShape{op: re.Op, greedy: greedy, size: capAdd(2, simplifiedShape(re.Sub[0]).size)}
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest:
		return unaryShape(re.Op, greedy, simplifiedShape(re.Sub[0]))
	case syntax.OpConcat, syntax.OpAlternate:
		size := 0
		if re.Op == syntax.OpAlternate && len(re.Sub) > 1 {
			size = len(re.Sub) - 1
		}
		for _, sub := range re.Sub {
			size = capAdd(size, simplifiedShape(sub).size)
		}
		return patternShape{op: re.Op, greedy: greedy, size: max(1, size)}
	case syntax.OpRepeat:
		sub := simplifiedShape(re.Sub[0])
		switch {
		case re.Max == 0:
			return patternShape{op: syntax.OpEmptyMatch, greedy: greedy, size: 1}
		case re.Min == 0 && re.Max < 0:
			return unaryShape(syntax.OpStar, greedy, sub)
		case re.Max < 0:
			last := unaryShape(syntax.OpPlus, greedy, sub)
			if re.Min == 1 {
				return last
			}
			return patternShape{op: syntax.OpConcat, greedy: greedy, size: capAdd(capMul(re.Min-1, sub.size), last.size)}
		case re.Min == 1 && re.Max == 1:
			return sub
		case re.Min == re.Max:
			return patternShape{op: syntax.OpConcat, greedy: greedy, size: capMul(re.Min, sub.size)}
		}
		last := unaryShape(syntax.OpQuest, greedy, sub)
		if extra := re.Max - re.Min - 1; extra > 0 {
			last = patternShape{op: syntax.OpQuest, greedy: greedy, size: capAdd(last.size, capMul(extra, capAdd(sub.size, 1)))}
		}
		if re.Min == 0 {
			return last
		}
		return patternShape{op: syntax.OpConcat, greedy: greedy, size: capAdd(capMul(re.Min, sub.size), last.size)}
	}
	return patternShape{op: re.Op, greedy: greedy, size: 1}
}

func (p Pattern) String() string { return p.text }

func (p Pattern) IsExpression() bool { return strings.HasPrefix(p.text, modelkey.ExpressionPrefix) }

func (p Pattern) Match(model string) bool {
	switch {
	case p.text == "":
		return true
	case p.full == nil:
		return modelkey.Normalize(model) == p.exact
	}
	return p.full.MatchString(modelkey.Normalize(model))
}
