#!/usr/bin/env bash
# Converts a local raw disk image into an AMI. Run with --help for usage and requirements.
set -euo pipefail

file=""
name=""
arch="x86_64"
boot_mode="uefi"
root_device="/dev/xvda"
volume_type="gp3"
volume_size=""
description=""
imds=false
keep_snapshot=false
tmpdir=""

usage() {
  cat >&2 <<EOF
Usage: $(basename "$0") --file <image.raw> --name <ami-name> [options]

Converts a local .raw disk image into an AMI without S3 or the vmimport role:
  1. coldsnap uploads the file to an EBS snapshot through the EBS direct APIs
  2. aws ec2 register-image builds an AMI with that snapshot as its root volume
Prints the new AMI ID on stdout; everything else goes to stderr.

Requirements:
  - aws CLI v2 and coldsnap (https://github.com/awslabs/coldsnap) in PATH
  - xz, gzip or zstd in PATH if --file is compressed
  - AWS credentials from the usual places (env vars, ~/.aws, AWS_PROFILE) or the credential options below
  - permissions to create and delete EBS snapshots and register AMIs (ebs:StartSnapshot, ebs:PutSnapshotBlock,
    ebs:CompleteSnapshot, ec2:RegisterImage, ec2:CreateTags, ec2:DeleteSnapshot, ec2:DescribeSnapshots,
    ec2:DescribeImages), otherwise the upload or the registration fails
  - free disk space for the full uncompressed image if --file is compressed
  - an image that already boots on EC2: ENA + NVMe drivers, cloud-init, and a bootloader matching --boot-mode

Required:
  --file PATH          local raw disk image; a .raw.xz (or .raw.gz / .raw.zst) is decompressed automatically
                       into a temp dir first (the original is left untouched)
  --name NAME          AMI name (3-128 chars, must be unique in the region)

Options:
  --profile NAME       AWS CLI profile to use (sets AWS_PROFILE)
  --access-key-id ID   AWS access key ID (sets AWS_ACCESS_KEY_ID)
  --secret-access-key KEY
                       AWS secret access key (sets AWS_SECRET_ACCESS_KEY). Visible in shell history and
                       process lists: prefer exporting AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY instead,
                       or pass --secret-access-key - to be prompted without echo
  --session-token TOKEN
                       session token for temporary credentials (sets AWS_SESSION_TOKEN)
  --region REGION      AWS region (default: \$AWS_REGION, \$AWS_DEFAULT_REGION or the CLI config)
  --arch ARCH          x86_64 or arm64 (default: x86_64)
  --boot-mode MODE     uefi, uefi-preferred or legacy-bios (default: uefi)
  --root-device NAME   root device name (default: /dev/xvda; use /dev/sda1 if your image expects it)
  --volume-type TYPE   gp3, gp2, ... (default: gp3)
  --volume-size GIB    root volume size in GiB (default: the image size rounded up)
  --description TEXT   description for the snapshot and the AMI
  --imds-support       require IMDSv2 on instances launched from the AMI
  --keep-snapshot-on-failure
                       do not delete the snapshot if register-image fails
  -h, --help
EOF
  exit 2
}

# Parses the command line into the variables declared above.
parse_args() {
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --file) file="${2:?}"; shift 2 ;;
      --name) name="${2:?}"; shift 2 ;;
      --profile) export AWS_PROFILE="${2:?}"; shift 2 ;;
      --access-key-id) export AWS_ACCESS_KEY_ID="${2:?}"; shift 2 ;;
      --secret-access-key)
        if [[ "${2:?}" == "-" ]]; then
          read -r -s -p "AWS secret access key: " AWS_SECRET_ACCESS_KEY; echo >&2
        else
          AWS_SECRET_ACCESS_KEY="$2"
        fi
        export AWS_SECRET_ACCESS_KEY; shift 2 ;;
      --session-token) export AWS_SESSION_TOKEN="${2:?}"; shift 2 ;;
      --region) export AWS_REGION="${2:?}"; export AWS_DEFAULT_REGION="$AWS_REGION"; shift 2 ;;
      --arch) arch="${2:?}"; shift 2 ;;
      --boot-mode) boot_mode="${2:?}"; shift 2 ;;
      --root-device) root_device="${2:?}"; shift 2 ;;
      --volume-type) volume_type="${2:?}"; shift 2 ;;
      --volume-size) volume_size="${2:?}"; shift 2 ;;
      --description) description="${2:?}"; shift 2 ;;
      --imds-support) imds=true; shift ;;
      --keep-snapshot-on-failure) keep_snapshot=true; shift ;;
      -h|--help) usage ;;
      *) echo "unknown argument: $1" >&2; usage ;;
    esac
  done
}

