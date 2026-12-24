package cluster

import (
	"reflect"
	"testing"

	sdk "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreauth "github.com/router-for-me/CLIProxyAPIHome/internal/cliproxy/auth"
)

func TestAntigravityQuotaProjectionParity(t *testing.T) {
	for _, tc := range []struct {
		name       string
		attributes map[string]string
		metadata   map[string]any
	}{
		{name: "metadata override", metadata: map[string]any{"quota_project": "projects/billing", "project_id": "account"}},
		{name: "legacy alias", metadata: map[string]any{"quotaProject": "projects/legacy"}},
		{name: "attribute override", attributes: map[string]string{"quota_project": "override"}, metadata: map[string]any{"quota_project": "billing"}},
		{name: "invalid override", metadata: map[string]any{"quota_project": "invalid\n", "project_id": "account"}},
		{name: "invalid project with fallback", metadata: map[string]any{"project_id": "invalid\t", "quotaProject": "legacy"}},
		{name: "invalid project only", metadata: map[string]any{"project_id": "invalid\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := &coreauth.Auth{ID: t.Name(), Index: t.Name(), Provider: "antigravity", Attributes: tc.attributes, Metadata: tc.metadata}
			record, errRecord := AuthToRecord(auth)
			if errRecord != nil {
				t.Fatal(errRecord)
			}
			projected := authFromIndex(authIndexFromRecord(record, auth))
			full := &sdk.Auth{Provider: auth.Provider, Attributes: auth.Attributes, Metadata: auth.Metadata}
			minimal := &sdk.Auth{Provider: projected.Provider, Attributes: projected.Attributes, Metadata: projected.Metadata}
			if sdk.ResolveAntigravityAICodeQuotaProject(full) != sdk.ResolveAntigravityAICodeQuotaProject(minimal) {
				t.Error("quota routing changed during tokenless projection")
			}
			for _, mode := range []string{"auto", "v1alpha"} {
				if sdk.AntigravitySnapshotRouteFingerprintForMode(full, mode) != sdk.AntigravitySnapshotRouteFingerprintForMode(minimal, mode) {
					t.Errorf("%s route fingerprint changed", mode)
				}
			}
		})
	}
}

func TestAntigravityQuotaProjectionRemovalAndPersistence(t *testing.T) {
	repo := newQuotaTestRepository(t)
	auth := &coreauth.Auth{ID: t.Name(), Index: t.Name(), Provider: "antigravity", Status: coreauth.StatusActive, Metadata: map[string]any{"project_id": "account", "quota_project": "projects/billing", "access_token": "fixture-secret"}}
	if _, errUpsert := repo.UpsertAuth(t.Context(), auth, "register"); errUpsert != nil {
		t.Fatal(errUpsert)
	}
	adapter := NewRuntimeAdapter(repo, "127.0.0.1")
	if errLoad := adapter.LoadIndex(t.Context()); errLoad != nil {
		t.Fatal(errLoad)
	}
	check := func(want string) {
		t.Helper()
		projected := adapter.ListMinimalAuths()[0]
		if projected.Metadata["quota_project"] != want || projected.Metadata["access_token"] != nil || !projected.RuntimeProjection {
			t.Fatal("projection lost route or tokenless boundary")
		}
	}
	check("billing")
	stored, _, errRead := repo.GetAuth(t.Context(), auth.ID)
	if errRead != nil || !reflect.DeepEqual(stored.Metadata, auth.Metadata) {
		t.Fatal("projection mutated authoritative credential")
	}
	delete(auth.Metadata, "quota_project")
	if _, errUpdate := repo.UpsertAuth(t.Context(), auth, "update"); errUpdate != nil {
		t.Fatal(errUpdate)
	}
	if errRefresh := adapter.RefreshAuthIndex(t.Context(), auth.ID); errRefresh != nil {
		t.Fatal(errRefresh)
	}
	check("account")
}
