package db

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/269: every read of database rows checks rows.Err after its last Next. Next
// returns false both at the end and on an error, and it closes the rows itself
// on an error, so rows.Close reports nothing.
func TestEveryRowReadChecksItsError(t *testing.T) {
	t.Parallel()
	reads := 0
	fset := token.NewFileSet()
	err := filepath.WalkDir("../..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		found, unchecked := uncheckedRowReads(file)
		reads += found
		for _, position := range unchecked {
			t.Errorf("%s: check rows.Err() after this read, before its rows are used or the variable is reused; rows.Close() does not report a failed read", fset.Position(position))
		}
		return nil
	})
	require.NoError(t, err)
	assert.Greater(t, reads, 200, "the guard no longer finds the backend's row reads")
}

func TestRowReadGuardFindsUncheckedReads(t *testing.T) {
	t.Parallel()
	const loop = "for rows.Next() { use(rows) }\n"
	for _, test := range []struct {
		name, body string
		unchecked  int
	}{
		{"checked loop", loop + "if err := rows.Err(); err != nil { return err }", 0},
		{"checked together with close", loop + "if err := errors.Join(rows.Err(), rows.Close()); err != nil { return err }", 0},
		{"returned", loop + "return rows.Err()", 0},
		{"checked single row", "if rows.Next() { use(rows) }\nreturn rows.Err()", 0},
		{"only close", loop + "return rows.Close()", 1},
		{"unchecked single row", "if rows.Next() { use(rows) }\nreturn rows.Close()", 1},
		{"checked only inside the loop", "for rows.Next() { if rows.Err() != nil { return nil } }\nreturn nil", 1},
		{"another variable checked", loop + "return other.Err()", 1},
		{"result dropped", loop + "rows.Err()", 1},
		{"result assigned to blank", loop + "_ = rows.Err()", 1},
		{"result dropped by defer", "defer rows.Err()\n" + loop + "defer rows.Err()", 1},
		{"one check after two loops", loop + "rows, err = query()\n" + loop + "return rows.Err()", 1},
		{"variable reused before the check", loop + "rows, err = query()\nreturn rows.Err()", 1},
		{"each loop checked", loop + "if rows.Err() != nil { return nil }\nrows, err = query()\n" + loop + "return rows.Err()", 0},
		{"checked only by the next function", loop + "return nil }\nfunc g(rows *sql.Rows) error { return rows.Err()", 1},
		{"loop inside a closure", "read := func() error { " + loop + "return nil }\nreturn read()", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			file, err := parser.ParseFile(token.NewFileSet(), "case.go", fmt.Sprintf("package p\nfunc f() error {\n%s\n}", test.body), 0)
			require.NoError(t, err)
			_, unchecked := uncheckedRowReads(file)
			assert.Len(t, unchecked, test.unchecked)
		})
	}
}

// uncheckedRowReads counts the calls of a Next method without arguments and
// returns those not followed by a used Err call on the same variable in the
// same function. A later Next or an assignment to the variable ends the search.
// It reads source order, not control flow, so a check in only one branch passes.
func uncheckedRowReads(file *ast.File) (int, []token.Pos) {
	reads := 0
	var unchecked []token.Pos
	for _, declaration := range file.Decls {
		found, missing := uncheckedRowReadsIn(declaration)
		reads += found
		unchecked = append(unchecked, missing...)
	}
	return reads, unchecked
}

func uncheckedRowReadsIn(declaration ast.Decl) (int, []token.Pos) {
	type event struct {
		kind, receiver string
		// position is where the call or assignment stands; end is where a check
		// may start: behind the loop for a loop condition.
		position, end token.Pos
	}
	var events []event
	loopEnds, dropped := map[ast.Expr]token.Pos{}, map[ast.Expr]bool{}
	ast.Inspect(declaration, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.ForStmt:
			loopEnds[node.Cond] = node.End()
		case *ast.ExprStmt:
			dropped[node.X] = true
		case *ast.DeferStmt:
			dropped[node.Call] = true
		case *ast.GoStmt:
			dropped[node.Call] = true
		case *ast.AssignStmt:
			for index, target := range node.Lhs {
				name := types.ExprString(target)
				if name == "_" && len(node.Lhs) == len(node.Rhs) {
					dropped[node.Rhs[index]] = true
				}
				events = append(events, event{"assign", name, node.Pos(), node.End()})
			}
		case *ast.CallExpr:
			selector, ok := node.Fun.(*ast.SelectorExpr)
			if !ok || len(node.Args) > 0 || selector.Sel.Name != "Next" && selector.Sel.Name != "Err" || dropped[node] {
				return true
			}
			end := node.End()
			if loopEnd, isLoop := loopEnds[node]; isLoop {
				end = loopEnd
			}
			events = append(events, event{selector.Sel.Name, types.ExprString(selector.X), node.Pos(), end})
		}
		return true
	})
	slices.SortStableFunc(events, func(a, b event) int { return int(a.position - b.position) })

	reads := 0
	var unchecked []token.Pos
	for index, read := range events {
		if read.kind != "Next" {
			continue
		}
		reads++
		next := slices.IndexFunc(events[index+1:], func(later event) bool {
			return later.receiver == read.receiver && later.position >= read.end
		})
		if next < 0 || events[index+1+next].kind != "Err" {
			unchecked = append(unchecked, read.position)
		}
	}
	return reads, unchecked
}
