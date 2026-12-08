# proxy2api

> [English](README.md) | **中文文档**

**由 ChatGPT 号池支撑的 OpenAI 兼容图像生成网关。** 把一池上游 ChatGPT 网页会话变成稳定、可计费、生产级的 Images API——自带自动化账号供给、额度感知调度与完整的运营后台。

后端：Go + [fun](https://github.com/chiyilab/fun) 单端点 RPC + sqlc/SQLite。前端：Vue 3 + TypeScript + Naive UI。单容器部署，源码仓库即全部构建输入。

![License](https://img.shields.io/badge/license-MIT-blue)

## 它做什么

```
你的用户 ───── vivid 协议 ─────▶ proxy2api ──网页协议──▶ ChatGPT 号池
                                      │
                                      ├─ 号池：健康度、额度、冷却
                                      ├─ 邮箱池：验证邮件收取
                                      └─ 注册机：自动化账号供给
```

下游调用方看到的是熟悉的 OpenAI 接口面：

| 方法 | 路径 | 说明 |
|---|---|---|
| `POST` | `/v1/generate` | 生成任务——NDJSON 流式：首帧携带 `jobId`，空行心跳保活，终态帧返回签名下载链；断流后重发 `{"jobId"}` 续等 |
| `POST` | `/v1/uploads` | 参考素材预签名上传会话 |
| `PUT` | `/v1/upload/{key}` | HMAC 短链上传（免 Bearer） |
| `GET` | `/v1/file/{key}` | HMAC 短链下载产物与参考素材 |
| `GET` | `/v1/models` | 已启用模型与能力规格（vivid 形状） |
| `GET` | `/v1/balance` | 按协议约定返回 404——号池上游无余额概念 |

对外协议面为 **vivid 协议**——与 vivid2api / image2api 上游渠道同一契约，proxy2api 可作为渠道直接级联进 image2api 网关。OpenAI 风格端点（`/v1/images/generations`、`/v1/images/edits`）保留兼容存量客户端。
| `GET` | `/v1/models` | 可用模型列表 |

上游侧，所有难题都在网关内部闭环：

- **会话工程**：sentinel 握手、PoW/Turnstile 求解、SSE 流式与空闲看门狗、会话轮询带审核拒绝快速失败
- **参考图管线**：参考图直传、输入/产物 ID 隔离——输入参考图永远不会被当成产物回传
- **额度感知调度**：按号探测额度、限额冷却、失败自动换号——重试不会把整池烧穿
- **自我愈合的供给**：Outlook 邮箱池收取验证邮件；注册机端到端供给新号入池

## 运营后台

| 页面 | 内容 |
|---|---|
| 仪表盘 | KPI、号池健康度、额度概览 |
| 号池 | 账号库存、状态、并发数、冷却 |
| 邮箱 | 验证邮件邮箱池 |
| 模型 | 模型映射与可用性 |
| 日志 | 每请求可追溯——提示词、账号、耗时、失败原因 |
| 统计 | 每日报表，90 天序列 |
| 设置 | 计费、注册、系统配置 |

## 内建计费

按张计价 + 用户余额，后台签发 API Key，每次生成自动记账，日报表统计。失败的生成不会静默扣费——计费绑定任务终态。

## 部署（Docker / Dokploy）

仓库根目录 `docker-compose.yml` 内嵌完整多阶段构建（`dockerfile_inline`）——不需要独立 Dockerfile。Dokploy 上创建 **Compose** 服务直接粘贴即可。

**必填环境变量：**

| 变量 | 说明 |
|---|---|
| `JWT_SECRET` | 登录态签名密钥。**不固定则重启后所有登录态失效** |
| `DATA_SECRET` | 凭据/API Key 落库 AES-256-GCM 密钥。**改了旧密文全部解不开——固定一次并离线备份** |

**可选：**

| 变量 | 默认 | 说明 |
|---|---|---|
| `APP_DOMAIN` | `proxy1.cyi.cc` | Traefik 路由域名 |
| `LOG_RETENTION_DAYS` | `1` | 请求日志保留天数（`≤0` 不清理） |
| `GOMEMLIMIT` | `24GiB` | Go 堆软上限 |
| `MEM_LIMIT` | `28g` | 容器内存硬上限 |

**存储**：`/data` 单卷——SQLite（账号、设置、日志）全在里面，容器重建不丢数据。

**健康检查**：`/livez` `/healthz` `/readyz` 内置，compose 已接好探针。

## 安全注意

- 所有上游凭据 AES-256-GCM 加密落库；加密密钥永不入库
- `DATA_SECRET` 是系统里最重要的秘密——丢了它等于重导全部账号
- 本项目会自动化交互第三方网页服务。请自行确保遵守对方条款与适用法律；使用你自己的账号与基础设施。

## License

MIT
