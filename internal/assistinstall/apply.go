// Package assistinstall wraps the repository-owned Windows installers for one
// verified install or repair requested through an operator-approved setup session.
package assistinstall

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/bootstrap"
)

//go:embed install.ps1
var installerScript string

//go:embed verify_runtime.ps1
var verifyRuntimeScript string

type Request struct {
	Operation            Operation
	StageDir             string
	CatalogPath          string
	DataDir              string
	WatchdogStartAtLogon bool
	EnableSFTP           bool
	ExpectedOffer        string
}

type Operation string

const (
	OperationInstall Operation = "install"

	OperationRepair Operation = "repair"
)

func Apply(ctx context.Context, request Request) error {
	switch request.Operation {
	case OperationInstall, OperationRepair:
	default:
		return fmt.Errorf("unsupported setup operation %q", request.Operation)
	}
	if request.StageDir == "" || !filepath.IsAbs(request.StageDir) {
		return errors.New("release stage directory must be absolute")
	}
	if request.CatalogPath == "" || !filepath.IsAbs(request.CatalogPath) {
		return errors.New("release catalog path must be absolute")
	}
	if request.DataDir == "" || !filepath.IsAbs(request.DataDir) {
		return errors.New("install data directory must be absolute")
	}
	expectedCatalogPath := filepath.Join(filepath.Clean(request.StageDir), "windowsagent-release.json")
	if filepath.Clean(request.CatalogPath) != expectedCatalogPath {
		return errors.New("release catalog must be windowsagent-release.json inside the staging directory")
	}
	catalog, err := bootstrap.Verify(request.StageDir)
	if err != nil {
		return err
	}
	offer := bootstrap.Offer{Protocol: bootstrap.Protocol, Operation: string(request.Operation), EnableSFTP: request.EnableSFTP, Catalog: catalog}
	if err := offer.Validate(); err != nil {
		return err
	}
	if offer.Digest() != request.ExpectedOffer {
		return errors.New("runtime differs from approved setup offer")
	}
	return runInstaller(ctx, request, installerScript)
}
