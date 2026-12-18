package certificates

import (
	"os"
	"testing"

	"github.com/rancher/shepherd/clients/rancher"
	v1 "github.com/rancher/shepherd/clients/rancher/v1"
	extclusters "github.com/rancher/shepherd/extensions/clusters"
	"github.com/rancher/shepherd/extensions/defaults/stevetypes"
	"github.com/rancher/shepherd/pkg/config"
	"github.com/rancher/shepherd/pkg/config/operations"
	"github.com/rancher/shepherd/pkg/session"
	"github.com/rancher/tests/actions/clusters"
	"github.com/rancher/tests/actions/config/defaults"
	rbacapi "github.com/rancher/tests/actions/kubeapi/rbac"
	"github.com/rancher/tests/actions/logging"
	"github.com/rancher/tests/actions/provisioning"
	"github.com/rancher/tests/actions/rbac"
	resources "github.com/rancher/tests/validation/provisioning/resources/provisioncluster"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type certRotationTest struct {
	suite.Suite
	Session            *session.Session
	Client             *rancher.Client
	StandardUserClient *rancher.Client
	CattleConfig       map[string]any
	ClusterConfig      *clusters.ClusterConfig
	rancherConfig      *rancher.Config
	Cluster            *v1.SteveAPIObject
}

func Setup(t *testing.T, clusterType string) *certRotationTest {
	c := &certRotationTest{}

	testSession := session.NewSession()
	c.Session = testSession

	client, err := rancher.NewClient("", testSession)
	require.NoError(t, err)

	c.Client = client

	standardUser, standardUserClient, err := rbac.SetupUser(c.Client, rbac.StandardUser.String())
	require.NoError(t, err)

	c.StandardUserClient = standardUserClient

	c.CattleConfig = config.LoadConfigFromFile(os.Getenv(config.ConfigEnvironmentKey))

	_, providerName, err := provisioning.GetProviderFromConfig(c.CattleConfig)
	require.NoError(t, err)

	c.CattleConfig, err = defaults.LoadPackageDefaults(c.CattleConfig, "", providerName)
	require.NoError(t, err)

	c.CattleConfig, err = defaults.LoadSecretsManagerDefaults(c.CattleConfig)
	require.NoError(t, err)

	err = defaults.VerifyCattleConfig(c.CattleConfig, nil)
	require.NoError(t, err)

	loggingConfig := new(logging.Logging)
	operations.LoadObjectFromMap(logging.LoggingKey, c.CattleConfig, loggingConfig)

	err = logging.SetLogger(loggingConfig)
	require.NoError(t, err)

	clusterConfig := new(clusters.ClusterConfig)
	operations.LoadObjectFromMap(defaults.ClusterConfigKey, c.CattleConfig, clusterConfig)

	c.ClusterConfig = clusterConfig

	rancherConfig := new(rancher.Config)
	operations.LoadObjectFromMap(defaults.RancherConfigKey, c.CattleConfig, rancherConfig)

	c.rancherConfig = rancherConfig

	if rancherConfig.ClusterName == "" {
		provider := provisioning.CreateProvider(clusterConfig.Provider)
		machineConfigSpec := provider.LoadMachineConfigFunc(c.CattleConfig)

		logrus.Infof("Provisioning %s cluster", clusterType)
		credentialSpec, err := provider.LoadCredentialConfigFunc(c.CattleConfig)
		require.NoError(t, err)

		c.Cluster, err = resources.ProvisionRKE2K3SCluster(t, standardUserClient, clusterType, provider, credentialSpec, *clusterConfig, machineConfigSpec, nil, true, false)
		require.NoError(t, err)

		_, err = rbacapi.GetClusterRoleTemplateBindingsForUser(c.Client, standardUser.ID)
		require.NoError(t, err)

		c.StandardUserClient, err = c.StandardUserClient.ReLogin()
		require.NoError(t, err)
	} else {
		logrus.Infof("Using existing cluster %s", rancherConfig.ClusterName)
		c.Cluster, err = c.Client.Steve.SteveType(stevetypes.Provisioning).ByID("fleet-default/" + c.rancherConfig.ClusterName)
		require.NoError(t, err)

		logrus.Info("Granting the standard user cluster-owner on the existing cluster")
		mgmtClusterID, err := extclusters.GetClusterIDByName(c.Client, rancherConfig.ClusterName)
		require.NoError(t, err)

		_, err = rbacapi.CreateClusterRoleTemplateBinding(c.Client, mgmtClusterID, standardUser.ID, rbac.ClusterOwner.String())
		require.NoError(t, err)

		c.StandardUserClient, err = c.StandardUserClient.ReLogin()
		require.NoError(t, err)
	}

	return c
}
