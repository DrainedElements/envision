package envision_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/DrainedElements/envision"
)

func ExampleLoad() {
	// Stand-in for the real environment.
	os.Setenv("HTTP_PORT", "9000")
	os.Setenv("HOSTS", "a.com;b.com")

	type Config struct {
		Port    int           `env:"PORT,HTTP_PORT" default:"8080"` // HTTP_PORT is a fallback
		Hosts   []string      `sep:";"`
		Timeout time.Duration `default:"5s"`
		Token   *string       // optional: nil when unset
	}

	cfg, err := envision.Load[Config]()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(cfg.Port, cfg.Hosts, cfg.Timeout, cfg.Token == nil)
	// Output: 9000 [a.com b.com] 5s true
}

// Every problem is reported at once, and values never appear in the messages.
func ExampleLoad_errors() {
	os.Setenv("WORKERS", "many") // stand-in for the real environment

	type Config struct {
		Workers     int
		DatabaseURL string
		Mode        string `oneof:"dev,prod" default:"test"`
	}

	_, err := envision.Load[Config]()
	fmt.Println(err)
	// Output:
	// envision: WORKERS: strconv.ParseInt: invalid syntax
	// envision: DATABASE_URL is not set
	// envision: MODE (default): value is not one of dev,prod
}

// One variable picks which config struct is loaded; the others stay nil.
func ExampleLoad_variants() {
	// Stand-in for the real environment.
	os.Setenv("STORAGE", "s3")
	os.Setenv("S3_BUCKET", "uploads")

	type Local struct {
		Dir string `default:"./data"`
	}
	type S3 struct {
		Bucket string
		Region string `default:"eu-north-1"`
	}
	type Storage struct {
		Local *Local `variant:"local"`
		S3    *S3    `variant:"s3" prefix:"S3"`
	}
	type Config struct {
		Storage Storage `default:"local"`
	}

	cfg, err := envision.Load[Config]()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(cfg.Storage.Local == nil, cfg.Storage.S3.Bucket, cfg.Storage.S3.Region)
	// Output: true uploads eu-north-1
}

// A prefix applies to every name; nested structs add their own, and noprefix opts out.
func ExamplePrefix() {
	// Stand-in for the real environment.
	os.Setenv("APP_DB_HOST", "db.internal")
	os.Setenv("LOG_LEVEL", "debug")

	type Database struct {
		Host string
		Port int `default:"5432"`
	}
	type Config struct {
		DB       Database `prefix:"DB"`                    // APP_DB_HOST, APP_DB_PORT
		LogLevel string   `noprefix:"true" default:"info"` // LOG_LEVEL
	}

	cfg, err := envision.Load[Config](envision.Prefix("APP"))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%s:%d %s\n", cfg.DB.Host, cfg.DB.Port, cfg.LogLevel)
	// Output: db.internal:5432 debug
}

func ExampleParser() {
	os.Setenv("CACHE_TTL", "30") // stand-in for the real environment

	seconds := envision.Parser("seconds", func(s string) (time.Duration, error) {
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, errors.New("want whole seconds") // no input: callers may unwrap and log it
		}
		return time.Duration(n) * time.Second, nil
	})

	type Config struct {
		CacheTTL time.Duration `parse:"seconds"` // CACHE_TTL=30 means 30s
	}

	cfg, err := envision.Load[Config](seconds)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(cfg.CacheTTL)
	// Output: 30s
}

func ExampleRenameAll() {
	os.Setenv("myapp-max-conns", "500") // stand-in for the real environment

	type Config struct {
		MaxConns int `default:"100"`
	}

	cfg, err := envision.Load[Config](envision.Prefix("MYAPP"), envision.RenameAll(envision.KebabCase))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(cfg.MaxConns)
	// Output: 500
}

// Source replaces the process environment, so tests need no os.Setenv and can run in parallel.
func ExampleSource() {
	type Config struct {
		Host string
		Port int `default:"8080"`
	}

	cfg, err := envision.Load[Config](envision.Source(map[string]string{"HOST": "example.com"}))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(cfg.Host, cfg.Port)
	// Output: example.com 8080
}

// Usage lists the variables without reading them, for --help output or a .env.example file.
func ExampleUsage() {
	type Config struct {
		Port     int     `default:"8080"`
		Password string  `file:"true"` // or PASSWORD_FILE=/run/secrets/password
		Token    *string // optional
	}

	vars, err := envision.Usage[Config](envision.Prefix("APP"))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, v := range vars {
		note := "optional"
		switch {
		case v.Required:
			note = "required"
		case v.HasDefault:
			note = "default " + v.Default
		}
		fmt.Printf("%-34s %-8s %s\n", strings.Join(v.Names, " or "), v.Type, note)
	}
	// Output:
	// APP_PORT                           int      default 8080
	// APP_PASSWORD or APP_PASSWORD_FILE  string   required
	// APP_TOKEN                          *string  optional
}

// MustLoad is Load for programs that cannot start without their config: it panics on error.
func ExampleMustLoad() {
	type Config struct {
		Host string
	}

	cfg := envision.MustLoad[Config](envision.Source(map[string]string{"HOST": "example.com"}))
	fmt.Println(cfg.Host)
	// Output: example.com
}

// The .env file fills in what the real environment lacks; the real environment wins.
func ExampleDotenv() {
	// Stand-ins for a .env file and the real environment.
	dir, err := os.MkdirTemp("", "envision-example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("HOST=localhost\nPORT=5432\n"), 0o600); err != nil {
		fmt.Println(err)
		return
	}
	os.Setenv("PORT", "6543")
	defer os.Unsetenv("PORT")

	type Config struct {
		Host string
		Port int
	}

	cfg, err := envision.Load[Config](envision.Dotenv(path))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(cfg.Host, cfg.Port)
	// Output: localhost 6543
}
