#!/usr/bin/env bash
# AWS CLI-only replacement foundation for scripts/custodian/aws.yaml.
# Requires AWS CLI v2 and jq.
# All destructive actions are gated by DRY_RUN=false.
set -Eeuo pipefail

: "${AWS_REGION:?AWS_REGION must be set}"
: "${DRY_RUN:=true}"
: "${GRACE_DAYS:=3}"
: "${CLEANUP_TAG:=CleanupScheduledAt}"
: "${ENABLE_KEYPAIR_DELETION:=false}"

sanitize_message() {
  sed -E \
    -e 's/(RDS cluster member instance|RDS cluster member|EC2 instance|EC2 key pair|ELBv2 load balancer|Classic ELB|load balancer|target group|Elastic IP|EBS volume|EBS snapshot|snapshot|RDS instance|RDS cluster|EKS cluster|NAT gateway|Private CA)[[:space:]]+[^[:space:];,]+/\1 (redacted)/g' \
    -e 's/arn:aws:[^[:space:];,]+/(AWS ARN redacted)/g' \
    -e 's/(i-|vol-|snap-|nat-|eipalloc-|eipassoc-|eni-|sg-|subnet-|vpc-|ami-|lt-|tg-|lb-)[a-zA-Z0-9-]+/(AWS resource ID redacted)/g' \
    -e 's/[0-9]{12}/(AWS account ID redacted)/g'
}

log() {
  local message
  message=$(sanitize_message <<< "$*")
  printf '[%s] %s\n' "$(date -u +%FT%TZ)" "$message"
}

summary() {
  local message
  message=$(sanitize_message <<< "$*")
  printf '%s\n' "$message" >> "$SUMMARY_FILE"
}

trap 'rc=$?; log "ERROR: command failed (exit ${rc}) at line ${LINENO}"; exit "$rc"' ERR

[[ "$DRY_RUN" == "true" || "$DRY_RUN" == "false" ]] || {
  log "ERROR: DRY_RUN must be true or false"
  exit 2
}

[[ "$ENABLE_KEYPAIR_DELETION" == "true" || "$ENABLE_KEYPAIR_DELETION" == "false" ]] || {
  log "ERROR: ENABLE_KEYPAIR_DELETION must be true or false"
  exit 2
}

[[ "$GRACE_DAYS" =~ ^[0-9]+$ ]] || {
  log "ERROR: GRACE_DAYS must be a non-negative integer"
  exit 2
}

command -v aws >/dev/null 2>&1 || {
  log "ERROR: AWS CLI is not installed"
  exit 2
}

command -v jq >/dev/null 2>&1 || {
  log "ERROR: jq is not installed"
  exit 2
}

NOW_EPOCH=$(date -u +%s)
GRACE_SECONDS=$((GRACE_DAYS * 86400))
SUMMARY_FILE=${GITHUB_STEP_SUMMARY:-/dev/null}

protected_instance_ids=()

awsr() {
  local err_file rc attempt=1 max_attempts=4

  err_file=$(mktemp) || {
    log "ERROR: unable to create temporary file for AWS error handling"
    return 1
  }

  while true; do
    : > "$err_file"

    if aws --region "$AWS_REGION" "$@" 2>"$err_file"; then
      rc=0
    else
      rc=$?
    fi

    if [[ "$rc" -eq 0 ]]; then
      if [[ -s "$err_file" ]]; then
        sanitize_message < "$err_file" >&2
      fi
      rm -f "$err_file"
      return 0
    fi

    if grep -q 'RequestExpired' "$err_file" && (( attempt < max_attempts )); then
      log "WARN: AWS returned RequestExpired; retrying request (${attempt}/${max_attempts})"
      sleep $((attempt * 2))
      attempt=$((attempt + 1))
      continue
    fi

    if grep -q 'RequestExpired' "$err_file"; then
      log "ERROR: AWS continued returning RequestExpired after ${max_attempts} attempts; check the GitHub Actions runner UTC clock and time synchronization"
    elif grep -q 'ExpiredToken' "$err_file"; then
      log "ERROR: AWS temporary credentials expired during this regional cleanup. The workflow obtains fresh OIDC credentials per region; if this repeats, this region's job may be running longer than the IAM role session duration."
    fi

    if [[ -s "$err_file" ]]; then
      sanitize_message < "$err_file" >&2
    fi
    rm -f "$err_file"
    return "$rc"
  done
}

describe_elbv2_lb_tags() {
  local arn=$1
  local err_file rc output

  err_file=$(mktemp) || {
    log "ERROR: unable to create temporary file for ELBv2 tag lookup"
    return 1
  }

  if output=$(aws --region "$AWS_REGION" elbv2 describe-tags \
    --resource-arns "$arn" \
    --output json \
    2>"$err_file"); then

    rm -f "$err_file"
    printf '%s\n' "$output"
    return 0
  else
    rc=$?

    if grep -q 'LoadBalancerNotFound' "$err_file"; then
      rm -f "$err_file"
      return 10
    fi

    sanitize_message < "$err_file" >&2
    rm -f "$err_file"
    return "$rc"
  fi
}

describe_elbv2_target_group_tags() {
  local arn=$1
  local err_file rc output

  err_file=$(mktemp) || {
    log "ERROR: unable to create temporary file for target-group tag lookup"
    return 1
  }

  if output=$(aws --region "$AWS_REGION" elbv2 describe-tags \
    --resource-arns "$arn" \
    --output json \
    2>"$err_file"); then

    rm -f "$err_file"
    printf '%s\n' "$output"
    return 0
  else
    rc=$?

    if grep -q 'TargetGroupNotFound' "$err_file"; then
      rm -f "$err_file"
      return 10
    fi

    sanitize_message < "$err_file" >&2
    rm -f "$err_file"
    return "$rc"
  fi
}

describe_elbv2_target_group_health() {
  local arn=$1
  local err_file rc output

  err_file=$(mktemp) || {
    log "ERROR: unable to create temporary file for target-group health lookup"
    return 1
  }

  if output=$(aws --region "$AWS_REGION" elbv2 describe-target-health \
    --target-group-arn "$arn" \
    --output json \
    2>"$err_file"); then

    rm -f "$err_file"
    printf '%s\n' "$output"
    return 0
  else
    rc=$?

    if grep -q 'TargetGroupNotFound' "$err_file"; then
      rm -f "$err_file"
      return 10
    fi

    sanitize_message < "$err_file" >&2
    rm -f "$err_file"
    return "$rc"
  fi
}

