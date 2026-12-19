// Custom parser: formats the defaults do not read, and types you do not own.
//
//	go run ./examples/custom-parser
//	CACHE_TTL=60 UPSTREAM=https://api.example.com PROXY=http://proxy:3128 go run ./examples/custom-parser
package main

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"time"

	"github.com/DrainedElements/envision"
)

type Config struct {
	CacheTTL time.Duration `parse:"seconds" default:"30"`                // plain seconds instead of "30s"
	Upstream url.URL       `parse:"url" default:"http://localhost:9000"` // a struct value works too
	Proxy    *url.URL      `parse:"url"`                                 // optional: nil when PROXY is unset
}

func main() {
	cfg, err := envision.Load[Config](
		envision.Parser("seconds", func(s string) (time.Duration, error) {
			n, err := strconv.Atoi(s)
			if err != nil {
				// envision prints only "invalid time.Duration", but callers can unwrap
				// this error, so keep the input out of it.
				return 0, errors.New("want whole seconds")
			}
			return time.Duration(n) * time.Second, nil
		}),
		envision.Parser("url", func(s string) (url.URL, error) {
			u, err := url.Parse(s)
			if err != nil {
				return url.URL{}, errors.New("invalid URL") // url.Parse quotes the URL, credentials included
			}
			return *u, nil
		}),
	)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("cache ttl: %s\nupstream:  %s (host %s)\n", cfg.CacheTTL, &cfg.Upstream, cfg.Upstream.Host)
	if cfg.Proxy != nil {
		fmt.Printf("proxy:     %s\n", cfg.Proxy)
	} else {
		fmt.Println("proxy:     none")
	}
}
