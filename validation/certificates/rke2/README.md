# RKE2 Certificates Configs

## Table of Contents
1. [Prerequisites](../README.md)
2. [Tests Cases](#Test-Cases)
3. [Configurations](#Configurations)
4. [Configuration Defaults](#defaults)
5. [Logging Levels](#Logging)
6. [Back to general certificates](../README.md)

## Test Cases
All of the test cases in this package are listed below, keep in mind that all configuration for these tests have built in defaults [Configuration Defaults](#defaults). These tests will provision a cluster if one is not provided via the rancher.ClusterName field.

### Windows Certificate Tests

#### Description:
The windows certificate test verifies that a windows cluster can rotate certificates.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config) (with windows worker nodes)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Windows_Certificate_Rotation`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/certificatesrke2 --junitfile results.xml --jsonfile results.json -- -tags=valdation -run TestCertRotationWindows -timeout=2h -v`


### Certificate Tests

#### Description:
The certificate test verifies that a cluster can rotate certificates.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config) (with IPv6 settings)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Certificate_Rotation`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/certificates/rke2 --junitfile results.xml --jsonfile results.json -- -tags=valdation -run TestCertRotation -timeout=2h -v`

### Certificate Imported Tests

#### Description:
The certificate test verifies that a cluster can rotate certificates on an imported cluster.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Certificate_Rotation_Imported`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/certificates/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestCertRotationImported -timeout=2h -v`

## Configurations

### Terraform Config
terraform config is needed when running imported clusters as rancher/tfp-automation is utilized to create the clusters.

```yaml
terraform:
  downstreamClusterProvider: "aws"
  privateKeyPath: ""
  resourcePrefix: ""
  awsConfig:
    ami: ""
    awsKeyName: ""
    awsInstanceType: ""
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
  standalone:
    rke2Version: ""
    osGroup: ""
    osUser: ""
```

Also, be sure to export the following variables:

```
export RANCHER2_PROVIDER_VERSION=""                                     # Required
export CLOUD_PROVIDER_VERSION=""                                        # Required for infrastructure building
export LOCALS_PROVIDER_VERSION=""                                       # Required for infrastructure building
```

### Existing cluster:
```yaml
rancher:
  host: <rancher-fqdn>
  adminToken: <rancher-token>
  clusterName: "<existing cluster name>"
  cleanup: true
  insecure: true
```

### Provisioning cluster
This test will create a cluster if one is not provided, see to configure a node driver OR custom cluster depending on the certificate test [rke2 provisioning](../../provisioning/rke2/README.md)

## Defaults
This package contains a defaults folder which contains default test configuration data for non-sensitive fields. The goal of this data is to: 
1. Reduce the number of fields the user needs to provide in the cattle_config file. 
2. Reduce the amount of yaml data that needs to be stored in our pipelines.
3. Make it easier to run tests

Any data the user provides will override these defaults which are stored here: [defaults](../defaults/aws.yaml).

If no `<provider>.yaml` file exists in either the package or parent `defaults` directory, package defaults have no effect on your configuration.

#### Running locally

By default, Secrets Manager placeholders in the defaults are resolved using the standard AWS credential chain (environment variables, profiles, assumed roles), falling back to the static `accessKey`/`secretKey` in the `amazonec2credentialConfig` section of your cattle config. If you have AWS credentials exported in your shell that lack `secretsmanager:GetSecretValue` access, set `RUN_LOCAL=true` to skip the default chain and use the static credentials from your cattle config directly:

```bash
RUN_LOCAL=true go test ./validation/certificates/rke2/... -run <TestName>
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