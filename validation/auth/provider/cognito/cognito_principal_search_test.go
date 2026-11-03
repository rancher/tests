//go:build (validation || infra.any || cluster.any || extended) && !sanity && !stress && !2.8 && !2.9 && !2.10 && !2.11 && !2.12 && !2.13 && !2.14

package cognito

import (
	v3 "github.com/rancher/shepherd/clients/rancher/generated/management/v3"
	authactions "github.com/rancher/tests/actions/auth"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (c *CognitoAuthProviderSuite) TestCognitoPrincipalSearchProvisionedUserIsNotLocal() {
	subSession, authAdmin, err := authactions.SetupAuthenticatedSession(c.client, c.session, c.adminUser, authactions.Cognito)
	require.NoError(c.T(), err, "Failed to setup authenticated test")
	defer subSession.Cleanup()

	userInfo := c.authConfig.Users[0]
	logrus.Infof("Logging in as Cognito user [%v] to provision the Rancher user", userInfo.Username)
	user := &v3.User{
		Username: userInfo.Username,
		Password: userInfo.Password,
	}
	userClient, err := authactions.LoginAsAuthUser(authAdmin, user, authactions.Cognito)
	require.NoError(c.T(), err, "Failed to login user [%v]", userInfo.Username)

	provisionedUser, err := c.client.WranglerContext.Mgmt.User().Get(userClient.UserID, metav1.GetOptions{})
	require.NoError(c.T(), err, "Failed to retrieve the Rancher user provisioned for [%v]", userInfo.Username)
	logrus.Infof("Cognito user [%v] provisioned Rancher user [%v] with display name [%v], username [%v] and principals %v",
		userInfo.Username, provisionedUser.Name, provisionedUser.DisplayName, provisionedUser.Username, provisionedUser.PrincipalIDs)

	require.Empty(c.T(), provisionedUser.Username, "Externally provisioned user [%v] should carry no local login username", userInfo.Username)
	require.Greater(c.T(), len(provisionedUser.PrincipalIDs), 1, "Externally provisioned user [%v] should carry an external principal alongside the local one", userInfo.Username)

	expectedPrincipalID := authactions.GetExternalUserPrincipalID(authactions.Cognito, userInfo)

	logrus.Infof("Searching principals for provisioned user [%v]", userInfo.Username)
	err = authactions.VerifyPrincipalSearchReturnsID(authAdmin, userInfo.Username, expectedPrincipalID)
	require.NoError(c.T(), err, "Provisioned user [%v] should stay findable in the user pool", userInfo.Username)

	err = authactions.VerifyPrincipalNotLocal(authAdmin, userInfo.Username)
	require.NoError(c.T(), err, "Provisioned user [%v] should not surface as a local principal", userInfo.Username)
}
