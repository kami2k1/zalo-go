// Command uirefs enumerates static UI strings in the desktop app. The
// output is an index of review locations, not proof that a control is visible.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

type ref struct {
	File, Function, Kind, Text string
	Line                       int
}
type field struct {
	pos  int
	kind string
}

var args = map[string][]field{
	"newSheet": {{0, "sheet"}}, "confirm": {{0, "confirm"}}, "confirmDanger": {{0, "confirm"}, {2, "button"}},
	"add": {{1, "action"}}, "addDanger": {{1, "danger"}}, "addDisabled": {{1, "disabled"}},
	"addMulti": {{1, "choice"}}, "addRadio": {{0, "choice"}}, "addToggle": {{1, "toggle"}}, "addCheckbox": {{1, "check"}},
	"addSubmenu": {{1, "menu"}}, "addSubmenuLazy": {{1, "menu"}}, "addSubmenuItems": {{1, "menu"}},
	"remove": {{0, "danger"}}, "center": {{3, "text"}}, "str": {{3, "text"}},
	"drawSimpleActionRow": {{6, "action"}}, "drawToggleActionRow": {{6, "toggle"}},
	"drawBarIcon": {{2, "action"}}, "addSubtitle": {{0, "subtitle"}},
}

func name(expr ast.Expr) string {
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}
func read(file string, raw any) ([]ref, error) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, file, raw, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var rows []ref
	add := func(fn, kind string, e ast.Expr) {
		x, ok := e.(*ast.BasicLit)
		if !ok || x.Kind != token.STRING {
			return
		}
		s, err := strconv.Unquote(x.Value)
		s = strings.TrimSpace(s)
		if err != nil || s == "" || len(s) > 250 || !strings.ContainsFunc(s, unicode.IsLetter) || strings.ContainsAny(s, "\n\t\r") || strings.Contains(s, "://") {
			return
		}
		if strings.Contains(s, "_") && !strings.Contains(s, " ") {
			return
		}
		rows = append(rows, ref{file, fn, kind, s, fs.Position(e.Pos()).Line})
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		label := fn.Name.Name
		if fn.Recv != nil && len(fn.Recv.List) > 0 {
			typ := fn.Recv.List[0].Type
			if star, ok := typ.(*ast.StarExpr); ok {
				typ = star.X
			}
			if recv := name(typ); recv != "" {
				label = recv + "." + label
			}
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.ReturnStmt:
				if label == "conversationTabLabels" {
					for _, v := range x.Results {
						add(label, "tab", v)
					}
				}
			case *ast.CallExpr:
				id := name(x.Fun)
				if id == "remove" {
					if sel, ok := x.Fun.(*ast.SelectorExpr); !ok || name(sel.X) != "d" {
						break
					}
				}
				if id == "add" {
					if len(x.Args) < 3 {
						break
					}
					if _, local := x.Fun.(*ast.Ident); local {
						if label == "headerActionButtons" {
							add(label, "tooltip", x.Args[2])
						}
						break
					}
				}
				for _, param := range args[id] {
					if param.pos < len(x.Args) {
						add(label, param.kind, x.Args[param.pos])
					}
				}
			case *ast.KeyValueExpr:
				if _, ok := x.Key.(*ast.Ident); ok {
					switch name(x.Key) {
					case "label", "title", "tooltip", "hint", "cancelLabel":
						add(label, name(x.Key), x.Value)
					}
				}
			case *ast.AssignStmt:
				if len(x.Lhs) == len(x.Rhs) {
					for i, v := range x.Lhs {
						if _, ok := v.(*ast.SelectorExpr); ok {
							switch name(v) {
							case "label", "title", "ok", "hint", "cancelLabel":
								add(label, name(v), x.Rhs[i])
							}
						}
					}
				}
			}
			return true
		})
	}
	return rows, nil
}

func main() {
	files, err := filepath.Glob("internal/desktop/*.go")
	if err != nil || len(files) == 0 {
		fmt.Fprintln(os.Stderr, "run from the app root")
		os.Exit(1)
	}
	var refs []ref
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		items, err := read(filepath.ToSlash(file), nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		refs = append(refs, items...)
	}
	if err := json.NewEncoder(os.Stdout).Encode(refs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
