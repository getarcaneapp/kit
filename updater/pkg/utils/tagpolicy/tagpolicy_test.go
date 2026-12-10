package tagpolicy_test

import (
	"slices"
	"testing"

	"kit.getarcane.app/updater/pkg/utils/tagpolicy"
	"kit.getarcane.app/updater/types"
)

func TestSelect(t *testing.T) {
	t.Parallel()
	tests := []struct {
		policy    types.Policy
		name      string
		current   string
		want      string
		tags      []string
		wantError bool
	}{
		{name: "numeric ordering", current: "3.1.9", tags: []string{"3.1.10", "3.1.8", "4.0.0"}, want: "3.1.10"},
		{name: "major default", current: "3.1.9", tags: []string{"3.2.0", "4.0.0"}, want: "3.2.0"},
		{name: "zero minor default", current: "0.1.9", tags: []string{"0.1.10", "0.2.0", "1.0.0"}, want: "0.1.10"},
		{name: "major upgrade", current: "3.1.9", tags: []string{"4.0.0", "5.0.0"}, policy: types.Policy{Constraint: "4.x"}, want: "4.0.0"},
		{name: "stable default", current: "3.1.9", tags: []string{"3.2.0-rc.1"}, want: "3.1.9"},
		{name: "prerelease explicit", current: "3.1.9", tags: []string{"3.2.0-rc.1", "4.0.0"}, policy: types.Policy{Constraint: ">=3.1.9-0 <4.0.0"}, want: "3.2.0-rc.1"},
		{name: "prerelease current", current: "3.1.9-rc.1", tags: []string{"3.1.9-rc.2"}, policy: types.Policy{Constraint: ">=3.1.9-0 <4.0.0"}, want: "3.1.9-rc.2"},
		{name: "constraint excludes prereleases", current: "3.1.9", tags: []string{"3.2.0-rc.1"}, policy: types.Policy{Constraint: "3.x"}, want: "3.1.9"},
		{name: "v prefix preserved", current: "v3.1.9", tags: []string{"v3.1.10"}, want: "v3.1.10"},
		{name: "equivalent candidates", current: "3.1.9", tags: []string{"v3.1.10", "3.1.10"}, want: "3.1.10"},
		{name: "equivalent candidates reversed", current: "3.1.9", tags: []string{"3.1.10", "v3.1.10"}, want: "3.1.10"},
		{name: "equal version ignored", current: "3.1.9", tags: []string{"v3.1.9", "3.1.8"}, want: "3.1.9"},
		{
			name: "variant capture", current: "3.1.2-alpine", tags: []string{"3.1.10-alpine", "3.2.0-bookworm", "4.0.0-alpine"},
			policy: types.Policy{Constraint: "3.x", TagPattern: `(?P<version>\d+\.\d+\.\d+)-alpine`}, want: "3.1.10-alpine",
		},
		{name: "pattern full match", current: "3.1.2", tags: []string{"prefix3.2.0", "3.2.0suffix", "3.1.3"}, policy: types.Policy{TagPattern: `\d+\.\d+\.\d+`}, want: "3.1.3"},
		{name: "variant requires policy", current: "3.1.2-alpine", wantError: true},
		{name: "invalid current", current: "latest", wantError: true},
		{name: "incomplete current", current: "3.1", wantError: true},
		{name: "invalid regex", current: "3.1.2", policy: types.Policy{TagPattern: "["}, wantError: true},
		{name: "invalid constraint", current: "3.1.2", policy: types.Policy{Constraint: "not a range"}, wantError: true},
		{name: "nonmatching current", current: "3.1.2", policy: types.Policy{TagPattern: `(?P<version>\d+\.\d+\.\d+)-alpine`}, wantError: true},
		{name: "duplicate capture", current: "3.1.2", policy: types.Policy{TagPattern: `(?P<version>.*)(?P<version>.*)`}, wantError: true},
		{name: "ignore unrelated tags", current: "3.1.2", tags: []string{"latest", "3.2", "3.1.3", "3.2.1-alpine"}, want: "3.1.3"},
		{name: "two-part tag strategy", current: "18.6", tags: []string{"18.7", "18.10", "19.1"}, policy: types.Policy{Strategy: "tag"}, want: "18.10"},
		{name: "two-part constraint", current: "18.6", tags: []string{"18.7", "19.1"}, policy: types.Policy{Constraint: ">=18"}, want: "19.1"},
		{name: "two-part ignores other precisions", current: "18.6", tags: []string{"18", "19", "18.7.1", "18.7"}, policy: types.Policy{Constraint: ">=18"}, want: "18.7"},
		{
			name: "two-part variant capture", current: "18.1-alpine", tags: []string{"18.2-alpine", "18.3-bookworm", "18.2.1-alpine"},
			policy: types.Policy{TagPattern: `(?P<version>\d+\.\d+)-alpine`}, want: "18.2-alpine",
		},
		{name: "major-only tag strategy", current: "18", tags: []string{"18.1", "19", "20"}, policy: types.Policy{Strategy: "tag", Constraint: ">=18"}, want: "20"},
		{name: "three-part tag strategy ignores partial tags", current: "3.1.2", tags: []string{"3.2", "3.1.3"}, policy: types.Policy{Strategy: "tag"}, want: "3.1.3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tagpolicy.Select(tt.current, tt.tags, tt.policy)
			if tt.wantError {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	got, err := tagpolicy.Version("v3.1.2-alpine", types.Policy{TagPattern: `v(?P<version>\d+\.\d+\.\d+)-alpine`})
	if err != nil {
		t.Fatal(err)
	}
	if got != "3.1.2" {
		t.Fatalf("got %q", got)
	}
	if _, err = tagpolicy.Version("1.2", types.Policy{}); err == nil {
		t.Fatal("expected incomplete version error")
	}
}

func TestResolveAutomaticStrategy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, ref string
		policy    types.Policy
		want      string
		wantError bool
	}{
		{name: "undeclared stable", ref: "app:1.2.3", want: "digest"},
		{name: "zero major", ref: "app:0.2.3", policy: types.Policy{Strategy: "auto"}, want: "tag"},
		{name: "v prefix", ref: "app:v1.2.3", policy: types.Policy{Strategy: "auto"}, want: "tag"},
		{name: "explicit auto", ref: "app:1.2.3", policy: types.Policy{Strategy: "auto"}, want: "tag"},
		{name: "latest", ref: "app:latest", want: "digest"},
		{name: "implicit latest", ref: "app", want: "digest"},
		{name: "major channel", ref: "app:3", want: "digest"},
		{name: "minor channel", ref: "app:3.1", want: "digest"},
		{name: "auto minor channel", ref: "app:3.1", policy: types.Policy{Strategy: "auto"}, want: "digest"},
		{name: "tag minor channel", ref: "app:18.6", policy: types.Policy{Strategy: "tag"}, want: "tag"},
		{name: "variant", ref: "app:3.1.2-alpine", policy: types.Policy{Strategy: "auto"}, want: "digest"},
		{name: "prerelease", ref: "app:3.1.2-rc.1", policy: types.Policy{Strategy: "auto"}, want: "digest"},
		{name: "digest override", ref: "app:3.1.2", policy: types.Policy{Strategy: "digest"}, want: "digest"},
		{name: "tag override", ref: "app:3.1.2", policy: types.Policy{Strategy: "tag"}, want: "tag"},
		{name: "constraint opts in", ref: "app:3.1.2-rc.1", policy: types.Policy{Constraint: ">=3.1.2-0 <4"}, want: "tag"},
		{name: "pattern opts in", ref: "app:3.1.2-alpine", policy: types.Policy{TagPattern: `(?P<version>\d+\.\d+\.\d+)-alpine`}, want: "tag"},
		{name: "invalid constraint", ref: "app:3.1.2", policy: types.Policy{Constraint: "invalid"}, wantError: true},
		{name: "invalid pattern", ref: "app:latest", policy: types.Policy{TagPattern: "["}, wantError: true},
		{name: "pattern mismatch", ref: "app:3.1.2", policy: types.Policy{TagPattern: `(?P<version>.*)-alpine`}, wantError: true},
		{name: "constraint on moving tag", ref: "app:latest", policy: types.Policy{Constraint: "3.x"}, wantError: true},
		{name: "explicit invalid tag", ref: "app:latest", policy: types.Policy{Strategy: "tag"}, wantError: true},
		{name: "unknown strategy", ref: "app:3.1.2", policy: types.Policy{Strategy: "other"}, wantError: true},
		{name: "invalid reference", ref: "not an image", wantError: true},
		{name: "pinned", ref: "app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", policy: types.Policy{Strategy: "tag"}, want: "digest"},
		{name: "image id", ref: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", want: "digest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tagpolicy.Resolve(tt.ref, tt.policy)
			if tt.wantError {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Strategy != tt.want {
				t.Fatalf("strategy = %q, want %q", got.Strategy, tt.want)
			}
			if got.Constraint != tt.policy.Constraint || got.TagPattern != tt.policy.TagPattern {
				t.Fatal("selection rules changed")
			}
		})
	}
}

func TestCandidatesRanksDeduplicatesAndFormatsVersions(t *testing.T) {
	t.Parallel()
	currentVersion, candidates, err := tagpolicy.Candidates(
		"1.0.0",
		[]string{"1.1.0", "v1.2.0", "1.2.0", "1.2.0", "2.0.0", "0.9.0", "latest"},
		types.Policy{Strategy: "tag"},
	)
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	if currentVersion != "1.0.0" {
		t.Fatalf("currentVersion = %q, want 1.0.0", currentVersion)
	}
	want := []tagpolicy.Candidate{
		{Tag: "1.2.0", Version: "1.2.0"},
		{Tag: "v1.2.0", Version: "1.2.0"},
		{Tag: "1.1.0", Version: "1.1.0"},
	}
	if !slices.Equal(candidates, want) {
		t.Fatalf("candidates = %#v, want %#v", candidates, want)
	}
}

func TestCandidatesKeepPartialPrecision(t *testing.T) {
	t.Parallel()
	currentVersion, candidates, err := tagpolicy.Candidates("18.6", []string{"18.7", "18", "18.7.1"}, types.Policy{Strategy: "tag"})
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	if currentVersion != "18.6" {
		t.Fatalf("currentVersion = %q, want 18.6", currentVersion)
	}
	want := []tagpolicy.Candidate{{Tag: "18.7", Version: "18.7"}}
	if !slices.Equal(candidates, want) {
		t.Fatalf("candidates = %#v, want %#v", candidates, want)
	}
}
