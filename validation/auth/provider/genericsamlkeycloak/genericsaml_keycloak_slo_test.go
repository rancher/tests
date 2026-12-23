//go:build (validation || infra.any || cluster.any || extended) && !sanity && !stress && !2.11 && !2.12 && !2.13 && !2.14 && !2.15

package genericsamlkeycloak

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/rancher/shepherd/clients/keycloak"
	"github.com/rancher/shepherd/clients/rancher"
	v3 "github.com/rancher/shepherd/clients/rancher/generated/management/v3"
	authext "github.com/rancher/shepherd/extensions/auth"
	"github.com/rancher/shepherd/pkg/session"
	authactions "github.com/rancher/tests/actions/auth"
	authconfigsapi "github.com/rancher/tests/actions/kubeapi/authconfigs"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type GenericSAMLKeycloakSLOTestSuite struct {
	suite.Suite
	session         *session.Session
	keycloakSession *session.Session
	client          *rancher.Client
	keycloak        *keycloak.Client
	adminUser       *v3.User
}

func (g *GenericSAMLKeycloakSLOTestSuite) SetupSuite() {
	g.session = session.NewSession()
	g.keycloakSession = session.NewSession()

	client, err := rancher.NewClient("", g.session)
	require.NoError(g.T(), err, "Failed to create Rancher client")
	g.client = client

	logrus.Info("Connecting to Keycloak as a realm administrator")
	g.keycloak, err = authactions.NewKeycloakClient(g.keycloakSession)
	require.NoError(g.T(), err, "Failed to create Keycloak admin client")

	logrus.Info("Registering the Rancher generic SAML client and the administrator account single logout is tested with")
	fixture, err := authactions.SetupGenericSAMLKeycloak(g.client, g.keycloak)
	require.NoError(g.T(), err, "Failed to set up the Keycloak realm for generic SAML")

	g.adminUser = &v3.User{
		Username: fixture.Admin.Username,
		Password: fixture.Admin.Password,
	}
}

func (g *GenericSAMLKeycloakSLOTestSuite) TearDownSuite() {
	defer g.keycloakSession.Cleanup()
	defer g.session.Cleanup()

	if g.client != nil {
		authConfig, err := g.client.Management.AuthConfig.ByID(authactions.GenericSAML)
		if err == nil && authConfig.Enabled {
			logrus.Info("Disabling generic SAML authentication after test suite")
			err := g.client.Auth.GenericSAML.Disable()
			require.NoError(g.T(), err, "Failed to disable generic SAML in teardown")
		}
	}
}

func (g *GenericSAMLKeycloakSLOTestSuite) TestGenericSAMLLogoutAllOffersTheIdentityProviderRedirect() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(g.client, g.session, g.adminUser, authactions.GenericSAML)
	require.NoError(g.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	originalEnabled, originalForced, err := authconfigsapi.FindLogoutAllSettings(g.client, authactions.GenericSAML)
	require.NoError(g.T(), err, "Failed to read the single logout settings")

	err = g.client.Auth.GenericSAML.UpdateLogoutAll(true, false)
	require.NoError(g.T(), err, "Failed to turn single logout on")
	subSession.RegisterCleanupFunc(func() error {
		return g.client.Auth.GenericSAML.UpdateLogoutAll(originalEnabled, originalForced)
	})

	redirectURL, err := authactions.LogoutAll(authAdmin, authactions.GenericSAML)
	require.NoError(g.T(), err, "Rancher should answer logout-all with the address that ends the Keycloak session")

	logoutRequest, err := url.Parse(redirectURL)
	require.NoError(g.T(), err, "logout-all should answer with a parseable address, got [%v]", redirectURL)

	samlEndpoint := fmt.Sprintf("%s/realms/%s/protocol/saml", strings.TrimSuffix(g.keycloak.Config.Host, "/"), g.keycloak.Realm())
	require.True(g.T(), strings.HasPrefix(redirectURL, samlEndpoint),
		"logout-all should send the browser to the realm's SAML endpoint [%v], got [%v]", samlEndpoint, redirectURL)

	require.NotEmpty(g.T(), logoutRequest.Query().Get("SAMLRequest"),
		"The redirect should carry the SAML logout request Keycloak ends the session with, got [%v]", redirectURL)
}

func (g *GenericSAMLKeycloakSLOTestSuite) TestGenericSAMLLogoutAllDisabledRefusesTheRedirect() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(g.client, g.session, g.adminUser, authactions.GenericSAML)
	require.NoError(g.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	originalEnabled, originalForced, err := authconfigsapi.FindLogoutAllSettings(g.client, authactions.GenericSAML)
	require.NoError(g.T(), err, "Failed to read the single logout settings")

	err = g.client.Auth.GenericSAML.UpdateLogoutAll(false, false)
	require.NoError(g.T(), err, "Failed to turn single logout off")
	subSession.RegisterCleanupFunc(func() error {
		return g.client.Auth.GenericSAML.UpdateLogoutAll(originalEnabled, originalForced)
	})

	_, err = authactions.LogoutAll(authAdmin, authactions.GenericSAML)
	require.NoError(g.T(), authactions.VerifyLogoutRefused(err, http.StatusInternalServerError),
		"A provider that is not configured for single logout should refuse logout-all rather than answer with a redirect")

	_, err = authAdmin.Management.User.ByID(authAdmin.UserID)
	require.NoError(g.T(), err, "The refused logout-all should leave the session in place")
}

func (g *GenericSAMLKeycloakSLOTestSuite) TestGenericSAMLLogoutAllForcedRejectsAPlainLogout() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(g.client, g.session, g.adminUser, authactions.GenericSAML)
	require.NoError(g.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	originalEnabled, originalForced, err := authconfigsapi.FindLogoutAllSettings(g.client, authactions.GenericSAML)
	require.NoError(g.T(), err, "Failed to read the single logout settings")

	err = g.client.Auth.GenericSAML.UpdateLogoutAll(true, true)
	require.NoError(g.T(), err, "Failed to force single logout")
	subSession.RegisterCleanupFunc(func() error {
		return g.client.Auth.GenericSAML.UpdateLogoutAll(originalEnabled, originalForced)
	})

	err = authext.Logout(authAdmin)
	require.NoError(g.T(), authactions.VerifyLogoutRefused(err, http.StatusInternalServerError),
		"A provider configured for forced single logout should turn a plain logout away, so the session can only be ended at Keycloak")

	_, err = authAdmin.Management.User.ByID(authAdmin.UserID)
	require.NoError(g.T(), err, "The refused plain logout should leave the session in place")
}

func TestGenericSAMLSLOSuite(t *testing.T) {
	suite.Run(t, new(GenericSAMLKeycloakSLOTestSuite))
}
