//go:build !windows

package assistbackend

import (
	"context"
	"errors"

	"github.com/qoli/WindowsAgent/internal/bootstrap"
)

func elevate(context.Context, string, bootstrap.Offer) error {
	return errors.New("setup requires Windows")
}

func ShowInstallFailure(error) {}
