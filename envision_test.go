package envision

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain runs every test and example in an empty environment, so variables already set in a
// developer's shell (PORT, DATABASE_URL, HOST, ...) cannot change results. Only this process
// is affected; tests set what they need with t.Setenv.
func TestMain(m *testing.M) {
	os.Clearenv()
	os.Exit(m.Run())
}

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
	Port    int      `env:"PORT,HTTP_PORT" default:"8080"`
	Hosts   []string `sep:";"`
	Labels  map[string]int
	DB      dbConfig      `prefix:"DB"`
	Mode    string        `oneof:"dev,prod" default:"dev"`
	Timeout time.Duration `default:"5s"`
	Secret  string        `noprefix:"true"`
	Token   *string
	Addr    netip.Addr // TextUnmarshaler
	Workers positive   `default:"4"`
	Skipped string     `env:"-"`
	//lint:ignore U1000 checks that unexported fields are skipped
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
	for in, want := range map[string]string{
		"Port": "PORT", "DatabaseURL": "DATABASE_URL", "HTTPPort": "HTTP_PORT", "V2Key": "V2_KEY",
		"APIKey": "API_KEY", "APIKeys": "API_KEYS", "IOSVersion": "IOS_VERSION", "MyID": "MY_ID",
		// Acronyms that start with one capital or end in a plural "s" stay one word.
		"OAuthToken": "OAUTH_TOKEN", "IPv6Addr": "IPV6_ADDR", "IDs": "IDS", "URLs": "URLS",
		"AllowedURLs": "ALLOWED_URLS", "PDFsDir": "PDFS_DIR", "IPsAllowed": "IPS_ALLOWED",
		// "Is" or "As" followed by another word stays a word after an acronym.
		"DBIsReady": "DB_IS_READY", "APIIsEnabled": "API_IS_ENABLED", "URLAsText": "URL_AS_TEXT",
		"RedirectURIs": "REDIRECT_URIS", "AllowedAPIs": "ALLOWED_APIS",
		// The costs: a one-letter word at the start joins the next one, and a plural of an
		// acronym ending in I or A, in the middle of a name, splits as "Is"/"As".
		"XAxis": "XAXIS", "URIsAllowed": "UR_IS_ALLOWED",
	} {
		if got := screamingSnake(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

type prodConfig struct{ URL string }
type devConfig struct {
	Debug bool `default:"true"`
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
	_, err = Load[cfg](seconds)
	var numErr *strconv.NumError
	if err == nil || !strings.Contains(err.Error(), "WAIT: invalid time.Duration") || !errors.As(err, &numErr) {
		t.Errorf("parse error: got %v", err) // message hides the cause, errors.As still reaches it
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
	if err == nil || !strings.Contains(err.Error(), "field DB: nested struct must be a value, not a pointer (*envision.dbConfig); to read it from one variable, add a parse tag") {
		t.Errorf("got %v", err)
	}
	// Embedded with an unexported type, it must fail too, not be skipped as an unexported field.
	_, err = Load[struct{ *dbConfig }]()
	if err == nil || !strings.Contains(err.Error(), "field dbConfig: nested struct must be a value") || strings.Contains(err.Error(), "parse tag") {
		t.Errorf("unexported embedded: got %v", err)
	}

	// Exempt: pointers to self-parsing types and fields with a custom parser.
	t.Setenv("WHEN", "2026-01-02T03:04:05Z")
	t.Setenv("URL", "https://x")
	cfg, err := Load[struct {
		When *time.Time
		URL  *url.URL `parse:"url"`
	}](Parser("url", func(s string) (url.URL, error) {
		u, err := url.Parse(s)
		if err != nil {
			return url.URL{}, err // u is nil on error
		}
		return *u, nil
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
		Z string `env:"" default:"z"` // empty tag: falls back to the field name
		S string `env:" - "`          // skipped, as spaces around names are trimmed
	}](Prefix("APP"))
	if err != nil || cfg.X != "x" || cfg.Y != "y" || cfg.Z != "z" || cfg.S != "" {
		t.Errorf("got %+v, %v", cfg, err)
	}

	// Only commas and spaces is a typo, not a wish for the field name.
	_, err = Load[struct {
		Z string `env:" , " default:"z"`
	}](Source(map[string]string{}))
	if err == nil || !strings.Contains(err.Error(), "field Z: env tag has no names") {
		t.Errorf("got %v", err)
	}
}

func TestDotenvComments(t *testing.T) {
	got, err := readDotenv(writeFile(t, `
A=localhost   # comment
B="quoted # kept" # comment
C='single'	# comment
D=no#comment
E=tab	#comment
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "localhost", "B": "quoted # kept", "C": "single", "D": "no#comment", "E": "tab"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	// Text after the closing quote would be dropped: an escape (not supported) or a shell-style join.
	for _, bad := range []string{`F='ab\'cd'`, `F="http://x"/path`} {
		if _, err := readDotenv(writeFile(t, "OK=1\n"+bad+"\n")); err == nil || !strings.Contains(err.Error(), ":2: text after closing quote") {
			t.Errorf("%q: got %v", bad, err)
		}
	}
	// A missing closing quote is a typo; keeping the quote in the value would hide it.
	for _, bad := range []string{`F="unclosed`, `F='unclosed`} {
		if _, err := readDotenv(writeFile(t, "OK=1\n"+bad+"\n")); err == nil || !strings.Contains(err.Error(), ":2: missing closing quote") || strings.Contains(err.Error(), "unclosed") {
			t.Errorf("%q: got %v", bad, err)
		}
	}
}

// A line longer than bufio's default 64 KiB, like a certificate on one line, still loads.
func TestDotenvLongLine(t *testing.T) {
	long := strings.Repeat("x", 100_000)
	got, err := readDotenv(writeFile(t, "CERT="+long+"\n"))
	if err != nil || got["CERT"] != long {
		t.Errorf("got %d chars, %v", len(got["CERT"]), err)
	}
}

// A key set on two lines is an error naming both lines, not a silent override.
func TestDotenvRepeatedKey(t *testing.T) {
	_, err := readDotenv(writeFile(t, "DB_HOST=prod.db\nX=1\nexport DB_HOST=localhost\n"))
	if err == nil || !strings.Contains(err.Error(), ":3: key DB_HOST repeats line 1") {
		t.Errorf("got %v", err)
	}
}

// Every bad line is reported at once, as every bad variable is.
func TestDotenvAllBadLines(t *testing.T) {
	_, err := readDotenv(writeFile(t, "BROKEN\nOK=1\nA=\"open\nB=${X}\n"))
	for _, want := range []string{":1: missing '='", ":3: missing closing quote", ":4: ${...} is not expanded"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q in %v", want, err)
		}
	}
}

func writeFile(t *testing.T, s string) string {
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A parse tag wins over nested-struct loading for struct values.
func TestParserOnStructValue(t *testing.T) {
	t.Setenv("U", "https://x")
	cfg, err := Load[struct {
		U url.URL `parse:"url"`
	}](Parser("url", func(s string) (url.URL, error) {
		u, err := url.Parse(s)
		if err != nil {
			return url.URL{}, err // u is nil on error
		}
		return *u, nil
	}))
	if err != nil || cfg.U.Host != "x" {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

// Values never appear in errors.
func TestErrorsDoNotLeakValues(t *testing.T) {
	const secret = "sk-live-SECRET"
	for _, tc := range []struct {
		name string
		load func() error
	}{
		{"int", func() error { _, err := Load[struct{ V int }](); return err }},
		{"bool", func() error { _, err := Load[struct{ V bool }](); return err }},
		{"float", func() error { _, err := Load[struct{ V float64 }](); return err }},
		{"duration", func() error { _, err := Load[struct{ V time.Duration }](); return err }},
		{"map entry", func() error { _, err := Load[struct{ V map[string]string }](); return err }},
		{"map value", func() error { _, err := Load[struct{ V map[string]int }](); return err }},
		{"oneof", func() error {
			_, err := Load[struct {
				V string `oneof:"a,b"`
			}]()
			return err
		}},
		{"variant", func() error { _, err := Load[struct{ V docStorage }](); return err }},
		{"netip.Addr", func() error { _, err := Load[struct{ V netip.Addr }](); return err }},
		{"time.Time", func() error { _, err := Load[struct{ V time.Time }](); return err }},
		{"slog.Level", func() error { _, err := Load[struct{ V slog.Level }](); return err }},
		{"slice of TextUnmarshaler", func() error { _, err := Load[struct{ V []netip.Addr }](); return err }},
		{"custom parser", func() error {
			_, err := Load[struct {
				V int `parse:"atoi"`
			}](Parser("atoi", strconv.Atoi))
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("V", secret)
			if tc.name == "map value" {
				t.Setenv("V", "k="+secret)
			}
			err := tc.load()
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Errorf("got %v", err)
			}
		})
	}
}

type embeddedBase struct {
	Region string
}

// Unexported embedded structs are loaded.
func TestUnexportedEmbedded(t *testing.T) {
	t.Setenv("REGION", "eu")
	cfg, err := Load[struct{ embeddedBase }]()
	if err != nil || cfg.Region != "eu" {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

// A BOM at the start of a .env file is ignored.
func TestDotenvBOM(t *testing.T) {
	got, err := readDotenv(writeFile(t, "\ufeffHOST=h\n"))
	if err != nil || got["HOST"] != "h" {
		t.Errorf("got %q, %v", got, err)
	}
}

// A bad variant field fails even when another variant is chosen.
func TestBadVariantFieldAlwaysReported(t *testing.T) {
	type badMode struct {
		Prod *prodConfig `variant:"prod"`
		Dev  devConfig   `variant:"dev"`
	}
	t.Setenv("MODE", "prod")
	_, err := Load[struct {
		Mode badMode `env:"MODE"`
	}]()
	if err == nil || !strings.Contains(err.Error(), "Dev: variant field must be a pointer") {
		t.Errorf("got %v", err)
	}
	// Unset selector: the struct mistake is still reported, not only "MODE is not set".
	_, err = Load[struct {
		Mode badMode `env:"UNSET_MODE"`
	}]()
	if err == nil || !strings.Contains(err.Error(), "Dev: variant field must be a pointer") {
		t.Errorf("unset: got %v", err)
	}
}

type retryFixed struct{}

type retryBackoff struct {
	Then retry `default:"fixed"`
}

type retry struct {
	Fixed   *retryFixed   `variant:"fixed"`
	Backoff *retryBackoff `variant:"backoff" prefix:"B"`
}

// A variant set reachable from its own variant would make Usage walk forever.
func TestVariantSetContainsItself(t *testing.T) {
	type cfg struct {
		Retry retry `default:"fixed"`
	}
	const want = "variant set envision.retry contains itself"
	if _, err := Usage[cfg](); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Usage: got %v", err)
	}
	if _, err := Load[cfg](Source(map[string]string{"RETRY": "backoff"})); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Load: got %v", err)
	}
	// Not reached: the chosen variant does not hold the set again.
	if _, err := Load[cfg](Source(map[string]string{})); err != nil {
		t.Errorf("Load fixed: got %v", err)
	}
}

// oneof and sep do nothing on a variant selector, so they are errors.
func TestVariantSelectorIgnoredTags(t *testing.T) {
	type mode struct {
		Prod *prodConfig `variant:"prod"`
	}
	_, err := Load[struct {
		Mode mode `oneof:"prod" sep:";"`
	}](Source(map[string]string{"MODE": "prod"}))
	for _, tag := range []string{"oneof", "sep"} {
		if err == nil || !strings.Contains(err.Error(), `field Mode: tag "`+tag+`" has no effect on a variant set`) {
			t.Errorf("%s: got %v", tag, err)
		}
	}
}

// Tags other than variant and prefix do nothing on a variant field, so they are errors.
func TestVariantFieldIgnoredTags(t *testing.T) {
	type mode struct {
		Prod *prodConfig `variant:"prod" env:"P" default:"x" oneof:"a" sep:";" file:"true" parse:"p" noprefix:"true"`
	}
	_, err := Load[struct{ Mode mode }](Source(map[string]string{"MODE": "prod"}))
	for _, tag := range []string{"env", "default", "oneof", "sep", "file", "parse", "noprefix"} {
		if err == nil || !strings.Contains(err.Error(), `field envision.mode.Prod: tag "`+tag+`" has no effect on a variant field`) {
			t.Errorf("%s: got %v", tag, err)
		}
	}
}

// prefix does nothing on a plain field, and sep does nothing where nothing is split.
func TestPlainFieldIgnoredTags(t *testing.T) {
	_, err := Load[struct {
		Host  string        `prefix:"DB" default:"h"`
		Port  int           `sep:";" default:"1"`
		Key   []byte        `sep:";" default:"k"`
		Times time.Duration `parse:"secs" sep:";" default:"1"`
	}](Source(map[string]string{}), Parser("secs", func(string) (time.Duration, error) { return 0, nil }))
	for _, want := range []string{
		`field Host: tag "prefix" has no effect on a plain field`,
		`field Port: tag "sep" has no effect`,
		`field Key: tag "sep" has no effect`,
		`field Times: tag "sep" has no effect`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

// Tags that do nothing on a nested struct are errors.
func TestNestedStructIgnoredTags(t *testing.T) {
	_, err := Load[struct {
		DB dbConfig `env:"DATABASE"`
	}]()
	if err == nil || !strings.Contains(err.Error(), `field DB: tag "env" has no effect on a nested struct`) {
		t.Errorf("got %v", err)
	}
}

// Unsupported types fail even when unset.
func TestUnsupportedTypeWhenUnset(t *testing.T) {
	_, err := Load[struct {
		C  *chan int
		F  func()
		P  **positive         // a Validate on positive would never run
		OK *map[string][]byte // []byte values are bytes, not a nested list
	}]()
	if err == nil || !strings.Contains(err.Error(), "field C: unsupported type *chan int") ||
		!strings.Contains(err.Error(), "field F: unsupported type func()") ||
		!strings.Contains(err.Error(), "field P: unsupported type **envision.positive") || strings.Contains(err.Error(), "OK") {
		t.Errorf("got %v", err)
	}
}

type shadowedBase struct{ Zone string }

func (shadowedBase) Validate() error { return errors.New("zone invalid") }

type shadowingParent struct{ shadowedBase }

func (shadowingParent) Validate() error { return nil }

type normalizedBase struct{ Tier string }

func (b *normalizedBase) Validate() error {
	b.Tier = strings.ToLower(b.Tier) // pointer receiver: the change must reach the loaded value
	return nil
}

// An unexported embedded struct is validated through its parent, as Go promotes its method: a
// parent with its own Validate hides it.
func TestUnexportedEmbeddedValidate(t *testing.T) {
	t.Setenv("ZONE", "z")
	if _, err := Load[shadowingParent](); err != nil {
		t.Errorf("shadowed: got %v", err)
	}

	t.Setenv("TIER", "GOLD")
	cfg, err := Load[struct{ normalizedBase }]()
	if err != nil || cfg.Tier != "gold" {
		t.Errorf("pointer receiver: got %+v, %v", cfg, err)
	}
}

type parsedBase struct{ X string }

type variantProd struct{ URL string }

type embeddedVariants struct {
	Prod *variantProd `variant:"prod"`
}

type textLevel struct{ v string }

func (l *textLevel) UnmarshalText(b []byte) error { l.v = string(b); return nil }

// Unexported embedded structs: a parse tag is an error, not a panic, and variant sets still load.
func TestUnexportedEmbeddedEdgeCases(t *testing.T) {
	t.Setenv("PARSED_BASE", "x")
	_, err := Load[struct {
		parsedBase `parse:"p"`
	}](Parser("p", func(s string) (parsedBase, error) { return parsedBase{s}, nil }))
	if err == nil || !strings.Contains(err.Error(), "field parsedBase: parse cannot set an unexported embedded struct") {
		t.Errorf("parse: got %v", err)
	}

	// An unexported value type that parses itself cannot be set, so it fails instead of staying zero.
	_, err = Load[struct{ textLevel }](Source(map[string]string{"TEXT_LEVEL": "debug"}))
	if err == nil || !strings.Contains(err.Error(), "field textLevel: unexported embedded type cannot be set") {
		t.Errorf("text type: got %v", err)
	}
	if _, err := Usage[struct{ *textLevel }](); err == nil {
		t.Error("text type pointer: no error from Usage")
	}
	if _, err := Load[struct {
		textLevel `env:"-"`
	}](); err != nil {
		t.Errorf("text type skipped: %v", err)
	}

	t.Setenv("EMBEDDED_VARIANTS", "prod")
	t.Setenv("URL", "u")
	cfg, err := Load[struct{ embeddedVariants }]()
	if err != nil || cfg.Prod == nil || cfg.Prod.URL != "u" {
		t.Errorf("variant: got %+v, %v", cfg, err)
	}
}

// Built-in number errors hide the input but keep *strconv.NumError and its cause in the chain.
func TestNumErrorStaysInChain(t *testing.T) {
	t.Setenv("N", "99999")
	_, err := Load[struct{ N int8 }]()
	var ne *strconv.NumError
	if err == nil || !errors.As(err, &ne) || !errors.Is(err, strconv.ErrRange) ||
		!strings.Contains(err.Error(), "N: strconv.ParseInt: value out of range") || strings.Contains(err.Error(), "99999") {
		t.Errorf("got %v", err)
	}
}

// Unsigned ints load up to their size and refuse a minus sign.
func TestUints(t *testing.T) {
	cfg, err := Load[struct{ U uint8 }](Source(map[string]string{"U": "255"}))
	if err != nil || cfg.U != 255 {
		t.Errorf("got %+v, %v", cfg, err)
	}
	// Parsed at the field's size: 256 must fail, not wrap to 0 in a uint8.
	if _, err := Load[struct{ U uint8 }](Source(map[string]string{"U": "256"})); err == nil ||
		!strings.Contains(err.Error(), "U: strconv.ParseUint: value out of range") {
		t.Errorf("too big: got %v", err)
	}
	if _, err := Load[struct{ U uint }](Source(map[string]string{"U": "-1"})); err == nil ||
		!strings.Contains(err.Error(), "U: strconv.ParseUint: invalid syntax") {
		t.Errorf("negative: got %v", err)
	}
}

// Any name in the real environment beats every name in the .env file, whatever the name order.
func TestRealEnvBeatsDotenvForFallbackNames(t *testing.T) {
	path := writeFile(t, "PORT=1111\nHOST=file-host\n")
	t.Setenv("HTTP_PORT", "2222") // second name, but in the real environment
	cfg, err := Load[struct {
		Port int    `env:"PORT,HTTP_PORT"`
		Host string `env:"HOST,HOSTNAME"` // only in the file: the file still fills the gap
	}](Dotenv(path))
	if err != nil || cfg.Port != 2222 || cfg.Host != "file-host" {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

// A prefix written with a trailing underscore reads the same names.
func TestPrefixTrailingUnderscore(t *testing.T) {
	t.Setenv("APP_DB_HOST", "h")
	t.Setenv("APP_DB_PORT", "9000")
	cfg, err := Load[struct {
		DB dbConfig `prefix:"DB_"`
	}](Prefix("APP_"))
	if err != nil || cfg.DB.Host != "h" || cfg.DB.Port != 9000 {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

// []byte holds the text as is.
func TestByteSlice(t *testing.T) {
	t.Setenv("KEY", "123")
	t.Setenv("KEYS", "a=s3cret,b=456")
	t.Setenv("ADDR", "10.0.0.1") // net.IP is a []byte with UnmarshalText: it still parses as an IP
	cfg, err := Load[struct {
		Key  []byte
		Keys map[string][]byte
		Addr net.IP
	}]()
	if err != nil || string(cfg.Key) != "123" || string(cfg.Keys["a"]) != "s3cret" || string(cfg.Keys["b"]) != "456" ||
		!cfg.Addr.Equal(net.ParseIP("10.0.0.1")) {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

type csv []string

func (c *csv) UnmarshalText(b []byte) error { *c = strings.Split(string(b), "|"); return nil }

// Collections inside collections are rejected, even when unset.
// A repeated map key is an error, not a silent overwrite; keys compare after parsing (01 is 1).
func TestMapRepeatedKey(t *testing.T) {
	_, err := Load[struct{ M map[string]int }](Source(map[string]string{"M": "free=10,pro=100,free=20"}))
	if err == nil || !strings.Contains(err.Error(), "M: map entry 3 repeats an earlier key") || strings.Contains(err.Error(), "free") {
		t.Errorf("got %v", err)
	}
	if _, err := Load[struct{ M map[int]int }](Source(map[string]string{"M": "1=1,01=2"})); err == nil || !strings.Contains(err.Error(), "map entry 2 repeats an earlier key") {
		t.Errorf("parsed keys: got %v", err)
	}
	for _, raw := range []string{"=10,pro=100", "pro=100, = 10"} {
		if _, err := Load[struct{ M map[string]int }](Source(map[string]string{"M": raw})); err == nil || !strings.Contains(err.Error(), "has an empty key") {
			t.Errorf("empty key %q: got %v", raw, err)
		}
	}
	if c, err := Load[struct{ M map[string]int }](Source(map[string]string{"M": "Free=1,free=2"})); err != nil || len(c.M) != 2 {
		t.Errorf("case differs: got %v, %v", c.M, err)
	}
}

// A bad value inside a pointer or a map is reported with where it is, never what it is.
func TestBadValueErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		load func() error
		want string
	}{
		{"pointer", func() error {
			_, err := Load[struct{ N *int }](Source(map[string]string{"N": "x"}))
			return err
		}, "envision: N: strconv.ParseInt: invalid syntax"},
		{"empty map item", func() error {
			_, err := Load[struct{ M map[string]int }](Source(map[string]string{"M": "a=1,,b=2"}))
			return err
		}, "envision: M: empty item at position 2"},
		{"bad map key", func() error {
			_, err := Load[struct{ M map[int]string }](Source(map[string]string{"M": "x=1"}))
			return err
		}, "envision: M: key of map entry 1: strconv.ParseInt: invalid syntax"},
	} {
		if err := tc.load(); err == nil || err.Error() != tc.want {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestMustLoadPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(error).Error(), "HOST is not set") {
			t.Errorf("got panic %v", r)
		}
	}()
	MustLoad[struct{ Host string }](Source(map[string]string{}))
}

type (
	selfSlice []selfSlice
	selfMap   map[string]selfMap
)

func TestNestedCollectionsRejected(t *testing.T) {
	_, err := Load[struct {
		A [][]string
		B map[string][]int
		C []map[string]int
		D *[]*[]string
		E selfSlice // a type that holds itself must fail, not recurse until the stack overflows
		F selfMap
	}]()
	for _, f := range []string{"A", "B", "C", "D", "E", "F"} {
		if err == nil || !strings.Contains(err.Error(), "field "+f+": unsupported type") {
			t.Errorf("field %s: got %v", f, err)
		}
	}

	// A slice type that parses itself is a single value, so it may sit inside a collection.
	t.Setenv("GROUPS", "a|b,c")
	cfg, err := Load[struct{ Groups []csv }]()
	if err != nil || len(cfg.Groups) != 2 || len(cfg.Groups[0]) != 2 {
		t.Errorf("self-parsing slice: got %+v, %v", cfg, err)
	}
}

// An empty sep is a setup error, even when unset.
// oneof on a map would compare the whole "k=v,..." text, so it is an error even when unset.
func TestOneofOnMap(t *testing.T) {
	_, err := Load[struct {
		M *map[string]string `oneof:"a=1"`
	}]()
	if err == nil || !strings.Contains(err.Error(), "field M: oneof does not work on a map") {
		t.Errorf("got %v", err)
	}
}

// A parser splits a slice its own way, so oneof would check the wrong items.
func TestOneofParsedSlice(t *testing.T) {
	semi := Parser("semi", func(s string) ([]string, error) { return strings.Split(s, ";"), nil })
	_, err := Load[struct {
		Tags []string `parse:"semi" oneof:"a,b"`
	}](semi, Source(map[string]string{"TAGS": "a;b"}))
	if err == nil || !strings.Contains(err.Error(), "field Tags: oneof does not work with parse on a slice") {
		t.Errorf("got %v", err)
	}
}

// An empty oneof would reject every value, so it is an error even when unset.
func TestEmptyOneof(t *testing.T) {
	_, err := Load[struct {
		M string `oneof:" , "`
	}]()
	if err == nil || !strings.Contains(err.Error(), "field M: oneof lists no values") {
		t.Errorf("got %v", err)
	}
}

// A stray comma in a variant tag adds no empty name.
func TestVariantStrayComma(t *testing.T) {
	type mode struct {
		Prod *prodConfig `variant:"prod,"`
	}
	_, err := Load[struct {
		Mode mode
	}](Source(map[string]string{"MODE": "dev"}))
	if err == nil || !strings.HasSuffix(err.Error(), "value matches no variant of prod") {
		t.Errorf("got %v", err)
	}
}

// A variant tag whose names are all empty can never be chosen, so it is an error. Usage labels
// variants with the cleaned names, not the raw tag.
func TestVariantNames(t *testing.T) {
	type noNames struct {
		Prod *prodConfig `variant:"prod"`
		Dev  *prodConfig `variant:" , "`
	}
	if _, err := Load[struct{ Mode noNames }](Source(map[string]string{"MODE": "prod"})); err == nil || !strings.Contains(err.Error(), "Dev: variant has no names") {
		t.Errorf("no names: got %v", err)
	}
	type messy struct {
		Prod *struct{ N int } `variant:" prod, production,"`
	}
	vars, err := Usage[struct{ Mode messy }]()
	if err != nil || vars[len(vars)-1].Variant != "MODE=prod,production" {
		t.Errorf("label: got %+v, %v", vars, err)
	}
}

// The exported cases accept an empty word instead of panicking.
func TestCaseEmptyWord(t *testing.T) {
	if got := PascalCase([]string{"a", ""}); got != "A" {
		t.Errorf("PascalCase: got %q", got)
	}
	if got := CamelCase([]string{"", "b"}); got != "b" {
		t.Errorf("CamelCase: got %q", got)
	}
}

// Validate runs on each item of a slice and each key and value of a map, as on a field.
func TestValidateItems(t *testing.T) {
	type cfg struct {
		Ps *[]positive          `default:"1"`
		Ks map[positive]int     `default:"1=1"`
		Vs map[string]positive  `default:"a=1"`
		Pv map[string]*positive `default:"a=1"`
	}
	if _, err := Load[cfg](Source(nil)); err != nil {
		t.Fatalf("valid: %v", err)
	}
	_, err := Load[cfg](Source(map[string]string{"PS": "1,-5", "KS": "-1=1", "VS": "a=-1", "PV": "a=-1"}))
	for _, want := range []string{"PS: item 2: must be positive", "KS: map key: must be positive", "VS: map value: must be positive", "PV: map value: must be positive"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

type lowered string

func (s *lowered) Validate() error { *s = lowered(strings.ToLower(string(*s))); return nil }

type checkedList []positive

func (checkedList) Validate() error { return errors.New("list check") }

// A pointer-receiver Validate changes slice items and map values alike, and items are checked
// before the whole list, so the exact error is the one reported.
func TestValidateItemsOrderAndChanges(t *testing.T) {
	c, err := Load[struct {
		S []lowered
		M map[string]lowered
	}](Source(map[string]string{"S": "GOLD", "M": "a=GOLD"}))
	if err != nil || c.S[0] != "gold" || c.M["a"] != "gold" {
		t.Errorf("changes: got %+v, %v", c, err)
	}
	// Writing back must not add entries: a NaN key never matches itself.
	n, err := Load[struct{ M map[float64]string }](Source(map[string]string{"M": "NaN=a"}))
	if err != nil || len(n.M) != 1 {
		t.Errorf("NaN key: got %v, %v", n.M, err)
	}
	// A nil map from a Parser stays nil, not an empty map.
	none := Parser("none", func(string) (map[string]positive, error) { return nil, nil })
	z, err := Load[struct {
		M map[string]positive `parse:"none"`
	}](Source(map[string]string{"M": "x"}), none)
	if err != nil || z.M != nil {
		t.Errorf("nil map: got %#v, %v", z.M, err)
	}
	_, err = Load[struct{ L checkedList }](Source(map[string]string{"L": "1,-5"}))
	if err == nil || !strings.Contains(err.Error(), "L: item 2: must be positive") || strings.Contains(err.Error(), "list check") {
		t.Errorf("order: got %v", err)
	}
}

// A variable two fields read the same way is listed once; entries that differ both stay.
func TestUsageSharedVariable(t *testing.T) {
	type cfg struct {
		DB     struct{ Host string } `prefix:"DB"`
		DBHost string
		Port   int    `env:"PORT" default:"1"`
		Port2  string `env:"PORT"`
	}
	vars, err := Usage[cfg]()
	var names []string
	for _, v := range vars {
		names = append(names, v.Names[0])
	}
	if err != nil || !slices.Equal(names, []string{"DB_HOST", "PORT", "PORT"}) {
		t.Errorf("got %v, %v", names, err)
	}

	// Shared by two variants: one entry naming both. Also read outside any variant: always needed.
	type s3 struct{ Bucket string }
	type gcs struct{ Bucket, Project string }
	type storage struct {
		S3  *s3  `variant:"s3"`
		GCS *gcs `variant:"gcs"`
	}
	got := func(vars []Var) (out []string) {
		for _, v := range vars {
			out = append(out, v.Names[0]+"["+v.Variant+"]")
		}
		return out
	}
	vars, err = Usage[struct{ Storage storage }]()
	if want := []string{"STORAGE[]", "BUCKET[STORAGE=s3 or STORAGE=gcs]", "PROJECT[STORAGE=gcs]"}; err != nil || !slices.Equal(got(vars), want) {
		t.Errorf("variants: got %v, %v; want %v", got(vars), err, want)
	}
	// Two sets of the same type: each label names its own selecting variable.
	vars, err = Usage[struct {
		Primary storage
		Backup  storage `prefix:"BACKUP"`
	}]()
	if want := []string{"PRIMARY[]", "BUCKET[PRIMARY=s3 or PRIMARY=gcs]", "PROJECT[PRIMARY=gcs]",
		"BACKUP[]", "BACKUP_BUCKET[BACKUP=s3 or BACKUP=gcs]", "BACKUP_PROJECT[BACKUP=gcs]"}; err != nil || !slices.Equal(got(vars), want) {
		t.Errorf("two sets: got %v, %v; want %v", got(vars), err, want)
	}
	vars, err = Usage[struct {
		Storage storage
		Bucket  string
	}]()
	if want := []string{"STORAGE[]", "BUCKET[]", "PROJECT[STORAGE=gcs]"}; err != nil || !slices.Equal(got(vars), want) {
		t.Errorf("outside: got %v, %v; want %v", got(vars), err, want)
	}
}

// Usage reports a bad default as Load would when the variable is unset.
func TestUsageBadDefaults(t *testing.T) {
	type mode struct {
		A *struct{} `variant:"a"`
	}
	type cfg struct {
		Workers int      `default:"many"`
		Mode    string   `oneof:"dev,prod" default:"test"`
		P       positive `default:"-1"`
		M       mode     `default:"nope"`
		OK      int      `default:"1"`
	}
	vars, err := Usage[cfg]()
	for _, want := range []string{
		"WORKERS (default): strconv.ParseInt: invalid syntax",
		"MODE (default): value is not one of dev,prod",
		"P (default): must be positive",
		"M (default): value matches no variant of a",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if _, loadErr := Load[cfg](Source(nil)); err == nil || loadErr == nil || err.Error() != loadErr.Error() {
		t.Errorf("Usage and Load disagree:\n%v\n%v", err, loadErr)
	}
	if vars != nil {
		t.Errorf("vars on error: got %v", vars)
	}
	// An empty selector default gets Load's words too.
	type empty struct {
		M mode `default:""`
	}
	_, err = Usage[empty]()
	if _, loadErr := Load[empty](Source(nil)); err == nil || loadErr == nil || err.Error() != loadErr.Error() {
		t.Errorf("empty default: Usage and Load disagree:\n%v\n%v", err, loadErr)
	}
}

func TestEmptySep(t *testing.T) {
	_, err := Load[struct {
		H []string `sep:""`
	}]()
	if err == nil || !strings.Contains(err.Error(), "field H: sep must not be empty") {
		t.Errorf("got %v", err)
	}
}

type checkedMode struct {
	Prod *prodConfig `variant:"prod"`
}

func (checkedMode) Validate() error { return errors.New("mode check failed") }

// An empty list item, a .env line without "=", and Validate on a variant set are errors.
func TestSmallRules(t *testing.T) {
	t.Setenv("V", "a,,b")
	if _, err := Load[struct{ V []string }](); err == nil || !strings.Contains(err.Error(), "V: empty item at position 2") {
		t.Errorf("empty item: got %v", err)
	}

	if _, err := readDotenv(writeFile(t, "GOOD=1\nBROKEN\n")); err == nil || !strings.Contains(err.Error(), ":2: missing '='") {
		t.Errorf("dotenv without '=': got %v", err)
	}

	t.Setenv("MODE", "prod")
	t.Setenv("URL", "u")
	if _, err := Load[struct {
		Mode checkedMode `env:"MODE"`
	}](); err == nil || !strings.Contains(err.Error(), "MODE: mode check failed") {
		t.Errorf("variant set Validate: got %v", err)
	}
}

// Spaces around oneof values are ignored, as in env and variant tags.
func TestOneofSpaces(t *testing.T) {
	type cfg struct {
		Mode string `oneof:"dev, prod"`
	}
	if _, err := Load[cfg](Source(map[string]string{"MODE": "prod"})); err != nil {
		t.Errorf("got %v", err)
	}
}

// oneof checks each item of a slice.
func TestOneofSlice(t *testing.T) {
	type cfg struct {
		Roles *[]string `oneof:"admin,user"`
	}
	t.Setenv("ROLES", "admin, user")
	c, err := Load[cfg]()
	if err != nil || c.Roles == nil || len(*c.Roles) != 2 {
		t.Errorf("valid: got %+v, %v", c, err)
	}
	t.Setenv("ROLES", "admin,root")
	if _, err := Load[cfg](); err == nil || !strings.Contains(err.Error(), "ROLES: item 2 is not one of admin,user") {
		t.Errorf("invalid: got %v", err)
	}
}

// A comment right after "=" leaves the value empty, "export" may be followed
// by a tab, and keys with spaces or no name are errors instead of being silently unmatched.
func TestDotenvEmptyValueCommentsAndKeys(t *testing.T) {
	got, err := readDotenv(writeFile(t, "API_KEY=   # set me\nB= #\nC=#literal\nexport\tD=tab-export\nexport=plain-key\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"API_KEY": "", "B": "", "C": "#literal", "D": "tab-export", "export": "plain-key"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	for _, bad := range []string{"MY KEY=1", "=x", "TAB\tKEY=1", `"QUOTED"=1`, "'SINGLE'=1"} {
		if _, err := readDotenv(writeFile(t, "OK=1\n"+bad+"\n")); err == nil || !strings.Contains(err.Error(), ":2: invalid key") {
			t.Errorf("%q: got %v", bad, err)
		}
	}
}

// ${NAME} would be expanded by other .env readers, so it is an error unless single-quoted.
func TestDotenvExpansion(t *testing.T) {
	for _, bad := range []string{"URL=postgres://${USER}@h", `URL="${USER}"`} {
		if _, err := readDotenv(writeFile(t, "OK=1\n"+bad+"\n")); err == nil || !strings.Contains(err.Error(), ":2: ${...} is not expanded") || strings.Contains(err.Error(), "USER") {
			t.Errorf("%q: got %v", bad, err)
		}
	}
	// \n in double quotes would become a newline in other readers.
	for _, bad := range []string{`KEY="SECRET\nb"`, `KEY="SECRET\"cd"`} {
		if _, err := readDotenv(writeFile(t, "OK=1\n"+bad+"\n")); err == nil || !strings.Contains(err.Error(), ":2: escapes are not supported") || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: got %v", bad, err)
		}
	}
	got, err := readDotenv(writeFile(t, "A='${USER}'\nB=$USER\nC=x # ${USER}\n"+`D='a\nb'`+"\n"+`E=C:\data`+"\n"))
	want := map[string]string{"A": "${USER}", "B": "$USER", "C": "x", "D": `a\nb`, "E": `C:\data`}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

// A lowercase name gets a lowercase suffix, so it reads as one name.
func TestFileTagLowercase(t *testing.T) {
	type cfg struct {
		Password string `env:"db_password" file:"true"`
	}
	c, err := Load[cfg](Source(map[string]string{"db_password_file": writeFile(t, "s3cret\n")}))
	if err != nil || c.Password != "s3cret" {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestFileTag(t *testing.T) {
	type cfg struct {
		Password string  `env:"DB_PASSWORD" file:"true"`
		Token    *string `file:"true"`
		Plain    string  `default:"x"` // no file tag: PLAIN_FILE is ignored
	}
	secret := writeFile(t, "s3cret\n")
	t.Setenv("DB_PASSWORD_FILE", secret)
	t.Setenv("PLAIN_FILE", secret)
	c, err := Load[cfg]()
	if err != nil || c.Password != "s3cret" || c.Token != nil || c.Plain != "x" {
		t.Fatalf("got %+v, %v", c, err)
	}

	t.Setenv("DB_PASSWORD", "direct") // the plain name wins over NAME_FILE
	if c, _ := Load[cfg](); c.Password != "direct" {
		t.Fatalf("plain name should win, got %q", c.Password)
	}

	// With a prefix and RenameAll the FILE suffix is renamed with the rest of the name.
	type renamed struct {
		Key string `file:"true"`
	}
	t.Setenv("app-key-file", secret)
	if c, err := Load[renamed](Prefix("APP"), RenameAll(KebabCase)); err != nil || c.Key != "s3cret" {
		t.Fatalf("renamed: %+v, %v", c, err)
	}

	// A .env file can point to the secret too.
	type dot struct {
		Key string `env:"DOT_KEY" file:"true"`
	}
	if c, err := Load[dot](Dotenv(writeFile(t, "DOT_KEY_FILE="+secret+"\n"))); err != nil || c.Key != "s3cret" {
		t.Fatalf("dotenv: %+v, %v", c, err)
	}
}

func TestFileTagErrors(t *testing.T) {
	type cfg struct {
		Password string `env:"DB_PASSWORD" file:"true"`
	}
	_, err := Load[cfg]()
	if err == nil || !strings.Contains(err.Error(), "DB_PASSWORD or DB_PASSWORD_FILE is not set") {
		t.Fatalf("missing: %v", err)
	}

	path := filepath.Join(t.TempDir(), "secret-path-name")
	t.Setenv("DB_PASSWORD_FILE", path)
	_, err = Load[cfg]()
	if err == nil || !strings.Contains(err.Error(), "DB_PASSWORD_FILE: cannot read file: ") || strings.Contains(err.Error(), "secret-path-name") {
		t.Fatalf("unreadable: %v", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("os error should stay in the chain: %v", err)
	}

	t.Setenv("DB_PASSWORD_FILE", "")
	if _, err = Load[cfg](); err == nil || err.Error() != "envision: DB_PASSWORD_FILE is empty, unset it or give a file path" {
		t.Fatalf("empty path: %v", err)
	}

	t.Setenv("DB_PASSWORD_FILE", writeFile(t, "\n")) // an empty secret is still empty
	if _, err = Load[cfg](); err == nil || err.Error() != "envision: DB_PASSWORD_FILE is empty" {
		t.Fatalf("empty file: %v", err)
	}
}

func TestSource(t *testing.T) {
	type cfg struct {
		Host string
		Port int `default:"80"`
		Mode string
	}
	t.Setenv("HOST", "from-process") // ignored: Source replaces the process environment
	c, err := Load[cfg](
		Source(map[string]string{"HOST": "from-map"}),
		Dotenv(writeFile(t, "HOST=from-file\nMODE=dev\n")),
	)
	if err != nil || c.Host != "from-map" || c.Port != 80 || c.Mode != "dev" {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func TestEmptyValues(t *testing.T) {
	type cfg struct {
		Host    string
		Port    int
		Note    string   `default:""`
		Name    string   `default:"n"`
		Comment *string  // optional: empty is a value
		Tags    []string `default:"a"`
		Opt     *string  `default:"o"`
		Empty   []string `default:""`
	}
	t.Setenv("HOST", "")
	t.Setenv("PORT", "")
	t.Setenv("NOTE", "")
	t.Setenv("NAME", "")
	t.Setenv("COMMENT", "")
	t.Setenv("TAGS", "")
	t.Setenv("OPT", "")
	t.Setenv("EMPTY", "")
	_, err := Load[cfg]()
	if err == nil {
		t.Fatal("want errors")
	}
	// A non-empty default means empty is a mistake (HOST=${HOST} with HOST unset), as without one.
	want := "envision: HOST is empty\nenvision: PORT is empty\n" +
		"envision: NAME is empty, unset it to use the default\n" +
		"envision: TAGS is empty, unset it to use the default\n" +
		"envision: OPT is empty, unset it to use the default"
	if err.Error() != want {
		t.Fatalf("got\n%v\nwant\n%v", err, want)
	}

	t.Setenv("HOST", "h")
	t.Setenv("PORT", "1")
	os.Unsetenv("NAME") // t.Setenv above restores them after the test
	os.Unsetenv("TAGS")
	os.Unsetenv("OPT")
	c, err := Load[cfg]()
	if err != nil || c.Note != "" || c.Name != "n" || c.Comment == nil || *c.Comment != "" || len(c.Tags) != 1 || c.Opt == nil || *c.Opt != "o" || len(c.Empty) != 0 {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func TestEmptyNotParsed(t *testing.T) {
	type cfg struct {
		Port    int           `default:"8080"`
		Timeout time.Duration `default:"5s"`
		Retries *int
		Mode    string `oneof:"dev,prod" default:"dev"`
		Zero    int    `default:""` // a bad default stays a parse error: unsetting would not help
		Level   string `oneof:"low,high" default:""`
	}
	_, err := Load[cfg](Source(map[string]string{"PORT": "", "TIMEOUT": "", "RETRIES": "", "MODE": "", "LEVEL": ""}))
	want := "envision: PORT is empty, unset it to use the default\n" +
		"envision: TIMEOUT is empty, unset it to use the default\n" +
		"envision: RETRIES is empty, unset it to leave it nil\n" +
		"envision: MODE is empty, unset it to use the default\n" +
		"envision: ZERO (default): strconv.ParseInt: invalid syntax\n" +
		"envision: LEVEL: value is not one of low,high"
	if err == nil || err.Error() != want {
		t.Fatalf("got\n%v\nwant\n%v", err, want)
	}
	if !errors.Is(err, strconv.ErrSyntax) {
		t.Fatal("the parse error must stay in the chain")
	}
}

type usageValidated struct{ N int }

func (usageValidated) Validate() error { return errors.New("must not run") }

func TestUsage(t *testing.T) {
	type db struct {
		Host string
		Port int `default:"5432"`
	}
	type s3 struct {
		Bucket string
	}
	type local struct {
		Dir string `default:"./data"`
	}
	type storage struct {
		S3    *s3    `variant:"s3" prefix:"S3"`
		Skip  string `env:"-"` // skipped: Usage must not shift the next variant's label onto it
		Local *local `variant:"local,disk"`
	}
	type cfg struct {
		DB       db      `prefix:"DB"`
		Password string  `env:"PASSWORD,PASS" file:"true"`
		Token    *string `env:"TOKEN,API_TOKEN"`
		Storage  storage `default:"local"`
		V        usageValidated
	}
	t.Setenv("APP_DB_HOST", "set") // never read
	vars, err := Usage[cfg](Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Var{
		{Names: []string{"APP_DB_HOST"}, Type: "string", Required: true},
		{Names: []string{"APP_DB_PORT"}, Type: "int", Default: "5432", HasDefault: true},
		{Names: []string{"APP_PASSWORD", "APP_PASSWORD_FILE", "APP_PASS", "APP_PASS_FILE"}, Type: "string", Required: true},
		{Names: []string{"APP_TOKEN", "APP_API_TOKEN"}, Type: "*string"},
		{Names: []string{"APP_STORAGE"}, Type: "one of s3, local, disk", Default: "local", HasDefault: true},
		{Names: []string{"APP_S3_BUCKET"}, Type: "string", Required: true, Variant: "APP_STORAGE=s3"},
		{Names: []string{"APP_DIR"}, Type: "string", Default: "./data", HasDefault: true, Variant: "APP_STORAGE=local,disk"},
		{Names: []string{"APP_N"}, Type: "int", Required: true},
	}
	if !reflect.DeepEqual(vars, want) {
		t.Fatalf("got\n%+v\nwant\n%+v", vars, want)
	}

	type bad struct {
		C chan int
	}
	if _, err := Usage[bad](); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("setup mistake: %v", err)
	}
	if _, err := Usage[int](); err == nil || err.Error() != "envision: needs a struct type, got int" {
		t.Fatalf("non-struct: %v", err)
	}
}

// Errors list names in the order they are tried, and a variant selector set to empty is "empty".
func TestLookupMessages(t *testing.T) {
	type pw struct {
		Password string `env:"A,B" file:"true"`
	}
	if _, err := Load[pw](); err == nil || err.Error() != "envision: A or A_FILE or B or B_FILE is not set" {
		t.Fatalf("not set: %v", err)
	}
	type s3 struct {
		Bucket string `default:"b"`
	}
	type storage struct {
		S3 *s3 `variant:"s3"`
	}
	type cfg struct{ Storage storage }
	t.Setenv("STORAGE", "")
	if _, err := Load[cfg](); err == nil || err.Error() != "envision: STORAGE is empty" {
		t.Fatalf("empty selector: %v", err)
	}
}

// The README's variant walkthrough, claim by claim.
type docLocal struct {
	Dir  string `default:"./data"`
	Sync bool   `default:"true"`
}
type docS3 struct {
	Bucket string
	Region string `default:"eu-north-1"`
	Key    string `noprefix:"true" default:"k"`
}
type docStorage struct {
	Local *docLocal `variant:"local,disk"`
	S3    *docS3    `variant:"s3" prefix:"S3"`
	Off   *struct{} `variant:""` // an empty tag uses the field name
}

func (s docStorage) Validate() error {
	if s.S3 != nil && strings.HasPrefix(s.S3.Bucket, "tmp-") {
		return errors.New("S3_BUCKET must not be a temporary bucket")
	}
	return nil
}

type docRetry struct {
	Backoff struct {
		Exp   *struct{ N int }     `variant:"exp"`
		Fixed *struct{ Every int } `variant:"fixed" prefix:"FIXED"`
	} `default:"exp"`
}

func TestVariantDocs(t *testing.T) {
	type cfg struct {
		Storage docStorage `default:"local"`
	}
	load := func(env map[string]string) (cfg, string) {
		c, err := Load[cfg](Source(env))
		if err != nil {
			return c, err.Error()
		}
		return c, ""
	}
	if c, err := load(nil); err != "" || c.Storage.Local.Dir != "./data" || !c.Storage.Local.Sync || c.Storage.S3 != nil {
		t.Errorf("default: %+v %s", c, err)
	}
	if c, err := load(map[string]string{"STORAGE": "S3", "S3_BUCKET": "uploads"}); err != "" || c.Storage.S3.Region != "eu-north-1" || c.Storage.Local != nil {
		t.Errorf("s3: %+v %s", c, err)
	}
	if c, err := load(map[string]string{"STORAGE": "off"}); err != "" || c.Storage.Off == nil {
		t.Errorf("off: %+v %s", c, err)
	}
	for env, want := range map[string]string{
		"s3":  "envision: S3_BUCKET is not set",
		"nfs": "envision: STORAGE: value matches no variant of local, disk, s3, Off",
		"":    "envision: STORAGE is empty, unset it to use the default",
	} {
		if _, err := load(map[string]string{"STORAGE": env}); err != want {
			t.Errorf("STORAGE=%q: got %q, want %q", env, err, want)
		}
	}
	if _, err := load(map[string]string{"STORAGE": "s3", "S3_BUCKET": "tmp-1"}); err != "envision: STORAGE: S3_BUCKET must not be a temporary bucket" {
		t.Errorf("set Validate: %s", err)
	}
	if _, err := Load[docStorage](); err == nil || !strings.Contains(err.Error(), "must be a field") {
		t.Errorf("loading a variant set directly: %v", err)
	}

	// Names: outer prefix, then the holding field's prefix tag (not on the selector), then the variant's.
	type named struct {
		Storage docStorage `env:"MODE" prefix:"STORE"`
	}
	vars, err := Usage[named](Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range vars {
		got = append(got, v.Names[0])
	}
	if want := []string{"APP_MODE", "APP_STORE_DIR", "APP_STORE_SYNC", "APP_STORE_S3_BUCKET", "APP_STORE_S3_REGION", "KEY"}; !slices.Equal(got, want) {
		t.Errorf("names: got %v, want %v", got, want)
	}

	// A variant holding a variant set of its own.
	type nested struct {
		Mode struct {
			Retry *docRetry `variant:"retry"`
		} `default:"retry"`
	}
	n, err := Load[nested](Source(map[string]string{"BACKOFF": "fixed", "FIXED_EVERY": "5"}))
	if err != nil || n.Mode.Retry.Backoff.Fixed == nil || n.Mode.Retry.Backoff.Fixed.Every != 5 {
		t.Errorf("nested: %+v %v", n, err)
	}
	nv, err := Usage[nested]()
	if err != nil || nv[len(nv)-1].Names[0] != "FIXED_EVERY" || nv[len(nv)-1].Variant != "MODE=retry > BACKOFF=fixed" {
		t.Errorf("nested usage: %+v %v", nv, err)
	}

	// Setup mistakes inside a set fail whichever variant is chosen.
	type plainField struct {
		Store struct {
			Local   *docLocal     `variant:"local"`
			Timeout time.Duration `default:"5s"`
		} `default:"local"`
	}
	if _, err := Load[plainField](); err == nil || !strings.Contains(err.Error(), ".Timeout: a variant set only holds variant fields") {
		t.Errorf("plain field in set: %v", err)
	}
	type duplicate struct {
		Store struct {
			S3  *docS3    `variant:"s3"`
			GCS *docLocal `variant:"S3"` // matching ignores case, so this collides
		} `default:"s3"`
	}
	if _, err := Load[duplicate](); err == nil || !strings.Contains(err.Error(), `variant name "S3" is used twice`) {
		t.Errorf("duplicate name: %v", err)
	}
	type unexported struct {
		Store struct {
			local *docLocal `variant:"local"` // reflect cannot set it: an error, not a panic
		} `default:"local"`
	}
	if _, err := Load[unexported](); err == nil || !strings.Contains(err.Error(), ".local: variant field must be exported") {
		t.Errorf("unexported variant: %v", err)
	}
	type skipped struct {
		Store struct {
			Local *docLocal `variant:"local"`
			note  string    // unexported and env:"-" fields are skipped, as everywhere else
			Extra string    `env:"-"`
		} `default:"local"`
	}
	if c, err := Load[skipped](); err != nil || c.Store.Local == nil {
		t.Errorf("skipped fields: %+v %v", c, err)
	}
	type embedded struct {
		Store struct {
			docLocal        // embedded, even unexported, loads elsewhere: here it would not, so it is an error
			S3       *docS3 `variant:"s3"`
		} `default:"s3"`
	}
	if _, err := Load[embedded](); err == nil || !strings.Contains(err.Error(), ".docLocal: a variant set only holds variant fields") {
		t.Errorf("embedded struct in set: %v", err)
	}
}

// file and noprefix only take "true"; any other value would silently do nothing.
func TestTrueOnlyTags(t *testing.T) {
	_, err := Load[struct {
		Pw   *string `file:"True"`
		Host string  `noprefix:"yes" default:"h"`
	}](Source(map[string]string{"PW_FILE": "/etc/hosts"}))
	for _, want := range []string{
		`field Pw: tag "file" must be "true" or left out`,
		`field Host: tag "noprefix" must be "true" or left out`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

// Only spaces in a required slice or map is as empty as "", since it splits into no items.
func TestBlankCollectionIsEmpty(t *testing.T) {
	_, err := Load[struct {
		Hosts  []string
		Limits map[string]int
		Name   string
	}](Source(map[string]string{"HOSTS": "  ", "LIMITS": " ", "NAME": " "}))
	want := "envision: HOSTS is empty\nenvision: LIMITS is empty"
	if err == nil || err.Error() != want {
		t.Fatalf("got\n%v\nwant\n%v", err, want)
	}
}

func TestParserRegisteredTwice(t *testing.T) {
	p := func(string) (int, error) { return 1, nil }
	_, err := Load[struct{}](Parser("n", p), Parser("n", p))
	if err == nil || !strings.Contains(err.Error(), `parser "n" is registered twice`) {
		t.Fatalf("got %v", err)
	}
}

// A nil option, as left by one added only sometimes, is skipped instead of panicking.
func TestNilOption(t *testing.T) {
	var extra Option
	cfg, err := Load[struct{ X string }](Source(map[string]string{"X": "x"}), extra)
	if err != nil || cfg.X != "x" {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

// A repeated option would silently replace the first, and an empty Dotenv path would load no file.
func TestOptionMistakes(t *testing.T) {
	env := map[string]string{"X": "x"}
	for _, tc := range []struct {
		opts []Option
		want string
	}{
		{[]Option{Prefix("A"), Prefix("B")}, "option Prefix is given twice"},
		{[]Option{Dotenv("a.env"), Dotenv("b.env")}, "option Dotenv is given twice"},
		{[]Option{Source(env), Source(env)}, "option Source is given twice"},
		{[]Option{RenameAll(KebabCase), RenameAll(SnakeCase)}, "option RenameAll is given twice"},
		{[]Option{Dotenv("")}, "Dotenv path is empty"},
		{[]Option{RenameAll(nil)}, "RenameAll case is nil"},
		{[]Option{Parser[int]("n", nil)}, `parser "n" is nil`},
	} {
		// Only the option error: a field loaded with the wrong option would add noise such as "B_X is not set".
		if _, err := Load[struct{ X string }](tc.opts...); err == nil || !strings.Contains(err.Error(), tc.want) ||
			strings.Contains(err.Error(), "not set") {
			t.Errorf("want only %q, got %v", tc.want, err)
		}
		if _, err := Usage[struct{ X string }](tc.opts...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Usage: want %q, got %v", tc.want, err)
		}
	}
}

// A map with nothing to validate is not copied, so a Parser's own map is the one loaded.
func TestParserMapKept(t *testing.T) {
	shared := map[string]int{"a": 1}
	c, err := Load[struct {
		M map[string]int `parse:"m"`
	}](Source(map[string]string{"M": "x"}), Parser("m", func(string) (map[string]int, error) { return shared, nil }))
	if err != nil || reflect.ValueOf(c.M).UnsafePointer() != reflect.ValueOf(shared).UnsafePointer() {
		t.Fatalf("got a copy, %v", err)
	}
}

// A parse tag skips the type check, so a **T field can load; Validate on T must still run.
func TestParserPointerPointerValidates(t *testing.T) {
	p := Parser("p", func(s string) (*positive, error) { n, err := strconv.Atoi(s); v := positive(n); return &v, err })
	_, err := Load[struct {
		P **positive `parse:"p"`
	}](Source(map[string]string{"P": "-1"}), p)
	if err == nil || !strings.Contains(err.Error(), "P: must be positive") {
		t.Errorf("got %v", err)
	}
	// Map items too: hasValidate must look through every pointer, as validate does.
	v := positive(-1)
	pv := &v
	_, err = Load[struct {
		M map[string]**positive `parse:"m"`
	}](Source(map[string]string{"M": "x"}), Parser("m", func(string) (map[string]**positive, error) {
		return map[string]**positive{"a": &pv}, nil
	}))
	if err == nil || !strings.Contains(err.Error(), "M: map value: must be positive") {
		t.Errorf("map: got %v", err)
	}
}

// Two fields reading one unset variable give one error, not two.
func TestSharedVariableReportedOnce(t *testing.T) {
	type a struct{ LogLevel string }
	type b struct{ LogLevel string }
	_, err := Load[struct {
		A a
		B b
	}](Source(map[string]string{}))
	if err == nil || strings.Count(err.Error(), "LOG_LEVEL is not set") != 1 {
		t.Errorf("got %v", err)
	}
}

type hostCheck struct{ Host string }

func (h hostCheck) Validate() error {
	if h.Host == "localhost" {
		return errors.New("host must not be localhost")
	}
	return nil
}

// Two structs of one type failing Validate are two problems: the prefix keeps them apart.
func TestStructValidateNamesPrefix(t *testing.T) {
	_, err := Load[struct {
		Primary hostCheck `prefix:"PRIMARY"`
		Backup  hostCheck `prefix:"BACKUP"`
	}](Prefix("APP"), Source(map[string]string{"APP_PRIMARY_HOST": "localhost", "APP_BACKUP_HOST": "localhost"}))
	for _, want := range []string{"envision.hostCheck (prefix APP_PRIMARY): host must", "envision.hostCheck (prefix APP_BACKUP): host must"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

// An unexported field with an envision tag fails instead of silently staying empty; one without
// tags is still skipped.
func TestUnexportedTaggedField(t *testing.T) {
	type cfg struct {
		//lint:ignore U1000 checks that a tagged unexported field is an error
		dbURL string `env:"DB_URL"`
		//lint:ignore U1000 checks that an untagged unexported field is skipped
		cache string
	}
	_, err := Load[cfg](Source(map[string]string{"DB_URL": "postgres://x"}))
	if err == nil || err.Error() != "envision: field envision.cfg.dbURL: unexported field cannot be set, export it or drop its tags" {
		t.Errorf("got %v", err)
	}

	// In a variant set too, where loadVariant checks the fields, not loadStruct.
	type storage struct {
		Local *prodConfig `variant:"local"`
		//lint:ignore U1000 checks that a tagged unexported field in a variant set is an error
		region string `env:"REGION"`
	}
	_, err = Load[struct {
		Storage storage `default:"local"`
	}](Source(map[string]string{"REGION": "eu"}))
	if err == nil || err.Error() != "envision: field envision.storage.region: unexported field cannot be set, export it or drop its tags" {
		t.Errorf("variant set: got %v", err)
	}
}

// Setup errors name the struct type, so a field name used in two nested structs says which one.
func TestSetupErrorNamesType(t *testing.T) {
	type db struct {
		Hosts []string `sep:""`
	}
	type cache struct {
		Hosts []string `sep:""`
	}
	type cfg struct {
		DB    db    `prefix:"DB"`
		Cache cache `prefix:"CACHE"`
	}
	_, err := Load[cfg](Source(map[string]string{}))
	want := "envision: field envision.db.Hosts: sep must not be empty\nenvision: field envision.cache.Hosts: sep must not be empty"
	if err == nil || err.Error() != want {
		t.Errorf("got %v", err)
	}

	// Unnamed struct types are named by the field holding them, so they stay apart too.
	type unnamed struct {
		DB struct {
			Hosts []string `sep:""`
		}
		Cache struct {
			Hosts []string `sep:""`
			X     int      `default:"1"`
		}
	}
	_, err = Load[unnamed](Source(map[string]string{}))
	want = "envision: field envision.unnamed.DB.Hosts: sep must not be empty\nenvision: field envision.unnamed.Cache.Hosts: sep must not be empty"
	if err == nil || err.Error() != want {
		t.Errorf("unnamed: got %v", err)
	}

	// An unnamed variant set is named by its field too, so its fields read main.C.Storage.Disk.
	type plain struct {
		Storage struct {
			Local   *prodConfig `variant:"local"`
			Timeout int
		} `default:"local"`
	}
	_, err = Load[plain](Source(map[string]string{}))
	if err == nil || err.Error() != "envision: field envision.plain.Storage.Timeout: a variant set only holds variant fields, move shared settings next to it" {
		t.Errorf("unnamed variant set field: got %v", err)
	}
	type twice struct {
		Storage struct {
			Local *prodConfig `variant:"local"`
			Disk  *prodConfig `variant:"local"`
		} `default:"local"`
	}
	_, err = Load[twice](Source(map[string]string{}))
	if err == nil || err.Error() != `envision: field envision.twice.Storage.Disk: variant name "local" is used twice` {
		t.Errorf("unnamed variant set: got %v", err)
	}
}