act() {
  local description=$1
  shift

  if [[ "$DRY_RUN" == "true" ]]; then
    log "DRY-RUN: ${description}"
    summary "- DRY-RUN: ${description}"
  else
    log "ACTION: ${description}"
    "$@"
    summary "- ACTION: ${description}"
  fi
}

get_tag_value() {
  local tags_json=$1
  local key=$2

  jq -r --arg k "$key" \
    '[.[]? | select(.Key == $k) | .Value][0] // empty' \
    <<< "$tags_json"
}

# Protection requires BOTH:
#   DoNotDelete=true (tag key and value are case-insensitive)
#   Owner=<non-empty value>

has_protection_tag() {
  local tags_json=$1
  local owner

  owner=$(get_tag_value "$tags_json" Owner)

  [[ -n "$owner" ]] || return 1

  jq -e '
    any(.[]?;
      ((.Key | tostring | ascii_downcase) == "donotdelete") and
      ((.Value | tostring | ascii_downcase) == "true")
    )
  ' <<< "$tags_json" >/dev/null
}

has_protected_instance_target() {
  local target_health_json=$1
  local protected_id

  for protected_id in "${protected_instance_ids[@]}"; do
    if jq -e --arg id "$protected_id" \
      '[.TargetHealthDescriptions[]? | select(.Target.Id == $id)] | length > 0' \
      <<< "$target_health_json" >/dev/null; then
      return 0
    fi
  done

  return 1
}

has_protected_classic_elb_instance() {
  local classic_lb_json=$1
  local protected_id

  for protected_id in "${protected_instance_ids[@]}"; do
    if jq -e --arg id "$protected_id" \
      '[.Instances[]? | select(.InstanceId == $id)] | length > 0' \
      <<< "$classic_lb_json" >/dev/null; then
      return 0
    fi
  done

  return 1
}

is_old_enough() {
  local resource=$1
  local timestamp=$2
  local minimum_days=${3:-$GRACE_DAYS}
  local created_epoch age_seconds required_seconds

  if [[ -z "$timestamp" || "$timestamp" == "null" ]]; then
    log "SKIP: ${resource} has no usable creation timestamp"
    return 1
  fi

  created_epoch=$(date -u -d "$timestamp" +%s 2>/dev/null) || {
    log "SKIP: ${resource} has invalid creation timestamp"
    return 1
  }

  age_seconds=$((NOW_EPOCH - created_epoch))
  required_seconds=$((minimum_days * 86400))

  if (( age_seconds < required_seconds )); then
    log "KEEP: ${resource} is younger than ${minimum_days} days"
    return 1
  fi

  log "ELIGIBLE: ${resource} is at least ${minimum_days} days old"
  return 0
}

schedule_or_expire() {
  local resource=$1
  local description=$2
  local tags_json=$3
  shift 3

  local scheduled scheduled_epoch elapsed stamp

  scheduled=$(get_tag_value "$tags_json" "$CLEANUP_TAG")

  if [[ -z "$scheduled" ]]; then
    stamp=$(date -u +%Y-%m-%dT%H:%M:%SZ)

    act "Schedule ${resource} ${description} at ${stamp}" \
      "$@" --tags "Key=${CLEANUP_TAG},Value=${stamp}"

    return 1
  fi

  scheduled_epoch=$(date -u -d "$scheduled" +%s 2>/dev/null || true)

  if [[ -z "$scheduled_epoch" ]]; then
    log "WARN: ${resource} ${description} has invalid ${CLEANUP_TAG}; resetting grace period"
    stamp=$(date -u +%Y-%m-%dT%H:%M:%SZ)

    act "Reset invalid cleanup timestamp for ${resource} ${description}" \
      "$@" --tags "Key=${CLEANUP_TAG},Value=${stamp}"

    return 1
  fi

  elapsed=$((NOW_EPOCH - scheduled_epoch))

  if (( elapsed < GRACE_SECONDS )); then
    log "KEEP: ${resource} ${description}; $(( (GRACE_SECONDS - elapsed) / 3600 )) hours remain"
    return 1
  fi

  log "ELIGIBLE: ${resource} ${description} completed its fallback grace period"
  return 0
}

remove_cleanup_tag_ec2() {
  local resource_id=$1

  act "Remove cleanup scheduling tag from protected EC2 instance ${resource_id}" \
    awsr ec2 delete-tags \
    --resources "$resource_id" \
    --tags "Key=${CLEANUP_TAG}"
}

summary "### AWS cleanup: ${AWS_REGION}"
log "Starting AWS cleanup in ${AWS_REGION}"
log "Runner UTC clock: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
log "DRY_RUN=${DRY_RUN}; GRACE_DAYS=${GRACE_DAYS}"
log "Protection requires DoNotDelete=true AND a non-empty Owner tag"

# -----------------------------------------------------------------------------
# EC2 INSTANCES
# -----------------------------------------------------------------------------

log "Scanning EC2 instances"

instance_scan_json=$(awsr ec2 describe-instances \
  --filters Name=instance-state-name,Values=pending,running,stopping,stopped \
  --output json)

instance_rows=$(jq -c '.Reservations[].Instances[]' <<< "$instance_scan_json")

while IFS= read -r row; do
  [[ -n "$row" ]] || continue

  id=$(jq -r '.InstanceId' <<< "$row")
  state=$(jq -r '.State.Name' <<< "$row")
  tags=$(jq -c '.Tags // []' <<< "$row")
  launch_time=$(jq -r '.LaunchTime // empty' <<< "$row")

  if has_protection_tag "$tags"; then
    protected_instance_ids+=("$id")

    [[ -n "$(get_tag_value "$tags" "$CLEANUP_TAG")" ]] && remove_cleanup_tag_ec2 "$id"

    log "PROTECTED: EC2 instance $id; recorded for load-balancer dependency checks"
    continue
  fi

  if [[ "$(jq -r '.DisableApiTermination // false' <<< "$row")" == "true" ||
        "$(jq -r '.DisableApiStop // false' <<< "$row")" == "true" ]]; then
    log "SKIP: EC2 instance $id has API termination/stop protection enabled"
    continue
  fi

  if ! is_old_enough "EC2 instance $id" "$launch_time"; then
    continue
  fi

  fresh=$(awsr ec2 describe-instances --instance-ids "$id" --output json)
  fresh_row=$(jq -c '.Reservations[].Instances[]?' <<< "$fresh" | head -n1)

  [[ -n "$fresh_row" ]] || continue

  fresh_state=$(jq -r '.State.Name' <<< "$fresh_row")
  fresh_tags=$(jq -c '.Tags // []' <<< "$fresh_row")
  fresh_launch_time=$(jq -r '.LaunchTime // empty' <<< "$fresh_row")

  [[ "$fresh_state" == "terminated" || "$fresh_state" == "shutting-down" ]] && continue

  if has_protection_tag "$fresh_tags"; then
    protected_instance_ids+=("$id")
    log "CANCEL: EC2 instance $id became protected; recorded for load-balancer dependency checks"
    continue
  fi

  if [[ "$(jq -r '.DisableApiTermination // false' <<< "$fresh_row")" == "true" ||
        "$(jq -r '.DisableApiStop // false' <<< "$fresh_row")" == "true" ]]; then
    log "CANCEL: EC2 instance $id now has API protection enabled"
    continue
  fi

  if ! is_old_enough "EC2 instance $id final check" "$fresh_launch_time"; then
    continue
  fi

  act "Terminate EC2 instance $id" \
    awsr ec2 terminate-instances --instance-ids "$id"

