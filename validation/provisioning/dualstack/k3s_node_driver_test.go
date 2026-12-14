//go:build validation || (recurring && dualstack) || dualstack

package dualstack

import (
	"os"
	"strings"
	"testing"

	"github.com/rancher/shepherd/clients/rancher"
	"github.com/rancher/shepherd/pkg/config"
	"github.com/rancher/shepherd/pkg/config/operations"
	"github.com/rancher/shepherd/pkg/session"
	"github.com/rancher/tests/actions/clusters"
	"github.com/rancher/tests/actions/config/defaults"
	"github.com/rancher/tests/actions/logging"
	"github.com/rancher/tests/actions/provisioning"
	"github.com/rancher/tests/actions/provisioninginput"
	"github.com/rancher/tests/actions/qase"
	"github.com/rancher/tests/actions/workloads/deployment"
	"github.com/rancher/tests/actions/workloads/pods"
	standard "github.com/rancher/tests/validation/provisioning/resources/standarduser"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

type nodeDriverK3STest struct {
	client             *rancher.Client
	session            *session.Session
	standardUserClient *rancher.Client
	cattleConfig       map[string]any
}

func nodeDriverK3SSetup(t *testing.T) nodeDriverK3STest {
	var k nodeDriverK3STest
	testSession := session.NewSession()
	k.session = testSession

	client, err := rancher.NewClient("", testSession)
	require.NoError(t, err)
	k.client = client

	k.cattleConfig = config.LoadConfigFromFile(os.Getenv(config.ConfigEnvironmentKey))

	_, providerName, err := provisioning.GetProviderFromConfig(k.cattleConfig)
	require.NoError(t, err)

	k.cattleConfig, err = defaults.LoadPackageDefaults(k.cattleConfig, "", providerName)
	require.NoError(t, err)

	k.cattleConfig, err = defaults.LoadSecretsManagerDefaults(k.cattleConfig)
	require.NoError(t, err)

	err = defaults.VerifyCattleConfig(k.cattleConfig, nil)
	require.NoError(t, err)

	loggingConfig := new(logging.Logging)
	operations.LoadObjectFromMap(logging.LoggingKey, k.cattleConfig, loggingConfig)

	err = logging.SetLogger(loggingConfig)
	require.NoError(t, err)

	k.cattleConfig, err = defaults.SetK8sDefault(k.client, defaults.K3S, k.cattleConfig)
	require.NoError(t, err)

	k.standardUserClient, _, _, err = standard.CreateStandardUser(k.client)
	require.NoError(t, err)

	return k
}

func TestNodeDriverK3S(t *testing.T) {
	t.Parallel()
	k := nodeDriverK3SSetup(t)

	nodeRolesStandard := []provisioninginput.MachinePools{provisioninginput.EtcdMachinePool, provisioninginput.ControlPlaneMachinePool, provisioninginput.WorkerMachinePool}

	nodeRolesStandard[0].MachinePoolConfig.Quantity = 3
	nodeRolesStandard[1].MachinePoolConfig.Quantity = 2
	nodeRolesStandard[2].MachinePoolConfig.Quantity = 3

	clusterConfig := new(clusters.ClusterConfig)
	operations.LoadObjectFromMap(defaults.ClusterConfigKey, k.cattleConfig, clusterConfig)

	networking := clusterConfig.Networking

	tests := []struct {
		name            string
		client          *rancher.Client
		machinePools    []provisioninginput.MachinePools
		clusterCIDR     string
		serviceCIDR     string
		stackPreference string
	}{
		{"K3S_Dual_Stack_Node_Driver_CIDR", k.standardUserClient, nodeRolesStandard, networking.ClusterCIDR, networking.ServiceCIDR, ""},
		{"K3S_Dual_Stack_Node_Driver_CIDR_Dual_Stack_Preference", k.standardUserClient, nodeRolesStandard, networking.ClusterCIDR, networking.ServiceCIDR, "dual"},
		{"K3S_Dual_Stack_Node_Driver_CIDR_IPv6_First_Dual_Stack_Preference", k.standardUserClient, nodeRolesStandard, SetCIDROrder(networking.ClusterCIDR, true), SetCIDROrder(networking.ServiceCIDR, true), "dual"},
		{"K3S_Dual_Stack_Node_Driver_CIDR_IPv6_Address_Only", k.standardUserClient, nodeRolesStandard, networking.ClusterCIDR, networking.ServiceCIDR, "dual"},
		{"K3S_Dual_Stack_Node_Driver_CIDR_IPv6_Address_Only_IPv6_First", k.standardUserClient, nodeRolesStandard, SetCIDROrder(networking.ClusterCIDR, true), SetCIDROrder(networking.ServiceCIDR, true), "dual"},
	}

	for _, tt := range tests {
		var err error
		t.Cleanup(func() {
			logrus.Infof("Running cleanup (%s)", tt.name)
			k.session.Cleanup()
		})

		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			clusterConfig := new(clusters.ClusterConfig)
			operations.LoadObjectFromMap(defaults.ClusterConfigKey, k.cattleConfig, clusterConfig)

			clusterConfig.MachinePools = tt.machinePools
			clusterConfig.Networking = &provisioninginput.Networking{
				ClusterCIDR:     tt.clusterCIDR,
				ServiceCIDR:     tt.serviceCIDR,
				StackPreference: tt.stackPreference,
			}

			provider := provisioning.CreateProvider(clusterConfig.Provider)
			credentialSpec, err := provider.LoadCredentialConfigFunc(k.cattleConfig)
			require.NoError(t, err)

			machineConfigSpec := provider.LoadMachineConfigFunc(k.cattleConfig)

			// Needed to ensure we are testing use-case with IPv6 address only set and without it set in the other test cases.
			if strings.Contains(tt.name, "IPv6_Address_Only") || strings.Contains(tt.name, "IPv6_First") {
				machineConfigSpec.AmazonEC2MachineConfigs.AWSMachineConfig[0].Ipv6AddressOnly = true
			}

			logrus.Info("Provisioning cluster")
			clusterConfig.TestName = t.Name()
			cluster, err := provisioning.CreateProvisioningCluster(tt.client, provider, credentialSpec, clusterConfig, machineConfigSpec, nil)
			require.NoError(t, err)

			logrus.Infof("Verifying the cluster is ready (%s)", cluster.Name)
			err = provisioning.VerifyClusterReady(tt.client, cluster)
			require.NoError(t, err)

			logrus.Infof("Verifying cluster deployments (%s)", cluster.Name)
			err = deployment.VerifyClusterDeployments(tt.client, cluster)
			require.NoError(t, err)

			logrus.Infof("Verifying cluster pods (%s)", cluster.Name)
			err = pods.VerifyClusterPods(tt.client, cluster)
			require.NoError(t, err)
		})

		params := provisioning.GetProvisioningSchemaParams(tt.client, k.cattleConfig)
		err = qase.UpdateSchemaParameters(tt.name, params)
		if err != nil {
			logrus.Warningf("Failed to upload schema parameters %s", err)
		}
	}
}
