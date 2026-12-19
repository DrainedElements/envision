// Package envision loads configuration from environment variables and .env files into Go
// structs, using struct tags. Every problem is reported at once, and error messages never
// include values, so secrets stay out of logs. The README has the full guide:
// https://github.com/DrainedElements/envision
//
//	type Config struct {
//		Port    int           `env:"PORT,HTTP_PORT" default:"8080"`
//		Hosts   []string      `sep:";"`
//		DB      DBConfig      `prefix:"DB"`
//		Mode    string        `oneof:"dev,prod" default:"dev"`
//		Timeout time.Duration `default:"5s"`
//		Token   *string       // optional: nil when unset
//	}
//
//	cfg, err := envision.Load[Config](envision.Prefix("APP"), envision.Dotenv(".env"))
//
// [MustLoad] does the same but panics on error. The options are [Prefix], [Dotenv],
// [Source], [RenameAll] and [Parser]. [Usage] lists every variable a struct reads, for help
// text or a .env.example file.
//
// # Tags
//
//	env      variable names, comma separated; later names are fallbacks. "-" skips the field.
//	default  value used when no variable is set. Parsed and validated like a real value.
//	sep      separator for slices and maps (default ",").
//	prefix   on a nested struct, variant set or variant: prefix added to every variable inside it.
//	noprefix "true" ignores all outer prefixes for this field.
//	oneof    comma separated list of allowed values, matched exactly (case matters). On a
//	         slice, each item is checked. Not on a map, a variant set or a slice with parse.
//	parse    name of a function registered with [Parser]; it parses the value instead.
//	variant  on a pointer-to-struct field: names that select it (see Variants).
//	file     "true" also accepts NAME_FILE, a path to a file holding the value (see Values).
//
// # Names
//
// A field without an env tag uses its name in SCREAMING_SNAKE_CASE: DatabaseURL reads
// DATABASE_URL. Acronyms stay whole: OAuthToken reads OAUTH_TOKEN, IPv6Addr reads IPV6_ADDR.
// [Prefix] puts a prefix in front of every name, and [RenameAll] writes every whole name in
// another case: with RenameAll(KebabCase), Prefix("APP") and DatabaseURL the name is
// app-database-url.
//
// # Values
//
// A field without a default must be set and not empty, unless it is a pointer, which stays
// nil when unset; default:"" allows an empty value. A file:"true" field can instead read its
// value from the file NAME_FILE names, as Docker and Kubernetes secrets are delivered; the
// plain name wins, and trailing newlines are dropped. Values from the environment are used as
// is, not trimmed: a string keeps a trailing newline, and " 8080" is not a valid int.
//
// Bools read what [strconv.ParseBool] accepts: 1, t, T, TRUE, true, True and the same forms
// of false. Slices read "a,b,c", maps read "k1=v1,k2=v2", time.Duration reads "5s", and
// []byte holds the text as is. Types implementing [encoding.TextUnmarshaler] parse themselves, and
// [Parser] registers functions for anything else. Any field or struct with a Validate()
// error method (see [Validator]) is checked after loading, and so is each item of a slice or
// map.
//
// # Variants
//
// A struct whose fields carry variant tags is a choice between those fields; each field is a
// pointer to a struct. The field holding it reads one variable (env and default work as
// usual), and only the matching variant is loaded; the others stay nil. Matching ignores case,
// and an unknown value is an error. A variant's variables get the holding field's prefix tag
// and then the variant field's own. A Validate method on the set runs after the chosen variant
// loaded. The README has a full walkthrough.
//
//	type Mode struct {
//		Prod *ProdConfig `variant:"production,prod"`
//		Dev  *DevConfig  `variant:"development,dev" prefix:"DEV"`
//	}
//	type Config struct {
//		Mode Mode `env:"MODE" default:"dev"` // MODE=prod loads Prod, Dev stays nil
//	}
//
// # Dotenv files
//
// [Dotenv] reads KEY=value lines, with "export", quotes and " #" comments. ${NAME} is not
// expanded, so outside single quotes it is an error, and so is a backslash inside double
// quotes, as escapes are not read either. Real environment variables always win over the
// file, for fallback names too.
//
// # Errors
//
// [Load] reports every problem at once, joined with [errors.Join]; a mistake in the options is
// reported alone, before any variable is read. Messages name the variable but never include
// its value, since it may be a secret; a bad slice or map item is named by its position,
// counted from 1. Errors from UnmarshalText methods and [Parser]
// functions are shown only as "invalid <type>"; the original stays in the chain, so
// [errors.As] still finds it:
//
//	var parseErr *time.ParseError
//	if errors.As(err, &parseErr) { ... }
package envision

import (
	"encoding"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unsafe"
)

// Validator is implemented by fields, slice and map items, or structs that check themselves
// after loading.
type Validator interface {
	Validate() error
}

// Option configures [Load] and [Usage]. Each option may be given once; [Parser] once per name.
// A nil Option is skipped.
type Option func(*loader)

