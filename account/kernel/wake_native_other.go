//go:build !darwin && !linux

package kernel

import (
	"context"

	"quietdesk/account/wire"
)

const nativeWakeSupported = false

func nativeWake(context.Context, string, []byte) wire.WakeReason {
	return wire.WakeNoInterface
}
