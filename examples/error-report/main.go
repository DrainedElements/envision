// Error report: every problem is reported at once, not just the first.
// Running it as is fails on purpose; set the variables to fix each line.
// Errors name the variable but never print its value, since it may be a secret.
//
//	go run ./examples/error-report
//	PORT=hunter2 go run ./examples/error-report   // "PORT: strconv.ParseInt: invalid syntax", no value
//	DATABASE_URL= go run ./examples/error-report  // set but empty: "DATABASE_URL is empty"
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