// once reports an option given a second time, as the later one would silently replace the first.
func (l *loader) once(name string) {
	if l.given == nil {
		l.given = map[string]bool{}
	}
	if l.given[name] {
		l.errs = append(l.errs, fmt.Errorf("envision: option %s is given twice", name))
	}
	l.given[name] = true
}

// Prefix is put in front of every variable name, joined with "_". A trailing "_" in p is
// ignored, so Prefix("APP_") reads APP_PORT, not APP__PORT.
func Prefix(p string) Option { return func(l *loader) { l.once("Prefix"); l.prefix = p } }

// Dotenv reads a .env file. Real environment variables win over its values. An empty path
// is an error, and so is a missing file for [Load]; [Usage] does not read the file.
func Dotenv(path string) Option {
	return func(l *loader) {
		l.once("Dotenv")
		if path == "" {
			// Dotenv(os.Getenv("ENV_FILE")) with ENV_FILE unset would otherwise load no file, silently.
			l.errs = append(l.errs, errors.New("envision: Dotenv path is empty"))
		}
		l.dotenv = path
	}
}

// Source reads variables from env instead of the process environment, for example in tests.
// A [Dotenv] file still fills in names that env lacks.
func Source(env map[string]string) Option {
	return func(l *loader) {
		l.once("Source")
		l.getenv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	}
}

// RenameAll writes every variable name in the given case. A nil case is an error.
func RenameAll(c Case) Option {
	return func(l *loader) {
		l.once("RenameAll")
		if c == nil {
			// RenameAll(cases[style]) with an unknown style would otherwise keep the default names, silently.
			l.errs = append(l.errs, errors.New("envision: RenameAll case is nil"))
		}
		l.rename = c
	}
}

// Case joins the words of a variable name: Prefix("APP") with the field DatabaseURL gives
// [APP DATABASE URL]. Words keep the case they had: derived names are upper case, names from
// an env tag stay as written (env:"MyTag" gives [My Tag]). Use a case such as [KebabCase], or
// write your own.
type Case func(words []string) string

// joinWords applies word to each word and joins them with sep.
func joinWords(words []string, sep string, word func(string) string) string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = word(w)
	}
	return strings.Join(out, sep)
}

