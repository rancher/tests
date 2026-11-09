//go:build (validation || infra.any || cluster.any || extended) && !sanity && !stress && !2.8 && !2.9 && !2.10 && !2.11 && !2.12 && !2.13 && !2.14 && !2.15

package activedirectory

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/rancher/shepherd/clients/rancher"
	v3 "github.com/rancher/shepherd/clients/rancher/generated/management/v3"
	"github.com/rancher/shepherd/extensions/clusters"
	extuserapi "github.com/rancher/shepherd/extensions/kubeapi/users"
	"github.com/rancher/shepherd/pkg/config"
	"github.com/rancher/shepherd/pkg/session"
	authactions "github.com/rancher/tests/actions/auth"
	authconfigsapi "github.com/rancher/tests/actions/kubeapi/authconfigs"
	rbacapi "github.com/rancher/tests/actions/kubeapi/rbac"
	usersapi "github.com/rancher/tests/actions/kubeapi/users"
	"github.com/rancher/tests/actions/rbac"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

const (
	principalIDAttribute        = "sAMAccountName"
	principalIDChangedAttribute = "cn"
	principalIDSharedAttribute  = "description"
)

type ActiveDirectoryPrincipalIDTestSuite struct {
	suite.Suite
	session    *session.Session
	client     *rancher.Client
	clusterID  string
	adminUser  *v3.User
	authConfig *authactions.AuthConfig
}

func (a *ActiveDirectoryPrincipalIDTestSuite) TearDownSuite() {
	a.session.Cleanup()
}

