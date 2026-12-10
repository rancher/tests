#!/usr/bin/env bash

set -euo pipefail

export PATH="$PATH:/usr/local/bin"

USERNAME=""
PASSWORD=""
SSH_PUBLIC_KEY=""
RHSM_ORG=""
RHSM_ACTIVATION_KEY=""
USER_HOME=""
USER_GROUP=""

ARCH=$(uname -m)
if [[ $ARCH == "x86_64" ]]; then
	ARCH="amd64"
elif [[ $ARCH == "arm64" || $ARCH == "aarch64" ]]; then
	ARCH="arm64"
fi

validate_args() {
	if [[ "$#" -eq 0 ]]; then
		USERNAME=${IMAGE_USERNAME:-}
		PASSWORD=${IMAGE_PASSWORD:-}
		SSH_PUBLIC_KEY=${IMAGE_SSH_PUBLIC_KEY:-}
		RHSM_ORG=${IMAGE_RHSM_ORG:-}
		RHSM_ACTIVATION_KEY=${IMAGE_RHSM_ACTIVATION_KEY:-}
	elif [[ "$#" -eq 5 ]]; then
		USERNAME=$1
		PASSWORD=$2
		SSH_PUBLIC_KEY=$3
		RHSM_ORG=$4
		RHSM_ACTIVATION_KEY=$5
	else
		usage
	fi

	if [[ -z "$PASSWORD" || -z "$SSH_PUBLIC_KEY" || -z "$RHSM_ORG" || -z "$RHSM_ACTIVATION_KEY" ]]; then
		echo "Password, SSH public key, RHSM org, and RHSM activation key must be non-empty." >&2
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
	sudo restorecon -RF "$USER_HOME/.ssh"
}

register_subscription() {
	if ! sudo subscription-manager identity >/dev/null 2>&1; then
		sudo subscription-manager register --org "$RHSM_ORG" --activationkey "$RHSM_ACTIVATION_KEY"
	fi
}

install_packages() {
	# A leftover Docker repo makes `dnf update` replace runc with containerd.io (it obsoletes runc), which breaks podman.
	sudo rm -f /etc/yum.repos.d/docker-ce.repo
	sudo dnf install -y https://dl.fedoraproject.org/pub/epel/epel-release-latest-8.noarch.rpm
	sudo dnf -q -y update
	sudo dnf install -y cloud-init iptables vim-enhanced curl wget jq httpd-tools

	install_yq
	install_helm
	install_kubectl
}

install_yq() {
	sudo curl -fsSL -o /usr/local/bin/yq "https://github.com/mikefarah/yq/releases/latest/download/yq_linux_$ARCH"
	sudo chmod 755 /usr/local/bin/yq
}

install_helm() {
	curl -fsSL -o get_helm.sh https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-4
	chmod 700 get_helm.sh
	./get_helm.sh

	rm get_helm.sh
}

install_kubectl() {
	curl -LO "https://dl.k8s.io/release/$(curl -L -s https://dl.k8s.io/release/stable.txt)/bin/linux/$ARCH/kubectl"
	sudo install -o root -g root -m 0755 kubectl /usr/local/bin/kubectl
	rm kubectl

	mkdir -p "$HOME/.kube"
}

configure_cloud_init() {
	sudo install -d -m 755 /etc/cloud/cloud.cfg.d
	{
		printf 'allow_public_ssh_keys: true\n'
		printf 'system_info:\n  default_user:\n    name: "%s"\n' "$USERNAME"
	} | sudo tee /etc/cloud/cloud.cfg.d/99-rancher-ssh-user.cfg >/dev/null
	sudo chmod 644 /etc/cloud/cloud.cfg.d/99-rancher-ssh-user.cfg
}

disable_nm_cloud_setup() {
	sudo systemctl disable nm-cloud-setup || true
	sudo systemctl stop nm-cloud-setup || true
	sudo systemctl disable nm-cloud-setup.timer || true
	sudo systemctl stop nm-cloud-setup.timer || true
}

enable_cgroup_v2() {
	# RHEL 8 defaults to cgroup v1; switch to the unified (v2) hierarchy on next boot.
	sudo grubby --update-kernel=ALL --args="systemd.unified_cgroup_hierarchy=1"
}

disable_firewalld() {
	sudo systemctl stop firewalld || true
	sudo systemctl disable firewalld || true
}

configure_sudoers() {
	echo "$USERNAME ALL=(ALL) NOPASSWD:ALL" | sudo tee "/etc/sudoers.d/$USERNAME" >/dev/null
	sudo chmod 440 "/etc/sudoers.d/$USERNAME"
}

enable_cloud_init_services() {
	sudo systemctl enable cloud-init.service
	sudo systemctl enable cloud-config.service
	sudo systemctl enable cloud-final.service
	sudo systemctl enable cloud-init-local.service
}

cleanup_image() {
	sudo cloud-init clean --logs
	sudo rm -f /etc/ssh/ssh_host_*
	sudo truncate -s 0 /etc/machine-id
}

usage() {
	echo "Usage: $0 <username> <password> <ssh-public-key> <rhsm-org> <rhsm-activation-key>" >&2
	echo "Or set the IMAGE_* environment variables and pass no arguments." >&2
	exit 2
}

main() {
	validate_args "$@"
	create_user
	configure_ssh_key
	register_subscription
	install_packages
	configure_cloud_init
	disable_nm_cloud_setup
	disable_firewalld
	enable_cgroup_v2
	configure_sudoers
	enable_cloud_init_services
	cleanup_image
}

main "$@"