// Rename all: read variables in another naming style, here kebab-case
// (common for Kubernetes ConfigMap keys mounted as env, or systemd credentials).
// Variables read: myapp-listen-addr, myapp-max-conns, myapp-db-url.
//
//	go run ./examples/rename-all
//	env myapp-max-conns=500 go run ./examples/rename-all
package main

import (
	"fmt"
	"log"

	"github.com/DrainedElements/envision"
)

type Config struct {
	ListenAddr string `default:":8080"`
	MaxConns   int    `default:"100"`
	DB         struct {
		URL string `default:"postgres://localhost/app"`
	} `prefix:"DB"`
}

func main() {
	cfg, err := envision.Load[Config](
		envision.Prefix("MYAPP"),
		envision.RenameAll(envision.KebabCase),
	)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("addr=%s max-conns=%d db=%s\n", cfg.ListenAddr, cfg.MaxConns, cfg.DB.URL)
}
