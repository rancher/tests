package provisioning

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rancher/norman/types"
	provv1 "github.com/rancher/rancher/pkg/apis/provisioning.cattle.io/v1"
	rkev1 "github.com/rancher/rancher/pkg/apis/rke.cattle.io/v1"
	"github.com/rancher/shepherd/clients/rancher"
	managementv3 "github.com/rancher/shepherd/clients/rancher/generated/management/v3"
	steveV1 "github.com/rancher/shepherd/clients/rancher/v1"
	shepherdclusters "github.com/rancher/shepherd/extensions/clusters"
	"github.com/rancher/shepherd/extensions/clusters/bundledclusters"
	"github.com/rancher/shepherd/extensions/defaults"
	shephDefaults "github.com/rancher/shepherd/extensions/defaults"
	"github.com/rancher/shepherd/extensions/defaults/namespaces"
	"github.com/rancher/shepherd/extensions/defaults/stevetypes"
	"github.com/rancher/shepherd/extensions/kubeconfig"
	"github.com/rancher/shepherd/extensions/sshkeys"
	"github.com/rancher/shepherd/pkg/config/operations"
	"github.com/rancher/shepherd/pkg/nodes"
	"github.com/rancher/tests/actions/machines"
	actionNodes "github.com/rancher/tests/actions/nodes"
	"github.com/rancher/tests/actions/provisioninginput"
	psadeploy "github.com/rancher/tests/actions/psact"
	"github.com/rancher/tests/actions/registries"
	wranglername "github.com/rancher/wrangler/pkg/name"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kwait "k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	capi "sigs.k8s.io/cluster-api/api/core/v1beta2"
)

const (
	logMessageKubernetesVersion  = "Validating the current version is the upgraded one"
	hostnameLimit                = 63
	machineNameAnnotation        = "cluster.x-k8s.io/machine"
	deploymentNameLabel          = "cluster.x-k8s.io/deployment-name"
	capiRoleLabel                = "cluster.x-k8s.io/role"
	rkeControlPlaneSteveType     = "rke.cattle.io.rkecontrolplane"
	rancherRoleLabel             = "rke.cattle.io/role"
	DefaultRancherDataDir        = "/var/lib/rancher"
	oneSecondInterval            = time.Duration(1 * time.Second)
	notFound                     = "404 Not Found"
	ipv4Pattern                  = `\b(?:\d{1,3}\.){3}\d{1,3}\b`
	systemUpgradeControllerReady = "SystemUpgradeControllerReady"
)

// VerifyClusterReady validates that a non-rke1 cluster and its resources are in a good state, matching a given config.
func VerifyClusterReady(client *rancher.Client, cluster *steveV1.SteveAPIObject) error {
	var lastErr error
	if cluster == nil {
		return fmt.Errorf("cluster is nil")
	}

	clusterID := cluster.ID
	clusterName := cluster.Name

	ctx, cancel := context.WithTimeout(context.Background(), defaults.ThirtyMinuteTimeout)
	defer cancel()

	err := kwait.PollUntilContextTimeout(ctx, 10*time.Second, defaults.ThirtyMinuteTimeout, false, func(context.Context) (done bool, err error) {
		reloggedClient, err := client.ReLogin()
		if err != nil {
			logrus.Debugf("Unable to fetch cluster client (%s), retrying", clusterName)
			return false, nil
		}

		client = reloggedClient

		latestCluster, err := client.Steve.SteveType(stevetypes.Provisioning).ByID(clusterID)
		if err != nil {
			lastErr = err
			return false, nil
		}

		cluster = latestCluster

		clusterStatus := &provv1.ClusterStatus{}
		err = steveV1.ConvertToK8sType(cluster.Status, clusterStatus)
		if err != nil {
			lastErr = err
			logrus.Debugf("Unable to fetch cluster kube client (%s), retrying", clusterName)
			return false, nil
		}

		if !clusterStatus.Ready || cluster.State.Name != "active" || cluster.State.Error == true {
			lastErr = fmt.Errorf("cluster not ready: message=%q", cluster.State.Message)
			return false, nil
		}

		return true, nil
	})
	if err != nil {
		if lastErr != nil {
			logrus.Errorf("Cluster (%s) was not ready before timeout: %v", clusterName, lastErr)
			dumpCtx, dumpCancel := context.WithTimeout(context.Background(), defaults.FiveMinuteTimeout)
			defer dumpCancel()

			dumpProvisioningClusterState(dumpCtx, client, clusterName, lastErr)

			return fmt.Errorf("%w: last observed: %v", err, lastErr)
		}
		return err
	}

	logrus.Debugf("Waiting for all machines to be ready on cluster (%s)", clusterName)
	err = machines.VerifyMachinesReady(client, clusterID, defaults.FiveMinuteTimeout)
	if err != nil {
		logrus.Errorf("Cluster (%s) machines failed to become ready: %v", clusterName, err)
		dumpCtx, dumpCancel := context.WithTimeout(context.Background(), defaults.FiveMinuteTimeout)
		defer dumpCancel()

		dumpProvisioningClusterState(dumpCtx, client, clusterName, err)

		return err
	}

	return nil
}

