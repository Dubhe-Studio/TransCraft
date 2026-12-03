# TODO

## 项目目标

多人协作的多项目国际化（Internationalization，简称 i18n）管理平台。用户可以在平台上创建项目、添加部件、管理语言，并基于参考语言创建其它语言的翻译。

## 当前进度

- [x] 项目脚手架：Golang + Hertz 后端、Vite + Vue 3 + Arco Design 前端、前后端同源部署、MySQL / PostgreSQL / Redis 依赖环境
- [x] 第一阶段全部核心能力已前后端贯通落地，并通过单元测试、集成测试与 Docker 容器化部署配置验证（后续仍可继续丰富扩展格式与翻译记忆能力）
- 已落地能力涵盖：
  - 用户与站点管理：注册邮箱验证码（支持简单邮件传输协议与开发日志输出）、Argon2id 口令认证、Redis 会话管理、首个用户自动成为站点所有者、邀请码、站点用户组、外链配置与 GitHub 设备授权流（Device Flow）/ 网页开放授权（Web OAuth）双模式登录
  - 项目与四级权限：项目及部件按可配置 slug 寻址、关注与三种排序、项目用户组 `approve` 权限、部件与语言级成员角色体系
  - 翻译工作台：上下布局、五按钮操作、条目批准与建议采纳/驳回闭环、Minecraft 译文格式检查、平铺 JSON 保序解析/导入导出与多维度进度统计
  - 版本控制与迁移：基于原生 `git` 命令的拉取同步、本地脏译文防覆盖、模板键序写出、GitHub 拉取请求集成、基于哈希的消息认证码网络钩子（HMAC-SHA256 Webhook）签名校验，以及 Weblate 在线迁移探测/异步执行/失败重试
  - 容器部署：多阶段 `Dockerfile`、`docker-compose.yml` 一键编排与环境变量注入支持

## 第一阶段

- [x] 用户体系：注册、登录、项目成员与角色权限
- [x] 项目管理：创建项目，在项目下添加部件（对应 `assets/<namespace>` 命名空间）
- [x] 语言管理：内置 Minecraft 全部语种（`zh_cn`、`zh_tw`、`zh_hk`、`lzh`、`en_us`、`ru_ru`、`ja_jp` 等 Minecraft 语言代码）
- [x] 翻译编辑：指定参考语言，基于参考语言创建与维护其它语言的翻译条目
- [x] 文件格式：平铺 JSON，形如 `{ "group.key1": "trans1", "group.key2": "trans2" }`
- [x] 文件掩码与翻译模板：
  - 文件掩码，如 `src/main/resources/assets/<namespace>/lang/*.json`
  - 翻译模板，如 `src/generated/resources/assets/<namespace>/lang/en_us.json`
- [x] 版本控制系统（Version Control System，简称 VCS）集成：Git 同步与 GitHub 拉取请求（Pull Request）
  - 选择仓库分支
  - 可选 fork：fork 仓库名称、fork 分支名称

## 后续规划（未排期）

- [ ] 更多文件格式（嵌套 JSON、`.lang` 等）
- [ ] 翻译记忆与术语库
- [ ] 机器翻译辅助
