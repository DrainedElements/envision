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
// [RenameAll] and [Parser].
//
// # Tags
//
//	env      variable names, comma separated; later names are fallbacks. "-" skips the field.
//	default  value used when no variable is set. Parsed and validated like a real value.
//	sep      separator for slices and maps (default ",").
//	prefix   on a nested struct field: prefix added to every variable inside it.
//	noprefix "true" ignores all outer prefixes for this field.
//	oneof    comma separated list of allowed values. On a slice, each item is checked.
//	parse    name of a function registered with [Parser]; it parses the value instead.
//	variant  on a pointer-to-struct field: names that select it (see Variants).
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
// A field without a default must be set, unless it is a pointer, which stays nil when unset.
// Slices read "a,b,c", maps read "k1=v1,k2=v2", time.Duration reads "5s", and []byte holds
// the text as is. Types implementing [encoding.TextUnmarshaler] parse themselves, and
// [Parser] registers functions for anything else. Any field or struct with a Validate()
// error method (see [Validator]) is checked after loading.
//
// # Variants
//
// A struct whose fields carry variant tags is a choice between those fields. The field
// holding it reads one variable (env and default work as usual), and only the matching
// variant is loaded; the others stay nil. Matching ignores case.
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
// [Dotenv] reads KEY=value lines, with "export", quotes and " #" comments. Real environment
// variables always win over the file, for fallback names too.
//
// # Errors
//
// [Load] reports every problem at once, joined with [errors.Join]. Messages name the
// variable but never include its value, since it may be a secret. Errors from UnmarshalText
// methods and [Parser] functions are shown only as "invalid <type>"; the original stays in
// the chain, so [errors.As] still finds it:
//
//	var parseErr *time.ParseError
//	if errors.As(err, &parseErr) { ... }
package envision

import (
	"encoding"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unsafe"
)

// Validator is implemented by fields or structs that check themselves after loading.
type Validator interface {
	Validate() error
}

// Option configures Load.
type Option func(*loader)

// Prefix is put in front of every variable name, joined with "_".
func Prefix(p string) Option { return func(l *loader) { l.prefix = p } }

// Dotenv reads a .env file. Real environment variables win over its values.
func Dotenv(path string) Option { return func(l *loader) { l.dotenv = path } }

// RenameAll writes every variable name in the given case.
func RenameAll(c Case) Option { return func(l *loader) { l.rename = c } }

// Case joins the words of a variable name.
type Case func(words []string) string

func joinCase(sep string, word func(string) string) Case {
	return func(words []string) string {
		out := make([]string, len(words))
		for i, w := range words {
			out[i] = word(w)
		}
		return strings.Join(out, sep)
	}
}

func title(w string) string {
	r := []rune(strings.ToLower(w))
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// Cases for [RenameAll]. Each comment shows Prefix("APP") with the field DatabaseURL.
var (
	SnakeCase          Case = joinCase("_", strings.ToLower) // app_database_url
	ScreamingSnakeCase Case = joinCase("_", strings.ToUpper) // APP_DATABASE_URL
	KebabCase          Case = joinCase("-", strings.ToLower) // app-database-url
	ScreamingKebabCase Case = joinCase("-", strings.ToUpper) // APP-DATABASE-URL
	LowerCase          Case = joinCase("", strings.ToLower)  // appdatabaseurl
	UpperCase          Case = joinCase("", strings.ToUpper)  // APPDATABASEURL
	PascalCase         Case = joinCase("", title)            // AppDatabaseUrl
	CamelCase          Case = camel                          // appDatabaseUrl
)

func camel(words []string) string {
	s := PascalCase(words)
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// Parser registers fn under name, for fields tagged parse:"name". The field's type must be
// T or *T. Use it for types you do not own or formats the defaults do not read:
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
	prefix  string
	rename  Case
	parsers map[string]parser
	dotenv  string
	file    map[string]string
	errs    []error
}

// Load fills a T from the environment and returns it. T must be a struct; its fields are
// read as the package doc describes (tags, names, values, variants).
//
// A field without a default must be set, unless it is a pointer. Load returns every problem
// at once, joined with errors.Join, and the zero T if there is any; messages never include
// values. With [Dotenv], real environment variables win over the file.
func Load[T any](opts ...Option) (T, error) {
	var t, zero T
	l := &loader{}
	for _, o := range opts {
		o(l)
	}
	if l.dotenv != "" {
		f, err := readDotenv(l.dotenv)
		if err != nil {
			return zero, err
		}
		l.file = f
	}
	v := reflect.ValueOf(&t).Elem()
	if v.Kind() != reflect.Struct {
		return zero, fmt.Errorf("envision: Load needs a struct type, got %s", v.Type())
	}
	if isVariantSet(v.Type()) {
		return zero, fmt.Errorf("envision: variant set %s must be a field, it needs a variable to select with", v.Type())
	}
	l.loadStruct(v, l.prefix)
	if err := errors.Join(l.errs...); err != nil {
		return zero, err
	}
	return t, nil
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
		if (!f.IsExported() && !embedded) || f.Tag.Get("env") == "-" {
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
			ignored := false
			for _, tag := range []string{"env", "default", "oneof", "sep"} {
				if _, ok := f.Tag.Lookup(tag); ok {
					ignored = true
					l.errs = append(l.errs, fmt.Errorf("envision: field %s: tag %q has no effect on a nested struct, use prefix", f.Name, tag))
				}
			}
			if !ignored {
				l.loadStruct(fv, join(pre, f.Tag.Get("prefix")))
			}
			continue
		}
		// A *Struct would otherwise be looked up as one variable and silently stay nil.
		if f.Type.Kind() == reflect.Pointer &&
			f.Type.Elem().Kind() == reflect.Struct && !f.Type.Implements(textUnmarshaler) {
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: nested struct must be a value, not a pointer (%s)", f.Name, f.Type))
			continue
		}
		l.loadField(f, fv, pre)
	}
	// Only validate a struct whose own fields loaded, so its Validate never sees half-filled data.
	if len(l.errs) == before {
		if err := validate(v); err != nil {
			l.errs = append(l.errs, fmt.Errorf("envision: %s: %w", t, err))
		}
	}
}

