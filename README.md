# GreenCloud Budget KVM 库存监控

极轻量、单人自托管、单容器 Docker 部署的 GreenCloud（绿云）促销机库存监控小工具。

> 想深入了解目录结构、系统数据流、防误报状态机、代理池与安全边界设计，请参阅 [项目架构与设计指南（docs/ARCHITECTURE.md）](./docs/ARCHITECTURE.md)。

## 项目简介与核心特性

- **轻量单容器**：Go 静态编译 + `scratch` 镜像（目标 ≤ 50 MB，常驻内存目标 ≤ 64 MiB），单进程同时承担后台轮询、SQLite 存储与 Web 服务。
- **UI v2「绿云脉冲」旗舰界面（v1.2 / M6，v1.3 增强）**：原生内嵌、零构建链的 Editorial Ops Console 视觉体系（暖调雪花石膏画布 × 纯白瓷面 × 森绿品牌信号），包含 60px 单行顶栏、KPI Bento 四宫格、7 列桌面产品表与 375px 三段式卡片、4 栏设置子导航，并保持 375px–1440px 全视图零横向溢出。
- **系统设置（v1.3）**：「系统设置」采用 4 栏子导航（**通用设置 → 采集设置 → 发信设置（SMTP） → 代理池设置**）。通用设置支持自定义网站名称/角标、6 款内置矢量图标或 ≤ 64 KiB 本地小图上传（PNG/JPEG/WebP/ICO，严格校验且不放宽 CSP）、可配置开源仓库地址（显示于桌面顶栏最右侧 GitHub 图标与移动端页脚链接，留空自动隐藏），以及全局默认每页条数与默认看板视图。
- **全站统一分页（v1.3）**：统一提供 `20 / 30 / 50 / 100 / 300 / 全部` 选项（默认 `20`）。机型看板与代理池在前端切片分页；变动时间线、发信记录与系统日志支持后端页码分页，选择「全部」时单次最多返回最新 1,000 条（`capped` 标记是否触达上限）。
- **机型看板双视图与时间线筛选（v1.3）**：机型看板支持「列表 / 卡片」视图切换（宽屏 3 列 / 平板 2 列 / 手机 1 列，共享筛选、排序、分页与展开详情）；库存变动时间线支持按机房、机型名称/PID 搜索、变动类型组合筛选，并可从机型详情一键锁定跳转至该机型完整时间线。
- **机型看板批量操作与详情收敛（v1.4）**：列表与卡片视图统一通过显式「详情」按钮展开抽屉，单击行/卡片空白区或复选框即可多选（支持跨页、跨筛选保留已选，按住 `Shift` 点击连选）；底部按需浮现批量操作条，支持「统一配置监控」「一键开启」「一键停用」（单次最多 200 台，原子提交并即时反馈入队数量）。
- **数据中心快捷入口与布局稳定（v1.4）**：机型看板工具栏及详情机房旁提供「数据中心 ↗」快捷入口，在新标签页安全打开 GreenCloud 官方数据中心与测速 IP 页；全局锁定滚动槽并加固四视图工具栏，消除切换筛选与子导航时的页面左右晃动。
- **系统日志未读错误红点（v1.5.0）**：复用既有 5 秒商品轮询携带 `latest_error_log_id`（纳入 ETag，零额外请求）提示未读 `ERROR`；进入系统日志首页自动消点并提供「全部标为已读」，仅新 `ERROR` 到达时重新点亮。
- **SMTP 邮局预设与测试冷却（v1.5.0）**：QQ / 163 / Gmail 预设按主机匹配，切换 `465 SSL` / `587 STARTTLS` 时保持高亮并自动联动标准端口（保留自定义非标端口）；测试邮件冷却时间可配置为 `0–300` 秒（默认 `10` 秒，`0` 不限频）。
- **通知邮件模板自定义（v1.5.0）**：`stock` 库存变动 / `alert` 监控异常 / `recovery` 异常恢复 / `test` 连通测试 4 类模板独立配置，支持「精致卡片 / 极简纯文本 / 自定义安全 HTML」3 种模式、可点选变量胶囊与 HTML/CSS 白名单参考；自定义 HTML 经严格净化并实时返回 `warnings[]`，支持 `<iframe sandbox="">` 沙箱草稿预览弹窗，以及按模板发送真实测试邮件（业务模拟自动带 `[测试] ` 前缀）。
- **原生内嵌看板**：无需独立前端构建，打开浏览器即可实时查看全部在列机型、配置、精确库存、健康状态与补货历史；支持搜索、筛选、排序与手动「立即检查」，页面每 5 秒无感刷新，切到后台自动暂停。
- **防重防误报**：
  - 库存只以页面 `span.qty` 为准，不信任永远可点的 `Order Now` 按钮；无 `qty` 节点的机型归类为「未标余量」而非伪造 `0` 或 `∞`。
  - 页面质量门整轮拒收 Cloudflare 挑战页、半截 HTML、0 卡、重复 PID 等异常响应，绝不把抓取失败伪装成售罄。
  - 同一补货事件只发一封邮件，状态跨重启保持一致；`unknown` 抖动不重复触发。
