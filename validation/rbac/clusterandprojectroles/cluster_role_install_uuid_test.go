//go:build (validation || infra.any || cluster.any || extended) && !sanity && !stress && !2.8 && !2.9 && !2.10 && !2.11 && !2.12 && !2.13 && !2.14 && !2.15

package clusterandprojectroles

import (
	"testing"

	"github.com/rancher/shepherd/clients/rancher"
	"github.com/rancher/shepherd/extensions/clusters"
	extclusterapi "github.com/rancher/shepherd/extensions/kubeapi/cluster"
	extfeaturesapi "github.com/rancher/shepherd/extensions/kubeapi/features"
	extrbacapi "github.com/rancher/shepherd/extensions/kubeapi/rbac"
	extsettingsapi "github.com/rancher/shepherd/extensions/kubeapi/settings"
	namegen "github.com/rancher/shepherd/pkg/namegenerator"
	"github.com/rancher/shepherd/pkg/session"
	rbacapi "github.com/rancher/tests/actions/kubeapi/rbac"
	"github.com/rancher/tests/actions/rbac"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type ClusterRoleInstallUUIDTestSuite struct {
	suite.Suite
	client    *rancher.Client
	session   *session.Session
	clusterID string
}

func (cr *ClusterRoleInstallUUIDTestSuite) TearDownSuite() {
	cr.session.Cleanup()
}

func (cr *ClusterRoleInstallUUIDTestSuite) SetupSuite() {
	cr.session = session.NewSession()

	client, err := rancher.NewClient("", cr.session)
	require.NoError(cr.T(), err)
	cr.client = client

	clusterName := client.RancherConfig.ClusterName
	require.NotEmpty(cr.T(), clusterName, "Cluster name should be set")
	cr.clusterID, err = clusters.GetClusterIDByName(cr.client, clusterName)
	require.NoError(cr.T(), err, "Error getting cluster ID for cluster: %s", clusterName)
}

func (cr *ClusterRoleInstallUUIDTestSuite) TestRoleTemplateClusterRoleCarriesInstallUUID() {
	aggregated, err := extfeaturesapi.IsFeatureEnabled(cr.client, rbacapi.AggregatedRoleTemplatesFeatureFlag)
	require.NoError(cr.T(), err, "Failed to read the %s feature", rbacapi.AggregatedRoleTemplatesFeatureFlag)
	if aggregated {
		cr.T().Skipf("The %s feature is on, so ClusterRoles are built by the aggregated role template controllers, which do not set the install-uuid owner label", rbacapi.AggregatedRoleTemplatesFeatureFlag)
	}

	subSession := cr.session.NewSession()
	defer subSession.Cleanup()

	subClient, err := cr.client.WithSession(subSession)
	require.NoError(cr.T(), err)

	installUUID, err := extsettingsapi.GetGlobalSettingValue(cr.client, rbacapi.InstallUUIDSetting)
	require.NoError(cr.T(), err, "Failed to read the %s setting", rbacapi.InstallUUIDSetting)
	require.NotEmpty(cr.T(), installUUID, "The %s setting should hold this Rancher install's UUID", rbacapi.InstallUUIDSetting)

	rules := rbacapi.PolicyRules["readPods"]
	roleTemplate, err := rbacapi.CreateRoleTemplate(subClient, rbacapi.ClusterContext, rules, nil, false, false, nil)
	require.NoError(cr.T(), err, "Failed to create a cluster role template")

	user, _, err := rbac.SetupUser(subClient, rbac.StandardUser.String())
	require.NoError(cr.T(), err)

	cr.T().Logf("Binding user %s to role template %s on cluster %s", user.ID, roleTemplate.Name, cr.clusterID)
	_, err = rbacapi.CreateClusterRoleTemplateBinding(subClient, cr.clusterID, user.ID, roleTemplate.Name)
	require.NoError(cr.T(), err)

	require.NoError(cr.T(), rbacapi.WaitForClusterRoleExistence(cr.client, cr.clusterID, roleTemplate.Name, true),
		"Rancher should create the ClusterRole for role template %s on cluster %s", roleTemplate.Name, cr.clusterID)

	clusterRole, err := extrbacapi.GetClusterRole(cr.client, cr.clusterID, roleTemplate.Name)
	require.NoError(cr.T(), err)
	require.Equal(cr.T(), roleTemplate.Name, clusterRole.Annotations[rbacapi.ClusterRoleOwnerAnnotation], "The ClusterRole should name its role template as owner")
	require.Equal(cr.T(), installUUID, clusterRole.Labels[rbacapi.ClusterRoleOwnerInstallUUIDLabel], "The ClusterRole should carry the UUID of the Rancher install that created it")
}

func (cr *ClusterRoleInstallUUIDTestSuite) TestOrphanSweepKeepsClusterRoleOfAnotherInstall() {
	subSession := cr.session.NewSession()
	defer subSession.Cleanup()

	subClient, err := cr.client.WithSession(subSession)
	require.NoError(cr.T(), err)

	installUUID, err := extsettingsapi.GetGlobalSettingValue(cr.client, rbacapi.InstallUUIDSetting)
	require.NoError(cr.T(), err, "Failed to read the %s setting", rbacapi.InstallUUIDSetting)
	require.NotEmpty(cr.T(), installUUID, "The %s setting should hold this Rancher install's UUID", rbacapi.InstallUUIDSetting)

	foreign, err := extrbacapi.CreateClusterRole(subClient, cr.clusterID, &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{
			Name:        namegen.AppendRandomString("orphan-foreign"),
			Annotations: map[string]string{rbacapi.ClusterRoleOwnerAnnotation: namegen.AppendRandomString("rt-missing")},
			Labels:      map[string]string{rbacapi.ClusterRoleOwnerInstallUUIDLabel: namegen.AppendRandomString("another-install")},
		},
	})
	require.NoError(cr.T(), err, "Failed to create a ClusterRole owned by another install's role template")

	own, err := extrbacapi.CreateClusterRole(subClient, cr.clusterID, &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{
			Name:        namegen.AppendRandomString("orphan-own"),
			Annotations: map[string]string{rbacapi.ClusterRoleOwnerAnnotation: namegen.AppendRandomString("rt-missing")},
			Labels:      map[string]string{rbacapi.ClusterRoleOwnerInstallUUIDLabel: installUUID},
		},
	})
	require.NoError(cr.T(), err, "Failed to create a ClusterRole owned by a role template this install does not have")

	require.NoError(cr.T(), rbacapi.WaitForClusterRoleExistence(cr.client, cr.clusterID, own.Name, false),
		"The orphan sweep should delete ClusterRole %s, whose role template this install does not have", own.Name)

	require.NoError(cr.T(), rbacapi.WaitForClusterRoleExistence(cr.client, cr.clusterID, foreign.Name, true),
		"The orphan sweep should keep ClusterRole %s, which another Rancher install owns", foreign.Name)
}

