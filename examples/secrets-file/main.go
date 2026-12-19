// Secrets from files: a file:"true" field also accepts NAME_FILE, the path to a file holding
// the value, as Docker and Kubernetes deliver secrets. -help lists the variables with Usage.
// Run it from this folder so example.env and db_password.txt are found:
//
//	cd examples/secrets-file && go run .                          // password read from db_password.txt
//	cd examples/secrets-file && DB_PASSWORD=direct go run .       // the plain name wins over DB_PASSWORD_FILE
//	cd examples/secrets-file && DB_PASSWORD_FILE=nope go run .    // unreadable file: error without the path
//	cd examples/secrets-file && go run . -help                    // list every variable
package main

import (
	"flag"
	"fmt"
	"log"
	"strings"

	"github.com/DrainedElements/envision"
)

type Config struct {
	DBUser     string
	DBPassword string `file:"true"`
	DBPort     int    `default:"5432"`
}

func main() {
	help := flag.Bool("help", false, "list the environment variables")
	flag.Parse()
	if *help {
		vars, err := envision.Usage[Config]()
		if err != nil {
			log.Fatal(err)
		}
		for _, v := range vars {
			note := "required"
			if v.HasDefault {
				note = "default " + v.Default
			}
			fmt.Printf("%-32s %-7s %s\n", strings.Join(v.Names, " or "), v.Type, note)
		}
		return
	}

	cfg, err := envision.Load[Config](envision.Dotenv("example.env"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("user=%s port=%d password=%d chars\n", cfg.DBUser, cfg.DBPort, len(cfg.DBPassword))
}
