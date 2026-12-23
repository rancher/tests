//go:build (validation || infra.any || cluster.any || extended) && !sanity && !stress && !2.8 && !2.9 && !2.10 && !2.11 && !2.12 && !2.13

package keycloakoidc

import (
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

type KeycloakOIDCSLOTestSuite struct {
	suite.Suite
	session         *session.Session
	keycloakSession *session.Session
	client          *rancher.Client
	keycloak        *keycloak.Client
	adminUser       *v3.User
}

func (k *KeycloakOIDCSLOTestSuite) SetupSuite() {
	k.session = session.NewSession()
	k.keycloakSession = session.NewSession()

	client, err := rancher.NewClient("", k.session)
	require.NoError(k.T(), err, "Failed to create Rancher client")
	k.client = client

	logrus.Info("Connecting to Keycloak as a realm administrator")
	k.keycloak, err = authactions.NewKeycloakOIDCClient(k.keycloakSession)
	require.NoError(k.T(), err, "Failed to create Keycloak admin client")

	logrus.Info("Registering the Rancher OpenID Connect client and the administrator account single logout is tested with")
	fixture, err := authactions.SetupKeycloakOIDC(k.client, k.keycloak)
	require.NoError(k.T(), err, "Failed to set up the Keycloak realm for Keycloak OIDC")

	k.adminUser = &v3.User{
		Username: fixture.Admin.Username,
		Password: fixture.Admin.Password,
	}
}

func (k *KeycloakOIDCSLOTestSuite) TearDownSuite() {
	defer k.keycloakSession.Cleanup()
	defer k.session.Cleanup()

	if k.client != nil {
		authConfig, err := k.client.Management.AuthConfig.ByID(authactions.KeycloakOIDC)
		if err == nil && authConfig.Enabled {
			logrus.Info("Disabling Keycloak OIDC authentication after test suite")
			err := k.client.Auth.KeycloakOIDC.Disable()
			require.NoError(k.T(), err, "Failed to disable Keycloak OIDC in teardown")
		}
	}
}

func (k *KeycloakOIDCSLOTestSuite) TestKeycloakOIDCLogoutAllOffersTheIdentityProviderRedirect() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(k.client, k.session, k.adminUser, authactions.KeycloakOIDC)
	require.NoError(k.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	originalEnabled, originalForced, err := authconfigsapi.FindLogoutAllSettings(k.client, authactions.KeycloakOIDC)
	require.NoError(k.T(), err, "Failed to read the single logout settings")

	err = k.client.Auth.KeycloakOIDC.UpdateLogoutAll(true, false)
	require.NoError(k.T(), err, "Failed to turn single logout on")
	subSession.RegisterCleanupFunc(func() error {
		return k.client.Auth.KeycloakOIDC.UpdateLogoutAll(originalEnabled, originalForced)
	})

	redirectURL, err := authactions.LogoutAll(authAdmin, authactions.KeycloakOIDC)
	require.NoError(k.T(), err, "Rancher should answer logout-all with the address that ends the Keycloak session")

	logoutRequest, err := url.Parse(redirectURL)
	require.NoError(k.T(), err, "logout-all should answer with a parseable address, got [%v]", redirectURL)

	providerConfig := k.client.Auth.KeycloakOIDC.Config
	require.True(k.T(), strings.HasPrefix(redirectURL, providerConfig.EndSessionEndpoint),
		"logout-all should send the browser to the realm's end session endpoint [%v], got [%v]",
		providerConfig.EndSessionEndpoint, redirectURL)

	require.Equal(k.T(), providerConfig.ClientID, logoutRequest.Query().Get("client_id"),
		"Keycloak ends the session of the client named in the logout request")
}

func (k *KeycloakOIDCSLOTestSuite) TestKeycloakOIDCLogoutAllDisabledRefusesTheRedirect() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(k.client, k.session, k.adminUser, authactions.KeycloakOIDC)
	require.NoError(k.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	originalEnabled, originalForced, err := authconfigsapi.FindLogoutAllSettings(k.client, authactions.KeycloakOIDC)
	require.NoError(k.T(), err, "Failed to read the single logout settings")

	err = k.client.Auth.KeycloakOIDC.UpdateLogoutAll(false, false)
	require.NoError(k.T(), err, "Failed to turn single logout off")
	subSession.RegisterCleanupFunc(func() error {
		return k.client.Auth.KeycloakOIDC.UpdateLogoutAll(originalEnabled, originalForced)
	})

	_, err = authactions.LogoutAll(authAdmin, authactions.KeycloakOIDC)
	require.NoError(k.T(), authactions.VerifyLogoutRefused(err, http.StatusInternalServerError),
		"A provider that is not configured for single logout should refuse logout-all rather than answer with a redirect")

	_, err = authAdmin.Management.User.ByID(authAdmin.UserID)
	require.NoError(k.T(), err, "The refused logout-all should leave the session in place")
}

func (k *KeycloakOIDCSLOTestSuite) TestKeycloakOIDCLogoutAllForcedRejectsAPlainLogout() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(k.client, k.session, k.adminUser, authactions.KeycloakOIDC)
	require.NoError(k.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	originalEnabled, originalForced, err := authconfigsapi.FindLogoutAllSettings(k.client, authactions.KeycloakOIDC)
	require.NoError(k.T(), err, "Failed to read the single logout settings")

	err = k.client.Auth.KeycloakOIDC.UpdateLogoutAll(true, true)
	require.NoError(k.T(), err, "Failed to force single logout")
	subSession.RegisterCleanupFunc(func() error {
		return k.client.Auth.KeycloakOIDC.UpdateLogoutAll(originalEnabled, originalForced)
	})

	err = authext.Logout(authAdmin)
	require.NoError(k.T(), authactions.VerifyLogoutRefused(err, http.StatusInternalServerError),
		"A provider configured for forced single logout should turn a plain logout away, so the session can only be ended at Keycloak")

	_, err = authAdmin.Management.User.ByID(authAdmin.UserID)
	require.NoError(k.T(), err, "The refused plain logout should leave the session in place")
}

func TestKeycloakOIDCSLOSuite(t *testing.T) {
	suite.Run(t, new(KeycloakOIDCSLOTestSuite))
}
