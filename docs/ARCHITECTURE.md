# GreenCloud Monitor 架构与设计指南

GreenCloud Monitor 定期读取公开的 WHMCS 商品列表，在库存达到用户设定的阈值时发送邮件。采集器只请求列表页，订单链接留给用户在浏览器中打开。部署与配置见 [README](../README.md)。

要理解一次补货提醒，可以沿着三个问题读代码。**这次页面可信吗？这条规则刚刚满足吗？这封邮件现在还值得发吗？** 解析器和快照校验回答第一个问题，规则状态机回答第二个问题，发件箱在投递前回答第三个问题。把三次判断分开，可以分别处理页面截断、重复采样和延迟投递。

## 1. 架构设计理念与技术栈取舍（Why This Stack）

项目面向单机自托管。采集频率低，写入量小，最需要持久保存的是上一次可信的观测、已触发的规则和待发的邮件。把它们放进同一个进程、同一个 SQLite 数据库，就能用一次本地事务完成最重要的一致性工作。

| 选择 | 为什么适合这里 | 代价与边界 |
| --- | --- | --- |
| Go 静态二进制 | 调度、网络、HTTP 服务和健康探针共用一个程序。`CGO_ENABLED=0`，用 `timetzdata` 嵌入时区数据。 | 所有任务共享进程资源，需要明确并发数、响应大小和超时。 |
| `modernc.org/sqlite` | 纯 Go 驱动，数据库与发件箱共用事务，省去独立的 PostgreSQL 和 Redis 服务。 | 单实例、单连接，长事务会拖慢整个面板。多副本写入需要重新设计协调机制。 |
| `goquery` 与 HTML 分词器 | 目标页面已包含库存与配置，解析静态 DOM 就能提取数据，省去无头浏览器和脚本执行环境。 | 依赖页面结构和英文文案。模板改变时应先拒绝可疑快照，再更新样本和解析逻辑。 |
| `go-smtp` 与 `go-sasl` | 显式控制 TLS、认证、正文提交和最终回执，能区分暂时拒收、永久拒收和结果不明。 | 应用要自己管理重试和租约，SMTP 回执只能证明服务器接收。 |
| `go:embed` 与原生 HTML、CSS、JavaScript | 静态资源和后端一起发布，无需 Node.js、React 或独立前端构建流程。 | 增量渲染、焦点和请求生命周期由前端代码维护，修改资源后需重新编译 Go 程序。 |
| 多阶段构建与 `scratch` | 最终镜像只带程序、CA 证书和预建的数据目录。单容器运行，无需另装语言运行时、数据库服务或浏览器。 | 容器里没有交互式 Shell 或数据库客户端，排查依靠健康探针、日志和外部只读检查。 |

资源量级可参考镜像约 **21 MB**、轻载常驻内存（RSS）约 **5 MiB**。这些数值随构建平台、页面大小和并发量变化，不能用作峰值上限。运行时仍需可写的数据卷、到目标站点的网络连接，以及发信时可用的 SMTP 服务。

## 2. 项目目录与模块依赖

### 2.1 目录结构

```text
.
├── .dockerignore                  # Docker 构建上下文排除项
├── .env.example                   # 部署环境变量示例
├── .github/
│   └── workflows/
│       ├── ci.yml                 # main 分支与 PR 质量门禁
│       └── release.yml            # 标签发布、双架构镜像与 GitHub Release
├── .gitignore                     # 版本控制排除项
├── CHANGELOG.md                   # 中文更新日志（Keep a Changelog）
├── Dockerfile                     # 静态编译与最小运行镜像
├── README.md                      # 部署、配置与使用说明
├── docker-compose.yml             # 服务、数据卷、资源限制与健康检查
├── go.mod                         # Go 版本与模块依赖
├── go.sum                         # 依赖校验值
├── cmd/
│   └── monitor/
│       ├── main.go                # 启动装配、健康探针、每日清理与关闭
│       └── main_test.go           # 入口与后台任务测试
├── docs/
│   └── ARCHITECTURE.md            # 本指南
├── internal/
│   ├── model/
│   │   └── types.go               # 领域类型、状态常量与时间辅助函数
│   ├── config/
│   │   ├── config.go              # 环境变量、文件覆盖、配置校验
│   │   └── config_test.go         # 默认值与覆盖规则测试
│   ├── crypto/
│   │   ├── cipher.go              # 主密钥加载、生成与认证加密
│   │   └── cipher_test.go         # 密钥与密文测试
│   ├── parser/
│   │   ├── parser.go              # HTML 完整性、商品卡与库存判定
│   │   ├── features.go            # 规格、单位、地区与备注提取
│   │   └── parser_test.go         # 样本、结构变化与异常卡片测试
│   ├── collector/
│   │   ├── collector.go           # 到期调度、准入、退避与采集结果
│   │   ├── collector_test.go      # 调度和状态流转测试
│   │   ├── http.go                # 条件请求、重定向、解压与代理切换
│   │   ├── http_test.go           # HTTP 边界测试
│   │   └── netguard/
│   │       ├── dial.go            # 公网校验与双栈拨号
│   │       └── dial_test.go       # 地址筛选与拨号竞争测试
│   ├── watch/
│   │   ├── watch.go               # 快照复核、商品对账与事件记录
│   │   ├── rules.go               # 规则基线、触发判断与事务入队
│   │   └── watch_test.go          # 回滚、重启、状态机与日志测试
│   ├── notify/
│   │   ├── settings.go            # SMTP 配置、测试冷却、加密存储与覆盖
│   │   ├── message.go             # 按模板渲染邮件内容与 MIME 编码
│   │   ├── templates.go           # 4 类模板默认值、变量目录、校验与持久化
│   │   ├── render.go              # 卡片/纯文本/自定义 HTML 渲染与草稿预览
│   │   ├── sanitize.go            # 基于 x/net/html 的白名单重建式净化与警告
│   │   ├── styles.go              # HTML 标签、属性与 CSS 白名单校验
│   │   ├── outbox.go              # 任务领取、发送前复核与结果回写
│   │   ├── smtp.go                # SMTP 会话与错误分类
│   │   ├── templates_test.go      # 模板校验、净化与预览测试
│   │   └── notify_test.go         # 投递、补发、代理与配置测试
│   ├── store/
│   │   ├── store.go               # 数据库连接、事务与迁移入口
│   │   ├── lock_unix.go           # Unix 互斥文件锁
│   │   ├── lock_windows.go        # Windows 互斥文件锁
│   │   ├── schema_v1.sql          # 采集、库存、规则与发件箱
│   │   ├── schema_v2.sql          # 代理与系统日志
│   │   ├── schema_v3.sql          # 出口信息与测试阶段
│   │   ├── sources.go             # 采集源、主机限制与运行记录
│   │   ├── products.go            # 商品、规则与事件查询
│   │   ├── notifications.go       # 通知记录与发信设置
│   │   ├── general_settings.go    # 通用设置 KV 持久化，复用 settings 表
│   │   ├── pagination.go          # 统一页码分页计算与 1,000 条安全上限
│   │   ├── proxies.go             # 代理、测试结果与策略
│   │   ├── logs.go                # 系统日志写入和检索
│   │   ├── cleanup.go             # 分批清理历史数据
│   │   ├── general_settings_test.go # 通用设置校验与持久化测试
│   │   └── store_test.go          # 存储、迁移与清理测试
│   ├── proxypool/
│   │   ├── proxypool.go           # 配置校验、凭据绑定与轮询选路
│   │   ├── dial.go                # HTTP CONNECT 与 SOCKS 隧道
│   │   ├── diag.go                # 连接阶段、错误分类和诊断建议
│   │   ├── geo.go                 # 固定目标探测与出口信息校验
│   │   ├── countries.go           # 国家与地区代码映射
│   │   ├── test.go                # 运行时单项和批量连通测试
│   │   └── proxypool_test.go      # 代理池自动化测试
│   ├── syslog/
│   │   ├── syslog.go              # 诊断事件、脱敏、投影与持久化
│   │   └── syslog_test.go         # 日志安全边界测试
│   ├── version/
│   │   └── version.go             # 编译期版本变量与格式化辅助
│   └── web/
│       ├── server.go              # 路由、认证、安全响应头与静态资源
│       ├── api.go                 # REST 处理、请求校验和响应映射
│       ├── general.go             # 通用设置读取/保存校验与审计
│       ├── email_templates.go     # 邮件模板读取、保存、预览接口处理
│       ├── web_test.go            # 接口与安全策略测试
│       └── static/
│           ├── index.html         # 页面结构
│           ├── app.css            # 视觉样式与响应式布局
│           └── app.js             # 页面状态、轮询和增量渲染
└── testdata/
    └── budget_kvm_42.html         # WHMCS 离线回归样本
```

