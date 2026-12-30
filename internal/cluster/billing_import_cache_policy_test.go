package cluster

import (
	"encoding/json"
	"testing"
)

func TestBillingImportCachePolicy(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		repo, closeRepo := newBillingTestRepository(t, t.Context())
		defer closeRepo()
		checkBillingImportCachePolicy(t, repo)
	})
	t.Run("postgres", func(t *testing.T) {
		checkBillingImportCachePolicy(t, newPostgresQuiescenceRepository(t))
	})
}

func checkBillingImportCachePolicy(t *testing.T, repo *Repository) {
	t.Helper()
	catalog := billingImportTestCatalog()
	cost := catalog.Models[0].Cost
	cost.CacheRead, cost.CacheWrite = 0.2, 2.5
	cost.CacheWrite30m, cost.CacheWrite1h, cost.CacheWrite12h = new(3.0), new(4.0), new(5.0)
	cost.Reasoning = new(7.0)
	input := billingImportTestInput("sync")
	input.Policy.DefaultMultiplier = 2
	for _, include := range []*bool{nil, new(true), new(false)} {
		// Decode the public wire contract so this regression also runs on old baselines.
		rawPolicy, errMarshal := json.Marshal(map[string]any{"overwrite_mode": "sync", "default_multiplier": 2, "include_cache_prices": include})
		if errMarshal != nil {
			t.Fatal(errMarshal)
		}
		if errDecode := json.Unmarshal(rawPolicy, &input.Policy); errDecode != nil {
			t.Fatal(errDecode)
		}
		preview, err := repo.CreateBillingModelPriceImportPreview(t.Context(), input, catalog)
		if err != nil || len(preview.Rows) != 1 {
			t.Fatalf("preview: %+v %v", preview, err)
		}
		row := preview.Rows[0]
		f := row.Final
		if !row.Applicable || row.Official.CacheRead != 0.2 || row.Official.CacheWrite1h == nil || f == nil || f.Input != 4 || f.Reasoning == nil || *f.Reasoning != 14 {
			t.Fatalf("evidence lost: %+v", row)
		}
		if include != nil && !*include {
			if f.CacheRead != 0 || f.CacheWrite != 0 || f.CacheWrite30m != nil || f.CacheWrite1h != nil || f.CacheWrite12h != nil {
				t.Fatalf("cache prices not cleared: %+v", f)
			}
		} else if f.CacheRead != 0.4 || f.CacheWrite != 5 || f.CacheWrite1h == nil || *f.CacheWrite1h != 8 {
			t.Fatalf("missing cache prices: %+v", f)
		}
		if include != nil && *include {
			continue
		}
		_, err = repo.ApplyBillingModelPriceImport(t.Context(), BillingModelPriceImportApplyInput{PreviewID: preview.PreviewID, PreviewRevision: preview.PreviewRevision, SelectedKeys: []string{row.RowKey}, IdempotencyKey: "cache-" + preview.PreviewID})
		if err != nil {
			t.Fatal(err)
		}
	}
	rules, err := repo.ListBillingModelPrices(t.Context(), BillingModelPriceQuery{Provider: "openai", Model: "gpt-import"})
	if err != nil || len(rules) != 1 || rules[0].CacheReadPricePerMillion != 0 || rules[0].CacheWritePricePerMillion != 0 || rules[0].CacheWrite30mPricePerMillion != nil || rules[0].CacheWrite1hPricePerMillion != nil || rules[0].CacheWrite12hPricePerMillion != nil {
		t.Fatalf("applied rule: %+v %v", rules, err)
	}
	*cost = BillingModelPriceImportCost{CacheRead: 5}
	preview, err := repo.CreateBillingModelPriceImportPreview(t.Context(), input, catalog)
	if err != nil || preview.Rows[0].Status != "zero_cost" || preview.Rows[0].Applicable {
		t.Fatalf("zero-cost safeguard: %+v %v", preview, err)
	}
	cost.PricingExpr = "cr * 1"
	preview, err = repo.CreateBillingModelPriceImportPreview(t.Context(), input, catalog)
	if err != nil || preview.Rows[0].Applicable || preview.Rows[0].Reasons[0].Code != "cache_exclusion_with_expression" {
		t.Fatalf("unexpected expression preview: %+v %v", preview, err)
	}
}
