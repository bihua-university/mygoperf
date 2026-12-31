package typeindex_test

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/ast/inspector"

	"github.com/bihua-university/mygoperf/internal/facts"
	"github.com/bihua-university/mygoperf/internal/typeindex"
)

func TestTypeIndexAndPredicates(t *testing.T) {
	const src = `package p

import "fmt"

type Box[T any] struct {
	v T
}

func (b *Box[T]) Get() T { return b.v }

func wrap1[T any](x T) T         { return x }
func wrap2[A, B any](a A, b B) A { return a }

func demo(b *Box[int]) {
	local := 1
	_ = (fmt.Sprintf)("%d", local)
	_ = wrap1[int](b.Get())
	_ = (wrap2[int, string])(1, "x")
	fn := func() {
		_ = fmt.Sprint(b.Get())
	}
	fn()
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Instances:  map[*ast.Ident]types.Instance{},
	}
	cfg := &types.Config{Importer: importer.Default()}
	pkg, err := cfg.Check("example.com/p", fset, []*ast.File{file}, info)
	if err != nil {
		t.Fatalf("typecheck: %v", err)
	}

	insp := inspector.New([]*ast.File{file})
	index := typeindex.New(insp, pkg, info)

	// 1. Calls handles parens, generics (IndexExpr / IndexListExpr), and generic receiver methods.
	sprintfObj := index.Object("fmt", "Sprintf")
	sprintObj := index.Object("fmt", "Sprint")
	wrap1Obj := index.Object("example.com/p", "wrap1")
	wrap2Obj := index.Object("example.com/p", "wrap2")
	boxGetObj := index.Selection("example.com/p", "Box", "Get")

	countCalls := func(obj types.Object) int {
		n := 0
		for range index.Calls(obj) {
			n++
		}
		return n
	}
	if got := countCalls(sprintfObj); got != 1 {
		t.Errorf("fmt.Sprintf calls = %d, want 1", got)
	}
	if got := countCalls(sprintObj); got != 1 {
		t.Errorf("fmt.Sprint calls = %d, want 1", got)
	}
	if got := countCalls(wrap1Obj); got != 1 {
		t.Errorf("wrap1[int] calls = %d, want 1", got)
	}
	if got := countCalls(wrap2Obj); got != 1 {
		t.Errorf("(wrap2[int, string]) calls = %d, want 1", got)
	}
	if got := countCalls(boxGetObj); got != 2 {
		t.Errorf("(*Box[T]).Get calls = %d, want 2", got)
	}

	// 2. CallsAny returns calls in strictly ascending preorder cursor index without duplicates.
	var prev int32 = -1
	total := 0
	for cur := range index.CallsAny(sprintObj, sprintfObj, boxGetObj, sprintfObj) {
		if cur.Index() <= prev {
			t.Errorf("CallsAny not strictly increasing: prev=%d cur=%d", prev, cur.Index())
		}
		prev = cur.Index()
		total++
	}
	if total != 4 {
		t.Errorf("CallsAny total = %d, want 4", total)
	}

	// 3. Cursor Contains & Enclosing: fmt.Sprint sits inside FuncLit inside FuncDecl demo.
	var sprintCur inspector.Cursor
	for cur := range index.Calls(sprintObj) {
		sprintCur = cur
	}
	var enclosingTypes []string
	for anc := range sprintCur.Enclosing((*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		enclosingTypes = append(enclosingTypes, fmt.Sprintf("%T", anc.Node()))
	}
	wantEnc := []string{"*ast.FuncLit", "*ast.FuncDecl"}
	if !slices.Equal(enclosingTypes, wantEnc) {
		t.Errorf("Enclosing = %v, want %v", enclosingTypes, wantEnc)
	}
	var demoDecl inspector.Cursor
	for cur := range insp.Root().Preorder((*ast.FuncDecl)(nil)) {
		if cur.Node().(*ast.FuncDecl).Name.Name == "demo" {
			demoDecl = cur
		}
	}
	if !demoDecl.Contains(sprintCur) {
		t.Error("expected demo FuncDecl cursor to contain fmt.Sprint call cursor")
	}

	// 4. Def locates local variable declaration cursor.
	var localObj types.Object
	for id, obj := range info.Defs {
		if id.Name == "local" && obj != nil {
			localObj = obj
		}
	}
	defCur, ok := index.Def(localObj)
	if !ok || !demoDecl.Contains(defCur) {
		t.Errorf("expected Def(local) inside demo, got ok=%v", ok)
	}

	// 5. Typed-nil arguments to symbol predicates must safely return false (never panic).
	var nilFn *types.Func
	var nilNamed *types.Named
	var nilPtr *types.Pointer
	if facts.IsFunctionNamed(nilFn, "fmt", "Sprintf") {
		t.Error("IsFunctionNamed(nilFn) should be false")
	}
	if facts.IsMethodNamed(nilFn, "fmt", "Stringer", "String") {
		t.Error("IsMethodNamed(nilFn) should be false")
	}
	if facts.IsTypeNamed(nilNamed, "fmt", "Stringer") {
		t.Error("IsTypeNamed(nilNamed) should be false")
	}
	if facts.IsPointerToNamed(nilPtr, "fmt", "Stringer") {
		t.Error("IsPointerToNamed(nilPtr) should be false")
	}
}
