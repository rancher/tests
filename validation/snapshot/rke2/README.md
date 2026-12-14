# RKE2 Snapshot Configs

## Table of Contents
1. [Prerequisites](../README.md)
2. [Tests Cases](#Test-Cases)
3. [Configurations](#Configurations)
4. [Configuration Defaults](#defaults)
5. [Logging Levels](#Logging)
6. [Back to general snapshot](../README.md)

## Test Cases
All of the test cases in this package are listed below, keep in mind that all configuration for these tests have built in defaults [Configuration Defaults](#defaults). These tests will provision a cluster if one is not provided via the rancher.ClusterName field.


### Recurring Snapshot Test

#### Description:
The recurring snapshot test verifies that a cluster can create a series of snapshots. All configurations are not required if an already provisioned cluster is provided to the test.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Recurring_Restores`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRecurringRestores -timeout=1h -v`


### Snapshot Restore Etcd Test

#### Description:
The snapshot restore test validates that snapshots can be created and restored without any failures or longterm disruption to workloads.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Restore_ETCD`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRestoreEtcd -timeout=1h -v`


### Snapshot Restore K8s Upgrade Test

#### Description:
The snapshot restore test validates that snapshots can be created and restored without any failures or longterm disruption to workloads.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Restore_ETCD_K8sVersion`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRestoreK8sUpgrade -timeout=1h -v`


### Snapshot Restore Upgrade Strategy Test

#### Description:
The snapshot restore test validates that snapshots can be created and restored without any failures or longterm disruption to workloads.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Restore_Upgrade_Strategy`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRestoreUpgradeStrategy -timeout=1h -v`


### Snapshot Restore Imported Tests

#### Description:
The snapshot restore test validates that snapshots can be created and restored without any failures or longterm disruption to workloads on imported clusters.

#### Required Configurations: 
1. [Terraform Config](#terraform-config)

#### Table Tests:
1. `RKE2_Imported_Restore_ETCD`
2. `RKE2_Imported_Restore_ETCD_K8sVersion`
3. `RKE2_Imported_S3_Restore`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRestoreEtcdImported -timeout=1h -v`
2. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRestoreK8sUpgradeImported -timeout=1h -v`
3. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRestoreAll -timeout=1h -v`
4. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestS3SnapshotRestoreImported -timeout=1h -v`


### Snapshot Retention Test

#### Description:
The snapshot retention test validates that the configured number of snapshots are retained and older snapshots are deleted as expected.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Snapshot_Retention`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRetention -timeout=1h -v`


### Snapshot Windows Test

#### Description:
The snapshot windows test verifies that snapshots can be created and restored on a cluster containing windows nodes

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)

#### Table Tests:
1. `RKE2_Windows_Restore`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestSnapshotRestoreWindows -timeout=1h -v`


### Snapshot S3 Test

#### Description:
The snapshot S3 test validates that snapshots can be stored and restored from an S3 bucket.

#### Required Configurations:
1. [Cloud Credential](#cloud-credential-config)
2. [Cluster Config](#cluster-config)
3. [Machine Config](#machine-config)
4. S3 configuration in etcd section of cluster config

#### Table Tests:
1. `RKE2_S3_Restore`

#### Run Commands:
1. `gotestsum --format standard-verbose --packages=github.com/rancher/tests/validation/snapshot/rke2 --junitfile results.xml --jsonfile results.json -- -tags=validation -run TestS3SnapshotRestore -timeout=1h -v`

## Configurations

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
  standalone:
    osGroup: ""
    osUser: ""
    rke2Version: ""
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
This test will create a cluster if one is not provided, see to configure a node driver OR custom cluster depending on the snapshot test [RKE2 provisioning](../../provisioning/rke2/README.md)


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
RUN_LOCAL=true go test ./validation/snapshot/rke2/... -run <TestName>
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