# Exits with an error if the arguments, the credentials or the required tools are not usable.
validate_args() {
  [[ -n "$file" && -n "$name" ]] || usage
  [[ -f "$file" ]] || { echo "file not found: $file" >&2; exit 1; }
  case "$arch" in x86_64|arm64) ;; *) echo "--arch must be x86_64 or arm64" >&2; exit 1 ;; esac
  case "$boot_mode" in uefi|uefi-preferred|legacy-bios) ;; *) echo "invalid --boot-mode: $boot_mode" >&2; exit 1 ;; esac
  for tool in aws coldsnap; do
    command -v "$tool" >/dev/null || { echo "$tool not found in PATH" >&2; exit 1; }
  done
  if [[ -n "${AWS_ACCESS_KEY_ID:-}" && -z "${AWS_SECRET_ACCESS_KEY:-}" ]]; then
    echo "--access-key-id needs --secret-access-key (or AWS_SECRET_ACCESS_KEY)" >&2
    exit 1
  fi
}

# Blocks until the given snapshot or image is ready: wait_for <snapshot|image> <id>
wait_for() {
  local kind="$1" id="$2"
  echo "Waiting for $kind $id to become available..." >&2
  case "$kind" in
    snapshot) aws ec2 wait snapshot-completed --snapshot-ids "$id" ;;
    image)    aws ec2 wait image-available --image-ids "$id" ;;
    *)        echo "wait_for: unknown kind: $kind" >&2; exit 1 ;;
  esac
}

parse_args "$@"
validate_args

# Decompress compressed input into a temp dir, keeping the original. Cleaned up on exit.
trap '[[ -n "$tmpdir" ]] && rm -rf "$tmpdir"' EXIT
case "$file" in
  *.xz)  decompress=(xz -dc) ;;
  *.gz)  decompress=(gzip -dc) ;;
  *.zst) decompress=(zstd -dc) ;;
  *)     decompress=() ;;
esac
if (( ${#decompress[@]} )); then
  command -v "${decompress[0]}" >/dev/null || { echo "${decompress[0]} not found in PATH" >&2; exit 1; }
  tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/raw-to-ami.XXXXXX")
  raw_file="$tmpdir/$(basename "${file%.*}")"
  echo "Decompressing $file to $raw_file (needs free disk space for the full raw image)..." >&2
  "${decompress[@]}" "$file" > "$raw_file"
  file="$raw_file"
fi

# The raw file may be a sparse image, so use the apparent size, not the blocks used.
if stat -f %z "$file" >/dev/null 2>&1; then bytes=$(stat -f %z "$file"); else bytes=$(stat -c %s "$file"); fi
min_gib=$(( (bytes + 1073741823) / 1073741824 ))
volume_size="${volume_size:-$min_gib}"
if (( volume_size < min_gib )); then
  echo "--volume-size ${volume_size} GiB is smaller than the image (${min_gib} GiB)" >&2
  exit 1
fi

description="${description:-$name}"

echo "Checking credentials..." >&2
aws sts get-caller-identity --query Arn --output text >&2

echo "Uploading $file (${min_gib} GiB) to an EBS snapshot..." >&2
snapshot_id=$(coldsnap upload --wait --description "$description" "$file")
snapshot_id=$(tr -d '[:space:]' <<<"$snapshot_id")
[[ "$snapshot_id" == snap-* ]] || { echo "unexpected coldsnap output: $snapshot_id" >&2; exit 1; }
echo "Snapshot: $snapshot_id" >&2

wait_for snapshot "$snapshot_id"

cleanup() {
  if [[ "$keep_snapshot" == false ]]; then
    echo "Deleting snapshot $snapshot_id" >&2
    aws ec2 delete-snapshot --snapshot-id "$snapshot_id" || true
  else
    echo "Leaving snapshot $snapshot_id in place" >&2
  fi
}

mapping="DeviceName=${root_device},Ebs={SnapshotId=${snapshot_id},VolumeSize=${volume_size},VolumeType=${volume_type},DeleteOnTermination=true}"

args=(
  ec2 register-image
  --name "$name"
  --description "$description"
  --architecture "$arch"
  --root-device-name "$root_device"
  --virtualization-type hvm
  --ena-support
  --boot-mode "$boot_mode"
  --block-device-mappings "$mapping"
  --query ImageId --output text
)
[[ "$imds" == true ]] && args+=(--imds-support v2.0)

if ! ami_id=$(aws "${args[@]}"); then
  echo "register-image failed" >&2
  cleanup
  exit 1
fi

aws ec2 create-tags --resources "$ami_id" "$snapshot_id" --tags "Key=Name,Value=${name}"

wait_for image "$ami_id"

echo "$ami_id"
