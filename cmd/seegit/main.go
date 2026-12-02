package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/security"
	"github.com/SeeHy-Labs/seegit/internal/updater"
)

// Build-time metadata populated via -ldflags.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

const (
	ExitOK             = 0
	ExitGeneral        = 1
	ExitAuth           = 2
	ExitNetwork        = 3
	ExitGitUnavailable = 4
	ExitOutputConflict = 5
)

// ExitCode maps an error returned by the CLI to the documented process exit code:
//
//	0: ok
//	1: usage / validation / general error
//	2: authentication failure
//	3: network or host error
//	4: Git missing or too old
//	5: output folder conflict
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	switch {
	case errors.Is(err, engine.ErrAuthFailed):
		return ExitAuth
	case errors.Is(err, engine.ErrNetworkFailed):
		return ExitNetwork
	case errors.Is(err, engine.ErrGitNotFound), errors.Is(err, engine.ErrGitTooOld):
		return ExitGitUnavailable
	case errors.Is(err, engine.ErrOutputConflict):
		return ExitOutputConflict
	default:
		return ExitGeneral
	}
}

func main() {
	_ = updater.CleanupOldBinary("")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd := NewRootCmd(RootOptions{
		BinName: DefaultBinName,
		BuildInfo: BuildInfo{
			Version: version,
			Commit:  commit,
			Date:    date,
		},
	})

	if err := cmd.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "error: %s\n", security.RedactSecrets(err.Error()))
		os.Exit(ExitCode(err))
	}
}
