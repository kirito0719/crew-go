package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/template"
	"text/template/parse"
)

// 此本地实验只允许文本模板逐条 read，或在宿主提供的来源切片上做一层 range。
// 整段程序先校验再执行。模板看不到业务对象，输出记录由 read 的宿主回调创建。
var errInvalidReadProgram = errors.New("invalid read program")

func executeReadProgram(ctx context.Context, program string, sources []string, read func(context.Context, string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(program) > 4096 || strings.TrimSpace(program) == "" {
		return fmt.Errorf("%w: expected 1 to 4096 bytes", errInvalidReadProgram)
	}
	tmpl, err := template.New("cell").Funcs(template.FuncMap{
		"read": func(key string) (string, error) { return "", read(ctx, key) },
	}).Parse(program)
	if err != nil {
		return fmt.Errorf("%w: %v", errInvalidReadProgram, err)
	}
	if len(tmpl.Templates()) != 1 || !validReadStatements(tmpl.Tree.Root, false) {
		return fmt.Errorf("%w: use read with a quoted key or range over the source list", errInvalidReadProgram)
	}
	return tmpl.Execute(io.Discard, sources)
}

func simpleCommand(p *parse.PipeNode) []parse.Node {
	if p == nil || p.IsAssign || len(p.Decl) != 0 || len(p.Cmds) != 1 {
		return nil
	}
	return p.Cmds[0].Args
}

func validReadStatements(block *parse.ListNode, inRange bool) bool {
	hasRead := false
	for _, node := range block.Nodes {
		switch n := node.(type) {
		case *parse.TextNode:
			if strings.TrimSpace(string(n.Text)) != "" {
				return false
			}
		case *parse.ActionNode:
			args := simpleCommand(n.Pipe)
			if len(args) != 2 {
				return false
			}
			fn, ok := args[0].(*parse.IdentifierNode)
			if !ok || fn.Ident != "read" {
				return false
			}
			_, literal := args[1].(*parse.StringNode)
			_, dot := args[1].(*parse.DotNode)
			if !literal && !(dot && inRange) {
				return false
			}
			hasRead = true
		case *parse.RangeNode:
			args := simpleCommand(n.Pipe)
			if inRange || n.ElseList != nil || len(args) != 1 {
				return false
			}
			if _, ok := args[0].(*parse.DotNode); !ok || !validReadStatements(n.List, true) {
				return false
			}
			hasRead = true
		default:
			return false
		}
	}
	return hasRead
}
