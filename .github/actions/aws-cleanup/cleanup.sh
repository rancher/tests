#!/usr/bin/env bash
# Deletes every resource tagged TAG_KEY=TAG_VALUE. Only resources carrying the exact tag are touched, so concurrent runs, release
# lines, and other workflows are unaffected as long as TAG_VALUE is unique to the run.
set -uo pipefail

TAG_KEY="${TAG_KEY:?TAG_KEY is required}"
TAG_VALUE="${TAG_VALUE:?TAG_VALUE is required}"
AWS_REGION="${AWS_REGION:?AWS_REGION is required}"

export AWS_REGION AWS_PAGER=""

TAG_FILTER="Name=tag:${TAG_KEY},Values=${TAG_VALUE}"

echo "Cleanup in progress for ${TAG_KEY}=${TAG_VALUE}..."

# Returns the ARNs from the given list that carry the run tag. describe-tags accepts at most 20 ARNs per call.
tagged_arns() {
  local arns=("$@")
  local i
  for ((i = 0; i < ${#arns[@]}; i += 20)); do
    aws elbv2 describe-tags --resource-arns "${arns[@]:i:20}" \
      --query "TagDescriptions[?Tags[?Key=='${TAG_KEY}' && Value=='${TAG_VALUE}']].ResourceArn" \
      --output text | tr '\t' '\n'
  done
}

INSTANCES_JSON=$(aws ec2 describe-instances --filters "$TAG_FILTER" \
  --query "Reservations[].Instances[?State.Name!='terminated']" --output json | jq -c 'flatten')
INSTANCE_IDS=$(jq -r '.[].InstanceId' <<< "$INSTANCES_JSON")

LB_ARNS=()
LB_DNS_NAMES=()
while IFS=$'\t' read -r arn dns; do
  [ -n "$arn" ] || continue
  LB_ARNS+=("$arn")
  LB_DNS_NAMES+=("$dns")
done < <(aws elbv2 describe-load-balancers --query "LoadBalancers[].[LoadBalancerArn,DNSName]" --output text 2>/dev/null || true)

TAGGED_LBS=()
if [ ${#LB_ARNS[@]} -gt 0 ]; then
  while read -r arn; do [ -n "$arn" ] && TAGGED_LBS+=("$arn"); done < <(tagged_arns "${LB_ARNS[@]}")
fi

# Route53 records cannot be tagged, so they are found through what they point at: the public addresses of the tagged instances and the DNS
# names of the tagged load balancers. This has to happen before either is deleted.
TARGETS=$(jq -c -n \
  --argjson instances "${INSTANCES_JSON:-[]}" \
  --argjson lbs "$(for i in "${!LB_ARNS[@]}"; do for t in "${TAGGED_LBS[@]}"; do [ "${LB_ARNS[$i]}" = "$t" ] && printf '%s\n' "${LB_DNS_NAMES[$i]}"; done; done | jq -R . | jq -cs .)" \
  '[($instances[] | .PublicIpAddress, .PrivateIpAddress, (.NetworkInterfaces[]?.Ipv6Addresses[]?.Ipv6Address)) | select(. != null)]
   + [$lbs[] | ascii_downcase]')

if [ "$TARGETS" != "[]" ]; then
  for zone_id in $(aws route53 list-hosted-zones --query "HostedZones[].Id" --output text); do
    RECS=$(aws route53 list-resource-record-sets --hosted-zone-id "$zone_id" --output json |
      jq -c --argjson targets "$TARGETS" '
        [.ResourceRecordSets[]
         | select(.Type != "NS" and .Type != "SOA")
         | select(
             ([.ResourceRecords[]?.Value | sub("\\.$"; "") | ascii_downcase] + [.AliasTarget.DNSName? // empty | sub("\\.$"; "") | ascii_downcase])
             | any(. as $v | $targets | any(. == $v or ("dualstack." + .) == $v))
           )]')

    if [ "$RECS" != "[]" ]; then
      echo "Deleting Route53 records pointing at tagged resources in $zone_id..."
      jq -n --argjson recs "$RECS" '{Changes: ($recs | map({Action: "DELETE", ResourceRecordSet: .}))}' > change-batch.json
      aws route53 change-resource-record-sets --hosted-zone-id "$zone_id" --change-batch file://change-batch.json > /dev/null 2>&1 ||
        echo "Failed to delete Route53 records in $zone_id"
      rm -f change-batch.json
    fi
  done
fi

if [ ${#TAGGED_LBS[@]} -gt 0 ]; then
  echo "Deleting load balancers..."
  for arn in "${TAGGED_LBS[@]}"; do
    aws elbv2 delete-load-balancer --load-balancer-arn "$arn" > /dev/null 2>&1 || echo "Failed to delete $arn"
  done
else
  echo "No matching load balancers found."
fi

if [ -n "$INSTANCE_IDS" ]; then
  echo "Deleting EC2 instances..."
  aws ec2 terminate-instances --instance-ids $INSTANCE_IDS > /dev/null 2>&1 || echo "Failed to terminate instances"
  aws ec2 wait instance-terminated --instance-ids $INSTANCE_IDS > /dev/null 2>&1 || echo "Timed out waiting for instances to terminate"
else
  echo "No matching instances found."
fi

# Target groups cannot be deleted while a listener still references them, so they are removed after the load balancers, with retries.
TG_ARNS=($(aws elbv2 describe-target-groups --query "TargetGroups[].TargetGroupArn" --output text 2>/dev/null || true))
TAGGED_TGS=()
if [ ${#TG_ARNS[@]} -gt 0 ]; then
  while read -r arn; do [ -n "$arn" ] && TAGGED_TGS+=("$arn"); done < <(tagged_arns "${TG_ARNS[@]}")
fi

if [ ${#TAGGED_TGS[@]} -gt 0 ]; then
  echo "Deleting target groups..."
  for arn in "${TAGGED_TGS[@]}"; do
    for attempt in 1 2 3 4 5 6; do
      aws elbv2 delete-target-group --target-group-arn "$arn" > /dev/null 2>&1 && break
      [ "$attempt" -eq 6 ] && echo "Failed to delete $arn" || sleep 10
    done
  done
else
  echo "No matching target groups found."
fi

# Volumes and network interfaces normally go away with their instance; this removes any that were left behind.
for vol in $(aws ec2 describe-volumes --filters "$TAG_FILTER" "Name=status,Values=available" --query "Volumes[].VolumeId" --output text); do
  echo "Deleting volume $vol..."
  aws ec2 delete-volume --volume-id "$vol" > /dev/null 2>&1 || echo "Failed to delete $vol"
done

for eni in $(aws ec2 describe-network-interfaces --filters "$TAG_FILTER" "Name=status,Values=available" --query "NetworkInterfaces[].NetworkInterfaceId" --output text); do
  echo "Deleting network interface $eni..."
  aws ec2 delete-network-interface --network-interface-id "$eni" > /dev/null 2>&1 || echo "Failed to delete $eni"
done

for kp in $(aws ec2 describe-key-pairs --filters "$TAG_FILTER" --query "KeyPairs[].KeyName" --output text); do
  echo "Deleting key pair $kp..."
  aws ec2 delete-key-pair --key-name "$kp" > /dev/null 2>&1 || echo "Failed to delete $kp"
done

echo "Cleanup completed"
