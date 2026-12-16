//go:build (validation || wins || infra.rke2k3s || cluster.any || stress) && !infra.any && !infra.aks && !infra.eks && !infra.gke && !sanity && !extended

package rke2

import (
	"testing"

	v1 "github.com/rancher/shepherd/clients/rancher/v1"
	"github.com/rancher/shepherd/extensions/defaults/providers"
	"github.com/rancher/tests/actions/clusters"
	"github.com/rancher/tests/actions/config/defaults"
	"github.com/rancher/tests/actions/machinepools"
	"github.com/rancher/tests/actions/provisioning"
	"github.com/rancher/tests/actions/qase"
	"github.com/rancher/tests/actions/workloads/deployment"
	"github.com/rancher/tests/actions/workloads/pods"
	"github.com/rancher/tests/validation/nodescaling"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestScalingMachinePoolsWindows(t *testing.T) {
	t.Parallel()

	s := nodescaling.Setup(t, defaults.RKE2)

	if s.ClusterConfig.Provider != providers.Vsphere {
		s.T().Skip("Test requires vSphere provider")
	}

	nodeRolesWindows := machinepools.NodeRoles{
		Windows:  true,
		Quantity: 1,
	}

	tests := []struct {
		name          string
		nodeRoles     machinepools.NodeRoles
		scaleQuantity int32
		cluster       *v1.SteveAPIObject
	}{
		{"RKE2_Scale_Windows", nodeRolesWindows, 1, s.Cluster},
	}

	for _, tt := range tests {
		t.Cleanup(func() {
			logrus.Infof("Running cleanup (%s)", tt.name)
			s.Session.Cleanup()
		})

		var err error

		t.Run(tt.name, func(t *testing.T) {
			tt.nodeRoles.Quantity = tt.scaleQuantity
			logrus.Infof("Scaling up the node pool (%s)", tt.cluster.Name)
			tt.cluster, err = machinepools.ScaleMachinePool(s.StandardUserClient, tt.cluster, tt.nodeRoles)
			require.NoError(t, err)

			logrus.Infof("Verifying the cluster is ready (%s)", tt.cluster.Name)
			err = provisioning.VerifyClusterReady(s.StandardUserClient, tt.cluster)
			require.NoError(t, err)

			logrus.Infof("Verifying cluster deployments (%s)", tt.cluster.Name)
			err = deployment.VerifyClusterDeployments(s.StandardUserClient, tt.cluster)
			require.NoError(t, err)

			logrus.Infof("Verifying cluster pods (%s)", tt.cluster.Name)
			err = pods.VerifyClusterPods(s.StandardUserClient, tt.cluster)
			require.NoError(t, err)

			logrus.Infof("Verifying service account token secret (%s)", tt.cluster.Name)
			err = clusters.VerifyServiceAccountTokenSecret(s.StandardUserClient, tt.cluster.Name)
			require.NoError(t, err)

			tt.nodeRoles.Quantity = -tt.scaleQuantity
			logrus.Infof("Scaling down the node pool (%s)", tt.cluster.Name)
			_, err = machinepools.ScaleMachinePool(s.StandardUserClient, tt.cluster, tt.nodeRoles)
			require.NoError(t, err)

			logrus.Infof("Verifying the cluster is ready (%s)", tt.cluster.Name)
			err = provisioning.VerifyClusterReady(s.StandardUserClient, tt.cluster)
			require.NoError(t, err)

			logrus.Infof("Verifying cluster deployments (%s)", tt.cluster.Name)
			err = deployment.VerifyClusterDeployments(s.StandardUserClient, tt.cluster)
			require.NoError(t, err)

			logrus.Infof("Verifying cluster pods (%s)", tt.cluster.Name)
			err = pods.VerifyClusterPods(s.StandardUserClient, tt.cluster)
			require.NoError(t, err)

			logrus.Infof("Verifying service account token secret (%s)", tt.cluster.Name)
			err = clusters.VerifyServiceAccountTokenSecret(s.StandardUserClient, tt.cluster.Name)
			require.NoError(t, err)
		})

		params := provisioning.GetProvisioningSchemaParams(s.Client, s.CattleConfig)
		err = qase.UpdateSchemaParameters(tt.name, params)
		if err != nil {
			logrus.Warningf("Failed to upload schema parameters %s", err)
		}
	}
}
