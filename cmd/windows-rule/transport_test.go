package main

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/qoli/WindowsAgent/internal/ruledeploy"
)

func TestExecutionFailureKeepsTypedResult(t *testing.T) {
	var v terminal
	code := 1
	v.InvocationID = "act_fixture"
	v.State = "COMPLETED"
	v.Output.ExitCode = &code
	v.Output.Stdout.Text = `{"error":{"code":"rule_deployment_conflict","message":"changed"},"result":{"state":"CONFLICT"}}`
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	term, err := completion(append([]byte("sftp> put fixture\n"), b...))
	var detail *installerError
	if !errors.Is(err, ruledeploy.ErrConflict) || !errors.As(err, &detail) || detail.receipt.State != ruledeploy.Conflict || term.InvocationID != v.InvocationID {
		t.Fatal(term, err)
	}
	if _, err = parse([]string{"reconcile", "--transaction", "../outside"}); err == nil {
		t.Fatal("invalid transaction accepted")
	}
}