### 2.2 包的依赖方向

下表从底层到入口排列，只列仓库内的直接依赖，省略 `internal/` 前缀。`collector/netguard` 处于 `collector` 目录内，Go 把它编译成独立包，代理池和发信模块都能复用它而不引入调度器。

| 包 | 直接使用的内部包 |
| --- | --- |
| `model`、`crypto`、`collector/netguard` | 无 |
| `config`、`parser`、`store` | `model` |
| `syslog` | `model`、`store` |
| `watch` | `model`、`store`、`syslog` |
| `proxypool` | `model`、`config`、`crypto`、`store`、`syslog`、`collector/netguard` |
| `notify` | `model`、`config`、`crypto`、`store`、`syslog`、`proxypool`、`collector/netguard` |
| `collector` | `model`、`config`、`parser`、`store`、`syslog`、`proxypool`、`collector/netguard`、`watch` |
| `web` | `model`、`config`、`store`、`syslog`、`proxypool`、`watch`、`notify`、`collector` |
| `cmd/monitor`（`main`） | `model`、`config`、`crypto`、`store`、`syslog`、`proxypool`、`watch`、`notify`、`collector`、`web` |

[启动入口](../cmd/monitor/main.go) 的 `runServer` 先加载配置与密钥、打开数据库，再装配日志、代理池、发信器、规则引擎、采集器和 HTTP 处理器。它把 `mailer.Wake` 作为回调传给规则引擎和采集器。这样 `watch` 可以通知发信器有新任务，同时保持对 SMTP 实现的独立性。回调只负责加快处理，数据库保存真正的待发任务。

## 3. 系统总体架构与核心数据流

### 3.1 从调度到面板

```mermaid
flowchart TD
    S["Scheduler 检查到期采集源"] --> C["Collector 合并请求并预留主机时间窗"]
    C --> R{"是否有启用的代理？"}
    R -->|有| P["ProxyPool 轮询选路并建立隧道"]
    R -->|无| N["Netguard 校验公网地址并双栈拨号"]
    P --> H["HTTPS 列表请求"]
    N --> H
    H -->|200| A["Parser 检查完整性、DOM 与库存"]
    H -->|304 或失败| F["记录验证时间或处理退避、暂停与告警"]
    A -->|拒绝| F
    A -->|通过| Q{"Watch 是否接受当前商品集合？"}
    Q -->|骤减待复核| B["保留上次商品快照，记录候选集合"]
    Q -->|接受| W["Watch Engine 执行商品对账与规则评估"]
    W --> D[("SQLite 保存商品、事件、规则状态与事务发件箱")]
    F --> D
    B --> D
    D -->|领取到期任务| M["SMTP Mailer 复核、投递与重试"]
    M -->|回写投递结果| D
    D -->|查询已提交数据| API["REST API"]
    API -->|手动刷新| C
    API -->|JSON 或 304| UI["嵌入式 Web 界面"]
    UI -->|轮询与用户操作| API
```

图中的 SQLite 节点表示共享的持久化边界。一次采集至少涉及准入和结果处理两个阶段，网络等待期间不会占住快照事务。界面直接查询已提交的数据，所以用户可能先看到库存变化，稍后才看到邮件状态变为 `accepted`。关闭浏览器不影响后台采集和发信。

### 3.2 一次补货与进程重启

假设某条启用的规则要求至少 2 件，上一份可信库存为 0，本次为 3。图中选取一个容易遗漏的故障点，进程在事务提交后、发信器收到唤醒前退出。

```mermaid
sequenceDiagram
    participant C as 采集器
    participant W as 规则引擎
    participant D as SQLite
    participant M as 发信器
    participant S as SMTP 服务器
    C->>W: ApplySnapshot，可信余量从 0 变为 3
    W->>D: BEGIN 并读取商品和 rule_state
    W->>D: 更新 products，插入 stock_events
    W->>D: 保存新 episode，插入唯一的 pending 通知
    W->>D: 更新采集源与运行记录，COMMIT
    Note over W,D: 任一步失败都回滚本次快照事务
    Note over C,M: 提交后进程退出，重启时从数据库恢复
    M->>D: 领取 pending，设为 sending 并取得租约
    M->>D: 复核规则、库存、episode 和时效
    M->>S: 提交邮件正文
    S-->>M: 确认接收
    M->>D: 按租约回写 accepted
    C->>W: 再次采到余量 3
    W->>D: 读取已满足的规则状态，沿用原 episode
    Note over W,D: 同一轮有货没有新的补货通知
```

如果退出发生在 SMTP 接收正文之后、数据库记录回执之前，重启时只能看到一条 `sending` 记录。这个窗口无法靠 SQLite 事务消除，处理方式见第 4.3 节。

## 4. 六大核心子系统

### 4.1 WHMCS DOM 解析与质量门

[parser.go](../internal/parser/parser.go) 的 `ParseWHMCS` 接收来源 URL 和 HTML 字节，返回 `model.ParseResult`。页面级错误会丢弃整批结果，单张卡片的歧义则尽量保留为可解释的 `unknown`。

