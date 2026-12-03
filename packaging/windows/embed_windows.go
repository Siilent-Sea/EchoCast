//go:build windows

package packaging

import _ "embed"

//go:embed EchoCastTray.ps1
var TrayScript string
