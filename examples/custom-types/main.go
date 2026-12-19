// Custom types: anything with an UnmarshalText method parses itself,
// including standard library types like slog.Level and netip.Addr.
//
//	go run ./examples/custom-types
//	LOG_LEVEL=debug BIND_ADDR=0.0.0.0 COLOR=green go run ./examples/custom-types
//	BIND_ADDR=nope go run ./examples/custom-types   // "BIND_ADDR: invalid netip.Addr"
package main

import (
	"fmt"
	"log"
	"log/slog"
	"net/netip"
	"strings"

	"github.com/DrainedElements/envision"
)

// Color is a string enum that rejects unknown values.
type Color string

func (c *Color) UnmarshalText(b []byte) error {
	switch s := Color(strings.ToLower(string(b))); s {
	case "red", "green", "blue":
		*c = s
		return nil
	}
	// envision prints only "invalid main.Color", since parse errors may quote secrets;
	// this message stays reachable with errors.Unwrap.
	return fmt.Errorf("unknown color, want red, green or blue")
}

type Config struct {
	LogLevel slog.Level `default:"info"`
	BindAddr netip.Addr `default:"127.0.0.1"`
	Color    Color      `default:"blue"`
	Palette  []Color    `default:"red,green"` // works for slice items too
}

func main() {
	cfg, err := envision.Load[Config]()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("log level: %s\nbind:      %s\ncolor:     %s\npalette:   %v\n", cfg.LogLevel, cfg.BindAddr, cfg.Color, cfg.Palette)
}
