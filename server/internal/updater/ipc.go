package updater

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	StatusFile  = "status.json"
	RequestFile = "request.json"

	StateIdle        = "idle"
	StatePulling     = "pulling"
	StateRecreating  = "recreating"
	StateVerifying   = "verifying"
	StateRollingBack = "rolling_back"

	ResultSucceeded  = "succeeded"
	ResultRolledBack = "rolled_back"
	ResultFailed     = "failed"
)

// DaemonStatus is periodically written by quietdesk-updater to status.json.
type DaemonStatus struct {
	UpdatedAt      int64  `json:"updatedAt"`
	ContainerID    string `json:"containerId,omitempty"`
	ContainerName  string `json:"containerName,omitempty"`
	ContainerImage string `json:"containerImage,omitempty"`
	RunningDigest  string `json:"runningDigest,omitempty"`
	AllowedRepo    string `json:"allowedRepo,omitempty"`
	State          string `json:"state"`
	RequestID      string `json:"requestId,omitempty"`
	TargetImage    string `json:"targetImage,omitempty"`
	TargetDigest   string `json:"targetDigest,omitempty"`
	TargetVersion  string `json:"targetVersion,omitempty"`
	Message        string `json:"message,omitempty"`
	LastFinishedAt int64  `json:"lastFinishedAt,omitempty"`
	LastResult     string `json:"lastResult,omitempty"`
}

// IsOnline reports whether the updater daemon heartbeat is fresh.
func (s DaemonStatus) IsOnline(now time.Time) bool {
	if s.UpdatedAt <= 0 {
		return false
	}
	age := now.Unix() - s.UpdatedAt
	return age >= -10 && age <= 30
}

// IsBusy reports whether an upgrade operation is currently executing.
func (s DaemonStatus) IsBusy() bool {
	switch s.State {
	case StatePulling, StateRecreating, StateVerifying, StateRollingBack:
		return true
	default:
		return false
	}
}

// UpgradeRequest is written by quietdesk-server to request.json when a superadmin triggers an upgrade.
type UpgradeRequest struct {
	ID            string `json:"id"`
	RequestedAt   int64  `json:"requestedAt"`
	Actor         string `json:"actor"`
	ImageRepo     string `json:"imageRepo"`
	Digest        string `json:"digest"`
	Tag           string `json:"tag,omitempty"`
	TargetVersion string `json:"targetVersion,omitempty"`
}

func randomHex(bytesLen int) (string, error) {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// WriteAtomicJSON writes a group-writable (0660) JSON file atomically in dir.
func WriteAtomicJSON(dir, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	suffix, err := randomHex(6)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+name+"."+suffix+".tmp")
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0660)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := file.Chmod(0660); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ReadJSON reads a regular non-symlink JSON file up to 64 KiB from dir.
func ReadJSON(dir, name string, out any) error {
	target := filepath.Join(dir, name)
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 64*1024 {
		return errors.New("invalid IPC file")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
