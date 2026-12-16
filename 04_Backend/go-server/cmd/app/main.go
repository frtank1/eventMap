// Command app is the EventMap API server.
//
//	app                 serve (default)
//	app -adopt-flyway   once, after switching from the Kotlin server: hand the schema to goose
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/frtank1/eventmap/backend/config"
	"github.com/frtank1/eventmap/backend/internal/app"
)

func main() {
	adopt := flag.Bool("adopt-flyway", false, "record Flyway V1–V18 as applied in goose and exit")
	flag.Parse()
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(2)
	}
	if *adopt {
		err = app.AdoptFlyway(cfg)
	} else {
		err = app.Run(cfg)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
