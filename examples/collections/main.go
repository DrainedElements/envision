// Collections: slices and maps, with default and custom separators.
//
//	go run ./examples/collections
//	ALLOWED_ORIGINS="https://a.com;https://b.com" RATE_LIMITS="free=10,pro=1000" go run ./examples/collections
//	ROLES=admin,root go run ./examples/collections   // oneof checks each item: "item 1 is not one of …"
package main

import (
	"fmt"
	"log"

	"github.com/DrainedElements/envision"
)

type Config struct {
	AllowedOrigins []string        `sep:";" default:"http://localhost:3000"`
	Ports          []int           `default:"8080,8081"`
	RateLimits     map[string]int  `default:"free=10,pro=100"`
	Features       map[string]bool `default:"search=true,beta=false"`
	Roles          []string        `oneof:"admin,editor,viewer" default:"viewer"`
}

func main() {
	cfg, err := envision.Load[Config]()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("origins:    ", cfg.AllowedOrigins)
	fmt.Println("ports:      ", cfg.Ports)
	fmt.Println("rate limits:", cfg.RateLimits)
	fmt.Println("features:   ", cfg.Features)
	fmt.Println("roles:      ", cfg.Roles)
}
