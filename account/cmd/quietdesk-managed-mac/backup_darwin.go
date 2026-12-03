package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/managed/backup"
	"quietdesk/account/wire"
)

func runBackup(ctx context.Context, dir string, state enrollment, args []string, output io.Writer, confirm func(backup.Request) error) error {
	req := backup.Request{Action: args[0], StateDir: dir, Version: state.Version, Machine: state.Identity.UUID}
	switch {
	case args[0] == "backup" && len(args) == 4:
		req.Target, req.Store, req.Source = args[1], args[2], args[3]
	case args[0] == "restore" && len(args) == 6:
		req.Target, req.Store, req.Snapshot, req.File = args[1], args[2], args[3], args[4]
		if !filepath.IsAbs(args[5]) || filepath.Clean(args[5]) != args[5] || args[5] == "/" {
			return errors.New("choose a clean absolute path for a new file")
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(args[5]))
		if err != nil {
			return err
		}
		req.Destination = filepath.Join(parent, filepath.Base(args[5]))
		if err := confirm(req); err != nil {
			return err
		}
	default:
		return errors.New("usage: backup TARGET_UUID TARGET_FOLDER SOURCE_FOLDER | restore TARGET_UUID TARGET_FOLDER SNAPSHOT_UUID RELATIVE_FILE NEW_ABSOLUTE_FILE")
	}
	k, err := openKernel(dir, state.StorageKey)
	if err != nil {
		return err
	}
	defer k.Close()
	result, err := backup.Run(ctx, req, func(callCtx context.Context, request wire.ManagedBackupRequest) (wire.ManagedBackupGrant, error) {
		callCtx, cancel := context.WithTimeout(callCtx, 12*time.Second)
		defer cancel()
		grant, err := k.AuthorizeManagedBackup(callCtx, state.Identity, request)
		if err != nil {
			return grant, kernel.PublicError(err)
		}
		return grant, nil
	})
	if result.Path != "" {
		return errors.Join(err, json.NewEncoder(output).Encode(result))
	}
	return err
}

func confirmRestore(req backup.Request) error {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("each restore requires confirmation in an interactive terminal")
	}
	defer tty.Close()
	if _, err := fmt.Fprintf(tty, "Restore %q from snapshot %s in %q to new file %q? Type RESTORE to confirm: ",
		req.File, req.Snapshot, req.Store, req.Destination); err != nil {
		return err
	}
	reply, err := bufio.NewReader(io.LimitReader(tty, 32)).ReadString('\n')
	if err != nil || strings.TrimSpace(reply) != "RESTORE" {
		return errors.New("restore cancelled")
	}
	return nil
}
