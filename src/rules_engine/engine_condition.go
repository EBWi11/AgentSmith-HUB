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