func title(w string) string {
	if w == "" {
		return w
	}
	r := []rune(strings.ToLower(w))
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// The cases for [RenameAll] are functions, not variables, so no code can change them for
// everyone.

// SnakeCase writes [APP DATABASE URL] as app_database_url.
func SnakeCase(words []string) string { return joinWords(words, "_", strings.ToLower) }

// ScreamingSnakeCase writes [APP DATABASE URL] as APP_DATABASE_URL, the names envision derives by default.
func ScreamingSnakeCase(words []string) string { return joinWords(words, "_", strings.ToUpper) }

// KebabCase writes [APP DATABASE URL] as app-database-url.
func KebabCase(words []string) string { return joinWords(words, "-", strings.ToLower) }

// ScreamingKebabCase writes [APP DATABASE URL] as APP-DATABASE-URL.
func ScreamingKebabCase(words []string) string { return joinWords(words, "-", strings.ToUpper) }

// LowerCase writes [APP DATABASE URL] as appdatabaseurl.
func LowerCase(words []string) string { return joinWords(words, "", strings.ToLower) }

// UpperCase writes [APP DATABASE URL] as APPDATABASEURL.
func UpperCase(words []string) string { return joinWords(words, "", strings.ToUpper) }

// PascalCase writes [APP DATABASE URL] as AppDatabaseUrl.
func PascalCase(words []string) string { return joinWords(words, "", title) }

// CamelCase writes [APP DATABASE URL] as appDatabaseUrl.
func CamelCase(words []string) string {
	s := PascalCase(words)
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// Parser registers fn under name, for fields tagged parse:"name". The field's type must be
// T or *T. Registering a name twice is an error. Use it for types you do not own or formats
// the defaults do not read:
//
//	envision.Parser("seconds", func(s string) (time.Duration, error) {
//		n, err := strconv.Atoi(s)
//		if err != nil {
//			return 0, errors.New("want whole seconds") // no input: callers may unwrap and log it
//		}
//		return time.Duration(n) * time.Second, nil
//	})
func Parser[T any](name string, fn func(string) (T, error)) Option {
	return func(l *loader) {
		if l.parsers == nil {
			l.parsers = map[string]parser{}
		}
		if _, dup := l.parsers[name]; dup {
			// The later one would silently win.
			l.errs = append(l.errs, fmt.Errorf("envision: parser %q is registered twice", name))
		}
		l.parsers[name] = parser{typ: reflect.TypeFor[T](), fn: func(s string) (reflect.Value, error) {
			t, err := fn(s)
			return reflect.ValueOf(&t).Elem(), err
		}}
	}
}

type parser struct {
	typ reflect.Type
	fn  func(string) (reflect.Value, error)
}

// set parses raw into v, wrapping the result in a pointer when v is *T.
func (p parser) set(v reflect.Value, raw string) error {
	x, err := p.fn(raw)
	if err != nil {
		return quiet{"invalid " + p.typ.String(), err}
	}
	if v.Type() != p.typ {
		ptr := reflect.New(p.typ)
		ptr.Elem().Set(x)
		x = ptr
	}
	v.Set(x)
	return nil
}

type loader struct {
	getenv  func(string) (string, bool)
	vars    *[]Var // set by Usage: record variables instead of loading them
	variant string // Usage: the variant being listed
	prefix  string
	rename  Case
	parsers map[string]parser
	dotenv  string
	file    map[string]string
	errs    []error
	given   map[string]bool // options already applied, by name
	sets    []reflect.Type  // variant sets being loaded, outermost first
}

// Load fills a T from the environment and returns it. T must be a struct; its fields are
// read as the package doc describes (tags, names, values, variants).
//
// A field without a default must be set and not empty, unless it is a pointer. Load returns
// every problem at once, joined with errors.Join, and the zero T if there is any; messages
// never include values. A mistake in the options is reported alone, before any variable is
// read. With [Dotenv], real environment variables win over the file.
func Load[T any](opts ...Option) (T, error) {
	var t, zero T
	l := newLoader(opts)
	if err := errors.Join(l.errs...); err != nil {
		return zero, err
	}
	if l.dotenv != "" {
		f, err := readDotenv(l.dotenv)
		if err != nil {
			return zero, err
		}
		l.file = f
	}
	if err := l.run(reflect.ValueOf(&t).Elem()); err != nil {
		return zero, err
	}
	return t, nil
}

// newLoader applies opts. A wrong option leaves errors in l.errs; callers stop there, as
// loading with the option that won would add a "not set" error for every field.
func newLoader(opts []Option) *loader {
	l := &loader{getenv: os.LookupEnv}
	for _, o := range opts {
		if o != nil { // an option added only sometimes: var o Option; if local { o = Dotenv(".env") }
			o(l)
		}
	}
	return l
}

func (l *loader) run(v reflect.Value) error {
	if v.Kind() != reflect.Struct {
		return fmt.Errorf("envision: needs a struct type, got %s", v.Type())
	}
	if isVariantSet(v.Type()) {
		return fmt.Errorf("envision: variant set %s must be a field, it needs a variable to select with", v.Type())
	}
	l.loadStruct(v, l.prefix)
	return errors.Join(l.errs...)
}

// Var describes one variable a struct reads, as listed by [Usage].
type Var struct {
	Names      []string // the names tried, in order; NAME_FILE names hold a path to read
	Type       string   // the Go type of the field; for a variant selector, "one of" its values
	Default    string   // the default value, if HasDefault
	HasDefault bool
	Required   bool // no default and not a pointer
	// Variant is set inside a variant: the variable and the names that select it, such as
	// "STORAGE=s3", "MODE=retry > BACKOFF=fixed" when nested, "STORAGE=s3 or STORAGE=gcs" when
	// several variants need the variable; else "".
	Variant string
}

// Usage lists every variable a T reads, without reading any, for help text or a .env.example
// file. It accepts the same options as [Load] but never reads the [Dotenv] file. Variables of
// every variant are listed, marked with the variant that needs them. Mistakes in the struct,
// bad defaults included, are returned as errors, as Load would report them.
func Usage[T any](opts ...Option) ([]Var, error) {
	var t T
	vars := []Var{}
	l := newLoader(opts)
	if err := errors.Join(l.errs...); err != nil {
		return nil, err
	}
	l.vars = &vars
	if err := l.run(reflect.ValueOf(&t).Elem()); err != nil {
		return nil, err
	}
	return vars, nil
}

// MustLoad is Load that panics on error.
func MustLoad[T any](opts ...Option) T {
	t, err := Load[T](opts...)
	if err != nil {
		panic(err)
	}
	return t
}

var textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()

func (l *loader) loadStruct(v reflect.Value, prefix string) {
	before := len(l.errs)
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		// Embedded structs load even when their type is unexported, as with encoding/json.
		embedded := f.Anonymous && f.Type.Kind() == reflect.Struct && !reflect.PointerTo(f.Type).Implements(textUnmarshaler)
		// A *Struct would be looked up as one variable and silently stay nil, so it is an error below.
		// Embedded, it is not skipped even when its type is unexported, or its fields would never load.
		structPtr := f.Type.Kind() == reflect.Pointer && f.Type.Elem().Kind() == reflect.Struct && !f.Type.Implements(textUnmarshaler)
		if (!f.IsExported() && !embedded && !(f.Anonymous && structPtr)) || f.Tag.Get("env") == "-" {
			continue
		}
		if l.notTrue(f, "noprefix", "file") {
			continue
		}
		pre := prefix
		if f.Tag.Get("noprefix") == "true" {
			pre = ""
		}
		fv := v.Field(i)
		if _, custom := f.Tag.Lookup("parse"); custom {
			if !f.IsExported() {
				// Only its fields can be set, never the struct as a whole: v.Set would panic.
				l.errs = append(l.errs, fmt.Errorf("envision: field %s: parse cannot set an unexported embedded struct, export its type or drop the tag", f.Name))
				continue
			}
			l.loadField(f, fv, pre) // a custom parser handles any type, structs included
			continue
		}
		if f.Type.Kind() == reflect.Struct && isVariantSet(f.Type) {
			l.loadVariant(f, fv, pre)
			continue
		}
		if f.Type.Kind() == reflect.Struct && !reflect.PointerTo(f.Type).Implements(textUnmarshaler) {
			if !l.noEffect(f, "a nested struct, use prefix", "env", "default", "oneof", "sep", "file") {
				l.loadStruct(fv, join(pre, f.Tag.Get("prefix")))
			}
			continue
		}
		if structPtr {
			hint := ""
			if f.IsExported() { // parse cannot set an unexported embedded field, so no hint there
				hint = "; to read it from one variable, add a parse tag"
			}
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: nested struct must be a value, not a pointer (%s)%s", f.Name, f.Type, hint))
			continue
		}
		l.loadField(f, fv, pre)
	}
	// Only validate a struct whose own fields loaded, so its Validate never sees half-filled data.
	if len(l.errs) == before && l.vars == nil {
		if err := validate(v); err != nil {
			l.errs = append(l.errs, fmt.Errorf("envision: %s: %w", t, err))
		}
	}
}

// noEffect reports each of tags set on f, as it would do nothing on what; it returns true if any was.
func (l *loader) noEffect(f reflect.StructField, what string, tags ...string) bool {
	found := false
	for _, tag := range tags {
		if _, ok := f.Tag.Lookup(tag); ok {
			found = true
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: tag %q has no effect on %s", f.Name, tag, what))
		}
	}
	return found
}

// notTrue reports each of tags set on f to anything but "true", as it would silently do nothing;
// it returns true if any was.
func (l *loader) notTrue(f reflect.StructField, tags ...string) bool {
	found := false
	for _, tag := range tags {
		if v, ok := f.Tag.Lookup(tag); ok && v != "true" {
			found = true
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: tag %q must be \"true\" or left out", f.Name, tag))
		}
	}
	return found
}

