package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// https://github.com/Rekenraam/rekenraam/issues/124 (bug class 13). The
// nullable-to-pointer conversions were copied five times under five names in
// this package and five more in internal/api, and one pair of "same" helpers
// turned out to disagree about the empty string. Each package keeps one owner
// per conversion signature. Another top-level function with that signature
// fails here until someone classifies it: a function that converts the same
// way calls the owner instead, and one that means something else is listed in
// conversionHelperExceptions with why. Signatures name packages by import
// path, so an aliased import is the same signature.
var conversionHelperOwners = map[string]map[string]string{
	".": {
		"database/sql.NullInt64 -> *int64":   "nullInt64Ptr",
		"database/sql.NullInt64 -> *int":     "nullIntPtr",
		"database/sql.NullString -> *string": "nullStringPtr",
		"database/sql.NullString -> string":  "nullableString",
		"*string -> *string":                 "nonEmpty",
		"int64 -> *int64":                    "optionalPositiveID",
	},
	"../api": {
		"string -> *string":                  "nonEmptyString",
		"database/sql.NullString -> *string": "nonEmptyNullString",
		"int64 -> *int64":                    "nonZeroInt64",
	},
	"../db": {
		"database/sql.NullString -> string": "nullStringText",
		"database/sql.NullInt64 -> any":     "nullableInt64Value",
		"database/sql.NullString -> any":    "nullableStringValue",
		"*int64 -> any":                     "nullableOptionalInt64",
		"*int -> any":                       "nullableOptionalInt",
	},
}

// conversionHelperExceptions lists, by package and function name, the
// functions that share an owner's signature but convert differently, each
// with what it does instead. None exist today.
var conversionHelperExceptions = map[string]map[string]string{}

func TestConversionHelpersHaveOneOwnerPerPackage(t *testing.T) {
	t.Parallel()
	for dir, owners := range conversionHelperOwners {
		ownersFound, exceptionsFound := map[string]bool{}, map[string]bool{}
		for _, signature := range conversionHelperSignatures(t, dir) {
			owner, watched := owners[signature.key]
			if !watched {
				continue
			}
			if signature.name == owner {
				ownersFound[signature.key] = true
				continue
			}
			if _, listed := conversionHelperExceptions[dir][signature.name]; listed {
				exceptionsFound[signature.name] = true
				continue
			}
			t.Errorf("%s: %s has the %s signature that %s owns in %q: call %s if it converts the same way, or list it in conversionHelperExceptions with what it does instead", signature.position, signature.name, signature.key, owner, dir, owner)
		}
		for key, owner := range owners {
			if !ownersFound[key] {
				t.Errorf("%s: owner %s of %s is gone; update the list", dir, owner, key)
			}
		}
		for name := range conversionHelperExceptions[dir] {
			if !exceptionsFound[name] {
				t.Errorf("%s: listed exception %s no longer shares an owner's signature; remove it", dir, name)
			}
		}
	}
	for dir := range conversionHelperExceptions {
		if _, watched := conversionHelperOwners[dir]; !watched {
			t.Errorf("exceptions listed for %s, which has no owners", dir)
		}
	}
}

func TestConversionHelperSignatureNamesPackagesByImportPath(t *testing.T) {
	t.Parallel()
	source := `package probe

import (
	dbsql "database/sql"
	"database/sql"
)

func aliased(value dbsql.NullInt64) *int64 { return nil }
func plain(value sql.NullInt64) *int64     { return nil }
func empty(value *int) interface{}         { return nil }
`
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "probe.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, signature := range fileConversionHelperSignatures(fset, parsed) {
		got[signature.name] = signature.key
	}
	want := map[string]string{
		"aliased": "database/sql.NullInt64 -> *int64",
		"plain":   "database/sql.NullInt64 -> *int64",
		"empty":   "*int -> any",
	}
	for name, key := range want {
		if got[name] != key {
			t.Errorf("%s: key %q, want %q", name, got[name], key)
		}
	}
}

type conversionHelperSignature struct {
	name, key, position string
}

// conversionHelperSignatures lists every top-level function in dir's
// non-test files that takes one parameter and returns one result.
func conversionHelperSignatures(t *testing.T, dir string) []conversionHelperSignature {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var signatures []conversionHelperSignature
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		signatures = append(signatures, fileConversionHelperSignatures(fset, parsed)...)
	}
	return signatures
}

func fileConversionHelperSignatures(fset *token.FileSet, parsed *ast.File) []conversionHelperSignature {
	imports := map[string]string{}
	for _, spec := range parsed.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(importPath)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = importPath
	}
	var signatures []conversionHelperSignature
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Type.TypeParams != nil {
			continue
		}
		params, results := fn.Type.Params.List, fn.Type.Results
		if len(params) != 1 || len(params[0].Names) > 1 || results == nil || len(results.List) != 1 || len(results.List[0].Names) > 1 {
			continue
		}
		signatures = append(signatures, conversionHelperSignature{
			name:     fn.Name.Name,
			key:      conversionTypeKey(params[0].Type, imports) + " -> " + conversionTypeKey(results.List[0].Type, imports),
			position: fset.Position(fn.Pos()).String(),
		})
	}
	return signatures
}

// conversionTypeKey spells a type the same way however the file imports it:
// a package-qualified type by its import path, and the empty interface as any.
func conversionTypeKey(expr ast.Expr, imports map[string]string) string {
	switch typed := expr.(type) {
	case *ast.StarExpr:
		return "*" + conversionTypeKey(typed.X, imports)
	case *ast.SelectorExpr:
		if pkg, ok := typed.X.(*ast.Ident); ok {
			if importPath, ok := imports[pkg.Name]; ok {
				return importPath + "." + typed.Sel.Name
			}
		}
	case *ast.InterfaceType:
		if len(typed.Methods.List) == 0 {
			return "any"
		}
	}
	return types.ExprString(expr)
}
