package rules_engine

import (
	"fmt"
	"strings"
)

const (
	Literal = iota
	Operator
)

type ReCepToken struct {
	Data  string
	Type  int
	Index int
}

type ReCepAST struct {
	Ori        string
	Tokens     []ReCepToken
	currTok    ReCepToken
	currIndex  int
	Err        error
	ExprAST    ExprAST
	TokenVal   map[string]bool
	AllLiteral map[string]bool

	// IndexedIDs lists the node IDs in the order their results are collected,
	// and IndexedExpr is ExprAST with every reference resolved to a position in
	// that list. When IndexedIDs is nil the evaluator falls back to the map.
	IndexedIDs  []string
	IndexedExpr ExprAST
}

func ErrPos(s string, pos int) string {
	r := strings.Repeat("-", len(s)) + "\n"
	s += "\n"
	for i := 0; i < pos; i++ {
		s += " "
	}
	s += "^\n"
	return r + s + r
}

type ExprAST interface {
	toStr() string
}

type NumberExprAST struct {
	Val string
	// Index is the slot this reference occupies in the pre-resolved result
	// slice. -1 means the reference did not resolve to any node.
	Index int
}

type BinaryExprAST struct {
	Op string
	Lhs,
	Rhs ExprAST
}

type UnaryExprAST struct {
	Op      string
	Operand ExprAST
}

func (n NumberExprAST) toStr() string {
	return fmt.Sprintf("NumberExprAST:%s", n.Val)
}

func (b BinaryExprAST) toStr() string {
	return fmt.Sprintf(
		"BinaryExprAST: (%s %s %s)",
		b.Op,
		b.Lhs.toStr(),
		b.Rhs.toStr(),
	)
}

func (u UnaryExprAST) toStr() string {
	return fmt.Sprintf(
		"UnaryExprAST: (%s %s)",
		u.Op,
		u.Operand.toStr(),
	)
}

func (a *ReCepAST) getNextToken() {
	a.currIndex++
	if a.currIndex < len(a.Tokens) {
		a.currTok = a.Tokens[a.currIndex]
		return
	}
	a.currTok = ReCepToken{Type: -1}
}

func (a *ReCepAST) ParseExpression() ExprAST {
	lhs := a.parsePrimary()
	// Checklist AND and OR have equal precedence and associate to the left.
	for lhs != nil && a.currTok.Type == Operator && (a.currTok.Data == "&" || a.currTok.Data == "|") {
		op := a.currTok.Data
		a.getNextToken()
		rhs := a.parsePrimary()
		if rhs == nil {
			return nil
		}
		lhs = BinaryExprAST{Op: op, Lhs: lhs, Rhs: rhs}
	}
	return lhs
}

func (a *ReCepAST) parseNumber() NumberExprAST {
	n := NumberExprAST{
		Val: a.currTok.Data,
	}
	a.getNextToken()
	return n
}

func (a *ReCepAST) parsePrimary() ExprAST {
	switch a.currTok.Type {
	case Literal:
		return a.parseNumber()
	case Operator:
		if a.currTok.Data == "(" {
			a.getNextToken()
			e := a.ParseExpression()
			if e == nil {
				return nil
			}
			if a.currTok.Data != ")" {
				a.Err = fmt.Errorf("expected ')' after parenthesized condition")
				return nil
			}
			a.getNextToken()
			return e
		} else if a.currTok.Data == "!" {
			// Handle NOT operator
			a.getNextToken()
			operand := a.parsePrimary()
			if operand == nil {
				return nil
			}
			return UnaryExprAST{
				Op:      "!",
				Operand: operand,
			}
		}
	}
	a.Err = fmt.Errorf("expected a checklist operand, got %q", a.currTok.Data)
	return nil
}

func (a *ReCepAST) TokenParser(ori string) []ReCepToken {
	res := make([]ReCepToken, 0, 10)
	ori = strings.ReplaceAll(ori, "(", " ( ")
	ori = strings.ReplaceAll(ori, ")", " ) ")
	tokenList := strings.Fields(ori)

	for i, v := range tokenList {
		if strings.ToLower(v) == "and" {
			res = append(res, ReCepToken{Data: "&", Type: Operator, Index: i})
			continue
		}

		if strings.ToLower(v) == "or" {
			res = append(res, ReCepToken{Data: "|", Type: Operator, Index: i})
			continue
		}

		if strings.ToLower(v) == "not" {
			res = append(res, ReCepToken{Data: "!", Type: Operator, Index: i})
			continue
		}

		switch v {
		case "(":
			res = append(res, ReCepToken{Data: "(", Type: Operator, Index: i})
		case ")":
			res = append(res, ReCepToken{Data: ")", Type: Operator, Index: i})
		default:
			if len(v) > 0 {
				a.AllLiteral[v] = true
				res = append(res, ReCepToken{Data: v, Type: Literal, Index: i})
			}
		}
	}
	return res
}

