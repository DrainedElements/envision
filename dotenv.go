package envision

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// readDotenv parses KEY=value lines. Blank lines and # comments are skipped, "export " is
// allowed, a quoted value ends at its closing quote, and an unquoted value ends at " #".
// shortcut: no escapes or multi-line values; add them if a real .env needs them.
func readDotenv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("envision: %w", err)
	}
	defer f.Close()

	vals := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff")) // Windows editors may add a BOM
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		if !ok {
			return nil, fmt.Errorf("envision: %s:%d: missing '='", path, n)
		}
		v = strings.TrimSpace(v)
		if len(v) > 0 && (v[0] == '"' || v[0] == '\'') {
			if end := strings.IndexByte(v[1:], v[0]); end >= 0 {
				v = v[1 : end+1] // anything after the closing quote is a comment
			}
		} else if i := strings.IndexAny(v, " \t"); i >= 0 {
			// The first space or tab followed by # starts a comment: HOST=localhost # main db
			for ; i < len(v); i++ {
				if v[i] == '#' && (v[i-1] == ' ' || v[i-1] == '\t') {
					v = strings.TrimSpace(v[:i])
					break
				}
			}
		}
		vals[strings.TrimSpace(k)] = v
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("envision: %s: %w", path, err)
	}
	return vals, nil
}
