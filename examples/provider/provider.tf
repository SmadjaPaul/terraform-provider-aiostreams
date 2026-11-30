terraform {
  required_providers {
    aiostreams = {
      source  = "registry.terraform.io/SmadjaPaul/aiostreams"
      version = "~> 0.1"
    }
  }
}

variable "aiostreams_endpoint" {
  type        = string
  description = "AIOStreams HTTPS origin. Fictitious value."
  default     = "https://aiostreams.example.invalid"
}

provider "aiostreams" {
  endpoint = var.aiostreams_endpoint
}
