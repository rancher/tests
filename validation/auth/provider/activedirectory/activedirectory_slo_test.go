//go:build (validation || infra.any || cluster.any || extended) && !sanity && !stress && !2.8 && !2.9 && !2.10 && !2.11 && !2.12

package activedirectory

import (
	"errors"
	"net/http"
	"testing"

	"github.com/rancher/shepherd/clients/rancher"
	v3 "github.com/rancher/shepherd/clients/rancher/generated/management/v3"
	"github.com/rancher/shepherd/pkg/clientbase"
	"github.com/rancher/shepherd/pkg/session"
	authactions "github.com/rancher/tests/actions/auth"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type ActiveDirectorySLOTestSuite struct {
	suite.Suite
	session   *session.Session
	client    *rancher.Client
	adminUser *v3.User
}

func (a *ActiveDirectorySLOTestSuite) SetupSuite() {
	a.session = session.NewSession()

	client, err := rancher.NewClient("", a.session)
	require.NoError(a.T(), err, "Failed to create Rancher client")
	a.client = client

	logrus.Info("Setting up admin user credentials for Active Directory authentication")
	a.adminUser = &v3.User{
		Username: client.Auth.ActiveDirectory.Config.Users.Admin.Username,
		Password: client.Auth.ActiveDirectory.Config.Users.Admin.Password,
	}
}

func (a *ActiveDirectorySLOTestSuite) TearDownSuite() {
	defer a.session.Cleanup()

	if a.client != nil {
		authConfig, err := a.client.Management.AuthConfig.ByID(authactions.ActiveDirectory)
		if err == nil && authConfig.Enabled {
			logrus.Info("Disabling Active Directory authentication after test suite")
			err := a.client.Auth.ActiveDirectory.Disable()
			require.NoError(a.T(), err, "Failed to disable Active Directory in teardown")
		}
	}
}

func (a *ActiveDirectorySLOTestSuite) TestActiveDirectoryLogoutAllEndsOnlyTheRancherSession() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(a.client, a.session, a.adminUser, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	redirectURL, err := authactions.LogoutAll(authAdmin, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Rancher should accept logout-all for Active Directory")
	require.Empty(a.T(), redirectURL, "Active Directory has no identity provider session to end, so logout-all should send the browser nowhere")

	_, err = authAdmin.Management.User.ByID(authAdmin.UserID)

	var apiError *clientbase.APIError
	require.True(a.T(), errors.As(err, &apiError), "The ended session should be refused by the API, got: %v", err)
	require.Equal(a.T(), http.StatusUnauthorized, apiError.StatusCode, "Logout-all should delete the Rancher session token")
}

func (a *ActiveDirectorySLOTestSuite) TestActiveDirectoryReportsNoSingleLogoutSupport() {
	subSession, _, err := authactions.SetupAuthenticatedSession(a.client, a.session, a.adminUser, authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	authConfig, err := a.client.Management.AuthConfig.ByID(authactions.ActiveDirectory)
	require.NoError(a.T(), err, "Failed to read the Active Directory auth config")
	require.False(a.T(), authConfig.LogoutAllSupported, "Active Directory should report that it does not support single logout")
}

func TestActiveDirectorySLOSuite(t *testing.T) {
	suite.Run(t, new(ActiveDirectorySLOTestSuite))
}