done <<< "$instance_rows"

log "Protected EC2 instances recorded for load-balancer checks: ${#protected_instance_ids[@]}"

# -----------------------------------------------------------------------------
# EC2 KEY PAIRS — TEMPORARILY DISABLED
#
# Key-pair deletion remains disabled until S3 allowlist integration is ready.
# No key-pair discovery, tagging, scheduling, or deletion occurs here.
#
# Before enabling:
#   - Implement and validate S3 allowlist integration.
#   - Confirm approved prefixes are correctly protected.
#   - Validate key-pair usage safeguards.
# -----------------------------------------------------------------------------

log "SKIPPING EC2 key-pair cleanup (temporarily disabled)"

# APPROVED_PREFIXES_FILE="${RUNNER_TEMP:-/tmp}/approved-keypair-prefixes.txt"
# APPROVED_PREFIXES=()
#
# FUTURE S3 ALLOWLIST INTEGRATION:
# aws s3 cp "s3://${APPROVED_PREFIXES_BUCKET}/${APPROVED_PREFIXES_OBJECT}" "$APPROVED_PREFIXES_FILE"
# mapfile -t APPROVED_PREFIXES < <(grep -Ev '^[[:space:]]*(#|$)' "$APPROVED_PREFIXES_FILE")
#
# log "Scanning EC2 key pairs"
# key_pairs_json=$(awsr ec2 describe-key-pairs --output json)
# key_pair_rows=$(jq -r '.KeyPairs[] | [.KeyName, .KeyPairId] | @tsv' <<< "$key_pairs_json")
#
# while IFS=$'\t' read -r key_name key_id; do
#   [[ -n "$key_name" ]] || continue
#   # Existing key-pair usage and allowlist checks belong here.
# done <<< "$key_pair_rows"

# -----------------------------------------------------------------------------
# ELBV2 LOAD BALANCERS
# -----------------------------------------------------------------------------

log "Scanning ELBv2 load balancers"

elbv2_lbs_json=$(awsr elbv2 describe-load-balancers --output json)
elbv2_lb_rows=$(jq -c '.LoadBalancers[]' <<< "$elbv2_lbs_json")

while IFS= read -r lb; do
  [[ -n "$lb" ]] || continue

  arn=$(jq -r '.LoadBalancerArn' <<< "$lb")
  name=$(jq -r '.LoadBalancerName' <<< "$lb")
  created_time=$(jq -r '.CreatedTime // empty' <<< "$lb")

  if tags_response=$(describe_elbv2_lb_tags "$arn"); then
    tags=$(jq -c '.TagDescriptions[0].Tags // []' <<< "$tags_response")
  else
    rc=$?

    if [[ "$rc" -eq 10 ]]; then
      log "SKIP: ELBv2 load balancer disappeared during tag lookup"
      continue
    fi

    exit "$rc"
  fi

  if has_protection_tag "$tags"; then
    log "PROTECTED: ELBv2 load balancer $name"
    continue
  fi

  if ! is_old_enough "ELBv2 load balancer $name" "$created_time"; then
    continue
  fi

  tg_arns=$(awsr elbv2 describe-target-groups \
    --load-balancer-arn "$arn" --output json |
    jq -r '.TargetGroups[].TargetGroupArn')

  registered=0
  protected_target_found=false

  while IFS= read -r tg; do
    [[ -n "$tg" ]] || continue

    target_health_json=$(awsr elbv2 describe-target-health \
      --target-group-arn "$tg" --output json)

    count=$(jq '[.TargetHealthDescriptions[]?] | length' <<< "$target_health_json")
    registered=$((registered + count))

    if has_protected_instance_target "$target_health_json"; then
      protected_target_found=true
    fi
  done <<< "$tg_arns"

  if [[ "$protected_target_found" == "true" ]]; then
    log "KEEP: ELBv2 load balancer $name references a protected EC2 instance"
    continue
  fi

  if (( registered > 0 )); then
    log "KEEP: ELBv2 load balancer $name has registered targets"
    continue
  fi

  act "Delete empty ELBv2 load balancer $name" \
    awsr elbv2 delete-load-balancer --load-balancer-arn "$arn"

done <<< "$elbv2_lb_rows"

# -----------------------------------------------------------------------------
# CLASSIC ELBS
# -----------------------------------------------------------------------------

log "Scanning Classic ELBs"

classic_lbs_json=$(awsr elb describe-load-balancers --output json)
classic_lb_rows=$(jq -c '.LoadBalancerDescriptions[]' <<< "$classic_lbs_json")

while IFS= read -r lb; do
  [[ -n "$lb" ]] || continue

  name=$(jq -r '.LoadBalancerName' <<< "$lb")
  created_time=$(jq -r '.CreatedTime // empty' <<< "$lb")

  tags=$(awsr elb describe-tags --load-balancer-names "$name" --output json |
    jq -c '.TagDescriptions[0].Tags // []')

  if has_protection_tag "$tags"; then
    log "PROTECTED: Classic ELB $name"
    continue
  fi

  if ! is_old_enough "Classic ELB $name" "$created_time"; then
    continue
  fi

  if has_protected_classic_elb_instance "$lb"; then
    log "KEEP: Classic ELB $name has a protected EC2 instance attached"
    continue
  fi

  attached=$(jq '[.Instances[]?] | length' <<< "$lb")

  if (( attached > 0 )); then
    log "KEEP: Classic ELB $name has attached instances"
    continue
  fi

  act "Delete empty Classic ELB $name" \
    awsr elb delete-load-balancer --load-balancer-name "$name"

done <<< "$classic_lb_rows"

# -----------------------------------------------------------------------------
# TARGET GROUPS
# -----------------------------------------------------------------------------

