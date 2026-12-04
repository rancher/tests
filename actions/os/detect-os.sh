#!/usr/bin/env bash

set -euo pipefail

SCRIPTS_DIR="${IMAGE_SCRIPTS_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)}"

if [[ -n "${IMAGE_SCRIPTS_DIR:-}" ]]; then
	trap 'rm -rf "$IMAGE_SCRIPTS_DIR"' EXIT
fi

main() {
	# shellcheck disable=SC1091
	. /etc/os-release
	local major="${VERSION_ID%%.*}" script display_name

	case "$ID" in
	ubuntu) script="ubuntu/setup-ubuntu.sh" display_name="Ubuntu" ;;
	ol) script="oracle/setup-oracle.sh" display_name="Oracle Linux" ;;
	rhel) script="rhel/setup-rhel${major}.sh" display_name="RHEL" ;;
	sles) script="sles/setup-sles16.sh" display_name="SLES" ;;
	*)
		echo "Unsupported OS: ID='$ID' VERSION_ID='$VERSION_ID'." >&2
		exit 1
		;;
	esac

	if [[ ! -f "$SCRIPTS_DIR/$script" ]]; then
		echo "No setup script for ID='$ID' VERSION_ID='$VERSION_ID' (expected $SCRIPTS_DIR/$script)." >&2
		exit 1
	fi

	echo "Detected $ID $VERSION_ID, running $script"
	bash "$SCRIPTS_DIR/$script" "$@"

	. /etc/os-release
	echo "IMAGE_OS_RELEASE=${display_name} ${VERSION_ID}"
}

main "$@"
