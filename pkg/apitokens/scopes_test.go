package apitokens

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAScopedToken(t *testing.T) {
	_, record, err := New(Request{
		Name: "app", Scope: ScopeWorkspace, Scopes: []string{"apps:deploy", "projects:read", "apps:deploy"},
		Projects: []string{"shop/production", "blog", "blog/staging"},
	}, time.Now())
	require.NoError(t, err)
	require.Equal(t, []string{"projects:read", "apps:deploy"}, record.Scopes)
	require.Equal(t, []string{"blog", "shop/production"}, record.Projects, "blog has all its environments already")
	require.Equal(t, RoleAdmin, record.Role)
	require.True(t, record.Scoped() && record.Limited() && record.Has("apps:deploy"))
	require.False(t, record.Has("apps:write"))
}

func TestATokenThatOnlyReadsIsNoAdmin(t *testing.T) {
	_, record, err := New(Request{Name: "app", Scope: ScopeWorkspace, Scopes: []string{"apps:read", "logs:read"}}, time.Now())
	require.NoError(t, err)
	require.Equal(t, RoleObserver, record.Role)
	_, record, err = New(Request{Name: "app", Scope: ScopeWorkspace, Scopes: []string{"databases:connect"}}, time.Now())
	require.NoError(t, err)
	require.Equal(t, RoleAdmin, record.Role, "a password is more than an observer reads")
}

func TestATokenWithoutScopesIsAsBefore(t *testing.T) {
	_, record, err := New(Request{Name: "ci", Scope: ScopeWorkspace, Role: RoleAdmin}, time.Now())
	require.NoError(t, err)
	require.False(t, record.Scoped() || record.Limited())
	_, _, err = New(Request{Name: "ci", Scope: ScopeProject, Project: "p", Environment: "e", Scopes: []string{"apps:read"}}, time.Now())
	require.Error(t, err)
}

func TestScopesAsPermissions(t *testing.T) {
	all := make([]string, 0, len(Scopes))
	for _, scope := range Scopes {
		all = append(all, scope.Name)
	}
	require.Equal(t, all, ScopesOfPermissions(PermissionsOfScopes(all)))
	require.Empty(t, ScopesOfPermissions(map[string][]string{"apps": {"fly"}}))
}