// VerifyClusterReadyV3 validates that a v3 cluster and its resources are in a good state.
func VerifyClusterReadyV3(client *rancher.Client, clusterID string) error {
	var lastErr error
	var clusterObj *managementv3.Cluster

	ctx, cancel := context.WithTimeout(context.Background(), defaults.ThirtyMinuteTimeout)
	defer cancel()

	err := kwait.PollUntilContextTimeout(ctx, 10*time.Second, defaults.ThirtyMinuteTimeout, false, func(context.Context) (bool, error) {
		reloggedClient, err := client.ReLogin()
		if err != nil {
			return false, nil
		}

		client = reloggedClient

		clusterObj, err = client.Management.Cluster.ByID(clusterID)
		if err != nil {
			return false, nil
		}

		if clusterObj.State != "active" {
			lastErr = fmt.Errorf("cluster state is not active: %s", clusterObj.State)
			return false, nil
		}

		if clusterObj.Transitioning == "yes" {
			lastErr = fmt.Errorf("cluster still transitioning: %s", clusterObj.TransitioningMessage)
			return false, nil
		}

		if clusterObj.Transitioning == "error" {
			lastErr = fmt.Errorf("cluster entered error state: %s", clusterObj.TransitioningMessage)
			return false, nil
		}

		for _, cond := range clusterObj.Conditions {
			if cond.Type == "Ready" && cond.Status != "True" {
				lastErr = fmt.Errorf("cluster Ready condition is not True: %s - %s", cond.Reason, cond.Message)
				return false, nil
			}

			if cond.Type == "Connected" && cond.Status != "True" {
				lastErr = fmt.Errorf("cluster not connected: %s - %s", cond.Reason, cond.Message)
				return false, nil
			}
		}

		return true, nil
	})

	if err != nil {
		if lastErr != nil {
			logrus.Errorf("Cluster (%s) was not ready before timeout: %v", clusterID, lastErr)
			dumpClusterStateV3(client, clusterID, lastErr)

			return fmt.Errorf("%w: last observed: %v", err, lastErr)
		}

		return err
	}

	err = actionNodes.VerifyNodesReady(client, clusterID, defaults.TenMinuteTimeout)
	if err != nil {
		logrus.Errorf("Cluster (%s) nodes failed readiness: %v", clusterID, err)
		dumpClusterStateV3(client, clusterID, err)

		return err
	}

	return nil
}

// VerifyExistingClustersReady verifies that all existing v1 provisioning clusters with an rkeConfig are ready and active.
func VerifyExistingClustersReady(client *rancher.Client) error {
	clusterList, err := client.Steve.SteveType(stevetypes.Provisioning).ListAll(nil)
	if err != nil {
		return err
	}

	var errs []error
	for i := range clusterList.Data {
		cluster := &clusterList.Data[i]

		clusterSpec := &provv1.ClusterSpec{}
		if err := steveV1.ConvertToK8sType(cluster.Spec, clusterSpec); err != nil {
			errs = append(errs, fmt.Errorf("cluster (%s) spec conversion failed: %w", cluster.Name, err))
			continue
		}

		if clusterSpec.RKEConfig == nil {
			continue
		}

		logrus.Infof("Verifying cluster (%s) is ready", cluster.Name)
		if err := VerifyClusterReady(client, cluster); err != nil {
			errs = append(errs, fmt.Errorf("cluster (%s) is not ready: %w", cluster.Name, err))
		}
	}

	return errors.Join(errs...)
}

// VerifyExistingClustersReadyV3 verifies that all existing imported clusters (no rkeConfig) are ready and active.
func VerifyExistingClustersReadyV3(client *rancher.Client) error {
	clusterList, err := client.Steve.SteveType(stevetypes.Provisioning).ListAll(nil)
	if err != nil {
		return err
	}

	var errs []error
	for i := range clusterList.Data {
		cluster := &clusterList.Data[i]

		clusterSpec := &provv1.ClusterSpec{}
		if err := steveV1.ConvertToK8sType(cluster.Spec, clusterSpec); err != nil {
			errs = append(errs, fmt.Errorf("cluster (%s) spec conversion failed: %w", cluster.Name, err))
			continue
		}

		if clusterSpec.RKEConfig != nil {
			continue
		}

		clusterStatus := &provv1.ClusterStatus{}
		if err := steveV1.ConvertToK8sType(cluster.Status, clusterStatus); err != nil {
			errs = append(errs, fmt.Errorf("cluster (%s) status conversion failed: %w", cluster.Name, err))
			continue
		}

		logrus.Infof("Verifying cluster (%s) is ready", cluster.Name)
		if err := VerifyClusterReadyV3(client, clusterStatus.ClusterName); err != nil {
			errs = append(errs, fmt.Errorf("cluster (%s) is not ready: %w", cluster.Name, err))
		}
	}

	return errors.Join(errs...)
}

