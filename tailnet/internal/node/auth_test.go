package node

import (
	"errors"
	"testing"

	"quietdesk/account/wire"
)

func TestLegacyAuthURLUsesTheNormalizedControlOrigin(t *testing.T) {
	const legacyControl = "  https://CONTROL.Example:0844/headscale/  "
	const approved = "https://control.example:844/register#finished"
	if got, err := ValidAuthURL(approved, legacyControl); err != nil || got != approved {
		t.Fatal("legacy URL normalization or port behavior changed")
	}
	if got, err := ValidAuthURL("", "invalid control"); err != nil || got != "" {
		t.Fatal("an absent browser URL should remain absent")
	}
	if _, err := ValidAuthURL(approved, "https://another.example:844"); !errors.Is(err, wire.ErrInvalidTailnetAuthURL) {
		t.Fatal("the legacy rejection did not preserve the shared sentinel")
	}
}
