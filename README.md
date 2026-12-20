<p align="center">
  <img src="envision.png" alt="Envision mascot: a blue gopher in goggles holding a glowing orb" width="300">
</p>

# envision

[![CI](https://github.com/DrainedElements/envision/actions/workflows/ci.yml/badge.svg)](https://github.com/DrainedElements/envision/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/DrainedElements/envision.svg)](https://pkg.go.dev/github.com/DrainedElements/envision)
[![Go 1.23+](https://img.shields.io/badge/go-1.23%2B-00ADD8)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

Load environment variables into Go structs with struct tags. Every problem is reported at once,
not just the first.

```sh
go get github.com/DrainedElements/envision
```

Requires Go 1.23 or later. No dependencies outside the standard library.

## Why envision

- **Every problem at once.** A deploy with three bad variables fails once, listing all three.
- **No secrets in errors.** Messages name the variable, never its value, even when a parser
  would quote it.
- **Strict by default.** A variable that is set but empty (`DB_HOST=`) is an error, not a
  silent `""`, unless the field allows empty with `default:""` or is a pointer without a default.
- **Secrets from files.** `file:"true"` also accepts `NAME_FILE=/run/secrets/name`, as Docker
  and Kubernetes deliver secrets.
- **Easy to test.** `Source(map)` loads from a map instead of the process environment.
- **Self-describing.** `Usage[Config]()` lists every variable with its type and default, for
  `--help` output or a `.env.example` file.
- **Choices between configs.** One variable (`STORAGE=s3`) selects which struct is loaded; see
  [Variants](#variants).
- **Names you would write.** `OAuthToken` reads `OAUTH_TOKEN`, not `O_AUTH_TOKEN`.
- **`.env` files built in**, with the real environment always winning.

## Quick start

```go
package main

import (
    "fmt"
    "log"
    "time"

    "github.com/DrainedElements/envision"
)

type Config struct {
    Port    int           `env:"PORT,HTTP_PORT" default:"8080"` // HTTP_PORT is a fallback
    Hosts   []string      `sep:";"`                            // HOSTS=a.com;b.com
    Timeout time.Duration `default:"5s"`
    Mode    string        `oneof:"dev,prod" default:"dev"`
    Token   *string                                            // optional: nil when unset
}

func main() {
    cfg, err := envision.Load[Config]()
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(cfg.Port)
}
```

`Hosts` has no default, so it is required. Run it with the variable set:

```sh
HOSTS="a.com;b.com" go run .        # prints 8080
go run .                            # logs "envision: HOSTS is not set" and exits
```

`envision.MustLoad[Config]()` does the same but panics on error.

Rules:

- A field without an `env` tag uses its name in SCREAMING_SNAKE_CASE: `DatabaseURL` → `DATABASE_URL`.
  Acronyms stay whole: `OAuthToken` → `OAUTH_TOKEN`, `IPv6Addr` → `IPV6_ADDR`, `AllowedURLs` → `ALLOWED_URLS`,
  `DBIsReady` → `DB_IS_READY`. Some names guess wrong:
  - a brand name with a capital inside splits in two: `GitHubToken` → `GIT_HUB_TOKEN`
  - acronyms next to each other join: `JSONAPIURL` → `JSONAPIURL`
  - a one-letter word at the start joins the next one: `XAxis` → `XAXIS`
  - a plural of an acronym ending in I or A, in the middle of a name, splits as "Is" or "As":
    `URIsAllowed` → `UR_IS_ALLOWED` (at the end, `RedirectURIs` → `REDIRECT_URIS` is fine)

  Use an `env` tag when a derived name is not what you want: `` GitHubToken string `env:"GITHUB_TOKEN"` ``.
- A field without a `default` is required, unless it is a pointer. Required also means not empty:
  `HOST=` fails with `HOST is empty`. A field with a default may not be empty either: `HOST=`
  fails with `HOST is empty, unset it to use the default`. Add `default:""` to a field that may
  be empty. See [Empty values](#empty-values) for the details.
- Unexported fields and fields tagged `env:"-"` are skipped. An unexported field with an
  envision tag (`` dbURL string `env:"DB_URL"` ``) is an error, as Go does not let envision set it.

Runnable examples for every feature are in [examples](examples).

## Tags

| Tag | Meaning |
|---|---|
| `env:"A,B"` | Variable names, tried in order. `env:"-"` skips the field. A tag of only commas and spaces is an error. |
| `default:"…"` | Used when no variable is set. Parsed and validated like a real value. |
| `sep:";"` | Separator for slices and maps (default `,`). |
| `prefix:"DB"` | On a nested struct, a variant set or a variant: prefix for every variable inside it. |
| `noprefix:"true"` | Ignore all outer prefixes for this field. |
| `oneof:"a,b"` | Allowed values, matched exactly (case matters). On a slice, each item is checked; on a map, or a slice with `parse`, it is an error. |
| `parse:"name"` | Parse with a function registered by `envision.Parser`. See [Custom parsers](#custom-parsers). |
| `variant:"prod,production"` | Names that select a variant. See [Variants](#variants). |
| `file:"true"` | Also accept `NAME_FILE`, a path to a file holding the value. See [Secrets from files](#secrets-from-files). |

## Options

```go
cfg, err := envision.Load[Config](
    envision.Prefix("APP"),                 // APP_PORT, APP_HOSTS, …
    envision.Dotenv(".env"),                // read a .env file as well
    envision.Source(env),                   // read a map instead of the process environment
    envision.RenameAll(envision.KebabCase), // app-port, app-hosts, …
    envision.Parser("seconds", parseSecs),  // see Custom parsers
)
```

Each option may be given once; a second `Prefix`, `Dotenv`, `Source` or `RenameAll` is an error
instead of silently replacing the first. `Parser` may be given once per name. A `nil` option is
skipped, so an option added only sometimes can stay `nil`.

### Prefix

Joined to every name with `_`. Nested `prefix` tags add to it: `Prefix("APP")` plus `prefix:"DB"`
reads `APP_DB_HOST`. A trailing underscore is fine: `Prefix("APP_")` reads the same names.
The prefix is used as written, so `Prefix("app")` reads `app_HOST`; write it in upper case, or
use `RenameAll`, to keep names in one case.

### RenameAll

Recases the whole name, prefixes and `env` tags included. Without `RenameAll`, names in `env`
tags are used exactly as written. A `nil` case is an error.

| Case | Result for `APP` + `DatabaseURL` |
|---|---|
| `ScreamingSnakeCase` | `APP_DATABASE_URL` |
| `SnakeCase` | `app_database_url` |
| `KebabCase` | `app-database-url` |
| `ScreamingKebabCase` | `APP-DATABASE-URL` |
| `CamelCase` | `appDatabaseUrl` |
| `PascalCase` | `AppDatabaseUrl` |
| `LowerCase` | `appdatabaseurl` |
| `UpperCase` | `APPDATABASEURL` |

A case is a plain `func(words []string) string`, so you can write your own. It gets the words of
the whole name, such as `[APP DATABASE URL]`. Words keep the case they had: derived names are
upper case, names from an `env` tag stay as written (`env:"MyTag"` gives `[My Tag]`).

### Dotenv

Real environment variables win; the file only fills gaps. An empty path or a missing file is an
error. Only one file is read: `Dotenv` given twice is an error, not a second file.

To read `.env` only where it exists, such as on your own machine but not in production, leave
the option `nil` when the file is missing:

```go
var dotenv envision.Option // nil is skipped
if _, err := os.Stat(".env"); err == nil {
    dotenv = envision.Dotenv(".env")
}
cfg, err := envision.Load[Config](dotenv)
```

| Variable is… | Value used |
|---|---|
| in the real environment and the file | the real environment's |
| only in the file | the file's |
| in neither | the `default` tag; without one, a required field fails |
| set but empty in the real environment (`NAME=`) | empty: it counts as set, so the file is not read. Use this to blank out a file value of a field that allows empty (`default:""`, or a pointer without a default) and whose type parses empty text, such as a string. Any other field fails |

With fallback names (`env:"PORT,HTTP_PORT"`), every name is tried in the real environment before
any name in the file: `HTTP_PORT` set on the machine beats `PORT` in the file.

The file is only read by envision. It is not added to the process environment, so
`os.Getenv` and child processes do not see its values.

```sh
# comments and blank lines are skipped
export HOST=localhost       # "export" is allowed; " #" starts a comment
NAME="quoted # value"       # quotes are removed and keep # as text
TOKEN=abc#123               # "#" without a space before it is part of the value
API_KEY=                    # empty: a comment right after "=" is still a comment
```

A key that is empty or contains spaces or quotes, a key set on two lines, a quote with no closing
quote, or text after the closing quote other than a comment (`'ab\'cd'`, `"a"b`) is an error, with
the line number. Every bad line is reported at once. Unlike a shell, a later line does not
override an earlier one; to override a file value on one machine, set the variable in the real
environment.

`${NAME}` is not expanded. Other tools (Docker Compose, godotenv) would expand it, so outside
single quotes it is an error rather than a silently wrong value; write `'${NAME}'` to keep it as
text. Only `${` is checked: `$NAME` and `$$` stay as written, though other tools would expand
them, so keep such values out of a `.env` file you share with them.

Escapes are not read either. Other tools turn `\n` inside double quotes into a newline, so a
backslash inside double quotes is an error; write `'a\nb'` to keep it as text. Unquoted values
keep backslashes as written: `DIR=C:\data`.

Not supported: variable expansion, escape sequences, multi-line values.

### Source

`Source` reads variables from a map instead of the process environment. Tests then need no
`os.Setenv` or `t.Setenv`, so they can run in parallel and are not affected by your shell:

```go
cfg, err := envision.Load[Config](envision.Source(map[string]string{
    "HOST": "example.com",
}))
```

Variables in the process environment are ignored. A `Dotenv` file still fills in names the map lacks.

## Secrets from files

Docker and Kubernetes usually deliver secrets as files. With `file:"true"`, a field also accepts
`NAME_FILE`, the path to a file holding its value:

```go
type Config struct {
    DBPassword string `file:"true"` // DB_PASSWORD, or DB_PASSWORD_FILE=/run/secrets/db_password
}
```

- The plain name wins when both are set in the same place. A `NAME_FILE` in the real environment
  still beats `NAME` in a `.env` file, as the real environment always wins.
- Trailing newlines (`\n`, `\r\n`) in the file are dropped; anything else is kept as is.
- Fallback names, prefixes and `RenameAll` apply: `env:"A,B"` accepts `A`, `A_FILE`, `B`, `B_FILE`.
  A name written all in lowercase gets `_file`: `env:"db_password"` accepts `db_password_file`.
- `NAME_FILE` can be set in a `.env` file too. A relative path is read from the folder the program
  runs in, not the `.env` file's folder, so prefer absolute paths.
- An unreadable file is an error that names `NAME_FILE` and the reason, but not the path:
  `DB_PASSWORD_FILE: cannot read file: permission denied`. An empty `NAME_FILE=` is an error
  too: `DB_PASSWORD_FILE is empty, unset it or give a file path`.

It is opt-in because many programs already use names like `LOG_FILE` for other things.

## Nested structs

```go
type DB struct {
    Host string
    Port int `default:"5432"`
}

type Config struct {
    DB     DB     `prefix:"DB"`     // DB_HOST, DB_PORT
    Secret string `noprefix:"true"` // SECRET, even with Prefix("APP")
}
```

Embedded structs are loaded the same way, with no extra prefix unless tagged, even when their
type is unexported. An embedded type that is one value (a type with `UnmarshalText`, or a plain
`type port int`) must be exported, as Go does not let envision set an unexported one. Otherwise
it is an error; tag it `env:"-"` to skip it.

Nested structs must be values: a `*DB` field is an error, because a pointer cannot say which
variables belong to it. Pointers to types with `UnmarshalText` or a `parse` tag are fine.
A nested struct field only takes `prefix` and `noprefix`; `env`, `default`, `oneof`, `sep` or
`file` on it is an error instead of being silently ignored.

## Supported types

- `string`, `bool`, all ints, uints and floats. Ints and uints are base 10: `0x1F90` and `1_000`
  are errors. Floats read what `strconv.ParseFloat` accepts, so `1_000`, hex (`0x1p4`), `Inf` and
  `NaN` load too; to reject them, give the field a named type with a `Validate` method, or check
  it in the struct's `Validate`. A `bool` accepts `true`, `TRUE`, `True`, `t`, `T`, `1` and the
  same forms of false (`false`, `f`, `0`, …); `yes`, `no`, `on` and `off` are errors.
- `time.Duration` (`5s`, `1h30m`). A named type like `type Timeout time.Duration` reads as a
  plain number of nanoseconds; give it an `UnmarshalText` method or a `parse` tag instead.
- pointers: optional, `nil` when unset. A pointer to a pointer (`**int`) is not supported
- slices: `a,b,c`
- maps: `k1=v1,k2=v2`
- `[]byte`: the text as is, for keys and secrets (not a list of numbers)
- nested structs: any other struct type without `UnmarshalText` is read field by field. For a struct that is one value,
  such as `url.URL`, add a `parse` tag (see [Custom parsers](#custom-parsers))
- anything implementing `encoding.TextUnmarshaler`: `netip.Addr`, `time.Time`, `slog.Level`, your own types

Items in slices and maps are trimmed. An empty item (`a,,b`), an empty map key (`=1`) or a
repeated map key (`a=1,a=2`) is an error. An empty variable is an error for a required field,
like any other; with a default or a pointer it gives an empty slice or map. `sep:""` is an error.

Collections inside collections (`[][]string`, `map[string][]int`) are not supported: the inner
level would be split with the same separator. Use a type with `UnmarshalText` for the items instead.

### Empty values

- An empty value must still parse: that works for strings, `[]byte`, slices and maps, but not
  for numbers, durations or most `UnmarshalText` types, so `PORT=` on a `*int` is an error, not
  `nil`: `PORT is empty, unset it to leave it nil`.
- Set but empty counts as set, so a default does not apply. A field with a non-empty default,
  pointer or not, is an error instead of 8080 or `""`: `PORT=` or `HOST=` with a default gives
  `PORT is empty, unset it to use the default`. This catches `HOST=${HOST}` in Docker Compose
  with `HOST` unset on the machine. Only `default:""`, or a pointer without a default, lets a
  field be empty.
- For a slice or map, a value of only spaces is as empty as `""`.

### Whitespace

Values from the real environment or a `Source` map are used as is, not trimmed. A string keeps a
trailing newline, as from a secret created with `echo` instead of `echo -n`, and `" 8080"` is
not a valid int. What is trimmed: slice and map items, and unquoted `.env` values. A
`NAME_FILE` file loses only its trailing newlines.

## Custom parsers

For formats the defaults do not read, or types you do not own. Register a function by name and
point fields at it with `parse`. The field must be `T` or `*T`.

```go
seconds := envision.Parser("seconds", func(s string) (time.Duration, error) {
    n, err := strconv.Atoi(s)
    if err != nil {
        return 0, errors.New("want whole seconds") // no input: callers may unwrap and log it
    }
    return time.Duration(n) * time.Second, nil
})

type Config struct {
    Timeout time.Duration  `parse:"seconds"` // TIMEOUT=30 → 30s
    Retry   *time.Duration `parse:"seconds"` // nil when unset
}

cfg, err := envision.Load[Config](seconds)
```

An unregistered parser name, a name registered twice, a nil function, or a type mismatch is an error, even when
the variable is unset.
A parser's error is shown as `invalid <type>` (see [Errors](#errors)).
A parser handles the whole value; to parse each item of a slice or map, give the item type an
`UnmarshalText` method instead.

## Validation

Any field or struct with a `Validate() error` method is checked after loading. So is each item of
a slice and each key and value of a map: `[]Port` is checked like `Port`. Items are checked
before a `Validate` on the whole slice or map. A pointer-receiver `Validate` may change the value
it checks, except for a map key, which cannot be changed in place.

```go
type Port int

func (p Port) Validate() error {
    if p < 1 || p > 65535 {
        return errors.New("out of range")
    }
    return nil
}

type Config struct {
    Port  Port `default:"8080"`
    Admin string
    Users []string
}

func (c Config) Validate() error {
    if !slices.Contains(c.Users, c.Admin) {
        return errors.New("ADMIN must be one of USERS")
    }
    return nil
}
```

A struct's `Validate` only runs when all its fields loaded, so it never sees half-filled data.
Its error names the struct type and, if it has one, its prefix: `envision: main.DB (prefix PRIMARY): …`.
The `Validate` of an embedded struct can run twice, for itself and again as its parent's promoted
method. Changing the value is fine if doing it twice gives the same result (lowercasing is), but
avoid other side effects such as logging or counting. An unexported embedded struct is checked
only through its parent, so a parent with its own `Validate` hides the embedded one, as in Go.

## Variants

A variant set picks one of several configs with a single variable, like a Rust enum. Use it when
each choice needs different settings: local storage needs a directory, S3 a bucket and region.

```go
type Local struct {
    Dir string `default:"./data"`
}

type S3 struct {
    Bucket string
    Region string `default:"eu-north-1"`
}

// Storage is a variant set: each field is one choice.
type Storage struct {
    Local *Local `variant:"local,disk"`      // STORAGE=local or STORAGE=disk
    S3    *S3    `variant:"s3" prefix:"S3"`   // STORAGE=s3
}

type Config struct {
    Storage Storage `default:"local"` // the selecting variable: STORAGE
}
```

`STORAGE` picks the variant. Only that variant's variables are read; the others are not looked at,
and their fields stay `nil`:

| Environment | Result |
|---|---|
| (nothing set) | default `local`: `Storage.Local.Dir` is `./data`, `Storage.S3` is `nil` |
| `STORAGE=s3 S3_BUCKET=uploads` | `Storage.S3` is `{uploads eu-north-1}`, `Storage.Local` is `nil` |
| `STORAGE=S3` | the same: matching ignores case |
| `STORAGE=s3` | error: `S3_BUCKET is not set` |
| `STORAGE=nfs` | error: `STORAGE: value matches no variant of local, disk, s3` |

Find the chosen variant by checking which field is not `nil`:

```go
switch s := cfg.Storage; {
case s.Local != nil:
    useDisk(s.Local.Dir)
case s.S3 != nil:
    useS3(s.S3.Bucket, s.S3.Region)
}
```

### The selecting variable

The field holding the variant set is read like any other field: its name gives the variable
(`Storage` reads `STORAGE`), `env` renames it, `default` picks a variant when it is unset, and
without a default it is required. `Prefix` and outer `prefix` tags apply to it as usual.

### Variable names inside a variant

A variant's variables get, in order: the outer prefixes, the selecting field's `prefix` tag, and
the variant field's own `prefix` tag. The selecting field's `prefix` tag is not added to the
selecting variable itself. With `Prefix("APP")`:

```go
type Config struct {
    Storage Storage `env:"MODE" prefix:"STORE"`
}
```

| Variable | Reads |
|---|---|
| the selector | `APP_MODE` |
| `Local.Dir` | `APP_STORE_DIR` |
| `S3.Bucket` | `APP_STORE_S3_BUCKET` |

`noprefix:"true"` inside a variant drops all of them, as anywhere else. `Usage` lists the
variables of every variant, each marked with the variable and the names that select it
(`APP_MODE=s3`, or `MODE=retry > BACKOFF=fixed` for a variant inside a variant).

### A variant with no settings

A choice that needs no variables, such as turning a feature off, is a pointer to an empty struct:

```go
type Cache struct {
    Redis *Redis    `variant:"redis" prefix:"REDIS"`
    Off   *struct{} `variant:"off,none"` // CACHE=off: Cache.Off is set, nothing else is read
}
```

### Validating a variant set

A `Validate` method on a variant's struct checks that variant. A `Validate` method on the variant
set runs after the chosen variant loaded, for rules that look at the choice itself:

```go
func (s Storage) Validate() error {
    if s.S3 != nil && strings.HasPrefix(s.S3.Bucket, "tmp-") {
        return errors.New("S3_BUCKET must not be a temporary bucket")
    }
    return nil
}
```

### Rules

- Any struct with a `variant` tag on a field is a variant set. Every variant field must be a
  pointer to a struct. A field that is not is an error, whichever variant is chosen and even
  when the selector is unset.
- `variant:"a,b"` lists the values that select it; an empty `variant:""` uses the field name.
  Empty names from a stray comma (`variant:"a,"`) are skipped; a tag with no names at all
  (`variant:" , "`) is an error, as nothing could select it.
  A name used by two variants is an error, as the second could never be chosen.
- A variant set holds only variant fields. A plain field in it would never be loaded, so it is an
  error; put shared settings next to the set instead. Unexported fields and fields tagged
  `env:"-"` are skipped, as everywhere else; an embedded struct is a plain field here too.
  A variant field itself must be exported, and takes only `variant` and `prefix`; any other tag
  on it is an error.
- A variant set must be a value field. `*Storage` is an error, and so is `Load[Storage]()`,
  as there is no variable to select with.
- `Load` checks only the chosen variant's fields, so a setup mistake in another variant (an
  empty `sep`, an unregistered parser) shows up only when that variant is chosen. `Usage` checks
  every variant: call `Usage[Config]()` in a test to catch them all.
- An unknown value is an error. The default applies only when the variable is unset, and a
  value set to empty is an error (`STORAGE is empty, unset it to use the default`).
- The selector takes `env`, `default`, `file`, `prefix` and `noprefix`; `oneof` or `sep` on it
  is an error, since the variant names already are the allowed values.
- Variants can hold variant sets of their own, but not the set they belong to, directly or
  further down: `Usage` could never finish listing it, so it is an error.

Runnable: [examples/variants](examples/variants).

## Listing variables

`Usage` lists every variable a struct reads, without reading any. Use it for `--help` output or to
write a `.env.example` file:

```go
vars, err := envision.Usage[Config](envision.Prefix("APP"))
if err != nil {
    log.Fatal(err)
}
for _, v := range vars {
    fmt.Println(strings.Join(v.Names, " or "), v.Type, v.Required, v.Default)
}
```

Each `Var` has the names tried in order, the Go type (for a variant selector, `one of` its
values), the default (`HasDefault` tells an empty default from none), whether it is required,
and for variables inside a variant, the variable and the names that select it (`STORAGE=s3`). A
variable that several fields read the same way is listed once; when several variants need it,
its label names them all (`STORAGE=s3 or STORAGE=gcs`). Read differently, such as with another default in each variant, it is listed once
per variant. It takes the same options as `Load` but never reads the `Dotenv` file. Mistakes in
the struct are returned as errors, as `Load` would report them. That includes a default that
does not parse, fails `oneof` or `Validate`, or names no variant, so a `--help` run in CI catches
it before a machine with the variable unset does.

## Errors

`Load` returns every problem at once, joined with `errors.Join`:

```
envision: PORT or HTTP_PORT is not set
envision: WORKERS: strconv.ParseInt: invalid syntax
envision: DB_HOST is not set
envision: DB_USER is empty
envision: MODE: value is not one of dev,prod
envision: WORKERS (default): strconv.ParseInt: invalid syntax
```

`(default)` marks a problem with the `default` tag, not with the environment.
A mistake in the options, such as one given twice, is reported alone, before any variable is read.
The same problem with a variable read by several fields, such as a shared `LOG_LEVEL` left unset, is listed once.

A bad item in a slice or map is named by its position, counted from 1: with `ROLES=admin,root`,
`item 2` is `root`.

Errors name the variable and the problem, never the value, since variables often hold secrets.
Many parsers quote their input, the standard library's included (`netip`, `time`, `slog`), so an
error from an `UnmarshalText` method or a `Parser` function is shown only as `invalid <type>`:

```
envision: BIND_ADDR: invalid netip.Addr
```

The original error is still there for code that asks for it:

```go
var parseErr *time.ParseError
if errors.As(err, &parseErr) { … }
```

Errors from your own `Validate` methods are shown as they are, so keep values out of those.

Setup mistakes are errors even when the variable is unset: an unsupported field type, an
unregistered parser, an `env` tag with no names, an empty `sep`, `file` or `noprefix` set to anything but `"true"`, an
empty `oneof` or one on a map or a parsed slice, an unexported field with an envision tag, an
unexported embedded type that is one value, a tag that would do nothing (such as `env` on a nested struct, `prefix` on a plain field, or
`sep` on a field that is not a slice or map), or a mistake in a variant set.
These errors name the field by its struct type, where the mistake is fixed:
`envision: field main.DB.Hosts: sep must not be empty`.

## License

[MIT](LICENSE)