// dumpProvisioningClusterState is a helper function, called by VerifyClusterReady, that log dumps the state of a provisioning cluster
func dumpProvisioningClusterState(ctx context.Context, client *rancher.Client, clusterName string, lastPollingErr error) {
	adminClient, err := client.ReLogin()
	if err != nil {
		logrus.Errorf("Log dump: unable to relogin: %v", err)
		return
	}

	kubeProvisioningClient, err := adminClient.GetKubeAPIProvisioningClient()
	if err != nil {
		logrus.Errorf("Log dump: unable to get provisioning client: %v", err)
		return
	}

	clusterObj, err := kubeProvisioningClient.Clusters(namespaces.FleetDefault).Get(ctx, clusterName, metav1.GetOptions{})
	if err != nil {
		logrus.Errorf("Log dump: unable to fetch provisioning cluster: %v", err)
		return
	}

	logrus.Errorf("\n")
	logrus.Errorf("==================================================")
	logrus.Errorf("CLUSTER FAILED: %s", clusterObj.Name)
	logrus.Errorf("==================================================\n")
	logrus.Errorf("\n")
	if lastPollingErr != nil {
		logrus.Errorf("Final Error: %v\n", lastPollingErr)
		logrus.Errorf("\n")
	}

	logrus.Errorf("Provisioning State")
	logrus.Errorf("  Ready:        %v\n", clusterObj.Status.Ready)
	logrus.Errorf("\n")

	logrus.Errorf("Cluster Conditions:")
	for _, cond := range clusterObj.Status.Conditions {
		logrus.Errorf("  - Type:       %s", cond.Type)
		logrus.Errorf("    Status:     %s", cond.Status)
		logrus.Errorf("    Reason:     %v", populateValue(cond.Reason))
		logrus.Errorf("    Message:    %v\n", populateValue(cond.Message))
		logrus.Errorf("\n")
	}

	machineSteve := adminClient.Steve.SteveType(stevetypes.Machine)
	machineList, err := machineSteve.List(nil)
	if err != nil {
		logrus.Errorf("Log dump: unable to list machines via Steve: %v", err)
		return
	}

	type machineInfo struct {
		Name           string
		Role           string
		Phase          any
		NodeRef        any
		FailureReason  any
		FailureMessage any
	}

	var machines []machineInfo

	for _, m := range machineList.Data {
		if m.Labels == nil || m.Labels[capi.ClusterNameLabel] != clusterName {
			continue
		}

		statusMap, ok := m.Status.(map[string]any)
		if !ok {
			logrus.Errorf(
				"Machine %s has unexpected status format; expected map[string]any, got %T",
				m.Name,
				m.Status,
			)
			continue
		}

		role := "unknown"
		if r, ok := m.Labels[capiRoleLabel]; ok {
			role = r
		} else if r, ok := m.Labels[rancherRoleLabel]; ok {
			role = r
		}

		machines = append(machines, machineInfo{
			Name:           m.Name,
			Role:           role,
			Phase:          statusMap["phase"],
			NodeRef:        statusMap["nodeRef"],
			FailureReason:  statusMap["failureReason"],
			FailureMessage: statusMap["failureMessage"],
		})
	}

	total := len(machines)
	running, provisioning, failed := 0, 0, 0

	for _, m := range machines {
		switch m.Phase {
		case "Running":
			running++
		case "Failed":
			failed++
		default:
			provisioning++
		}
	}

	logrus.Errorf("Machine Summary:")
	logrus.Errorf("  Total:        %d", total)
	logrus.Errorf("  Running:      %d", running)
	logrus.Errorf("  Provisioning: %d", provisioning)
	logrus.Errorf("  Failed:       %d\n", failed)
	logrus.Errorf("\n")

	logrus.Errorf("Machine Details:")

	skippedHealthy := 0
	for _, m := range machines {
		if m.Phase == "Running" && m.FailureReason == nil {
			skippedHealthy++
			continue
		}

		logrus.Errorf("  • %s", m.Name)
		logrus.Errorf("      Role:          %s", m.Role)
		logrus.Errorf("      Phase:         %v", m.Phase)
		logrus.Errorf("      NodeRef:       %v", m.NodeRef)
		logrus.Errorf("      FailureReason: %v", populateValue(m.FailureReason))
		logrus.Errorf("      FailureMsg:    %v\n", populateValue(m.FailureMessage))
		logrus.Errorf("\n")
	}

	if skippedHealthy > 0 {
		logrus.Infof("  • %d healthy machines detected", skippedHealthy)
	}
}

func populateValue(v any) any {
	switch val := v.(type) {
	case nil:
		return "<nil>"
	case string:
		if val == "" {
			return `""`
		}
		return val
	default:
		return val
	}
}

func VerifyPSACT(t *testing.T, client *rancher.Client, cluster *steveV1.SteveAPIObject) {
	status := &provv1.ClusterStatus{}
	err := steveV1.ConvertToK8sType(cluster.Status, status)
	require.NoError(t, err)

	clusterSpec := &provv1.ClusterSpec{}
	err = steveV1.ConvertToK8sType(cluster.Spec, clusterSpec)
	require.NoError(t, err)
	require.NotEmpty(t, clusterSpec.DefaultPodSecurityAdmissionConfigurationTemplateName)

	err = psadeploy.CreateNginxDeployment(client, status.ClusterName, clusterSpec.DefaultPodSecurityAdmissionConfigurationTemplateName)
	require.NoError(t, err)
}

// VerifyCluster validates that a non-rke1 cluster and its resources are in a good state, matching a given config.
func VerifyDynamicCluster(t *testing.T, client *rancher.Client, cluster *steveV1.SteveAPIObject) {
	client, err := client.ReLogin()
	require.NoError(t, err)

	adminClient, err := rancher.NewClient(client.RancherConfig.AdminToken, client.Session)
	require.NoError(t, err)

	status := &provv1.ClusterStatus{}
	err = steveV1.ConvertToK8sType(cluster.Status, status)
	require.NoError(t, err)

	clusterSpec := &provv1.ClusterSpec{}
	err = steveV1.ConvertToK8sType(cluster.Spec, clusterSpec)
	require.NoError(t, err)

	isRancherPrivilaged := clusterSpec.DefaultPodSecurityAdmissionConfigurationTemplateName == string(provisioninginput.RancherPrivileged)
	isRancherRestricted := clusterSpec.DefaultPodSecurityAdmissionConfigurationTemplateName == string(provisioninginput.RancherRestricted)
	isRancherBaseline := clusterSpec.DefaultPodSecurityAdmissionConfigurationTemplateName == string(provisioninginput.RancherBaseline)
	if isRancherPrivilaged || isRancherRestricted || isRancherBaseline {
		VerifyPSACT(t, client, cluster)
	}

	if clusterSpec.RKEConfig.Registries != nil {
		for registryName := range clusterSpec.RKEConfig.Registries.Configs {
			havePrefix, err := registries.CheckAllClusterPodsForRegistryPrefix(client, status.ClusterName, registryName)
			require.NoError(t, err)
			require.True(t, havePrefix)
		}
	}

	if clusterSpec.LocalClusterAuthEndpoint.Enabled {
		VerifyACE(t, adminClient, cluster)
	}
}