// keys returns the variable names of f, in order, and for a file:"true" field the matching
// NAME_FILE names, which hold a path to read the value from.
func (l *loader) keys(f reflect.StructField, prefix string) (keys, fileKeys []string) {
	// Empty names (env:"X,") are skipped, so a stray comma cannot make the field read the bare prefix.
	var names []string
	for _, n := range strings.Split(f.Tag.Get("env"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		names = []string{screamingSnake(f.Name)}
	}
	name := func(k string) string {
		if l.rename != nil {
			return l.rename(splitWords(k))
		}
		return k
	}
	for _, n := range names {
		keys = append(keys, name(join(prefix, n)))
		if f.Tag.Get("file") == "true" {
			suffix := "FILE"
			if strings.ToLower(n) == n { // env:"db_password" reads db_password_file
				suffix = "file"
			}
			fileKeys = append(fileKeys, name(join(join(prefix, n), suffix)))
		}
	}
	return keys, fileKeys
}

// lookupField finds the raw value of f from its variable names, then its default.
// ok is false when neither exists; err is set when a NAME_FILE file cannot be read.
func (l *loader) lookupField(f reflect.StructField, keys, fileKeys []string) (key, raw string, ok bool, err error) {
	// Every name in the real environment before any name in the .env file, so a variable set on
	// the machine always beats the file, whatever the order of fallback names.
	for _, get := range []func(string) (string, bool){l.getenv, func(k string) (string, bool) { v, ok := l.file[k]; return v, ok }} {
		for i, k := range keys {
			if raw, ok = get(k); ok {
				return k, raw, true, nil
			}
			if fileKeys == nil {
				continue
			}
			if path, ok := get(fileKeys[i]); ok {
				b, err := os.ReadFile(path)
				if err != nil {
					// The path is the variable's value, so it stays out of the message; the reason does not hold it.
					msg := "cannot read file"
					if pe, ok := errors.AsType[*fs.PathError](err); ok {
						msg += ": " + pe.Err.Error()
					}
					return fileKeys[i], "", true, quiet{msg, err}
				}
				return fileKeys[i], strings.TrimRight(string(b), "\r\n"), true, nil
			}
		}
	}
	if def, ok := f.Tag.Lookup("default"); ok {
		return keys[0] + " (default)", def, true, nil
	}
	return "", "", false, nil
}

// describe records f for Usage; typ is what to show as its type.
func (l *loader) describe(f reflect.StructField, prefix, typ string, pointer bool) {
	def, hasDef := f.Tag.Lookup("default")
	v := Var{
		Names:      tried(l.keys(f, prefix)),
		Type:       typ,
		Default:    def,
		HasDefault: hasDef,
		Required:   !hasDef && !pointer,
		Variant:    l.variant,
	}
	// Two fields can read one variable (a shared LOG_LEVEL, or BUCKET in two variants). List it
	// once, so a .env written from the list repeats no key. Entries that differ in more than the
	// variant both stay: a conflict (two types), or variants that each give their own default.
	for i, o := range *l.vars {
		if o.Variant = v.Variant; !reflect.DeepEqual(o, v) { // o is a copy: compare all but the variant
			continue
		}
		switch p := &(*l.vars)[i].Variant; {
		case *p == "" || v.Variant == "":
			*p = "" // needed outside any variant, so always
		case !slices.Contains(strings.Split(*p, " or "), v.Variant):
			*p += " or " + v.Variant
		}
		return
	}
	*l.vars = append(*l.vars, v)
}

// tried lists names in the order lookupField tries them: each name, then its NAME_FILE.
func tried(keys, fileKeys []string) []string {
	if fileKeys == nil {
		return keys
	}
	var names []string
	for i := range keys {
		names = append(names, keys[i], fileKeys[i])
	}
	return names
}

// lookup finds the value of f and reports a missing, empty or unreadable one. ok is true only
// when there is a value to load; an unset pointer field is not an error.
func (l *loader) lookup(f reflect.StructField, v reflect.Value, prefix string) (key, raw string, ok bool) {
	keys, fileKeys := l.keys(f, prefix)
	key, raw, found, err := l.lookupField(f, keys, fileKeys)
	_, hasDefault := f.Tag.Lookup("default")
	_, parsed := f.Tag.Lookup("parse")
	// "  " would split into an empty list, so for a slice or map it is as empty as "".
	empty := raw == "" || !parsed && (isList(v.Type()) || isMap(v.Type())) && strings.TrimSpace(raw) == ""
	switch {
	case err != nil:
		l.errs = append(l.errs, fmt.Errorf("envision: %s: %w", key, err))
	case !found:
		if v.Kind() != reflect.Pointer {
			l.errs = append(l.errs, fmt.Errorf("envision: %s is not set", strings.Join(tried(keys, fileKeys), " or ")))
		}
	case empty && v.Kind() != reflect.Pointer && !hasDefault:
		// Set but empty (DB_HOST=) is almost always a deployment mistake; default:"" allows it.
		l.errs = append(l.errs, fmt.Errorf("envision: %s is empty", key))
	default:
		return key, raw, true
	}
	return "", "", false
}

func (l *loader) loadField(f reflect.StructField, v reflect.Value, prefix string) {
	// Check the parse tag before lookup, so a misconfigured field fails even when unset.
	var p *parser
	if name, ok := f.Tag.Lookup("parse"); ok {
		pp, found := l.parsers[name]
		switch {
		case !found:
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: no parser %q, register it with envision.Parser", f.Name, name))
			return
		case pp.typ != v.Type() && (v.Kind() != reflect.Pointer || pp.typ != v.Type().Elem()):
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: parser %q returns %s, field is %s", f.Name, name, pp.typ, v.Type()))
			return
		}
		p = &pp
	} else if !supported(v.Type()) {
		l.errs = append(l.errs, fmt.Errorf("envision: field %s: unsupported type %s", f.Name, v.Type()))
		return
	}
	if l.noEffect(f, "a plain field, use env", "prefix") {
		return
	}
	// A parser splits the value itself, and only slices and maps are split.
	if (p != nil || !isList(v.Type()) && !isMap(v.Type())) && l.noEffect(f, "a field that is not split", "sep") {
		return
	}
	sep := ","
	if s, ok := f.Tag.Lookup("sep"); ok {
		if s == "" {
			// strings.Split with "" cuts after every character.
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: sep must not be empty", f.Name))
			return
		}
		sep = s
	}
	if oneof, ok := f.Tag.Lookup("oneof"); ok {
		switch {
		case strings.Trim(oneof, ", \t") == "":
			// It would reject every value.
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: oneof lists no values", f.Name))
			return
		case p == nil && isMap(v.Type()):
			// It would compare the whole "k=v,..." text, which no allowed value can match.
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: oneof does not work on a map", f.Name))
			return
		case p != nil && isList(v.Type()):
			// Items would be split with sep, not the way the parser splits them.
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: oneof does not work with parse on a slice", f.Name))
			return
		}
	}

	var key, raw string
	if l.vars != nil {
		l.describe(f, prefix, v.Type().String(), v.Kind() == reflect.Pointer)
		def, ok := f.Tag.Lookup("default")
		if !ok {
			return
		}
		// A bad default is a mistake in the struct: check it as Load would, on a throwaway value.
		keys, _ := l.keys(f, prefix)
		key, raw, v = keys[0]+" (default)", def, reflect.New(v.Type()).Elem()
	} else {
		var ok bool
		if key, raw, ok = l.lookup(f, v, prefix); !ok {
			return
		}
	}

	if oneof, ok := f.Tag.Lookup("oneof"); ok {
		allowed := strings.Split(oneof, ",")
		for i := range allowed {
			allowed[i] = strings.TrimSpace(allowed[i]) // "dev, prod" means dev or prod, as env and variant names do
		}
		if isList(v.Type()) {
			items, _ := splitList(raw, sep) // a bad list is reported by setValue below
			for i, item := range items {
				if !slices.Contains(allowed, item) {
					l.errs = append(l.errs, fmt.Errorf("envision: %s: item %d is not one of %s", key, i+1, oneof))
					return
				}
			}
		} else if !slices.Contains(allowed, raw) {
			l.errs = append(l.errs, fmt.Errorf("envision: %s: value is not one of %s", key, oneof))
			return
		}
	}
	var err error
	if p != nil {
		err = p.set(v, raw)
	} else {
		err = setValue(v, raw, sep)
	}
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("envision: %s: %w", key, err))
		return
	}
	// Items first, so a Validate on the whole slice or map never sees an invalid item.
	if err := validateItems(v); err != nil {
		l.errs = append(l.errs, fmt.Errorf("envision: %s: %w", key, err))
	} else if err := validate(v); err != nil {
		l.errs = append(l.errs, fmt.Errorf("envision: %s: %w", key, err))
	}
}

