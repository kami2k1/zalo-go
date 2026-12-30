// Command jssymbols indexes physical lines in Go source without loading or
// running any package. Its input is a JSON array of file names.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
)

type symbol struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Name  string `json:"name"`
}

func receiver(expr ast.Expr) string {
	switch x := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return receiver(x.X)
	case *ast.IndexExpr:
		return receiver(x.X)
	case *ast.IndexListExpr:
		return receiver(x.X)
	}
	return ""
}

func symbols(path string) ([]symbol, error) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, path, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	// Map to the physical file even if it contains //line directives.
	line := func(pos token.Pos) int { return fs.PositionFor(pos, false).Line }
	result := []symbol{}
	add := func(name string, start, end token.Pos, doc *ast.CommentGroup) {
		if name == "" || name == "_" {
			return
		}
		if doc != nil {
			start = doc.Pos()
		}
		result = append(result, symbol{line(start), line(end - 1), name})
	}
	// Only top-level declarations own ranges. An anonymous function or a
	// local variable inside a method remains part of that method.
	for _, node := range f.Decls {
		switch decl := node.(type) {
		case *ast.FuncDecl:
			name := decl.Name.Name
			if decl.Recv != nil {
				if len(decl.Recv.List) != 1 || name == "_" {
					continue
				}
				typ := receiver(decl.Recv.List[0].Type)
				if typ == "" {
					continue
				}
				name = typ + "." + name
			}
			add(name, decl.Pos(), decl.End(), decl.Doc)
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				var name string
				var doc *ast.CommentGroup
				switch s := spec.(type) {
				case *ast.TypeSpec:
					name, doc = s.Name.Name, s.Doc
				case *ast.ValueSpec:
					// A line shared by several names has no unique symbol.
					if len(s.Names) != 1 {
						continue
					}
					name, doc = s.Names[0].Name, s.Doc
				default:
					continue
				}
				start := spec.Pos()
				if !decl.Lparen.IsValid() {
					start, doc = decl.Pos(), decl.Doc
				}
				add(name, start, spec.End(), doc)
			}
		}
	}
	return result, nil
}

func run(in io.Reader, out io.Writer) error {
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	var paths []string
	if err := json.Unmarshal(data, &paths); err != nil {
		return err
	}
	if paths == nil {
		return fmt.Errorf("expected a JSON array of Go file paths")
	}
	index := make(map[string][]symbol, len(paths))
	for _, path := range paths {
		if filepath.Ext(path) != ".go" {
			return fmt.Errorf("expected a .go file, got %q", path)
		}
		if _, exists := index[path]; exists {
			continue
		}
		items, err := symbols(path)
		if err != nil {
			return err
		}
		index[path] = items
	}
	return json.NewEncoder(out).Encode(index)
}

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
