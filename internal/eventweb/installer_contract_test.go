package eventweb

import (
	"os"
	"strings"
	"testing"
)

func TestInstallerPreservesWindowlessInteractiveLoopbackContract(t *testing.T) {
	data, err := os.ReadFile("../../scripts/install-windows-event-web.ps1")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, required := range []string{
		`[string]$WebListen = "127.0.0.1:8790"`,
		`[ValidateSet("WatchdogManaged", "Standalone")]`,
		`[string]$StartupMode = "WatchdogManaged"`,
		`if ($StartupMode -eq "Standalone")`,
		`$settingsArguments.RestartCount = 3`,
		`$taskArguments.Trigger = New-ScheduledTaskTrigger -AtLogOn`,
		`Event Web executable must use PE Windows GUI subsystem 2`,
		`New-ScheduledTaskPrincipal -UserId $identity -LogonType Interactive -RunLevel Limited`,
		`if ($process.MainWindowHandle -ne 0)`,
		`event-api.token`,
		`"--event-token-file", (ConvertTo-NativeQuotedArgument $eventTokenFile)`,
		`Assert-EventListen -Value $EventListen`,
		`Assert-WebListen -Value $WebListen`,
		`WebListen must use loopback or an RFC1918 private LAN address`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("installer is missing contract fragment %q", required)
		}
	}
	if strings.Contains(script, "New-NetFirewallRule") {
		t.Fatal("installer must not expose the Event Web listener or alter Windows Firewall")
	}
	for _, forbidden := range []string{"web-token-file", "web_token_file", "webToken", "event-web-api.token", "RandomNumberGenerator"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("installer must not create or configure a browser token: %q", forbidden)
		}
	}
}
