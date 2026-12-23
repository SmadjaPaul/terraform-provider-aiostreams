# Resource: aiostreams_configuration

Manages one complete AIOStreams `UserData` document. The provider reads the
raw document, overlays only the fields it manages and preserves the unknown
fields, so a native change the provider does not own survives a later
reconciliation. The complete example is [examples/resources/aiostreams_configuration/resource.tf](../../examples/resources/aiostreams_configuration/resource.tf).

## Schema

### Required

- `password_wo` (String, Write-only, Sensitive) Configuration password. Supplied on every operation and never persisted.
- `password_wo_version` (Number) Change this value when rotating the write-only password input.

### Optional

- `configuration_json` (String) Non-secret UserData JSON overlay. Secret-shaped fields are rejected; use the write-only secret inputs instead.
- `secrets_json_wo` (String, Write-only, Sensitive) Write-only top-level UserData secret overlay, for example an API key.
- `filters_json` (String) Non-secret UserData filter fields as a JSON object.
- `preferences_json` (String) Non-secret UserData preference fields as a JSON object.
- `preferred_languages` (List of String) Preferred audio languages, for example `fr` then `en`.
- `preferred_subtitles` (List of String) Preferred subtitle languages, for example `fr` then `en`.
- `services` (List of Object) Services of the configuration, with their write-only credentials.
- `addons` (List of Object) Native preset and addon configuration.
- `catalogs` (List of Object) Catalog modifications applied to the native catalogs.
- `templates` (List of Object) Native configuration templates.
- `primary_profile` (Object) The primary family profile.
- `personas` (List of Object) The personas of the configuration, each with its own history and PIN.

### Read-Only

- `uuid` (String) AIOStreams-assigned configuration UUID.
- `managed_fingerprint` (String) Hash of the provider-managed non-secret fields, used for the drift detection.

### Nested attributes

- `services`: `id` (Required, String), `enabled` (Optional, Boolean), `credentials_json_wo` (Optional, Write-only, Sensitive String).
- `addons`: `type` (Required, String), `instance_id` (Required, String), `enabled` (Required, Boolean), `options_json` (Optional, String), `options_json_wo` (Optional, Write-only, Sensitive String), `category` (Optional, String).
- `catalogs`: `id` (Required, String), `type` (Required, String), `name` (Optional, String), `enabled` (Optional, Boolean), `show_on_home` (Optional, Boolean), `only_on_discover` (Optional, Boolean), `only_on_search` (Optional, Boolean), `disable_search` (Optional, Boolean), `addon_name` (Optional, String).
- `templates`: `id` (Required, String), `version` (Required, String), `url` (Optional, String), `dismissed_version` (Optional, String), `ignored` (Optional, Boolean).
- `primary_profile` and `personas`: `id` (Required, String, `personas` only), `name` (Optional, String), `avatar` (Optional, String), `variants` (Optional, List of String), `trackers` (Optional, List of String), `hidden` (Optional, Boolean), `history` (Optional, String, `personas` only), `lock_wo` (Optional, Write-only, Sensitive String), `lock_wo_version` (Optional, Number).

## Import

The import identifier is the AIOStreams UUID of the configuration:

```shell
tofu import aiostreams_configuration.family 8f1c2b6e-1d4a-4f7b-9c0e-2a5d3f6b8e11
```

The imported state only holds the `uuid`. The write-only `password_wo` and
`password_wo_version` must be set in the configuration before the next refresh
or plan, because OpenTofu never restores a write-only value from the state.
The refresh and the plan also need `AIOSTREAMS_PASSWORD` in the provider
environment: `Read` uses that variable, not `password_wo`, and fails with
"Missing AIOStreams read credential" when it is absent. The provider warns
about both at import time.

## Destroy

The provider never calls `DELETE` on the AIOStreams API. Destroying the
resource produces an error diagnostic and leaves the remote `UserData` document
untouched: the remote account keeps its services, presets, catalogs and
personas. A configuration is removed only through the native AIOStreams
administration interface, outside Terraform.
