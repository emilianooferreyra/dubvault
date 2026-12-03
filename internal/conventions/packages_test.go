package conventions

import (
	"fmt"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
	"testing"
)

var lowercasePackage = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// packageViolation reports a package name with capitals or underscores.
// External test packages keep their "_test" suffix, which Go requires.
func packageViolation(path string, src []byte) (string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, src, parser.PackageClauseOnly)
	if err != nil {
		return "", err
	}
	name := strings.TrimSuffix(file.Name.Name, "_test")
	if lowercasePackage.MatchString(name) {
		return "", nil
	}
	return fmt.Sprintf("%s: package %q must be one lowercase word, no capitals or underscores (e.g. \"pagination\"). "+
		"Convention: CLAUDE.md (Go idiomático: paquetes cortos en minúscula)", path, file.Name.Name), nil
}

func TestPackageNamesAreLowercase(t *testing.T) {
	for _, f := range repoFiles(t, ".go") {
		v, err := packageViolation(f, readRepoFile(t, f))
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		if v != "" {
			t.Error(v)
		}
	}
}

func TestPackageRule(t *testing.T) {
	for _, red := range []string{"package playBack", "package play_back", "package Catalog"} {
		if v, err := packageViolation("red.go", []byte(red)); err != nil || v == "" {
			t.Errorf("red %q: got no violation (err %v)", red, err)
		}
	}
	for _, green := range []string{"package playback", "package catalog_test", "package v2api"} {
		if v, err := packageViolation("green.go", []byte(green)); err != nil || v != "" {
			t.Errorf("green %q: got %q (err %v)", green, v, err)
		}
	}
}