log "Scanning target groups"

target_groups_json=$(awsr elbv2 describe-target-groups --output json)
target_group_rows=$(jq -c '.TargetGroups[]' <<< "$target_groups_json")

while IFS= read -r tg; do
  [[ -n "$tg" ]] || continue

  arn=$(jq -r '.TargetGroupArn' <<< "$tg")
  name=$(jq -r '.TargetGroupName' <<< "$tg")

  if tags_response=$(describe_elbv2_target_group_tags "$arn"); then
    tags=$(jq -c '.TagDescriptions[0].Tags // []' <<< "$tags_response")
  else
    rc=$?

    if [[ "$rc" -eq 10 ]]; then
      log "SKIP: target group disappeared during tag lookup"
      continue
    fi

    exit "$rc"
  fi

  if has_protection_tag "$tags"; then
    log "PROTECTED: target group $name"
    continue
  fi

  lb_count=$(jq '.LoadBalancerArns | length' <<< "$tg")

  if target_health_response=$(describe_elbv2_target_group_health "$arn"); then
    target_count=$(jq '[.TargetHealthDescriptions[]?] | length' <<< "$target_health_response")
  else
    rc=$?

    if [[ "$rc" -eq 10 ]]; then
      log "SKIP: target group disappeared during target-health lookup"
      continue
    fi

    exit "$rc"
  fi

  if (( lb_count > 0 || target_count > 0 )); then
    log "KEEP: target group $name is attached to a load balancer or has targets"
    continue
  fi

  if schedule_or_expire "target group" "$name" "$tags" \
    awsr elbv2 add-tags --resource-arns "$arn"; then

    act "Delete unused target group $name" \
      awsr elbv2 delete-target-group --target-group-arn "$arn"
  fi

done <<< "$target_group_rows"

# -----------------------------------------------------------------------------
# ELASTIC IPS
# -----------------------------------------------------------------------------

log "Scanning Elastic IPs"

eips_json=$(awsr ec2 describe-addresses --output json)
eip_rows=$(jq -c '.Addresses[]' <<< "$eips_json")

while IFS= read -r eip; do
  [[ -n "$eip" ]] || continue

  alloc=$(jq -r '.AllocationId // empty' <<< "$eip")
  [[ -n "$alloc" ]] || continue

  if [[ -n "$(jq -r '.AssociationId // empty' <<< "$eip")" ]]; then
    log "KEEP: Elastic IP $alloc is associated"
    continue
  fi

  tags=$(jq -c '.Tags // []' <<< "$eip")

  if has_protection_tag "$tags"; then
    log "PROTECTED: Elastic IP $alloc"
    continue
  fi

  if schedule_or_expire "Elastic IP" "$alloc" "$tags" \
    awsr ec2 create-tags --resources "$alloc"; then

    fresh=$(awsr ec2 describe-addresses \
      --allocation-ids "$alloc" --output json |
      jq -c '.Addresses[0] // empty')

    [[ -n "$fresh" ]] || continue

    if [[ -n "$(jq -r '.AssociationId // empty' <<< "$fresh")" ]]; then
      log "CANCEL: Elastic IP $alloc became associated"
      continue
    fi

    fresh_tags=$(jq -c '.Tags // []' <<< "$fresh")

    if has_protection_tag "$fresh_tags"; then
      log "CANCEL: Elastic IP $alloc became protected"
      continue
    fi

    act "Release Elastic IP $alloc" \
      awsr ec2 release-address --allocation-id "$alloc"
  fi

done <<< "$eip_rows"

# -----------------------------------------------------------------------------
# EBS VOLUMES
# -----------------------------------------------------------------------------

log "Scanning unattached EBS volumes"

available_volumes_json=$(awsr ec2 describe-volumes \
  --filters Name=status,Values=available --output json)

available_volume_rows=$(jq -c '.Volumes[]' <<< "$available_volumes_json")

while IFS= read -r vol; do
  [[ -n "$vol" ]] || continue

  id=$(jq -r '.VolumeId' <<< "$vol")
  tags=$(jq -c '.Tags // []' <<< "$vol")
  create_time=$(jq -r '.CreateTime // empty' <<< "$vol")

  if has_protection_tag "$tags"; then
    log "PROTECTED: EBS volume $id"
    continue
  fi

  if ! is_old_enough "EBS volume $id" "$create_time"; then
    continue
  fi

  fresh=$(awsr ec2 describe-volumes --volume-ids "$id" --output json |
    jq -c '.Volumes[0] // empty')

  [[ -n "$fresh" ]] || continue

  if [[ "$(jq -r '.State' <<< "$fresh")" != "available" ]]; then
    log "CANCEL: EBS volume $id is no longer available"
    continue
  fi

  fresh_tags=$(jq -c '.Tags // []' <<< "$fresh")
  fresh_create_time=$(jq -r '.CreateTime // empty' <<< "$fresh")

  if has_protection_tag "$fresh_tags"; then
    log "CANCEL: EBS volume $id became protected"
    continue
  fi

  if ! is_old_enough "EBS volume $id final check" "$fresh_create_time"; then
    continue
  fi

  act "Delete unattached EBS volume $id" \
    awsr ec2 delete-volume --volume-id "$id"

done <<< "$available_volume_rows"

in_use_volumes_json=$(awsr ec2 describe-volumes \
  --filters Name=status,Values=in-use --output json)

while IFS= read -r vol; do
  [[ -n "$vol" ]] || continue
  id=$(jq -r '.VolumeId' <<< "$vol")
  log "KEEP: EBS volume $id is in use"
done < <(jq -c '.Volumes[]' <<< "$in_use_volumes_json")

# -----------------------------------------------------------------------------
# EBS SNAPSHOTS
# Preserve existing 14-day minimum.
# -----------------------------------------------------------------------------

log "Scanning owned EBS snapshots"

snapshots_json=$(awsr ec2 describe-snapshots --owner-ids self --output json)
snapshot_rows=$(jq -c '.Snapshots[]' <<< "$snapshots_json")

