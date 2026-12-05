package forksync

import (
	"testing"
	"time"
)

func TestRepositoryPolicyDisableAndRestore(t *testing.T) {
	original := RepositoryPolicy{Strategy: PR, PeriodMinutes: 30}
	disabled := original.Disable("历史备份", time.Date(2026, 12, 5, 12, 0, 0, 0, time.FixedZone("offset", 3600)))
	if !disabled.UserDisabled() || disabled.Strategy != Disabled || disabled.DisabledPreviousStrategy != PR || disabled.DisabledAt.Location() != time.UTC {
		t.Fatalf("disable did not preserve explicit pause metadata: %+v", disabled)
	}
	restored := disabled.Restore()
	if restored.Strategy != PR || restored.PeriodMinutes != 30 || restored.UserDisabled() {
		t.Fatalf("restore did not preserve prior policy: %+v", restored)
	}
	invalid := disabled
	invalid.DisabledPreviousStrategy = "invalid"
	if got := invalid.Restore().Strategy; got != Monitor {
		t.Fatalf("invalid previous strategy should fall back to Monitor, got %q", got)
	}
}
