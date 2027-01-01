// Command apirefs locates references to the public core in the current Go
// build. Run at the app root. It only reads source and compiler export data.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const core = "github.com/kami2k1/zalo-api"
const implementation = core + "/client"

func isCore(path string) bool { return path == core || path == implementation }

type pkg struct {
	Dir, ImportPath, Export string
	GoFiles                 []string
}
type graph map[string]map[string]bool

func (g graph) add(from, to string) {
	if g[from] == nil {
		g[from] = map[string]bool{}
	}
	g[from][to] = true
}
func (g graph) sorted(key string) []string {
	var names []string
	for s := range g[key] {
		names = append(names, s)
	}
	slices.Sort(names)
	return names
}

// Match the receiver type, not a variable or field spelling. Calls through
// an app interface stay unclassified unless Go resolves them to the core.
func method(obj types.Object) string {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Pkg() == nil || !isCore(fn.Pkg().Path()) {
		return ""
	}
	recv := fn.Signature().Recv()
	if recv == nil {
		return "." + fn.Name()
	}
	t := types.Unalias(recv.Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	n, ok := t.(*types.Named)
	if !ok {
		return ""
	}
	return strings.TrimSuffix(n.Obj().Name(), "Service") + "." + fn.Name()
}

// Interface calls are candidates only. A compatible service type does not
// prove that the runtime value is that service (or that the UI can reach it).
func interfaceSites(fs *token.FileSet, app *types.Package, info *types.Info, candidates graph) {
	var api *types.Package
	for _, imp := range app.Imports() {
		if imp.Path() == core {
			api = imp
			break
		}
	}
	if api == nil {
		return
	}
	var services []types.Type
	for _, name := range api.Scope().Names() {
		if !strings.HasSuffix(name, "Service") {
			continue
		}
		obj, ok := api.Scope().Lookup(name).(*types.TypeName)
		if !ok {
			continue
		}
		services = append(services, types.NewPointer(types.Unalias(obj.Type())))
	}
	cache := map[*types.Interface][]types.Type{}
	for selector, sel := range info.Selections {
		iface, ok := sel.Recv().Underlying().(*types.Interface)
		if !ok || iface.NumMethods() == 0 || sel.Kind() != types.MethodVal {
			continue
		}
		if _, found := cache[iface]; !found {
			cache[iface] = nil
			for _, svc := range services {
				if types.Implements(svc, iface) {
					cache[iface] = append(cache[iface], svc)
				}
			}
		}
		for _, svc := range cache[iface] {
			obj, _, _ := types.LookupFieldOrMethod(svc, false, api, sel.Obj().Name())
			if ref := method(obj); ref != "" {
				pos := fs.PositionFor(selector.Sel.Pos(), false)
				candidates.add(ref, desktopRef(pos))
			}
		}
	}
}

func desktopRef(pos token.Position) string {
	return fmt.Sprintf("internal/desktop/%s:%d", filepath.Base(pos.Filename), pos.Line)
}

func analyze(p pkg, exports map[string]string, direct, edges, candidates graph) error {
	fs := token.NewFileSet()
	var files []*ast.File
	for _, name := range p.GoFiles {
		f, err := parser.ParseFile(fs, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files = append(files, f)
	}
	cfg := types.Config{Importer: importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})}
	info := types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	checked, err := cfg.Check(p.ImportPath, fs, files, &info)
	if err != nil {
		return err
	}
	if !isCore(p.ImportPath) {
		interfaceSites(fs, checked, &info, candidates)
		for id, obj := range info.Uses {
			if ref := method(obj); ref != "" {
				pos := fs.PositionFor(id.Pos(), false)
				direct.add(ref, desktopRef(pos))
			}
		}
		return nil
	}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			caller := method(info.Defs[fn.Name])
			if caller == "" {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					if ref := method(info.Uses[id]); ref != "" && ref != caller {
						edges.add(caller, ref)
					}
				}
				return true
			})
		}
	}
	return nil
}

type references struct{ Direct, Via, Possible []string }

func index(direct, edges graph) map[string]references {
	via := graph{}
	for entry := range direct {
		seen := map[string]bool{entry: true}
		queue := []string{entry}
		for len(queue) > 0 {
			curr := queue[0]
			queue = queue[1:]
			for next := range edges[curr] {
				if seen[next] {
					continue
				}
				seen[next] = true
				via.add(next, entry)
				queue = append(queue, next)
			}
		}
	}
	out := map[string]references{}
	for _, g := range []graph{direct, via} {
		for key := range g {
			out[key] = references{Direct: direct.sorted(key), Via: via.sorted(key)}
		}
	}
	return out
}

func run() error {
	cmd := exec.Command("go", "list", "-export", "-deps", "-json=Dir,ImportPath,GoFiles,Export", "./internal/desktop")
	cmd.Stderr = os.Stderr
	raw, err := cmd.Output()
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	exports := map[string]string{}
	var app, api pkg
	for {
		var p pkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		exports[p.ImportPath] = p.Export
		switch p.ImportPath {
		case implementation:
			api = p
		case core:
			if api.Dir == "" {
				api = p
			}
		case "zalo-go/internal/desktop":
			app = p
		}
	}
	if app.Dir == "" || api.Dir == "" {
		return fmt.Errorf("run apirefs in the zalo-go module root")
	}
	direct, edges, candidates := graph{}, graph{}, graph{}
	for _, p := range []pkg{app, api} {
		if err := analyze(p, exports, direct, edges, candidates); err != nil {
			return err
		}
	}
	out := index(direct, edges)
	for key, possible := range index(candidates, edges) {
		r := out[key]
		r.Possible = append(possible.Direct, possible.Via...)
		out[key] = r
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
