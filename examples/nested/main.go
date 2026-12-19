// Nested: a global prefix, nested structs with their own prefix, an embedded struct, and noprefix.
// Variables read: APP_NAME, APP_VERSION, APP_HTTP_ADDR, APP_DB_HOST, APP_DB_PORT, APP_DB_NAME,
// APP_CACHE_URL, LOG_LEVEL.
//
//	go run ./examples/nested
//	APP_NAME=billing APP_DB_HOST=db.internal LOG_LEVEL=debug go run ./examples/nested
package main

import (
	"fmt"

	"github.com/DrainedElements/envision"
)

// service holds fields shared by every app. It is embedded, so its fields get no extra
// prefix, and it loads even though its type is unexported.
type service struct {
	Name    string `default:"demo"`
	Version string `default:"dev"`
}

type HTTP struct {
	Addr string `default:":8080"`
}

type Database struct {
	Host string `default:"localhost"`
	Port int    `default:"5432"`
	Name string `default:"app"`
}

type Cache struct {
	URL string `default:"redis://localhost:6379"`
}

type Config struct {
	service
	HTTP     HTTP     `prefix:"HTTP"`
	DB       Database `prefix:"DB"`
	Cache    Cache    `prefix:"CACHE"`
	LogLevel string   `noprefix:"true" default:"info"` // shared with other tools, so no APP_ prefix
}

func main() {
	cfg := envision.MustLoad[Config](envision.Prefix("APP"))
	fmt.Printf("app:   %s %s\n", cfg.Name, cfg.Version)
	fmt.Printf("http:  %s\n", cfg.HTTP.Addr)
	fmt.Printf("db:    %s:%d/%s\n", cfg.DB.Host, cfg.DB.Port, cfg.DB.Name)
	fmt.Printf("cache: %s\n", cfg.Cache.URL)
	fmt.Printf("log:   %s\n", cfg.LogLevel)
}