**为什么先检查原始 HTML？** DOM 解析器会自动补齐缺失的闭合标签。一份中途断开的响应也可能生成看似完整的商品树。`checkEnvelope` 在构建 DOM 前识别挑战页标记和 `challenge-form`，再用分词器检查唯一的 `div#products` 及其嵌套 `div` 是否闭合。这样可以在自动修复掩盖截断之前拒绝响应。

**如何识别商品？** 解析器检查英文页面、购物车标题与商品容器，按 `.row.row-eq-height`、`.col-md-6`、`div.product.clearfix` 的子级关系定位卡片，从 `product` 后的正整数取得 PID。卡片数为零、PID 非法或重复都会拒绝整页。宽松选择器 `.product` 的计数与严格计数不同时会标记 `StructureDrift`，便于识别模板变化。实现不依赖样本里的商品总数、排列、具体 PID 或价格。

**为什么不能只看 `Order Now`？** 按钮可能在余量为零时仍然存在。`parseCard` 从 `header > span.qty` 读取数量，按钮用于校验下单链接和检查矛盾。链接必须指向指定 HTTPS 来源、位于列表路径下且只有合法的商品短名。缺失名称或无效链接会使该卡片进入 `unknown`。

| 卡片证据 | 解析状态 | 含义 |
| --- | --- | --- |
| 单个 `N Available`，`N > 0`，按钮未禁用且无售罄文案 | `in_stock` | 有可信的正数余量，规则还会判断阈值。 |
| 单个 `0 Available` | `out_of_stock` | 已知余量为零，即使仍显示下单按钮。 |
| 没有数量节点，价格文本存在，且至少一条规格的标签和值都完整 | `unmetered` | 页面未标余量，可购性仍需核实，不计入有货。 |
| 数量重复、格式错误、正数与禁用按钮矛盾，或缺少数量的卡片信息不完整 | `unknown` | 证据不足，保留 `parse_reason`，不推断售罄。 |

[features.go](../internal/parser/features.go) 将列表项的直接文本作为标签，单独读取 `span.feature-value`，避免把数值拼进标签。原始规格和备注保留下来，可识别的内存、核心数、磁盘和地区另存为结构化字段。价格也保留原文，符合美元格式时再转换为整数分，避免浮点误差。

最后有两层整页保护。

1. **本页可用性。** 必须至少有一张可信的数字库存卡片，零库存也算。`unknown` 占比严格大于 20% 时拒绝整页。全页都未标余量也无法通过第一项检查。
2. **跨页骤减复核。** [watch.go](../internal/watch/watch.go) 的 `ApplySnapshot` 发现卡片数低于上次接受数量的 80% 时，对排序后的 PID 集合计算 SHA-256。首次只保存 `candidate_shrink_hash` 和 `shrink_pending` 运行结果，保留原商品与缓存验证器。下次请求不带条件头。再次得到同一缩小集合才接受，另一组骤减的 PID 要重新确认。比较集合而非数量，可以识别两份长度相同却缺失不同商品的响应。

### 4.2 采集调度、限频与网络边界

[collector.go](../internal/collector/collector.go) 的 `Start` 每秒检查一次到期源。这个时间粒度只影响调度精度，实际访问频率由 `admit` 控制。定时采集和 `TriggerManualRefresh` 共用该入口。

- **合并正在执行的任务。** 同一源已有任务时返回相同的运行 ID（single-flight）。同主机的其他源也不能并发占用该主机。手动刷新返回 HTTP 202，后台任务使用服务的生命周期，浏览器断开不会取消它。
- **先持久化准入，再发请求。** 短事务写入 `host_limits.not_before`、一条 `running` 的 `fetch_runs` 记录和轮询计数器。同一主机两次采集任务的启动间隔至少为 30 秒，进程刚发出请求就重启也会保留限制。允许的列表规范化重定向同样要等待并预留下一个时间窗。
- **区分两个时钟。** 定时采集等待 `sources.next_due_at` 与主机限制两者中的较晚时间。手动刷新可以跳过源级普通退避，仍须通过主机时间窗、启用状态和暂停检查。界面上的手动冷却因此可以先于定时计划结束。

| 结果 | 后续调度 |
| --- | --- |
| 可信 200 或有效 304 | 以配置间隔为中心加入约 ±10% 抖动，遵守 30 秒下限。304 更新验证时间，不推进商品状态。 |
| 网络、正文或结构错误 | 对源的计划间隔做指数退避，基值上限 1,800 秒，再加入非负抖动。原有商品快照继续保留。 |
| HTTP 429 | 主机从 15 分钟开始指数退避，计算出的延迟最多 6 小时，还要取已有期限和 `Retry-After` 中的更晚时间。连续三次会暂停主机与源。 |
| HTTP 401、403 或挑战页 | 暂停采集源，等待显式恢复。切换代理或反复点击刷新都不能解除暂停。 |

[http.go](../internal/collector/http.go) 用 `ETag` 和 `Last-Modified` 构造条件请求。轮询计数保存在 `settings`，每 10 次强制请求一次完整正文，骤减复核期间也请求完整正文。`Age` 超过两倍采集间隔的缓存响应会被拒绝。200 响应须为 HTML 或 XHTML，支持 gzip 和 Brotli，解压后最多 2 MiB。这样服务不会把旧缓存、错误页或超大正文直接交给规则引擎。

[netguard/dial.go](../internal/collector/netguard/dial.go) 处理直连。它先验证整组 DNS 答案，只要混有非公网地址就拒绝整组，然后直接拨已检查的 IP，避免校验后重新解析域名。双栈拨号保留解析器首选的地址族，交错排列 IPv4 和 IPv6。首个连接立即开始，后续连接通常错开 250 毫秒，失败可提前尝试，剩余预算较短时缩短间隔。第一个成功的连接胜出，其他尝试取消并关闭多余连接。这是 Happy Eyeballs 的错峰策略。

采集端安装自定义拨号器与 TLS 配置后仍启用 `ForceAttemptHTTP2`，保证 ALPN 协商出 `h2` 时有对应的 HTTP/2 处理器。HTTPS 代理自身的 CONNECT 通道使用 HTTP/1.1，隧道内访问目标站点的 TLS 协商独立进行。

### 4.3 规则状态机、事务发件箱与重启幂等

**商品事件和规则触发是两种判断。** `reconcile` 按 `(source_id, external_id)` 把卡片与已有商品对齐。商品发生变化时 `revision` 递增，`stock_events` 保存前后快照，同一商品的同一版本只有一个事件。假设余量从 1 增至 3，商品事件是 `qty_increased`，对 `min_qty = 2` 的规则却是刚刚达到阈值，可以触发 `restocked`。

有三种容易误判的观测，需要先处理。

- **卡片还在，数量消失。** 有过可信数字库存的商品第一次变为 `unmetered` 时先记为 `unknown`，原因是 `first_missing_qty_guard`。连续两次符合未标余量的卡片条件才确认转为 `unmetered`。从未提供过数字的完整新卡片可以直接标为 `unmetered`。
- **整张卡片消失。** 只有接受新快照才累计缺席次数。首次标为 `missing`，连续三次缺席转为 `archived`，重新出现时记录 `reappeared`。缺席不会写成余量 0。
- **PID 可能被复用。** 同一 PID 的名称和非空短名同时改变时，设置 `identity_suspect`，暂停该商品的规则评估，等待用户确认身份。

