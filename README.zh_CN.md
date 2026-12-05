<div align="center">

# TransCraft

**面向 Minecraft 风格翻译的协作式国际化（Internationalization，简称 i18n）管理平台：创建项目、组织部件、管理语言，基于参考语言完成翻译。**

[English](README.md) | 简体中文

</div>

## 项目简介

TransCraft 是一个多人协作的多项目翻译管理平台，面向 Minecraft 风格的资源翻译场景：平铺 JSON 语言文件（`{ "group.key1": "trans1", "group.key2": "trans2" }`）、Minecraft 全部语种的语言代码（`zh_cn`、`zh_tw`、`zh_hk`、`lzh`、`en_us`、`ru_ru`、`ja_jp` 等）、`src/main/resources/assets/<namespace>/lang/*.json` 文件掩码与 `src/generated/resources/assets/<namespace>/lang/en_us.json` 翻译模板。翻译可通过 Git 同步并以 GitHub 拉取请求提交，支持选择仓库分支或基于 fork 协作。

平台正在积极开发中，路线图与进度见 [TODO.md](TODO.md)。

## 部署

### Docker Desktop 一键部署测试（推荐）

预构建的多架构镜像（支持 `linux/amd64` 与 `linux/arm64`）会在推送至 `main` 分支或版本标签时自动发布至 GitHub 容器镜像仓库（GitHub Container Registry，简称 GHCR）：`docker pull ghcr.io/dubhe-studio/transcraft:latest`。

```bash
docker compose up -d --build             # 启动 PostgreSQL 17、Redis 7 与 TransCraft（访问 http://127.0.0.1:8080）
```

常用环境变量（可在 `docker-compose.yml` 或终端环境变量中注入）：
- `TRANSCRAFT_ENCRYPTION_KEY`：加密落库 GitHub `Client Secret` 与 Git 访问令牌的主密钥（生产环境务必更换为高熵随机串）。
- `TRANSCRAFT_PUBLIC_URL` / `TRANSCRAFT_TRUSTED_PROXY`：对外访问根地址及反向代理请求头信任开关，用于生成 GitHub 开放授权（Open Authorization，简称 OAuth）回调地址。
- `TRANSCRAFT_GITHUB_TOKEN`：可选的站点级 GitHub 机器人访问令牌，供 Git 推送与发起拉取请求使用。

### 本地源码构建运行

前置条件：Docker（或本机 PostgreSQL / MySQL 与 Redis）、Go 1.27+、Node.js 24+ 与 pnpm。

```bash
docker compose up -d postgres redis      # 仅启动数据库与 Redis

cd web && pnpm install && pnpm build     # 构建前端到后端模块内
cd .. && go build -o transcraft-server.exe ./cmd/server

./transcraft-server.exe                  # 浏览器访问 http://127.0.0.1:8080
```

前端产物内嵌进后端二进制并同源托管，部署时只需携带可执行文件与 `configs/config.yaml`（含数据库、Redis、安全密钥、邮件发信与 Git 工作区配置）。

## 社区

- [行为准则](CODE_OF_CONDUCT.zh_CN.md) — 所有参与者应遵守的社区规范
- [参与贡献](CONTRIBUTING.zh_CN.md) — 开发环境搭建与贡献流程
- [TODO](TODO.md) — 路线图与进度

## 许可证

TransCraft 基于 [GNU Affero 通用公共许可证 v3.0](LICENSE) 发布。