- **SMTP 补货通知**：有货时立即发信（附配置摘要与一键直达下单链接），支持 QQ / 163 / Gmail 快捷预设、测试发信、失败重试与抓取异常告警；SMTP 密码经 AES-256-GCM 加密存储。
- **小型轮询代理池（v1.2 升级）**：在「系统设置 → 代理池设置」中维护 `http` / `https` / `socks5` / `socks5h` 代理，按轮询（Round-Robin）自动故障切换；添加/编辑表单支持结构化字段与直接粘贴完整代理 URL 自动拆分（双模式输入）；支持已保存代理与未保存配置的连通性测试（3 秒单测冷却）；新增「出口国家/地区 & IP」列与 **一键测试全部代理**（含停用项、限并发 3、45 秒总预算、独立 10 秒批次冷却、真实写截止扩展），并给出阶段、错误码、原因与排查建议的细粒度中文诊断；可按需开启「SMTP 发信也走代理池」开关，未配置或全部停用时自动直连。代理密码同样经 AES-256-GCM 加密存储，API 仅返回 `password_set`。
- **统一系统日志中心（v1.2 升级）**：集中记录 `system` / `collector` / `proxy` / `watch` / `notify` / `auth` 全链路关键事件与登录失败/IP 锁定（强制脱敏，不记录密码、授权码或 Basic Auth）；日志采用 `DetailV1` 结构化契约，网页端支持按模块、级别、关键词筛选与页码分页（统一分页器，选「全部」单次最多返回最新 1,000 条），并可逐行展开 **四段式系统日志取证面板**（摘要与排查建议、上下文网格、变动/链路指标、可复制脱敏 JSON）；日志按最近 **14 天**且硬上限 **10,000 条**每日 UTC 00:00 滚动清理。
- **务实的安全兜底**：默认仅监听宿主机 `127.0.0.1:8080`，内置访问鉴权；容器只读根文件系统、丢弃全部 capabilities、`no-new-privileges`、非 root UID `10001` 运行。

## 三步快速部署

1. **准备配置**：复制 `.env.example` 为 `.env`，并填写 `ADMIN_PASSWORD`（`ADMIN_PASSWORD` 必填，为空时服务会拒绝启动，使用 Docker Compose 时也会直接提示错误）：

   ```bash
   cp .env.example .env
   # 编辑 .env，设置 ADMIN_PASSWORD=你的强密码
   ```

