package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"gide/internal/mcpconfig"
)

// runMCP implements the `gide mcp` subcommands: a read-only view of the
// MCP tool registry declared in `.gide/mcp.json` / `~/.gide/mcp.json`
// (P4-3). Cortado never spawns these servers; the registry exists so AI
// assistants can discover external MCP tools (ADR-0009).
func runMCP(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: gide mcp list|validate [project]")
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
		return listMCP(ctx, project, stdout)
	case "validate":
		if err := listMCP(ctx, project, stdout); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "mcp registry: OK")
		return nil
	default:
		return fmt.Errorf("unknown mcp subcommand %q (want list or validate)", args[0])
	}
}

// listMCP prints the merged registry. Environment VALUES are never printed
// (secrets); only key names are counted.
func listMCP(ctx context.Context, project string, stdout io.Writer) error {
	servers, err := mcpconfig.Load(project)
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		fmt.Fprintln(stdout, "no MCP servers registered")
		return nil
	}
	for _, server := range servers {
		args := ""
		if len(server.Args) > 0 {
			args = " " + quoteArgs(server.Args)
		}
		env := ""
		if len(server.Env) > 0 {
			env = fmt.Sprintf(" env={%d keys}", len(server.Env))
		}
		// Mark project-level entries: they shadow user-level entries with
		// the same name and come from the opened repository, which may be
		// less trusted than the user's own registry.
		marker := ""
		if server.Level == "project" {
			marker = " [project]"
		}
		fmt.Fprintf(stdout, "%s%s: %s%s%s\n", server.Name, marker, server.Command, args, env)
	}
	return nil
}

// quoteArgs renders command arguments shell-safely for display.
func quoteArgs(args []string) string {
	quoted := make([]string, len(args))
	for index, arg := range args {
		quoted[index] = fmt.Sprintf("%q", arg)
	}
	return strings.Join(quoted, " ")
}
