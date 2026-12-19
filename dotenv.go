package envision

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

// readDotenv parses KEY=value lines. Blank lines and # comments are skipped, "export" is
// allowed, a quoted value ends at its closing quote (a missing one, or text after it other than a
// comment, is an error), and an unquoted value ends at " #". A key set twice is an error, and
// so are "${" outside single quotes and "\" inside double quotes, as other .env readers would
// expand them. Every bad line is reported, joined with errors.Join.
// shortcut: no escapes, expansion or multi-line values; add them if a real .env needs them.
func readDotenv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("envision: %w", err)
	}
	defer f.Close()

	vals := map[string]string{}
	var errs []error          // every bad line, so a broken file is fixed in one go
	lines := map[string]int{} // the line each key was set on
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20) // the default 64 KiB is too small for a long key or certificate on one line
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff")) // Windows editors may add a BOM
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			line = strings.TrimSpace(rest)
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			errs = append(errs, fmt.Errorf("envision: %s:%d: missing '='", path, n))
			continue
		}
		// A key that is empty or holds spaces or quotes could never match a variable, so it is an error.
		if k = strings.TrimSpace(k); k == "" || strings.ContainsAny(k, " \t\"'") {
			errs = append(errs, fmt.Errorf("envision: %s:%d: invalid key", path, n))
			continue
		}
		// The later line would silently win, as with a repeated map key. The key is a name, not
		// a secret, so it is named.
		if first, dup := lines[k]; dup {
			errs = append(errs, fmt.Errorf("envision: %s:%d: key %s repeats line %d", path, n, k, first))
			continue
		}
		lines[k] = n
		var quote byte
		if t := strings.TrimSpace(v); len(t) > 0 && (t[0] == '"' || t[0] == '\'') {
			quote = t[0]
			end := strings.IndexByte(t[1:], t[0])
			if end < 0 {
				errs = append(errs, fmt.Errorf("envision: %s:%d: missing closing quote", path, n))
				continue
			}
			// godotenv and Docker Compose turn \n in double quotes into a newline; a one-line PEM key
			// loaded as text would be silently wrong. Checked first, so "ab\"cd" is named an escape.
			if quote == '"' && strings.Contains(t[1:end+1], `\`) {
				errs = append(errs, fmt.Errorf(`envision: %s:%d: escapes are not supported, use single quotes for a literal \`, path, n))
				continue
			}
			// After the closing quote only a comment may follow. Other text means an escape
			// (not supported) or a shell-style "a"b join, and dropping it would load a wrong value.
			if rest := strings.TrimSpace(t[end+2:]); rest != "" && rest[0] != '#' {
				errs = append(errs, fmt.Errorf("envision: %s:%d: text after closing quote", path, n))
				continue
			}
			v = t[1 : end+1]
		} else {
			// A # with a space or tab before it starts a comment, also right after "=":
			// "HOST=localhost # main db" and "API_KEY= # fill in" (empty). Search before trimming.
			for i := 1; i < len(v); i++ {
				if v[i] == '#' && (v[i-1] == ' ' || v[i-1] == '\t') {
					v = v[:i]
					break
				}
			}
			v = strings.TrimSpace(v)
		}
		// Docker Compose and godotenv expand ${NAME}; loading it as text would give a wrong value.
		if quote != '\'' && strings.Contains(v, "${") {
			errs = append(errs, fmt.Errorf("envision: %s:%d: ${...} is not expanded, use single quotes for a literal ${", path, n))
			continue
		}
		vals[k] = v
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("envision: %s: %w", path, err)
	}
	if errs != nil {
		return nil, errors.Join(errs...)
	}
	return vals, nil
}
