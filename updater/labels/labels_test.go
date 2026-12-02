package labels

import (
	"errors"
	"testing"
)

func TestShouldDisableArcaneServerRedeploy(t *testing.T) {
	tests := []struct {
		currentErr         error
		labels             map[string]string
		name               string
		containerID        string
		currentContainerID string
		want               bool
	}{
		{
			name:               "current Arcane server container",
			labels:             map[string]string{LabelArcane: "true"},
			containerID:        "abcdef1234567890",
			currentContainerID: "abcdef1234567890",
			want:               true,
		},
		{
			name:               "current legacy Arcane server container",
			labels:             map[string]string{LabelArcaneLegacyServer: "true"},
			containerID:        "abcdef1234567890",
			currentContainerID: "abcdef1234567890",
			want:               true,
		},
		{
			name:               "current Arcane server container with short detected ID",
			labels:             map[string]string{LabelArcane: "true"},
			containerID:        "abcdef1234567890",
			currentContainerID: "abcdef123456",
			want:               true,
		},
		{
			name:               "different Arcane server container",
			labels:             map[string]string{LabelArcane: "true"},
			containerID:        "abcdef1234567890",
			currentContainerID: "123456abcdef7890",
			want:               false,
		},
		{
			name:        "fail closed when current container cannot be detected",
			labels:      map[string]string{LabelArcane: "true"},
			containerID: "abcdef1234567890",
			currentErr:  errors.New("not in docker"),
			want:        true,
		},
		{
			name:               "current Arcane agent container",
			labels:             map[string]string{LabelArcaneAgent: "true"},
			containerID:        "abcdef1234567890",
			currentContainerID: "abcdef1234567890",
			want:               true,
		},
		{
			name: "current agent with Arcane server label",
			labels: map[string]string{
				LabelArcane:      "true",
				LabelArcaneAgent: "true",
			},
			containerID:        "abcdef1234567890",
			currentContainerID: "abcdef123456",
			want:               true,
		},
		{
			name:               "different Arcane agent container",
			labels:             map[string]string{LabelArcaneAgent: "true"},
			containerID:        "abcdef1234567890",
			currentContainerID: "123456abcdef7890",
			want:               false,
		},
		{
			name:        "agent fails closed when current container cannot be detected",
			labels:      map[string]string{LabelArcaneAgent: "true"},
			containerID: "abcdef1234567890",
			want:        true,
		},
		{
			name:               "non-Arcane container",
			labels:             map[string]string{"app": "demo"},
			containerID:        "abcdef1234567890",
			currentContainerID: "abcdef1234567890",
			want:               false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ShouldDisableArcaneServerRedeploy(RedeployCheck{
				CurrentErr:         tt.currentErr,
				Labels:             tt.labels,
				ContainerID:        tt.containerID,
				CurrentContainerID: tt.currentContainerID,
			})
			if got != tt.want {
				t.Fatalf("ShouldDisableArcaneServerRedeploy() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLookupLabelPrefersExactKeyAndFallsBackCaseInsensitively(t *testing.T) {
	if got, ok := lookupLabel(map[string]string{LabelUpdater: "false", "COM.GETARCANEAPP.ARCANE.UPDATER": "true"}, LabelUpdater); !ok || got != "false" {
		t.Fatalf("lookupLabel(exact+folded) = %q, %v; want false, true", got, ok)
	}
	if got, ok := lookupLabel(map[string]string{"COM.GETARCANEAPP.ARCANE.UPDATER": "false"}, LabelUpdater); !ok || got != "false" {
		t.Fatalf("lookupLabel(folded) = %q, %v; want false, true", got, ok)
	}
}
