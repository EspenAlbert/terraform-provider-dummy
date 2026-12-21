terraform {
  required_providers {
    hashicups = {
      source = "hashicorp.com/edu/hashicups"
    }
  }
}

provider "hashicups" {}

variable "drop_versions" {
  description = "Omit every version, to show the AlsoRequires validators."
  type        = bool
  default     = false
}

variable "db_password" {
  type = string
}

variable "password_wo_version" {
  type    = number
  default = 1
}

variable "kafka_password" {
  type = string
}

variable "username" {
  type    = string
  default = "kafka-user"
}

variable "authentication_wo_version" {
  type    = number
  default = 1
}

variable "dbx_secret" {
  type = string
}

variable "dbx_wo_version" {
  type    = number
  default = 1
}

# Models a PATCH resource such as mongodbatlas_stream_connection_api: each
# version sits next to the attribute that holds the secret.
resource "hashicups_wo_patch" "this" {
  name                = "kafka"
  password_wo         = var.db_password
  password_wo_version = var.drop_versions ? null : var.password_wo_version
  authentication = {
    mechanism   = "PLAIN"
    username    = var.username
    password_wo = var.kafka_password
    ssl_key_wo  = "ssl-key-1"
  }
  authentication_wo_version = var.drop_versions ? null : var.authentication_wo_version
  databricks = {
    workspace = "dbx-workspace"
    authentication = {
      client_id        = "dbx-client"
      client_secret_wo = var.dbx_secret
    }
    authentication_wo_version = var.drop_versions ? null : var.dbx_wo_version
  }
}
