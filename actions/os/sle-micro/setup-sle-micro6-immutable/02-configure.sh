#!/usr/bin/env bash

# Step 2 of the immutable SLE Micro 6 setup. Runs after the reboot that applied the packages from step 1:
# creates the user, installs the tools into /usr/local/bin (writable on an immutable OS), configures
# cloud-init and cleans the VM for imaging.

set -euo pipefail

export PATH="$PATH:/usr/local/bin"

USERNAME=${IMAGE_USERNAME:-}
PASSWORD=${IMAGE_PASSWORD:-}
SSH_PUBLIC_KEY=${IMAGE_SSH_PUBLIC_KEY:-}
USER_HOME=""
USER_GROUP=""

ARCH=$(uname -m)
if [[ $ARCH == "x86_64" ]]; then
	ARCH="amd64"
elif [[ $ARCH == "arm64" || $ARCH == "aarch64" ]]; then
	ARCH="arm64"
fi

validate_args() {
	if [[ -z "$USERNAME" || -z "$PASSWORD" || -z "$SSH_PUBLIC_KEY" ]]; then
		echo "IMAGE_USERNAME, IMAGE_PASSWORD and IMAGE_SSH_PUBLIC_KEY must be non-empty." >&2
		exit 2
	fi

	if [[ "${#PASSWORD}" -lt 8 ]]; then
		echo "Password must be at least 8 characters long." >&2
		exit 2
	fi

	if [[ ! "$USERNAME" =~ ^[a-z_][a-z0-9_-]*\$?$ ]]; then
		echo "Username must contain only lowercase letters, digits, underscores, and hyphens, and start with a letter or underscore." >&2
		exit 2
	fi
}

check_packages() {
	local cmd
	for cmd in cloud-init docker curl wget; do
		if ! command -v "$cmd" >/dev/null 2>&1; then
			echo "$cmd is missing, the packages from step 1 were not applied by the reboot." >&2
			exit 1
		fi
	done
}

create_user() {
	if ! id "$USERNAME" >/dev/null 2>&1; then
		sudo useradd --create-home --shell /bin/bash "$USERNAME"
	fi

	printf '%s:%s\n' "$USERNAME" "$PASSWORD" | sudo chpasswd

	USER_HOME=$(getent passwd "$USERNAME" | cut -d: -f6)
	USER_GROUP=$(id -gn "$USERNAME")
	if [[ -z "$USER_HOME" || ! -d "$USER_HOME" ]]; then
		echo "Could not determine the home directory for $USERNAME." >&2
		exit 1
	fi
}

configure_ssh_key() {
	sudo install -d -m 700 -o "$USERNAME" -g "$USER_GROUP" "$USER_HOME/.ssh"
	printf '%s\n' "$SSH_PUBLIC_KEY" | sudo tee "$USER_HOME/.ssh/authorized_keys" >/dev/null
	sudo chown "$USERNAME:$USER_GROUP" "$USER_HOME/.ssh/authorized_keys"
	sudo chmod 600 "$USER_HOME/.ssh/authorized_keys"
}

disable_firewalld() {
	sudo systemctl stop firewalld || true
	sudo systemctl disable firewalld || true
}

install_tools() {
	local tmp
	tmp=$(mktemp -d)
	# shellcheck disable=SC2064
	trap "rm -rf '$tmp'" RETURN

	sudo curl -fsSL --connect-timeout 30 --max-time 300 --retry 3 "https://github.com/mikefarah/yq/releases/latest/download/yq_linux_$ARCH" -o /usr/local/bin/yq
	sudo chmod +x /usr/local/bin/yq

	curl -fsSL --connect-timeout 30 --max-time 300 --retry 3 -o "$tmp/get_helm.sh" https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-4
	chmod 700 "$tmp/get_helm.sh"
	"$tmp/get_helm.sh"

	curl -fsSL --connect-timeout 30 --max-time 300 --retry 3 -o "$tmp/kubectl" "https://dl.k8s.io/release/$(curl -fsSL --connect-timeout 30 --max-time 300 --retry 3 https://dl.k8s.io/release/stable.txt)/bin/linux/$ARCH/kubectl"
	sudo install -o root -g root -m 0755 "$tmp/kubectl" /usr/local/bin/kubectl

	mkdir -p "$HOME/.kube"
}

configure_docker() {
	sudo systemctl enable docker
	sudo usermod -aG docker "$USERNAME"
}

configure_sudoers() {
	echo "$USERNAME ALL=(ALL) NOPASSWD:ALL" | sudo tee "/etc/sudoers.d/$USERNAME" >/dev/null
	sudo chmod 440 "/etc/sudoers.d/$USERNAME"
}

configure_cloud_init() {
	sudo install -d -m 755 /etc/cloud/cloud.cfg.d
	{
		printf 'allow_public_ssh_keys: true\n'
		printf 'system_info:\n  default_user:\n    name: "%s"\n' "$USERNAME"
	} | sudo tee /etc/cloud/cloud.cfg.d/99-rancher-ssh-user.cfg >/dev/null
	sudo chmod 644 /etc/cloud/cloud.cfg.d/99-rancher-ssh-user.cfg
}

enable_cloud_init_services() {
	# Newer cloud-init enables its units via a generator, so some have no [Install] section and cannot be enabled.
	local unit state
	for unit in cloud-init-local cloud-init cloud-config cloud-final; do
		state=$(systemctl is-enabled "$unit.service" 2>/dev/null || true)
		case "$state" in
		enabled | static | generated | alias) ;;
		*) sudo systemctl enable "$unit.service" || echo "Warning: could not enable $unit.service (state: ${state:-unknown}); continuing." >&2 ;;
		esac
	done
}

cleanup_image() {
	sudo cloud-init clean --logs
	sudo rm -f /etc/ssh/ssh_host_*
	sudo truncate -s 0 /etc/machine-id
}

step() {
	echo "==> $*"
	"$@"
}

main() {
	step validate_args
	step check_packages
	step create_user
	step configure_ssh_key
	step disable_firewalld
	step install_tools
	step configure_docker
	step configure_sudoers
	step configure_cloud_init
	step enable_cloud_init_services
	step cleanup_image
}

main "$@"
