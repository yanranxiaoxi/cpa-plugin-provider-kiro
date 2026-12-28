# Kiro · CPA 原生插件（开发版）

第三方实现，非 AWS 或 Kiro 官方产品。仅用于已获授权的账号和服务。AWS 设备授权成功不代表有权使用 Kiro 的非公开模型接口。未实测真实账号；服务端可以拒绝第三方请求。不要把授权链接、设备码或认证文件发给他人。

## 安装与登录

1. 使用支持原生插件的 Linux amd64 glibc 版 CPA（已在 8.1.29 和 8.1.38 做模拟集成测试）。备份认证目录；停用占用 `kiro` 或 `kiro-idc` 的其他插件。将 ZIP 内的 `provider-kiro.so` 单独放入 CPA 的插件目录，保留文件名。合并以下配置并重启 CPA：

```yaml
plugins:
  enabled: true
  configs:
    provider-kiro:
      enabled: true
      # 仅 IAM 组织入口需要，改为你组织实际的 AWS 门户、所在区域：
      # idc_start_url: https://example.awsapps.com/start
      # idc_region: us-east-1
```

2. 在 CPAMC → OAuth 登录中，个人 AWS Builder ID 选择 **Kiro (Builder ID)**；已配置组织的用户选择 **Kiro (IAM Identity Center)**。这两项是登录方式，不是国内和国际区。GitHub / Google 社交登录不是 Builder ID，当前不支持直接登录，也不导入 IDE 缓存或 Refresh Token。
3. 点击本次会话生成的 AWS 验证链接，只在 AWS 页面确认自己发起的设备授权，检查账号、应用名称 CPA Kiro Provider 和权限。保持 CPAMC 打开等候轮询；无需回调端口、粘贴 URL 或手填 API Key。设备码最多保留 15 分钟，过期、重启或取消后请重新发起。若缺少可用验证链接或组织不允许设备授权，请停止并核对组织策略。
4. 在认证文件页确认已保存，刷新模型和额度。以实际目录中的 ID 调用一个模型，先发简短请求，真实请求可能计费。建议先验证非流式，再测试流式和工具调用。若授权、模型或推理返回 403，核对订阅和服务授权，不要反复重试。

## 实现与限制

- 两个入口共用 `kiro` 凭据类型、执行器与额度提供器。按入口、地区、身份和档案区分账号；拿不到 UID 和邮箱时使用单次登录的本地 ID，此时重复登录可能增加记录。组织需要明确档案；未返回档案时仅自动选中唯一可用项。当前组织档案管理仅覆盖 `us-east-1` 和 `eu-central-1`。
- CPA 托管自动、单独和批量续期。应用注册密钥过期、授权撤销时需重新登录。认证目录内含令牌和 OIDC 注册信息，应限制访问和备份权限。没有后台扫描 CLI 凭据，不需要安装 Kiro 客户端或代理进程。
- 模型按账号动态分页读取，无静态兜底。支持 Claude Messages，Chat Completions 和 Responses 由 CPA 转换；支持事件流、工具调用和结果、图片和部分推理模型。非所有采样参数、`max_tokens`、停止条件或工具选择都能透传，不能将这些参数作为消费上限。模型能力以服务端为准。
- 额度展示套餐、有效试用和赠送积分。单次 Credits 仅在收到计量事件时上报，Token 缺失时为估算。额度接口无权限不等同于积分耗尽。上游授权及额度接口是社区观察到的行为，随时可能变更。
- 编译与模拟验证方法见 [英文说明](README.md)。真实账号尚未验证 AWS 应用注册、实际登录、积分及付费推理。

## 参考项目与致谢

协议转换、测试和图标改编自 [AkkunYo/kiro4cpa-plugin](https://github.com/AkkunYo/kiro4cpa-plugin/tree/4798b24c9d6bcbc415136e4342d1207beba4ba5b)。同时参考 [xiaokui-dev](https://github.com/xiaokui-dev/cliproxyapi-kiro-plugin)、[JPSAUD501](https://github.com/JPSAUD501/CLIProxyAPI-Kiro-Plugin)、[jessebldr](https://github.com/jessebldr/kiro-cpa-plugin) 与 [nguyenha935](https://github.com/nguyenha935/kiro-cpa-plugin)。详见 [NOTICE](NOTICE) 和 [LICENSE](LICENSE)。
