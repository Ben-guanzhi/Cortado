package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"gide/internal/pluginregistry"
)

// runPlugin implements the `gide plugin` subcommands: a read-only view of
// the process-external plugin registry declared in
// `.gide/extensions.json` / `~/.gide/extensions.json` (P4-2). Cortado
// spawns the whitelisted commands at startup; the registry exists so users
// can audit what will be executed (ADR-0011).
func runPlugin(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: gide plugin list|validate [project]")
	}
	project := "."
	if len(args) > 1 {
		absolute, err := resolveProjectPath(args[1])
		if err != nil {
			return err
		}
		project = absolute
	}
	switch args[0] {
	case "list":
		return listPlugins(ctx, project, stdout)
	case "validate":
		if err := listPlugins(ctx, project, stdout); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "plugin registry: OK")
		return nil
	default:
		return fmt.Errorf("unknown plugin subcommand %q (want list or validate)", args[0])
	}
}

// listPlugins prints the merged registry. Environment VALUES are never
// printed (secrets); only key names are counted.
func listPlugins(ctx context.Context, project string, stdout io.Writer) error {
	extensions, err := pluginregistry.Load(project)
	if err != nil {
		return err
	}
	if len(extensions) == 0 {
		fmt.Fprintln(stdout, "no plugins registered")
		return nil
	}
	for _, extension := range extensions {
		args := ""
		if len(extension.Args) > 0 {
			args = " " + quoteArgs(extension.Args)
		}
		env := ""
		if len(extension.Env) > 0 {
			env = fmt.Sprintf(" (%d env keys)", len(extension.Env))
		}
		fmt.Fprintf(stdout, "%s: %s%s%s\n", extension.Name, extension.Command, args, env)
	}
	return nil
}