2. **启动服务（二选一）**：

   **方式一：直接拉取 GHCR 预构建镜像（推荐，支持 amd64 / arm64）**

   ```bash
   docker pull ghcr.io/felixworkhub/greencloud-monitor:latest

   docker run -d \
     --name greencloud-monitor \
     --restart unless-stopped \
     --env-file .env \
     -p 127.0.0.1:8080:8080 \
     -v monitor_data:/data \
     --read-only \
     --tmpfs /tmp:size=8m,mode=1777 \
     --cap-drop ALL \
     --security-opt no-new-privileges:true \
     ghcr.io/felixworkhub/greencloud-monitor:latest
   ```

   需要固定版本时，可将 `:latest` 替换为具体版本标签（例如 `:1.5.0`），完整变更见 [更新日志](CHANGELOG.md)。

   **方式二：本地构建并启动（Docker Compose）**

   ```bash
   docker compose up -d --build
   ```

3. **访问看板**：浏览器打开 <http://127.0.0.1:8080>，使用 `.env` 中设置的 `ADMIN_USERNAME` / `ADMIN_PASSWORD` 登录。随后进入「系统设置 → 发信设置（SMTP）」配置 SMTP 并点击「发送测试邮件」，回到看板勾选要监控的机型即可挂机。

查看运行状态与日志（Docker Compose 部署）：

```bash
docker compose ps
docker compose logs -f monitor
```

直接使用 `docker run` 部署时，可改用：

```bash
docker ps --filter name=greencloud-monitor
docker logs -f greencloud-monitor
```

查看当前运行版本（构建时注入的版本号、提交与构建时间）：

```bash
docker exec greencloud-monitor /monitor version
```

完整版本变更记录请参阅 [更新日志（CHANGELOG.md）](./CHANGELOG.md)。

## 常用邮局配置说明

在「系统设置 → 发信设置（SMTP）」页可直接点击快捷预设，或通过环境变量 `SMTP_*` 覆盖。

| 邮局 | SMTP 服务器 | 端口 | 加密模式（`tls_mode`） | 密码栏填写 |
| :--- | :--- | :---: | :--- | :--- |
| QQ 邮箱 | `smtp.qq.com` | `465` | `implicit_tls`（SSL） | **授权码**（非 QQ 登录密码） |
| 163 邮箱 | `smtp.163.com` | `465` | `implicit_tls`（SSL） | **授权码**（非邮箱登录密码） |
| Gmail | `smtp.gmail.com` | `587` | `starttls` | **应用专用密码**（需开启两步验证） |
| 自定义 SMTP | 自填 | 自填 | `implicit_tls` / `starttls` | 对应邮局密码或授权码 |

**重要提示：**

- **QQ 邮箱 / 163 邮箱必须使用授权码**，并且**发件人地址（`SMTP_FROM`）必须与登录账号完全一致**，否则会被邮局拒绝。
- 端口 `465` 对应 `implicit_tls`（连接即 TLS）；端口 `587` 对应 `starttls`（先明文连接再升级 TLS）。程序强制 TLS ≥ 1.2 并校验服务端证书。
- 邮局预设按主机名匹配（`smtp.qq.com` / `smtp.163.com` / `smtp.gmail.com`），切换 `465 SSL` 与 `587 STARTTLS` 时预设高亮保持不变并自动联动标准端口；手动填写的非标准端口不会被覆盖。
- 测试邮件默认冷却 `10` 秒，可在发信设置中调整为 `0–300` 秒（`0` 表示不限频）。
- 「发信设置（SMTP）」支持按模板发送测试邮件，并可进入「通知邮件模板」分别自定义 4 类通知邮件的卡片、纯文本或安全 HTML 内容。
- 收件人 `SMTP_TO` 支持英文逗号分隔 1~3 个地址。
- 首次配置后务必点击「发送测试邮件」，并检查垃圾箱，将发件地址加入白名单。
- 若接入本机/内网自建 SMTP 中继，需显式设置 `SMTP_ALLOW_PRIVATE_NET=true`；默认拒绝拨号内网/回环地址以防 SSRF。

## 环境变量说明

