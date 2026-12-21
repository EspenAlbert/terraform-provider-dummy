terraform {
  required_providers {
    hashicups = {
      source = "hashicorp.com/edu/hashicups"
    }
  }
}

provider "hashicups" {}

variable "api_key" {
  type = string
}

variable "client_secret" {
  type = string
}

variable "headers" {
  type = list(object({ name = string, value = string }))
}

variable "wo_version" {
  type    = number
  default = 1
}

variable "drop_versions" {
  description = "Omit every version, to show the AlsoRequires validators."
  type        = bool
  default     = false
}

# Models a PUT resource such as mongodbatlas_metric_integration: one root
# wo_version covers the root secret, the nested secret and every list element.
resource "hashicups_wo_put" "this" {
  name       = "metrics"
  api_key_wo = var.api_key
  oauth = {
    client_id        = "metrics-client"
    client_secret_wo = var.client_secret
  }
  headers    = [for h in var.headers : { name = h.name, value_wo = h.value }]
  wo_version = var.drop_versions ? null : var.wo_version
}