// validateItems runs Validate on each item of a slice and each key and value of a map, so
// []Port is checked like Port.
func validateItems(v reflect.Value) error {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	switch {
	case isList(v.Type()):
		for i := range v.Len() {
			if err := validate(v.Index(i)); err != nil {
				return fmt.Errorf("item %d: %w", i+1, err)
			}
		}
	case isMap(v.Type()):
		if v.IsNil() || !hasValidate(v.Type().Key()) && !hasValidate(v.Type().Elem()) {
			return nil // nothing to check; the map, maybe a Parser's own, stays as it is
		}
		// No index or key in errors: map order is random, and keys are values.
		// Checked values go into a new map, keeping what a pointer-receiver Validate changed, as
		// for slice items. Writing into the map being read could add entries (a NaN key never
		// matches itself).
		checked := reflect.MakeMapWithSize(v.Type(), v.Len())
		for k, x := range v.Seq2() {
			if err := validate(addressable(k)); err != nil {
				return fmt.Errorf("map key: %w", err)
			}
			c := addressable(x)
			if err := validate(c); err != nil {
				return fmt.Errorf("map value: %w", err)
			}
			checked.SetMapIndex(k, c)
		}
		v.Set(checked)
	}
	return nil
}

var validatorType = reflect.TypeFor[Validator]()

