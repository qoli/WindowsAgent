//go:build darwin || linux

package qwen4

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStrataReaderChild(t *testing.T) {
	mode := os.Getenv("QWEN4_STRATA_TEST_CHILD")
	if mode == "" {
		return
	}
	fmt.Println("READY 2048 own")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 3 || fields[0] != "ENC" || fields[2] != "/dev/fd/1" {
			os.Exit(2)
		}
		if mode == "reject" {
			fmt.Println("ERR invalid")
			continue
		}
		data, err := os.ReadFile(fields[1])
		if err != nil || len(data) != len("P6\n32 32\n255\n")+32*32*3 {
			os.Exit(3)
		}
		if mode == "simulate" {
			switch data[len(data)-1] {
			case 150:
				time.Sleep(60 * time.Millisecond)
			case 200:
				os.Exit(4)
			case 201:
				fmt.Print("SVE1")
				os.Exit(5)
			case 202:
				time.Sleep(15 * time.Second)
			}
		}
		_ = binary.Write(os.Stdout, binary.LittleEndian, []int32{0x31455653, 1, 1, 1, 2048})
		features := make([]byte, 2048*4)
		features[0] = data[len(data)-1]
		if mode == "nan" {
			binary.LittleEndian.PutUint32(features, 0x7fc00000)
		}
		_, _ = os.Stdout.Write(features)
		if mode == "badgrid" {
			fmt.Println("OK 1 2 1 9")
		} else {
			fmt.Println("OK 1 1 1 9")
		}
	}
	os.Exit(0)
}

func TestStrataVisionWire(t *testing.T) {
	for _, mode := range []string{"valid", "reject", "nan", "badgrid"} {
		t.Run(mode, func(t *testing.T) {
			p := simulatedPlan(t, "language")
			p.vision.env = []string{"QWEN4_STRATA_TEST_CHILD=" + mode}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			n, err := p.Start(ctx, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			dir := n.pipe.dir
			defer func() {
				n.Close()
				if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
					t.Error("leaked FIFO")
				}
			}()
			for i := byte(1); i <= 4; i++ {
				err = n.prepare(ctx, 1, 1, []byte{i, 0, 0, 0})
				if mode != "valid" {
					if !errors.Is(err, ErrVision) || ctx.Err() != nil {
						t.Fatal(err)
					}
					return
				}
				if err != nil || n.features[20] != i {
					t.Fatalf("frame %d: %v", i, err)
				}
			}
		})
	}
}
