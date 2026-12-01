package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"quietdesk/server/internal/updater"
)

func runUpdater(ctx context.Context, args []string, stderr io.Writer) error {
	var cfg updater.DaemonConfig
	var tokenFile string
	var healthcheck bool
	flags := flag.NewFlagSet("updater", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&cfg.SocketPath, "docker-socket", envOr("QUIETDESK_DOCKER_SOCKET", "/var/run/docker.sock"), "Docker Engine Unix socket path")
	flags.StringVar(&cfg.IPCDir, "ipc-dir", envOr("QUIETDESK_UPDATER_DIR", updater.DefaultIPCDir), "shared updater IPC directory")
	flags.StringVar(&cfg.AllowedRepo, "allowed-repo", envOr("QUIETDESK_UPDATE_REPO", updater.DefaultImageRepo), "allowlisted container image repository")
	flags.StringVar(&cfg.ComposeProject, "project", os.Getenv("QUIETDESK_COMPOSE_PROJECT"), "optional Compose project name override")
	flags.StringVar(&cfg.TargetService, "target-service", envOr("QUIETDESK_UPDATE_TARGET_SERVICE", "quietdesk-server"), "Compose service name to upgrade")
	flags.StringVar(&cfg.TargetContainer, "target-container", os.Getenv("QUIETDESK_UPDATE_TARGET_CONTAINER"), "optional explicit container name or ID")
	flags.StringVar(&tokenFile, "registry-token-file", os.Getenv("QUIETDESK_UPDATE_TOKEN_FILE"), "optional 0600 registry token file")
	flags.BoolVar(&cfg.AllowLocal, "allow-local", os.Getenv("QUIETDESK_UPDATER_ALLOW_LOCAL") == "true", "allow preloaded local images without remote pull")
	flags.BoolVar(&healthcheck, "healthcheck", false, "verify the updater daemon heartbeat file is fresh and exit")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments for updater")
	}
	if healthcheck {
		var status updater.DaemonStatus
		if err := updater.ReadJSON(cfg.IPCDir, updater.StatusFile, &status); err != nil {
			return err
		}
		if !status.IsOnline(time.Now()) {
			return errors.New("updater daemon heartbeat is stale")
		}
		return nil
	}
	if strings.TrimSpace(tokenFile) != "" {
		info, err := os.Lstat(tokenFile)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4096 {
			return errors.New("registry token file must be a regular file with mode 0600")
		}
		data, err := os.ReadFile(tokenFile)
		if err != nil {
			return errors.New("cannot read registry token file")
		}
		cfg.RegistryToken = strings.TrimSpace(string(data))
	}
	cfg.Logger = slog.New(slog.NewJSONHandler(stderr, nil))
	return updater.RunDaemon(ctx, cfg)
}