// hasValidate reports whether validate can find a Validate method on a value of type t.
func hasValidate(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return reflect.PointerTo(t).Implements(validatorType)
}

// addressable copies x, as map entries are not addressable and validate needs that.
func addressable(x reflect.Value) reflect.Value {
	c := reflect.New(x.Type()).Elem()
	c.Set(x)
	return c
}

func isVariantSet(t reflect.Type) bool {
	for i := range t.NumField() {
		if _, ok := t.Field(i).Tag.Lookup("variant"); ok {
			return true
		}
	}
	return false
}

// loadVariant reads the selecting variable for f and loads only the matching variant field of v.
func (l *loader) loadVariant(f reflect.StructField, v reflect.Value, prefix string) {
	if l.noEffect(f, "a variant set", "oneof", "sep") {
		return
	}
	outer := prefix
	prefix = join(prefix, f.Tag.Get("prefix"))
	t := v.Type()
	// A variant holding its own set again would make Usage, which walks every variant, never end.
	if slices.Contains(l.sets, t) {
		keys, _ := l.keys(f, outer)
		l.errs = append(l.errs, fmt.Errorf("envision: %s: variant set %s contains itself", keys[0], t))
		return
	}
	l.sets = append(l.sets, t)
	defer func() { l.sets = l.sets[:len(l.sets)-1] }()
	var options []string
	var fields []int                       // fields[i] is the variant field options[i] selects
	labels := make([]string, t.NumField()) // labels[i]: the names that select field i, for Usage
	// Check every variant field before reading the selector, so a bad one fails even when it is
	// unset, and whichever value is chosen.
	for i := range t.NumField() {
		vf := t.Field(i)
		names, isVariant := vf.Tag.Lookup("variant")
		// Skipped as everywhere else; an embedded struct is not, since elsewhere it would load.
		if !isVariant && ((!vf.IsExported() && !vf.Anonymous) || vf.Tag.Get("env") == "-") {
			continue
		}
		if !isVariant {
			// It would never be loaded: only the chosen variant is.
			l.errs = append(l.errs, fmt.Errorf("envision: %s.%s: a variant set only holds variant fields, move shared settings next to it", t, vf.Name))
			return
		}
		if !vf.IsExported() {
			// reflect cannot set it, so loading it would panic.
			l.errs = append(l.errs, fmt.Errorf("envision: %s.%s: variant field must be exported", t, vf.Name))
			return
		}
		if vf.Type.Kind() != reflect.Pointer || vf.Type.Elem().Kind() != reflect.Struct {
			l.errs = append(l.errs, fmt.Errorf("envision: %s.%s: variant field must be a pointer to a struct", t, vf.Name))
			return
		}
		if l.noEffect(vf, "a variant field", "env", "default", "oneof", "sep", "file", "parse", "noprefix") {
			return
		}
		if names == "" {
			names = vf.Name
		}
		var own []string
		for _, n := range strings.Split(names, ",") {
			if n = strings.TrimSpace(n); n == "" {
				continue // a stray comma, as in env tags; no value could select it
			}
			own = append(own, n)
			if slices.ContainsFunc(options, func(o string) bool { return strings.EqualFold(o, n) }) {
				// The first match wins, so a second variant with this name could never be chosen.
				l.errs = append(l.errs, fmt.Errorf("envision: %s: variant name %q is used twice", t, n))
				return
			}
			options = append(options, n)
			fields = append(fields, i)
		}
		if own == nil {
			// variant:" , " leaves no name, so no value could ever select it.
			l.errs = append(l.errs, fmt.Errorf("envision: %s.%s: variant has no names", t, vf.Name))
			return
		}
		labels[i] = strings.Join(own, ",")
	}
	var key, raw, selector string
	check := true // Usage checks only a default
	if l.vars != nil {
		l.describe(f, outer, "one of "+strings.Join(options, ", "), false)
		// A bad default is a mistake in the struct: check it below, with Load's words.
		var def string
		def, check = f.Tag.Lookup("default")
		keys, _ := l.keys(f, outer)
		selector, key, raw = keys[0], keys[0]+" (default)", def
	} else {
		var ok bool
		if key, raw, ok = l.lookup(f, v, outer); !ok {
			return
		}
	}
	match := -1
	if check {
		if raw == "" { // even with a default: no variant can be named ""
			l.errs = append(l.errs, fmt.Errorf("envision: %s is empty", key))
			return
		}
		if match = slices.IndexFunc(options, func(o string) bool { return strings.EqualFold(o, raw) }); match < 0 {
			l.errs = append(l.errs, fmt.Errorf("envision: %s: value matches no variant of %s", key, strings.Join(options, ", ")))
			return
		}
	}
	if l.vars != nil {
		// Usage lists the variables of every variant, each marked with the variable and the
		// names that select it: two sets with the same names (Primary and Backup) stay apart.
		outerVariant := l.variant
		for i, names := range labels {
			if names == "" {
				continue // not a variant field
			}
			vf := t.Field(i)
			l.variant = selector + "=" + names
			if outerVariant != "" {
				l.variant = outerVariant + " > " + l.variant // a nested variant needs the outer choice too
			}
			l.loadStruct(reflect.New(vf.Type.Elem()).Elem(), join(prefix, vf.Tag.Get("prefix")))
		}
		l.variant = outerVariant
		return
	}
	match = fields[match]
	vf := t.Field(match)
	before := len(l.errs)
	p := reflect.New(vf.Type.Elem())
	l.loadStruct(p.Elem(), join(prefix, vf.Tag.Get("prefix")))
	v.Field(match).Set(p)
	if len(l.errs) == before {
		if err := validate(v); err != nil {
			l.errs = append(l.errs, fmt.Errorf("envision: %s: %w", key, err))
		}
	}
}

