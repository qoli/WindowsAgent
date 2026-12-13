package watchdog

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// Read the scheduler's own single definition snapshot. Neither task XML nor
// action arguments or account identifiers are copied into status or logs.
func verifyTaskDefinition(data string, request RecoveryRequest, owns func(string) (bool, error)) error {
	var task struct {
		XMLName     xml.Name `xml:"Task"`
		Description string   `xml:"RegistrationInfo>Description"`
		Principals  []struct {
			User  string `xml:"UserId"`
			Logon string `xml:"LogonType"`
		} `xml:"Principals>Principal"`
		Actions struct {
			Items []struct {
				XMLName xml.Name
				Command string `xml:"Command"`
			} `xml:",any"`
		} `xml:"Actions"`
	}
	d := xml.NewDecoder(strings.NewReader(data))
	d.CharsetReader = func(charset string, r io.Reader) (io.Reader, error) {
		// COM already converted the UTF-16 BSTR to a Go string.
		if strings.EqualFold(charset, "utf-16") {
			return r, nil
		}
		return nil, fmt.Errorf("unsupported scheduler XML encoding")
	}
	if err := d.Decode(&task); err != nil {
		return fmt.Errorf("read registered task definition: %w", err)
	}
	if task.Description != request.ExpectedTaskDescription {
		return fmt.Errorf("%w: description mismatch", errTaskIdentity)
	}
	if len(task.Actions.Items) != 1 || task.Actions.Items[0].XMLName.Local != "Exec" {
		return fmt.Errorf("%w: expected one executable action", errTaskIdentity)
	}
	command := task.Actions.Items[0].Command
	if !isWindowsAbsolutePath(command) || executableKey(command) != executableKey(request.ExecutablePath) {
		return fmt.Errorf("%w: executable mismatch", errTaskIdentity)
	}
	if len(task.Principals) != 1 || task.Principals[0].User == "" {
		return fmt.Errorf("%w: expected one account", errTaskIdentity)
	}
	p := task.Principals[0]
	if request.RequireInteractiveSession && p.Logon != "InteractiveToken" {
		return fmt.Errorf("%w: task requires interactive logon", errTaskIdentity)
	}
	match, err := owns(p.User)
	if err != nil {
		return fmt.Errorf("resolve scheduled task account: %w", err)
	}
	if !match {
		return fmt.Errorf("%w: account mismatch", errTaskIdentity)
	}
	return nil
}

func verifyProcessBeforeMutation(r RecoveryRequest, stopping bool, session uint32, current []ProcessInfo) error {
	if r.RequireInteractiveSession && session == 0 {
		return fmt.Errorf("%w: watchdog is outside the interactive session", errTaskIdentity)
	}
	if !stopping {
		if len(current) != 0 {
			return fmt.Errorf("%w: process already exists before start", errTaskIdentity)
		}
		return nil
	}
	if len(current) != 1 || r.ObservedPID == 0 || current[0].PID != r.ObservedPID {
		return fmt.Errorf("%w: running process changed before stop", errTaskIdentity)
	}
	if r.RequireInteractiveSession && current[0].SessionID != session {
		return fmt.Errorf("%w: interactive session mismatch", errTaskIdentity)
	}
	return nil
}
