package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/config"
	"github.com/SeeHy-Labs/seegit/internal/engine"
)

func newAuthCmd(opts RootOptions) *cobra.Command {
	authCmd := &cobra.Command{
		Use:   "auth",
		Short: "Manage stored API tokens in the OS keyring",
	}

	var tokenStdin bool
	addCmd := &cobra.Command{
		Use:   "add <github|gitlab|host>",
		Short: "Store a provider or custom HTTPS Git host API token in the OS keyring",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key, label, err := config.NormalizeAuthTarget(args[0])
			if err != nil {
				return err
			}

			if !tokenStdin {
				fmt.Fprintf(cmd.ErrOrStderr(), "Enter token for %s: ", label)
			}

			reader := bufio.NewReader(io.LimitReader(cmd.InOrStdin(), 64*1024))
			line, readErr := reader.ReadString('\n')
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				return fmt.Errorf("read token: %w", readErr)
			}
			token := strings.TrimSpace(line)
			if token == "" {
				return errors.New("token must not be empty")
			}

			if err := opts.secretStore().Set(key, token); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "stored token for %s\n", label)
			return nil
		},
	}
	addCmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read token from standard input without prompting")

	removeCmd := &cobra.Command{
		Use:   "remove <github|gitlab|host>",
		Short: "Remove a stored provider or custom HTTPS Git host API token from the OS keyring",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key, label, err := config.NormalizeAuthTarget(args[0])
			if err != nil {
				return err
			}
			err = opts.secretStore().Delete(key)
			if errors.Is(err, config.ErrSecretNotFound) {
				fmt.Fprintf(cmd.OutOrStdout(), "no stored token found for %s\n", label)
				return nil
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed token for %s\n", label)
			return nil
		},
	}

	statusCmd := &cobra.Command{
		Use:   "status [provider|host]...",
		Short: "Show active authentication sources and CLI helper status",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			store := opts.secretStore()
			resolver := opts.tokenResolver()
			out := cmd.OutOrStdout()

			getenv := os.Getenv
			if resolver.Getenv != nil {
				getenv = resolver.Getenv
			}

			type authTarget struct {
				key   string
				label string
			}

			var targets []authTarget
			checkGitHub := false
			if len(args) == 0 {
				checkGitHub = true
				for _, provider := range config.SupportedProviders {
					targets = append(targets, authTarget{key: provider, label: provider})
				}
				seen := map[string]struct{}{
					"github": {},
					"gitlab": {},
				}
				cfg := opts.loadConfig()
				for _, repo := range cfg.RecentRepos {
					u, parseErr := url.Parse(strings.TrimSpace(repo))
					if parseErr != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
						continue
					}
					key, label, normErr := config.NormalizeAuthTarget(u.Host)
					if normErr != nil || !strings.HasPrefix(key, config.HostKeyPrefix) {
						continue
					}
					if _, dup := seen[key]; dup {
						continue
					}
					if tok, err := store.Get(key); err == nil && strings.TrimSpace(tok) != "" {
						seen[key] = struct{}{}
						targets = append(targets, authTarget{key: key, label: label})
					}
				}
			} else {
				seen := make(map[string]struct{}, len(args))
				for _, arg := range args {
					key, label, err := config.NormalizeAuthTarget(arg)
					if err != nil {
						return err
					}
					if _, dup := seen[key]; dup {
						continue
					}
					seen[key] = struct{}{}
					if key == "github" {
						checkGitHub = true
					}
					targets = append(targets, authTarget{key: key, label: label})
				}
			}

			var ghStatus engine.CLIAuthStatus
			if checkGitHub {
				ghStatus = engine.ProbeGHAuthStatus(cmd.Context(), resolver)
			}

			envVars := map[string]string{
				"github": "GITHUB_TOKEN",
				"gitlab": "GITLAB_TOKEN",
			}
			for _, t := range targets {
				var sources []string
				envKey := envVars[t.key]
				if envKey != "" && strings.TrimSpace(getenv(envKey)) != "" {
					sources = append(sources, fmt.Sprintf("env (%s)", envKey))
				}
				if t.key == "github" && ghStatus.Authenticated {
					sources = append(sources, "gh CLI")
				}
				if tok, err := store.Get(t.key); err == nil && strings.TrimSpace(tok) != "" {
					sources = append(sources, "keyring")
				}
				if len(sources) == 0 {
					fmt.Fprintf(out, "%s: not configured\n", t.label)
				} else {
					fmt.Fprintf(out, "%s: %s\n", t.label, strings.Join(sources, ", "))
				}
			}
			if checkGitHub {
				fmt.Fprintf(out, "gh: %s\n", ghStatus.Detail)
			}
			return nil
		},
	}

	authCmd.AddCommand(addCmd, removeCmd, statusCmd)
	return authCmd
}