func validate(v reflect.Value) error {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	ptr := v.Addr()
	if !v.CanInterface() {
		// An unexported embedded struct: reflect refuses Interface() on it, and its promoted
		// Validate is lost if the parent has its own. Its memory is addressable and of this exact
		// type, so a fresh pointer to it is safe and still lets pointer-receiver Validate mutate it.
		ptr = reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr()))
	}
	if x, ok := ptr.Interface().(Validator); ok {
		return x.Validate()
	}
	return nil
}

var durationType = reflect.TypeFor[time.Duration]()

func setValue(v reflect.Value, raw, sep string) error {
	if v.Kind() == reflect.Pointer {
		p := reflect.New(v.Type().Elem())
		if err := setValue(p.Elem(), raw, sep); err != nil {
			return err
		}
		v.Set(p)
		return nil
	}
	if u, ok := v.Addr().Interface().(encoding.TextUnmarshaler); ok {
		if err := u.UnmarshalText([]byte(raw)); err != nil {
			return quiet{"invalid " + v.Type().String(), err}
		}
		return nil
	}
	if v.Type() == durationType {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return errors.New("invalid duration") // time's error quotes the input
		}
		v.SetInt(int64(d))
		return nil
	}

	switch v.Kind() {
	case reflect.String:
		v.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return plain(err)
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, v.Type().Bits())
		if err != nil {
			return plain(err)
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, v.Type().Bits())
		if err != nil {
			return plain(err)
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(raw, v.Type().Bits())
		if err != nil {
			return plain(err)
		}
		v.SetFloat(n)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			v.SetBytes([]byte(raw)) // []byte holds the text as is, like a key or secret, not a list of numbers
			return nil
		}
		items, err := splitList(raw, sep)
		if err != nil {
			return err
		}
		s := reflect.MakeSlice(v.Type(), len(items), len(items))
		for i, item := range items {
			if err := setValue(s.Index(i), item, sep); err != nil {
				return fmt.Errorf("item %d: %w", i+1, err)
			}
		}
		v.Set(s)
	case reflect.Map:
		items, err := splitList(raw, sep)
		if err != nil {
			return err
		}
		m := reflect.MakeMapWithSize(v.Type(), len(items))
		for i, item := range items {
			ks, vs, ok := strings.Cut(item, "=")
			if !ok {
				return fmt.Errorf("map entry %d has no '='", i+1)
			}
			k := reflect.New(v.Type().Key()).Elem()
			if err := setValue(k, strings.TrimSpace(ks), sep); err != nil {
				return fmt.Errorf("key of map entry %d: %w", i+1, err)
			}
			if m.MapIndex(k).IsValid() {
				// The later value would silently win; no key in the message, as keys are values.
				return fmt.Errorf("map entry %d repeats an earlier key", i+1)
			}
			val := reflect.New(v.Type().Elem()).Elem()
			if err := setValue(val, strings.TrimSpace(vs), sep); err != nil {
				return fmt.Errorf("value of map entry %d: %w", i+1, err)
			}
			m.SetMapIndex(k, val)
		}
		v.Set(m)
	default:
		return fmt.Errorf("unsupported type %s", v.Type())
	}
	return nil
}

