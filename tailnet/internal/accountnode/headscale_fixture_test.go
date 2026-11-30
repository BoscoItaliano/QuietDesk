package accountnode

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"tailscale.com/tstest/integration"
	"tailscale.com/types/logger"
)

func TestHeadscaleConnectivityDERPFixture(t *testing.T) {
	path := os.Getenv("QUIETDESK_ACCOUNT_DERP_READY")
	if path == "" {
		t.Skip("started by the isolated Headscale connectivity check")
	}
	published := integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(published)
	}))
	defer server.Close()
	if err := os.WriteFile(path+".tmp", []byte(server.URL), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}
