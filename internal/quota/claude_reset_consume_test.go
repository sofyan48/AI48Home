package quota

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestConsumeClaudeResetCreditSelectsAndReserves(t *testing.T) {
	repo := newCollectorTestRepository(t)
	seedCollectorProviderAuth(t, repo, "claude-reset", "claude", map[string]any{"type": "claude", "access_token": "private-token"})
	seedCollectorAuth(t, repo, "codex-other", map[string]any{"type": "codex", "access_token": "codex-token"})
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	var posts atomic.Int32
	var requestID string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer private-token" || request.Header.Get("User-Agent") != claudeResetCreditsUserAgent || request.Header.Get("Anthropic-Beta") != "oauth-2025-04-20" {
			t.Error("missing Claude Code identity headers")
		}
		switch request.URL.Path {
		case "/usage":
			if request.URL.Query().Get("cedar_ember") != "1" {
				t.Error("usage request did not ask for reset grants")
			}
			_, _ = w.Write([]byte(`{"five_hour":{"utilization":100},"cedar_ember":{"eligible":true,"next_grant_id":"","grants":[
				{"id":"expired","resets_left":1,"ends_at":"2026-12-01T00:00:00Z"},
				{"id":"paused","resets_left":1,"paused":true},
				{"id":"spent","resets_left":0,"ends_at":"2026-12-07T00:00:00Z"},
				{"id":"later","resets_left":1,"ends_at":"2027-03-08T00:00:00Z"},
				{"id":"soon","resets_left":1,"ends_at":"2026-12-10T22:00:00Z"}]}}`))
		case "/profile":
			_, _ = w.Write([]byte(`{"organization":{"uuid":"org-1234"}}`))
		case "/api/organizations/org-1234/reset_rate_limits":
			posts.Add(1)
			var body map[string]string
			if errDecode := json.NewDecoder(request.Body).Decode(&body); errDecode != nil || request.Method != http.MethodPost || body["program"] != "cedar_ember" || body["grant_id"] != "soon" || body["request_id"] == "" {
				t.Errorf("unexpected reset body: %#v %v", body, errDecode)
			}
			requestID = body["request_id"]
			_, _ = w.Write([]byte(`{"result":"reset","resets_left":0}`))
		default:
			t.Errorf("unexpected path %s", request.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	collector := NewCollector(repo, Options{
		ClaudeUsageURL:           server.URL + "/usage",
		ClaudeProfileURL:         server.URL + "/profile",
		ClaudeResetRateLimitsURL: server.URL + "/api/organizations/{org_id}/reset_rate_limits",
		Now:                      func() time.Time { return now },
	})
	outcome, errConsume := collector.ConsumeResetCredit(context.Background(), "claude-reset", "stable-key")
	if errConsume != nil || outcome != "reset" {
		t.Fatalf("consume outcome=%q error=%v", outcome, errConsume)
	}
	if requestID != claudeResetRequestID("claude-reset", "stable-key") {
		t.Fatalf("request_id %q is not derived from the caller key", requestID)
	}
	_, errDuplicate := collector.ConsumeResetCredit(context.Background(), "claude-reset", "stable-key")
	if errDuplicate == nil || errDuplicate.Error() != "reset_request_already_submitted" || posts.Load() != 1 {
		t.Fatalf("duplicate error=%v posts=%d", errDuplicate, posts.Load())
	}
	if _, errProvider := collector.ConsumeClaudeResetCredit(context.Background(), "codex-other", "key"); errProvider == nil || errProvider.Error() != "claude_oauth_required" {
		t.Fatalf("codex credential error=%v", errProvider)
	}
}

func TestClaudeResetGrantSelectionAndOutcomes(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	one, eligible, ineligible, notUsable := 1, true, false, false
	block := &claudeResetGrantBlock{Eligible: &eligible, NextGrantID: "preferred"}
	block.Grants = []claudeResetGrant{
		{ID: "soon", ResetsLeft: &one, EndsAt: "2026-12-07T00:00:00Z"},
		{ID: "preferred", ResetsLeft: &one, EndsAt: "2027-01-01T00:00:00Z"},
	}
	if id, errSelect := selectClaudeResetGrant(block, now); errSelect != nil || id != "preferred" {
		t.Fatalf("selected %q err=%v", id, errSelect)
	}
	block.Grants[1].UsableNow = &notUsable
	if id, errSelect := selectClaudeResetGrant(block, now); errSelect != nil || id != "soon" {
		t.Fatalf("selected %q err=%v", id, errSelect)
	}
	block.CooldownUntil = "2026-12-06T01:00:00Z"
	if _, errSelect := selectClaudeResetGrant(block, now); errSelect == nil || errSelect.Error() != "reset_cooldown" {
		t.Fatalf("cooldown err=%v", errSelect)
	}
	if _, errSelect := selectClaudeResetGrant(&claudeResetGrantBlock{Eligible: &ineligible}, now); errSelect == nil || errSelect.Error() != "reset_ineligible" {
		t.Fatalf("ineligible err=%v", errSelect)
	}
	for result, want := range map[string]string{
		"reset": "reset", "already_used": "alreadyRedeemed", "not_limited": "nothing_to_reset",
		"cooldown": "reset_cooldown", "ineligible": "reset_ineligible", "unavailable": "no_credit", "surprise": "",
	} {
		outcome, errOutcome := claudeResetResultOutcome(result)
		got := outcome
		if errOutcome != nil {
			got = errOutcome.Error()
		}
		if got != want {
			t.Fatalf("result %q -> %q, want %q", result, got, want)
		}
	}
}