以下变量与 `.env.example` 及 `internal/config/config.go` 完全一致：

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `TZ` | `Asia/Shanghai` | 进程与日志时区（二进制已内嵌 tzdata） |
| `LISTEN_ADDR` | `:8080` | Web 监听地址 |
| `DB_PATH` | `/data/monitor.db` | SQLite 数据库路径 |
| `AUTH_ENABLED` | `true` | 是否启用访问鉴权；仅在可信本机纯调试时可设为 `false` |
| `ADMIN_USERNAME` | `admin` | 看板登录用户名 |
| `ADMIN_PASSWORD` | （必填） | 看板登录密码；`AUTH_ENABLED=true` 时为空会启动失败 |
| `MASTER_KEY_B64` | （空） | 可选，32 字节 base64 密钥，用于 AES-256-GCM 加密 SMTP 密码。**留空时首次启动自动生成并持久化到 `/data/.master.key`（权限 0600）**，后续重启自动复用 |
| `DEFAULT_INTERVAL_SECONDS` | `60` | 默认轮询间隔（秒），允许范围 `30–3600`，同主机硬下限 30 秒 |
| `HTTP_USER_AGENT` | （空，使用内置桌面 UA） | 可选，自定义抓取 User-Agent |
| `SMTP_ALLOW_PRIVATE_NET` | `false` | 设为 `true` 才允许连接 localhost / 内网 SMTP 中继 |
| `SMTP_HOST` | （空） | 可选，覆盖 Web 设置中的 SMTP 主机（设置后该项在界面锁定） |
| `SMTP_PORT` | （空） | 可选，覆盖 SMTP 端口（1–65535） |
| `SMTP_TLS_MODE` | （空） | 可选，`implicit_tls` 或 `starttls` |
| `SMTP_USERNAME` | （空） | 可选，覆盖 SMTP 登录账号 |
| `SMTP_PASSWORD` | （空） | 可选，覆盖 SMTP 密码/授权码（建议通过 `.env` 或 `SMTP_PASSWORD_FILE` 提供） |
| `SMTP_FROM` | （空） | 可选，覆盖发件人地址（QQ/163 须与登录账号一致） |
| `SMTP_TO` | （空） | 可选，覆盖收件人，英文逗号分隔 1~3 个地址 |

> 所有变量均支持 `*_FILE` 变体（如 `ADMIN_PASSWORD_FILE`、`SMTP_PASSWORD_FILE`），指向包含该值的文件路径，适合 Docker Secrets。
>
> 关于密钥：`/data/.master.key` 用于加解密数据库中的 SMTP 密码。**更换或丢失该密钥后，已保存的 SMTP 密码将无法解密，需要重新填写。** 若使用 `MASTER_KEY_B64`，则不再依赖 `.master.key` 文件。

## 数据备份与恢复

所有持久化数据（`monitor.db` 与自动生成的 `.master.key`）都保存在 Docker Named Volume `monitor_data` 的 `/data` 目录中。

### 备份

先短暂停止容器以保证 SQLite 一致性（或使用 `sqlite3 .backup`）：

```bash
docker compose stop monitor
docker run --rm -v greencloud-monitor_monitor_data:/data:ro -v "$(pwd)":/backup alpine \
  sh -c 'tar czf /backup/monitor-backup-$(date +%Y%m%d-%H%M%S).tar.gz -C /data .'
docker compose start monitor
```

> 卷名默认是 `<项目目录名>_monitor_data`（在当前目录部署即 `greencloud-monitor_monitor_data`），可用 `docker volume ls` 确认。备份包中同时包含 `monitor.db` 和 `.master.key`，请妥善保管。

### 恢复

```bash
docker compose stop monitor
docker run --rm -v greencloud-monitor_monitor_data:/data -v "$(pwd)":/backup alpine \
  sh -c 'rm -rf /data/* /data/.[!.]* 2>/dev/null; tar xzf /backup/monitor-backup-YYYYMMDD-HHMMSS.tar.gz -C /data && chown -R 10001:10001 /data && chmod 0750 /data && chmod 0600 /data/.master.key 2>/dev/null || true'
docker compose start monitor
```

