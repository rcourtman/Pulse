//go:build linux && !release

// Local development host administration. Never invoked by the remote agent.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/dockeragent"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if os.Geteuid() != 0 || !featurerelease.DockerNetworkUpdate() {
		return errors.New("requires root and a development build")
	}
	usage := errors.New("use enroll --runtime FILE --probe FILE with Docker stopped, or recover --state-dir DIR [--restore REVIEW]")
	if len(args) < 1 {
		return usage
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	switch args[0] {
	case "enroll":
		runtime := fs.String("runtime", "", "trusted pulse-gluetun-runtime executable")
		probe := fs.String("probe", "", "operator-selected IPv4 address and TLS server name file")
		if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *runtime == "" || *probe == "" {
			return usage
		}
		if err := enroll("/", *runtime, *probe, validateDaemon); err != nil {
			return err
		}
		fmt.Println("Host runtime registered. Start Docker and verify the default runtime. Enroll clients separately in their templates. Restart policies are unchanged.")
		return nil
	case "recover":
		dir := fs.String("state-dir", "", "absolute local agent state directory")
		confirm := fs.String("restore", "", "fingerprint from a fresh review")
		if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *dir == "" {
			return usage
		}
		ctx, cancel := context.WithTimeout(context.Background(), 21*time.Minute)
		defer cancel()
		return dockeragent.RecoverGluetun(ctx, *dir, *confirm, os.Stdout)
	}
	return usage
}
