package managed

import (
	"runtime"
	"time"

	"quietdesk/account/wire"
)

// AgentVersion is set by the managed-service packaging scripts.
var AgentVersion string

func CollectHealth(dir string, grant wire.ManagedHealthGrant) *wire.ManagedHealthSample {
	if grant.Epoch == "" || len(grant.Epoch) > 64 || runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return nil
	}
	version, available, total := healthSystem(dir)
	inventory := wire.ManagedInventory{Platform: runtime.GOOS, Architecture: runtime.GOARCH,
		LogicalCPUs: runtime.NumCPU(), OSVersion: version, AgentVersion: AgentVersion}
	sample := &wire.ManagedHealthSample{Epoch: grant.Epoch, CollectedAt: time.Now().Unix()}
	if total > 0 && available <= total {
		value := int(100 * float64(available) / float64(total))
		sample.DiskFree = &value
	}
	if inventory.Valid() {
		if _, digest := inventory.Encode(); digest != grant.InventoryHash {
			sample.Inventory = &inventory
		}
	}
	return sample
}