while IFS= read -r snap; do
  [[ -n "$snap" ]] || continue

  id=$(jq -r '.SnapshotId' <<< "$snap")
  desc=$(jq -r '.Description // ""' <<< "$snap")
  start_time=$(jq -r '.StartTime // empty' <<< "$snap")
  tags=$(jq -c '.Tags // []' <<< "$snap")

  if [[ "$desc" == *"AWS Backup"* ]]; then
    log "KEEP: snapshot $id appears to be AWS Backup managed"
    continue
  fi

  if has_protection_tag "$tags"; then
    log "PROTECTED: EBS snapshot $id"
    continue
  fi

  if jq -e '[.[]? | select(.Key == "aws:dlm:lifecycle-policy-id")] | length > 0' \
    <<< "$tags" >/dev/null; then
    log "KEEP: snapshot $id is managed by DLM"
    continue
  fi

  if ! is_old_enough "EBS snapshot $id" "$start_time" 14; then
    continue
  fi

  ami_count=$(awsr ec2 describe-images \
    --owners self \
    --filters "Name=block-device-mapping.snapshot-id,Values=$id" \
    --query 'length(Images)' --output text)

  if (( ami_count > 0 )); then
    log "KEEP: snapshot $id is referenced by an AMI"
    continue
  fi

  act "Delete old EBS snapshot $id" \
    awsr ec2 delete-snapshot --snapshot-id "$id"

done <<< "$snapshot_rows"

# -----------------------------------------------------------------------------
# RDS DB INSTANCES
# Standalone instances only. Cluster members are handled in the cluster
# section below so they can be deleted in the correct order.
# -----------------------------------------------------------------------------

log "Scanning standalone RDS DB instances"

rds_instances_json=$(awsr rds describe-db-instances --output json)
rds_instance_rows=$(jq -c '.DBInstances[]' <<< "$rds_instances_json")

while IFS= read -r db; do
  [[ -n "$db" ]] || continue

  id=$(jq -r '.DBInstanceIdentifier' <<< "$db")
  cluster_id=$(jq -r '.DBClusterIdentifier // empty' <<< "$db")

  if [[ -n "$cluster_id" ]]; then
    continue
  fi

  if [[ "$(jq -r '.DeletionProtection' <<< "$db")" == "true" ]]; then
    log "SKIP: standalone RDS instance $id has deletion protection enabled"
    continue
  fi

  create_time=$(jq -r '.InstanceCreateTime // empty' <<< "$db")

  if ! is_old_enough "RDS instance $id" "$create_time"; then
    continue
  fi

  arn=$(jq -r '.DBInstanceArn' <<< "$db")

  tags=$(awsr rds list-tags-for-resource \
    --resource-name "$arn" --output json |
    jq -c '.TagList // []')

  if has_protection_tag "$tags"; then
    log "PROTECTED: standalone RDS instance $id"
    continue
  fi

  fresh=$(awsr rds describe-db-instances \
    --db-instance-identifier "$id" --output json |
    jq -c '.DBInstances[0] // empty')

  [[ -n "$fresh" ]] || continue

  if [[ "$(jq -r '.DeletionProtection' <<< "$fresh")" == "true" ]]; then
    log "CANCEL: RDS instance $id has deletion protection enabled"
    continue
  fi

  fresh_time=$(jq -r '.InstanceCreateTime // empty' <<< "$fresh")
  fresh_arn=$(jq -r '.DBInstanceArn' <<< "$fresh")

  fresh_tags=$(awsr rds list-tags-for-resource \
    --resource-name "$fresh_arn" --output json |
    jq -c '.TagList // []')

  if has_protection_tag "$fresh_tags"; then
    log "CANCEL: RDS instance $id became protected"
    continue
  fi

  if ! is_old_enough "RDS instance $id final check" "$fresh_time"; then
    continue
  fi

  act "Delete standalone RDS instance $id without final snapshot" \
    awsr rds delete-db-instance \
    --db-instance-identifier "$id" \
    --skip-final-snapshot

  if [[ "$DRY_RUN" == "false" ]]; then
    log "Waiting for standalone RDS instance $id to finish deleting"
    awsr rds wait db-instance-deleted --db-instance-identifier "$id"
  fi

done <<< "$rds_instance_rows"

# -----------------------------------------------------------------------------
# RDS CLUSTERS
# -----------------------------------------------------------------------------

log "Scanning RDS clusters"

rds_clusters_json=$(awsr rds describe-db-clusters --output json)
rds_cluster_rows=$(jq -c '.DBClusters[]' <<< "$rds_clusters_json")

