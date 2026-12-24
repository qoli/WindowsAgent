package watchdog

import (
	"os"
	"strings"
	"testing"
)

func TestObservationProcessInstallerCreatesWatchdogOwnedResidentTasks(t *testing.T) {
	data, err := os.ReadFile("../../scripts/install-windows-observation-processes.ps1")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	if strings.Contains(script, "EliteDangerous64.exe") || strings.Count(script, `"--rule-id", (ConvertTo-NativeQuotedArgument $RuleId)`) != 2 {
		t.Fatal("both observation tasks must use the selected Rule")
	}
	for _, required := range []string{
		`[string]$RuleId,`,
		`$recording.frameTap.name -cne $visual.evidence.frameTapName`,
		`$EvidenceTaskName = "gameGuide Windows Evidence Recorder"`,
		`$VisualLogTaskName = "gameGuide Windows Visual Log"`,
		`$evidenceDescription = "gameGuide independent resident Evidence control service; interactive-user session required"`,
		`$visualLogDescription = "gameGuide independent passive Visual Log producer; interactive-user session required"`,
		`-PreviousDescriptions @("gameGuide independent finite Evidence recorder; interactive-user session required")`,
		`"gameGuide independent resident Visual Log control service; interactive-user session required"`,
		`"gameGuide independent on-demand Visual Log; interactive-user session required"`,
		`"--status-listen", $VisualLogListen`,
		`"--status-token-file", (ConvertTo-NativeQuotedArgument $visualLogToken)`,
		`mode = "passive"`,
		`VisualLogModelBaseURL is required for the first installation`,
		`-AllowVisualLogModelBaseURLChange to change it explicitly`,
		`$resolvedModelBaseURL.AbsolutePath -cnotin @("/", "/v1", "/v1/")`,
		`[IO.File]::ReadAllText($modelToken).Trim()`,
		`model_base_url_source = $modelBaseURLResolution.Source`,
		`watchdog_managed = $true`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("observation process installer is missing independent task contract %q", required)
		}
	}
	if strings.Contains(script, "New-ScheduledTaskTrigger") || strings.Contains(script, "RestartCount =") ||
		strings.Contains(script, "RestartInterval =") {
		t.Fatal("observation process installer must leave startup and recovery exclusively to the watchdog")
	}
	if strings.Contains(script, `"--control-listen"`) || strings.Contains(script, `"--control-token-file"`) {
		t.Fatal("passive Visual Log installer must not expose lifecycle control flags")
	}
}

func TestModelAvailabilityDoesNotGateInstallationOrRepair(t *testing.T) {
	for _, name := range []string{"install-windows-observation-processes.ps1", "repair-windows-components.ps1"} {
		data, err := os.ReadFile("../../scripts/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, probe := range []string{"/models", "/chat/completions", "Assert-VisualLogModelEndpoint", "$visual.droppedSamples", "--model-readiness"} {
			if strings.Contains(string(data), probe) {
				t.Fatalf("%s gates passive setup on inference: %s", name, probe)
			}
		}
	}
}
