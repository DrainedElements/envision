package envision

import (
	"errors"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type dbConfig struct {
	Host string
	Port int `default:"5432"`
}

type positive int

func (p positive) Validate() error {
	if p <= 0 {
		return errors.New("must be positive")
	}
	return nil
}

type config struct {
	Port     int      `env:"PORT,HTTP_PORT" default:"8080"`
	Hosts    []string `sep:";"`
	Labels   map[string]int
	DB       dbConfig      `prefix:"DB"`
	Mode     string        `oneof:"dev,prod" default:"dev"`
	Timeout  time.Duration `default:"5s"`
	Secret   string        `noprefix:"true"`
	Token    *string
	Addr     netip.Addr // TextUnmarshaler
	Workers  positive   `default:"4"`
	Skipped  string     `env:"-"`
	internal string
}

func TestLoad(t *testing.T) {
	t.Setenv("APP_HTTP_PORT", "9000") // fallback name
	t.Setenv("APP_HOSTS", "a.com; b.com")
	t.Setenv("APP_LABELS", "x=1,y=2")
	t.Setenv("APP_DB_HOST", "db.local")
	t.Setenv("SECRET", "s3cret")
	t.Setenv("APP_ADDR", "10.0.0.1")

	cfg, err := Load[config](Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	want := config{
		Port:    9000,
		Hosts:   []string{"a.com", "b.com"},
		Labels:  map[string]int{"x": 1, "y": 2},
		DB:      dbConfig{Host: "db.local", Port: 5432},
		Mode:    "dev",
		Timeout: 5 * time.Second,
		Secret:  "s3cret",
		Addr:    netip.MustParseAddr("10.0.0.1"),
		Workers: 4,
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("got  %+v\nwant %+v", cfg, want)
	}
}

func TestLoadReportsAllErrors(t *testing.T) {
	t.Setenv("PORT", "abc")
	t.Setenv("MODE", "staging")
	t.Setenv("WORKERS", "0")

	_, err := Load[config]()
	if err == nil {
		t.Fatal("want error")
	}
	for _, s := range []string{"PORT: strconv", "not one of dev,prod", "DB_HOST is not set", "SECRET is not set", "WORKERS: must be positive"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error missing %q:\n%v", s, err)
		}
	}
}

func TestDotenv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(path, []byte("# comment\nexport HOST='from-file'\nPORT=1\n"), 0o600)
	t.Setenv("PORT", "2") // real env wins

	cfg, err := Load[dbConfig](Dotenv(path))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "from-file" || cfg.Port != 2 {
		t.Errorf("got %+v", cfg)
	}
	if _, err := Load[dbConfig](Dotenv(filepath.Join(t.TempDir(), "missing"))); err == nil {
		t.Error("missing dotenv file should be an error")
	}
}

