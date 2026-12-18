// Dotenv: values from a file, with the real environment taking priority.
// Run it from this folder so example.env is found:
//
//	cd examples/dotenv && go run .
//	cd examples/dotenv && DB_USER=override go run .
package main

import (
	"fmt"
	"log"

	"github.com/DrainedElements/envision"
)

type Config struct {
	DBUser     string
	DBPassword string
	DBName     string `default:"app"`
}

func main() {
	cfg, err := envision.Load[Config](envision.Dotenv("example.env"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("user=%s name=%s password set=%v\n", cfg.DBUser, cfg.DBName, cfg.DBPassword != "")
}
