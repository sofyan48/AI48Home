package auth

import (
	"net/http"
	"reflect"
	"testing"
	"time"
)

func disabledSuccessTestAuth(disabled bool, now time.Time) *Auth {
	status := StatusDisabled
	if disabled {
		status = StatusError
	}
	return &Auth{
		ID: "disabled-late-success", Index: "disabled-late-success", Provider: "antigravity",
		Disabled: disabled, Status: status, Unavailable: true,
		StatusMessage: "operator disabled", LastError: &Error{Code: "disabled", Message: "operator disabled"},
		UpdatedAt: now, NextRetryAfter: now.Add(time.Hour),
		ModelStates: map[string]*ModelState{
			"blocked": {Status: StatusDisabled, Unavailable: true, StatusMessage: "disabled model", UpdatedAt: now},
			"sibling": {Status: StatusError, Unavailable: true, NextRetryAfter: now.Add(time.Hour), LastError: &Error{HTTPStatus: http.StatusServiceUnavailable}, UpdatedAt: now},
		},
	}
}

func assertDisabledSuccessState(t *testing.T, got, before *Auth) {
	t.Helper()
	if got == nil {
		t.Fatal("missing auth")
	}
	if got.Disabled != before.Disabled || got.Status != before.Status || !got.Unavailable ||
		got.StatusMessage != before.StatusMessage || !reflect.DeepEqual(got.LastError, before.LastError) ||
		!got.NextRetryAfter.Equal(before.NextRetryAfter) {
		t.Fatalf("disabled state changed: got %+v, before %+v", got, before)
	}
	if !reflect.DeepEqual(got.ModelStates, before.ModelStates) {
		t.Fatalf("late success changed model states: got %+v, before %+v", got.ModelStates, before.ModelStates)
	}
}

func TestMarkResultDisabledLateSuccessPreservesStateAndAccounting(t *testing.T) {
	for _, disabled := range []bool{true, false} {
		for _, model := range []string{"blocked", "sibling"} {
			for _, shared := range []bool{false, true} {
				name := "status-only/" + model + "/local"
				if disabled {
					name = "disabled-flag/" + model + "/local"
				}
				if shared {
					name += "/persisted"
				}
				t.Run(name, func(t *testing.T) {
					now := time.Now().UTC()
					seed := disabledSuccessTestAuth(disabled, now)
					var store Store
					var sharedStore *fakeMutatorStore
					if shared {
						sharedStore = &fakeMutatorStore{persisted: seed.Clone()}
						store = sharedStore
					}
					manager := NewManager(store, nil, nil)
					// Install the exact snapshot, including StatusDisabled without Disabled.
					manager.auths[seed.ID] = seed.Clone()
					result := Result{AuthID: seed.ID, Provider: seed.Provider, Model: model, Success: true, ObservedAt: now.Add(time.Second), RequestStatsEventID: "late-success"}
					for range 2 {
						if errMark := manager.MarkResult(t.Context(), result); errMark != nil {
							t.Fatal(errMark)
						}
					}
					got, _ := manager.GetByID(seed.ID)
					assertDisabledSuccessState(t, got, seed)
					var recentSuccess int64
					for _, bucket := range got.RecentRequestsSnapshot(time.Now()) {
						recentSuccess += bucket.Success
					}
					if got.Success != 1 || got.Failed != 0 || recentSuccess != 1 {
						t.Fatalf("late success accounting: success=%d failed=%d recent=%d", got.Success, got.Failed, recentSuccess)
					}
					if shared {
						assertDisabledSuccessState(t, sharedStore.persistedSnapshot(), seed)
					}
				})
			}
		}
	}
}

func TestUpdateAggregatedAvailabilityPreservesDisabledState(t *testing.T) {
	for _, disabled := range []bool{true, false} {
		for _, models := range []string{"empty", "active-sibling", "expired-sibling"} {
			t.Run(models+"/"+map[bool]string{true: "disabled-flag", false: "status-only"}[disabled], func(t *testing.T) {
				now := time.Date(2026, time.November, 22, 12, 0, 0, 0, time.UTC)
				auth := disabledSuccessTestAuth(disabled, now)
				switch models {
				case "empty":
					auth.ModelStates = nil
				case "active-sibling":
					auth.ModelStates["sibling"] = &ModelState{Status: StatusActive}
				case "expired-sibling":
					auth.ModelStates["sibling"].NextRetryAfter = now.Add(-time.Second)
				}
				before := auth.Clone()
				updateAggregatedAvailability(auth, now)
				assertDisabledSuccessState(t, auth, before)
			})
		}
	}
}

func TestAdoptPersistedResultStatePreservesDisabledAvailability(t *testing.T) {
	for _, disabled := range []bool{true, false} {
		for _, model := range []string{"blocked", "sibling"} {
			t.Run(model+"/"+map[bool]string{true: "disabled-flag", false: "status-only"}[disabled], func(t *testing.T) {
				now := time.Date(2026, time.November, 22, 12, 0, 0, 0, time.UTC)
				persisted := disabledSuccessTestAuth(disabled, now)
				persisted.ModelStates["sibling"] = &ModelState{Status: StatusActive}
				local := persisted.Clone()
				// A peer may learn the disablement only when adopting the result.
				local.Disabled = false
				local.Status = StatusActive
				local.Unavailable = false
				manager := NewManager(nil, nil, nil)
				manager.auths[local.ID] = local
				got, adopted := manager.adoptPersistedResultState(Result{AuthID: local.ID, Model: model, Success: true}, model, persisted, now)
				if !adopted {
					t.Fatal("persisted result was not adopted")
				}
				assertDisabledSuccessState(t, got, persisted)
			})
		}
	}
}
