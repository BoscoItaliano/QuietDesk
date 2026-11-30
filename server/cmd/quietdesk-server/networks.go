package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/keys"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/server"
)

type networkOptions struct {
	control, management string
	name                string
	maxAccounts         int
	maxNodes            int
	expires             int64
}

func (o *networkOptions) flags(f *flag.FlagSet, ensure bool) {
	f.StringVar(&o.control, "control-url", "", "public HTTPS client control URL")
	f.StringVar(&o.management, "management-url", "", "internal Headscale management URL")
	if ensure {
		f.StringVar(&o.name, "name", "公共网络", "display name for the public network")
		f.IntVar(&o.maxAccounts, "max-accounts", 100, "maximum accounts assigned to this instance")
		f.IntVar(&o.maxNodes, "max-nodes", 1000, "maximum nodes in this instance")
		f.Int64Var(&o.expires, "key-expires-at", 0, "management API key expiration as Unix seconds")
	}
}

// bootstrapNetwork is available to the operator who can open the server database with its master key.
func bootstrapNetwork(ctx context.Context, command string, opts networkOptions, ring keys.Ring, stdin io.Reader, stdout io.Writer) error {
	control, err := headscale.Origin(opts.control)
	if err != nil || !strings.HasPrefix(control, "https://") {
		return errors.New("--control-url must be a public HTTPS control URL")
	}
	var management string
	effective := control
	if opts.management != "" {
		management, err = headscale.Origin(opts.management)
		if err != nil {
			return err
		}
		effective = management
	}
	service := server.NewServices(ring.DB, ring, server.Options{Lifecycle: ctx}, nil).Lines
	existing, err := service.ListInstances(ctx)
	if err != nil {
		return err
	}
	for _, item := range existing {
		origin := item.ManagementURL
		if origin == "" {
			origin = item.ControlURL
		}
		if item.ControlURL != control && origin != effective {
			continue
		}
		if item.ControlURL != control || origin != effective {
			return lines.ErrManagementOrigin
		}
		if command == "networks-ensure" {
			if _, err := service.CheckInstance(ctx, item.ID); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintln(stdout, "present")
		return err
	}
	if command == "networks-status" {
		_, err := fmt.Fprintln(stdout, "absent")
		return err
	}

	raw, err := io.ReadAll(io.LimitReader(stdin, 515))
	defer clear(raw)
	if err != nil || len(raw) == 515 {
		return errors.New("cannot read the Headscale API key from standard input")
	}
	key := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if key == "" {
		return errors.New("a Headscale API key is required on standard input for a new instance")
	}
	cfg := lines.InstanceConfig{Instance: lines.Instance{
		Name: opts.name, ControlURL: control, ManagementURL: management,
		MaxAccounts: opts.maxAccounts, MaxNodes: opts.maxNodes, Isolation: lines.Explicit, Enabled: true,
	}, APIKey: key}
	if opts.expires != 0 {
		if opts.expires <= ring.Clock.Now().Unix() {
			return errors.New("--key-expires-at must be in the future")
		}
		cfg.APIKeyExpiresAt = &opts.expires
	}
	if _, err := service.UpsertInstance(ctx, cfg, false); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, "present")
	return err
}
