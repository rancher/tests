//go:build (validation || infra.any || cluster.any || extended) && !sanity && !stress && !2.8 && !2.9 && !2.10 && !2.11 && !2.12 && !2.13 && !2.14 && !2.15

package cognito

import (
	"net/url"
	"strings"

	authactions "github.com/rancher/tests/actions/auth"
	"github.com/stretchr/testify/require"
)

func (c *CognitoAuthProviderSuite) TestCognitoConfigureTestRequestsOpenIDScope() {
	err := authactions.EnsureAuthProviderEnabled(c.client, authactions.Cognito)
	require.NoError(c.T(), err, "Failed to enable Cognito")

	redirectURL, err := c.client.Auth.Cognito.ConfigureTest()
	require.NoError(c.T(), err, "Rancher should answer configureTest with the address the administrator signs in at")

	authorizationRequest, err := url.Parse(redirectURL)
	require.NoError(c.T(), err, "configureTest should answer with a parseable address, got [%v]", redirectURL)

	scope := authorizationRequest.Query().Get("scope")
	require.Contains(c.T(), strings.Fields(scope), "openid",
		"The authorization request should ask for the openid scope so the code it yields comes with an id_token, got scope [%v]", scope)
}
