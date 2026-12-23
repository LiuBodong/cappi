package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/LiuBodong/cappi/internal/config"
	"github.com/LiuBodong/cappi/internal/mcp"
)

func newMCPCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "mcp", Short: "Manage MCP servers"}
	var local bool
	save := func(name string, cfg *mcp.ServerConfig) error {
		home, err := config.Home()
		if err != nil {
			return err
		}
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		return mcp.SaveServer(mcp.Path(home, cwd, local), name, cfg)
	}
	var cfg mcp.ServerConfig
	var env, headers []string
	var tokenVar string
	add := &cobra.Command{
		Use:   "add <server> [options] [-- <command> [args...]]",
		Short: "Add or replace a server", Args: cobra.MinimumNArgs(1),
	}
	add.RunE = func(cmd *cobra.Command, args []string) error {
		switch cmd.ArgsLenAtDash() {
		case 1:
			if len(args) < 2 {
				return errors.New("missing executable after --")
			}
			cfg.Command = args[1]
			cfg.Args = args[2:]
		case -1:
			if len(args) != 1 {
				return errors.New("place -- before the stdio executable")
			}
		default:
			return errors.New("expected one server name before --")
		}
		var err error
		cfg.Env, err = parsePairs(env)
		if err != nil {
			return err
		}
		cfg.Headers, err = parsePairs(headers)
		if err != nil {
			return err
		}
		if tokenVar != "" {
			cfg.Headers["Authorization"] = "Bearer ${" + tokenVar + "}"
		}
		return save(args[0], &cfg)
	}
	add.Flags().BoolVarP(&local, "local", "l", false, "edit the project .cappi/mcp.json")
	add.Flags().StringVar(&cfg.URL, "url", "", "streamable HTTP endpoint")
	add.Flags().StringVar(&cfg.Cwd, "cwd", "", "stdio server working directory")
	add.Flags().StringArrayVar(&env, "env", nil, "stdio environment KEY=VALUE (repeatable)")
	add.Flags().StringArrayVar(&headers, "header", nil, "HTTP header KEY=VALUE (repeatable)")
	add.Flags().StringVar(&tokenVar, "bearer-token-env-var", "", "environment variable containing the HTTP bearer token")
	remove := &cobra.Command{
		Use: "remove <server>", Short: "Remove a server", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error { return save(args[0], nil) },
	}
	remove.Flags().BoolVarP(&local, "local", "l", false, "edit the project .cappi/mcp.json")
	list := &cobra.Command{
		Use: "list", Short: "Connect and list configured servers and tools", Args: cobra.NoArgs,
	}
	list.RunE = func(cmd *cobra.Command, _ []string) error {
		home, err := config.Home()
		if err != nil {
			return err
		}
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		r := mcp.Open(ctx, home, cwd, version, false)
		defer r.Close()
		fmt.Fprintln(cmd.OutOrStdout(), r.Status())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(r.Warnings()) > 0 {
			return errors.New("MCP configuration or connection failed")
		}
		return nil
	}
	cmd.AddCommand(add, remove, list)
	return cmd
}

func parsePairs(values []string) (map[string]string, error) {
	out := make(map[string]string, len(values))
	for _, pair := range values {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k == "" {
			return nil, errors.New("expected KEY=VALUE")
		}
		out[k] = v
	}
	return out, nil
}
