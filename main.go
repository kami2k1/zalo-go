// Command zalo-go starts the desktop application.
package main

import "zalo-go/internal/desktop"

// Set by build.ps1. Keep the original linker flags for source builds.
var (
	buildID     = "development"
	buildCommit string
)

func main() {
	desktop.Run(buildID, buildCommit)
}
