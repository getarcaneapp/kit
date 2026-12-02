package contextsource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"kit.getarcane.app/builds/types"
)

func TestParseGitBuildContextSource(t *testing.T) {
	tests := []struct {
		wantErr error
		want    *GitBuildContextSource
		name    string
		raw     string
		wantOK  bool
	}{
		{
			name:   "blank input",
			raw:    "   ",
			wantOK: false,
		},
		{
			name:   "local filesystem path",
			raw:    "/workspace/app",
			wantOK: false,
		},
		{
			name:   "repo url without fragment strips trailing slashes",
			raw:    "https://github.com/acme/app///",
			wantOK: true,
			want: &GitBuildContextSource{
				Raw:           "https://github.com/acme/app///",
				RepositoryURL: "https://github.com/acme/app",
			},
		},
		{
			name:   "branch only",
			raw:    "https://github.com/acme/app.git#main",
			wantOK: true,
			want: &GitBuildContextSource{
				Raw:           "https://github.com/acme/app.git#main",
				RepositoryURL: "https://github.com/acme/app.git",
				Ref:           "main",
			},
		},
		{
			name:   "branch and subdir",
			raw:    "https://github.com/acme/app.git#main:services/api",
			wantOK: true,
			want: &GitBuildContextSource{
				Raw:           "https://github.com/acme/app.git#main:services/api",
				RepositoryURL: "https://github.com/acme/app.git",
				Ref:           "main",
				Subdir:        "services/api",
			},
		},
		{
			name:    "empty fragment",
			raw:     "https://github.com/acme/app.git#   ",
			wantOK:  true,
			wantErr: &types.GitBuildContextFragmentRequiredError{},
		},
		{
			name:    "empty ref with subdir",
			raw:     "https://github.com/acme/app.git#:services/api",
			wantOK:  true,
			wantErr: &types.GitBuildContextRefRequiredError{},
		},
		{
			name:    "ref that looks like an option",
			raw:     "https://github.com/acme/app.git#--upload-pack=touch",
			wantOK:  true,
			wantErr: &types.GitBuildContextRefOptionError{},
		},
		{
			name:    "option ref with subdir",
			raw:     "https://github.com/acme/app.git# -c:src",
			wantOK:  true,
			wantErr: &types.GitBuildContextRefOptionError{},
		},
		{
			name:    "empty subdir",
			raw:     "https://github.com/acme/app.git#main: ",
			wantOK:  true,
			wantErr: &types.GitBuildContextSubdirRequiredError{},
		},
		{
			name:    "absolute subdir",
			raw:     "https://github.com/acme/app.git#main:/etc",
			wantOK:  true,
			wantErr: &types.GitBuildContextSubdirRelativeError{},
		},
		{
			name:    "rooted backslash subdir",
			raw:     `https://github.com/acme/app.git#main:\Windows\System32`,
			wantOK:  true,
			wantErr: &types.GitBuildContextSubdirRelativeError{},
		},
		{
			name:    "dot subdir",
			raw:     "https://github.com/acme/app.git#main:.",
			wantOK:  true,
			wantErr: &types.GitBuildContextSubdirEscapesRepositoryError{},
		},
		{
			name:    "parent escape subdir",
			raw:     "https://github.com/acme/app.git#main:a/../../secret",
			wantOK:  true,
			wantErr: &types.GitBuildContextSubdirEscapesRepositoryError{},
		},
		{
			name:    "backslash escape subdir",
			raw:     `https://github.com/acme/app.git#main:..\..\etc`,
			wantOK:  true,
			wantErr: &types.GitBuildContextSubdirEscapesRepositoryError{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, err := ParseGitBuildContextSource(tt.raw)
			assert.Equal(t, tt.wantOK, ok)
			if tt.wantErr != nil {
				require.EqualError(t, err, tt.wantErr.Error())
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNormalizeGitBuildContextSourceForMatch(t *testing.T) {
	assert.Equal(
		t,
		"https://github.com/acme/app",
		NormalizeGitBuildContextSourceForMatch("https://github.com/acme/app.git#main:services/api"),
	)
	assert.Equal(
		t,
		"https://github.com/acme/app",
		NormalizeGitBuildContextSourceForMatch("https://github.com/acme/app/#dev"),
	)
	assert.Empty(t, NormalizeGitBuildContextSourceForMatch("/workspace/app"))
	assert.Empty(t, NormalizeGitBuildContextSourceForMatch("https://github.com/acme/app.git#"))
}
