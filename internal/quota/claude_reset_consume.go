package quota

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPIHome/internal/cluster"
	"gorm.io/gorm"
)

const (
	claudeResetRateLimitsURL = "https://api.anthropic.com/api/organizations/{org_id}/reset_rate_limits"
	claudeResetProgram       = "cedar_ember"
)

var (
	claudeResetGrantIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	claudeOrganizationPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	// claudeResetRequestNamespace derives a stable upstream request_id from the caller key.
	claudeResetRequestNamespace = uuid.MustParse("6f1c7a52-3d0e-4b8f-9a61-0c5e2d7b4a19")
)

type claudeResetGrantBlock struct {
	Eligible         *bool              `json:"eligible"`
	IneligibleReason string             `json:"ineligible_reason"`
	NextGrantID      string             `json:"next_grant_id"`
	CooldownUntil    string             `json:"cooldown_until"`
	Grants           []claudeResetGrant `json:"grants"`
}

type claudeResetGrant struct {
	ID         string `json:"id"`
	ResetsLeft *int   `json:"resets_left"`
	StartsAt   string `json:"starts_at"`
	EndsAt     string `json:"ends_at"`
	Paused     bool   `json:"paused"`
	UsableNow  *bool  `json:"usable_now"`
}

// selectClaudeResetGrant picks the grant Claude Code would spend next: the
// upstream next_grant_id when usable, otherwise the earliest-ending active grant.
func selectClaudeResetGrant(block *claudeResetGrantBlock, now time.Time) (string, error) {
	if block == nil || block.Eligible == nil {
		return "", resetCreditError(http.StatusBadGateway, "unknown_reset_credit_response")
	}
	if !*block.Eligible {
		return "", resetCreditError(http.StatusConflict, "reset_ineligible")
	}
	if block.CooldownUntil != "" {
		if until, errParse := time.Parse(time.RFC3339Nano, block.CooldownUntil); errParse == nil && until.After(now) {
			return "", resetCreditError(http.StatusConflict, "reset_cooldown")
		}
	}
	selected := ""
	var earliest time.Time
	for _, grant := range block.Grants {
		id := strings.TrimSpace(grant.ID)
		if !claudeResetGrantIDPattern.MatchString(id) || grant.Paused || grant.ResetsLeft == nil || *grant.ResetsLeft <= 0 || (grant.UsableNow != nil && !*grant.UsableNow) {
			continue
		}
		if grant.StartsAt != "" {
			startsAt, errStart := time.Parse(time.RFC3339Nano, grant.StartsAt)
			if errStart != nil || startsAt.After(now) {
				continue
			}
		}
		var endsAt time.Time
		if grant.EndsAt != "" {
			var errEnd error
			endsAt, errEnd = time.Parse(time.RFC3339Nano, grant.EndsAt)
			if errEnd != nil || !endsAt.After(now) {
				continue
			}
		}
		if id == strings.TrimSpace(block.NextGrantID) {
			return id, nil
		}
		if selected == "" || (!endsAt.IsZero() && (earliest.IsZero() || endsAt.Before(earliest))) {
			selected, earliest = id, endsAt
		}
	}
	if selected == "" {
		return "", resetCreditError(http.StatusConflict, "no_credit")
	}
	return selected, nil
}

// claudeResetResultOutcome maps the reset_rate_limits result to the shared outcome contract.
func claudeResetResultOutcome(result string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(result)) {
	case "reset":
		return "reset", nil
	case "already_used":
		return "alreadyRedeemed", nil
	case "not_limited":
		return "", resetCreditError(http.StatusConflict, "nothing_to_reset")
	case "cooldown":
		return "", resetCreditError(http.StatusConflict, "reset_cooldown")
	case "ineligible":
		return "", resetCreditError(http.StatusConflict, "reset_ineligible")
	case "unavailable":
		return "", resetCreditError(http.StatusConflict, "no_credit")
	}
	return "", nil
}

func claudeResetRequestID(credentialID, requestKey string) string {
	return uuid.NewSHA1(claudeResetRequestNamespace, []byte(credentialID+"\x00"+requestKey)).String()
}

