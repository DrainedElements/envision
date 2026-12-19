<p align="center">
  <img src="envision.png" alt="Envision mascot: a blue gopher in goggles holding a glowing orb" width="300">
</p>

# envision

Load environment variables into Go structs with struct tags. Every problem is reported at once,
not just the first. Inspired by Rust's [envoke](https://github.com/sbr075/envoke-rs).

```sh
go get github.com/DrainedElements/envision
```

Requires Go 1.26 or later. No dependencies outside the standard library.

## Quick start

```go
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
go run .                            # envision: HOSTS is not set
```

`envision.MustLoad[Config]()` does the same but panics on error.

Rules:

- A field without an `env` tag uses its name in SCREAMING_SNAKE_CASE: `DatabaseURL` → `DATABASE_URL`.
  Acronyms stay whole: `OAuthToken` → `OAUTH_TOKEN`, `IPv6Addr` → `IPV6_ADDR`, `AllowedURLs` → `ALLOWED_URLS`,
  `DBIsReady` → `DB_IS_READY`. Two cases guess wrong: a one-letter word at the start joins the next
  one (`XAxis` → `XAXIS`), and a plural of an acronym ending in I or A in the middle of a name splits
  as "Is"/"As" (`URIsAllowed` → `UR_IS_ALLOWED`; at the end, `RedirectURIs` → `REDIRECT_URIS` is fine).
  Use an `env` tag when a derived name is not what you want.
- A field without a `default` is required, unless it is a pointer.
- Unexported fields and fields tagged `env:"-"` are skipped.

Runnable examples for every feature are in [examples](examples).

## Tags

| Tag | Meaning |
|---|---|
| `env:"A,B"` | Variable names, tried in order. `env:"-"` skips the field. |
| `default:"…"` | Used when no variable is set. Parsed and validated like a real value. |
| `sep:";"` | Separator for slices and maps (default `,`). |
| `prefix:"DB"` | On a nested struct: prefix for every variable inside it. |
| `noprefix:"true"` | Ignore all outer prefixes for this field. |
| `oneof:"a,b"` | Allowed values. On a slice, each item is checked. |
| `parse:"name"` | Parse with a function registered by `envision.Parser`. See [Custom parsers](#custom-parsers). |
| `variant:"prod,production"` | Names that select a variant. See [Variants](#variants). |

## Options

```go
cfg, err := envision.Load[Config](
    envision.Prefix("APP"),                 // APP_PORT, APP_HOSTS, …
    envision.Dotenv(".env"),                // read a .env file as well
    envision.RenameAll(envision.KebabCase), // app-port, app-hosts, …
    envision.Parser("seconds", parseSecs),  // see Custom parsers
)
```

### Prefix

Joined to every name with `_`. Nested `prefix` tags add to it: `Prefix("APP")` plus `prefix:"DB"`
reads `APP_DB_HOST`. A trailing underscore is fine: `Prefix("APP_")` reads the same names.

### RenameAll

Recases the whole name, prefixes and `env` tags included. Without it, names in `env` tags are
used exactly as written.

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

### Dotenv

Real environment variables win; the file only fills gaps. A missing file is an error.

| Variable is… | Value used |
|---|---|
| in the real environment and the file | the real environment's |
| only in the file | the file's |
| in neither | the `default` tag; without one, a required field fails |
| set but empty in the real environment (`NAME=`) | empty: it counts as set, so the file is not read. Use this to blank out a file value |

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

A key that is empty or contains spaces is an error, with the line number.
Not supported: escape sequences, multi-line values.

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
type is unexported.

Nested structs must be values: a `*DB` field is an error, because a pointer cannot say which
variables belong to it. Pointers to types with `UnmarshalText` or a `parse` tag are fine.
A nested struct field only takes `prefix` and `noprefix`; `env`, `default`, `oneof` or `sep`
on it is an error instead of being silently ignored.

## Supported types

- `string`, `bool`, all ints, uints and floats
- `time.Duration` (`5s`, `1h30m`)
- pointers: optional, `nil` when unset
- slices: `a,b,c`
- maps: `k1=v1,k2=v2`
- `[]byte`: the text as is, for keys and secrets (not a list of numbers)
- nested structs
- anything implementing `encoding.TextUnmarshaler`: `netip.Addr`, `time.Time`, `slog.Level`, your own types

Items in slices and maps are trimmed. An empty item (`a,,b`) is an error; an empty variable gives
an empty slice or map. `sep:""` is an error.

Collections inside collections (`[][]string`, `map[string][]int`) are not supported: the inner
level would be split with the same separator. Use a type with `UnmarshalText` for the items instead.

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

An unregistered parser name or a type mismatch is an error, even when the variable is unset.
A parser's error is shown as `invalid <type>` (see [Errors](#errors)).
A parser handles the whole value; to parse each item of a slice or map, give the item type an
`UnmarshalText` method instead.

## Validation

Any field or struct with a `Validate() error` method is checked after loading:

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

## Variants

Pick one of several configs with a single variable, like a Rust enum. Only the matching variant
is loaded; the others stay `nil`.

```go
type Mode struct {
    Prod *ProdConfig `variant:"production,prod"`
    Dev  *DevConfig  `variant:"development,dev" prefix:"DEV"`
}

type Config struct {
    Mode Mode `env:"MODE" default:"dev"`
}

// MODE=prod   → cfg.Mode.Prod is loaded, cfg.Mode.Dev is nil
// MODE unset  → default "dev": cfg.Mode.Dev is loaded from DEV_* variables
// MODE=typo   → error listing the valid choices
```

- Any struct with a `variant` tag is a variant set. Each variant field must be a pointer to a struct.
- Matching ignores case. An empty `variant:""` matches the field name.
- The selecting field takes `env`, `default` and `prefix` like any other. Without a default it is required.
- A variant set only works as a field: `Load[Mode]()` is an error, as there is no variable to select with.

## Errors

`Load` returns every problem at once, joined with `errors.Join`:

```
envision: PORT: strconv.ParseInt: invalid syntax
envision: DB_HOST is not set
envision: MODE: value is not one of dev,prod
envision: PORT or HTTP_PORT is not set
```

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
unregistered parser, an empty `sep`, or a variant field that is not a pointer to a struct.

## Coming from envoke

| envoke | envision |
|---|---|
| `#[derive(Fill)]`, `T::try_envoke()` | `envision.Load[T]()` |
| `T::envoke()` | `envision.MustLoad[T]()` |
| `#[fill(env = "A", env = "B")]` | `env:"A,B"` |
| `#[fill(default = …)]` | `default:"…"` (a string, parsed like a real value) |
| `Option<T>` | `*T` |
| `nested` | not needed: struct fields are nested automatically |
| `parse_fn`, `try_parse_fn`, `arg_type` | `parse:"name"` with `envision.Parser` |
| `validate_fn` | a `Validate() error` method |
| `rename_all`, `prefix`, `dotenv` on the struct | `RenameAll`, `Prefix`, `Dotenv` options |
| enum with struct variants | [variant sets](#variants) |
| stops at the first error | reports every error |
| unknown enum value falls back to the default variant | unknown value is an error; the default applies only when unset |

## License

[MIT](LICENSE)
