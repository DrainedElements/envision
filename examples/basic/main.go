// Basic: defaults, fallback names and optional fields.
//
//	go run ./examples/basic
//	PORT=9000 TOKEN=abc go run ./examples/basic
//	HTTP_PORT=7000 go run ./examples/basic   // fallback name
//	SIGNING_KEY=s3cret go run ./examples/basic  // []byte holds the text as is
package main

import (
	"fmt"
	"log"
	"time"

	"github.com/DrainedElements/envision"
)

type Config struct {
	Port       int           `env:"PORT,HTTP_PORT" default:"8080"`
	Host       string        `default:"localhost"`
	Debug      bool          `default:"false"`
	Timeout    time.Duration `default:"5s"`
	Token      *string       // optional: nil when TOKEN is unset
	SigningKey []byte        `default:"dev-key"` // the text as bytes, not a list of numbers
}

func main() {
	cfg, err := envision.Load[Config]()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("listening on %s:%d (debug=%v, timeout=%s)\n", cfg.Host, cfg.Port, cfg.Debug, cfg.Timeout)
	fmt.Printf("signing key: %d bytes\n", len(cfg.SigningKey))
	if cfg.Token != nil {
		fmt.Println("token is set")
	} else {
		fmt.Println("no token")
	}
}