while IFS= read -r cluster; do
  [[ -n "$cluster" ]] || continue

  id=$(jq -r '.DBClusterIdentifier' <<< "$cluster")
  create_time=$(jq -r '.ClusterCreateTime // empty' <<< "$cluster")

  if [[ "$(jq -r '.DeletionProtection' <<< "$cluster")" == "true" ]]; then
    log "SKIP: RDS cluster $id has deletion protection enabled"
    continue
  fi

  if ! is_old_enough "RDS cluster $id" "$create_time"; then
    continue
  fi

  arn=$(jq -r '.DBClusterArn' <<< "$cluster")

  cluster_tags=$(awsr rds list-tags-for-resource \
    --resource-name "$arn" --output json |
    jq -c '.TagList // []')

  if has_protection_tag "$cluster_tags"; then
    log "PROTECTED: RDS cluster $id"
    continue
  fi

  member_ids=$(jq -r '.DBClusterMembers[].DBInstanceIdentifier' <<< "$cluster")

  if [[ -z "$member_ids" ]]; then
    log "SKIP: RDS cluster has no reported member instances; review before deletion"
    continue
  fi

  members_eligible=true
  member_count=0

  while IFS= read -r member_id; do
    [[ -n "$member_id" ]] || continue
    member_count=$((member_count + 1))

    member=$(awsr rds describe-db-instances \
      --db-instance-identifier "$member_id" --output json |
      jq -c '.DBInstances[0] // empty')

    if [[ -z "$member" ]]; then
      log "SKIP CLUSTER: cannot retrieve a member instance"
      members_eligible=false
      break
    fi

    if [[ "$(jq -r '.DeletionProtection' <<< "$member")" == "true" ]]; then
      log "SKIP CLUSTER: member instance has deletion protection enabled"
      members_eligible=false
      break
    fi

    member_time=$(jq -r '.InstanceCreateTime // empty' <<< "$member")

    if ! is_old_enough "RDS cluster member" "$member_time"; then
      log "SKIP CLUSTER: member instance is not old enough"
      members_eligible=false
      break
    fi

    member_arn=$(jq -r '.DBInstanceArn' <<< "$member")

    member_tags=$(awsr rds list-tags-for-resource \
      --resource-name "$member_arn" --output json |
      jq -c '.TagList // []')

    if has_protection_tag "$member_tags"; then
      log "SKIP CLUSTER: member instance is protected"
      members_eligible=false
      break
    fi

  done <<< "$member_ids"

  if [[ "$members_eligible" != "true" || "$member_count" -eq 0 ]]; then
    log "KEEP: RDS cluster because not all members are eligible"
    continue
  fi

  fresh_cluster=$(awsr rds describe-db-clusters \
    --db-cluster-identifier "$id" --output json |
    jq -c '.DBClusters[0] // empty')

  [[ -n "$fresh_cluster" ]] || continue

  if [[ "$(jq -r '.DeletionProtection' <<< "$fresh_cluster")" == "true" ]]; then
    log "CANCEL: RDS cluster now has deletion protection enabled"
    continue
  fi

  fresh_cluster_time=$(jq -r '.ClusterCreateTime // empty' <<< "$fresh_cluster")

  if ! is_old_enough "RDS cluster final check" "$fresh_cluster_time"; then
    continue
  fi

  fresh_cluster_arn=$(jq -r '.DBClusterArn' <<< "$fresh_cluster")

  fresh_cluster_tags=$(awsr rds list-tags-for-resource \
    --resource-name "$fresh_cluster_arn" --output json |
    jq -c '.TagList // []')

  if has_protection_tag "$fresh_cluster_tags"; then
    log "CANCEL: RDS cluster became protected"
    continue
  fi

  cluster_delete_started=true

  while IFS= read -r member_id; do
    [[ -n "$member_id" ]] || continue

    member=$(awsr rds describe-db-instances \
      --db-instance-identifier "$member_id" --output json |
      jq -c '.DBInstances[0] // empty')

    if [[ -z "$member" ]]; then
      log "CANCEL CLUSTER: a member disappeared before deletion"
      cluster_delete_started=false
      break
    fi

    if [[ "$(jq -r '.DeletionProtection' <<< "$member")" == "true" ]]; then
      log "CANCEL CLUSTER: member has deletion protection enabled"
      cluster_delete_started=false
      break
    fi

    member_time=$(jq -r '.InstanceCreateTime // empty' <<< "$member")

    if ! is_old_enough "RDS cluster member final check" "$member_time"; then
      cluster_delete_started=false
      break
    fi

    member_arn=$(jq -r '.DBInstanceArn' <<< "$member")

    member_tags=$(awsr rds list-tags-for-resource \
      --resource-name "$member_arn" --output json |
      jq -c '.TagList // []')

    if has_protection_tag "$member_tags"; then
      log "CANCEL CLUSTER: member became protected"
      cluster_delete_started=false
      break
    fi

    act "Delete RDS cluster member instance without final snapshot" \
      awsr rds delete-db-instance \
      --db-instance-identifier "$member_id" \
      --skip-final-snapshot

    if [[ "$DRY_RUN" == "false" ]]; then
      log "Waiting for RDS cluster member instance to finish deleting"
      awsr rds wait db-instance-deleted --db-instance-identifier "$member_id"
    fi

  done <<< "$member_ids"

  if [[ "$cluster_delete_started" != "true" ]]; then
    log "KEEP: RDS cluster; member deletion sequence did not complete"
    continue
  fi

  if [[ "$DRY_RUN" == "true" ]]; then
    act "Delete RDS cluster after its member instances are deleted" \
      awsr rds delete-db-cluster \
      --db-cluster-identifier "$id" \
      --skip-final-snapshot
  else
    final_cluster=$(awsr rds describe-db-clusters \
      --db-cluster-identifier "$id" --output json |
      jq -c '.DBClusters[0] // empty')

    [[ -n "$final_cluster" ]] || continue

    if [[ "$(jq -r '.DeletionProtection' <<< "$final_cluster")" == "true" ]]; then
      log "CANCEL: RDS cluster now has deletion protection enabled"
      continue
    fi

    final_arn=$(jq -r '.DBClusterArn' <<< "$final_cluster")

    final_tags=$(awsr rds list-tags-for-resource \
      --resource-name "$final_arn" --output json |
      jq -c '.TagList // []')

    if has_protection_tag "$final_tags"; then
      log "CANCEL: RDS cluster became protected"
      continue
    fi

    act "Delete RDS cluster after member instances are deleted" \
      awsr rds delete-db-cluster \
      --db-cluster-identifier "$id" \
      --skip-final-snapshot
  fi

done <<< "$rds_cluster_rows"

# -----------------------------------------------------------------------------
# EKS CLUSTERS
# -----------------------------------------------------------------------------

log "Scanning EKS clusters"

eks_clusters_json=$(awsr eks list-clusters --output json)
eks_cluster_names=$(jq -r '.clusters[]' <<< "$eks_clusters_json")

