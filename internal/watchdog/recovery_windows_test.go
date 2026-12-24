//go:build windows

package watchdog

import (
	"errors"
	"testing"

	"github.com/whiteboxsolutions/go-ole"
)

func TestMissingScheduledTaskRequiresFileNotFound(t *testing.T) {
	if !missingScheduledTask(ole.NewError(0x80070002)) {
		t.Fatal("GetTask file-not-found was not recognized")
	}
	for _, err := range []error{
		errors.New("The system cannot find the file specified"),
		ole.NewErrorWithDescription(0x80070005, "missing"),
		ole.NewError(0x800706ba),
		ole.NewError(0x80020009),
	} {
		if missingScheduledTask(err) {
			t.Fatalf("treated an unconfirmed lookup as a missing registration: %T", err)
		}
	}
}
