package github

// Cases ported from mise's static_helpers.rs.

import (
	"reflect"
	"testing"
)

func TestTagCandidates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		version string
		repo    string
		want    []string
	}{
		{name: "numeric", version: "1.2.3", repo: "test/repo", want: []string{"v1.2.3", "1.2.3", "repo@1.2.3", "test/repo@1.2.3"}},
		{name: "latest", version: "latest", repo: "test/repo", want: []string{"latest"}},
		{name: "leading v", version: "v1.2.3", repo: "", want: []string{"v1.2.3", "1.2.3"}},
		{name: "repeated leading v", version: "vv1.2.3", repo: "", want: []string{"vv1.2.3", "1.2.3"}},
		{
			name:    "decorated tag",
			version: "cli-2.6.0",
			repo:    "mobile-dev-inc/maestro",
			want:    []string{"cli-2.6.0", "vcli-2.6.0", "maestro@cli-2.6.0", "mobile-dev-inc/maestro@cli-2.6.0"},
		},
		{name: "tag with slash", version: "kustomize/v5.8.1", repo: "", want: []string{"kustomize/v5.8.1", "vkustomize/v5.8.1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tagCandidates(tt.version, tt.repo); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("tagCandidates(%q, %q) = %#v, want %#v", tt.version, tt.repo, got, tt.want)
			}
		})
	}
}
