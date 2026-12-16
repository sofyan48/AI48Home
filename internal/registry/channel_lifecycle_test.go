package registry

import (
	"sync"
	"testing"
)

func TestChannelCandidateEpochRegistrationRetainsLifecycleFiltering(t *testing.T) {
	r := &ModelRegistry{
		models: make(map[string]*ModelRegistration), clientModels: make(map[string][]string),
		clientModelInfos: make(map[string]map[string]*ModelInfo), clientProviders: make(map[string]string),
		mutex: &sync.RWMutex{},
	}
	retired := &ModelInfo{ID: "claude-3-5-haiku-20241022"}
	active := &ModelInfo{ID: "future-model"}
	models := []*ModelInfo{retired, active}
	epoch := r.ClientRegistrationEpoch("plugin")
	if !r.RegisterClientWithChannelCandidatesIfEpochCurrent("plugin", "claude", epoch, models, models, true, nil) {
		t.Fatal("current registration rejected")
	}
	candidates := r.GetChannelModelCandidatesByProvider("claude")
	if len(candidates) != 1 || candidates[0].ID != active.ID {
		t.Fatalf("channel candidates bypassed retirement filter: %+v", candidates)
	}
	if r.RegisterClientWithChannelCandidatesIfEpochCurrent("plugin", "claude", epoch, models, models, true, nil) {
		t.Fatal("stale epoch resurrected registration")
	}
	r.UnregisterClient("plugin")
	if len(r.GetChannelModelCandidatesByProvider("claude")) != 0 {
		t.Fatal("unregistered channel candidates retained")
	}
	r.RegisterClientWithChannelCandidates("partner", "antigravity", []*ModelInfo{retired}, []*ModelInfo{retired}, true)
	if len(r.GetChannelModelCandidatesByProvider("antigravity")) != 1 {
		t.Fatal("provider-specific lifecycle filter removed partner model")
	}
}
