//go:build (validation || infra.any || cluster.any || extended) && !sanity && !stress && !2.8 && !2.9 && !2.10 && !2.11 && !2.12

package openldap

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

type OpenLDAPSLOTestSuite struct {
	suite.Suite
	session   *session.Session
	client    *rancher.Client
	adminUser *v3.User
}

func (a *OpenLDAPSLOTestSuite) SetupSuite() {
	a.session = session.NewSession()

	client, err := rancher.NewClient("", a.session)
	require.NoError(a.T(), err, "Failed to create Rancher client")
	a.client = client

	logrus.Info("Setting up admin user credentials for OpenLDAP authentication")
	a.adminUser = &v3.User{
		Username: client.Auth.OLDAP.Config.Users.Admin.Username,
		Password: client.Auth.OLDAP.Config.Users.Admin.Password,
	}
}

func (a *OpenLDAPSLOTestSuite) TearDownSuite() {
	defer a.session.Cleanup()

	if a.client != nil {
		authConfig, err := a.client.Management.AuthConfig.ByID(authactions.OpenLdap)
		if err == nil && authConfig.Enabled {
			logrus.Info("Disabling OpenLDAP authentication after test suite")
			err := a.client.Auth.OLDAP.Disable()
			require.NoError(a.T(), err, "Failed to disable OpenLDAP in teardown")
		}
	}
}

func (a *OpenLDAPSLOTestSuite) TestOpenLDAPLogoutAllEndsOnlyTheRancherSession() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(a.client, a.session, a.adminUser, authactions.OpenLdap)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	redirectURL, err := authactions.LogoutAll(authAdmin, authactions.OpenLdap)
	require.NoError(a.T(), err, "Rancher should accept logout-all for OpenLDAP")
	require.Empty(a.T(), redirectURL, "OpenLDAP has no identity provider session to end, so logout-all should send the browser nowhere")

	_, err = authAdmin.Management.User.ByID(authAdmin.UserID)

	var apiError *clientbase.APIError
	require.True(a.T(), errors.As(err, &apiError), "The ended session should be refused by the API, got: %v", err)
	require.Equal(a.T(), http.StatusUnauthorized, apiError.StatusCode, "Logout-all should delete the Rancher session token")
}

func (a *OpenLDAPSLOTestSuite) TestOpenLDAPReportsNoSingleLogoutSupport() {
	subSession, _, err := authactions.SetupAuthenticatedSession(a.client, a.session, a.adminUser, authactions.OpenLdap)
	require.NoError(a.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	authConfig, err := a.client.Management.AuthConfig.ByID(authactions.OpenLdap)
	require.NoError(a.T(), err, "Failed to read the OpenLDAP auth config")
	require.False(a.T(), authConfig.LogoutAllSupported, "OpenLDAP should report that it does not support single logout")
}

func TestOpenLDAPSLOSuite(t *testing.T) {
	suite.Run(t, new(OpenLDAPSLOTestSuite))
}
