package cluster

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestRefreshControllerMissingMasterReturnsSentinel(t *testing.T) {
	repo := newRefreshTestRepository(t)
	auth := newInvalidGrantRefreshAuth("missing-master")
	if _, errUpsert := repo.UpsertAuth(t.Context(), auth, "register"); errUpsert != nil {
		t.Fatal(errUpsert)
	}
	var calls atomic.Int32
	runtime := newRefreshTestRuntime(t, repo, auth, refreshRoundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, context.Canceled
	}))
	coordinator := NewCoordinator(repo, NodeIdentity{IP: "127.0.0.1", Port: 9305}, CoordinatorOptions{})
	controller := NewRefreshController(coordinator, runtime, repo, nil)
	_, errRefresh := controller.RefreshNowObserved(t.Context(), auth.ID, "")
	if !errors.Is(errRefresh, errRefreshMasterUnavailable) || calls.Load() != 0 {
		t.Fatalf("missing-master refresh: calls=%d error=%v", calls.Load(), errRefresh)
	}
}