func (a *ActiveDirectoryPrincipalIDTestSuite) SetupSuite() {
	a.session = session.NewSession()
	a.T().Cleanup(a.session.Cleanup)

	client, err := rancher.NewClient("", a.session)
	require.NoError(a.T(), err, "Failed to create Rancher client")
	a.client = client

	a.authConfig = new(authactions.AuthConfig)
	config.LoadConfig(authactions.ActiveDirectoryAuthInput, a.authConfig)
	require.NotEmpty(a.T(), a.authConfig.Users, "The Active Directory configuration should name the users of its group")

	clusterName := client.RancherConfig.ClusterName
	require.NotEmpty(a.T(), clusterName, "Cluster name should be set")
	a.clusterID, err = clusters.GetClusterIDByName(a.client, clusterName)
	require.NoError(a.T(), err, "Error getting cluster ID for cluster: %s", clusterName)

	a.adminUser = &v3.User{
		Username: client.Auth.ActiveDirectory.Config.Users.Admin.Username,
		Password: client.Auth.ActiveDirectory.Config.Users.Admin.Password,
	}

	inUse, err := usersapi.FindProviderPrincipalsInUse(a.client, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to look for Active Directory users and bindings")
	if len(inUse) > 0 {
		a.T().Skipf("Active Directory is in use on this Rancher: disabling it would delete %d users and bindings, such as %s", len(inUse), inUse[0])
	}

	require.NoError(a.T(), authactions.EnsureAuthConfigPresent(a.client, authactions.ActiveDirectory), "Failed to ensure the Active Directory auth config exists")

	restore, err := authactions.CaptureActiveDirectoryRestore(a.client)
	require.NoError(a.T(), err, "Failed to record the Active Directory settings to restore")
	a.session.RegisterCleanupFunc(restore)

	a.T().Log("Disabling Active Directory so it can be enabled with principal ID attributes")
	require.NoError(a.T(), authactions.DisableAuthProviderAndWait(a.client, authactions.ActiveDirectory), "Failed to disable Active Directory")

	a.T().Logf("Enabling Active Directory with userIDAttribute and groupIDAttribute %s", principalIDAttribute)
	require.NoError(a.T(), authactions.EnableActiveDirectoryWithIDAttributes(a.client, principalIDAttribute, principalIDAttribute), "Failed to enable Active Directory with principal ID attributes")
}

func (a *ActiveDirectoryPrincipalIDTestSuite) TestActiveDirectoryLoginUsesUserIDAttribute() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(a.client, a.session, a.adminUser, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	adUser := a.authConfig.Users[0]
	userClient, err := authactions.LoginAsAuthUser(authAdmin, &v3.User{Username: adUser.Username, Password: adUser.Password}, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Active Directory user %s should be able to log in", adUser.Username)

	user, err := extuserapi.GetUserByName(authAdmin, userClient.UserID)
	require.NoError(a.T(), err)

	expectedPrincipalID := authactions.FormatPrincipalID(authactions.ActiveDirectory, authactions.PrincipalTypeUser, adUser.Username)
	require.True(a.T(), slices.ContainsFunc(user.PrincipalIDs, func(principalID string) bool { return strings.EqualFold(principalID, expectedPrincipalID) }),
		"The login should identify the user by its %s attribute, got %v", principalIDAttribute, user.PrincipalIDs)

	for _, principalID := range user.PrincipalIDs {
		if strings.HasPrefix(principalID, authactions.FormatPrincipalID(authactions.ActiveDirectory, authactions.PrincipalTypeUser, "")) {
			require.True(a.T(), strings.EqualFold(expectedPrincipalID, principalID), "The user should carry no DN-based Active Directory principal, got %s", principalID)
		}
	}
}

func (a *ActiveDirectoryPrincipalIDTestSuite) TestActiveDirectoryPrincipalSearchReturnsIDAttributeValues() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(a.client, a.session, a.adminUser, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	userName := a.authConfig.Users[0].Username
	expectedUserPrincipalID := authactions.FormatPrincipalID(authactions.ActiveDirectory, authactions.PrincipalTypeUser, userName)
	err = authactions.VerifyPrincipalSearchByTypeReturnsOnly(authAdmin, userName, authactions.PrincipalTypeUser, expectedUserPrincipalID)
	require.NoError(a.T(), err, "A user search should return the ID built from the %s attribute", principalIDAttribute)

	expectedGroupPrincipalID := authactions.FormatPrincipalID(authactions.ActiveDirectory, authactions.PrincipalTypeGroup, a.authConfig.Group)
	err = authactions.VerifyPrincipalSearchByTypeReturnsOnly(authAdmin, a.authConfig.Group, authactions.PrincipalTypeGroup, expectedGroupPrincipalID)
	require.NoError(a.T(), err, "A group search should return the ID built from the %s attribute", principalIDAttribute)
}

func (a *ActiveDirectoryPrincipalIDTestSuite) TestActiveDirectoryGroupBindingUsesGroupIDAttribute() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(a.client, a.session, a.adminUser, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	groupPrincipalID := authactions.FormatPrincipalID(authactions.ActiveDirectory, authactions.PrincipalTypeGroup, a.authConfig.Group)
	_, err = rbacapi.CreateGroupClusterRoleTemplateBinding(authAdmin, a.clusterID, groupPrincipalID, rbac.ClusterMember.String())
	require.NoError(a.T(), err, "Failed to bind group %s to cluster %s", groupPrincipalID, a.clusterID)

	for _, adUser := range a.authConfig.Users {
		userClient, err := authactions.LoginAsAuthUser(authAdmin, &v3.User{Username: adUser.Username, Password: adUser.Password}, authactions.ActiveDirectory)
		require.NoError(a.T(), err, "Active Directory user %s should be able to log in", adUser.Username)

		require.NoError(a.T(), rbacapi.VerifyUserCanI(userClient, a.clusterID, rbacapi.ListVerb, "", rbacapi.NodesResource, "", "", true),
			"The binding on group %s should give its member %s access to cluster %s", groupPrincipalID, adUser.Username, a.clusterID)
	}
}

func (a *ActiveDirectoryPrincipalIDTestSuite) TestActiveDirectoryNestedGroupBindingUsesGroupIDAttribute() {
	require.True(a.T(), a.client.Auth.ActiveDirectory.Config.Groups.NestedGroupMembershipEnabled, "Nested group membership must be enabled under activeDirectory.groups for this test")
	require.NotEmpty(a.T(), a.authConfig.NestedGroup, "The Active Directory configuration should name the top group of the nested hierarchy")
	require.NotEmpty(a.T(), a.authConfig.TripleNestedUsers, "The Active Directory configuration should name the users two levels below the top group")

	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(a.client, a.session, a.adminUser, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	topGroupPrincipalID := authactions.FormatPrincipalID(authactions.ActiveDirectory, authactions.PrincipalTypeGroup, a.authConfig.NestedGroup)
	_, err = rbacapi.CreateGroupClusterRoleTemplateBinding(authAdmin, a.clusterID, topGroupPrincipalID, rbac.ClusterMember.String())
	require.NoError(a.T(), err, "Failed to bind group %s to cluster %s", topGroupPrincipalID, a.clusterID)

	adUser := a.authConfig.TripleNestedUsers[0]
	userClient, err := authactions.LoginAsAuthUser(authAdmin, &v3.User{Username: adUser.Username, Password: adUser.Password}, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Active Directory user %s should be able to log in", adUser.Username)

	require.NoError(a.T(), rbacapi.VerifyUserCanI(userClient, a.clusterID, rbacapi.ListVerb, "", rbacapi.NodesResource, "", "", true),
		"The binding on group %s should reach %s two levels down the nested groups", topGroupPrincipalID, adUser.Username)
}

func (a *ActiveDirectoryPrincipalIDTestSuite) TestActiveDirectoryTestAndApplyRejectsIDAttributeChangeWhileEnabled() {
	tests := []struct {
		name             string
		userIDAttribute  string
		groupIDAttribute string
		message          string
	}{
		{"Changed user attribute", principalIDChangedAttribute, principalIDAttribute, "userIDAttribute cannot be changed on an enabled provider"},
		{"Cleared user attribute", "", principalIDAttribute, "userIDAttribute cannot be changed on an enabled provider"},
		{"Changed group attribute", principalIDAttribute, principalIDChangedAttribute, "groupIDAttribute cannot be changed on an enabled provider"},
		{"Cleared group attribute", principalIDAttribute, "", "groupIDAttribute cannot be changed on an enabled provider"},
	}

	for _, tt := range tests {
		a.Run(tt.name, func() {
			err := authactions.ActiveDirectoryTestAndApply(a.client, tt.userIDAttribute, tt.groupIDAttribute)
			assert.NoError(a.T(), authactions.VerifyAPIError(err, http.StatusUnprocessableEntity, "InvalidBodyContent", tt.message))
		})
	}

	userIDAttribute, groupIDAttribute, err := authconfigsapi.FindAuthConfigIDAttributes(a.client, authactions.ActiveDirectory)
	require.NoError(a.T(), err)
	require.Equal(a.T(), principalIDAttribute, userIDAttribute, "The rejected requests should leave userIDAttribute unchanged")
	require.Equal(a.T(), principalIDAttribute, groupIDAttribute, "The rejected requests should leave groupIDAttribute unchanged")
}

func (a *ActiveDirectoryPrincipalIDTestSuite) TestActiveDirectoryWebhookRejectsIDAttributeChangeWhileEnabled() {
	tests := []struct {
		name  string
		patch map[string]any
	}{
		{"Changed user attribute", map[string]any{authconfigsapi.UserIDAttributeField: principalIDChangedAttribute}},
		{"Cleared user attribute", map[string]any{authconfigsapi.UserIDAttributeField: ""}},
		{"Changed group attribute", map[string]any{authconfigsapi.GroupIDAttributeField: principalIDChangedAttribute}},
		{"Cleared group attribute", map[string]any{authconfigsapi.GroupIDAttributeField: ""}},
	}

	for _, tt := range tests {
		a.Run(tt.name, func() {
			err := authconfigsapi.PatchAuthConfig(a.client, authactions.ActiveDirectory, tt.patch)
			assert.True(a.T(), apierrors.IsBadRequest(err), "The webhook should reject the change as a bad request, got: %v", err)
			assert.ErrorContains(a.T(), err, "field is immutable when the provider is enabled")
		})
	}

	userIDAttribute, groupIDAttribute, err := authconfigsapi.FindAuthConfigIDAttributes(a.client, authactions.ActiveDirectory)
	require.NoError(a.T(), err)
	require.Equal(a.T(), principalIDAttribute, userIDAttribute, "The rejected patches should leave userIDAttribute unchanged")
	require.Equal(a.T(), principalIDAttribute, groupIDAttribute, "The rejected patches should leave groupIDAttribute unchanged")
}

func (a *ActiveDirectoryPrincipalIDTestSuite) TestActiveDirectorySharedUserIDAttributeValueDoesNotShareAdminAccount() {
	subSession := a.session.NewSession()
	defer subSession.Cleanup()

	subSession.RegisterCleanupFunc(func() error {
		return authactions.ReenableActiveDirectoryWithIDAttributes(a.client, principalIDAttribute, principalIDAttribute)
	})

	require.NoError(a.T(), authactions.DisableAuthProviderAndWait(a.client, authactions.ActiveDirectory), "Failed to disable Active Directory")

	err := authactions.EnableActiveDirectoryWithIDAttributes(a.client, principalIDSharedAttribute, principalIDAttribute)
	require.NoError(a.T(), err, "Failed to enable Active Directory with userIDAttribute %s", principalIDSharedAttribute)

	authSession, authAdmin, err := authactions.SetupAuthenticatedSession(a.client, subSession, a.adminUser, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer authSession.Cleanup()

	admin, err := extuserapi.GetUserByName(authAdmin, authAdmin.UserID)
	require.NoError(a.T(), err)

	userPrincipalPrefix := authactions.FormatPrincipalID(authactions.ActiveDirectory, authactions.PrincipalTypeUser, "")
	adminPrincipalIndex := slices.IndexFunc(admin.PrincipalIDs, func(principalID string) bool { return strings.HasPrefix(principalID, userPrincipalPrefix) })
	require.GreaterOrEqual(a.T(), adminPrincipalIndex, 0, "The provider admin should carry an Active Directory principal, got %v", admin.PrincipalIDs)
	adminPrincipalID := admin.PrincipalIDs[adminPrincipalIndex]
	sharedValue := strings.TrimPrefix(adminPrincipalID, userPrincipalPrefix)

	err = authactions.VerifyPrincipalByID(authAdmin, adminPrincipalID, authactions.ActiveDirectory, authactions.PrincipalTypeUser)
	if err == nil {
		a.T().Skipf("The provider admin's %s value %q is unique in this directory, so no other user can share it", principalIDSharedAttribute, sharedValue)
	}
	require.NoError(a.T(), authactions.VerifyAPIError(err, http.StatusConflict, "Conflict", fmt.Sprintf("multiple entries found for %s=%s", principalIDSharedAttribute, sharedValue)),
		"Looking up %s should be refused with 409 while several entries share it", adminPrincipalID)

	adUser := a.authConfig.Users[0]
	userClient, loginErr := authactions.LoginAsAuthUser(authAdmin, &v3.User{Username: adUser.Username, Password: adUser.Password}, authactions.ActiveDirectory)
	if loginErr == nil {
		require.NotEqual(a.T(), authAdmin.UserID, userClient.UserID, "%s logged in to the provider admin's Rancher user %s because both share %s=%s",
			adUser.Username, authAdmin.UserID, principalIDSharedAttribute, sharedValue)
	}

	require.NoError(a.T(), authactions.VerifyLoginRefused(loginErr, http.StatusUnauthorized), "Logging in as %s should be refused with 401 while several entries share %s=%s", adUser.Username, principalIDSharedAttribute, sharedValue)
}

func TestActiveDirectoryPrincipalIDTestSuite(t *testing.T) {
	suite.Run(t, new(ActiveDirectoryPrincipalIDTestSuite))
}
