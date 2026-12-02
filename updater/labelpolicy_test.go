package updater

import (
	"testing"

	"kit.getarcane.app/updater/labels"
)

func TestDefaultLabelPolicy(t *testing.T) {
	policy := DefaultLabelPolicy()

	if !policy.IsSelfUpdateTarget(map[string]string{labels.LabelArcane: "true"}) {
		t.Fatal("Arcane server label was not treated as self-update target")
	}
	if !policy.IsSelfUpdateTarget(map[string]string{labels.LabelArcaneLegacyServer: "true"}) {
		t.Fatal("legacy Arcane server label was not treated as self-update target")
	}
	if !policy.IsSelfUpdateTarget(map[string]string{labels.LabelArcaneAgent: "1"}) {
		t.Fatal("Arcane agent label was not treated as self-update target")
	}
	if !policy.IsServer(map[string]string{labels.LabelArcaneLegacyServer: "true"}) {
		t.Fatal("legacy Arcane server label was not treated as server")
	}
	if policy.IsServer(map[string]string{labels.LabelArcaneLegacyServer: "true", labels.LabelArcaneAgent: "true"}) {
		t.Fatal("agent label did not exclude legacy Arcane server label")
	}
	if !policy.IsUpdateDisabled(map[string]string{labels.LabelUpdater: "off"}) {
		t.Fatal("updater off label was not treated as disabled")
	}
	if policy.IsUpdateDisabled(map[string]string{labels.LabelUpdater: "true"}) {
		t.Fatal("updater true label was treated as disabled")
	}
	if !policy.IsSwarmTask(map[string]string{labels.LabelSwarmServiceID: "svc"}) {
		t.Fatal("swarm service label was not detected")
	}
	if got := policy.StopSignal(map[string]string{labels.LabelStopSignal: " sigint "}); got != "SIGINT" {
		t.Fatalf("StopSignal() = %q, want SIGINT", got)
	}
	tagPolicy := policy.TagPolicy(map[string]string{
		"COM.GETARCANEAPP.ARCANE.UPDATER.STRATEGY":    "tag",
		"COM.GETARCANEAPP.ARCANE.UPDATER.CONSTRAINT":  "1.x",
		"COM.GETARCANEAPP.ARCANE.UPDATER.TAG-PATTERN": "^v(.+)$",
	})
	if tagPolicy.Strategy != "tag" || tagPolicy.Constraint != "1.x" || tagPolicy.TagPattern != "^v(.+)$" {
		t.Fatalf("TagPolicy(mixed-case) = %+v, want case-insensitive match", tagPolicy)
	}
}

// A caller that overrides one behavior must keep the defaults for the rest;
// the old all-or-nothing merge silently dropped them.
func TestNewFillsLabelPolicyPerField(t *testing.T) {
	custom := func(map[string]string) bool { return true }
	merged := newServiceForTest(t, Config{
		DockerClientProvider: &fakeDockerClientProvider{},
		LabelPolicy:          LabelPolicy{IsUpdateDisabledFunc: custom},
	}).config.LabelPolicy

	if !merged.IsUpdateDisabled(nil) {
		t.Fatal("caller-provided IsUpdateDisabledFunc was replaced")
	}
	if !merged.IsSelfUpdateTarget(map[string]string{labels.LabelArcane: "true"}) {
		t.Fatal("IsSelfUpdateTargetFunc was not filled in from the defaults")
	}
	if !merged.IsAgent(map[string]string{labels.LabelArcaneAgent: "true"}) {
		t.Fatal("IsAgentFunc was not filled in from the defaults")
	}
	if !merged.IsServer(map[string]string{labels.LabelArcane: "true"}) {
		t.Fatal("IsServerFunc was not filled in from the defaults")
	}
	if !merged.IsSwarmTask(map[string]string{labels.LabelSwarmServiceID: "svc"}) {
		t.Fatal("IsSwarmTaskFunc was not filled in from the defaults")
	}
	if got := merged.StopSignal(map[string]string{labels.LabelStopSignal: "sigterm"}); got != "SIGTERM" {
		t.Fatalf("StopSignalFunc was not filled in from the defaults: StopSignal() = %q", got)
	}
}

func TestLabelPolicyMergeOverridesOnlySetFuncs(t *testing.T) {
	merged := DefaultLabelPolicy().Merge(LabelPolicy{
		IsUpdateDisabledFunc: func(map[string]string) bool { return true },
		UnmanagedReasonFunc:  func(map[string]string) string { return "managed elsewhere" },
	})

	if !merged.IsUpdateDisabled(nil) {
		t.Fatal("override IsUpdateDisabledFunc was not used")
	}
	if got := merged.UnmanagedReason(nil); got != "managed elsewhere" {
		t.Fatalf("UnmanagedReason() = %q, want override", got)
	}
	if !merged.IsSelfUpdateTarget(map[string]string{labels.LabelArcane: "true"}) {
		t.Fatal("unset IsSelfUpdateTargetFunc did not keep the default")
	}
	if got := DefaultLabelPolicy().Merge(LabelPolicy{}).UnmanagedReason(nil); got != "" {
		t.Fatalf("default UnmanagedReason() = %q, want empty", got)
	}
}
