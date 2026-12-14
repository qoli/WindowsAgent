package observationapi

import "testing"

func TestFileDecodeIsNotAnObserverOperation(t *testing.T) {
	if OperationAllowed(NamespaceFile, "decode") {
		t.Fatal("legacy file.decode remains available")
	}
	if !OperationAllowed(NamespaceFile, "openBlob") {
		t.Fatal("generic file.openBlob is unavailable")
	}
	if !OperationAllowed(NamespaceFile, "list") {
		t.Fatal("generic bounded file.list is unavailable")
	}
}

func TestFileJSONLinesIsAnObserverOperation(t *testing.T) {
	if !OperationAllowed(NamespaceFile, "readJsonLines") {
		t.Fatal("readJsonLines must be an allowed bounded file observation")
	}
}

func TestScreenSurfaceIsOnlyBoundedRegionRead(t *testing.T) {
	if !OperationAllowed(NamespaceScreen, "readRegion") || !OperationAllowed(NamespaceScreen, "readRegions") {
		t.Fatal("bounded screen reads are unavailable")
	}
	for _, operation := range []string{"capture", "findCompass", "readScreen"} {
		if OperationAllowed(NamespaceScreen, operation) {
			t.Fatalf("game-specific or unbounded screen operation %q is available", operation)
		}
	}
}
