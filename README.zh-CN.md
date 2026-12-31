# FolioSpace Library

[English](README.md) · [官网](https://foliospace.app/) · [Docker Hub](https://hub.docker.com/r/funland/foliospace-library) · [Client API](docs/api/client-v1.md) · [中文接入摘要](docs/api/client-v1.zh-CN.md) · [MCP](docs/mcp/usage.md)

FolioSpace Library 是串联 **FolioSpace Reader、FolioLume Player、SpatialEMU** 的可选自托管内容基础层。它通过 Docker/Compose 运行在 Mac、Windows、Linux 电脑或兼容 NAS 上，索引你自己的电子书、PDF、漫画、游戏文件和本地视频，提供目录、元数据、媒体 URL、阅读进度及已实现的私人状态接口。

三款客户端负责阅读、观影和复古游戏体验，也都可以独立使用支持的文件或来源。1.03 在既有目录、直接/Range 传输和 HLS 之外加入完整影片作品库、海报、季集、多版本、播放进度与继续观看/下一集接口。兼容的 FolioLume 测试客户端已接入，公开商店版本是否包含这些功能需另行确认。服务端收录某种格式，并不保证每款客户端都能播放。

**欢迎其他客户端接入。** 你可以用 [Client API v1](docs/api/client-v1.md#external-client-quick-start) 开发阅读器、目录浏览器、游戏前端或媒体客户端。已有接口保持稳定兼容，新增字段按能力发现处理；具体互通仍需验证实际客户端与媒体。

当前版本：[Library 1.16.2](https://github.com/funland/foliospace-Library/releases/tag/v1.16.2)，独立 MCP 版本为 **1.04**。完整开发说明、环境配置与历史版本记录见 [英文 README](README.md)。

## 1.16.2 超长 JPEG 缩略图修复

符合安全预览预算的超长 JPEG 页面改用低分辨率解码，避免超过普通图像边长限制而无法生成缩略图。原始文件不变。[1.16.2 发布说明](docs/releases/1.16.2.md)

## 1.16.1 资源目录排版修复

设置页的资源目录卡片会随窗口宽度调整列数。长路径可换行，操作按钮留在各自的卡片中，排除目录可以逐行编辑。[1.16.1 发布说明](docs/releases/1.16.1.md)

## 1.16：FolioLume 跨设备目录同步

兼容新版 FolioLume，可通过自建 Library 在设备间同步已应用的片名、资料和封面。服务端需启用鉴权和 `FOLIOSPACE_CLOUD_CATALOG_SYNC=true`。新增 5 分钟有效的六位一次性配对码，旧绑定仍可使用。[设置与兼容性](docs/releases/1.16.md)

## 1.15 漫画页码跳转与 RAR／CBR

网页漫画支持直接输入页码，适用于单页、双页和条漫。扫描可识别单卷 RAR／CBR 漫画及其内嵌的一层 ZIP／CBZ 章节。[1.15 发布说明](docs/releases/1.15.md)

## 1.12.4 Nintendo Switch 入库

普通扫描自动识别 NSP、XCI 和 NRO，可按 Nintendo Switch 筛选、显示同名封面并下载原文件。Switch 条目仍显示「待整理」。[1.12.4 发布说明](docs/releases/1.12.4.md)

## 1.12.3 书籍封面加载优化

封面加载时，书名和卡片位置保持稳定。每张封面就绪后独立淡入，缓存命中可直接显示，并跟随浏览器的减少动态效果设置。[1.12.3 发布说明](docs/releases/1.12.3.md)

## 1.12.2 漫画阅读方向与高分辨率预览

网页漫画支持左右阅读方向和跨页对齐。受支持的超大 JPEG 封面和内页可在线预览，原始文件不变。[1.12.2 发布说明](docs/releases/1.12.2.md)

## 1.12.1 网页 EPUB 全屏

网页版 EPUB 阅读器在全屏时会充分利用可用阅读区域，支持单页和双页模式。退出全屏后恢复窗口布局。[1.12.1 发布说明](docs/releases/1.12.1.md)

## 1.12 网页漫画全屏

进入全屏后，漫画会按原比例放大到可用区域，整页保持可见。双页在宽屏并排、窄屏上下排列，落单末页使用整个阅读区域。[1.12 发布说明](docs/releases/1.12.md)

## 1.11：面向 Agent 的资料库工作流

- 增加基于 SQL 的书目列表与跨媒体检索，以及分页漫画导航。
- 读取已存储的书籍和游戏诊断，不打开媒体文件、不启动修复。
- 为单个视频检索 TMDB 候选，展示元数据预览，再凭有效回执和明确确认应用选择。
- `/api/client/info` 新增 `catalogSearchV1`、`storedDiagnosticsV1`、`videoMetadataWorkflowV1` 三项能力。MCP 1.04 新增 9 个工具，总计 71 个，保留此前 62 个工具。

官方 Library 1.10 没有这些新增 API；使用新工作流需要同时更新 Library 与 MCP，并检查能力标记。新增工作流复用现有数据库结构。升级前备份 `/config`，选择空闲维护窗口：正常启动可能处理既有后台任务，元数据检索和应用也会写入状态。发布或拉取镜像不会自动替换你的容器。

参见 [1.11 双语发布说明与升级注意事项](docs/releases/1.11.md) 和 [MCP 工作流说明](docs/mcp/library-workflows.md)。

## 历史版本 1.10：目录更清晰，阅读更可靠

- 增加“电子书 / 漫画”切换和 EPUB/PDF 筛选，整理漫画目录层级，减少父子目录重复展示。
- 接入 Calibre 书名、作者和封面，清洗自动生成的书籍、漫画和视频标题，保留手动修正。
- 资源库管理移入设置，统一首页视频标题，已读完的书不再出现在“继续阅读”。
- 修复 EPUB 左右方向键翻页，改善双栏宽度和进度恢复，修正章节名、生僻字图片与脚注跳转。
- 重扫、归属整理及游戏分析保留条目 ID、进度、收藏和手动元数据；混合库不再误触发旧游戏分析。
- 明确标记确认损坏、空文件和全零文件，从“最近添加”隐藏，同时保留记录、原因和原路径；文件恢复后保留历史错误。

服务器主要做索引、元数据与原文件供给，解码播放交给客户端；不新增持续转码负担，旧 HLS 兼容路径保留。
此前阅读、游戏、CIA、MAME/FBNeo、PC-98 字体、Triforce 和断点下载功能均保留。
Mac/iPad 开发测试包已安装；跨设备联调和其他平台实机验收不等同于编译通过，也不代表本次发布更新了 App Store 客户端。

**TMDB 默认关闭，部署者必须自行申请并配置 API Read Access Token。** 不提供共享开发者密钥；自备令牌和开源许可不自动等于商业使用授权。密钥不得写入仓库、URL、日志或截图，还需遵守 TMDB 条款与署名要求。[配置与许可注意事项](docs/tmdb-setup.zh-CN.md) · [完整发布说明](docs/releases/1.10.md)。

## 产品与下载

| 产品 | 个人内容体验 | 官方入口 |
| --- | --- | --- |
| **FolioSpace Reader** | iPhone、iPad、Apple Vision Pro 原生阅读器，阅读 EPUB、PDF、漫画和条漫；可导入本地文件离线阅读，也可选择连接 Library。 | [App Store](https://apps.apple.com/app/id6765784590) · [产品官网](https://reader.foliospace.app/) |
| **FolioLume Player** | 管理和观看个人影片收藏，支持兼容的本地/网络来源及蓝光 ISO/BDMV 播放和菜单。当前商店列出 iPhone、iPad、Mac、Apple Vision Pro、Apple TV，实际能力受设备、编码与版本影响。 | [App Store](https://apps.apple.com/app/id6812153528) · [产品官网](https://foliolume.app/) |
| **SpatialEMU** | 使用自己的兼容复古游戏文件，可本地导入，也可浏览 Library 目录、同步支持的存档和游玩记录。Apple 客户端覆盖 iPhone、iPad、Vision Pro、Apple TV、Apple silicon Mac；Windows 为独立下载。 | [App Store](https://apps.apple.com/app/id6771768889) · [产品官网](https://spatialemu.com/) · [下载页](https://spatialemu.com/downloads/) |

平台信息于 2026-10-10 对照官方站点与商店核实，当前设备和地区可用性以 App Store 为准。Reader 官网介绍的是原生应用；Library 自带的 Web 阅读器由你自己的服务提供。Player 的蓝光能力不代表 Library 视频 API 已支持原盘目录和菜单。MCP 支持目录检索、已存储诊断、经预览确认的视频元数据更新，以及 manifest、状态和扫描操作；一句话下载并播放仍不是已实现的产品能力。

Library 不提供第三方内容目录、书籍、影片、ROM、BIOS 或固件。它只索引和传输你提供、拥有合法使用权限的文件。照片和更广泛的空间媒体索引仍属产品方向。许可见 [LICENSE](LICENSE)，英文 README 保留完整许可说明。

## 开始使用

1. 按 [Docker 到 SpatialEMU 新手教程](docs/spatialemu-quickstart.zh-CN.md) 或 [Compose 指南](COMPOSE-QUICKSTART.md) 准备持久可写的 `/config` 及只读媒体挂载。
2. 启动服务并打开 `http://<Docker 主机>:8080`，完成首次设置，创建 token 和资料库。
3. 在支持的客户端中填写服务地址及同一 token。无需 NAS，也无需修改代码；Library 目前通过 Linux AMD64/ARM64 Docker 镜像运行，没有独立原生 macOS 服务端应用。

环境变量 `FOLIOSPACE_API_TOKEN` 非空时优先使用它；为空时，首次设置保存的 token 哈希仍会启用认证。不要把空环境变量理解为关闭认证。跨不可信网络使用 HTTPS，客户端用 Bearer header 传 token，并保存在系统钥匙串等安全存储中。

## 开发其他客户端

[中文 API 接入摘要](docs/api/client-v1.zh-CN.md) 给出最短流程和限制；[英文 API 参考](docs/api/client-v1.md) 包含请求、响应、分页、错误、进度、游戏及视频 manifest。

- 先读 `/api/auth/status`、`/api/client/info`，按实际能力启用功能。
- 首页只有有限 shelves，完整目录通过 books/games/videos 分页接口获取。
- 媒体 URL 是不透明服务 URL，必须保留 query 和编码；不要从路径字段重建下载地址。
- book/game/video DTO 不暴露源文件路径，但 collection 仍有 legacy `directoryPath`，应视为敏感元数据并在共享日志中脱敏。
- profile 是共享实例内的状态分区，不是独立账户或访问权限隔离。
- 正常服务启动默认关闭 resolver，Dockerfile/Compose 未覆盖该配置；直接构造 HTTP Server 的默认值不同，因此以能力发现为准。不要绕过运行时兼容性冲突。

## 界面截图

以下为 2026-10-11 从用户确认的测试环境取得的真实英文界面截图，内容采用公有领域或开放许可演示素材。完整英文截图见 [Screenshots](README.md#screenshots)，素材来源、署名和原始版本见 [截图记录](docs/screenshots/README.md)。它们没有修改版本标签，不是 1.03 实拍认证或原生客户端/模拟器实机验收；对应影片管理代码已纳入 1.03。

![英文 Web 阅读器展示 Pepper and Carrot](docs/screenshots/demo-reader-en.jpg)

Pepper&Carrot 作者 David Revoy，采用 [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)；英文校对 Amireeti、Alex Gryson。

![英文任务界面展示开放影片扫描结果](docs/screenshots/demo-scan-jobs-en.jpg)
