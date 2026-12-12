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

	"github.com/qoli/WindowsAgent/internal/poe2profile"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:0", "explicit private or loopback IP:port")
	connect := flag.String("connect", "", "serve one outbound connection to this private Harness IP:port")
	ready := flag.String("ready-file", "", "new public pairing metadata file (default stdout)")
	lifetime := flag.Duration("ttl", 30*time.Minute, "session lifetime, maximum 8h")
	hash := flag.String("token-sha256", "", "SHA-256 of the Harness pairing secret")
	digest := flag.Bool("digest", false, "print the reviewed Skill bundle SHA-256 and exit")
	flag.Parse()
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
