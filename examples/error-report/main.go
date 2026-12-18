// Error report: every problem is reported at once, not just the first.
// Running it as is fails on purpose; set the variables to fix each line.
//
//	go run ./examples/error-report
//	PORT=8080 DATABASE_URL=postgres://x WORKERS=4 MODE=prod go run ./examples/error-report
package main

import (
	"fmt"
	"os"

	"github.com/DrainedElements/envision"
)

type Config struct {
	Port        int
	DatabaseURL string
	Workers     int    `default:"many"` // a bad default is caught too
	Mode        string `oneof:"dev,prod" default:"staging"`
}

func main() {
	cfg, err := envision.Load[Config]()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config is invalid:")
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%+v\n", cfg)
}
