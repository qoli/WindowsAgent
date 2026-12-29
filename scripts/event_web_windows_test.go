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

//go:embed install-windows-event-web.ps1
var eventWebInstaller string

func TestEventWebInstallerAddresses(t *testing.T) {
	// Exercise the real parameters and validation, stopping before file or task operations.
	options, _, found := strings.Cut(eventWebInstaller, "$sourceExecutable =")
	if !found || !strings.Contains(options, "Assert-WebListen -Value $WebListen") {
		t.Fatal("missing Event Web installer option validation")
	}
	script := "$ErrorActionPreference = 'Stop'\nfunction Read-WebOptions {\n" + options + `
    [pscustomobject]@{ Listen=$WebListen; Address=$webAddress; Probe=$webProbe }
}
$default = Read-WebOptions -ExecutablePath unused
if ($default.Listen -cne '0.0.0.0:8790' -or $default.Probe -cne '127.0.0.1:8790' -or
    $default.Address -cne ([Environment]::MachineName.ToLowerInvariant() + ':8790')) {
    throw 'incorrect default Web endpoints'
}
$custom = Read-WebOptions -ExecutablePath unused -WebListen '0.0.0.0:9100'
if ($custom.Probe -cne '127.0.0.1:9100' -or $custom.Address -cne ([Environment]::MachineName.ToLowerInvariant() + ':9100')) {
    throw 'incorrect custom Web port'
}
foreach ($address in '127.0.0.1:8790','192.168.2.99:8790','100.64.1.2:8790','192.0.2.10:65535') {
    $web = Read-WebOptions -ExecutablePath unused -WebListen $address
    if ($web.Listen -cne $address -or $web.Address -cne $address -or $web.Probe -cne $address) {
        throw "changed an explicit Web address: $address"
    }
}
foreach ($address in '0.0.0.0:8788','0.0.0.0:8795','127.0.0.1:8795',':8790','0.0.0.0:0',
                     '0.0.0.0:65536','0.0.0.0:080','[::]:8790','010.1.2.3:8790','256.1.2.3:90','localhost:8790') {
    try { Read-WebOptions -ExecutablePath unused -WebListen $address } catch { continue }
    throw "accepted invalid or conflicting Web endpoint: $address"
}
try { Read-WebOptions -ExecutablePath unused -EventListen '0.0.0.0:8788' } catch { exit 0 }
throw 'accepted a wildcard for the internal Event Stream'
`
	path := filepath.Join(t.TempDir(), "event-web-options.ps1")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd, err := assistpowershell.File(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Event Web installer options: %v\n%s", err, output)
	}
}
