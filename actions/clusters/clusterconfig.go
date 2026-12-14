package clusters

import (
	rkev1 "github.com/rancher/rancher/pkg/apis/rke.cattle.io/v1"
	management "github.com/rancher/shepherd/clients/rancher/generated/management/v3"
	provisioningInput "github.com/rancher/tests/actions/provisioninginput"
)

type ClusterConfig struct {
	KubernetesVersion    string                                   `json:"kubernetesVersion" yaml:"kubernetesVersion"`
	CNI                  string                                   `json:"cni" yaml:"cni"`
	PSACT                string                                   `json:"psact" yaml:"psact"`
	PNI                  bool                                     `json:"pni" yaml:"pni"`
	MachinePools         []provisioningInput.MachinePools         `json:"machinepools" yaml:"machinepools"`
	CloudProvider        string                                   `json:"cloudProvider" yaml:"cloudProvider"`
	EnableNetworkPolicy  bool                                     `json:"enableNetworkPolicy" yaml:"enableNetworkPolicy" default:"false"`
	Providers            *[]string                                `json:"providers" yaml:"providers"`
	Provider             string                                   `json:"provider" yaml:"provider"`
	NodeProviders        *[]string                                `json:"nodeProviders" yaml:"nodeProviders"`
	NodeProvider         string                                   `json:"nodeProvider" yaml:"nodeProvider"`
	Hardened             bool                                     `json:"hardened" yaml:"hardened"`
	Compliance           bool                                     `json:"compliance" yaml:"compliance"`
	AddOnConfig          *provisioningInput.AddOnConfig           `json:"addonConfig" yaml:"addonConfig"`
	AgentEnvVars         []rkev1.EnvVar                           `json:"agentEnvVars" yaml:"agentEnvVars"`
	ClusterAgent         *management.AgentDeploymentCustomization `json:"clusterAgent" yaml:"clusterAgent"`
	FleetAgent           *management.AgentDeploymentCustomization `json:"fleetAgent" yaml:"fleetAgent"`
	ETCD                 *rkev1.ETCD                              `json:"etcd" yaml:"etcd"`
	LabelsAndAnnotations *provisioningInput.LabelsAndAnnotations  `json:"labelsAndAnnotations" yaml:"labelsAndAnnotations"`
	Networking           *provisioningInput.Networking            `json:"networking" yaml:"networking"`
	Registries           *provisioningInput.Registries            `json:"registries" yaml:"registries"`
	UpgradeStrategy      *rkev1.ClusterUpgradeStrategy            `json:"upgradeStrategy" yaml:"upgradeStrategy"`
	Advanced             *provisioningInput.Advanced              `json:"advanced" yaml:"advanced"`
	ClusterSSHTests      []provisioningInput.SSHTestCase          `json:"clusterSSHTests" yaml:"clusterSSHTests"`
	CRIDockerd           bool                                     `json:"criDockerd" yaml:"criDockerd"`
	PathToRepo           string                                   `json:"pathToRepo" yaml:"pathToRepo"`
	IPv6Cluster          bool                                     `json:"ipv6Cluster" yaml:"ipv6Cluster" default:"false"`
	ResourcePrefix       string                                   `json:"resourcePrefix" yaml:"resourcePrefix" default:""`
	// TestName is set by the running test and is included in generated cluster and node names; it is not read from the config file.
	TestName           string `json:"-" yaml:"-"`
	BastionUser        string `json:"bastionUser" yaml:"bastionUser" default:""`
	BastionWindowsUser string `json:"bastionWindowsUser" yaml:"bastionWindowsUser" default:""`
	MixedArchitecture  bool   `json:"mixedArchitecture" yaml:"mixedArchitecture" default:"false"`
}

// ConvertConfigToClusterConfig converts the config from (user) provisioning input to a cluster config
func ConvertConfigToClusterConfig(provisioningConfig *provisioningInput.Config) *ClusterConfig {
	var newConfig ClusterConfig
	newConfig.AddOnConfig = provisioningConfig.AddOnConfig
	newConfig.MachinePools = provisioningConfig.MachinePools
	newConfig.AgentEnvVars = provisioningConfig.AgentEnvVars
	newConfig.Networking = provisioningConfig.Networking
	newConfig.Advanced = provisioningConfig.Advanced
	newConfig.Providers = &provisioningConfig.Providers
	newConfig.NodeProviders = &provisioningConfig.NodeProviders
	newConfig.ClusterAgent = provisioningConfig.ClusterAgent
	newConfig.FleetAgent = provisioningConfig.FleetAgent
	newConfig.ETCD = provisioningConfig.ETCD
	newConfig.LabelsAndAnnotations = provisioningConfig.LabelsAndAnnotations
	newConfig.Registries = provisioningConfig.Registries
	newConfig.UpgradeStrategy = provisioningConfig.UpgradeStrategy
	newConfig.CloudProvider = provisioningConfig.CloudProvider
	newConfig.EnableNetworkPolicy = provisioningConfig.EnableNetworkPolicy

	newConfig.Hardened = provisioningConfig.Hardened
	newConfig.Compliance = provisioningConfig.Compliance
	newConfig.PSACT = provisioningConfig.PSACT
	newConfig.PNI = provisioningConfig.PNI
	newConfig.ClusterSSHTests = provisioningConfig.ClusterSSHTests
	newConfig.PathToRepo = provisioningConfig.PathToRepo
	newConfig.IPv6Cluster = provisioningConfig.IPv6Cluster
	newConfig.BastionUser = provisioningConfig.BastionUser
	newConfig.BastionWindowsUser = provisioningConfig.BastionWindowsUser
	newConfig.MixedArchitecture = provisioningConfig.MixedArchitecture

	return &newConfig
}
