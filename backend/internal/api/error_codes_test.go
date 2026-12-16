package api_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The codes the API answers an error with. They are part of the API: the page has a text for each (errors in
// frontend/src/locales), so a new, renamed or dropped code is changed there and here.
var errorCodes = []string{
	"attachment_not_found", "booking_required", "budget_not_configured", "budget_not_found", "budget_unavailable",
	"cover_not_a_photo", "csrf", "file_too_large", "file_unreadable", "household_not_private", "hub_unavailable",
	"no_access", "not_from_outside", "not_logged_in", "own_things_only", "owner_not_found", "owner_removed",
	"parents_only", "photo_not_an_image", "thing_in_bin", "thing_not_found",
}

// The codes are read from the code: what is given to apierr.New and to the packages' short forms of it.
func TestTheErrorCodesAreTheList(t *testing.T) {
	code := regexp.MustCompile(`^[a-z]+(_[a-z]+)*$`)
	found := map[string]bool{}
	err := filepath.WalkDir("../..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "apitest" { // its route that refuses is the tests' own
			return filepath.SkipDir
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := fun.X.(*ast.Ident); !ok || pkg.Name != "apierr" || fun.Sel.Name != "New" {
					return true
				}
			case *ast.Ident:
				if !slices.Contains([]string{"forbidden", "notFound", "refused"}, fun.Name) {
					return true
				}
			default:
				return true
			}
			for _, arg := range call.Args {
				if text, ok := arg.(*ast.BasicLit); ok && text.Kind == token.STRING {
					if value, err := strconv.Unquote(text.Value); err == nil && code.MatchString(value) {
						found[value] = true
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(found)); !slices.Equal(got, errorCodes) {
		t.Errorf("codes in the code: %q\nwant %q", got, errorCodes)
	}
}