func (cr *ClusterRoleInstallUUIDTestSuite) TestInstallUUIDLabelCannotBeChangedOrRemovedOnLocalCluster() {
	subSession := cr.session.NewSession()
	defer subSession.Cleanup()

	subClient, err := cr.client.WithSession(subSession)
	require.NoError(cr.T(), err)

	installUUID, err := extsettingsapi.GetGlobalSettingValue(cr.client, rbacapi.InstallUUIDSetting)
	require.NoError(cr.T(), err, "Failed to read the %s setting", rbacapi.InstallUUIDSetting)
	require.NotEmpty(cr.T(), installUUID, "The %s setting should hold this Rancher install's UUID", rbacapi.InstallUUIDSetting)

	labelled, err := extrbacapi.CreateClusterRole(subClient, extclusterapi.LocalCluster, &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{
			Name:   namegen.AppendRandomString("install-uuid-labelled"),
			Labels: map[string]string{rbacapi.ClusterRoleOwnerInstallUUIDLabel: installUUID},
		},
	})
	require.NoError(cr.T(), err, "Creating a ClusterRole with the install-uuid label should be allowed")

	changed, err := extrbacapi.GetClusterRole(cr.client, extclusterapi.LocalCluster, labelled.Name)
	require.NoError(cr.T(), err)

	changed.Labels[rbacapi.ClusterRoleOwnerInstallUUIDLabel] = namegen.AppendRandomString("another-install")
	_, err = cr.client.WranglerContext.RBAC.ClusterRole().Update(changed)
	require.Error(cr.T(), err, "The webhook on the local cluster should reject changing the install-uuid label")
	require.True(cr.T(), apierrors.IsBadRequest(err), "Changing the install-uuid label should be rejected as a bad request, got: %v", err)

	removed, err := extrbacapi.GetClusterRole(cr.client, extclusterapi.LocalCluster, labelled.Name)
	require.NoError(cr.T(), err)

	delete(removed.Labels, rbacapi.ClusterRoleOwnerInstallUUIDLabel)
	_, err = cr.client.WranglerContext.RBAC.ClusterRole().Update(removed)
	require.Error(cr.T(), err, "The webhook on the local cluster should reject removing the install-uuid label")
	require.True(cr.T(), apierrors.IsBadRequest(err), "Removing the install-uuid label should be rejected as a bad request, got: %v", err)

	current, err := extrbacapi.GetClusterRole(cr.client, extclusterapi.LocalCluster, labelled.Name)
	require.NoError(cr.T(), err)
	require.Equal(cr.T(), installUUID, current.Labels[rbacapi.ClusterRoleOwnerInstallUUIDLabel], "The install-uuid label should be unchanged after both rejected updates")
}

func TestClusterRoleInstallUUIDTestSuite(t *testing.T) {
	suite.Run(t, new(ClusterRoleInstallUUIDTestSuite))
}
