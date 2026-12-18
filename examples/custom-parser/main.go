// Custom parser: formats the defaults do not read, and types you do not own.
//
//	go run ./examples/custom-parser
//	CACHE_TTL=60 UPSTREAM=https://api.example.com go run ./examples/custom-parser
package main

import (
	"fmt"
	"log"
	"net/url"
	"strconv"
	"time"

	"github.com/DrainedElements/envision"
)

type Config struct {
	CacheTTL time.Duration `parse:"seconds" default:"30"` // plain seconds instead of "30s"
	Upstream *url.URL      `parse:"url" default:"http://localhost:9000"`
}

func main() {
	cfg, err := envision.Load[Config](
		envision.Parser("seconds", func(s string) (time.Duration, error) {
			n, err := strconv.Atoi(s)
			return time.Duration(n) * time.Second, err
		}),
		envision.Parser("url", func(s string) (url.URL, error) {
			u, err := url.Parse(s)
			if err != nil {
				return url.URL{}, err
			}
			return *u, nil
		}),
	)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("cache ttl: %s\nupstream:  %s (host %s)\n", cfg.CacheTTL, cfg.Upstream, cfg.Upstream.Host)
}