while IFS= read -r name; do
  [[ -n "$name" ]] || continue

  desc=$(awsr eks describe-cluster --name "$name" --output json |
    jq -c '.cluster')

  create_time=$(jq -r '.createdAt // empty' <<< "$desc")

  tags=$(jq -c '.tags // {} |
    to_entries |
    map({Key:.key,Value:(.value|tostring)})' <<< "$desc")

  if has_protection_tag "$tags"; then
    log "PROTECTED: EKS cluster $name"
    continue
  fi

  if [[ "$(jq -r '.deletionProtection // false' <<< "$desc")" == "true" ]]; then
    log "SKIP: EKS cluster has deletion protection enabled"
    continue
  fi

  if ! is_old_enough "EKS cluster $name" "$create_time"; then
    continue
  fi

  fresh=$(awsr eks describe-cluster --name "$name" --output json |
    jq -c '.cluster')

  fresh_tags=$(jq -c '.tags // {} |
    to_entries |
    map({Key:.key,Value:(.value|tostring)})' <<< "$fresh")

  if has_protection_tag "$fresh_tags"; then
    log "CANCEL: EKS cluster became protected"
    continue
  fi

  if [[ "$(jq -r '.deletionProtection // false' <<< "$fresh")" == "true" ]]; then
    log "CANCEL: EKS cluster has deletion protection enabled"
    continue
  fi

  fresh_time=$(jq -r '.createdAt // empty' <<< "$fresh")

  if ! is_old_enough "EKS cluster final check" "$fresh_time"; then
    continue
  fi

  act "Delete EKS cluster $name" \
    awsr eks delete-cluster --name "$name"

done <<< "$eks_cluster_names"

# -----------------------------------------------------------------------------
# AWS PRIVATE CERTIFICATE AUTHORITIES (ACM PRIVATE CA)
#
# Automatic deletion criteria:
#   - At least 90 days old.
#   - Not protected by BOTH DoNotDelete=true and a non-empty Owner tag.
#   - No unexpired, non-revoked certificates issued by the CA.
#   - No service associations for SERVICE_AFFILIATED CAs.
#
# Root CAs are deliberately excluded because AWS cannot determine whether
# they are configured as trust anchors in external systems.
# -----------------------------------------------------------------------------

log "Scanning AWS Private Certificate Authorities"

private_cas_json=$(awsr acm-pca list-certificate-authorities --output json)
private_ca_rows=$(jq -c '.CertificateAuthorities[]?' <<< "$private_cas_json")

private_ca_has_active_certificates() {
  local ca_arn=$1
  local certificates cert status not_after cert_epoch active_count=0

  if ! certificates=$(awsr acm-pca list-issued-certificates \
    --certificate-authority-arn "$ca_arn" \
    --output json); then
    log "SKIP: Private CA certificate inventory could not be verified"
    return 2
  fi

  while IFS= read -r cert; do
    [[ -n "$cert" ]] || continue

    status=$(jq -r '.Status // empty' <<< "$cert")
    not_after=$(jq -r '.NotAfter // empty' <<< "$cert")

    # Revoked certificates are not considered active. Missing or malformed
    # expiry information is treated conservatively as potentially active.
    [[ "$status" == "REVOKED" ]] && continue

    if [[ -z "$not_after" ]]; then
      active_count=$((active_count + 1))
      continue
    fi

    cert_epoch=$(date -u -d "$not_after" +%s 2>/dev/null || true)

    if [[ -z "$cert_epoch" ]]; then
      active_count=$((active_count + 1))
      continue
    fi

    if (( cert_epoch > NOW_EPOCH )); then
      active_count=$((active_count + 1))
    fi
  done < <(jq -c '.CertificateSummaryList[]?' <<< "$certificates")

  if (( active_count > 0 )); then
    log "KEEP: Private CA has ${active_count} unexpired, non-revoked issued certificate(s)"
    return 1
  fi

  log "ELIGIBLE: Private CA has no unexpired, non-revoked issued certificates"
  return 0
}

private_ca_has_service_associations() {
  local ca_arn=$1
  local associations association_count

  if ! associations=$(awsr acm-pca list-certificate-authority-associations \
    --certificate-authority-arn "$ca_arn" \
    --output json); then
    log "SKIP: Private CA service associations could not be verified"
    return 2
  fi

  association_count=$(jq '[.Associations[]?] | length' <<< "$associations")

  if (( association_count > 0 )); then
    log "KEEP: service-affiliated Private CA has ${association_count} associated AWS resource(s)"
    return 1
  fi

  log "ELIGIBLE: service-affiliated Private CA has no AWS service associations"
  return 0
}

private_ca_is_unused() {
  local ca_arn=$1
  local usage_mode=$2

  if private_ca_has_active_certificates "$ca_arn"; then
    :
  else
    return $?
  fi

  if [[ "$usage_mode" == "SERVICE_AFFILIATED" ]]; then
    if private_ca_has_service_associations "$ca_arn"; then
      :
    else
      return $?
    fi
  fi

  return 0
}

while IFS= read -r ca; do
  [[ -n "$ca" ]] || continue

  ca_arn=$(jq -r '.Arn // empty' <<< "$ca")
  ca_type=$(jq -r '.Type // empty' <<< "$ca")
  ca_status=$(jq -r '.Status // empty' <<< "$ca")

  if [[ "$ca_type" != "ROOT" && "$ca_type" != "SUBORDINATE" ]]; then
    log "SKIP: Private CA type is missing or unrecognized; cannot safely determine trust dependencies"
    continue
  fi
  ca_usage_mode=$(jq -r '.UsageMode // "GENERAL_PURPOSE"' <<< "$ca")
  ca_created_at=$(jq -r '.CreatedAt // empty' <<< "$ca")

  [[ -n "$ca_arn" ]] || {
    log "SKIP: Private CA has no ARN in discovery response"
    continue
  }

  # A root CA may be installed as a trust anchor outside AWS. That usage
  # cannot be discovered reliably, so root CAs require manual retirement.
  if [[ "$ca_type" == "ROOT" ]]; then
    log "KEEP: root Private CA excluded from automatic deletion; external trust-anchor usage cannot be verified"
    continue
  fi

  # Multi-Region CAs have cross-Region dependencies and are excluded.
  if jq -e '.MultiRegionConfiguration != null' <<< "$ca" >/dev/null; then
    log "KEEP: multi-Region Private CA excluded from automatic deletion"
    continue
  fi

  if [[ "$ca_status" == "DELETED" ]]; then
    log "SKIP: Private CA is already deleted or pending permanent deletion"
    continue
  fi

  # Avoid states that do not provide the normal recoverable deletion path.
  case "$ca_status" in
    ACTIVE|DISABLED|EXPIRED|PENDING_CERTIFICATE)
      ;;
    CREATING|FAILED)
      log "KEEP: Private CA status ${ca_status} is excluded from automatic deletion"
      continue
      ;;
    *)
      log "SKIP: Private CA has unrecognized status; cannot safely determine deletion eligibility"
      continue
      ;;
  esac

  if ! is_old_enough "Private CA" "$ca_created_at" 90; then
    continue
  fi

  if ! ca_tags_response=$(awsr acm-pca list-tags \
    --certificate-authority-arn "$ca_arn" \
    --output json); then
    log "SKIP: Private CA tags could not be verified; protection state is unknown"
    continue
  fi

  ca_tags=$(jq -c '.Tags // []' <<< "$ca_tags_response")
  ca_name=$(get_tag_value "$ca_tags" Name)
  [[ -n "$ca_name" ]] || ca_name="unnamed Private CA"

  if has_protection_tag "$ca_tags"; then
    log "PROTECTED: ${ca_name}"
    continue
  fi

  if ! private_ca_is_unused "$ca_arn" "$ca_usage_mode"; then
    continue
  fi

  # Re-read the CA and its tags immediately before taking action.
  fresh_ca_response=$(awsr acm-pca describe-certificate-authority \
    --certificate-authority-arn "$ca_arn" \
    --output json)
  fresh_ca=$(jq -c '.CertificateAuthority // empty' <<< "$fresh_ca_response")

  [[ -n "$fresh_ca" ]] || {
    log "CANCEL: Private CA could not be retrieved during final validation"
    continue
  }

  fresh_status=$(jq -r '.Status // empty' <<< "$fresh_ca")
  fresh_type=$(jq -r '.Type // empty' <<< "$fresh_ca")
  fresh_created_at=$(jq -r '.CreatedAt // empty' <<< "$fresh_ca")
  fresh_usage_mode=$(jq -r '.UsageMode // "GENERAL_PURPOSE"' <<< "$fresh_ca")

  case "$fresh_status" in
    ACTIVE|DISABLED|EXPIRED|PENDING_CERTIFICATE)
      ;;
    *)
      log "CANCEL: Private CA status changed to an unsupported state"
      continue
      ;;
  esac

  if [[ "$fresh_type" == "ROOT" ]] ||
     jq -e '.MultiRegionConfiguration != null' <<< "$fresh_ca" >/dev/null; then
    log "CANCEL: Private CA is a root or multi-Region CA"
    continue
  fi

  if ! is_old_enough "Private CA final check" "$fresh_created_at" 90; then
    continue
  fi

  if ! fresh_tags_response=$(awsr acm-pca list-tags \
    --certificate-authority-arn "$ca_arn" \
    --output json); then
    log "CANCEL: Private CA tags could not be re-verified"
    continue
  fi

  fresh_tags=$(jq -c '.Tags // []' <<< "$fresh_tags_response")

  if has_protection_tag "$fresh_tags"; then
    log "CANCEL: Private CA became protected"
    continue
  fi

  if ! private_ca_is_unused "$ca_arn" "$fresh_usage_mode"; then
    log "CANCEL: Private CA no longer meets the unused criteria"
    continue
  fi

  if [[ "$fresh_status" == "ACTIVE" ]]; then
    act "Disable unused Private CA ${ca_name} before deletion" \
      awsr acm-pca update-certificate-authority \
      --certificate-authority-arn "$ca_arn" \
      --status DISABLED

    if [[ "$DRY_RUN" == "true" ]]; then
      act "Delete unused Private CA ${ca_name} with a 30-day restoration window" \
        awsr acm-pca delete-certificate-authority \
        --certificate-authority-arn "$ca_arn" \
        --permanent-deletion-time-in-days 30
      continue
    fi

    # Verify the CA reached DISABLED before attempting deletion.
    disabled_status=""
    for attempt in 1 2 3 4 5; do
      status_response=$(awsr acm-pca describe-certificate-authority \
        --certificate-authority-arn "$ca_arn" \
        --output json)
      disabled_status=$(jq -r '.CertificateAuthority.Status // empty' <<< "$status_response")

      [[ "$disabled_status" == "DISABLED" ]] && break
      sleep 3
    done

    if [[ "$disabled_status" != "DISABLED" ]]; then
      log "KEEP: Private CA did not reach DISABLED status after the disable request"
      continue
    fi

    # Recheck tags, issued certificates, and service associations after disable.
    if ! final_tags_response=$(awsr acm-pca list-tags \
      --certificate-authority-arn "$ca_arn" \
      --output json); then
      log "CANCEL: Private CA tags could not be verified after disable"
      continue
    fi

    final_tags=$(jq -c '.Tags // []' <<< "$final_tags_response")

    if has_protection_tag "$final_tags"; then
      log "CANCEL: Private CA became protected after disable; leaving it disabled for review"
      continue
    fi

    if ! private_ca_is_unused "$ca_arn" "$fresh_usage_mode"; then
      log "CANCEL: Private CA no longer meets the unused criteria after disable; leaving it disabled for review"
      continue
    fi

    act "Delete unused Private CA ${ca_name} with a 30-day restoration window" \
      awsr acm-pca delete-certificate-authority \
      --certificate-authority-arn "$ca_arn" \
      --permanent-deletion-time-in-days 30
  else
    act "Delete unused Private CA ${ca_name} with a 30-day restoration window" \
      awsr acm-pca delete-certificate-authority \
      --certificate-authority-arn "$ca_arn" \
      --permanent-deletion-time-in-days 30
  fi

