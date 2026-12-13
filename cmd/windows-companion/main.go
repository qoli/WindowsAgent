package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/companionlink"
	"github.com/qoli/WindowsAgent/internal/poe2market"
	"github.com/qoli/WindowsAgent/internal/poe2profile"
)

func main() {
	data := flag.String("data-dir", filepath.Join(os.Getenv("LOCALAPPDATA"), "gameGuide", "windows-capture-agent"), "absolute WindowsAgent data directory")
	health := flag.String("health-listen", "127.0.0.1:8796", "loopback-only health endpoint")
	initIdentity := flag.Bool("initialize-identity", false, "create the installation TLS identity once and exit")
	digest := flag.Bool("digest", false, "print the reviewed catalog SHA-256 and exit")
	flag.Parse()
	if flag.NArg() != 0 || (*initIdentity && *digest) {
		log.Fatal("invalid Companion arguments")
	}
	if *initIdentity {
		if err := companionlink.Initialize(*data); err != nil {
			log.Fatal(err)
		}
		return
	}
	s, err := poe2profile.New(poe2market.Skill())
	if err != nil {
		log.Fatal(err)
	}
	if *digest {
		fmt.Println(s.Digest)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err = companionlink.Serve(ctx, *data, *health, s, s.Digest); err != nil {
		log.Fatal(err)
	}
}