// VerifyDeleteRKE2K3SCluster validates that a non-rke1 cluster and its resources are deleted.
func VerifyDeleteRKE2K3SCluster(t *testing.T, client *rancher.Client, clusterID string) {
	logrus.Debugf("Waiting for cluster (%s) to be deleted", clusterID)
	ctx := context.Background()
	err := kwait.PollUntilContextTimeout(
		ctx, oneSecondInterval, defaults.TenMinuteTimeout, true, func(ctx context.Context) (bool, error) {
			_, err := client.Steve.SteveType(stevetypes.Provisioning).ByID(clusterID)
			if err != nil {
				if strings.Contains(err.Error(), notFound) {
					return true, nil
				}

				return false, err
			}

			return false, nil
		})
	require.NoError(t, err)

	logrus.Infof("Waiting for nodes to be deleted on cluster (%s)", clusterID)
	err = VerifyAllNodesDeleted(client, clusterID)
	require.NoError(t, err)
}

// VerifyAllNodesDeleted validates that a non-rke1 cluster's nodes have been successfully deleted.
func VerifyAllNodesDeleted(client *rancher.Client, clusterID string) error {
	logrus.Infof("Waiting for nodes to be deleted on cluster (%s)", clusterID)
	ctx := context.Background()
	err := kwait.PollUntilContextTimeout(
		ctx, oneSecondInterval, defaults.TenMinuteTimeout, true, func(ctx context.Context) (bool, error) {
			_, err := client.Steve.SteveType(stevetypes.Node).ByID(clusterID)
			if err != nil {
				if strings.Contains(err.Error(), notFound) {
					return true, nil
				}

				return false, err
			}

			return false, nil
		})
	if err != nil {
		return err
	}

	logrus.Infof("All nodes deleted on cluster (%s)", clusterID)
	return nil
}

// VerifyACE validates that the ACE resources are healthy in a given cluster
func VerifyACE(t *testing.T, client *rancher.Client, cluster *steveV1.SteveAPIObject) {
	status := &provv1.ClusterStatus{}
	err := steveV1.ConvertToK8sType(cluster.Status, status)
	require.NoError(t, err)

	clusterObject, err := client.Management.Cluster.ByID(status.ClusterName)
	require.NoError(t, err)

	client, err = client.ReLogin()
	require.NoError(t, err)

	kubeConfig, err := kubeconfig.GetKubeconfig(client, clusterObject.ID)
	require.NoError(t, err)

	original, err := client.SwitchContext(clusterObject.Name, kubeConfig)
	require.NoError(t, err)

	originalResp, err := original.Resource(corev1.SchemeGroupVersion.WithResource("pods")).Namespace("").List(context.TODO(), metav1.ListOptions{})
	require.NoError(t, err)

	for _, pod := range originalResp.Items {
		logrus.Debugf("Pod %v", pod.GetName())
	}

	// each control plane has a context. For ACE, we should check these contexts
	contexts, err := kubeconfig.GetContexts(kubeConfig)
	require.NoError(t, err)

	var contextNames []string
	for context := range contexts {
		if strings.Contains(context, "pool") {
			contextNames = append(contextNames, context)
		}
	}

	for _, contextName := range contextNames {
		dynamic, err := client.SwitchContext(contextName, kubeConfig)
		require.NoError(t, err)

		resp, err := dynamic.Resource(corev1.SchemeGroupVersion.WithResource("pods")).Namespace("").List(context.TODO(), metav1.ListOptions{})
		require.NoError(t, err)

		logrus.Infof("Switched Context to %v", contextName)
		for _, pod := range resp.Items {
			logrus.Debugf("Pod %v", pod.GetName())
		}
	}
}

// VerifyACEAirgap validates that the ACE resources are healthy in a given airgap cluster
func VerifyACEAirgap(t *testing.T, client *rancher.Client, cluster *steveV1.SteveAPIObject) {
	status := &provv1.ClusterStatus{}
	err := steveV1.ConvertToK8sType(cluster.Status, status)
	require.NoError(t, err)

	clusterObject, err := client.Management.Cluster.ByID(status.ClusterName)
	require.NoError(t, err)

	kubeConfig, err := kubeconfig.GetKubeconfig(client, clusterObject.ID)
	require.NoError(t, err)

	clientConfig := *kubeConfig

	rawConfig, err := clientConfig.RawConfig()
	require.NoError(t, err)

	var contextNames []string
	for name := range rawConfig.Contexts {
		if strings.Contains(name, "pool") {
			contextNames = append(contextNames, name)
		}
	}

	for _, contextName := range contextNames {
		restConfig, err := clientcmd.NewNonInteractiveClientConfig(rawConfig, contextName, &clientcmd.ConfigOverrides{}, nil).ClientConfig()
		require.NoError(t, err)

		k8sClient, err := kubernetes.NewForConfig(restConfig)
		require.NoError(t, err)

		pods, err := k8sClient.CoreV1().Pods("").List(context.TODO(), metav1.ListOptions{})
		require.NoError(t, err)

		logrus.Infof("Switched context to %v", contextName)
		for _, pod := range pods.Items {
			logrus.Debugf("Pod %v", pod.GetName())
		}
	}
}