done <<< "$private_ca_rows"

# -----------------------------------------------------------------------------
# NAT GATEWAYS
# Preserve existing 7-day minimum and idle-traffic check.
# -----------------------------------------------------------------------------

log "Scanning idle NAT gateways"

nat_gateways_json=$(awsr ec2 describe-nat-gateways \
  --filter Name=state,Values=available --output json)

nat_gateway_rows=$(jq -c '.NatGateways[]' <<< "$nat_gateways_json")

while IFS= read -r nat; do
  [[ -n "$nat" ]] || continue

  id=$(jq -r '.NatGatewayId' <<< "$nat")
  create_time=$(jq -r '.CreateTime // empty' <<< "$nat")

  if [[ "$(jq -r '.State' <<< "$nat")" != "available" ]]; then
    continue
  fi

  if ! is_old_enough "NAT gateway $id" "$create_time" 7; then
    continue
  fi

  tags=$(jq -c '.Tags // []' <<< "$nat")

  if has_protection_tag "$tags"; then
    log "PROTECTED: NAT gateway $id"
    continue
  fi

  metrics=$(awsr cloudwatch get-metric-statistics \
    --namespace AWS/NATGateway \
    --metric-name BytesOutToDestination \
    --dimensions Name=NatGatewayId,Value="$id" \
    --start-time "$(date -u -d '7 days ago' +%FT%TZ)" \
    --end-time "$(date -u +%FT%TZ)" \
    --period 86400 \
    --statistics Sum \
    --output json)

  datapoints=$(jq '[.Datapoints[]? | .Sum] | length' <<< "$metrics")
  sum=$(jq '[.Datapoints[]? | .Sum] | add // 0' <<< "$metrics")

  if (( datapoints == 0 )); then
    log "KEEP: NAT gateway has no CloudWatch datapoints; cannot prove idle"
    continue
  fi

  if ! awk -v s="$sum" 'BEGIN {exit !(s == 0)}'; then
    log "KEEP: NAT gateway has outbound traffic"
    continue
  fi

  act "Delete idle NAT gateway $id" \
    awsr ec2 delete-nat-gateway --nat-gateway-id "$id"

done <<< "$nat_gateway_rows"

summary ""
summary "> Protection requires DoNotDelete=true and a non-empty Owner tag. Other tags alone do not protect a resource."
summary "> Protected EC2 instance IDs are explicitly checked against ELBv2 target groups and Classic ELB instance attachments."
summary "> Resources with AWS creation timestamps use the configured age threshold. Target groups and Elastic IPs use the CleanupScheduledAt fallback. EBS snapshots retain a 14-day minimum; NAT gateways retain a 7-day minimum."
summary "> Key-pair and security-group cleanup remain disabled."
summary "> Private CAs are eligible only when at least 90 days old, unprotected, and without unexpired non-revoked issued certificates or service associations. Root and multi-Region CAs are excluded because external trust and cross-Region dependencies cannot be safely inferred. Eligible active CAs are disabled before deletion; deletion uses a 30-day restoration window."

log "Cleanup scan complete in ${AWS_REGION}"
