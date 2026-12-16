package dependency

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	gotoken "go/token"
)

// errUnparsable marks a file whose definitions cannot be found, which takes no part in the order.
var errUnparsable = errors.New("source does not parse")

// goDefinitions spans each name over its whole declaration, or its own spec inside a parenthesized group.
func goDefinitions(file source) ([]definition, error) {
	fileSet := gotoken.NewFileSet()
	parsed, err := parser.ParseFile(fileSet, "", file.content, parser.SkipObjectResolution)
	var syntaxErrors scanner.ErrorList
	if errors.As(err, &syntaxErrors) {
		return nil, fmt.Errorf("%w: %w", errUnparsable, err)
	}
	if err != nil {
		return nil, fmt.Errorf("parse Go: %w", err)
	}
	definitions := []definition{}
	for _, declaration := range parsed.Decls {
		switch typed := declaration.(type) {
		case *ast.FuncDecl:
			definitions = append(definitions, goDefinition(fileSet, typed.Name, typed))
		case *ast.GenDecl:
			if typed.Tok == gotoken.IMPORT {
				continue
			}
			for _, spec := range typed.Specs {
				var span ast.Node = typed
				if typed.Lparen.IsValid() {
					span = spec
				}
				for _, name := range specNames(spec) {
					// The blank identifier defines nothing another file could use.
					if name.Name == "_" {
						continue
					}
					definitions = append(definitions, goDefinition(fileSet, name, span))
				}
			}
		}
	}
	return definitions, nil
}

func specNames(spec ast.Spec) []*ast.Ident {
	switch typed := spec.(type) {
	case *ast.TypeSpec:
		return []*ast.Ident{typed.Name}
	case *ast.ValueSpec:
		return typed.Names
	}
	return []*ast.Ident{}
}

func goDefinition(fileSet *gotoken.FileSet, name *ast.Ident, span ast.Node) definition {
	at := fileSet.Position(name.Pos())
	return definition{
		name:  name.Name,
		at:    position{line: at.Line, column: at.Column},
		lines: lineRange{first: fileSet.Position(span.Pos()).Line, last: fileSet.Position(span.End()).Line},
	}
}
