package forksync

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

type Strategy string

const (
	Disabled Strategy = "disabled"
	Monitor  Strategy = "monitor"
	Direct   Strategy = "direct"
	PR       Strategy = "pr"
)

func (s Strategy) Valid() bool {
	return s == Disabled || s == Monitor || s == Direct || s == PR
}

const SettingsKey = "fork_sync.settings"

type Settings struct {
	Enabled            bool     `json:"enabled"`
	DefaultStrategy    Strategy `json:"default_strategy"`
	PeriodMinutes      int      `json:"period_minutes"`
	Workers            int      `json:"workers"`
	RunTimeoutSeconds  int      `json:"run_timeout_seconds"`
	RepoTimeoutSeconds int      `json:"repo_timeout_seconds"`
	MaxRetries         int      `json:"max_retries"`
	RetryBaseSeconds   int      `json:"retry_base_seconds"`
	RetryMaxSeconds    int      `json:"retry_max_seconds"`
	RetentionDays      int      `json:"retention_days"`
	NotifyPR           bool     `json:"notify_pr"`
	NotifyFailure      bool     `json:"notify_failure"`
	NotifyConflict     bool     `json:"notify_conflict"`
	NotifySummary      bool     `json:"notify_summary"`
}

func DefaultSettings() Settings {
	return Settings{
		DefaultStrategy: Monitor, PeriodMinutes: 60, Workers: 3,
		RunTimeoutSeconds: 1800, RepoTimeoutSeconds: 180, MaxRetries: 2, RetryBaseSeconds: 1, RetryMaxSeconds: 30, RetentionDays: 30,
	}
}

func (s Settings) Valid() bool {
	return s.DefaultStrategy.Valid() && s.PeriodMinutes >= 5 && s.PeriodMinutes <= 10080 &&
		s.Workers >= 1 && s.Workers <= 10 && s.RunTimeoutSeconds >= 30 && s.RunTimeoutSeconds <= 3600 &&
		s.RepoTimeoutSeconds >= 5 && s.RepoTimeoutSeconds <= s.RunTimeoutSeconds &&
		s.MaxRetries >= 0 && s.MaxRetries <= 5 && s.RetryBaseSeconds >= 1 && s.RetryBaseSeconds <= 60 && s.RetryMaxSeconds >= s.RetryBaseSeconds && s.RetryMaxSeconds <= 600 && s.RetentionDays >= 1 && s.RetentionDays <= 365
}

func LoadSettings(ctx context.Context, data store.SettingsStore) (Settings, error) {
	config := DefaultSettings()
	saved, err := data.Get(ctx, SettingsKey)
	if errors.Is(err, store.ErrNotFound) {
		return config, nil
	}
	if err != nil {
		return Settings{}, err
	}
	if err := json.Unmarshal(saved.ValueJSON, &config); err != nil || !config.Valid() {
		return Settings{}, errors.New("invalid stored Fork Sync settings")
	}
	return config, nil
}

type RepositoryPolicy struct {
	Strategy                 Strategy   `json:"strategy"`
	PeriodMinutes            int        `json:"period_minutes,omitempty"`
	DisabledReason           string     `json:"disabled_reason,omitempty"`
	DisabledAt               *time.Time `json:"disabled_at,omitempty"`
	DisabledPreviousStrategy Strategy   `json:"disabled_previous_strategy,omitempty"`
}

func (p RepositoryPolicy) Valid() bool {
	return p.Strategy.Valid() && (p.PeriodMinutes == 0 || (p.PeriodMinutes >= 5 && p.PeriodMinutes <= 10080))
}

func PolicyKey(repositoryID int64) string {
	return "fork_sync.repository." + strconv.FormatInt(repositoryID, 10)
}

func LoadPolicy(ctx context.Context, data store.SettingsStore, config Settings, repositoryID int64) (RepositoryPolicy, error) {
	policy := RepositoryPolicy{Strategy: config.DefaultStrategy, PeriodMinutes: config.PeriodMinutes}
	saved, err := data.Get(ctx, PolicyKey(repositoryID))
	if errors.Is(err, store.ErrNotFound) {
		return policy, nil
	}
	if err != nil {
		return RepositoryPolicy{}, err
	}
	if err := json.Unmarshal(saved.ValueJSON, &policy); err != nil || !policy.Valid() {
		return RepositoryPolicy{}, errors.New("invalid stored Fork Sync repository policy")
	}
	if policy.PeriodMinutes == 0 {
		policy.PeriodMinutes = config.PeriodMinutes
	}
	return policy, nil
}

// UserDisabled reports an explicit administrator pause, which is independent
// from the GitHub repository's Disabled snapshot field.
func (p RepositoryPolicy) UserDisabled() bool {
	return p.DisabledAt != nil || p.DisabledReason != ""
}

// Disable preserves the effective strategy so Restore can resume the prior behavior.
func (p RepositoryPolicy) Disable(reason string, at time.Time) RepositoryPolicy {
	if !p.UserDisabled() {
		p.DisabledPreviousStrategy = p.Strategy
	}
	p.Strategy = Disabled
	p.DisabledReason = reason
	at = at.UTC()
	p.DisabledAt = &at
	return p
}

// Restore resumes a valid saved strategy and falls back to Monitor for corrupt legacy metadata.
func (p RepositoryPolicy) Restore() RepositoryPolicy {
	if p.Strategy != Disabled && !p.UserDisabled() {
		return p
	}
	strategy := p.DisabledPreviousStrategy
	if !strategy.Valid() || strategy == Disabled {
		strategy = Monitor
	}
	p.Strategy = strategy
	p.DisabledReason = ""
	p.DisabledAt = nil
	p.DisabledPreviousStrategy = ""
	return p
}
