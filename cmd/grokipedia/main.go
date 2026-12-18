package main

import (
	"github.com/dl-alexandre/Grokipedia-CLI/internal/app"
	"github.com/dl-alexandre/Grokipedia-CLI/internal/cli"
	fleetcmd "github.com/dl-alexandre/Grokipedia-CLI/internal/fleetcmd"
)

var (
	version   = "dev"
	gitCommit = "unknown"
	buildTime = "unknown"
)

func main() {
	(fleetcmd.Config{
		Name: "grokipedia", Version: app.ResolveVersion(version), Repository: "dl-alexandre/Grokipedia-CLI",
		Model: func() any { return &cli.CLI{} },
	}).Start()

	app.Run(version, gitCommit, buildTime)
}