func TestScreamingSnake(t *testing.T) {
	for in, want := range map[string]string{"Port": "PORT", "DatabaseURL": "DATABASE_URL", "HTTPPort": "HTTP_PORT", "V2Key": "V2_KEY"} {
		if got := screamingSnake(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

type prodConfig struct{ URL string }
type devConfig struct {
	Debug bool `default:"true"`
}

type mode struct {
	Prod *prodConfig `variant:"production,prod"`
	Dev  *devConfig  `variant:"development,dev" prefix:"DEV"`
}

type withMode struct {
	Mode mode `env:"MODE" default:"dev"`
}

func TestVariant(t *testing.T) {
	t.Setenv("MODE", "PROD") // matching ignores case
	t.Setenv("URL", "https://x")
	cfg, err := Load[withMode]()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode.Prod == nil || cfg.Mode.Prod.URL != "https://x" || cfg.Mode.Dev != nil {
		t.Errorf("got %+v", cfg.Mode)
	}

	os.Unsetenv("MODE") // default selects dev, and dev's prefix applies
	t.Setenv("DEV_DEBUG", "false")
	cfg, err = Load[withMode]()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode.Dev == nil || cfg.Mode.Dev.Debug || cfg.Mode.Prod != nil {
		t.Errorf("got %+v", cfg.Mode)
	}

	t.Setenv("MODE", "staging")
	if _, err := Load[withMode](); err == nil || !strings.Contains(err.Error(), "matches no variant of production, prod, development, dev") {
		t.Errorf("got %v", err)
	}
	if _, err := Load[mode](); err == nil {
		t.Error("loading a variant set directly should fail")
	}
}

func TestRenameAll(t *testing.T) {
	t.Setenv("app-db-host", "h")
	t.Setenv("app-db-port", "1")
	cfg, err := Load[struct {
		DB dbConfig `prefix:"DB"`
	}](Prefix("APP"), RenameAll(KebabCase))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DB != (dbConfig{"h", 1}) {
		t.Errorf("got %+v", cfg.DB)
	}

	words := splitWords("APP_DB_DatabaseURL")
	for c, want := range map[string]string{
		"snake": "app_db_database_url", "screaming": "APP_DB_DATABASE_URL", "kebab": "app-db-database-url",
		"screamingKebab": "APP-DB-DATABASE-URL", "lower": "appdbdatabaseurl", "upper": "APPDBDATABASEURL",
		"pascal": "AppDbDatabaseUrl", "camel": "appDbDatabaseUrl",
	} {
		got := map[string]Case{"snake": SnakeCase, "screaming": ScreamingSnakeCase, "kebab": KebabCase,
			"screamingKebab": ScreamingKebabCase, "lower": LowerCase, "upper": UpperCase,
			"pascal": PascalCase, "camel": CamelCase}[c](words)
		if got != want {
			t.Errorf("%s: got %s, want %s", c, got, want)
		}
	}
}

func TestParser(t *testing.T) {
	seconds := Parser("seconds", func(s string) (time.Duration, error) {
		n, err := strconv.Atoi(s)
		return time.Duration(n) * time.Second, err
	})
	type cfg struct {
		Wait  time.Duration  `parse:"seconds"`
		Retry *time.Duration `parse:"seconds"` // pointer to the parser's type
		Unset *time.Duration `parse:"seconds"`
	}
	t.Setenv("WAIT", "30")
	t.Setenv("RETRY", "2")
	c, err := Load[cfg](seconds)
	if err != nil {
		t.Fatal(err)
	}
	if c.Wait != 30*time.Second || c.Retry == nil || *c.Retry != 2*time.Second || c.Unset != nil {
		t.Errorf("got %+v", c)
	}

	t.Setenv("WAIT", "x")
	if _, err := Load[cfg](seconds); err == nil || !strings.Contains(err.Error(), "WAIT: strconv.Atoi") {
		t.Errorf("parse error: got %v", err)
	}
	if _, err := Load[cfg](); err == nil || !strings.Contains(err.Error(), `no parser "seconds"`) {
		t.Errorf("missing parser: got %v", err)
	}
	type wrong struct {
		Wait int `parse:"seconds"`
	}
	if _, err := Load[wrong](seconds); err == nil || !strings.Contains(err.Error(), "returns time.Duration, field is int") {
		t.Errorf("type mismatch: got %v", err)
	}
}

func TestPointerToStructIsAnError(t *testing.T) {
	t.Setenv("DB_HOST", "h")
	_, err := Load[struct {
		DB *dbConfig `prefix:"DB"`
	}]()
	if err == nil || !strings.Contains(err.Error(), "field DB: nested struct must be a value") {
		t.Errorf("got %v", err)
	}

	// Exempt: pointers to self-parsing types and fields with a custom parser.
	t.Setenv("WHEN", "2026-01-02T03:04:05Z")
	t.Setenv("URL", "https://x")
	cfg, err := Load[struct {
		When *time.Time
		URL  *url.URL `parse:"url"`
	}](Parser("url", func(s string) (url.URL, error) {
		u, err := url.Parse(s)
		return *u, err
	}))
	if err != nil || cfg.When == nil || cfg.URL == nil || cfg.URL.Host != "x" {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

func TestEmptyEnvNamesAreSkipped(t *testing.T) {
	t.Setenv("APP", "wrong")
	t.Setenv("APP_Y", "y")
	cfg, err := Load[struct {
		X string `env:"X," default:"x"`
		Y string `env:",Y"`
		Z string `env:" , " default:"z"` // all empty: falls back to the field name
	}](Prefix("APP"))
	if err != nil || cfg.X != "x" || cfg.Y != "y" || cfg.Z != "z" {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

func TestDotenvComments(t *testing.T) {
	got, err := readDotenv(writeFile(t, `
A=localhost   # comment
B="quoted # kept" # comment
C='single'	# comment
D=no#comment
E=tab	#comment
F="unclosed
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "localhost", "B": "quoted # kept", "C": "single", "D": "no#comment", "E": "tab", "F": `"unclosed`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func writeFile(t *testing.T, s string) string {
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