// VerifyACELocalUnavailable validates that the ACE resources are healthy in a given cluster when the local cluster is unavailable.
func VerifyACELocalUnavailable(t *testing.T, rancherClient *rancher.Client, cluster *steveV1.SteveAPIObject, clusterStatus *provv1.ClusterStatus, pemFilePath string, sshUser string) {
	localKubeconfigPath := "./local-kubeconfig.yaml"

	kubeConfigPtr, err := kubeconfig.GetKubeconfig(rancherClient, "local")
	require.NoError(t, err, "failed to get local cluster kubeconfig")
	require.NotNil(t, kubeConfigPtr, "local kubeconfig is nil")
	kubeConfig := *kubeConfigPtr

	rawConfig, err := kubeConfig.RawConfig()
	require.NoError(t, err, "failed to get raw kubeconfig")

	localRestConfig, err := clientcmd.NewDefaultClientConfig(rawConfig, &clientcmd.ConfigOverrides{}).ClientConfig()
	require.NoError(t, err, "failed to create REST config from local kubeconfig")

	localClient, err := kubernetes.NewForConfig(localRestConfig)
	require.NoError(t, err, "failed to create local Kubernetes client")

	nodes, err := localClient.CoreV1().Nodes().List(context.TODO(), metav1.ListOptions{})
	require.NoError(t, err, "failed to list nodes in local cluster")

	var controlPlaneIPs []string
	seenIPs := map[string]struct{}{}

	for _, node := range nodes.Items {

		var externalIP, hostname string

		for _, addr := range node.Status.Addresses {
			switch addr.Type {
			case corev1.NodeExternalIP:
				externalIP = addr.Address
			case corev1.NodeHostName:
				hostname = addr.Address
			}
		}

		candidates := []string{externalIP, hostname}

		for _, ip := range candidates {
			if ip == "" {
				continue
			}
			if strings.HasPrefix(ip, "172.") || strings.HasPrefix(ip, "192.") || strings.HasPrefix(ip, "10.") {
				continue
			}

			if _, exists := seenIPs[ip]; exists {
				continue
			}

			seenIPs[ip] = struct{}{}
			controlPlaneIPs = append(controlPlaneIPs, ip)
		}
	}
	require.NotEmpty(t, controlPlaneIPs, "no usable public IP found on any node")

	var scpOutput []byte
	var fetchErr error
	var controlPlaneIP string
	redactIPv4 := regexp.MustCompile(ipv4Pattern).ReplaceAllString

	_ = kwait.PollUntilContextTimeout(context.TODO(), 15*time.Second, 5*time.Minute, false, func(ctx context.Context) (bool, error) {
		for _, candidateIP := range controlPlaneIPs {
			logrus.Info("Attempting kubeconfig fetch from candidate node")

			scpCmd := exec.CommandContext(
				ctx,
				"ssh",
				"-i", pemFilePath,
				"-o", "StrictHostKeyChecking=no",
				fmt.Sprintf("%s@%s", sshUser, candidateIP),
				"sudo cat /etc/rancher/rke2/rke2.yaml || sudo cat /etc/rancher/k3s/k3s.yaml",
			)

			output, err := scpCmd.CombinedOutput()
			if err == nil {
				scpOutput = output
				controlPlaneIP = candidateIP
				return true, nil
			}

			fetchErr = err
			scpOutput = output
		}

		return false, nil
	})

	require.NoErrorf(t, fetchErr, "failed to fetch kubeconfig: %s", redactIPv4(string(scpOutput), "[REDACTED_IP]"))
	err = os.WriteFile(localKubeconfigPath, scpOutput, 0600)
	require.NoError(t, err)

	rawLocalConfig, err := clientcmd.LoadFromFile(localKubeconfigPath)
	require.NoError(t, err, "failed to load local kubeconfig for patching")

	for _, cluster := range rawLocalConfig.Clusters {
		cluster.Server = fmt.Sprintf("https://%s:6443", controlPlaneIP)
	}

	err = clientcmd.WriteToFile(*rawLocalConfig, localKubeconfigPath)
	require.NoError(t, err, "failed to write patched kubeconfig")

	downstreamConfigPtr, err := kubeconfig.GetKubeconfig(rancherClient, clusterStatus.ClusterName)
	require.NoError(t, err)
	require.NotNil(t, downstreamConfigPtr)
	downstreamConfig := *downstreamConfigPtr

	rawDownstreamConfig, err := downstreamConfig.RawConfig()
	require.NoError(t, err)

	for name, ctx := range rawDownstreamConfig.Contexts {
		cluster := rawDownstreamConfig.Clusters[ctx.Cluster]
		if strings.Contains(cluster.Server, ":6443") && !strings.Contains(cluster.Server, "/k8s/clusters/") {
			rawDownstreamConfig.CurrentContext = name
			break
		}
	}

	downstreamClientConfig := clientcmd.NewDefaultClientConfig(rawDownstreamConfig, &clientcmd.ConfigOverrides{})
	downstreamRestConfig, err := downstreamClientConfig.ClientConfig()
	require.NoError(t, err)

	downstreamClient, err := kubernetes.NewForConfig(downstreamRestConfig)
	require.NoError(t, err)

	logrus.Info("Scaling Rancher deployment to 0 replicas")
	localDeployment, err := rancherClient.Steve.SteveType("apps.deployment").ByID("cattle-system/rancher")
	require.NoError(t, err)

	obj := localDeployment.JSONResp
	spec, ok := obj["spec"].(map[string]any)
	require.True(t, ok)
	spec["replicas"] = int64(0)

	_, err = rancherClient.Steve.SteveType("apps.deployment").Update(localDeployment, obj)
	require.NoError(t, err)

	logrus.Info("Waiting for Rancher deployment to scale down")
	_ = kwait.PollUntilContextTimeout(context.TODO(), 1*time.Second, shephDefaults.OneMinuteTimeout, true, func(ctx context.Context) (bool, error) {
		_, err = rancherClient.Steve.SteveType("apps.deployment").ByID("cattle-system/rancher")
		if err != nil && (strings.Contains(err.Error(), "500") ||
			strings.Contains(err.Error(), "502") ||
			strings.Contains(err.Error(), "503") ||
			strings.Contains(err.Error(), "504") ||
			strings.Contains(err.Error(), "EOF")) {

			logrus.Info("Rancher deployment scaled to 0")
			return true, nil
		}
		return false, nil
	})

	podsClient := downstreamClient.CoreV1().Pods("cattle-system")

	podList, err := podsClient.List(context.TODO(), metav1.ListOptions{
		LabelSelector: "app=kube-api-auth",
	})
	if err != nil {
		require.NoError(t, err)
	}
	require.NotEmpty(t, podList.Items, "kube-api-auth pod not found in cattle-system namespace")

	kubeAPIPod := podList.Items[0]
	var image string
	for _, c := range kubeAPIPod.Spec.Containers {
		if c.Name == "kube-api-auth" {
			image = c.Image
			break
		}
	}
	require.NotEmpty(t, image, "kube-api-auth container image not found")

	parts := strings.Split(image, ":")
	version := parts[len(parts)-1]
	logrus.Infof("kube-api-auth pod version (downstream): %s", version)

	allPods, err := downstreamClient.CoreV1().Pods("").List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		require.NoError(t, err)
	} else {
		for _, p := range allPods.Items {
			logrus.Debugf("Pod %s (downstream, ns=%s)", p.Name, p.Namespace)
		}
	}

	scaleCmd := exec.Command(
		"kubectl",
		"--kubeconfig", localKubeconfigPath,
		"-n", "cattle-system",
		"scale", "deployment/rancher",
		"--replicas=3",
	)
	output, err := scaleCmd.CombinedOutput()
	require.NoErrorf(t, err, "failed to scale Rancher back up: %s", string(output))
	logrus.Infof("Rancher deployment scale command output:\n%s", string(output))

	waitCmd := exec.Command(
		"kubectl",
		"--kubeconfig", localKubeconfigPath,
		"-n", "cattle-system",
		"rollout", "status", "deployment/rancher",
		"--timeout=5m",
	)
	waitOutput, err := waitCmd.CombinedOutput()
	require.NoErrorf(t, err, "Rancher rollout did not complete: %s", string(waitOutput))
	logrus.Infof("Rancher deployment rollout complete:\n%s", string(waitOutput))

	if err := os.Remove(localKubeconfigPath); err != nil {
		logrus.Warnf("failed to remove local kubeconfig %s: %v", localKubeconfigPath, err)
	} else {
		logrus.Infof("Removed local kubeconfig: %s", localKubeconfigPath)
	}
}

