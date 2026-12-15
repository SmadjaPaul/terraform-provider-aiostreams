# AIOStreams Provider

The AIOStreams provider manages one complete AIOStreams `UserData` document
through the native `POST /api/v1/user`, `GET /api/v1/user?raw=true` and
`PUT /api/v1/user` API. The API replaces the whole document, so the provider
reads the raw document, overlays only the fields it manages and preserves the
fields it does not own. The provider targets the deployed AIOStreams v2.37.0
contract and uses write-only attributes, which need OpenTofu 1.11 or later.

## Environment variables

The provider reads these variables from the execution environment of the
OpenTofu run. They are never Terraform attributes and never enter the state:

| Variable | Purpose |
|----------|---------|
| `AIOSTREAMS_ENDPOINT` | AIOStreams origin used when the `endpoint` provider attribute is not set. |
| `AIOSTREAMS_OPERATOR_AUTH` | Optional `username:password` pair opening the operator session of a protected instance. |
| `AIOSTREAMS_PASSWORD` | Configuration password used by the refresh and the plan, because OpenTofu does not make a write-only value available to `Read`. |

Do not put these values in Git, in a plan, in the state or in a log.

## Provider configuration

The provider is configured with the `endpoint` attribute; the complete example
is [examples/provider/provider.tf](../examples/provider/provider.tf).

## Schema

### Optional

- `endpoint` (String) AIOStreams HTTPS origin. HTTP is accepted only for a loopback or a Kubernetes Service qualification.

## Resources and data sources

- [`aiostreams_configuration`](resources/configuration.md) owns one complete AIOStreams `UserData` document: family profiles, personas, native presets and addons, services, catalogs, templates, language preferences and JSON overlays.

The provider registers no data source yet, and it never calls `DELETE`: a
resource removed from the configuration produces an error diagnostic and leaves
the remote document untouched.

## Onboarding journey

- [Onboarding journey of a non-admin account](onboarding-journey.md): the end-to-end steps and their result.