[rules.go](../internal/watch/rules.go) 的 `evaluate` 为每个 `(rule_id, product_id)` 维护一行 `rule_state`。只有 `stock_state = in_stock` 且 `qty >= min_qty` 才算满足条件。把一次从达到阈值到跌破阈值的连续区间称为一次有货期（episode）。

| 观测 | 状态机动作 |
| --- | --- |
| `unknown` | 只更新已评估版本，冻结 `last_eligible`、`last_qty` 和 `last_episode_id`。恢复到原余量时不会凭空产生补货提醒。 |
| 从不满足转为满足 | 用规则 ID、商品 ID 与当前版本生成 `last_episode_id`，通常入队一条补货通知。启用规则时先建基线，仅显式选择当前有货提醒且数据仍有效时才通知。 |
| 连续满足 | 保留有货期。开启增加提醒、数量上涨且距上次增加和上次入队都满足冷却时间，才产生增加通知。 |
| 可信余量低于阈值 | 结束有货期。跌到正数仍可能有货，只有从满足条件变为明确售罄且规则允许时才发售罄提醒。 |
| 从已知 0 转为确认的 `unmetered` | 规则允许时可发未标余量提醒，不触发普通补货。 |

**事务内记录决定，事务外执行发送。** `ApplySnapshot` 用 `Store.WithTx` 把商品、事件、规则状态、待发通知、采集源和本次运行结果一起提交。`notification_logs` 既是历史记录，也是事务发件箱（Transactional Outbox）。补货和当前有货提醒共用按规则、商品和有货期构造的 `dedupe_key`，其余库存动作按规则、商品、动作和版本去重。唯一约束配合 `ON CONFLICT ... DO NOTHING` 防止重复插入。重启后即使再次采到相同页面，持久化的规则基线也不会把持续有货当作一次新补货。

**批量更新直连监控（v1.4）。** [api.go](../internal/web/api.go) 的 `PUT /api/v1/watches/batch` 接收 `mode`（`overwrite` 或 `toggle`）、去重后的 `product_ids`（1–200 个）与 `enabled`；`overwrite` 还要求完整的 `min_qty`、`cooldown_s` 与四项提醒开关，`toggle` 仅切换启用状态并沿用各机型已有配置（无既有规则时按默认值创建）。[rules.go](../internal/watch/rules.go) 的 `BatchDirectWatches` 在单个 SQLite 事务内先解析全部目标商品再逐条 upsert 规则并评估基线，任一商品不存在或参数非法都整体回滚（返回 400）；提交后仅在有新入队通知时调用一次 `Wake()`，并写入一条汇总的 `watch.batch_updated` 审计日志（仅记录模式、启用状态、总数与入队数）。

[outbox.go](../internal/notify/outbox.go) 的 `Mailer` 启动即扫描发件箱，之后每 2 秒或收到 `Wake` 时继续处理。它用一条 `UPDATE ... RETURNING` 领取到期的 `pending` 或 `retry` 记录，写入 `sending` 和 60 秒租约。结果回写要求状态和租约仍匹配，以免旧任务覆盖新结果。

发送前，`verify` 将超过 15 分钟的库存通知标为 `expired`，并检查规则仍启用、商品仍在列表且身份可信。补货类通知还要核对当前阈值和有货期，售罄及未标余量通知则复核各自的目标状态。已失效的任务标为 `canceled`，避免重试时发送过时消息。

| SMTP 结果 | 处理策略 |
| --- | --- |
| 正文提交得到肯定回执 | 记录 `accepted` 和时间。后续 `QUIT` 失败不改变这个结果，收件箱最终投递仍由邮件系统负责。 |
| SMTP 4xx 或可重试的连接错误 | 依次等待 `15s → 60s → 180s`，用尽重试次数后记为 `failed`。 |
| SMTP 5xx 等永久错误 | 直接记为 `failed`，保留可诊断的原因，等待修正配置。 |
| 正文已提交却缺少最终回执，或 `sending` 租约过期 | 首次设置 `uncertain_compensated`，主题加 `[补发确认]`，15 秒后安排一次补偿。再次结果不明时停在 `delivery_uncertain`，不再自动安排新的补偿。 |

因此，**同一有货期的补货决定可以去重，收件人仍可能收到两封邮件**。看到补发标记时，应先核对上一封是否已收到。具体的回执边界在 [smtp.go](../internal/notify/smtp.go) 中关闭正文写入器的地方。

### 4.4 单连接 SQLite 与版本化原地迁移

[store.Open](../internal/store/store.go) 先对数据库旁的 `.lock` 文件加非阻塞独占锁。Unix 通过 [lock_unix.go](../internal/store/lock_unix.go) 的 `Flock` 实现，Windows 通过 [lock_windows.go](../internal/store/lock_windows.go) 的 `LockFileEx` 实现。关闭时释放锁并保留文件，避免另一进程锁住同名新文件。该机制约束遵循此协议的实例，不能代替数据库自身的锁。

连接参数包括 `journal_mode=WAL`、`synchronous=FULL`、`foreign_keys=ON` 和 `busy_timeout=5000`。预写日志与完整同步优先保障提交的持久性。`SetMaxOpenConns(1)` 让应用内的数据库操作排队，减少并发写引发的 `SQLITE_BUSY`。外部进程仍可能造成锁竞争。

**维护时最重要的限制是事务内只用传入的 `tx`。** 如果回调持有唯一连接，又通过 `Store.DB()` 发起查询，它会等待自己释放连接。HTTP、SMTP、长耗时测试以及会另行写库的系统日志都应留在事务外。

#### 启动时原地升级

`migrate` 在服务开始接收请求前，用一个事务读取 `schema_migrations` 最大版本并按顺序升级。空库依次执行 `v1 → v2 → v3`，已有库仅补齐后续步骤，每步写入版本号。迁移失败则回滚，遇到不支持的版本直接停止启动。升级复用现有数据库和业务数据，仍需为单实例重启预留时间。

| 迁移文件 | 新增内容与职责 |
| --- | --- |
| [schema_v1.sql](../internal/store/schema_v1.sql) | `sources`、`host_limits`、`fetch_runs` 保存任务与限频信息。`products`、`stock_events` 保存当前快照和历史。`watch_rules`、`rule_state`、`notification_logs` 保存规则与发送决定。`settings` 保存配置及计数器。空库由启动代码插入默认源。 |
| [schema_v2.sql](../internal/store/schema_v2.sql) | 新增 `proxies`、`system_logs` 及其索引。 |
| [schema_v3.sql](../internal/store/schema_v3.sql) | 在 `proxies` 上追加出口 IP、国家或地区、城市及最近测试阶段等字段，不重建代理记录。 |

