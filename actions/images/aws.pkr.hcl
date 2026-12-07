packer {
  required_plugins {
    amazon = {
      source  = "github.com/hashicorp/amazon"
      version = ">= 1.3.0"
    }
  }
}

variable "region" { type = string }
variable "source_ami" { type = string }
variable "ami_name" { type = string }
variable "instance_type" { type = string }
variable "ssh_username" { type = string }

# An existing EC2 key pair and its private key file. Empty means a temporary key pair is generated.
variable "ssh_keypair_name" {
  type    = string
  default = ""
}

variable "ssh_private_key_file" {
  type    = string
  default = ""
}
variable "scripts_dir" { type = string }

# 0 for a mutable OS, else the number of setup steps. The VM reboots between steps so changes
# made by transactional updates are applied before the next one runs.
variable "immutable_steps" {
  type    = number
  default = 0
}

# Fed to sudo when the SSH user's sudo is not passwordless. Empty means plain sudo.
variable "sudo_password" {
  type      = string
  default   = ""
  sensitive = true
}

# Tags the build VM with ImageUpdaterRun so the workflow can delete what a run left behind.
variable "run_id" {
  type    = string
  default = ""
}

variable "script_env" {
  type      = list(string)
  sensitive = true
}

locals {
  # /var/tmp, since /tmp may be cleared by the reboots.
  remote_scripts_dir = "/var/tmp/os-scripts"
  steps              = max(1, var.immutable_steps)
}

source "amazon-ebs" "update" {
  region                  = var.region
  source_ami              = var.source_ami
  instance_type           = var.instance_type
  ssh_username            = var.ssh_username
  ssh_timeout             = "5m" # how long to keep trying to connect, also when reconnecting after a reboot
  ssh_handshake_attempts  = 30    # handshake/auth attempts before giving up
  ami_name                = var.ami_name
  ssh_keypair_name        = var.ssh_keypair_name
  ssh_private_key_file    = var.ssh_private_key_file
  temporary_key_pair_type = var.ssh_keypair_name == "" ? "ed25519" : null
  run_tags                = merge({ Name = var.ami_name }, var.run_id == "" ? {} : { ImageUpdaterRun = var.run_id })
}

build {
  sources = ["source.amazon-ebs.update"]

  provisioner "shell" {
    inline = ["mkdir -p ${local.remote_scripts_dir}"]
  }

  provisioner "file" {
    source      = "${var.scripts_dir}/"
    destination = local.remote_scripts_dir
  }

  dynamic "provisioner" {
    labels   = ["shell"]
    for_each = range(local.steps)
    iterator = step

    content {
      script = "${var.scripts_dir}/detect-os.sh"
      environment_vars = concat(var.script_env, [
        "IMAGE_SCRIPTS_DIR=${local.remote_scripts_dir}",
        "IMAGE_IMMUTABLE=${var.immutable_steps > 0}",
        "IMAGE_STEP=${step.value + 1}",
        "IMAGE_TOTAL_STEPS=${local.steps}",
      ])
      execute_command   = var.sudo_password != "" ? "echo '${var.sudo_password}' | sudo -S -p '' env {{.Vars}} bash {{.Path}}" : "sudo env {{.Vars}} bash {{.Path}}"
      expect_disconnect = step.value < local.steps - 1
      pause_before      = step.value > 0 ? "30s" : "0s"
    }
  }

  post-processor "manifest" {
    output = "manifest.json"
  }
}
