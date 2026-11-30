package headscale

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestManagementRequestDoesNotForwardBearerOnRedirect(t *testing.T) {
	var forwarded atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(other.Close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(upstream.Close)
	_, err := New(upstream.URL, "synthetic-management-key").Nodes(t.Context(), "")
	var response *ResponseError
	if !errors.As(err, &response) || response.Status != http.StatusTemporaryRedirect || forwarded.Load() {
		t.Fatal("management client followed an upstream redirect")
	}
}
