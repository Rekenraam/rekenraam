package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"
)

// #124 (bug class 13). The nullable-to-pointer conversions were copied five
// times under five names in this package and five more in internal/api, and
// one pair of "same" helpers turned out to disagree about the empty string.
// Each package keeps one owner per conversion signature; a second top-level
// function with that signature is a new copy and fails here. Reuse the owner,
// or, if the new function means something else, give it a distinct name and
// list it with why.
var conversionHelperOwners = map[string]map[string]string{
	".": {
		"sql.NullInt64 -> *int64":   "nullInt64Ptr",
		"sql.NullInt64 -> *int":     "nullIntPtr",
		"sql.NullString -> *string": "nullStringPtr",
		"sql.NullString -> string":  "nullableString",
		"*string -> *string":        "nonEmpty",
		"int64 -> *int64":           "optionalPositiveID",
	},
	"../api": {
		"string -> *string":         "nonEmptyString",
		"sql.NullString -> *string": "nonEmptyNullString",
		"int64 -> *int64":           "nonZeroInt64",
	},
	"../db": {
		"sql.NullString -> string": "nullStringText",
		"sql.NullInt64 -> any":     "nullableInt64Value",
		"sql.NullString -> any":    "nullableStringValue",
		"*int64 -> any":            "nullableOptionalInt64",
		"*int -> any":              "nullableOptionalInt",
	},
}

func TestConversionHelpersHaveOneOwnerPerPackage(t *testing.T) {
	t.Parallel()
	for dir, owners := range conversionHelperOwners {
		found := map[string]bool{}
		for _, signature := range conversionHelperSignatures(t, dir) {
			owner, watched := owners[signature.key]
			if !watched {
				continue
			}
			if signature.name == owner {
				found[signature.key] = true
				continue
			}
			t.Errorf("%s: %s is a second %s helper in %s; call %s instead", signature.position, signature.name, signature.key, dir, owner)
		}
		for key, owner := range owners {
			if !found[key] {
				t.Errorf("%s: owner %s of %s is gone; update the list", dir, owner, key)
			}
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
				key:      types.ExprString(params[0].Type) + " -> " + types.ExprString(results.List[0].Type),
				position: fset.Position(fn.Pos()).String(),
			})
		}
	}
	return signatures
}