通用设置（网站名称、角标、图标、开源仓库地址、默认每页条数与默认看板视图）以 JSON 形式作为键值记录存入既有 `settings` 表，由 [general_settings.go](../internal/store/general_settings.go) 负责读取、规范化与事务内保存，不新增表，数据库 schema 保持 v3。若已有记录损坏或无法通过规范化，读取会报错，保存也会拒绝覆盖。通知邮件模板同样以 JSON 形式存入 `settings` 表的 `notification_templates` 键（由 [notifications.go](../internal/store/notifications.go) 读写），不新增表，schema 仍保持 v3；SMTP 设置中的测试冷却时间缺省按 `10` 秒处理，显式 `0` 表示不限频。

#### 慢操作的并发与清理

单连接只能串行执行 SQL，无法保证一次跨网络的测试期间配置始终不变。[UpdateProxyTestResultCAS](../internal/store/proxies.go) 保存测量结果时同时比对 `id`、`updated_at` 和 `last_test_at`。如果用户刚编辑了代理，或另一份结果已经写入，旧测量不会覆盖新数据。接口可以分别返回测量是否成功、结果是否保存。

`runDailyCleanup` 在每日 **UTC 00:00** 调用 [CleanupOldData](../internal/store/cleanup.go)。每批最多删除 250 行并独立提交，让前台查询能在批次之间获得连接。各表保留策略如下。

| 表 | 清理时保留范围 |
| --- | --- |
| `stock_events` | 90 天，按 `observed_at`。关联的通知通过 `ON DELETE SET NULL` 保留。 |
| `fetch_runs` | 7 天，按 `started_at`。轮询计数器单独保存，删历史不改变强制刷新节奏。 |
| `notification_logs` | 清理超过 30 天的 `accepted`、`failed`、`delivery_uncertain`、`expired`、`canceled` 记录，保留待处理任务。 |
| `system_logs` | 先清除超过 14 天的记录，再按 ID 保留最新 10,000 行。两次清理之间可以临时超过这个数量。 |

### 4.5 小型轮询代理池、出口 GeoIP 与一键全测

#### 采集选路

[Pool.SelectOrder](../internal/proxypool/proxypool.go) 按 ID 读取启用的代理，用原子游标轮换起点，生成一轮不重复的候选顺序（Round-Robin）。没有启用项时走直连。已有候选但全部失败时报告代理池耗尽，避免静默改变出口。

故障切换的分界是**是否收到过目标站点的 HTTP 响应**。`proxyTransport.RoundTrip` 在客户端处理重定向前就记录这一事实。建立隧道、目标 TLS 握手或其他传输阶段失败且尚无目标响应时，可以尝试下一项。一旦有响应，即使是 429、错误重定向或返回了无法解析的正文，都结束本轮选路，交由采集器处理。这样能保留站点真实的限频信号。

#### 隧道如何保留协议语义

[DialThroughProxy](../internal/proxypool/dial.go) 为代理拨号和握手设置最长 8 秒的共同期限。建立隧道后清除握手期限，让调用者接管后续连接与目标 TLS 校验。

- **HTTP / HTTPS CONNECT。** HTTPS 代理先与代理端建立 TLS。随后发送 CONNECT，响应头读取限制为 64 KiB。407 归为 `proxy_auth_failed`，其他非 2xx 响应归入隧道失败。读取响应头时可能顺带读到目标 SMTP 服务器的问候语，所以 `bufferedConn` 继续从同一个缓冲读取器消费数据，避免丢掉已预读的字节。
- **SOCKS5 / SOCKS5H。** 两种配置共用 `socksConnect`，按 RFC 1928 协商方法和建立连接，按需执行 RFC 1929 用户名密码认证。用户名、密码、主机名各不超过 255 字节。按地址类型读取完整的变长回复，区分认证拒绝和隧道协议错误。传入域名时两种配置都交给代理解析，传入 IP 时直接编码该地址。
- **SMTP。** `smtp_use_proxy` 控制发信是否使用代理池。`DialSMTP` 可在建隧道失败时尝试下一个代理，隧道成功后由发信器执行隐式 TLS 或 STARTTLS。邮件提交后的重试由发件箱负责，避免在代理层重复投递。

#### 连通性与出口信息分开测量

[test.go](../internal/proxypool/test.go) 的 `probe` 先通过指定代理访问固定的 HTTPS 列表地址，主测预算最多 10 秒。HTTP 200 且受限的响应体读取和关闭成功才算连通。它不执行商品解析，因此连通测试成功不保证下一轮快照一定通过质量门。

主测成功并记录 `ElapsedMS` 后，[geo.go](../internal/proxypool/geo.go) 才通过同一代理尝试两个固定的 HTTPS 出口查询地址。两者共享独立的 **4 秒**上限，主来源最多用剩余预算的一半，失败后再尝试备用来源。查询仍受单项和批次总期限约束。目标 DNS 必须全部是公网地址，隧道固定到已校验的 IP，TLS 仍校验原主机名。请求不跟随重定向，响应还要通过大小、类型、JSON 结构、出口 IP 和地区代码检查。

出口查询可能增加用户等待时间，耗时单独记录为 `GeoElapsedMS`。查询失败或预算不足时，`GeoStatus` 为 `unavailable` 或 `skipped`，不改变主测的成功标志和耗时。查询服务可以看到代理的出口地址。

#### 批量测试如何限制资源

`TestAll` 读取包含停用项的代理快照，先统一预留测试名额，再以最多 3 个并发任务按快照下标写回结果。一次批测总预算为 45 秒，测量阶段最多用到第 42 秒，每项最多 12 秒，余下时间用于收尾。未执行的项也有超时或取消标记。单测冷却 3 秒、批测冷却 10 秒，两者独立，同一条代理不能同时参加两次测试。

HTTP 服务通常有 30 秒写超时。[批测路由](../internal/web/api.go) `POST /api/v1/proxies/test-all` 单独使用 `http.ResponseController.SetWriteDeadline` 将本次响应写期限设为 48 秒，给汇总和序列化留出时间。部署反向代理时也要为这条路由预留相应时间。

### 4.6 系统日志取证、通用设置与原生零构建前端

#### 从一次运行追到一封邮件

[syslog.go](../internal/syslog/syslog.go) 用 `BuildDetailV1` 构造版本化的 `DetailV1` 日志结构。`v`、`event`、`stage` 和 `context` 说明事件版本、类型、阶段和上下文。异常时可附 `error_code`、`cause` 与 `hint`。`changes`、`triggered_rules`、`chain`、`failures` 分别记录变更、实际触发的规则、代理尝试和批测失败项。

排查“看到补货却没收到邮件”时，先按 `run_id` 确认该次采集是否通过骤减复核，再按商品与版本查看 `stock_events`。接着核对 `rule_state` 和 `notification_logs`，区分规则未达到阈值、任务过期、发送前取消和 SMTP 拒收。`watch.initialized` 会把首次全为新发现的商品汇总成一条系统日志，各商品的发现事件仍逐条写入 `stock_events`。

