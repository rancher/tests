#!/usr/bin/env bash

# Step 1 of the immutable SLE Micro 6 setup. Registers the system and installs the packages into a new
# transactional-update snapshot. The packages only exist once the VM has rebooted into that snapshot,
# so the image updater reboots after this script.

set -euo pipefail

REGISTRATION_CODE=${IMAGE_SLE_MICRO_REGISTRATION_CODE:-}
EMAIL=${IMAGE_SLES_EMAIL:-}

if [[ -z "$REGISTRATION_CODE" || -z "$EMAIL" ]]; then
	echo "IMAGE_SLE_MICRO_REGISTRATION_CODE and IMAGE_SLES_EMAIL must be non-empty." >&2
	exit 2
fi

# rke2 and k3s each need their own SELinux policy package installed before the cluster is set up, otherwise the
# installer installs it itself and needs a reboot. Only one of them can be installed, so the updater builds one image
# per distro.
SELINUX=${IMAGE_SELINUX:-}
case "$SELINUX" in
rke2) SELINUX_REPO="https://rpm.rancher.io/rke2/stable/common/microos/noarch" SELINUX_PACKAGE="rke2-selinux" ;;
k3s) SELINUX_REPO="https://rpm.rancher.io/k3s/stable/common/microos/noarch" SELINUX_PACKAGE="k3s-selinux" ;;
*)
	echo "IMAGE_SELINUX must be rke2 or k3s, got '$SELINUX'." >&2
	exit 2
	;;
esac

TRANSACTIONAL_UPDATE=(sudo env ZYPP_LOCK_TIMEOUT=600 transactional-update --non-interactive)

main() {
	sudo timeout 120 cloud-init status --wait >/dev/null 2>&1 || true

	# register passes everything after it to SUSEConnect, so it can't be chained with other commands. --continue
	# builds the next command on the snapshot register created, so everything ends up in one snapshot for the reboot.
	"${TRANSACTIONAL_UPDATE[@]}" register -r "$REGISTRATION_CODE" -e "$EMAIL"
	"${TRANSACTIONAL_UPDATE[@]}" --continue dup pkg install cloud-init vim wget curl docker

	# Rancher signs its packages but not the repo metadata (repomd.xml), so unsigned metadata is allowed while
	# the package signatures are still checked against the imported key.
	# The Rancher repo is added to /etc, which is writable, and its key is imported inside the snapshot since the
	# rpm database is read-only on the running system.
	sudo zypper --non-interactive addrepo --refresh --gpgcheck-allow-unsigned-repo "$SELINUX_REPO" "rancher-$SELINUX-common"
	"${TRANSACTIONAL_UPDATE[@]}" --continue run rpm --import https://rpm.rancher.io/public.key
	"${TRANSACTIONAL_UPDATE[@]}" --continue pkg install "$SELINUX_PACKAGE"
}

main "$@"
