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
variable "scripts_dir" { type = string }

variable "script_env" {
  type      = list(string)
  sensitive = true
}

locals {
  remote_scripts_dir = "/tmp/os-scripts"
}

source "amazon-ebs" "update" {
  region                  = var.region
  source_ami              = var.source_ami
  instance_type           = var.instance_type
  ssh_username            = var.ssh_username
  ami_name                = var.ami_name
  temporary_key_pair_type = "ed25519"
  run_tags                = { Name = var.ami_name }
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

  provisioner "shell" {
    script           = "${var.scripts_dir}/detect-os.sh"
    environment_vars = concat(var.script_env, ["IMAGE_SCRIPTS_DIR=${local.remote_scripts_dir}"])
    execute_command  = "sudo env {{.Vars}} bash {{.Path}}"
  }

  post-processor "manifest" {
    output = "manifest.json"
  }
}
