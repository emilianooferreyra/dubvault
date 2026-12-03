// Package conventions holds no production code. Its tests turn written
// conventions (CLAUDE.md) into checks that fail in seconds under go test.
//
// Each rule is a pure function over one input (a Go file, a SQL file) plus a
// test that runs it on the whole repository. Rule tests keep one violating and
// one compliant case, so a broken rule cannot look like a followed one.
package conventions
