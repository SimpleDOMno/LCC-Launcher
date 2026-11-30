package main

import "os"

func main() {
	if cli.finishUninstall != "" {
		runFinishUninstall(cli.finishUninstall, cli.purge, cli.quiet)
		os.Exit(0)
	}
	if err := runLauncher(); err != nil {
		showStartupError(err)
	}
}
