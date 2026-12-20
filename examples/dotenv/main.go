// Dotenv: values from a file, with the real environment taking priority.
// Run it from this folder so example.env is found:
//
//	cd examples/dotenv && go run .                     // user and name from the file, port from the default
//	cd examples/dotenv && DB_USER=override go run .    // the real environment beats the file
//	cd examples/dotenv && DB_NAME= go run .            // set but empty beats the file, but is an error: DB_NAME has a default
//	cd examples/dotenv && DB_PORT=6543 go run .        // the real environment beats a default too
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/DrainedElements/envision"
)

type Config struct {
	DBUser     string
	DBPassword string
	DBName     string `default:"app"`  // the file sets it, so this default is not used
	DBPort     int    `default:"5432"` // not in the file, so the default is used
}

func main() {
	cfg, err := envision.Load[Config](envision.Dotenv("example.env"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("user=%s name=%q port=%d password set=%v\n", cfg.DBUser, cfg.DBName, cfg.DBPort, cfg.DBPassword != "")

	// The file is only read by envision; it never reaches the process environment.
	_, seen := os.LookupEnv("DB_USER")
	fmt.Printf("os.LookupEnv(\"DB_USER\") finds it: %v\n", seen)
}
