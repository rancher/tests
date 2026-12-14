# AWS Resource Cleanup (Cloud Custodian Replacement)

This project is an AWS CLI/Bash migration of `scripts/custodian/aws.yaml`. It discovers, evaluates, and cleans up eligible AWS resources across enabled AWS regions using GitHub Actions and GitHub OIDC authentication.

## Files

- `.github/workflows/aws-resource-cleanup.yaml` — scheduled/manual GitHub Actions workflow. Discovers enabled regions, skips configured SCP-restricted regions, and runs regional cleanup jobs in parallel using independent OIDC sessions.
- `.github/scripts/aws/cleanup.sh` — AWS resource discovery, eligibility checks, dry-run reporting, and cleanup operations.

## Required Repository Configuration

1. **Secret `IAM_ROLE`** — IAM role ARN assumed by GitHub Actions through OIDC. The role must trust this repository's GitHub Actions OIDC identity.
2. **IAM permissions** — the role must have the AWS API permissions required for resource discovery, tagging, dependency checks, and cleanup. Permissions should be reviewed against the operations enabled in the script.
3. **GitHub Actions OIDC** — the repository must be authorized by the IAM role's trust policy.

The workflow discovers enabled AWS regions automatically. Regions configured as SCP-restricted are skipped rather than causing the entire cleanup run to fail.

## Workflow Behavior

- Runs daily on a scheduled basis and supports manual execution.
- Uses GitHub Actions matrix jobs to process regions independently and in parallel.
- Each regional job obtains its own fresh AWS OIDC session.
- Uses a per-region job timeout to prevent an individual cleanup run from running indefinitely.
- Continues processing other regions if one regional job fails.
- Writes regional execution results to the GitHub Actions job summary.
- Logs the runner's UTC clock to help diagnose AWS request timestamp errors.

The scheduled workflow runs at `09:17 UTC` daily (02:17 Arizona time).

## Safety Defaults

**Destructive operations are disabled by default.**

- `DRY_RUN=true` is hardcoded in the workflow's cleanup job. The current workflow does not use a repository variable to enable deletion.
- Review dry-run output and candidate resources before enabling destructive actions.
- To enable actual cleanup, the workflow's `DRY_RUN` setting must be deliberately changed to `false`.
- The script also defaults to dry-run if `DRY_RUN` is not supplied.
- Resource-specific age thresholds and dependency checks are applied before cleanup.
- Resources are rechecked before destructive operations where supported.

### Resource Protection Tags

A resource is protected when both conditions are met:

- A `DoNotDelete` tag with the value `true` is present. The tag key and value are compared case-insensitively.
- An `Owner` tag has a non-empty value. The `Owner` tag key remains case-sensitive.

Examples of accepted protection tags:

- `DoNotDelete=true`
- `DoNotDelete=True`
- `donotdelete=TRUE`
- `DONOTDELETE=True`

The `Owner` tag is still required. A `DoNotDelete` tag by itself does not protect a resource.

### Resource-Specific Safeguards

- **EC2 instances:** Protected instances are excluded from cleanup. Their protection is also considered when evaluating associated load balancers.
- **Load balancers:** ELBv2 and Classic load balancers are retained when they have registered targets or attached instances. Load balancers associated with protected EC2 instances are also preserved.
- **Target groups:** Target groups are evaluated for active target registrations before cleanup.
- **EBS snapshots:** Retain the 14-day minimum age and exclude snapshots associated with AMIs, AWS Backup, or Data Lifecycle Manager (DLM).
- **RDS:** Standalone instances and clusters are evaluated separately. Cluster members are handled before their parent clusters.
- **EKS:** EKS clusters are eligible for cleanup, but managed nodegroups remain unmanaged, matching the original policy's disclaimer.
- **NAT gateways:** Only considered idle when CloudWatch returns datapoints and the seven-day sum of outbound bytes is zero. Missing metrics fail safe and do not qualify a gateway for deletion.
- **Private Certificate Authorities (ACM PCA):** Only eligible subordinate CAs are considered. Root and multi-Region CAs are excluded. CAs must be at least 90 days old, unprotected, and have no unexpired, non-revoked issued certificates. Service-affiliated CAs must also have no service associations. Active CAs are disabled and rechecked before deletion. Deletion uses a 30-day recovery window.
- **Key pairs:** Deletion remains disabled. The S3 allowlist download and prefix parsing are intentionally commented out. Do not enable key-pair deletion until the bucket and object are populated and reviewed. Key pairs are considered in use if referenced by any EC2 instance that is not terminated or shutting down, including stopped instances.
- **Security groups:** Cleanup remains disabled pending additional dependency safeguards.

### Private CA Deletion Notes

Private CA deletion is different from simply disabling a CA:

- Disabling a CA does not stop its recurring charges.
- Deleting a CA places it into a recoverable deletion state.
- The script uses a 30-day recovery window.
- A CA that is restored during that window can resume incurring charges.
- If a safety recheck fails after an active CA is disabled, the script leaves it disabled for review rather than proceeding with deletion.

The script cannot reliably discover every external trust-store or application dependency. Root CAs are therefore excluded from automatic cleanup.

## Resource Cleanup Coverage

The script currently includes:

- EC2 instances
- ELBv2 load balancers
- Classic Elastic Load Balancers
- Elastic Load Balancing target groups
- Elastic IP addresses
- EBS volumes
- EBS snapshots
- RDS instances
- RDS clusters
- EKS clusters
- AWS Private Certificate Authorities (ACM PCA)
- NAT gateways

Key-pair deletion and security-group cleanup are intentionally disabled.

## Error Handling

- Transient AWS `RequestExpired` errors are retried, with a diagnostic if retries are exhausted.
- `ExpiredToken` errors are reported separately because expired temporary credentials require a fresh authentication session.
- Resources that disappear during discovery or dependency checks are skipped where the script explicitly handles those race conditions.
- Genuine AWS API errors remain visible and can fail the affected regional job.
- Regions that are restricted by configured SCP exclusions are skipped during region discovery.

## Rollout and Validation

This remains a migration baseline and should be validated before production deletion is enabled.

Recommended rollout:

1. Run the workflow in dry-run mode.
2. Review the GitHub Actions summaries and logs for each region.
3. Compare cleanup candidates with the original Cloud Custodian policy.
4. Validate resource dependencies and protection tags in a non-production account.
5. Confirm IAM permissions and SCP restrictions.
6. Review the Private CA candidates carefully, especially for external trust dependencies.
7. Enable destructive actions only after the candidate lists and safeguards have been validated.

## Runtime Requirements

The script requires:

- AWS CLI v2
- `jq`
- GitHub Actions OIDC authentication
- An IAM role with the required AWS API permissions

Both AWS CLI v2 and `jq` are available on the `ubuntu-latest` GitHub-hosted runner.