// VerifyHostnameLength validates that the hostnames of the nodes in a cluster are of the correct length
func VerifyHostnameLength(t *testing.T, client *rancher.Client, clusterObject *steveV1.SteveAPIObject) {
	clusterSpec := &provv1.ClusterSpec{}
	err := steveV1.ConvertToK8sType(clusterObject.Spec, clusterSpec)
	require.NoError(t, err)

	for _, mp := range clusterSpec.RKEConfig.MachinePools {
		machineName := wranglername.SafeConcatName(clusterObject.Name, mp.Name)

		machineResp, err := client.Steve.SteveType(stevetypes.Machine).List(nil)
		require.NoError(t, err)

		var machinePool *steveV1.SteveAPIObject
		for _, machine := range machineResp.Data {
			if machine.Labels[deploymentNameLabel] == machineName {
				machinePool = &machine
			}
		}
		require.NotNil(t, machinePool)

		capiMachine := capi.Machine{}
		err = steveV1.ConvertToK8sType(machinePool.JSONResp, &capiMachine)
		require.NoError(t, err)
		require.NotNil(t, capiMachine.Status.NodeRef)

		steveType := capiMachine.Spec.InfrastructureRef.APIGroup + "." + strings.ToLower(capiMachine.Spec.InfrastructureRef.Kind)
		resourceID := capiMachine.Namespace + "/" + capiMachine.Spec.InfrastructureRef.Name
		infraResource, err := client.Steve.SteveType(steveType).ByID(resourceID)
		require.NoError(t, err)

		limit := hostnameLimit
		if mp.HostnameLengthLimit != 0 {
			limit = mp.HostnameLengthLimit
		} else if clusterSpec.RKEConfig.MachinePoolDefaults.HostnameLengthLimit != 0 {
			limit = clusterSpec.RKEConfig.MachinePoolDefaults.HostnameLengthLimit
		}

		require.LessOrEqual(t, len(capiMachine.Status.NodeRef.Name), limit)

		if len(infraResource.Name) < limit {
			require.Equal(t, infraResource.Name, capiMachine.Status.NodeRef.Name)
		}

		logrus.Debugf("Hostname: %s, HostnameLimit: %v", capiMachine.Status.NodeRef.Name, limit)
	}
}

// VerifyUpgrade validates that a cluster has been upgraded to a given version
func VerifyUpgrade(t *testing.T, updatedCluster *bundledclusters.BundledCluster, upgradedVersion string) {
	clusterSpec := &provv1.ClusterSpec{}
	err := steveV1.ConvertToK8sType(updatedCluster.V1.Spec, clusterSpec)
	require.NoError(t, err)
	assert.Equalf(t, upgradedVersion, clusterSpec.KubernetesVersion, "[%v]: %v", updatedCluster.Meta.Name, logMessageKubernetesVersion)
}

