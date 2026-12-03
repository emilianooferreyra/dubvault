package conventions

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

var (
	sqlLineComment = regexp.MustCompile(`--[^\n]*`)
	sqlOffset      = regexp.MustCompile(`(?i)\boffset\b`)
)

// offsetViolations reports each line of a SQL file that paginates with OFFSET.
func offsetViolations(path, sql string) []string {
	var out []string
	for i, line := range strings.Split(sql, "\n") {
		if sqlOffset.MatchString(sqlLineComment.ReplaceAllString(line, "")) {
			out = append(out, fmt.Sprintf(
				"%s:%d: paginate with a keyset (WHERE (value, id) < (@after_value, @after_id)), not OFFSET. "+
					"Convention: CLAUDE.md (Paginación por cursor, no por offset)", path, i+1))
		}
	}
	return out
}

func TestQueriesDoNotUseOffset(t *testing.T) {
	for _, f := range repoFiles(t, ".sql") {
		if !strings.HasPrefix(f, "db/queries/") {
			continue
		}
		for _, v := range offsetViolations(f, string(readRepoFile(t, f))) {
			t.Error(v)
		}
	}
}

func TestOffsetRule(t *testing.T) {
	red := "-- name: ListItems :many\nSELECT id FROM items ORDER BY id LIMIT $1 OFFSET $2;"
	if got := offsetViolations("red.sql", red); len(got) != 1 {
		t.Errorf("red: got %d violations, want 1", len(got))
	}

	green := "-- Not OFFSET: keyset instead.\nSELECT id FROM items WHERE id > @after ORDER BY id LIMIT @lim;"
	if got := offsetViolations("green.sql", green); len(got) != 0 {
		t.Errorf("green: got %v, want none", got)
	}
}
