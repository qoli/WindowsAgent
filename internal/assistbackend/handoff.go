package assistbackend

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/qoli/WindowsAgent/internal/assistinstall"
	"github.com/qoli/WindowsAgent/internal/bootstrap"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

var setupID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// The UAC helper takes no paths. It only reads one local stage and delegates
// to the embedded Windows installer after reproducing the approved digest.
func RunElevatedHelper(ctx context.Context, args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	if len(args) != 5 || args[0] != "--apply-bootstrap" || !setupID.MatchString(args[1]) || !ruleinventory.ValidHash(args[2]) ||
		(args[3] != "install" && args[3] != "repair") || (args[4] != "true" && args[4] != "false") {
		return true, errors.New("invalid bootstrap handoff")
	}
	base, err := dataDirectory()
	if err != nil {
		return true, err
	}
	root := filepath.Join(base, "setup")
	if err = ruleinventory.Directory(root); err != nil {
		return true, err
	}
	dir := filepath.Join(root, args[1])
	c, err := bootstrap.Verify(dir)
	if err != nil {
		return true, err
	}
	o := bootstrap.Offer{Protocol: bootstrap.Protocol, Operation: args[3], EnableSFTP: args[4] == "true", Catalog: c}
	if o.Digest() != args[2] {
		return true, errors.New("approved runtime changed before local setup")
	}
	return true, assistinstall.Apply(ctx, assistinstall.Request{
		Operation: assistinstall.Operation(o.Operation), StageDir: dir, CatalogPath: filepath.Join(dir, bootstrap.CatalogFile),
		DataDir: base, WatchdogStartAtLogon: true, EnableSFTP: o.EnableSFTP, ExpectedOffer: args[2],
	})
}

func handoff(id string, o bootstrap.Offer) ([]string, error) {
	if !setupID.MatchString(id) {
		return nil, errors.New("invalid setup ID")
	}
	if err := o.Validate(); err != nil {
		return nil, err
	}
	return []string{"--apply-bootstrap", id, o.Digest(), o.Operation, strconv.FormatBool(o.EnableSFTP)}, nil
}
