package wire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
)

type ManagedHealthGrant struct {
	Epoch         string `json:"epoch"`
	InventoryHash string `json:"inventoryHash,omitempty"`
}

type ManagedHealthSample struct {
	Epoch       string            `json:"epoch"`
	CollectedAt int64             `json:"collectedAt"`
	DiskFree    *int              `json:"diskFreePercent"`
	Inventory   *ManagedInventory `json:"inventory,omitempty"`
}

type ManagedInventory struct {
	Platform     string `json:"platform"`
	Architecture string `json:"architecture"`
	LogicalCPUs  int    `json:"logicalCPUs"`
	OSVersion    string `json:"osVersion,omitempty"`
	AgentVersion string `json:"agentVersion,omitempty"`
}

var inventoryVersion = regexp.MustCompile(`^[0-9]{1,8}(\.[0-9]{1,8}){0,3}$`)

func (i ManagedInventory) Valid() bool {
	return (i.Platform == "darwin" || i.Platform == "windows") &&
		(i.Architecture == "amd64" || i.Architecture == "arm64") &&
		i.LogicalCPUs > 0 && i.LogicalCPUs <= 4096 &&
		(i.OSVersion == "" || inventoryVersion.MatchString(i.OSVersion)) &&
		(i.AgentVersion == "" || inventoryVersion.MatchString(i.AgentVersion))
}

func (i ManagedInventory) Encode() (string, string) {
	body, _ := json.Marshal(i)
	digest := sha256.Sum256(body)
	return string(body), hex.EncodeToString(digest[:])
}
