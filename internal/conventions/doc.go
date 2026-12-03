// Package conventions holds no production code. Its tests enforce the
// conventions in docs/conventions.md that no linter covers, under go test.
//
// Each rule is a pure function over one input (a Go file, a SQL file) plus a
// test that runs it on the whole repository. Rule tests keep one violating and
// one compliant case, so a broken rule cannot look like a followed one.
package conventions
