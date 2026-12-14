// Command windows-companion serves registered Skill folders independently of Capture.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/companion"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func main() {
	data := flag.String("data-dir", filepath.Join(os.Getenv("LOCALAPPDATA"), "gameGuide", "windows-capture-agent"), "absolute WindowsAgent data directory")
	root := flag.String("rules-dir", "", "absolute Rule directory (default <data-dir>/Rules)")
	listen := flag.String("listen", "[::]:8797", "trusted LAN HTTP listener")
	health := flag.String("health-listen", "127.0.0.1:8796", "loopback-only health endpoint")
	catalog := flag.Bool("catalog", false, "print the local Skill catalog for review and exit")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("invalid Companion arguments")
	}
	if *root == "" {
		*root = filepath.Join(*data, "Rules")
	}
	store, err := rules.New(*root)
	if err != nil {
		log.Fatal(err)
	}
	if *catalog {
		c, err := companion.Discover(store)
		if err != nil {
			log.Fatal(err)
		}
		if err = json.NewEncoder(os.Stdout).Encode(c); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err = companion.Serve(ctx, *listen, *health, companion.New(store)); err != nil {
		log.Fatal(err)
	}
}
