package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/qoli/WindowsAgent/internal/companion"
	"github.com/qoli/WindowsAgent/internal/poe2profile"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:0", "explicit private or loopback IP:port")
	connect := flag.String("connect", "", "serve one outbound connection to this private Harness IP:port")
	ready := flag.String("ready-file", "", "new public pairing metadata file (default stdout)")
	lifetime := flag.Duration("ttl", 30*time.Minute, "session lifetime, maximum 8h")
	hash := flag.String("token-sha256", "", "SHA-256 of the Harness pairing secret")
	digest := flag.Bool("digest", false, "print the reviewed catalog SHA-256 (bundle for a single Skill) and exit")
	resident := flag.Bool("resident", false, "stay in the current Windows login, dial the fixed --connect peer only on wake")
	wake := flag.String("wake", "", "signal a resident by certificate fingerprint")
	stopResident := flag.String("stop", "", "end a resident by certificate fingerprint")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected arguments")
	}
	if *wake != "" || *stopResident != "" {
		if flag.NFlag() != 1 {
			log.Fatal("use one signal at a time")
		}
		pin, op := *wake, "wake"
		if *stopResident != "" {
			pin, op = *stopResident, "stop"
		}
		if err := companion.Signal(pin, op); err != nil {
			log.Fatal(err)
		}
		return
	}
	var auth [32]byte
	if !*digest {
		b, err := hex.DecodeString(*hash)
		if err != nil || len(b) != 32 || *lifetime <= 0 || *lifetime > 8*time.Hour {
			log.Fatal("invalid pairing hash or session duration")
		}
		copy(auth[:], b)
	}
	s, err := poe2profile.New(auth)
	if err != nil {
		log.Fatal(err)
	}
	if *digest {
		fmt.Println(s.Digest)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *resident {
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "listen" || f.Name == "ttl" {
				log.Fatal("resident mode requires --connect without --listen or --ttl")
			}
		})
		if err = s.Resident(ctx, *connect, *ready); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(ctx, *lifetime)
	defer cancel()
	if *connect != "" {
		if *addr != "127.0.0.1:0" {
			log.Fatal("choose either listen or connect")
		}
		*addr = *connect
	}
	if err = s.Serve(ctx, *addr, *ready, *connect != ""); err != nil {
		log.Fatal(err)
	}
}
