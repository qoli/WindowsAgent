// Package installerscripts exposes the repository-owned Windows installers to
// local installation and recovery. Harness and GUI share the same scripts.
package installerscripts

import _ "embed"

//go:embed install-windows-capture-agent.ps1
var InstallWindowsCaptureAgent string

//go:embed install-windows-sftp.ps1
var InstallWindowsSFTP string

//go:embed install-windows-watchdog.ps1
var InstallWindowsWatchdog string

//go:embed deploy-windows-binaries.ps1
var DeployWindowsBinaries string
