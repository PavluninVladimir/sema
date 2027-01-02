package managedcode

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
)

const maxGraphNodes = 20000

type graphNode struct {
	Name string
	File string
	Line int
	Out  []int
}

type codeGraph struct {
	Name    string
	Files   []string
	Nodes   []graphNode
	Limited bool
}

type reference struct {
	from int
	name string
}

type graphBuilder struct {
	codeGraph
	symbols     map[string]int
	references  []reference
	directories map[string]int
}

func newGraph(name string) *graphBuilder {
	return &graphBuilder{
		codeGraph:   codeGraph{Name: name, Files: []string{}, Nodes: []graphNode{}},
		symbols:     make(map[string]int),
		directories: make(map[string]int),
	}
}

func (g *graphBuilder) node(name, file string, line int) int {
	index := len(g.Nodes)
	g.Nodes = append(g.Nodes, graphNode{Name: name, File: file, Line: line, Out: []int{}})
	return index
}

func (g *graphBuilder) add(file string, data []byte) {
	g.Files = append(g.Files, file)
	if len(g.Nodes) >= maxGraphNodes {
		g.Limited = true
		return
	}
	fileNode := g.node(path.Base(file), file, 1)
	dir := path.Dir(file)
	if previous, ok := g.directories[dir]; ok {
		g.Nodes[previous].Out = append(g.Nodes[previous].Out, fileNode)
	} else {
		g.directories[dir] = fileNode
	}

	if path.Ext(file) != ".go" {
		return
	}
	positions := token.NewFileSet()
	source, err := parser.ParseFile(positions, file, data, parser.SkipObjectResolution)
	if err != nil {
		return
	}
	scope := dir + ":" + source.Name.Name + ":"
	for _, decl := range source.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if len(g.Nodes) >= maxGraphNodes {
			g.Limited = true
			return
		}
		index := g.node(fn.Name.Name, file, positions.Position(fn.Pos()).Line)
		g.Nodes[fileNode].Out = append(g.Nodes[fileNode].Out, index)
		if fn.Recv == nil {
			g.symbols[scope+fn.Name.Name] = index
		}
		if fn.Body == nil {
			continue
		}
		called := make(map[string]bool)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if ident, ok := call.Fun.(*ast.Ident); ok && !called[ident.Name] {
					called[ident.Name] = true
					g.references = append(g.references, reference{from: index, name: scope + ident.Name})
				}
			}
			return true
		})
	}
}

func (g *graphBuilder) finish() codeGraph {
	for _, ref := range g.references {
		if to, ok := g.symbols[ref.name]; ok && to != ref.from {
			g.Nodes[ref.from].Out = append(g.Nodes[ref.from].Out, to)
		}
	}
	for i := range g.Nodes {
		slices.Sort(g.Nodes[i].Out)
	}
	return g.codeGraph
}
