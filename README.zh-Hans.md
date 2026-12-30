[English](./README.md) | [简体中文](./README.zh-Hans.md)

# Kiro Provider

[GitHub Releases](https://github.com/yanranxiaoxi/cpa-plugin-provider-kiro/releases) · [GitLab Releases](https://gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-kiro/-/releases)

通过 [AWS SSO OIDC 设备授权](https://docs.aws.amazon.com/singlesignon/latest/OIDCAPIReference/API_StartDeviceAuthorization.html)将 Kiro 接入 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)（CPA）。无需安装 Kiro IDE 或 CLI，无需填写 API Key，也无需开放本地回调端口。

本插件非 AWS 或 Kiro 官方产品，仅供获准使用的账号接入。AWS 授权成功不代表拥有 Kiro 未公开模型、账单或推理接口的访问权限。服务端可能更改接口或拒绝第三方请求。

## 选择登录方式

| CPAMC 登录入口 | 账号类型 | 必需配置 |
|---|---|---|
| Kiro (Builder ID) | 个人 AWS Builder ID | 启用插件即可 |
| Kiro (IAM Identity Center) | 组织管理的账号 | AWS 组织门户起始地址和 Identity Center 区域 |

两个入口是不同登录方式，并非区服，共用 `kiro` 凭据类型。不支持直接使用 Google 或 GitHub 社交账号登录。插件不读取 IDE 登录缓存，也不导入刷新令牌。

## 快速开始

### 1. 安装

请使用支持原生插件的 CPA v8 和管理面板 CPAMC。先备份配置和认证目录。将以下配置合并到现有 `plugins` 节点，重启 CPA，再到插件商店安装并启用 `provider-kiro`。

```yaml
plugins:
  enabled: true
  store-sources:
    - https://cpa.registry.soraharu.com/registry.json
```

同一插件**只选一个来源**。如需切换通道，替换上面的地址即可。

| 通道 | 插件源 | 支持平台 |
|---|---|---|
| 正式版（GitLab） | `https://cpa.registry.soraharu.com/registry.json` | Linux、macOS 12+、Windows，各支持 amd64 和 arm64 |
| GitHub Releases | `https://cpa.registry.soraharu.com/github/registry.json` | 与正式版相同的六个平台 |
| Nightly（GitLab） | `https://cpa.registry.soraharu.com/nightly/registry.json` | 仅 Linux amd64 |

**手动安装**：按 **CPA 服务器**的系统和架构下载 ZIP，用 GitHub 的 `checksums.txt` 或 GitLab 的 `SHA256SUMS` 核对 SHA-256。只将动态库解压到插件目录，例如 `plugins/linux/amd64/provider-kiro.so`，保留原文件名。macOS 使用 `.dylib`，Windows 使用 `.dll`；Linux 需要 glibc 2.17 或更高版本，不支持 musl。合并以下配置并重启 CPA。

```yaml
plugins:
  enabled: true
  configs:
    provider-kiro:
      enabled: true
      # idc_start_url: https://example.awsapps.com/start
      # idc_region: us-east-1
```

组织账号需取消两行 `idc_…` 配置的注释，替换为真实门户和区域。`idc_start_url` 必须是类似 `https://example.awsapps.com/start` 的 HTTPS 地址，不带查询参数或片段。只使用 Builder ID 时请留空。当前组织档案管理支持 `us-east-1` 和 `eu-central-1`。

### 2. 登录账号

停用其他注册 `kiro` 或 `kiro-idc` 的插件。在 CPAMC 的 **OAuth 登录**中选择对应入口，打开验证链接，在 AWS 页面核对账号、应用名称 **CPA Kiro Provider** 和权限，**只批准自己发起的授权**。保持 CPAMC 打开，等待插件轮询 AWS；不用复制回调 URL。设备授权会话最多保留十五分钟。

### 3. 验证接入

在**认证文件**中确认账号已保存，刷新**额度管理**，从实时列表选择模型 ID。先发送一条简短的非流式消息，再测试流式和工具调用。真实请求可能产生费用。

## 模型、积分和账号管理

- 模型目录按账号动态读取，没有写死的兜底列表。插件处理 Claude Messages，将 Kiro 事件转换为流式或非流式回复，Chat Completions 和 Responses 由 CPA 转换。工具调用、图片输入和推理能力视模型而定。采样参数、`max_tokens`、停止条件及工具选择不一定透传，不能把这些参数作为消费上限。
- 额度页可显示套餐积分及仍然有效的试用和赠送积分。单次请求仅在收到计量事件时上报 Credits。Token 计数可能为估算值。查不到额度不代表积分已用完。
- 按登录方式、区域、身份及档案区分凭据。若上游未提供 UID 和邮箱，则使用新的本地标识，重复登录可能增加账号记录。组织账号若未直接返回档案，仅在发现唯一可用档案时自动选择。
- CPA 支持自动、单独和批量续期。认证文件内含令牌和 OIDC 应用注册凭据，请限制认证目录和备份的访问权限，不要分享设备码或登录链接。

## 排错与升级

| 现象 | 处理方法 |
|---|---|
| 超时、取消或重启 | 重新发起设备授权。 |
| 找不到组织档案 | 检查区域、订阅和组织策略。存在多个档案时请联系管理员确认目标档案。 |
| 应用注册过期或授权撤销导致续期失败 | 重新登录。 |
| 登录后收到 HTTP 403 | 停止重试，核实订阅和服务访问权限。 |

升级前备份凭据和配置。手动替换动态库后重启 CPA。回退时停用插件，恢复原动态库及对应备份。不要假设其他 Kiro 插件生成的认证文件兼容本插件。

## 开发与验证范围

以下为 Linux 示例，需要 Go、CGO 和 C 编译器（已使用 Go 1.27.5 测试）。只有集成测试需要 Python 3。测试使用临时 CPA 进程和本地模拟服务，不连接真实 AWS 账号。

```sh
go vet ./...
go test -race -ldflags=-linkmode=external -count=3 ./...
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -ldflags '-s -w -X main.version=0.0.0-dev' -o dist/provider-kiro.so .
export CPA_BIN=/absolute/path/to/cli-proxy-api
python3 smoke.py
```

已使用 CPA v8.1.29 和 v8.1.38 验证模拟上游：两类登录、连续两次自动续期、单独和批量续期、凭据落盘、额度与模型查询，以及三种 API 格式的流式和非流式请求。尚未使用真实账号验证应用注册、登录、积分与付费推理。

## 许可证

[MIT](LICENSE)。再分发时请保留 [NOTICE](NOTICE)。C ABI 桥接代码改编自 [berry-shake/cpa-opendesign-plugin](https://github.com/berry-shake/cpa-opendesign-plugin)。

## 参考项目与致谢

协议转换、测试和图标改编自 [AkkunYo/kiro4cpa-plugin](https://github.com/AkkunYo/kiro4cpa-plugin/tree/4798b24c9d6bcbc415136e4342d1207beba4ba5b)。同时参考 [xiaokui-dev](https://github.com/xiaokui-dev/cliproxyapi-kiro-plugin)、[JPSAUD501](https://github.com/JPSAUD501/CLIProxyAPI-Kiro-Plugin)、[jessebldr](https://github.com/jessebldr/kiro-cpa-plugin) 与 [nguyenha935](https://github.com/nguyenha935/kiro-cpa-plugin)。详见 [NOTICE](NOTICE) 和 [LICENSE](LICENSE)。
