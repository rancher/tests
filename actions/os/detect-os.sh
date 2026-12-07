#!/usr/bin/env bash

# Detects the OS and runs its setup script.
#
# Mutable OS: runs <script>.sh once.
# Immutable OS (IMAGE_IMMUTABLE=true): runs the IMAGE_STEP'th script (1-based, in name order) of <script>-immutable/
# and then reboots so the changes are applied before the next step. The image updater calls this once per step
# (IMAGE_TOTAL_STEPS is the number of calls). Steps past the last script of the OS do nothing.

set -euo pipefail

SCRIPTS_DIR="${IMAGE_SCRIPTS_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)}"
IMMUTABLE="${IMAGE_IMMUTABLE:-false}"
STEP="${IMAGE_STEP:-1}"
TOTAL_STEPS="${IMAGE_TOTAL_STEPS:-1}"

cleanup() {
	# An immutable OS needs the scripts again after each reboot, so only the last step removes them.
	if [[ -n "${IMAGE_SCRIPTS_DIR:-}" ]] && { [[ "$IMMUTABLE" != "true" ]] || ((STEP >= TOTAL_STEPS)); }; then
		rm -rf "$IMAGE_SCRIPTS_DIR"
	fi
}
trap cleanup EXIT

reboot_and_wait() {
	echo "Rebooting to apply the changes"
	sudo systemctl reboot
	# Packer expects the connection to drop. Never return before it does, or the next step would run on the old boot.
	sleep 300
	echo "The VM did not reboot." >&2
	exit 1
}

run_mutable() {
	local script="$SCRIPTS_DIR/$1.sh"
	if [[ ! -f "$script" ]]; then
		echo "No setup script for ID='$ID' VERSION_ID='$VERSION_ID' (expected $script)." >&2
		exit 1
	fi

	echo "Detected $ID $VERSION_ID, running $1.sh"
	bash "$script"
}

run_immutable() {
	local dir="$SCRIPTS_DIR/$1-immutable" scripts=()
	if [[ -d "$dir" ]]; then
		shopt -s nullglob
		scripts=("$dir"/*.sh)
		shopt -u nullglob
	fi

	if [[ ${#scripts[@]} -eq 0 ]]; then
		echo "No immutable setup scripts for ID='$ID' VERSION_ID='$VERSION_ID' (expected $dir/*.sh)." >&2
		exit 1
	fi

	if ((STEP > ${#scripts[@]})); then
		echo "Detected $ID $VERSION_ID, no step $STEP (it has ${#scripts[@]}), nothing to do"
		return 0
	fi

	echo "Detected $ID $VERSION_ID, running step $STEP of ${#scripts[@]}: ${scripts[STEP - 1]##*/}"
	bash "${scripts[STEP - 1]}"

	if ((STEP < ${#scripts[@]})); then
		reboot_and_wait
	fi
}

main() {
	# shellcheck disable=SC1091
	. /etc/os-release
	local major="${VERSION_ID%%.*}" script display_name

	case "$ID" in
	ubuntu) script="ubuntu/setup-ubuntu" display_name="Ubuntu" ;;
	ol) script="oracle/setup-oracle" display_name="Oracle Linux" ;;
	rhel) script="rhel/setup-rhel${major}" display_name="RHEL" ;;
	sles) script="sles/setup-sles16" display_name="SLES" ;;
	sl-micro | sle-micro) script="sle-micro/setup-sle-micro${major}" display_name="SLE Micro" ;;
	*)
		echo "Unsupported OS: ID='$ID' VERSION_ID='$VERSION_ID'." >&2
		exit 1
		;;
	esac

	if [[ "$IMMUTABLE" == "true" ]]; then
		run_immutable "$script"
		# Intermediate steps reboot above, and later steps have nothing to report.
		local count
		count=$(find "$SCRIPTS_DIR/$script-immutable" -maxdepth 1 -name '*.sh' | wc -l)
		if ((STEP != count)); then
			return 0
		fi
	else
		run_mutable "$script"
	fi

	. /etc/os-release
	echo "IMAGE_OS_RELEASE=${display_name} ${VERSION_ID}"
}

main "$@"