// VerifyDataDirectories validates data directories. Optional config loads capipnp.awsTemplate.sshKeyName from sshPath.sshPath and connects as ubuntu.
func VerifyDataDirectories(t *testing.T, client *rancher.Client, cluster *steveV1.SteveAPIObject, cattleConfig ...map[string]any) {
	t.Helper()
	require.LessOrEqual(t, len(cattleConfig), 1)

	var sshKey []byte
	var err error

	if len(cattleConfig) == 1 {
		sshPath := new(nodes.SSHPath)
		operations.LoadObjectFromMap(nodes.SSHPathConfigurationKey, cattleConfig[0], sshPath)
		require.NotEmpty(t, sshPath.SSHPath)

		keyNameValue, err := operations.GetValue([]string{"capipnp", "awsTemplate", "sshKeyName"}, cattleConfig[0])
		require.NoError(t, err)

		keyName := keyNameValue.(string)
		require.NotEmpty(t, keyName)
		if !strings.HasSuffix(keyName, ".pem") {
			keyName += ".pem"
		}

		sshKey, err = os.ReadFile(filepath.Join(sshPath.SSHPath, keyName))
		require.NoError(t, err)
	}

	clusterSpec := &provv1.ClusterSpec{}
	err = steveV1.ConvertToK8sType(cluster.Spec, clusterSpec)
	require.NoError(t, err)
	require.NotNil(t, clusterSpec.RKEConfig.DataDirectories)

	client, err = client.ReLogin()
	require.NoError(t, err)

	status := &provv1.ClusterStatus{}
	err = steveV1.ConvertToK8sType(cluster.Status, status)
	require.NoError(t, err)

	steveClient, err := client.Steve.ProxyDownstream(status.ClusterName)
	require.NoError(t, err)

	nodesSteveObjList, err := steveClient.SteveType(stevetypes.Node).List(nil)
	require.NoError(t, err)

	for _, machine := range nodesSteveObjList.Data {
		var clusterNode *nodes.Node
		if len(cattleConfig) == 0 {
			clusterNode, err = sshkeys.GetSSHNodeFromMachine(client, &machine)
			require.NoError(t, err)
		} else {
			nodeStatus := new(corev1.NodeStatus)
			err = steveV1.ConvertToK8sType(machine.Status, nodeStatus)
			require.NoError(t, err)
			clusterNode = &nodes.Node{NodeID: machine.ID, SSHUser: "ubuntu", SSHKey: sshKey}
			for _, addressType := range []corev1.NodeAddressType{corev1.NodeExternalIP, corev1.NodeInternalIP} {
				for _, address := range nodeStatus.Addresses {
					if address.Type == addressType && address.Address != "" {
						clusterNode.PublicIPAddress = address.Address
						break
					}
				}
				if clusterNode.PublicIPAddress != "" {
					break
				}
			}
			require.NotEmpty(t, clusterNode.PublicIPAddress, "node %q has no IP for SSH", machine.Name)
		}

		_, err = clusterNode.ExecuteCommand(fmt.Sprintf("sudo ls %s", clusterSpec.RKEConfig.DataDirectories.K8sDistro))
		assert.NoError(t, err)
		logrus.Debugf("Verified k8sDistro directory(%s) on node(%s)", clusterSpec.RKEConfig.DataDirectories.K8sDistro, clusterNode.NodeID)

		_, err = clusterNode.ExecuteCommand(fmt.Sprintf("sudo ls %s", clusterSpec.RKEConfig.DataDirectories.Provisioning))
		assert.NoError(t, err)
		logrus.Debugf("Verified provisioning directory(%s) on node(%s)", clusterSpec.RKEConfig.DataDirectories.Provisioning, clusterNode.NodeID)

		_, err = clusterNode.ExecuteCommand(fmt.Sprintf("sudo ls %s", clusterSpec.RKEConfig.DataDirectories.SystemAgent))
		assert.NoError(t, err)
		logrus.Debugf("Verified systemAgent directory(%s) on node(%s)", clusterSpec.RKEConfig.DataDirectories.SystemAgent, clusterNode.NodeID)

		_, err = clusterNode.ExecuteCommand(fmt.Sprintf("sudo ls %s", DefaultRancherDataDir))
		assert.Error(t, err)
		logrus.Debugf("Verified that the default data directory(%s) on node(%s) does not exist", clusterSpec.RKEConfig.DataDirectories.SystemAgent, clusterNode.NodeID)
	}
}

// VerifyUpgradeStrategy waits for the cluster's upgrade strategy concurrency values to match the expected values.
func VerifyUpgradeStrategy(client *rancher.Client, cluster *steveV1.SteveAPIObject, expectedControlPlane, expectedWorker string) error {
	var actualControlPlane, actualWorker string

	err := kwait.PollUntilContextTimeout(context.TODO(), 5*time.Second, defaults.FiveMinuteTimeout, true, func(ctx context.Context) (bool, error) {
		provCluster, _, err := shepherdclusters.GetProvisioningClusterByName(client, cluster.Name, namespaces.FleetDefault)
		if err != nil || provCluster.Spec.RKEConfig == nil {
			return false, nil
		}

		actualControlPlane = provCluster.Spec.RKEConfig.UpgradeStrategy.ControlPlaneConcurrency
		actualWorker = provCluster.Spec.RKEConfig.UpgradeStrategy.WorkerConcurrency

		return actualControlPlane == expectedControlPlane && actualWorker == expectedWorker, nil
	})
	if err != nil {
		return fmt.Errorf("cluster %s upgrade strategy is controlPlaneConcurrency=%s workerConcurrency=%s, expected controlPlaneConcurrency=%s workerConcurrency=%s: %w",
			cluster.Name, actualControlPlane, actualWorker, expectedControlPlane, expectedWorker, err)
	}

	return nil
}