func (a *ReCepAST) ExprASTResult(e ExprAST, tokenVal map[string]bool) bool {
	switch ast := e.(type) {
	case BinaryExprAST:
		l := a.ExprASTResult(ast.Lhs, tokenVal)
		switch ast.Op {
		case "&":
			if !l {
				return false
			}
			return a.ExprASTResult(ast.Rhs, tokenVal)
		case "|":
			if l {
				return true
			}
			return a.ExprASTResult(ast.Rhs, tokenVal)
		}
	case UnaryExprAST:
		operand := a.ExprASTResult(ast.Operand, tokenVal)
		switch ast.Op {
		case "!":
			return !operand
		}
	case NumberExprAST:
		return tokenVal[ast.Val]
	}
	return false
}

// During CEP key selection thresholds and context comparisons are unknown. A condition may select
// a candidate unless its known checks rule it out, including under NOT.
func possibleCondition(expr ExprAST, known map[string]bool, want bool) bool {
	switch node := expr.(type) {
	case NumberExprAST:
		value, ok := known[node.Val]
		return !ok || value == want
	case UnaryExprAST:
		return possibleCondition(node.Operand, known, !want)
	case BinaryExprAST:
		if (node.Op == "&") == want {
			return possibleCondition(node.Lhs, known, want) && possibleCondition(node.Rhs, known, want)
		}
		return possibleCondition(node.Lhs, known, want) || possibleCondition(node.Rhs, known, want)
	}
	return false
}

// ExprASTResultIndexed evaluates against pre-resolved results instead of a
// string-keyed map. It mirrors ExprASTResult exactly; the only difference is
// that a leaf reads a slice slot rather than hashing its ID.
func (a *ReCepAST) ExprASTResultIndexed(e ExprAST, values []bool) bool {
	switch ast := e.(type) {
	case BinaryExprAST:
		l := a.ExprASTResultIndexed(ast.Lhs, values)
		switch ast.Op {
		case "&":
			if !l {
				return false
			}
			return a.ExprASTResultIndexed(ast.Rhs, values)
		case "|":
			if l {
				return true
			}
			return a.ExprASTResultIndexed(ast.Rhs, values)
		}
	case UnaryExprAST:
		operand := a.ExprASTResultIndexed(ast.Operand, values)
		switch ast.Op {
		case "!":
			return !operand
		}
	case NumberExprAST:
		// An unresolved reference reads as false, exactly like a missing map key.
		if ast.Index < 0 || ast.Index >= len(values) {
			return false
		}
		return values[ast.Index]
	}
	return false
}

// indexAST rebuilds the tree with every reference resolved to a slot. Nodes are
// held by value, so the tree is rebuilt rather than mutated in place.
func indexAST(e ExprAST, index map[string]int) (ExprAST, bool) {
	switch ast := e.(type) {
	case NumberExprAST:
		slot, ok := index[ast.Val]
		if !ok {
			slot = -1
		}
		return NumberExprAST{Val: ast.Val, Index: slot}, true
	case BinaryExprAST:
		lhs, _ := indexAST(ast.Lhs, index)
		rhs, _ := indexAST(ast.Rhs, index)
		return BinaryExprAST{Op: ast.Op, Lhs: lhs, Rhs: rhs}, true
	case UnaryExprAST:
		operand, _ := indexAST(ast.Operand, index)
		return UnaryExprAST{Op: ast.Op, Operand: operand}, true
	}
	return e, false
}

func (a *ReCepAST) AddTokenVal(data map[string]int) {
	a.TokenVal = make(map[string]bool, 3)
	for k, v := range data {
		if v == 0 {
			a.TokenVal[k] = true
		} else {
			a.TokenVal[k] = false
		}
	}
}

func (a *ReCepAST) DelTokenVal() {
	a.TokenVal = nil
}

func GetAST(ori string) *ReCepAST {
	res := ReCepAST{
		Ori:        ori,
		currIndex:  -1,
		AllLiteral: make(map[string]bool, 3),
	}
	res.Tokens = res.TokenParser(res.Ori)
	res.getNextToken()
	res.ExprAST = res.ParseExpression()
	if res.Err == nil && res.currIndex < len(res.Tokens) {
		res.Err = fmt.Errorf("unexpected token %q after condition", res.currTok.Data)
		res.ExprAST = nil
	}
	return &res
}
