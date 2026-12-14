package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/qoli/WindowsAgent/internal/assistbackend"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if len(os.Args) == 2 && os.Args[1] == "--pair" {
		if err := assistbackend.Pair(ctx, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	helperCtx, helperCancel := context.WithTimeout(ctx, 12*time.Minute)
	defer helperCancel()
	if helper, err := assistbackend.RunElevatedHelper(helperCtx, os.Args[1:]); helper {
		if err != nil {
			assistbackend.ShowInstallFailure(err)
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	request, err := assistbackend.DecodeRequest(os.Stdin)
	emitter := assistbackend.NewEmitter(os.Stdout, request)
	if err != nil {
		_ = assistbackend.EmitRequestError(emitter, fmt.Errorf("invalid request: %w", err))
		os.Exit(2)
	}
	if err := assistbackend.Execute(ctx, request, emitter); err != nil {
		_ = assistbackend.EmitError(emitter, err)
		os.Exit(1)
	}
}