日志有两道保护。写入前，`sanitize` 递归检查对象、字段名和字符串，遮蔽敏感字段、URL 用户信息和危险文本，限制嵌套深度。版本化详情再按允许的字段和类型投影，限制详情大小，随后写入进程日志与 `system_logs`。返回 API 前，`NormalizeDetailForAPI` 对数据库中的 `detail_json` 重新做白名单投影，历史行也按不可信输入处理。面板里的 JSON 已经过筛选，不能用来还原原始网络报文。日志有清理周期，也不提供防篡改保证。

#### 浏览器轮询与站点采集彼此独立

[server.go](../internal/web/server.go) 用 `go:embed` 打包 [index.html](../internal/web/static/index.html)、[app.css](../internal/web/static/app.css) 和 [app.js](../internal/web/static/app.js)。动态内容通过 `createElement`、`textContent` 等 DOM 操作构造，不使用 `innerHTML` 拼接来源站点的文本。

- 页面可见时，`schedulePoll` 通常在上次请求结束 5 秒后再请求 `GET /api/v1/products`。断线时逐步退避，最长 30 秒。切到后台暂停轮询，重新可见时立即同步。这些请求只读本地数据，不增加源站采集次数。
- `handleListProducts` 在计算响应的 SHA-256 前将 `ServerTime` 留空，避免每秒变化的时钟使 ETag 失效。浏览器发送 `If-None-Match`，收到 304 后仅更新连接与同步状态。这里的 ETag 与采集器保存的源站 ETag 分属不同链路。响应同时携带 `latest_error_log_id`（来自 [logs.go](../internal/store/logs.go) 的 `LatestErrorLogID`，取 `level='ERROR'` 的最大日志 ID）并纳入同一 ETag 计算；前端据此复用 5 秒轮询维护未读错误红点水位线（保存在浏览器本地），进入日志首页自动消点，并提供「全部标为已读」，只有更新的 `ERROR` 日志到达时红点才会重新点亮，不产生额外轮询请求。
- 有变化时按商品 ID 复用行和详情节点，保留仍在列表中的展开抽屉，用 `data-focus-key` 找回键盘焦点。日志视图在顶部插入新记录前后测量原首行的位置差，通过 `scrollBy` 补偿位移，让读者能接着查看原来的日志。

#### 通用设置、统一分页与双视图（v1.3）

[general.go](../internal/web/general.go) 提供 `GET /api/v1/settings/general` 与 `PUT /api/v1/settings/general`，读写 `model.GeneralSettings`。保存时复用 `store.SaveGeneralSettings` 的规范化逻辑，非法输入返回 400，成功后写入一条上下文为空的 `system.general_updated` 审计日志（不记录具体设置内容）。校验边界如下。

- **站点标识。** 网站名称去除首尾空白后 1–40 个字符，角标最多 16 个字符，均拒绝控制字符；默认每页条数必须属于统一分页档位，默认看板视图为 `list` 或 `card`。
- **图标三层校验。** 图标仅接受 6 款内置矢量预设，或 `data:image/...;base64,` 形式的本地上传图。上传图依次校验：① MIME 白名单（PNG、JPEG、WebP、ICO，即 `x-icon` / `vnd.microsoft.icon`）；② Base64 严格解码后 1 字节至 64 KiB；③ 文件头魔数匹配（PNG 签名、JPEG `FF D8 FF`、`RIFF....WEBP`、ICO `00 00 01 00`）。不接受 SVG，前端同样执行这三层检查。图片以 data URL 保存与显示，不需要新增 CSP 来源，也不放宽现有脚本同源策略。
- **开源仓库地址。** 允许留空；非空时最长 256 个字符、拒绝控制字符，必须是 `https` 链接且不带用户信息。主机名做本地格式校验：禁止私有/回环等非公网 IP 字面量、保留 TLD 与内网后缀，域名标签符合常规规则。该检查只做本地解析，不发起 DNS 或外网请求；留空时前端自动隐藏顶栏最右侧 GitHub 图标与移动端页脚链接。

**统一分页协议。** [pagination.go](../internal/store/pagination.go) 的 `listPage` 在同一个 SQLite 事务快照内完成 `COUNT(*)` 与 `LIMIT/OFFSET` 查询，保证总数与当前页一致。`GET /api/v1/events`、`GET /api/v1/notifications`、`GET /api/v1/logs` 在请求带有 `page` 或 `page_size` 时启用页码分页，响应附带 `total`、`page`、`page_size`、`total_pages` 与 `capped`。`page_size` 仅接受 `20`、`30`、`50`、`100`、`300` 或 `all`（等价于 `0`）；`all` 单次最多返回最新 1,000 条，总数超过时 `capped` 为 `true`。`page` 超过总页数时钳制到最后一页。未携带分页参数时保持 v1.2 的游标/条数契约：事件与通知使用 `cursor`、`next_cursor`、`limit`（上限 200），日志使用 `before_id`、`has_more`、`next_before_id`、`limit`（默认 100、上限 200）。

**事件多维筛选。** `GET /api/v1/events` 在 `product_id`、`kind` 之外新增 `location`（机房键）与 `q`（机型名称/PID 关键词，最多 100 个字符），多个条件按 AND 组合。事件响应补充 `location_display` 与 `location_key` 字段，供时间线展示机房名称并支持从机型详情携带产品 ID 一键跳转到该机型的完整时间线。

**前端设置与看板。** 设置页使用 4 栏子导航，顺序固定为**通用设置 → 采集设置 → 发信设置（SMTP） → 代理池设置**，与 `SETTINGS_TABS` 一致。全站共用统一分页器与全局默认每页条数：机型看板与代理池在前端切片分页，变动时间线、发信记录与系统日志走后端页码分页。机型看板支持「列表 / 卡片」双视图切换，卡片网格在宽屏 3 列、平板 2 列、手机 1 列，两种视图共享筛选、排序、分页与展开详情状态。顶栏开源图标由 `externalAnchor` 构造受控外部链接（`target="_blank"` 与 `rel="noopener noreferrer"`），图标以 `createElementNS` 生成内联 SVG，不拼接 `innerHTML`，也不引入外部脚本或样式来源。

**批量多选、详情收敛与数据中心入口（v1.4）。** 列表行与卡片不再由空白区点击展开抽屉，统一通过显式「详情」按钮（`aria-expanded` 与 `aria-controls` 指向抽屉节点）展开或收起；单击行/卡片空白区或左侧复选框切换选中状态，按住 `Shift` 点击按当前页顺序连选，复选框与按钮各自阻止冒泡。已选集合 `state.selectedIds` 独立于筛选与分页，跨页、跨筛选保留，刷新时只清理已不存在的商品；选中数大于 0 时底部浮现批量操作条，显示总数与非当前页数量，提供「全选本页」「全选筛选结果」「清空」及「一键开启」「一键停用」「统一配置监控」；超过 200 台时禁用提交并提示。提交成功后用响应中的 `watches` 就地回写商品状态、清空已提交选择并恢复键盘焦点。看板工具栏与详情抽屉的机房行旁均通过 `buildDataCentersLink` 渲染「数据中心 ↗」入口，同样复用 `externalAnchor` 的安全 HTTPS 校验与 `noopener noreferrer` 新标签页打开。样式层面在根元素启用 `overflow-y: scroll` 与 `scrollbar-gutter: stable` 全局锁定滚动槽，并加固四视图工具栏的换行与最小宽度约束，避免切换筛选与设置子导航时出现页面左右晃动。