### 使用宿主机目录挂载（可选）

如果不想用 Named Volume，可将 `docker-compose.yml` 中的 `monitor_data:/data` 改为 `./data:/data`。此时必须确保宿主机目录对容器内 UID `10001` 可写，否则启动时会因无法创建数据库/密钥而失败：

```bash
mkdir -p ./data
sudo chown -R 10001:10001 ./data
chmod 0750 ./data
```

## 常见问题与边界说明

- **遇到 Cloudflare 403 / 人机挑战怎么办？**
  程序不做任何验证码绕过。抓取到 HTTP 401/403 或 Cloudflare 挑战页时会**立即暂停该源并发送一封告警邮件**，不会死循环重试。请人工检查出口 IP 是否被限流，确认恢复正常后在看板点击「恢复」按钮手动解除暂停。同样，连续 429 限流达到阈值也会自动暂停，需手动恢复。
- **数据过期是什么意思？**
  距最近一次有效采集超过 `2 × interval + 30s`、抓取失败或源处于暂停状态时，看板会明确显示「数据过期 + 上次成功时间」，并保留旧数据，绝不会把失败显示成售罄。
- **为什么有的机型显示「未标余量」？**
  原站未对该商品启用定量库存控制（页面没有 `qty` 节点），程序如实标注，不伪造数量。默认不会对原本即「未标余量」的机型刷屏提醒；若受监控机型从明确售罄变为未标余量，可在规则中开启对应选项。
- **会自动帮我下单吗？**
  **不会。** 本工具只做库存监控与邮件提醒，不自动登录、不加购、不下单、不支付；邮件中的购买链接仅供你点击后自行前往原站操作。
- **为什么一直没收到邮件？**
  依次检查：① 是否已在设置页配置 SMTP 并「测试发信」成功；② QQ/163 是否填的是授权码且发件人与登录账号一致；③ 收件箱垃圾箱及发件地址白名单；④ `docker compose logs monitor` 中的发送日志与历史面板中的邮件状态；⑤ 若使用自建内网 SMTP，是否已设置 `SMTP_ALLOW_PRIVATE_NET=true`。
- **轮询间隔可以调到多快？**
  范围 `30–3600` 秒，默认 60 秒（带 ±10% 随机抖动）。同主机硬下限 30 秒，同一时刻最多 1 个在途请求，手动「立即检查」也受该下限与退避约束。任何轮询都存在间隔盲区，30~60 秒内的瞬时补货理论上仍可能漏过。
- **代理池与系统日志怎么用？**
  进入「系统设置 → 代理池设置」可添加代理（支持直接粘贴 `http://`、`socks5://` 等完整 URL 自动拆分），点击「连通测试」验证出口可用性，成功后会在列表中展示出口国家/地区与 IP；点击「一键测试全部」可批量测试含停用项在内的全部代理（限并发 3、45 秒总预算、独立 10 秒冷却，单测与批测冷却互不消耗），失败时给出细粒度中文诊断与排查建议。默认仅采集器走代理，开启「SMTP 发信也走代理池」后邮件投递也会轮询使用活动代理。顶栏「系统日志」视图可按模块/级别/关键词检索诊断信息，展开任意日志行可查看四段式取证面板（摘要与建议、上下文、变动/链路、脱敏原始 JSON）；日志自动滚动保留最近 14 天且不超过 10,000 条。
- **镜像构建/运行小贴士**
  容器根文件系统为只读（`read_only: true`），仅 `/data` 与 `/tmp`（tmpfs 8 MB）可写；`/data` 由镜像预创建并授权给 UID `10001`、权限 `0750`。内置健康检查通过 `/monitor healthcheck` 探针执行，`docker compose ps` 显示 `healthy` 即正常。
