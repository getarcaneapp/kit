package deps

import (
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"

	"kit.getarcane.app/updater/labels"
)

func TestContainerSorterOrdersDependenciesFirst(t *testing.T) {
	sorter := NewContainerSorter([]ContainerWithDeps{
		{Name: "web", DependsOn: []string{"db"}},
		{Name: "db"},
	})

	got, err := sorter.Sort()
	if err != nil {
		t.Fatalf("Sort() error = %v", err)
	}
	if len(got) != 2 || got[0].Name != "db" || got[1].Name != "web" {
		t.Fatalf("Sort() = %#v, want db then web", got)
	}
}

func TestUpdateImplicitRestart(t *testing.T) {
	containers := []ContainerWithDeps{
		{Name: "web", DependsOn: []string{"db"}},
		{Name: "db"},
	}
	marked := map[string]bool{"db": true}

	got := UpdateImplicitRestart(containers, marked)
	if len(got) != 1 || got[0] != "web" {
		t.Fatalf("UpdateImplicitRestart() = %#v, want web", got)
	}
	if !marked["web"] {
		t.Fatal("web was not marked for restart")
	}
}

func TestContainerSorterReportsCyclePath(t *testing.T) {
	sorter := NewContainerSorter([]ContainerWithDeps{
		{Name: "a", DependsOn: []string{"b"}},
		{Name: "b", DependsOn: []string{"a"}},
	})

	_, err := sorter.Sort()
	if err == nil {
		t.Fatal("Sort() error = nil, want circular dependency")
	}
	if got, want := err.Error(), "circular dependency detected: a -> b -> a"; got != want {
		t.Fatalf("Sort() error = %q, want %q", got, want)
	}
}

func TestExtractContainerDepsStripsLeadingSlashes(t *testing.T) {
	got := ExtractContainerDeps(t.Context(), nil, "web", container.Summary{ID: "web-id"}, container.InspectResponse{
		Config: &container.Config{
			Labels: map[string]string{labels.LabelDependsOn: " /db , /cache "},
		},
		HostConfig: &container.HostConfig{
			Links:       []string{"/redis:redis"},
			NetworkMode: "container:/vpn",
		},
	})
	if !slices.Equal(got.DependsOn, []string{"db", "cache"}) {
		t.Fatalf("DependsOn = %#v, want [db cache]", got.DependsOn)
	}
	if !slices.Equal(got.NetworkDeps, []string{"vpn"}) {
		t.Fatalf("NetworkDeps = %#v, want [vpn]", got.NetworkDeps)
	}
	if !slices.Equal(got.Links, []string{"redis"}) {
		t.Fatalf("Links = %#v, want [redis]", got.Links)
	}
}
