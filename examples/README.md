# Examples

Each folder is a small program that runs as is. Run them from the repository root, except
[dotenv](dotenv) and [secrets-file](secrets-file), which read files from their own folder:

```sh
go run ./examples/basic
PORT=9000 go run ./examples/basic
```

The comment at the top of each `main.go` lists the variables it reads and commands to try.

| Example | Shows |
|---|---|
| [basic](basic) | Defaults, fallback names (`PORT,HTTP_PORT`), optional pointer fields, `time.Duration`, `[]byte` |
| [nested](nested) | `Prefix("APP")`, nested structs with `prefix`, an unexported embedded struct, `noprefix` for shared variables |
| [dotenv](dotenv) | Loading `example.env`: the real environment winning, empty values, defaults, the file staying out of `os.Getenv`, quotes and comments. Run from its folder |
| [collections](collections) | Slices and maps, the default `,` separator and a custom `;`, `oneof` on each item |
| [validation](validation) | `Validate()` on a field type, on each slice item and on the whole struct, `oneof` |
| [custom-parser](custom-parser) | `envision.Parser` for plain seconds, a `url.URL` value and an optional `*url.URL` |
| [custom-types](custom-types) | Types with `UnmarshalText`: `slog.Level`, `netip.Addr` and your own enum |
| [variants](variants) | `MODE` picking local, S3 or GCS storage config |
| [secrets-file](secrets-file) | `file:"true"`: reading a password from the file `DB_PASSWORD_FILE` names, and `-help` listing every variable with `Usage`. Run from its folder |
| [rename-all](rename-all) | `RenameAll(KebabCase)`: reading `myapp-max-conns` instead of `MYAPP_MAX_CONNS` |
| [error-report](error-report) | Every error reported at once, without printing values. Fails on purpose until you set the variables |
