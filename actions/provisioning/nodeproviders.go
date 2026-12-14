package provisioning

import (
	"fmt"
	"slices"

	rancherEc2 "github.com/rancher/shepherd/clients/ec2"
	"github.com/rancher/shepherd/clients/rancher"
	"github.com/rancher/shepherd/extensions/cloudcredentials"
	"github.com/rancher/shepherd/pkg/config"
	"github.com/rancher/shepherd/pkg/nodes"
	"github.com/rancher/tests/actions/nodes/ec2"
)

const (
	ec2NodeProviderName = "ec2"
	fromConfig          = "config"
)

type AirgapNodeCreationFunc func(client *rancher.Client, rolesPerPool []string, quantityPerPool []int32, ec2Configs *rancherEc2.AWSEC2Configs, nodeNamePrefix string) (nodes []*nodes.Node, err error)
type NodeCreationFunc func(client *rancher.Client, rolesPerPool []string, quantityPerPool []int32, ec2Configs *rancherEc2.AWSEC2Configs, ipv6Cluster bool, nodeNamePrefix string) (nodes []*nodes.Node, err error)
type NodeDeletionFunc func(client *rancher.Client, nodes []*nodes.Node) error
type CustomOSNamesFunc func(client *rancher.Client, customConfig rancherEc2.AWSEC2Configs) ([]string, error)
type GetCustomWindowsPools func(client *rancher.Client, customConfig rancherEc2.AWSEC2Configs) []rancherEc2.AWSEC2Config

type ExternalNodeProvider struct {
	Name                   string
	AirgapNodeCreationFunc AirgapNodeCreationFunc
	NodeCreationFunc       NodeCreationFunc
	NodeDeletionFunc       NodeDeletionFunc
	GetOSNamesFunc         CustomOSNamesFunc
	GetWindowsPoolsFunc    GetCustomWindowsPools
}

// ExternalNodeProviderSetup is a helper function that setups an ExternalNodeProvider object is a wrapper
// for the specific outside node provider node creator function
func ExternalNodeProviderSetup(providerType string) ExternalNodeProvider {
	switch providerType {
	case ec2NodeProviderName:
		return ExternalNodeProvider{
			Name:                   providerType,
			AirgapNodeCreationFunc: ec2.CreateAirgappedNodes,
			NodeCreationFunc:       ec2.CreateNodes,
			NodeDeletionFunc:       ec2.DeleteNodes,
			GetOSNamesFunc:         GetAWSOSNames,
			GetWindowsPoolsFunc:    GetWindowsPools,
		}
	case fromConfig:
		return ExternalNodeProvider{
			Name: providerType,
			NodeCreationFunc: func(client *rancher.Client, rolesPerPool []string, quantityPerPool []int32, ec2Configs *rancherEc2.AWSEC2Configs, ipv6Cluster bool, nodeNamePrefix string) (nodesList []*nodes.Node, err error) {
				var nodeConfig nodes.ExternalNodeConfig
				config.LoadConfig(nodes.ExternalNodeConfigConfigurationFileKey, &nodeConfig)

				nodesList = nodeConfig.Nodes[-1]

				for _, node := range nodesList {
					sshKey, err := nodes.GetSSHKey(node.SSHKeyName)
					if err != nil {
						return nil, err
					}

					node.SSHKey = sshKey
				}
				return nodesList, nil
			},
			NodeDeletionFunc: func(client *rancher.Client, nodes []*nodes.Node) error {
				return ec2.DeleteNodes(client, nodes)
			},
		}
	default:
		panic(fmt.Sprintf("Node Provider:%v not found", providerType))
	}

}

// GetAWSOSNames connects to aws and converts each ami in the machineConfigs into the associated aws name
func GetAWSOSNames(client *rancher.Client, customConfig rancherEc2.AWSEC2Configs) ([]string, error) {
	cloudCredential := cloudcredentials.AmazonEC2CredentialConfig{
		AccessKey:     customConfig.AWSAccessKeyID,
		SecretKey:     customConfig.AWSSecretAccessKey,
		DefaultRegion: customConfig.Region,
	}

	var osNames []string
	for _, ec2Config := range customConfig.AWSEC2Config {
		amiInfo, err := ec2.GetAMI(client, &cloudCredential, ec2Config.AWSAMI)
		if err != nil {
			return nil, err
		}

		osName := *amiInfo.Images[0].Name
		if !slices.Contains(osNames, osName) {
			osNames = append(osNames, osName)
		}
	}

	return osNames, nil
}

// GetWindowsPools gets a list of the windows machine configs
func GetWindowsPools(client *rancher.Client, customConfig rancherEc2.AWSEC2Configs) []rancherEc2.AWSEC2Config {
	var windowsConfigs []rancherEc2.AWSEC2Config
	for _, machineConfig := range customConfig.AWSEC2Config {
		if slices.Contains(machineConfig.Roles, "windows") {
			windowsConfigs = append(windowsConfigs, machineConfig)
		}
	}

	return windowsConfigs
}