// ConsumeClaudeResetCredit spends one Claude Code limit-reset grant (cedar_ember)
// and makes at most one POST per caller key. A reservation is retained on every
// outcome, including timeouts.
func (c *Collector) ConsumeClaudeResetCredit(ctx context.Context, credentialID, requestKey string) (string, error) {
	if c == nil || c.repo == nil {
		return "", resetCreditError(http.StatusNotFound, "reset_credit_unsupported")
	}
	auth, _, errGet := c.repo.GetAuth(ctx, credentialID)
	if errGet != nil {
		if errors.Is(errGet, gorm.ErrRecordNotFound) {
			return "", resetCreditError(http.StatusNotFound, "quota_credential_not_found")
		}
		return "", resetCreditError(http.StatusInternalServerError, "credential_load_failed")
	}
	if normalizedQuotaProvider(auth.Provider) != "claude" || quotaProviderAPIKeyAuth(auth) {
		return "", resetCreditError(http.StatusBadRequest, "claude_oauth_required")
	}
	requestKey = strings.TrimSpace(requestKey)
	if requestKey == "" || len(requestKey) > 256 {
		return "", resetCreditError(http.StatusBadRequest, "idempotency_key_required")
	}
	token := quotaAccessToken(auth)
	if token == "" {
		return "", resetCreditError(http.StatusUnauthorized, "claude_access_token_missing")
	}
	client, errClient := c.options.HTTPClient(auth, c.options.ProbeTimeout)
	if errClient != nil || client == nil {
		return "", resetCreditError(http.StatusBadGateway, "proxy_configuration_invalid")
	}
	// Never forward the OAuth bearer or repeat a reset POST on a redirect.
	clientCopy := *client
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// Grants are only listed for Claude Code CLI identities.
	headers := http.Header{
		"Authorization":  []string{"Bearer " + token},
		"Accept":         []string{"application/json"},
		"Content-Type":   []string{"application/json"},
		"Anthropic-Beta": []string{"oauth-2025-04-20"},
		"User-Agent":     []string{claudeResetCreditsUserAgent},
	}

	usageURL, errURL := url.Parse(c.options.ClaudeUsageURL)
	if errURL != nil {
		return "", resetCreditError(http.StatusBadGateway, "upstream_unavailable")
	}
	query := usageURL.Query()
	query.Set("cedar_ember", "1")
	query.Set("skip_spend", "1")
	usageURL.RawQuery = query.Encode()
	usagePayload, status, errUsage := c.resetCreditRequest(ctx, &clientCopy, http.MethodGet, usageURL.String(), nil, headers)
	if errUsage != nil {
		return "", errUsage
	}
	if status < 200 || status >= 300 {
		return "", resetCreditError(http.StatusBadGateway, "claude_reset_credit_upstream_error")
	}
	var block *claudeResetGrantBlock
	if usageObject, ok := usagePayload.(map[string]any); ok {
		if raw, errMarshal := json.Marshal(usageObject["cedar_ember"]); errMarshal == nil && string(raw) != "null" {
			block = &claudeResetGrantBlock{}
			if errDecode := json.Unmarshal(raw, block); errDecode != nil {
				return "", resetCreditError(http.StatusBadGateway, "unknown_reset_credit_response")
			}
		}
	}
	if block == nil {
		return "", resetCreditError(http.StatusConflict, "no_credit")
	}
	grantID, errSelect := selectClaudeResetGrant(block, c.options.Now().UTC())
	if errSelect != nil {
		return "", errSelect
	}

	profilePayload, status, errProfile := c.resetCreditRequest(ctx, &clientCopy, http.MethodGet, c.options.ClaudeProfileURL, nil, headers)
	if errProfile != nil {
		return "", errProfile
	}
	if status < 200 || status >= 300 {
		return "", resetCreditError(http.StatusBadGateway, "claude_reset_credit_upstream_error")
	}
	orgID := ""
	if profile, ok := profilePayload.(map[string]any); ok {
		if organization, okOrg := profile["organization"].(map[string]any); okOrg {
			orgID, _ = organization["uuid"].(string)
		}
	}
	orgID = strings.TrimSpace(orgID)
	if !claudeOrganizationPattern.MatchString(orgID) {
		return "", resetCreditError(http.StatusBadGateway, "claude_organization_unavailable")
	}

	// Reserve before POST so concurrent requests and process restarts cannot
	// submit the same caller key twice, even if the upstream result is ambiguous.
	if errReserve := c.repo.ReserveCodexResetRequest(ctx, credentialID, requestKey); errReserve != nil {
		if errors.Is(errReserve, cluster.ErrCodexResetRequestUsed) {
			return "", resetCreditError(http.StatusConflict, "reset_request_already_submitted")
		}
		return "", resetCreditError(http.StatusInternalServerError, "reset_request_reservation_failed")
	}
	encoded, _ := json.Marshal(map[string]string{
		"program":    claudeResetProgram,
		"grant_id":   grantID,
		"request_id": claudeResetRequestID(credentialID, requestKey),
	})
	// The POST target is fixed; only the profile organization UUID is substituted.
	target := strings.ReplaceAll(c.options.ClaudeResetRateLimitsURL, "{org_id}", url.PathEscape(orgID))
	resetPayload, status, errReset := c.resetCreditRequest(ctx, &clientCopy, http.MethodPost, target, encoded, headers)
	if errReset != nil {
		return "", errReset
	}
	result := ""
	if resetObject, ok := resetPayload.(map[string]any); ok {
		result, _ = resetObject["result"].(string)
	}
	outcome, errOutcome := claudeResetResultOutcome(result)
	if errOutcome != nil || outcome != "" {
		return outcome, errOutcome
	}
	if status < 200 || status >= 300 {
		return "", resetCreditError(http.StatusBadGateway, "claude_reset_credit_upstream_error")
	}
	return "", resetCreditError(http.StatusBadGateway, "unknown_reset_credit_response")
}