// lookupField finds the raw value of f from its variable names, then its default.
// ok is false when neither exists; keys are the names it tried.
func (l *loader) lookupField(f reflect.StructField, prefix string) (key, raw string, keys []string, ok bool) {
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
	keys = make([]string, len(names))
	for i, n := range names {
		keys[i] = join(prefix, n)
		if l.rename != nil {
			keys[i] = l.rename(splitWords(keys[i]))
		}
	}
	// Every name in the real environment before any name in the .env file, so a variable set on
	// the machine always beats the file, whatever the order of fallback names.
	for _, k := range keys {
		if raw, ok = os.LookupEnv(k); ok {
			return k, raw, keys, true
		}
	}
	for _, k := range keys {
		if raw, ok = l.file[k]; ok {
			return k, raw, keys, true
		}
	}
	if def, ok := f.Tag.Lookup("default"); ok {
		return keys[0] + " (default)", def, keys, true
	}
	return "", "", keys, false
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
	sep := ","
	if s, ok := f.Tag.Lookup("sep"); ok {
		if s == "" {
			// strings.Split with "" cuts after every character.
			l.errs = append(l.errs, fmt.Errorf("envision: field %s: sep must not be empty", f.Name))
			return
		}
		sep = s
	}

	key, raw, keys, ok := l.lookupField(f, prefix)
	if !ok {
		if v.Kind() != reflect.Pointer {
			l.errs = append(l.errs, fmt.Errorf("envision: %s is not set", strings.Join(keys, " or ")))
		}
		return
	}

	if oneof, ok := f.Tag.Lookup("oneof"); ok {
		allowed := strings.Split(oneof, ",")
		if isList(v.Type()) {
			items, _ := splitList(raw, sep) // a bad list is reported by setValue below
			for i, item := range items {
				if !slices.Contains(allowed, item) {
					l.errs = append(l.errs, fmt.Errorf("envision: %s: item %d is not one of %s", key, i, oneof))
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
	if err := validate(v); err != nil {
		l.errs = append(l.errs, fmt.Errorf("envision: %s: %w", key, err))
	}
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
	key, raw, keys, ok := l.lookupField(f, prefix)
	if !ok {
		l.errs = append(l.errs, fmt.Errorf("envision: %s is not set", strings.Join(keys, " or ")))
		return
	}
	prefix = join(prefix, f.Tag.Get("prefix"))
	t := v.Type()
	var options []string
	match := -1
	// Check every variant field before loading, so a bad one fails whichever value is chosen.
	for i := range t.NumField() {
		vf := t.Field(i)
		names, isVariant := vf.Tag.Lookup("variant")
		if !isVariant {
			continue
		}
		if vf.Type.Kind() != reflect.Pointer || vf.Type.Elem().Kind() != reflect.Struct {
			l.errs = append(l.errs, fmt.Errorf("envision: %s.%s: variant field must be a pointer to a struct", t, vf.Name))
			return
		}
		if names == "" {
			names = vf.Name
		}
		for _, n := range strings.Split(names, ",") {
			n = strings.TrimSpace(n)
			options = append(options, n)
			if match < 0 && strings.EqualFold(n, raw) {
				match = i
			}
		}
	}
	if match < 0 {
		l.errs = append(l.errs, fmt.Errorf("envision: %s: value matches no variant of %s", key, strings.Join(options, ", ")))
		return
	}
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
				return fmt.Errorf("item %d: %w", i, err)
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
				return fmt.Errorf("map entry %d has no '='", i)
			}
			k := reflect.New(v.Type().Key()).Elem()
			if err := setValue(k, strings.TrimSpace(ks), sep); err != nil {
				return fmt.Errorf("key of map entry %d: %w", i, err)
			}
			val := reflect.New(v.Type().Elem()).Elem()
			if err := setValue(val, strings.TrimSpace(vs), sep); err != nil {
				return fmt.Errorf("value of map entry %d: %w", i, err)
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
			return nil, fmt.Errorf("empty item at position %d", i)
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