**SMTP 预设、测试冷却与通知邮件模板（v1.5.0）。** 发信设置页的 QQ / 163 / Gmail 预设改为按 SMTP 主机名匹配高亮；切换 `465 · SSL`（`implicit_tls`）与 `587 · STARTTLS`（`starttls`）时保持当前邮局高亮并自动联动标准端口，手动填写的非标准端口保持不变。测试邮件冷却时间由 `test_cooldown_seconds` 控制，范围 `0–300` 秒、默认 `10` 秒（`0` 不限频），由 [settings.go](../internal/notify/settings.go) 校验并在 [outbox.go](../internal/notify/outbox.go) 的 `SendTestEmail` 中按最近一次测试记录节流；冷却期内返回剩余秒数的中文提示。

通知邮件模板支持 `stock`（库存变动）、`alert`（监控异常）、`recovery`（异常恢复）、`test`（连通测试）4 类独立配置，每类包含 `mode`（`card` / `text` / `custom_html`）、`accent_color`、`subject`、`body_text` 与 `custom_html`。[templates.go](../internal/notify/templates.go) 负责默认模板、有序变量目录、长度与字段校验以及 `settings` 持久化；[render.go](../internal/notify/render.go) 负责卡片/纯文本/自定义 HTML 渲染、主题控制字符清理与草稿预览；[sanitize.go](../internal/notify/sanitize.go) 与 [styles.go](../internal/notify/styles.go) 基于 `golang.org/x/net/html` 解析后重建白名单标签、表格属性与受限内联样式，移除脚本、样式、框架、事件属性与危险 CSS，强制链接为无用户信息的 HTTPS 地址，并收集去重的 `warnings[]` 反馈。接口由 [email_templates.go](../internal/web/email_templates.go) 提供：`GET /api/v1/settings/email-templates` 返回当前模板、默认模板、变量目录与 HTML/CSS 白名单；`PUT /api/v1/settings/email-templates` 校验并净化保存 4 类模板（保存成功写入 `notify.templates_updated` 审计日志），返回净化后的模板与 `warnings`；`POST /api/v1/settings/email-templates/preview` 按 `kind`、`scenario` 与草稿 `template` 返回 `subject`、`text`、`html`、`warnings`，前端在 `<iframe sandbox="">` 沙箱中展示实时草稿预览。`POST /api/v1/settings/smtp/test` 新增可选 `template` 字段（默认 `test`），可按指定模板发送真实测试邮件；业务模板模拟发送时主题自动加 `[测试] ` 前缀。邮件实际投递时 [message.go](../internal/notify/message.go) 统一按模板渲染 `text/plain` 与 `text/html` 两部分。

## 5. 纵深安全边界

| 边界 | 已实施的保护 | 部署或扩展时要留意的条件 |
| --- | --- | --- |
| 管理入口 | 默认启用 Basic Auth。用户名和密码分别调用 `subtle.ConstantTimeCompare`。同一来源 IP 在 1 分钟内失败 5 次锁定 5 分钟。`GET` 和 `HEAD` 的 `/healthz` 允许无认证访问。 | Basic Auth 需要 HTTPS 保护传输。限流按 `RemoteAddr` 取 IP，位于反向代理后时多个用户可能共享同一计数。 |
| 浏览器写请求与 CSRF | `POST`、`PUT`、`PATCH`、`DELETE` 拒绝 `Sec-Fetch-Site: cross-site`，优先检查 `Origin`，缺失时检查 `Referer`，两者皆无则拒绝。 | `sameOrigin` 校验主机和规范化端口。TLS 连接要求 HTTPS 来源，明文后端兼容在前端终止 TLS 的部署。反向代理应保留正确的 `Host`。 |
| 页面与响应 | CSP 限制脚本为同源，禁止嵌套框架和修改基准 URL，另设 `nosniff`、`DENY` 与 `no-referrer`。 | 当前样式允许内联，脚本仍须同源。新功能应沿用文本节点和受控链接。 |
| 出站连接与 SSRF | 采集只访问允许的 HTTPS 目标，限制重定向的主机、路径与查询串。直连默认使用 `netguard` 检查并固定公网 IP。GeoIP 另有固定目标和地址校验。 | `SMTP_ALLOW_PRIVATE_NET` 可放宽 SMTP 直连限制。管理员配置的代理端点及通过普通隧道解析域名的代理属于信任边界，不能假定这些连接也经过本地公网校验。 |
| 持久化凭据 | [cipher.go](../internal/crypto/cipher.go) 使用 AES-256-GCM 和每次随机生成的 96 位 nonce 保护 SMTP 与代理密码。优先使用 `MASTER_KEY_B64`，否则读取数据库同目录的密钥，文件缺失时生成 32 字节随机密钥，以 `0600` 权限排他创建文件，写入 Base64 编码后的密钥。默认位置为 `/data/.master.key`。 | 加密覆盖凭据，其他业务数据仍可被有权读库的人读取。备份要保留对应密钥并单独控制访问。能同时读取数据库和密钥的人可以解密凭据。 |
| 代理凭据复用 | 编辑与表单测试都调用 `prepare`。已有密码时，若更改协议、主机、端口或用户名，必须提供新密码或显式清除旧密码。 | 预览测试同样可能发出认证信息。HTTP CONNECT 和普通 SOCKS 用户名密码认证本身不加密到代理这一段链路，应使用可信网络或加密代理连接。 |
| 容器与宿主机 | [Dockerfile](../Dockerfile) 以 `10001:10001` 运行。[Compose 配置](../docker-compose.yml) 默认只绑定回环地址，设只读根文件系统、移除全部 Linux capabilities、禁止提权，并限制 CPU、内存和进程数。 | `/data` 挂载持久卷，`/tmp` 为限额临时文件系统。更换挂载目录时，确保 UID 10001 能创建数据库、WAL、锁文件和密钥。 |

## 6. 源码阅读路线与二次开发

### 6.1 建议从一条库存变化开始

