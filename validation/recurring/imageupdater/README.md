# Image updater

Builds images that are ready for hostbusters testing. Runs from the
`Update OS Images` GitHub workflow or locally.

## How it works

1. **Images** - the list of images to update is the only input (`--base-images`, or the workflow's `base_images`
   input or `generate_all_supported_images` checkbox). Each entry is an image ID, with the SSH user to log in with
   (required) and an optional name suffix, description and `immutable` flag.

2. **Update** – packer launches a VM from the image and uploads `actions/os`. `detect-os.sh` reads
   `/etc/os-release` on the VM and runs the matching script:

   | `ID` | `VERSION_ID` | Script |
   |---|---|---|
   | `ubuntu` | any | `ubuntu/setup-ubuntu.sh` |
   | `ol` | any | `oracle/setup-oracle.sh` |
   | `rhel` | `9.x`, `10.x` | `rhel/setup-rhel<major>.sh` |
   | `sles` | any | `sles/setup-sles16.sh` |
   | `sl-micro` | `6.x` | `sle-micro/setup-sle-micro6-immutable/*.sh` (immutable only) |

   An image with `immutable: true` runs the numbered scripts in the OS's `-immutable` directory instead
   (e.g. `sles/setup-sles16-immutable/01-install-packages.sh`, `02-configure.sh`), one packer step each, with a
   reboot after every step but the last so packages installed by `transactional-update` are applied before the next
   script runs. A missing directory fails the build like a missing script does. Scripts must take their inputs from the
   `IMAGE_*` environment variables, and scripts are uploaded to `/var/tmp` so they survive the reboots.

   Each immutable base builds **two** images, one per distro, because the `rke2-selinux` and `k3s-selinux` packages
   can't be installed together and installing either needs a reboot that cluster setup can't do. The distro is passed
   to the scripts as `IMAGE_SELINUX` (`rke2` or `k3s`) and appended, after `immutable`, to the image's suffix, e.g.
   `[Hostbusters] SLES 16.1 immutable rke2 - k3x` and `[Hostbusters] SLES 16.1 immutable k3s - k3x`.

   An unsupported OS fails during the build, after the VM has launched. both arm and x86_64 are supported and the automation automatically handles swapping between them for image building. 
3. **Name** – once the script has run, `detect-os.sh` prints the OS release as it is after the update
   (`IMAGE_OS_RELEASE=Ubuntu 26.04`, the full `VERSION_ID`). The image is built under a temporary name, then copied
   as `<--name-prefix> <OS> <full version> [<suffix>] - <3 random characters, the same for every image in a run>` (e.g. `[Hostbusters] Ubuntu 26.04 - k3x`, or `[Hostbusters] Ubuntu 26.04 arm64 - k3x` with the suffix `arm64`). The suffix is the image's own `suffix` from `--base-images`, else `--name-suffix`, else none.

## Run locally

Requires `packer` and a cattle config file (`--config`, or `$CATTLE_TEST_CONFIG`) with the provider credentials the
provisioning tests already use, e.g. for AWS (static keys only, session tokens are not supported):

```yaml
awsCredentials:
  accessKey: ...
  secretKey: ...
  defaultRegion: ...
```

From the repository root:

```sh
export IMAGE_USERNAME=... IMAGE_PASSWORD=... IMAGE_SSH_PUBLIC_KEY="ssh-ed25519 ..."
# per OS: IMAGE_RHSM_ORG, IMAGE_RHSM_ACTIVATION_KEY (rhel) / IMAGE_SLES_REGISTRATION_CODE (sles) / IMAGE_SLE_MICRO_REGISTRATION_CODE (sle micro) / IMAGE_SLES_EMAIL (both)

go run ./validation/recurring/imageupdater --base-images '[{"id":"ami-0123","ssh_user":"ubuntu"},{"id":"ami-0456","ssh_user":"ec2-user"}]'
```

Flags: `--provider` (aws), `--config` (default `$CATTLE_TEST_CONFIG`), `--base-images` (required; YAML or JSON list of `{id, ssh_user, suffix, description, immutable, instance_type}`; `id` and `ssh_user` are required, the rest are optional, `immutable` defaults to false and `instance_type` overrides the build VM's instance type (default `t3a.medium`, or `t4g.medium` for arm64)),
`--name-prefix`, `--name-suffix`, `--description`, `--parallel` (images built at the same time, 1 to 5, default 1), `--scripts-dir` (default `actions/os`).
Secrets are passed to packer via `PKR_VAR_*` environment variables, never on the command line.
The RHEL and SLES variables are passed whenever set; the script on the VM checks the ones it needs.
Values must not contain single quotes or newlines.

## Adding a provider

The updater uses the provisioning `Provider` from `actions/provisioning/providers.go`. For a new provider, set its
`ImagePackerConfigFunc` and `RenameImageFunc` in `CreateProvider`
(AWS's live in `actions/images/aws.go`, with its packer template `aws.pkr.hcl` beside it). Credentials come
from the provider's existing `LoadCredentialConfigFunc`, so nothing else needs to change.

## Updating all supported images from the workflow

Check `generate_all_supported_images` to use the `HB_AWS_SUPPORTED_OS_BASES` Secrets Manager secret instead of
typing `base_images`. The secret's value (in the same `{"value": ...}` form as the other
`HB_*` secrets) is a YAML list of the base images and their SSH users:

```yaml
- id: ami-0123456789abcdef0
  ssh_user: ubuntu
- id: ami-0fedcba9876543210
  ssh_user: ec2-user
  suffix: arm64 # optional
  description: Ubuntu base for arm64 # optional
- id: ami-0aaaabbbbccccdddd
  ssh_user: ec2-user
  instance_type: t3a.large # optional, overrides the default build instance type
  immutable: true # optional, runs the OS's immutable setup scripts with reboots between them
```

## Run summary

At the end of a run the CLI prints a `Succeeded (n):` and a `Failed (n):` list, one OS per line (e.g. `- RHEL 9.8 arm64`),
and under GitHub Actions it adds the same lists to the run's summary page, followed by a table of the created images
(new AMI, name, OS, base AMI). Succeeded images are named by the OS and version detected on the VM. A failed image is
named by its own `description` (up to the first ` - `), else its AMI name, else its ID, since its OS may never have
been detected. The errors are only in the log (`FAILED ...`).

## Parallel builds

`--parallel N` (1 to 5) builds up to N images at the same time (the workflow's `parallel` input is a choice of 1 to 5, default 4). Each build
launches its own VM, so N is limited by your vCPU quota (2 vCPUs per build), AWS's limit on concurrent snapshot copies
(20 per destination region by default) and API throttling. `packer init` runs once per run. A failed image doesn't
stop the others, and the summary table keeps the order of the images.

## Logging

By default packer's output is captured and printed in full only if a build fails, headed with the base image's ID, so
a successful image produces just the `updating ...` and `created image ...` lines. Pass `--verbose` to stream the
output live, with every line prefixed by the base image's ID.
