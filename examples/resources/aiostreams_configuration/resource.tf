variable "aiostreams_password" {
  type        = string
  description = "Configuration password of the AIOStreams account. Fictitious value."
  default     = "example-only-not-a-secret"
  sensitive   = true
}

variable "aiostreams_secrets_json" {
  type        = string
  description = "Write-only top-level UserData secret overlay, as a JSON object. Fictitious value."
  default     = "{\"apiKey\": \"example-only-not-a-secret\"}"
  sensitive   = true
}

variable "aiostreams_service_credentials_json" {
  type        = string
  description = "Write-only service credential map, as a JSON object. Fictitious value."
  default     = "{\"token\": \"example-only-not-a-secret\"}"
  sensitive   = true
}

variable "aiostreams_persona_pin" {
  type        = string
  description = "PIN of the persona profile. Fictitious value."
  default     = "0000"
  sensitive   = true
}

resource "aiostreams_configuration" "family" {
  password_wo         = var.aiostreams_password
  password_wo_version = 1

  preferred_languages = ["fr", "en"]
  preferred_subtitles = ["fr", "en"]

  configuration_json = jsonencode({ formatter = { id = "torbox" } })

  secrets_json_wo = var.aiostreams_secrets_json

  services = [
    {
      id                 = "aiostreams"
      enabled            = true
      credentials_json_wo = var.aiostreams_service_credentials_json
    }
  ]

  primary_profile = {
    name = "Family"
  }

  personas = [
    {
      id              = "kid"
      name            = "Kid"
      lock_wo         = var.aiostreams_persona_pin
      lock_wo_version = 1
    }
  ]
}
