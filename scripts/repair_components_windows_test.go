//go:build windows

package installerscripts

import (
	"context"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/assistpowershell"
)

//go:embed repair-windows-components.ps1
var repairCoordinator string

//go:embed tests/repair-components-fixture.ps1
var repairFixture string

// Exercise the production file transitions and task checks in a private
// directory. The fixture shadows the scheduler and never calls live services.
func TestRepairComponentTransactions(t *testing.T) {
	begin := strings.Index(repairCoordinator, "function Get-Digest")
	end := strings.Index(repairCoordinator, "$mutating = $false")
	if begin < 0 || end <= begin {
		t.Fatal("missing repair function boundaries")
	}
	script := strings.Replace(repairFixture, "# REPAIR_FUNCTIONS", repairCoordinator[begin:end], 1)
	path := filepath.Join(t.TempDir(), "fixture.ps1")
	if err := os.WriteFile(path, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd, err := assistpowershell.File(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "repair transactions verified") {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
}
