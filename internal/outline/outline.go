// Package outline is the language-server-free half of the document outline.
//
// A bare server is exactly where gopls is not installed, so `Ctrl+Alt+O` must
// still answer for the two file types a terminal editor opens first: Go (the
// language the editor is written in) and Markdown (the file anyone reads on a
// machine with no browser). The scan is deliberately small — top-level
// declarations and headings, never a type-checked model — because the outline
// is a navigation aid, not an analyzer, and it must work on a file the user is
// halfway through typing.
package outline

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"unicode"
)

// Symbol is one outline row. Line and Col are 0-based, the same convention the
// LSP DocumentSymbol uses, so the editor can render both sources through one
// path.
type Symbol struct {
	Name   string
	Kind   int // LSP SymbolKind number
	Line   int
	Col    int
	Detail string
	Depth  int // 0 for a top-level declaration, 1 for a method or a nested heading
	// EndLine closes the range the symbol covers: the last line of a function
	// body, or the line before the next heading of the same level. The outline
	// panel only needs the start, but breadcrumbs ask "which declarations
	// contain this line", and that question has no answer without an end.
	EndLine int
}

// The LSP SymbolKind numbers the local scanners emit. They are named here so
// the editor's glyph table and these scanners cannot drift apart silently.
const (
	KindModule    = 2
	KindNamespace = 3
	KindClass     = 5
	KindMethod    = 6
	KindEnum      = 10
	KindInterface = 11
	KindFunction  = 12
	KindVariable  = 13
	KindConstant  = 14
	KindStruct    = 23
)

// Local returns the built-in outline of a file, or nil when the file type has
// no local scanner. Only the extension decides: the caller already has the
// text, and a file named .md that holds something else is still a document.
func Local(path string, src []byte) []Symbol {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return Go(src)
	case ".md", ".markdown", ".mdown", ".mkd":
		return Markdown(src)
	}
	return nil
}

// Go scans the top-level declarations of a Go file: functions, methods, type
// declarations (struct/interface/other), constants and variables. The parser is
// asked for no comments and no object resolution: the outline needs positions
// and names, and a full resolve is the slow half of the job.
//
// A file with a syntax error still yields the declarations the parser managed
// to build — an outline that vanishes on the first unbalanced brace would be
// useless exactly when the user is fixing one.
func Go(src []byte) []Symbol {
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, "outline.go", src, parser.SkipObjectResolution)
	if file == nil {
		return nil
	}
	line := func(p token.Pos) (int, int) {
		pos := fset.Position(p)
		if pos.Line <= 0 {
			return 0, 0
		}
		col := pos.Column - 1
		if col < 0 {
			col = 0
		}
		return pos.Line - 1, col
	}
	last := func(p token.Pos) int {
		ln, _ := line(p)
		return ln
	}
	var out []Symbol
	add := func(name string, kind int, p, end token.Pos, detail string, depth int) {
		if name == "" {
			return
		}
		ln, col := line(p)
		e := last(end)
		if e < ln {
			e = ln
		}
		out = append(out, Symbol{Name: name, Kind: kind, Line: ln, Col: col, Detail: detail, Depth: depth, EndLine: e})
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name == nil {
				continue
			}
			if d.Recv != nil && len(d.Recv.List) > 0 {
				add(d.Name.Name, KindMethod, d.Name.Pos(), d.End(), "on "+recvType(d.Recv.List[0].Type), 1)
				continue
			}
			add(d.Name.Name, KindFunction, d.Name.Pos(), d.End(), "func", 0)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name == nil {
						continue
					}
					kind, detail := KindClass, "type"
					switch s.Type.(type) {
					case *ast.StructType:
						kind, detail = KindStruct, "struct"
					case *ast.InterfaceType:
						kind, detail = KindInterface, "interface"
					}
					add(s.Name.Name, kind, s.Name.Pos(), s.Type.End(), detail, 0)
				case *ast.ValueSpec:
					kind, detail := KindVariable, "var"
					if d.Tok == token.CONST {
						kind, detail = KindConstant, "const"
					}
					for _, name := range s.Names {
						add(name.Name, kind, name.Pos(), s.End(), detail, 0)
					}
				}
			}
		}
	}
	return out
}

// recvType renders a method receiver as the type name a reader recognizes:
// `*Queue` and `Queue` both become Queue, and a generic receiver keeps its base
// name.
func recvType(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return recvType(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvType(t.X)
	case *ast.IndexListExpr:
		return recvType(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	}
	return ""
}

// Markdown scans ATX headings (`#` .. `######`) outside fenced code blocks.
// The fence rule matters: a shell snippet in a README is full of lines that
// start with `#`, and an outline that lists them is a list of comments.
// Setext headings (`===` under a line) are deliberately not recognized — they
// are rare in the files this reader opens, and guessing wrong would put a
// horizontal rule in the outline.
func Markdown(src []byte) []Symbol {
	lines := strings.Split(string(src), "\n")
	var out []Symbol
	fence := ""
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimLeft(line, " \t")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		// ATX: up to three leading spaces, 1-6 '#'s, then a space or the end.
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent > 3 {
			continue
		}
		hashes := 0
		for hashes < len(line)-indent && line[indent+hashes] == '#' {
			hashes++
		}
		if hashes == 0 || hashes > 6 {
			continue
		}
		rest := line[indent+hashes:]
		if rest != "" && !unicode.IsSpace(rune(rest[0])) {
			continue // `#hashtag`, not a heading
		}
		title := strings.TrimSpace(rest)
		// A closing sequence of '#'s is decoration, not part of the title.
		if j := strings.LastIndex(title, " #"); j >= 0 {
			tail := strings.TrimSpace(title[j+1:])
			if strings.Trim(tail, "#") == "" {
				title = strings.TrimSpace(title[:j])
			}
		}
		if title == "" {
			continue
		}
		out = append(out, Symbol{
			Name:    title,
			Kind:    KindNamespace,
			Line:    i,
			Col:     indent,
			Detail:  strings.Repeat("#", hashes),
			Depth:   hashes - 1,
			EndLine: len(lines) - 1,
		})
	}
	// A heading owns every line up to the next heading of the same or a
	// shallower level, which is what makes a chain out of a README.
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j].Depth <= out[i].Depth {
				out[i].EndLine = out[j].Line - 1
				break
			}
		}
	}
	return out
}