// quiet hides an error from parsing code envision does not control: stdlib parsers like
// netip, time and slog quote all or part of the input, which may be a secret. The original
// stays reachable through errors.Unwrap and errors.As for callers who want it.
type quiet struct {
	msg string
	err error
}

func (q quiet) Error() string { return q.msg }
func (q quiet) Unwrap() error { return q.err }

// plain drops the input from strconv errors, so a secret that fails to parse does not reach logs.
// The *strconv.NumError stays in the chain, so errors.As and errors.Is(err, strconv.ErrRange) work.
func plain(err error) error {
	if ne, ok := err.(*strconv.NumError); ok {
		return quiet{"strconv." + ne.Func + ": " + ne.Err.Error(), ne}
	}
	return err
}

// supported mirrors the cases setValue handles, so a bad field type fails even when unset.
func supported(t reflect.Type) bool {
	if t == durationType || reflect.PointerTo(t).Implements(textUnmarshaler) {
		return true
	}
	switch t.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	case reflect.Pointer:
		return supported(t.Elem())
	case reflect.Slice:
		return t.Elem().Kind() == reflect.Uint8 || (supported(t.Elem()) && !isList(t.Elem()) && !isMap(t.Elem()))
	case reflect.Map:
		return supported(t.Key()) && !isList(t.Key()) && !isMap(t.Key()) &&
			supported(t.Elem()) && !isList(t.Elem()) && !isMap(t.Elem())
	}
	return false
}

// isList reports a type parsed by splitting on sep: a slice, except []byte and types with
// UnmarshalText. Inside another collection it would be split with the same separator again
// and never hold more than one item, so supported rejects that.
func isList(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Slice && t.Elem().Kind() != reflect.Uint8 && !reflect.PointerTo(t).Implements(textUnmarshaler)
}

func isMap(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Map && !reflect.PointerTo(t).Implements(textUnmarshaler)
}

// splitList splits on sep and trims items. An empty string is an empty list; an empty item is an error.
func splitList(raw, sep string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	items := strings.Split(raw, sep)
	for i, item := range items {
		items[i] = strings.TrimSpace(item)
		if items[i] == "" {
			return nil, fmt.Errorf("empty item at position %d", i+1)
		}
	}
	return items, nil
}

// join links name parts with one "_". Underscores where they meet are trimmed, so Prefix("APP_")
// (the caarlos0/env habit) reads APP_PORT like Prefix("APP"), not APP__PORT.
func join(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return strings.TrimRight(a, "_") + "_" + strings.TrimLeft(b, "_")
}

// screamingSnake turns DatabaseURL into DATABASE_URL and HTTPPort into HTTP_PORT.
func screamingSnake(s string) string { return ScreamingSnakeCase(splitWords(s)) }

// splitWords splits on anything that is not a letter or digit, and on case changes:
// "APP_DB_DatabaseURL" gives [APP DB Database URL].
func splitWords(s string) []string {
	var words []string
	var cur []rune
	r := []rune(s)
	for i, c := range r {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			if len(cur) > 0 {
				words, cur = append(words, string(cur)), nil
			}
			continue
		}
		// "HTTPPort": the last capital of an acronym starts the next word. Not when that would
		// leave one letter alone ("OAuth", "IPv6", "IDs") or split off a plural "s" ("URLs"),
		// unless it is the word "Is" or "As" followed by another word ("DBIsReady").
		isAs := (c == 'I' || c == 'A') && i+2 < len(r) && r[i+1] == 's' && unicode.IsUpper(r[i+2])
		plural := i+1 < len(r) && r[i+1] == 's' && (i+2 == len(r) || !unicode.IsLower(r[i+2]))
		acronymEnd := len(cur) > 1 && i+1 < len(r) && unicode.IsLower(r[i+1]) && (isAs || !plural)
		if len(cur) > 0 && unicode.IsUpper(c) && (unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1]) || acronymEnd) {
			words, cur = append(words, string(cur)), nil
		}
		cur = append(cur, c)
	}
	if len(cur) > 0 {
		words = append(words, string(cur))
	}
	return words
}
