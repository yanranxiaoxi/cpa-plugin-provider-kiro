[English](./README.md) | [简体中文](./README.zh-Hans.md)

# Kiro Provider

[GitHub Releases](https://github.com/yanranxiaoxi/cpa-plugin-provider-kiro/releases) · [GitLab Releases](https://gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-kiro/-/releases)

Use [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (CPA) with Kiro through [AWS SSO OIDC device authorization](https://docs.aws.amazon.com/singlesignon/latest/OIDCAPIReference/API_StartDeviceAuthorization.html). You do not need the Kiro IDE, CLI, an API key or a local callback port.

This third-party plugin is not endorsed by AWS or Kiro. Only use authorized accounts. An AWS grant does not guarantee access to Kiro's undocumented model, billing or inference APIs. The service may change or reject these requests.

## Choose the sign-in method

| CPAMC OAuth entry | Account | Required configuration |
|---|---|---|
| Kiro (Builder ID) | Personal AWS Builder ID | None beyond enabling the plugin |
| Kiro (IAM Identity Center) | Organization-managed account | AWS portal start URL and Identity Center region |

These are two sign-in methods, not regions. Both use the `kiro` credential type. Direct Google or GitHub social sign-in is not supported. The plugin does not read IDE credentials or import refresh tokens.

## Quick start

### 1. Install

Use a plugin-enabled build of CPA v8 and its management panel (CPAMC). Back up your config and auth directory first.
Merge the following into your existing `plugins` section, restart CPA, then install and enable `provider-kiro` in the plugin store.

```yaml
plugins:
  enabled: true
  store-sources:
    - https://cpa.registry.soraharu.com/registry.json
```

Choose **one** source for this plugin. To use another channel, replace the URL above.

| Channel | Source | Platforms |
|---|---|---|
| Stable (GitLab) | `https://cpa.registry.soraharu.com/registry.json` | Linux, macOS 12+, Windows; amd64 and arm64 |
| GitHub Releases | `https://cpa.registry.soraharu.com/github/registry.json` | Same six platforms as Stable |
| Nightly (GitLab) | `https://cpa.registry.soraharu.com/nightly/registry.json` | Linux amd64 only |

**Manual installation:** Choose the ZIP matching the OS and architecture of the **CPA server**. Compare its SHA-256 with
`checksums.txt` (GitHub) or `SHA256SUMS` (GitLab). Extract just the library into CPA's plugin directory, for example
`plugins/linux/amd64/provider-kiro.so`. Keep the filename (`.dylib` on macOS, `.dll` on Windows).
Linux requires glibc 2.17 or newer; musl builds are not supported. Merge the settings below and restart CPA.

```yaml
plugins:
  enabled: true
  configs:
    provider-kiro:
      enabled: true
      # idc_start_url: https://example.awsapps.com/start
      # idc_region: us-east-1
```

For an organization account, uncomment both `idc_…` lines and replace the examples with your actual portal and region. `idc_start_url` must be an HTTPS URL like `https://example.awsapps.com/start`, without a query or fragment. Keep these settings unset for Builder ID only. Profile management currently supports `us-east-1` and `eu-central-1`.

### 2. Sign in

Disable other plugins that register `kiro` or `kiro-idc`. In CPAMC open **OAuth Login** and choose your method. Open the verification link, check the account, the **CPA Kiro Provider** application and its requested permissions on AWS, then approve **only a request you initiated**. Leave CPAMC open while the plugin polls AWS. No callback URL needs to be copied. The device session lasts at most 15 minutes.

### 3. Verify the account

In **Auth Files**, check that the account was saved. Refresh **Quota Management**, choose an ID from the live model list and try a short non-streaming message before testing streaming or tools. Live requests may incur charges.

## Models, billing and accounts

- The plugin reads the model list for each account, with no hard-coded fallback. It handles Claude Messages and translates Kiro events into streaming or non-streaming replies. CPA converts Chat Completions and Responses. Tool calls, images and reasoning depend on the model. Sampling controls, `max_tokens`, stop conditions and tool selection may not propagate; never use them as spending limits.
- The panel can show monthly, active trial and bonus credits. Per-request credits are reported only when metering events arrive. Token counts may be estimated. Unavailable billing data does not mean zero credits.
- Credentials are separated by login method, region, identity and profile. If neither UID nor email is available, a new local identity is used, so signing in again can add a duplicate. If AWS does not supply an organization profile, automatic selection requires exactly one distinct profile.
- CPA supports automatic, individual and bulk refresh. Restrict access to the auth directory and backups: files contain tokens and OIDC registration credentials. Never share a device code or sign-in link.

## Troubleshooting and upgrades

| Symptom | Action |
|---|---|
| Timed out, canceled or restarted | Start a new device session. |
| No organization profile | Check the region, subscription and organization policy. Ask the administrator to confirm the intended profile if more than one is available. |
| Refresh fails after registration expiry or revocation | Sign in again. |
| HTTP 403 after sign-in | Stop retrying and check the account's service permissions and subscription. |

Back up credentials and configuration before updating. Restart CPA after a manual replacement. To roll back, disable the plugin and restore the previous library and corresponding backups. Do not assume other Kiro plugins use a compatible credential format.

## Development and test scope

On Linux, use Go with CGO and a C compiler (tested with Go 1.27.5). Python 3 is only needed for integration testing. The test launches a temporary CPA host against a local fixture. It does not contact a real AWS account.

```sh
go vet ./...
go test -race -ldflags=-linkmode=external -count=3 ./...
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -ldflags '-s -w -X main.version=0.0.0-dev' -o dist/provider-kiro.so .
export CPA_BIN=/absolute/path/to/cli-proxy-api
python3 smoke.py
```

CPA v8.1.29 and v8.1.38 were tested with a simulated upstream: both sign-in methods, two automatic rotations, individual and bulk renewal, saved grants, quota, model discovery and three streaming and non-streaming API formats. Live registration, authentication, credits and paid inference have not been verified.

## License

[MIT](LICENSE). Keep [NOTICE](NOTICE) when redistributing the plugin. The C ABI bridge is adapted from [berry-shake/cpa-opendesign-plugin](https://github.com/berry-shake/cpa-opendesign-plugin).

## Acknowledgements

Codec, tests and logo adapted from [AkkunYo/kiro4cpa-plugin](https://github.com/AkkunYo/kiro4cpa-plugin/tree/4798b24c9d6bcbc415136e4342d1207beba4ba5b). Additional references: [xiaokui-dev](https://github.com/xiaokui-dev/cliproxyapi-kiro-plugin), [JPSAUD501](https://github.com/JPSAUD501/CLIProxyAPI-Kiro-Plugin), [jessebldr](https://github.com/jessebldr/kiro-cpa-plugin), [nguyenha935](https://github.com/nguyenha935/kiro-cpa-plugin). See [NOTICE](NOTICE) and [LICENSE](LICENSE).
