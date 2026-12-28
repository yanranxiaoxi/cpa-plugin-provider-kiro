# Kiro native CPA provider — development preview

[简体中文与配置示例](README.zh-Hans.md)

Independent, not endorsed by AWS. Use only with authorization. The device flow is based on [AWS SSO OIDC](https://docs.aws.amazon.com/singlesignon/latest/OIDCAPIReference/API_StartDeviceAuthorization.html); model, billing and inference calls rely on undocumented service behavior. A valid OAuth grant does not guarantee access. No live account or paid requests were tested.

Extract `provider-kiro.so` into the plugin directory of a glibc Linux amd64 CPA installation. Disable competing `kiro` providers, enable `plugins.enabled` and `plugins.configs.provider-kiro.enabled`, then restart CPA. In CPAMC choose **Kiro (Builder ID)** for an individual AWS Builder ID. For **Kiro (IAM Identity Center)** configure `idc_start_url` and `idc_region` under the plugin first. Profile management covers us-east-1 and eu-central-1. Only approve your own device request on the AWS page. No callbacks, CLI credential import or social login. Protect the auth directory and reauthorize when the grant or client registration expires.

Dynamic models, quotas, refresh, streaming and non-streaming Messages; CPA translates Chat Completions and Responses. Sampling, output limits and tool selection are not guaranteed to propagate. Actual access and charges depend on the service. Do not rely on token estimates as spending limits.

## Build and test

Use Go with CGO and a C compiler (tested with Go 1.27.5). The integration test requires Python 3 and a real CPA binary, not a running server. It launches a disposable loopback host and uses a compile-time test overlay for the upstream network. Tests cover both login entries, two automatic renewals, bulk and individual refresh, saved grants, models, quota, and all three protocols in both modes. Production builds never use the overlay.

```sh
go vet ./...
go test -race -ldflags=-linkmode=external -count=3 ./...
CPA_BIN=/absolute/path/to/cli-proxy-api python3 smoke.py
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -ldflags '-s -w -X main.version=0.1.0-dev' -o provider-kiro.so .
```

## Acknowledgements

Codec, tests and logo adapted from [AkkunYo/kiro4cpa-plugin](https://github.com/AkkunYo/kiro4cpa-plugin/tree/4798b24c9d6bcbc415136e4342d1207beba4ba5b). Additional references: [xiaokui-dev](https://github.com/xiaokui-dev/cliproxyapi-kiro-plugin), [JPSAUD501](https://github.com/JPSAUD501/CLIProxyAPI-Kiro-Plugin), [jessebldr](https://github.com/jessebldr/kiro-cpa-plugin), [nguyenha935](https://github.com/nguyenha935/kiro-cpa-plugin). See [NOTICE](NOTICE) and [LICENSE](LICENSE).
