package main

import (
	"fmt"
	"os"

	csm "github.com/sivert-io/cs2-server-manager/src/internal/csm"
)

// flagHelp are the commands whose own flag set prints their help for -h. Only commands that parse
// their flags before doing anything else belong here.
var flagHelp = map[string]bool{
	"setup-host": true, "cleanup-all": true, "extract-map-data": true, "status": true, "debug": true,
}

// wantsHelp reports whether -h or --help is anywhere in a command line, so that asking for help
// never runs the command: `csm instance update-game -h` used to start the update. Everything
// after "--", and the command line `csm instance exec N` runs, is not csm's to read.
func wantsHelp(args []string) bool {
	if len(args) > 4 && (args[0] == "instance" || args[0] == "instances") && args[1] == "exec" {
		args = args[:4]
	}
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "-h", "--h", "-help", "--help":
			return true
		}
	}
	return false
}

// printHelpFor prints the help of one command, or csm's own when it has none.
func printHelpFor(command string) {
	switch command {
	case "instance", "instances":
		fmt.Println(instanceUsage)
	case "plugins":
		fmt.Println(pluginsUsage)
	case "link", "unlink", "fleet":
		fmt.Println(linkUsage)
	case "agent":
		fmt.Println(agentUsage)
	case "ci":
		fmt.Print(csm.CIUsage)
	case "license":
		printLicenseUsage(os.Stdout)
	case "updates":
		printUpdatesUsage(os.Stdout)
	case "dedupe-vpk":
		printDedupeVPKUsage(os.Stdout)
	default:
		printUsage()
	}
}
