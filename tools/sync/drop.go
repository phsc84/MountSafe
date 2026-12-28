package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
)

// drop removes the declarations in names from the Go file content, with their
// comments, and the imports nothing uses any more; with keep, all others go
// too. A method is named "type.method". Each name has to be there, and alone
// in its declaration.
func drop(content []byte, names, keep []string) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", content, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	left := slices.Concat(names, keep)
	type span struct{ from, to token.Pos }
	var cut []span
	var kept []ast.Decl
	for _, d := range file.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.IMPORT {
			continue
		}
		name := declName(d)
		if i := slices.Index(left, name); i >= 0 {
			left = slices.Delete(left, i, i+1)
		}
		if !slices.Contains(names, name) && (keep == nil || slices.Contains(keep, name)) {
			kept = append(kept, d)
			continue
		}
		cut = append(cut, span{start(d), d.End()})
	}
	if len(left) > 0 {
		return nil, fmt.Errorf("there is no %v", left)
	}
	used := map[string]bool{}
	for _, d := range kept {
		ast.Inspect(d, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok {
				if x, ok := s.X.(*ast.Ident); ok {
					used[x.Name] = true
				}
			}
			return true
		})
	}
	for _, i := range file.Imports {
		p, err := strconv.Unquote(i.Path.Value)
		if err != nil {
			return nil, err
		}
		if i.Name == nil && !used[path.Base(p)] {
			cut = append(cut, span{i.Pos(), i.End()})
		}
	}
	slices.SortFunc(cut, func(a, b span) int { return int(b.from - a.from) })
	offset := func(p token.Pos) int { return fset.Position(p).Offset }
	out := slices.Clone(content)
	for _, c := range cut { // from the end, so that the offsets stay right
		out = slices.Delete(out, offset(c.from), offset(c.to))
	}
	return out, nil
}

// declName is the name of a declaration, "" if it declares several things.
func declName(d ast.Decl) string {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil {
			return d.Name.Name
		}
		t := d.Recv.List[0].Type
		if star, ok := t.(*ast.StarExpr); ok {
			t = star.X
		}
		if id, ok := t.(*ast.Ident); ok {
			return id.Name + "." + d.Name.Name
		}
	case *ast.GenDecl:
		if len(d.Specs) != 1 {
			return ""
		}
		switch s := d.Specs[0].(type) {
		case *ast.TypeSpec:
			return s.Name.Name
		case *ast.ValueSpec:
			return s.Names[0].Name
		}
	}
	return ""
}

func start(d ast.Decl) token.Pos {
	var doc *ast.CommentGroup
	switch d := d.(type) {
	case *ast.FuncDecl:
		doc = d.Doc
	case *ast.GenDecl:
		doc = d.Doc
	}
	if doc != nil {
		return doc.Pos()
	}
	return d.Pos()
}