1. 从 [cmd/monitor/main.go](../cmd/monitor/main.go) 的 `main` 和 `runServer` 开始，区分健康探针与服务入口，找出后台任务共享的 `context` 及各处回调。
2. 对照 [model/types.go](../internal/model/types.go) 与 [schema_v1.sql](../internal/store/schema_v1.sql)，区分商品的外部 PID、数据库 ID、版本号和规则的有货期。再看 `store.Open` 和 `WithTx`，理解哪些写入必须同步提交。
3. 从 [parser_test.go](../internal/parser/parser_test.go) 的 `TestBudgetKVM` 和 `TestQualityGates` 读起，对照 [离线样本](../testdata/budget_kvm_42.html)，观察一张卡片如何变成 `ParsedProduct`。
4. 沿 `admit`、`fetchRun`、`finish` 读采集器，分别跟踪一次 200、一次 304 和一次 429。对代理行为有疑问时看 [TestCollectorCONNECTFailoverAndStopAtResponse](../internal/collector/http_test.go)。
5. 沿 `ApplySnapshot`、`reconcile`、`evaluate`、`enqueue` 进入规则引擎。用 [watch_test.go](../internal/watch/watch_test.go) 中的 `TestRestart`、`TestUnknownFreezesBaseline` 和 `TestAtomicRollback` 验证重启、未知状态和失败回滚的行为。
6. 看 `drain`、`verify`、`send` 和 `finish` 如何处理一条通知，配合 [notify_test.go](../internal/notify/notify_test.go) 的 `TestUncertain` 与 `TestLeaseRecovery` 理解回执丢失的后果。
7. 最后从 `web.NewHandler` 进入路由，跟踪 `handleListProducts` 到浏览器的 `fetchProducts`，再顺着 `run_id` 从日志界面反查后台处理过程。

### 6.2 本地测试与只读检查

使用 [go.mod](../go.mod) 声明的 Go 1.26，在仓库根目录运行全量测试，或单独重放某一组边界条件。

```sh
go test ./...
go test ./internal/parser -run 'TestBudgetKVM|TestQualityGates' -v
go test ./internal/watch -run 'TestRestart|TestAtomicRollback|TestUnknownFreezesBaseline' -v
go test ./internal/notify -run 'TestUncertain|TestLeaseRecovery' -v
```

需要启动服务时，按 [配置示例](../.env.example) 在进程环境中设置 `ADMIN_PASSWORD`，将 `DB_PATH` 指向可写的独立开发数据库，建议设置 `LISTEN_ADDR=127.0.0.1:8080`。运行 `go run ./cmd/monitor` 会启动真实采集，单纯验证解析逻辑可直接运行上面的离线测试。

检查存储结构时，可在装有 SQLite 命令行客户端的环境中，对一致性备份执行以下命令。示例假定当前目录下的备份名为 `monitor.db`。运行中的数据库可能仍有已提交数据位于 WAL，请使用 SQLite 备份机制，或在服务安全关闭后再复制数据库。

```sh
sqlite3 -readonly monitor.db
```

```sql
.tables
.schema rule_state
.schema notification_logs
SELECT version FROM schema_migrations ORDER BY version;
SELECT outcome, COUNT(*) FROM fetch_runs GROUP BY outcome;
SELECT status, COUNT(*) FROM notification_logs GROUP BY status;
```

这些查询只查看结构与汇总。公开故障报告时，避免附带整库、密钥、完整通知载荷或含出口信息的日志。

### 6.3 如何扩展

**新增页面解析器。** 先在 `testdata/` 加入脱敏样本，并在 `internal/parser/` 覆盖正常、乱序、挑战页、截断、重复标识和数量缺失等情况。新解析器继续返回 `model.ParseResult`，保留稳定的外部 ID 和四种库存语义。当前 `fetchRun` 直接调用 `parser.ParseWHMCS`。新增模板时可以用 `sources.parser_key` 显式分派，同时审查来源白名单和订单链接约束。让不同模板共享 `ApplySnapshot` 的骤减保护和规则逻辑。

**新增通知渠道。** 先确定每条规则要发往哪些渠道，以及各自成功或失败的判据。当前 `notification_logs` 的去重键和投递器按单一邮件渠道设计。若同一事件要投递到多个渠道，建议在增量迁移中为每个渠道保存独立任务，把渠道纳入唯一键，确保一个渠道成功不会吞掉另一个渠道的重试。继续在快照事务内入队，在事务外完成网络交互。为新渠道单独定义超时、回执不明处理和凭据脱敏策略，并测试进程重启与重复回执。

**演进数据结构。** 以 [store_test.go](../internal/store/store_test.go) 的升级、失败回滚和未来版本拒绝测试为起点，追加迁移并更新 `migrate` 的版本分支。保留已发布的历史 SQL，分别验证从空库初始化与从已有数据库升级，两条路径最终应得到相同的结构。

### 6.4 版本注入、镜像元数据与自动发布

[version.go](../internal/version/version.go) 导出三个由链接器在编译期写入的变量：`Version`（默认 `dev`）、`Commit`（默认 `none`）与 `BuildDate`（默认 `unknown`），并提供 `Short()` / `String()` 格式化。`/monitor version`（及 `--version`、`-v`）直接输出版本信息并退出，不加载配置或打开数据库。服务启动时，`system` 日志的 `DetailV1.context` 附带 `version` 字段。已鉴权的 `GET / PUT /api/v1/settings/general` 在顶层返回只读 `app_version`，前端页脚以纯文本等宽字体轻量展示；未鉴权的 `/healthz` 保持极简，不暴露版本、提交或构建时间。

[容器构建](../Dockerfile) 接收 `APP_VERSION`、`APP_COMMIT`、`BUILD_DATE` 三个构建参数（默认 `dev` / `none` / `unknown`），在 `golang:1.26-alpine` 构建阶段通过 `-ldflags` 注入 `internal/version`，并在最终 `scratch` 阶段写入 `org.opencontainers.image.*` 标准 OCI Labels（标题、描述、版本、修订、创建时间与源码地址）。

仓库的自动化流程分为两条：

- [ci.yml](../.github/workflows/ci.yml)：在 `main` 分支 push 与 Pull Request 时以只读权限运行 `go vet ./...`、`go test -count=1 ./...` 与 `node --check internal/web/static/app.js`，同一分支的旧运行会被自动取消。
- [release.yml](../.github/workflows/release.yml)：推送 `v*` 标签后，先执行与 CI 相同的质量门禁，再通过 Docker Buildx 构建并推送 `linux/amd64` 与 `linux/arm64` 双架构镜像到 `ghcr.io/felixworkhub/greencloud-monitor`（语义化版本标签、完整标签与稳定版 `latest`），随后编译双架构静态二进制归档与 `SHA256SUMS.txt`，从 [CHANGELOG.md](../CHANGELOG.md) 中按标签名提取对应章节（未找到时回退为简短说明）并追加 `Docker 镜像` 拉取指引，最后通过 `gh release create` 发布 GitHub Release。工作流中的标签名一律经环境变量传入脚本并加引号使用，不在 `run:` 中直接插值。

发布新版本时，先在 [CHANGELOG.md](../CHANGELOG.md) 写入匹配的 `## [vX.Y.Z]` 章节并提交，再推送同名附注标签；本地构建镜像时可显式传入构建参数复现相同元数据：

```sh
docker build \
  --build-arg APP_VERSION=v1.4.0 \
  --build-arg APP_COMMIT="$(git rev-parse --short HEAD)" \
  --build-arg BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -t greencloud-monitor:local .
```
