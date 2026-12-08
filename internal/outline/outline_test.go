package outline

import "testing"

const goSrc = `package demo

import "fmt"

const answer = 42

var (
	first  = 1
	second = 2
)

type Greeter struct {
	Name string
}

type Speaker interface {
	Speak()
}

type Alias = string

func main() {
	fmt.Println(answer)
}

// Queue is only here to give the method a receiver.
type Queue struct{}

func (q *Queue) Push(v int) {}

func Generic[T any](v T) T { return v }
`

func TestGoOutline(t *testing.T) {
	syms := Go([]byte(goSrc))
	type row struct {
		name, detail string
		kind, line   int
		depth        int
	}
	want := []row{
		{"answer", "const", KindConstant, 4, 0},
		{"first", "var", KindVariable, 7, 0},
		{"second", "var", KindVariable, 8, 0},
		{"Greeter", "struct", KindStruct, 11, 0},
		{"Speaker", "interface", KindInterface, 15, 0},
		{"Alias", "type", KindClass, 19, 0},
		{"main", "func", KindFunction, 21, 0},
		{"Queue", "struct", KindStruct, 26, 0},
		{"Push", "on Queue", KindMethod, 28, 1},
		{"Generic", "func", KindFunction, 30, 0},
	}
	if len(syms) != len(want) {
		t.Fatalf("symbols = %d, want %d: %+v", len(syms), len(want), syms)
	}
	for i, w := range want {
		s := syms[i]
		if s.Name != w.name || s.Kind != w.kind || s.Line != w.line || s.Detail != w.detail || s.Depth != w.depth {
			t.Errorf("symbol %d = %+v, want %+v", i, s, w)
		}
	}
}

func TestGoOutlineSurvivesSyntaxErrors(t *testing.T) {
	src := "package x\n\nfunc good() {}\n\nfunc broken( {\n"
	syms := Go([]byte(src))
	if len(syms) == 0 || syms[0].Name != "good" {
		t.Fatalf("a broken file must still outline what parsed: %+v", syms)
	}
}

func TestGoOutlineGarbage(t *testing.T) {
	if syms := Go([]byte("\x00\x01 not go at all")); len(syms) != 0 {
		t.Fatalf("garbage produced %+v", syms)
	}
}

func TestMarkdownOutline(t *testing.T) {
	src := "# Title\n" +
		"\n" +
		"#not-a-heading\n" +
		"   ## Indented\n" +
		"####### seven hashes is a paragraph\n" +
		"```sh\n" +
		"# a comment in a fence\n" +
		"```\n" +
		"## Closing hashes ##\n" +
		"~~~\n" +
		"### also fenced\n" +
		"~~~\n"
	syms := Markdown([]byte(src))
	want := []struct {
		name   string
		line   int
		detail string
	}{
		{"Title", 0, "#"},
		{"Indented", 3, "##"},
		{"Closing hashes", 8, "##"},
	}
	if len(syms) != len(want) {
		t.Fatalf("symbols = %+v", syms)
	}
	for i, w := range want {
		if syms[i].Name != w.name || syms[i].Line != w.line || syms[i].Detail != w.detail {
			t.Errorf("symbol %d = %+v, want %+v", i, syms[i], w)
		}
	}
}

func TestLocalByExtension(t *testing.T) {
	if Local("a.go", []byte(goSrc)) == nil {
		t.Fatal(".go must use the Go scanner")
	}
	if Local("README.MD", []byte("# x\n")) == nil {
		t.Fatal(".MD must use the Markdown scanner")
	}
	if syms := Local("notes.txt", []byte("# x\n")); syms != nil {
		t.Fatalf("unsupported extension returned %+v", syms)
	}
}