// VerifyKubernetesVersion waits for the cluster's Kubernetes version to match the expected version.
func VerifyKubernetesVersion(client *rancher.Client, cluster *steveV1.SteveAPIObject, expectedVersion string) error {
	var actualVersion string

	err := kwait.PollUntilContextTimeout(context.TODO(), 5*time.Second, defaults.FiveMinuteTimeout, true, func(ctx context.Context) (bool, error) {
		provCluster, _, err := shepherdclusters.GetProvisioningClusterByName(client, cluster.Name, namespaces.FleetDefault)
		if err != nil {
			return false, nil
		}

		actualVersion = provCluster.Spec.KubernetesVersion

		return actualVersion == expectedVersion, nil
	})
	if err != nil {
		return fmt.Errorf("cluster %s kubernetes version is %s, expected %s: %w", cluster.Name, actualVersion, expectedVersion, err)
	}

	return nil
}

// dumpClusterStateV3 is a helper function, called by VerifyClusterReadyV3, that log dumps the state of a provisioning cluster
func dumpClusterStateV3(client *rancher.Client, clusterID string, lastErr error) {
	adminClient, err := client.ReLogin()
	if err != nil {
		logrus.Errorf("Log dump: unable to relogin: %v", err)
		return
	}

	clusterObj, err := adminClient.Management.Cluster.ByID(clusterID)
	if err != nil {
		logrus.Errorf("Log dump: unable to fetch cluster: %v", err)
		return
	}

	logrus.Errorf("\n")
	logrus.Errorf("==================================================")
	logrus.Errorf("CLUSTER FAILED: %s", clusterObj.Name)
	logrus.Errorf("==================================================\n")

	if lastErr != nil {
		logrus.Errorf("Final Error: %v\n", lastErr)
	}

	logrus.Errorf("Cluster State:")
	logrus.Errorf("  State:              %s", clusterObj.State)
	logrus.Errorf("  Transitioning:      %s", clusterObj.Transitioning)
	logrus.Errorf("  Transition Message: %s\n", clusterObj.TransitioningMessage)

	logrus.Errorf("Cluster Conditions:")
	for _, cond := range clusterObj.Conditions {
		logrus.Errorf("  - Type:       %s", cond.Type)
		logrus.Errorf("    Status:     %s", cond.Status)
		logrus.Errorf("    Reason:     %v", populateValue(cond.Reason))
		logrus.Errorf("    Message:    %v\n", populateValue(cond.Message))
	}

	nodes, err := adminClient.Management.Node.List(&types.ListOpts{
		Filters: map[string]any{
			"clusterId": clusterID,
		},
	})
	if err != nil {
		logrus.Errorf("Log dump: unable to list nodes: %v", err)
		return
	}

	total := len(nodes.Data)
	ready := 0

	logrus.Errorf("Node Details:")

	for _, n := range nodes.Data {
		isReady := "False"
		var readyMsg, readyReason any = "<unknown>", "<unknown>"

		for _, cond := range n.Conditions {
			if cond.Type == "Ready" {
				isReady = cond.Status
				readyMsg = populateValue(cond.Message)
				readyReason = populateValue(cond.Reason)
				break
			}
		}

		nodeName := n.NodeName
		if nodeName == "" {
			nodeName = n.Name
		}

		if isReady == "True" {
			ready++
			continue
		}

		logrus.Errorf("  • %s (resource: %s)", nodeName, n.Name)
		logrus.Errorf("      State:   %s", n.State)
		logrus.Errorf("      Ready:   %s", isReady)
		logrus.Errorf("      Reason:  %v", readyReason)
		logrus.Errorf("      Message: %v\n", readyMsg)
	}

	logrus.Errorf("\nNode Summary:")
	logrus.Errorf("  Total: %d", total)
	logrus.Errorf("  Ready: %d", ready)
	logrus.Errorf("  NotReady: %d\n", total-ready)
}

// VerifySystemUpgradeController verifies that the SystemUpgradeControllerReady condition is True.
// This condition is set by Rancher on the cluster's RKEControlPlane object (rke.cattle.io), which shares
// its name and namespace (fleet-default) with the provisioning cluster; it is not on the provisioning cluster itself.
func VerifySystemUpgradeControllerReadyFlag(client *rancher.Client, cluster *steveV1.SteveAPIObject) error {
	if cluster == nil {
		return fmt.Errorf("cluster is nil")
	}

	var lastErr error
	controlPlaneID := namespaces.FleetDefault + "/" + cluster.Name

	err := kwait.PollUntilContextTimeout(context.TODO(), 5*time.Second, defaults.FiveMinuteTimeout, true, func(ctx context.Context) (bool, error) {
		controlPlane, err := client.Steve.SteveType(rkeControlPlaneSteveType).ByID(controlPlaneID)
		if err != nil {
			lastErr = err
			logrus.Debugf("Unable to fetch RKEControlPlane (%s), retrying: %v", controlPlaneID, err)
			return false, nil
		}

		status := &rkev1.RKEControlPlaneStatus{}
		err = steveV1.ConvertToK8sType(controlPlane.Status, status)
		if err != nil {
			lastErr = err
			logrus.Debugf("Unable to convert RKEControlPlane status (%s), retrying: %v", controlPlaneID, err)
			return false, nil
		}

		for _, condition := range status.Conditions {
			if condition.Type == systemUpgradeControllerReady {
				if condition.Status == corev1.ConditionTrue {
					logrus.Debugf("Cluster (%s) SystemUpgradeControllerReady condition is True", cluster.Name)
					return true, nil
				}
				lastErr = fmt.Errorf("SystemUpgradeControllerReady is %s (reason: %s, message: %s)", condition.Status, condition.Reason, condition.Message)
				return false, nil
			}
		}

		lastErr = fmt.Errorf("SystemUpgradeControllerReady condition not found on RKEControlPlane")
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("failed to verify SystemUpgradeController for cluster (%s): %w (last error: %v)", cluster.Name, err, lastErr)
	}

	return nil
}
