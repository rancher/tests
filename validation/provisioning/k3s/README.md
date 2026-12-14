# K3S Provisioning Configs

## Table of Contents
1. [Prerequisites](../README.md)
2. [Tests Cases](#Test-Cases)
3. [Configurations](#Configurations)
4. [Configuration Defaults](#defaults)
5. [Logging Levels](#Logging)
6. [Back to general provisioning](../README.md)


## Test Cases
All of the test cases in this package are listed below, keep in mind that all configuration for these tests have built in defaults [Configuration Defaults](#defaults)

### ACE Test

#### Description: 
ACE(Authorized Cluster Endpoint) test verifies that a node driver cluster can be provisioned with ACE enabled

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

NOTE - ACE tests are only supported with RKE2 local clusters

#### Table Tests:
1. `K3S_ACE`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestACE -timeout=1h -v`

### Custom Test

#### Description: 
Custom test verfies that various custom cluster configurations provision properly.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Terraform Config](#terraform-config)
3. [Cluster Config](#cluster-config)
4. [Custom Cluster Config](#custom-cluster)

#### Table Tests
1. `K3S_Custom|etcd_cp_worker`
2. `K3S_Custom|etcd_cp|worker`
3. `K3S_Custom|etcd|cp|worker`
4. `K3S_Custom|3_etcd|2_cp|3_worker`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestCustom -timeout=1h -v`

### Data Directories Test

#### Description: 
Data Directories test verifies that files related to k8s, systemAgent and provisioning respect the data directories feature.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Custom Cluster Config](#custom-cluster)

#### Table Tests
1. `K3S_Split_Data_Directories`
2. `K3S_Grouped_Data_Directories`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestDataDirectories -timeout=1h -v`

### Dynamic Custom Test

#### Description: 
Dynamic custom test verfies that a user defined custom cluster provisions properly.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Terraform Config](#terraform-config)
3. [Cluster Config](#cluster-config)
4. [Custom Cluster Config](#custom-cluster)

#### Table Tests
Dynamic tests do not have a static name

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestDynamicCustom -timeout=1h -v`


### Dynamic Node Driver Test

#### Description: 
Dynamic node driver test verfies that a user defined node driver cluster provisions properly.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests
Dynamic tests do not have a static name

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestDynamicNodeDriver -timeout=1h -v`


### Hardened Test

#### Description: 
Hardened test verfies that a cluster can deploy the rancher-compliance chart on a custom cluster

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Custom Cluster Config](#custom-cluster)

#### Table Tests
1. `K3S_Rancher_Compliance`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestHardened -timeout=1h -v`


### Imported Test

#### Description: 
Imported test verfies that various custom cluster configurations provision properly.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Terraform Config](#terraform-config)
3. [Cluster Config](#cluster-config)
4. [Custom Cluster Config](#custom-cluster)

#### Table Tests
1. `K3S_Imported|etcd_cp_worker`
2. `K3S_Imported|etcd_cp|worker`
3. `K3S_Imported|etcd|cp|worker`
4. `K3S_Imported|3_etcd|2_cp|3_worker`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestImported -timeout=1h -v`


### Node Driver Test

#### Description: 
Node driver test verfies that various node driver cluster configurations provision properly.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests
1. `K3S_Node_Driver|etcd_cp_worker`
2. `K3S_Node_Driver|etcd_cp|worker`
3. `K3S_Node_Driver|etcd|cp|worker`
4. `K3S_Node_Driver|3_etcd|2_cp|3_worker`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestNodeDriver -timeout=1h -v`


### PSACT Test

#### Description: 
PSACT(Pod Security Admission Configuration Template) Test verfies that various node driver clusters with different psact configurations provision properly.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests
1. `K3S_Rancher_Privileged|3_etcd|2_cp|3_worker`
2. `K3S_Rancher_Restricted|3_etcd|2_cp|3_worker`
3. `K3S_Rancher_Baseline|3_etcd|2_cp|3_worker`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestPSACT -timeout=1h -v`


### Template Test

#### Description: 
Template Test verfies that an K3S template can be used to provision a cluster.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Template Test](#template-config)

#### Table Tests
1. `K3S_Template|etcd|cp|worker`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestTemplate -timeout=1h -v`


### Hostname Truncation Test

#### Description: 
Hostname truncation test verifies that the node hostname is truncated properly.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests
1. `K3S_Hostname_Truncation|10_Characters`
2. `K3S_Hostname_Truncation|31_Characters`
3. `K3S_Hostname_Truncation|63_Characters`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestHostnameTruncation -timeout=1h -v`


### All Tests

#### Description: 
Template Test verfies that an K3S template can be used to provision a cluster.

#### Required Configurations: 
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)
4. [Custom Cluster Config](#custom-cluster)
5. [Template](#template-config)

#### Table Tests
All table tests listed above except the dynamic tests

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/provisioning/k3s --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestTemplate -timeout=1h -v`

## Configurations

### Terraform Config
terraform config is needed when running the custom clusters and imported clusters as rancher/tfp-automation is utilized to create the clusters.

```yaml
terraform:
  downstreamClusterProvider: "aws"
  privateKeyPath: ""
  resourcePrefix: ""
  windowsPrivateKeyPath: ""
  awsConfig:
    ami: ""
    awsKeyName: ""
    awsInstanceType: "t"
    awsVolumeType: ""
    region: ""
    awsSecurityGroups: ["sg-"]
    awsSecurityGroupNames: [""]
    awsSubnetID: ""
    awsVpcID: ""
    awsZoneLetter: "a"
    awsRootSize: 100
    awsUser: "ubuntu"
    sshConnectionType: "ssh"
    timeout: "5m"
    windows2019AMI: ""
    windows2022AMI: ""
    windowsAWSUser: ""
    windows2019Password: ""
    windows2022Password: ""
    windowsInstanceType: ""
    windowsKeyName: ""
```

Also, be sure to export the following variables:

```
export RANCHER2_PROVIDER_VERSION=""                                     # Required
export CLOUD_PROVIDER_VERSION=""                                        # Required for custom cluster / infrastructure building
export LOCALS_PROVIDER_VERSION=""                                       # Required for custom cluster / infrastructure building
```

### Cluster Config
clusterConfig is needed to the run the all K3S tests. If no cluster config is provided all values have defaults.

**nodeProviders is only needed for custom cluster tests; the framework only supports custom clusters through aws/ec2 instances.**
```yaml
clusterConfig:
  machinePools:
  - machinePoolConfig:
      etcd: true
      controlplane: false
      worker: false
      quantity: 1
      drainBeforeDelete: true
      hostnameLengthLimit: 29
      nodeStartupTimeout: "600s"
      unhealthyNodeTimeout: "300s"
      maxUnhealthy: "2"
      unhealthyRange: "2-4"
  - machinePoolConfig:
      etcd: false
      controlplane: true
      worker: false
      quantity: 1
  - machinePoolConfig:
      etcd: false
      controlplane: false
      worker: true
      quantity: 1
  kubernetesVersion: ""               #Permutable in dynamic tests. Leave blank for the latest kubernetes version
  provider: "aws"                     #Permutable in dynamic tests.
  nodeProvider: "ec2"
  resourcePrefix: ""                  # OPTIONAL
  hardened: false
  compliance: false                   #Set this to true for rancher versions with compliance
  psact: ""                           #either rancher-privileged|rancher-restricted|rancher-baseline
  
  etcd:
    disableSnapshot: false
    snapshotScheduleCron: "0 */5 * * *"
    snapshotRetain: 3
    s3:
      bucket: ""
      endpoint: "s3.us-east-2.amazonaws.com"
      endpointCA: ""
      folder: ""
      region: "us-east-2"
      skipSSLVerify: true
  
  clusterAgent:                        # change this to fleetAgent for fleet agent
    appendTolerations:
    - key: "Testkey"
      value: "testValue"
      effect: "NoSchedule"
    overrideResourceRequirements:
      limits:
        cpu: "750m"
        memory: "500Mi"
      requests:
        cpu: "250m"
        memory: "250Mi"
      overrideAffinity:
        nodeAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
            - preference:
                matchExpressions:
                  - key: "cattle.io/cluster-agent"
                    operator: "In"
                    values:
                      - "true"
              weight: 1
```


### Cloud Credential Config
Cloud credentials for various cloud providers.

#### AWS
```yaml
awsCredentials:                       #required (all) for AWS
  secretKey: ""
  accessKey: ""
  defaultRegion: ""
```

#### Digital Ocean
```yaml
digitalOceanCredentials:             #required (all) for DO
  accessToken": ""
```

#### Linode
```yaml
linodeCredentials:                    #required (all) for Linode
  token: ""
```

#### Azure
```yaml
azureCredentials:                     #required (all) for Azure
  clientId: ""
  clientSecret: ""
  subscriptionId": ""
  environment: "AzurePublicCloud"
```

#### Harvester
```yaml
harvesterCredentials:                 #required (all) for Harvester
  clusterId: ""
  clusterType: ""
  kubeconfigContent: ""
```

#### Google
```yaml
googleCredentials:                    #required (all) for Google
  authEncodedJson: ""
```

#### VSphere
```yaml
vmwarevsphereCredentials:             #required (all) for VMware
  password: ""
  username: ""
  vcenter: ""
  vcenterPort: ""
```


### Machine Config
Machine config is needed for tests that provision node driver clusters. 

#### AWS Machine Config
```yaml
awsMachineConfigs:                            #default              
  region: "us-east-2"
  awsMachineConfig:
  - roles: ["etcd","controlplane","worker"]
    ami: ""                                   #required
    instanceType: "t3.xlarge"
    sshUser: "ubuntu"                         #required
    vpcId: ""                                 #required
    volumeType: "gp3"                         
    zone: "a"
    retries: "5"                              
    rootSize: "100"                            
    securityGroup: [""]                       #required                       
```

#### Digital Ocean Machine Config
```yaml
doMachineConfigs:                              #required (all)
  region: "nyc3"
  doMachineConfig:
  - roles: ["etcd","controlplane","worker"]
    image: "ubuntu-20-04-x64"
    backups: false
    ipv6: false
    monitoring: false
    privateNetworking: false
    size: "s-2vcpu-4gb"
    sshKeyContents: ""
    sshKeyFingerprint: ""
    sshPort: "22"
    sshUser: "root"
    tags: ""
    userdata: ""
```

#### Linode Machine Config
```yaml
linodeMachineConfigs:                           #required (all)
  region: "us-west"
  linodeMachineConfig:
  - roles: ["etcd","controlplane","worker"]
    authorizedUsers: ""
    createPrivateIp: true
    dockerPort: "2376"
    image: "linode/ubuntu22.04"
    instanceType: "g6-standard-8"
    rootPass: ""
    sshPort: "22"
    sshUser: ""
    stackscript: ""
    stackscriptData: ""
    swapSize: "512"
    tags: ""
    uaPrefix: "Rancher"
```

#### Azure Machine Config
```yaml
azureMachineConfigs:                            #required (all)
  environment: "AzurePublicCloud"
  azureMachineConfig:
  - roles: ["etcd","controlplane","worker"]
    availabilitySet: "docker-machine"
    diskSize: "30"
    faultDomainCount: "3"
    image: "canonical:UbuntuServer:22.04-LTS:latest"
    location: "westus"
    managedDisks: false
    noPublicIp: false
    nsg: ""
    openPort: ["6443/tcp", "2379/tcp", "2380/tcp", "8472/udp", "4789/udp", "9796/tcp", "10256/tcp", "10250/tcp", "10251/tcp", "10252/tcp"]
    resourceGroup: "docker-machine"
    size: "Standard_D2_v2"
    sshUser: "docker-user"
    staticPublicIp: false
    storageType: "Standard_LRS"
    subnet: "docker-machine"
    subnetPrefix: "x.x.x.x/xx"
    updateDomainCount: "5"
    usePrivateIp: false
    vnet: "docker-machine-vnet"
```

#### Harvester Machine Config
```yaml
harvesterMachineConfigs:                        #required (all)
  vmNamespace: "default"
  harvesterMachineConfig:
  - roles: ["etcd","controlplane","worker"]
    diskSize: "40"
    cpuCount: "2"
    memorySize: "8"
    networkName: "default/ctw-network-1"
    imageName: "default/image-rpj98"
    sshUser: "ubuntu"
    diskBus: "virtio
```

#### Vsphere Machine Config
```yaml
vmwarevsphereMachineConfigs:                    #required (all)
    datacenter: "/<datacenter>"
    hostSystem: "/<datacenter>/path-to-host"
    datastore: "/<datacenter>/path-to-datastore" 
    datastoreURL: "ds:///<url>"             
    folder: "/<datacenter>/path-to-vm-folder" 
    pool: "/<datacenter>/path-to-resource-pool" 
    vmwarevsphereMachineConfig:
    - cfgparam: ["disk.enableUUID=TRUE"]
      cloudConfig: "#cloud-config\n\n"
      customAttribute: []
      tag: []
      roles: ["etcd","controlplane",worker]
      creationType: "template"
      os: "linux"
      cloneFrom: "/<datacenter>/path-to-linux-image"
      cloneFromWindows: "/<datacenter>/path-to-windows-image"
      contentLibrary: ""                                        
      datastoreCluster: ""
      network: ["/<datacenter>/path-to-vm-network"]
      sshUser: ""
      sshPassword: ""                                           
      sshUserGroup: ""
      sshPort: "22"
      cpuCount: "4"
      diskSize: "40000"
      memorySize: "8192"
```


#### Custom Cluster Config
Custom clusters are only supported on AWS.
```yaml
  awsEC2Configs:
    region: "us-east-2"
    awsSecretAccessKey: ""
    awsAccessKeyID: ""
    awsEC2Config:
      - instanceType: "t3.xlarge"
        awsRegionAZ: ""
        awsAMI: ""
        awsSecurityGroups: [""]
        awsSubnetID: ""
        awsSSHKeyName: ""
        awsCICDInstanceTag: "rancher-validation"
        awsIAMProfile: ""
        awsUser: "ubuntu"
        volumeSize: 50
        roles: ["etcd", "controlplane"]
      - instanceType: "t3.xlarge"
        awsRegionAZ: ""
        awsAMI: ""
        awsSecurityGroups: [""]
        awsSubnetID: ""
        awsSSHKeyName: ""
        awsCICDInstanceTag: "rancher-validation"
        awsIAMProfile: ""
        awsUser: "ubuntu"
        volumeSize: 50
        roles: ["worker"]
      - instanceType: "t3a.xlarge"
        awsAMI: ""
        awsSecurityGroups: [""]
        awsSubnetID: ""
        awsSSHKeyName: ""
        awsCICDInstanceTag: "rancher-validation"
        awsUser: "Administrator"
        volumeSize: 50
        roles: ["windows"]
```


#### Imported Cluster Config
Imported clusters are supported on AWS and vSphere. Use the terraform config along with defining the desired nodepools:
```yaml
terraform:
  k3sVersion: "v<version>+k3s1"   # Extra param needed in the terraform config for k3s clusters
terratest:
  nodepools:
    - quantity: 3
      etcd: true
    - quantity: 2
      controlplane: true
    - quantity: 3
      worker: true
```

### Template Config
```yaml
templateChart:
  templateValues:
    nodepools:
      "0":
        ami: ""
        subnetId: ""
        vpcId: ""

      "1":
        ami: ""
        subnetId: ""
        vpcId: ""

      "2":
        ami: ""
        subnetId: ""
        vpcId: ""            
```

## Defaults
This package contains a defaults folder which contains default test configuration data for non-sensitive fields. The goal of this data is to: 
1. Reduce the number of fields the user needs to provide in the cattle_config file. 
2. Reduce the amount of yaml data that needs to be stored in our pipelines.
3. Make it easier to run tests

Any data the user provides will override these defaults which are stored here: [defaults](defaults/aws.yaml).

If no `<provider>.yaml` file exists in either the package or parent `defaults` directory, package defaults have no effect on your configuration.

Note: these defaults intentionally use AWS Secrets Manager placeholder values for sensitive configuration such as AWS credentials and related resource identifiers. The defaults assume the environment is configured to resolve those placeholders before the tests runs, in the case that you do not provide AWS credentials you must provide all of those placeholder values that are necessary. 

Note: these defaults are written to assume Prime behavior by default, including Prime-oriented network and resource selections unless the user explicitly overrides them with community-specific values.


#### Running locally

By default, placeholders are resolved using the standard AWS credential chain (environment variables, profiles, assumed roles), falling back to the static `accessKey`/`secretKey` in the `amazonec2credentialConfig` section of your cattle config. If you have AWS credentials exported in your shell that lack `secretsmanager:GetSecretValue` access, set `RUN_LOCAL=true` to skip the default chain and use the static credentials from your cattle config directly:

```bash
RUN_LOCAL=true go test ./validation/provisioning/k3s/... -run TestCustom
```

If `RUN_LOCAL` is set but no static credentials are configured, a warning is logged and the default chain is used.

## Logging
This package supports several logging levels. You can set the logging levels via the cattle config and all levels above the provided level will be logged while all logs below that logging level will be omitted. 

```yaml
logging:
   level: "trace" #trace debug, info, warning, error
```

## Additional
1. If the tests passes immediately without warning, try adding the `-count=1` or run `go clean -cache`. This will avoid previous results from interfering with the new test run.
2. All of the tests utilize parallelism when running for more finite control of how things are run in parallel use the -p and -parallel.