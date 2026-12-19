// Validation: Validate() methods on a field type, on each slice item and on the whole struct,
// plus oneof.
//
//	go run ./examples/validation
//	PORT=70000 go run ./examples/validation               // field check fails
//	BACKUP_PORTS=9000,70000 go run ./examples/validation  // each slice item is checked: "item 2: …"
//	ADMIN=mallory go run ./examples/validation            // struct check fails
//	ENV=staging go run ./examples/validation              // oneof fails
package main

import (
	"errors"
	"fmt"
	"log"
	"slices"

	"github.com/DrainedElements/envision"
)

type Port int

func (p Port) Validate() error {
	if p < 1 || p > 65535 {
		return errors.New("must be between 1 and 65535") // no value: Validate errors are printed as is
	}
	return nil
}

type Config struct {
	Port        Port     `default:"8080"`
	BackupPorts []Port   `default:"9000"` // Validate runs on each item too
	Env         string   `oneof:"dev,prod" default:"dev"`
	Admin       string   `default:"alice"`
	Users       []string `default:"alice,bob"`
}

// Validate checks rules that span several fields. It runs only when every field loaded.
func (c Config) Validate() error {
	if !slices.Contains(c.Users, c.Admin) {
		return errors.New("ADMIN must be one of USERS")
	}
	return nil
}

func main() {
	cfg, err := envision.Load[Config]()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%+v\n", cfg)
}
