package eventweb

import (
	"os"
	"strings"
	"testing"
)

func TestInstallerUsesWildcardWebAndLoopbackControl(t *testing.T) {
	data, err := os.ReadFile("../../scripts/install-windows-event-web.ps1")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, required := range []string{
		`[string]$WebListen = "0.0.0.0:8790"`,
		`[string]$HealthListen = "127.0.0.1:8795"`,
		`[string]$EventListen = "127.0.0.1:8788"`,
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
		`"--listen", (ConvertTo-NativeQuotedArgument $WebListen)`,
		`$webProbe = $WebListen -replace '^0\.0\.0\.0:', '127.0.0.1:'`,
		`$webProbe -eq $EventListen -or $webProbe -eq $HealthListen`,
		`"http://" + $webProbe + "/healthz"`,
		`web_listen = $WebListen`,
		`web_url = "http://$webAddress/"`,
		`web_probe_url = "http://$webProbe/healthz"`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("installer is missing contract fragment %q", required)
		}
	}
	if strings.Contains(script, "New-NetFirewallRule") {
		t.Fatal("installer must not alter Windows Firewall")
	}
	for _, forbidden := range []string{"web-token-file", "web_token_file", "webToken", "event-web-api.token", "RandomNumberGenerator"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("installer must not create or configure a browser token: %q", forbidden)
		}
	}
}
