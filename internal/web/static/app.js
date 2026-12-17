/* ==========================================================================
 * GreenCloud Monitor · UI v2 — 「绿云脉冲 / Editorial Ops Console」
 * Embedded Ops Console App (vanilla JS, zero dependencies, zero markup injection).
 *
 * Security note: ALL dynamic data is rendered exclusively through
 * document.createElement + textContent (see el() below). This file builds
 * DOM nodes only; it never injects markup strings or executes dynamic code.
 * ========================================================================== */
(function () {
  'use strict';

  /* ------------------------------------------------------------------------
   * Constants & labels
   * ---------------------------------------------------------------------- */

  var REFRESH_MS = 5000;
  var TZ = 'Asia/Shanghai';
  var FETCH_TIMEOUT_MS = 12000;
  var RUN_POLL_MS = 1000;
  var RUN_POLL_MAX_MS = 25000;
  var RUN_POLL_SLOW_MS = 5000;
  var LOG_AUTOREFRESH_MS = 5000;
  var BATCH_TIMEOUT_MS = 60000;
  var BATCH_WATCH_MAX = 200;
  var DATA_CENTERS_URL = 'https://green.cloud/data-centers.php';
  var DATA_CENTERS_TITLE = '打开 GreenCloud 官方数据中心与测速 IP';

  var HEALTH_LABELS = {
    healthy: '正常',
    backing_off: '退避中',
    paused: '已暂停',
    stale: '数据过期',
    disabled: '已停用',
    unknown: '未知'
  };

  var STOCK_LABELS = {
    in_stock: '有货',
    out_of_stock: '售罄',
    unmetered: '未标余量',
    unknown: '未知'
  };

  var CYCLE_LABELS = {
    annual: '年',
    yearly: '年',
    monthly: '月',
    quarterly: '季',
    semiannual: '半年',
    biennial: '两年',
    triennial: '三年',
    weekly: '周',
    daily: '日'
  };

  var EVENT_KIND_LABELS = {
    discovered: '首次发现',
    restocked: '补货',
    sold_out: '售罄',
    qty_increased: '库存增加',
    qty_decreased: '库存减少',
    became_unmetered: '转为未标余量',
    became_unknown: '状态未知',
    spec_changed: '配置/价格变更',
    missing: '列表缺席',
    reappeared: '重新出现',
    archived: '已归档',
    identity_changed: '身份变更（疑似换品）'
  };

  var EVENT_KIND_FALLBACK = {
    discovered: '首次发现该机型',
    restocked: '库存恢复有货',
    sold_out: '库存归零售罄',
    qty_increased: '库存数量增加',
    qty_decreased: '库存数量减少',
    became_unmetered: '转为未标余量（不限数）',
    became_unknown: '库存状态变为未知',
    spec_changed: '配置或价格发生变更',
    missing: '从商品列表中消失',
    reappeared: '重新出现在商品列表中',
    archived: '已归档（保留订阅与历史）',
    identity_changed: '机型名称或下单路径变更，疑似换品'
  };

  var NOTIF_STATUS_LABELS = {
    pending: '排队中',
    sending: '发送中',
    retry: '重试中',
    accepted: '已接受',
    delivery_uncertain: '待核验',
    expired: '已过期',
    canceled: '已取消',
    failed: '失败'
  };

  var NOTIF_CATEGORY_LABELS = {
    stock: '库存提醒',
    alert: '异常告警',
    recovery: '恢复通知',
    test: '测试邮件'
  };

  var SORT_OPTIONS = [
    { value: 'default', label: '默认排序' },
    { value: 'price_asc', label: '价格从低到高' },
    { value: 'price_desc', label: '价格从高到低' },
    { value: 'stock_desc', label: '库存从高到低' },
    { value: 'ram_desc', label: '内存从高到低' },
    { value: 'changed_desc', label: '最近变动优先' }
  ];

  var STATUS_PILLS = [
    { value: 'all', label: '全部' },
    { value: 'in_stock', label: '有货' },
    { value: 'out_of_stock', label: '售罄' },
    { value: 'unmetered', label: '不限量' },
    { value: 'unknown', label: '异常' }
  ];

  var VALID_STOCKS = ['all', 'in_stock', 'out_of_stock', 'unmetered', 'unknown'];

  var SMTP_PRESETS = [
    { key: 'qq', label: 'QQ 邮箱', host: 'smtp.qq.com', port: 465, tls_mode: 'implicit_tls', note: 'smtp.qq.com:465', tls: '465 · SSL' },
    { key: '163', label: '163 邮箱', host: 'smtp.163.com', port: 465, tls_mode: 'implicit_tls', note: 'smtp.163.com:465', tls: '465 · SSL' },
    { key: 'gmail', label: 'Gmail', host: 'smtp.gmail.com', port: 587, tls_mode: 'starttls', note: 'smtp.gmail.com:587', tls: '587 · STARTTLS' },
    { key: 'custom', label: '自定义 SMTP', host: '', port: 0, tls_mode: '', note: '手动填写', tls: '自定义' }
  ];

  var SMTP_TEST_TEMPLATES = [
    { value: 'test', label: '连通测试邮件' },
    { value: 'stock', label: '模拟库存补货' },
    { value: 'alert', label: '模拟监控异常' },
    { value: 'recovery', label: '模拟异常恢复' }
  ];

  var LOGS_SEEN_ERROR_KEY = 'greencloud.logsSeenErrorId';
  var MAX_SAFE_INT = 9007199254740991;

  var TEMPLATE_KINDS = ['stock', 'alert', 'recovery', 'test'];
  var TEMPLATE_KIND_LABELS = {
    stock: '库存变动',
    alert: '监控异常',
    recovery: '异常恢复',
    test: '连通测试'
  };
  var TEMPLATE_MODES = [
    { value: 'card', label: '精致卡片' },
    { value: 'text', label: '极简纯文本' },
    { value: 'custom_html', label: '自定义 HTML' }
  ];
  var TEMPLATE_DEFAULT_ACCENTS = {
    stock: '#059669',
    alert: '#e11d48',
    recovery: '#059669',
    test: '#18181b'
  };
  var TEMPLATE_ACCENT_PRESETS = [
    { value: '#059669', label: '翠绿' },
    { value: '#e11d48', label: '玫红' },
    { value: '#18181b', label: '墨黑' },
    { value: '#4f46e5', label: '靛蓝' },
    { value: '#d97706', label: '琥珀' }
  ];
  var PREVIEW_SCENARIOS = {
    stock: [
      { value: 'restocked', label: '补货' },
      { value: 'sold_out', label: '已售罄' },
      { value: 'qty_increased', label: '库存增加' }
    ],
    alert: [{ value: 'alert', label: '监控异常' }],
    recovery: [{ value: 'recovery', label: '异常恢复' }],
    test: [{ value: 'test', label: '连通测试' }]
  };
  var TEMPLATE_RULE_ROWS = [
    {
      kind: '库存变动',
      text: '库存达到监控门槛时提醒补货。首次已达标可按规则立即提醒。同一规则、机型和本轮有货状态去重。库存增加、已售罄、从售罄变为未标余量按各自开关和版本去重。库存增加还要满足规则冷却，默认 1800 秒。发送前复核有效性，超过 15 分钟的库存提醒过期。'
    },
    {
      kind: '监控异常',
      text: '遇到验证或访问受限、限流、页面结构异常，或常规采集连续失败至少 3 次时按故障类型告警。同一监控源和故障码 24 小时内去重。'
    },
    {
      kind: '异常恢复',
      text: '已记录异常后连续两次健康采集，发送一次恢复通知并注明原故障类型。'
    },
    {
      kind: '连通测试',
      text: '仅手动触发，四种测试共用测试冷却。模拟邮件记录在测试类别，不消耗正式通知的去重额度。预览不会发送邮件。'
    }
  ];
  var TEMPLATE_SECURITY_TEXT = '变量插入 HTML 时会自动转义，系统会移除白名单外的标签、属性和样式。建议用表格与内联样式排版，仅使用 HTTPS 链接。不同邮件客户端的显示可能有差异。';
  var TEMPLATE_RETRY_NOTE = '临时投递失败后按 15、60、180 秒重试。回执不明最多自动补发确认一次，请核对收件箱。';
  var ACCENT_HEX_RE = /^#[0-9a-fA-F]{6}$/;

  var DEFAULT_WATCH = {
    enabled: false,
    min_qty: 1,
    notify_current: true,
    notify_increase: false,
    notify_sold_out: false,
    notify_unmetered: false,
    cooldown_s: 1800
  };

  var EMAIL_RE = /^[^\s@,]+@[^\s@,]+\.[^\s@,]+$/;

  var PROXY_SCHEMES = [
    { value: 'http', label: 'HTTP（http）' },
    { value: 'https', label: 'HTTPS（https）' },
    { value: 'socks5', label: 'SOCKS5（socks5）' },
    { value: 'socks5h', label: 'SOCKS5H（socks5h）' }
  ];
  var VALID_PROXY_SCHEMES = ['http', 'https', 'socks5', 'socks5h'];

  var LOG_MODULES = ['system', 'collector', 'proxy', 'watch', 'notify', 'auth'];
  var LOG_LEVELS = [
    { value: '', label: '全部', cls: '' },
    { value: 'INFO', label: 'INFO', cls: 'log-level-info' },
    { value: 'WARN', label: 'WARN', cls: 'log-level-warn' },
    { value: 'ERROR', label: 'ERROR', cls: 'log-level-error' }
  ];

  var SETTINGS_TABS = ['general', 'collect', 'smtp', 'proxy'];
  var VIEWS = ['products', 'history', 'logs', 'settings'];

  var PRODUCT_VIEW_STORAGE_KEY = 'greencloud.productView';
  var PAGE_SIZE_OPTIONS = [20, 30, 50, 100, 300, 0];
  var LIST_KEYS = ['products', 'proxies', 'events', 'notifications', 'logs'];

  var DEFAULT_GENERAL_SETTINGS = {
    site_name: 'GreenCloud',
    site_tag: '监控',
    icon_mode: 'preset',
    icon_preset: 'shield_pulse',
    icon_data_url: '',
    repo_url: 'https://github.com/FelixWorkHub/greencloud-monitor',
    default_page_size: 20,
    default_product_view: 'list'
  };

  var ICON_PRESETS = [
    { id: 'shield_pulse', label: '盾牌脉冲' },
    { id: 'server_rack', label: '服务器' },
    { id: 'radar', label: '雷达' },
    { id: 'terminal', label: '终端' },
    { id: 'cloud_bolt', label: '闪电云' },
    { id: 'globe_ring', label: '地球' }
  ];

  var PRESET_ICON_DEFS = {
    shield_pulse: [
      ['path', { d: 'M12 2.5L19.5 5.6V11.4C19.5 16.1 16.4 19.7 12 21.5C7.6 19.7 4.5 16.1 4.5 11.4V5.6L12 2.5Z' }],
      ['path', { d: 'M7.5 12.2H10L11.4 9.2L13.1 14.8L14.5 12.2H16.5' }]
    ],
    server_rack: [
      ['rect', { x: '3', y: '3', width: '18', height: '7', rx: '2' }],
      ['rect', { x: '3', y: '14', width: '18', height: '7', rx: '2' }],
      ['line', { x1: '7', y1: '6.5', x2: '7.01', y2: '6.5' }],
      ['line', { x1: '7', y1: '17.5', x2: '7.01', y2: '17.5' }]
    ],
    radar: [
      ['circle', { cx: '12', cy: '12', r: '9' }],
      ['circle', { cx: '12', cy: '12', r: '4.5' }],
      ['line', { x1: '12', y1: '12', x2: '18.4', y2: '5.6' }],
      ['circle', { cx: '16.2', cy: '7.8', r: '1', fill: 'currentColor', stroke: 'none' }]
    ],
    terminal: [
      ['rect', { x: '2.5', y: '4', width: '19', height: '16', rx: '2.5' }],
      ['polyline', { points: '7 9 10.5 12 7 15' }],
      ['line', { x1: '12.5', y1: '15', x2: '17', y2: '15' }]
    ],
    cloud_bolt: [
      ['path', { d: 'M7 18a4.5 4.5 0 0 1-.6-8.96A6 6 0 0 1 18 9.5a4.25 4.25 0 0 1 .5 8.47' }],
      ['polygon', { points: '12.5 10 9 15 12 15 11 20 15 14 12 14 13.5 10' }]
    ],
    globe_ring: [
      ['circle', { cx: '12', cy: '12', r: '9' }],
      ['path', { d: 'M3 12h18' }],
      ['path', { d: 'M12 3a14 14 0 0 0 0 18a14 14 0 0 0 0-18z' }]
    ]
  };

  var ICON_DATA_URL_RE = /^data:image\/(png|jpeg|webp|x-icon|vnd\.microsoft\.icon);base64,[A-Za-z0-9+/=]+$/;
  var ICON_MAX_BYTES = 65536;
  var UPLOAD_MIME_TO_KIND = {
    'image/png': 'png',
    'image/jpeg': 'jpeg',
    'image/jpg': 'jpeg',
    'image/webp': 'webp',
    'image/x-icon': 'ico',
    'image/vnd.microsoft.icon': 'ico'
  };
  var UPLOAD_KIND_TO_MIME = {
    png: 'image/png',
    jpeg: 'image/jpeg',
    webp: 'image/webp',
    ico: 'image/x-icon'
  };

  /* Forensic log dictionaries */
  var STAGE_LABELS = {
    complete: '完成',
    config: '配置解密',
    proxy_dns: '代理域名解析',
    proxy_dial: '代理建连',
    proxy_auth: '代理认证',
    proxy_tunnel: '代理隧道握手',
    proxy_tls: '代理 TLS 握手',
    target_dns: '目标域名解析',
    target_dial: '目标建连',
    target_tls: '目标 TLS 握手',
    target_http: '目标 HTTP 响应',
    target_body: '目标正文读取',
    parse: '页面解析',
    commit: '快照提交',
    batch: '批量测试',
    schedule: '调度',
    geo: '出口定位',
    watch: '库存监听',
    notify: '邮件通知',
    auth: '登录认证',
    settings: '设置',
    system: '系统'
  };

  var ERROR_CODE_LABELS = {
    dns_error: '代理域名 DNS 解析失败',
    dial_timeout: '代理服务器连接超时',
    connection_refused: '代理服务器拒绝连接',
    proxy_auth_failed: '代理认证失败',
    tunnel_handshake_failed: '代理隧道握手失败',
    tunnel_timeout: '代理隧道握手超时',
    proxy_tls_error: '代理 TLS 握手失败',
    proxy_unreachable: '代理服务器不可达',
    tls_error: '目标网站 TLS 证书或握手失败',
    target_timeout: '目标网站响应超时',
    target_http_error: '目标网站返回异常 HTTP 状态',
    target_dns_error: '目标网站 DNS 解析失败',
    target_connection_refused: '目标网站拒绝连接',
    transport_error: '网络传输异常',
    target_body_error: '目标正文读取失败',
    target_blocked: '目标地址被拒绝',
    challenge_detected: '检测到人机挑战页',
    stale_cache: '缓存数据过旧',
    invalid_structure: '页面结构解析失败',
    shrink_pending: '机型数量缩减待确认',
    commit_failed: '快照提交失败',
    batch_timeout: '批次测试超时未完成',
    canceled: '请求已取消',
    config_error: '代理配置解密失败',
    pool_exhausted: '代理池全部节点失败'
  };

  var ERROR_CODE_SHORT = {
    dns_error: 'DNS 解析失败',
    dial_timeout: '连接超时',
    connection_refused: '拒绝连接',
    proxy_auth_failed: '代理认证失败',
    tunnel_handshake_failed: '隧道握手失败',
    tunnel_timeout: '隧道超时',
    proxy_tls_error: '代理 TLS 失败',
    proxy_unreachable: '代理不可达',
    tls_error: 'TLS 失败',
    target_timeout: '目标超时',
    target_http_error: '目标 HTTP 错误',
    target_dns_error: '目标 DNS 失败',
    target_connection_refused: '目标拒绝连接',
    transport_error: '传输异常',
    target_body_error: '正文读取失败',
    target_blocked: '目标被拒绝',
    challenge_detected: '人机挑战',
    stale_cache: '缓存过旧',
    invalid_structure: '结构异常',
    shrink_pending: '缩量待确认',
    commit_failed: '提交失败',
    batch_timeout: '批次超时',
    canceled: '已取消',
    config_error: '配置解密失败',
    pool_exhausted: '代理池耗尽'
  };

  var GEO_STATUS_LABELS = {
    ok: '成功',
    unavailable: '不可用',
    skipped: '已跳过'
  };

  var SAVE_STATUS_LABELS = {
    saved: '已保存',
    preview: '仅预览（未保存）',
    skipped: '已跳过',
    changed: '配置已变更（未保存）',
    deleted: '代理已删除（未保存）',
    write_failed: '写入失败（未保存）'
  };

  var TRIGGER_LABELS = {
    manual: '手动',
    scheduled: '定时',
    single: '单次测试',
    preview: '表单预览',
    batch: '批量测试'
  };

  var ROUTE_LABELS = {
    direct: '直连',
    proxy: '代理池'
  };

  var RULE_KIND_LABELS = {
    direct: '直接规则',
    filter: '筛选规则'
  };

  var CONTEXT_LABEL_ORDER = [
    'run_id', 'batch_id', 'source_id', 'trigger', 'attempt', 'attempts', 'concurrency',
    'route', 'proxy_id', 'proxy', 'exit_ip', 'exit_location', 'geo_status', 'geo_elapsed_ms', 'remote_ip', 'dial_ms', 'elapsed_ms', 'http_status',
    'parsed_count', 'in_stock_count', 'out_of_stock_count', 'unmetered_count', 'unknown_count', 'next_due_at', 'not_before', 'next_retry_at', 'reason',
    'product_id', 'external_id', 'product_name', 'location', 'price_raw', 'price_minor', 'currency', 'cycle', 'event_id', 'revision', 'prev_state', 'curr_state', 'prev_qty', 'curr_qty', 'qty', 'stock_state',
    'rule_id', 'matched_count', 'triggered_count', 'enqueued_count', 'notification_id', 'status', 'enabled', 'mode', 'total_count', 'updated_count', 'enqueued_immediate_count', 'interval_s', 'min_qty', 'cooldown_s', 'smtp_use_proxy', 'notify_current', 'notify_sold_out', 'notify_increase', 'notify_unmetered',
    'total', 'ok_count', 'fail_count', 'incomplete_count', 'unsaved_count', 'geo_ok_count', 'geo_unavailable_count'
  ];

  var CONTEXT_LABELS = {
    run_id: '运行编号', batch_id: '批次编号', source_id: '监控源编号', trigger: '触发方式',
    attempt: '当前尝试序号', attempts: '实际尝试次数', concurrency: '并发上限',
    route: '出站方式', proxy_id: '代理编号', proxy: '代理地址', exit_ip: '出口 IP',
    exit_location: '出口位置', geo_status: '定位状态', geo_elapsed_ms: '定位耗时',
    remote_ip: '客户端 IP', dial_ms: '建连耗时', elapsed_ms: '总耗时', http_status: '目标 HTTP 状态',
    parsed_count: '解析机型数', in_stock_count: '有货', out_of_stock_count: '售罄',
    unmetered_count: '无数量限制', unknown_count: '未知', next_due_at: '下次计划采集',
    not_before: '主机最早放行', next_retry_at: '下次重试', reason: '暂停或退避原因',
    product_id: '机型编号', external_id: '站点编号', product_name: '完整机型名',
    location: '机房', price_raw: '原标价', price_minor: '最小货币单位金额', currency: '币种',
    cycle: '周期', event_id: '事件编号', revision: '修订号', prev_state: '变动前状态',
    curr_state: '变动后状态', prev_qty: '变动前余量', curr_qty: '变动后余量', qty: '库存',
    stock_state: '库存状态', rule_id: '规则编号', matched_count: '匹配规则数',
    triggered_count: '已触发规则数', enqueued_count: '入队数', notification_id: '通知编号',
    status: '投递状态', enabled: '已启用', mode: '模式', total_count: '目标数',
    updated_count: '更新数', enqueued_immediate_count: '即时入队数', interval_s: '采集间隔', min_qty: '最低余量',
    cooldown_s: '提醒冷却', smtp_use_proxy: '发信走代理', notify_current: '当前有货提醒',
    notify_sold_out: '售罄提醒', notify_increase: '增量提醒', notify_unmetered: '未标余量提醒',
    total: '总条数', ok_count: '连通', fail_count: '未成功', incomplete_count: '未完成',
    unsaved_count: '未保存', geo_ok_count: '定位成功', geo_unavailable_count: '定位不可用'
  };

  var FIELD_LABELS = {
    qty: '库存',
    stock_state: '库存状态',
    price_raw: '原标价',
    price_minor: '最小货币单位金额',
    currency: '币种',
    cycle: '周期',
    name: '机型名称',
    location_display: '机房',
    slug: '下单路径',
    cpu_text: 'CPU',
    ram_text: '内存',
    disk_text: '硬盘',
    bandwidth_text: '流量',
    qty_raw: '原始余量',
    presence: '在列状态'
  };

  var DETAIL_TOP_KEYS = {
    v: 1, event: 1, summary_tags: 1, stage: 1, error_code: 1, cause: 1, hint: 1,
    context: 1, changes: 1, chain: 1, triggered_rules: 1, failures: 1, omitted_count: 1
  };

  var LEGACY_ERROR_CODES = {
    dns_error: 1, dial_timeout: 1, connection_refused: 1, proxy_auth_failed: 1,
    tunnel_handshake_failed: 1, tunnel_timeout: 1, proxy_tls_error: 1, proxy_unreachable: 1,
    tls_error: 1, target_timeout: 1, target_http_error: 1, target_dns_error: 1,
    target_connection_refused: 1, transport_error: 1, target_body_error: 1,
    target_blocked: 1, challenge_detected: 1, stale_cache: 1, invalid_structure: 1,
    shrink_pending: 1, commit_failed: 1, batch_timeout: 1, canceled: 1, config_error: 1,
    pool_exhausted: 1
  };

  /* ------------------------------------------------------------------------
   * Icons (inline SVG built via createElementNS — no markup strings)
   * ---------------------------------------------------------------------- */

  var SVG_NS = 'http://www.w3.org/2000/svg';
  var ICON_DEFS = {
    chevron: [['path', { d: 'M6 9l6 6 6-6' }]],
    refresh: [
      ['path', { d: 'M21 12a9 9 0 1 1-2.64-6.36' }],
      ['path', { d: 'M21 3v6h-6' }]
    ],
    play: [['path', { d: 'M6 4l14 8-14 8z' }]],
    sliders: [
      ['line', { x1: '4', y1: '21', x2: '4', y2: '14' }],
      ['line', { x1: '4', y1: '10', x2: '4', y2: '3' }],
      ['line', { x1: '12', y1: '21', x2: '12', y2: '12' }],
      ['line', { x1: '12', y1: '8', x2: '12', y2: '3' }],
      ['line', { x1: '20', y1: '21', x2: '20', y2: '16' }],
      ['line', { x1: '20', y1: '12', x2: '20', y2: '3' }],
      ['line', { x1: '1', y1: '14', x2: '7', y2: '14' }],
      ['line', { x1: '9', y1: '8', x2: '15', y2: '8' }],
      ['line', { x1: '17', y1: '16', x2: '23', y2: '16' }]
    ],
    search: [
      ['circle', { cx: '11', cy: '11', r: '7' }],
      ['line', { x1: '21', y1: '21', x2: '16.65', y2: '16.65' }]
    ],
    external: [
      ['path', { d: 'M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6' }],
      ['polyline', { points: '15 3 21 3 21 9' }],
      ['line', { x1: '10', y1: '14', x2: '21', y2: '3' }]
    ],
    alert: [
      ['path', { d: 'M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z' }],
      ['line', { x1: '12', y1: '9', x2: '12', y2: '13' }],
      ['line', { x1: '12', y1: '17', x2: '12.01', y2: '17' }]
    ],
    info: [
      ['circle', { cx: '12', cy: '12', r: '10' }],
      ['line', { x1: '12', y1: '16', x2: '12', y2: '12' }],
      ['line', { x1: '12', y1: '8', x2: '12.01', y2: '8' }]
    ],
    check: [['polyline', { points: '20 6 9 17 4 12' }]],
    close: [
      ['line', { x1: '18', y1: '6', x2: '6', y2: '18' }],
      ['line', { x1: '6', y1: '6', x2: '18', y2: '18' }]
    ],
    xcircle: [
      ['circle', { cx: '12', cy: '12', r: '10' }],
      ['line', { x1: '15', y1: '9', x2: '9', y2: '15' }],
      ['line', { x1: '9', y1: '9', x2: '15', y2: '15' }]
    ],
    clock: [
      ['circle', { cx: '12', cy: '12', r: '10' }],
      ['polyline', { points: '12 6 12 12 16 14' }]
    ],
    inbox: [
      ['polyline', { points: '22 12 16 12 14 15 10 15 8 12 2 12' }],
      ['path', { d: 'M5.45 5.11L2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z' }]
    ],
    shield: [
      ['path', { d: 'M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z' }],
      ['polyline', { points: '9 12 11 14 15 10' }]
    ],
    pulseshield: [
      ['path', { d: 'M12 2.5L19.5 5.6V11.4C19.5 16.1 16.4 19.7 12 21.5C7.6 19.7 4.5 16.1 4.5 11.4V5.6L12 2.5Z' }],
      ['path', { d: 'M7.5 12.2H10L11.4 9.2L13.1 14.8L14.5 12.2H16.5' }]
    ],
    mail: [
      ['rect', { x: '2', y: '4', width: '20', height: '16', rx: '2' }],
      ['polyline', { points: '22 6 12 13 2 6' }]
    ],
    plus: [
      ['line', { x1: '12', y1: '5', x2: '12', y2: '19' }],
      ['line', { x1: '5', y1: '12', x2: '19', y2: '12' }]
    ],
    grid: [
      ['rect', { x: '3', y: '3', width: '7', height: '7', rx: '1.5' }],
      ['rect', { x: '14', y: '3', width: '7', height: '7', rx: '1.5' }],
      ['rect', { x: '14', y: '14', width: '7', height: '7', rx: '1.5' }],
      ['rect', { x: '3', y: '14', width: '7', height: '7', rx: '1.5' }]
    ],
    activity: [['polyline', { points: '22 12 18 12 15 21 9 3 6 12 2 12' }]],
    terminal: [
      ['polyline', { points: '4 17 10 11 4 5' }],
      ['line', { x1: '12', y1: '19', x2: '20', y2: '19' }]
    ],
    gear: [
      ['circle', { cx: '12', cy: '12', r: '3' }],
      ['path', { d: 'M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1 0 2.83 2 2 0 0 1-2.83 0l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-2 2 2 2 0 0 1-2-2v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83 0 2 2 0 0 1 0-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1-2-2 2 2 0 0 1 2-2h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 0-2.83 2 2 0 0 1 2.83 0l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 2-2 2 2 0 0 1 2 2v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 0 2 2 0 0 1 0 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 2 2 2 2 0 0 1-2 2h-.09a1.65 1.65 0 0 0-1.51 1z' }]
    ],
    globe: [
      ['circle', { cx: '12', cy: '12', r: '10' }],
      ['line', { x1: '2', y1: '12', x2: '22', y2: '12' }],
      ['path', { d: 'M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z' }]
    ],
    lock: [
      ['rect', { x: '3', y: '11', width: '18', height: '11', rx: '2' }],
      ['path', { d: 'M7 11V7a5 5 0 0 1 10 0v4' }]
    ],
    bell: [
      ['path', { d: 'M18 8A6 6 0 0 0 6 8c0 7-3 9-3 9h18s-3-2-3-9' }],
      ['path', { d: 'M13.73 21a2 2 0 0 1-3.46 0' }]
    ],
    zap: [['polygon', { points: '13 2 3 14 12 14 11 22 21 10 12 10 13 2' }]],
    bolt: [['polygon', { points: '13 2 3 14 12 14 11 22 21 10 12 10 13 2' }]],
    copy: [
      ['rect', { x: '9', y: '9', width: '13', height: '13', rx: '2' }],
      ['path', { d: 'M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1' }]
    ],
    trash: [
      ['polyline', { points: '3 6 5 6 21 6' }],
      ['path', { d: 'M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2' }]
    ],
    edit: [
      ['path', { d: 'M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7' }],
      ['path', { d: 'M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z' }]
    ],
    layers: [
      ['polygon', { points: '12 2 2 7 12 12 22 7 12 2' }],
      ['polyline', { points: '2 17 12 22 22 17' }],
      ['polyline', { points: '2 12 12 17 22 12' }]
    ],
    checkcircle: [
      ['path', { d: 'M22 11.08V12a10 10 0 1 1-5.93-9.14' }],
      ['polyline', { points: '22 4 12 14.01 9 11.01' }]
    ],
    helpcircle: [
      ['circle', { cx: '12', cy: '12', r: '10' }],
      ['path', { d: 'M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3' }],
      ['line', { x1: '12', y1: '17', x2: '12.01', y2: '17' }]
    ],
    server: [
      ['rect', { x: '2', y: '2', width: '20', height: '8', rx: '2' }],
      ['rect', { x: '2', y: '14', width: '20', height: '8', rx: '2' }],
      ['line', { x1: '6', y1: '6', x2: '6.01', y2: '6' }],
      ['line', { x1: '6', y1: '18', x2: '6.01', y2: '18' }]
    ],
    pin: [
      ['path', { d: 'M21 10c0 7-9 13-9 13s-9-6-9-13a9 9 0 0 1 18 0z' }],
      ['circle', { cx: '12', cy: '10', r: '3' }]
    ],
    wrench: [
      ['path', { d: 'M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z' }]
    ]
  };

  function svgIcon(name, cls) {
    var def = ICON_DEFS[name];
    if (!def) return null;
    var svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    if (cls) svg.setAttribute('class', cls);
    for (var i = 0; i < def.length; i++) {
      var item = def[i];
      var node = document.createElementNS(SVG_NS, item[0]);
      var attrs = item[1];
      for (var key in attrs) {
        if (Object.prototype.hasOwnProperty.call(attrs, key)) {
          node.setAttribute(key, attrs[key]);
        }
      }
      svg.appendChild(node);
    }
    return svg;
  }

  function presetIdValid(id) {
    return typeof id === 'string' && Object.prototype.hasOwnProperty.call(PRESET_ICON_DEFS, id);
  }

  function buildPresetGlyph(presetId) {
    var id = presetIdValid(presetId) ? presetId : 'shield_pulse';
    var def = PRESET_ICON_DEFS[id];
    var svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    for (var i = 0; i < def.length; i++) {
      var item = def[i];
      var node = document.createElementNS(SVG_NS, item[0]);
      var attrs = item[1];
      for (var key in attrs) {
        if (Object.prototype.hasOwnProperty.call(attrs, key)) node.setAttribute(key, attrs[key]);
      }
      svg.appendChild(node);
    }
    return svg;
  }

  function presetFaviconDataUrl(presetId) {
    var id = presetIdValid(presetId) ? presetId : 'shield_pulse';
    var def = PRESET_ICON_DEFS[id];
    var ns = SVG_NS;
    var svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('xmlns', ns);
    svg.setAttribute('viewBox', '0 0 32 32');
    var rect = document.createElementNS(ns, 'rect');
    rect.setAttribute('width', '32');
    rect.setAttribute('height', '32');
    rect.setAttribute('rx', '9');
    rect.setAttribute('fill', '#059669');
    svg.appendChild(rect);
    var g = document.createElementNS(ns, 'g');
    g.setAttribute('transform', 'translate(4 4)');
    g.setAttribute('fill', 'none');
    g.setAttribute('stroke', '#ffffff');
    g.setAttribute('stroke-width', '2');
    g.setAttribute('stroke-linecap', 'round');
    g.setAttribute('stroke-linejoin', 'round');
    for (var i = 0; i < def.length; i++) {
      var item = def[i];
      var node = document.createElementNS(ns, item[0]);
      var attrs = item[1];
      for (var key in attrs) {
        if (Object.prototype.hasOwnProperty.call(attrs, key)) node.setAttribute(key, attrs[key]);
      }
      g.appendChild(node);
    }
    svg.appendChild(g);
    var xml = '';
    try {
      xml = new XMLSerializer().serializeToString(svg);
    } catch (e) {
      xml = '';
    }
    return 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(xml);
  }

  function decodeBase64Bytes(b64) {
    try {
      var bin = atob(b64);
      var bytes = new Uint8Array(bin.length);
      for (var i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      return bytes;
    } catch (e) {
      return null;
    }
  }

  function iconBytesMatchKind(bytes, kind) {
    if (!bytes) return false;
    if (kind === 'png') {
      return bytes.length >= 8 && bytes[0] === 0x89 && bytes[1] === 0x50 && bytes[2] === 0x4e && bytes[3] === 0x47 &&
        bytes[4] === 0x0d && bytes[5] === 0x0a && bytes[6] === 0x1a && bytes[7] === 0x0a;
    }
    if (kind === 'jpeg') {
      return bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff;
    }
    if (kind === 'webp') {
      return bytes.length >= 12 &&
        bytes[0] === 0x52 && bytes[1] === 0x49 && bytes[2] === 0x46 && bytes[3] === 0x46 &&
        bytes[8] === 0x57 && bytes[9] === 0x45 && bytes[10] === 0x42 && bytes[11] === 0x50;
    }
    if (kind === 'ico') {
      return bytes.length >= 4 && bytes[0] === 0x00 && bytes[1] === 0x00 && bytes[2] === 0x01 && bytes[3] === 0x00;
    }
    return false;
  }

  function validateIconDataUrl(url) {
    if (typeof url !== 'string' || !ICON_DATA_URL_RE.test(url)) return false;
    var comma = url.indexOf(',');
    var b64 = url.slice(comma + 1);
    var bytes = decodeBase64Bytes(b64);
    if (!bytes || bytes.length === 0 || bytes.length > ICON_MAX_BYTES) return false;
    var mimeMatch = /^data:image\/(png|jpeg|webp|x-icon|vnd\.microsoft\.icon);/.exec(url);
    if (!mimeMatch) return false;
    var kind = (mimeMatch[1] === 'vnd.microsoft.icon' || mimeMatch[1] === 'x-icon') ? 'ico' : mimeMatch[1];
    return iconBytesMatchKind(bytes, kind);
  }

  /* ------------------------------------------------------------------------
   * Safe DOM builder — the ONLY way dynamic data enters the document
   * ---------------------------------------------------------------------- */

  function appendChildren(node, children) {
    for (var i = 0; i < children.length; i++) {
      var child = children[i];
      if (child === null || child === undefined || child === false) continue;
      if (Array.isArray(child)) {
        appendChildren(node, child);
      } else if (child instanceof Node) {
        node.appendChild(child);
      } else {
        node.appendChild(document.createTextNode(String(child)));
      }
    }
  }

  function el(tag, attrs) {
    var node = document.createElement(tag);
    if (attrs) {
      var keys = Object.keys(attrs);
      for (var i = 0; i < keys.length; i++) {
        var k = keys[i];
        var v = attrs[k];
        if (v === null || v === undefined || v === false) continue;
        if (k === 'class') {
          node.className = String(v);
        } else if (k === 'text') {
          node.textContent = String(v);
        } else if (k === 'dataset' && typeof v === 'object') {
          for (var dk in v) {
            if (Object.prototype.hasOwnProperty.call(v, dk) && v[dk] !== null && v[dk] !== undefined) {
              node.dataset[dk] = String(v[dk]);
            }
          }
        } else if (k.indexOf('on') === 0 && typeof v === 'function') {
          node.addEventListener(k.slice(2).toLowerCase(), v);
        } else if (k.indexOf('on') === 0) {
          // Never accept inline event handler strings.
          continue;
        } else if (v === true) {
          node.setAttribute(k, '');
        } else {
          node.setAttribute(k, String(v));
        }
      }
    }
    appendChildren(node, Array.prototype.slice.call(arguments, 2));
    return node;
  }

  function $id(id) {
    return document.getElementById(id);
  }

  function $all(sel, root) {
    return Array.prototype.slice.call((root || document).querySelectorAll(sel));
  }

  function safeHttpsUrl(url) {
    if (typeof url !== 'string') return null;
    var trimmed = url.trim();
    if (!trimmed.startsWith('https://')) return null;
    try {
      var parsed = new URL(trimmed);
      if (parsed.protocol !== 'https:' || parsed.username || parsed.password) return null;
      return parsed.href;
    } catch (e) {
      return null;
    }
  }

  function externalAnchor(url, className, label, iconName) {
    var safe = safeHttpsUrl(url);
    if (!safe) return null;
    var children = [];
    if (iconName) {
      var ic = svgIcon(iconName);
      if (ic) children.push(ic);
    }
    children.push(document.createTextNode(label));
    return el.apply(null, ['a', { 'class': className, href: safe, target: '_blank', rel: 'noopener noreferrer' }].concat(children));
  }

  function buildDataCentersLink(className, iconName) {
    var link = externalAnchor(DATA_CENTERS_URL, className, '数据中心 ↗', iconName || null);
    if (!link) return null;
    link.title = DATA_CENTERS_TITLE;
    link.addEventListener('click', function (ev) { ev.stopPropagation(); });
    return link;
  }

  function mountDataCentersMetaLink() {
    if (!dom.productViewToggle || !dom.productViewToggle.parentNode) return;
    if ($id('data-centers-link')) return;
    var link = buildDataCentersLink('btn btn-ghost btn-sm dc-link dc-link-meta', 'pin');
    if (!link) return;
    link.id = 'data-centers-link';
    link.setAttribute('data-focus-key', 'data-centers-meta');
    dom.productViewToggle.parentNode.insertBefore(link, dom.productViewToggle);
  }

  function mountIcons() {
    $all('[data-icon]').forEach(function (holder) {
      if (holder.querySelector('svg')) return;
      var name = holder.getAttribute('data-icon');
      var ic = svgIcon(name);
      if (ic) holder.appendChild(ic);
    });
  }

  /* ------------------------------------------------------------------------
   * State
   * ---------------------------------------------------------------------- */

  function cloneGeneralSettings(src) {
    var s = src || {};
    return {
      site_name: typeof s.site_name === 'string' ? s.site_name : DEFAULT_GENERAL_SETTINGS.site_name,
      site_tag: typeof s.site_tag === 'string' ? s.site_tag : DEFAULT_GENERAL_SETTINGS.site_tag,
      icon_mode: s.icon_mode === 'upload' ? 'upload' : 'preset',
      icon_preset: presetIdValid(s.icon_preset) ? s.icon_preset : DEFAULT_GENERAL_SETTINGS.icon_preset,
      icon_data_url: typeof s.icon_data_url === 'string' ? s.icon_data_url : '',
      repo_url: typeof s.repo_url === 'string' ? s.repo_url : DEFAULT_GENERAL_SETTINGS.repo_url,
      default_page_size: PAGE_SIZE_OPTIONS.indexOf(s.default_page_size) !== -1 ? s.default_page_size : DEFAULT_GENERAL_SETTINGS.default_page_size,
      default_product_view: s.default_product_view === 'card' ? 'card' : 'list'
    };
  }

  function readStoredProductView() {
    try {
      var v = window.localStorage.getItem(PRODUCT_VIEW_STORAGE_KEY);
      if (v === 'list' || v === 'card') return v;
    } catch (e) { /* storage unavailable */ }
    return '';
  }

  function writeStoredProductView(v) {
    try {
      if (v === 'list' || v === 'card') window.localStorage.setItem(PRODUCT_VIEW_STORAGE_KEY, v);
    } catch (e) { /* storage unavailable — keep in-memory override */ }
  }

  function makeListMeta(size) {
    return { total: 0, page: 1, pageSize: size, totalPages: 1, capped: false, loaded: false };
  }

  function makeInitialPagers() {
    return {
      products: { page: 1, pageSize: null },
      proxies: { page: 1, pageSize: null },
      events: { page: 1, pageSize: null },
      notifications: { page: 1, pageSize: null },
      logs: { page: 1, pageSize: null }
    };
  }

  var state = {
    data: null,
    etag: null,
    clockOffset: 0,
    lastSyncAt: null,
    connected: true,
    disconnectMessage: '',
    hasLoadedOnce: false,
    appStarted: false,
    appVersion: '',
    view: 'products',
    settingsTab: 'general',
    historySubtab: 'events',
    filters: { q: '', stock: 'all', location: '', cycle: '', sort: 'default', watched: false },
    filterOptionSig: '',
    eventFilterOptionSig: '',
    productViewOverride: readStoredProductView(),
    pagers: makeInitialPagers(),
    general: {
      loaded: false,
      loading: false,
      error: '',
      settings: cloneGeneralSettings(DEFAULT_GENERAL_SETTINGS),
      draft: cloneGeneralSettings(DEFAULT_GENERAL_SETTINGS),
      dirty: false,
      saving: false,
      loadSeq: 0,
      saveSeq: 0,
      loadRequested: false,
      uploadError: '',
      lastSavedAt: 0
    },
    expanded: {},
    detailEvents: {},
    detailNodes: {},
    rowSigs: {},
    rowNodes: {},
    lastListKey: '',
    selectedIds: new Set(),
    selectAnchorId: null,
    selectPageSig: '',
    currentPageItems: [],
    batchSubmitting: false,
    batchModal: { open: false, sync: null, busy: false },
    watchMutationEpoch: 0,
    watchOverrides: {},
    polling: false,
    pollTimer: null,
    pollFailures: 0,
    refreshTimers: [],
    refreshing: false,
    refreshCooldownUntil: 0,
    refreshCooldownTotal: 0,
    refreshPollToken: 0,
    refreshPollTimer: null,
    refreshRunId: null,
    resuming: false,
    sourceSaving: false,
    sourceFormDirty: false,
    events: {
      items: [],
      kind: '',
      location: '',
      q: '',
      locked: null,
      loading: false,
      error: '',
      seq: 0,
      meta: makeListMeta(20),
      pending: null,
      lastFetchAt: 0
    },
    notifications: {
      items: [],
      status: '',
      loading: false,
      error: '',
      seq: 0,
      meta: makeListMeta(20),
      pending: null,
      lastFetchAt: 0
    },
    historyLoaded: { events: false, notifications: false },
    smtp: null,
    smtpDirty: false,
    smtpLoading: false,
    smtpError: '',
    smtpSaving: false,
    smtpTesting: false,
    smtpResult: null,
    smtpPasswordSet: false,
    smtpTestCooldownUntil: 0,
    smtpTestStartedAt: 0,
    smtpTestTemplate: 'test',
    logsSeenErrorId: readStoredLogsSeenErrorId(),
    logsMaxErrorId: 0,
    logsMaxAnyId: 0,
    templates: {
      loaded: false,
      loading: false,
      error: '',
      loadSeq: 0,
      saveSeq: 0,
      saving: false,
      snapshot: null,
      defaults: null,
      variables: null,
      html_allowlist: null,
      drafts: null,
      kind: 'stock',
      warnings: { stock: [], alert: [], recovery: [], test: [] },
      warningsStale: { stock: false, alert: false, recovery: false, test: false },
      fieldError: null,
      lastField: null,
      rulesOpen: false,
      varsOpen: false,
      allowlistOpen: false,
      preview: {
        open: false,
        kind: 'stock',
        scenario: 'restocked',
        format: 'html',
        width: 'desktop',
        loading: false,
        error: '',
        result: null,
        seq: 0,
        template: null,
        refs: null,
        triggerEl: null
      }
    },
    modal: { open: false, triggerEl: null, dirtyCheck: null, onClose: null },
    confirm: { open: false, triggerEl: null, onCancel: null },
    pendingViewOpts: null,
    proxies: {
      items: [],
      policy: { smtp_use_proxy: false },
      activeCount: 0,
      loading: false,
      loaded: false,
      error: '',
      seq: 0,
      testing: {},
      policySaving: false,
      batchPending: false,
      batchStartedAt: 0,
      batchIds: {},
      batchCooldownUntil: 0,
      batchCooldownTotal: 0
    },
    proxyModal: { open: false, editingId: null, triggerEl: null, testing: false },
    logs: {
      items: [],
      loading: false,
      headLoading: false,
      silentLoading: false,
      error: '',
      module: '',
      level: '',
      q: '',
      corr: null,
      corrPrevQ: '',
      autoRefresh: true,
      seq: 0,
      expanded: {},
      expandedJSON: {},
      pending: null,
      pendingMeta: null,
      pendingNewCount: 0,
      lastFetchAt: 0,
      lastHeadAt: 0,
      loadedOnce: false,
      meta: makeListMeta(20)
    },
    lastToast: { msg: '', at: 0 }
  };

  var dom = {};

  function cacheDom() {
    dom.sourceTitle = $id('source-title');
    dom.sourceTitleFallback = $id('source-title-fallback');
    dom.sourceLink = $id('source-link');
    dom.brandName = document.querySelector('.brand-name');
    dom.brandTag = document.querySelector('.brand-tag');
    dom.brandMark = document.querySelector('.brand-mark');
    dom.faviconLink = document.querySelector('link[rel="icon"]');
    dom.footerBrandName = $id('footer-brand-name');
    dom.footerVersion = $id('footer-version');
    dom.footerVersionSep = $id('footer-version-sep');
    dom.repoLink = $id('repo-link');
    dom.footerRepoLink = $id('footer-repo-link');
    dom.footerRepoSep = $id('footer-repo-sep');
    dom.healthPill = $id('status-beacon');
    dom.healthText = $id('health-text');
    dom.beaconSep = $id('beacon-sep');
    dom.countdown = $id('countdown');
    dom.btnRefresh = $id('btn-refresh');
    dom.refreshIco = $id('refresh-ico');
    dom.refreshLabel = $id('refresh-label');
    dom.refreshLabelShort = $id('refresh-label-short');
    dom.cooldownRing = $id('cooldown-ring');
    dom.btnResume = $id('btn-resume');
    dom.navDotProducts = $id('nav-dot-products');
    dom.navDotLogs = $id('nav-dot-logs');
    dom.navPillLogs = document.querySelector('.nav-pill[data-view="logs"]');
    dom.banners = $id('banners');
    dom.kpiGrid = $id('kpi-grid');
    dom.filterQ = $id('filter-q');
    dom.btnClearQ = $id('btn-clear-q');
    dom.statusPills = $id('status-pills');
    dom.filterLoc = $id('filter-loc');
    dom.filterCycle = $id('filter-cycle');
    dom.filterSort = $id('filter-sort');
    dom.btnWatchedToggle = $id('btn-watched-toggle');
    dom.btnClearFilters = $id('btn-clear-filters');
    dom.activeFilterCount = $id('active-filter-count');
    dom.resultCount = $id('result-count');
    dom.syncNote = $id('sync-note');
    dom.productViewToggle = $id('product-view-toggle');
    dom.productHead = document.querySelector('#view-products .product-head');
    dom.productList = $id('product-list');
    dom.productEmpty = $id('product-empty');
    dom.pagerProducts = $id('pager-products');
    dom.viewProducts = $id('view-products');
    dom.viewHistory = $id('view-history');
    dom.viewLogs = $id('view-logs');
    dom.viewSettings = $id('view-settings');
    dom.historyEventsFilters = $id('history-events-filters');
    dom.eventLocation = $id('event-location');
    dom.eventQ = $id('event-q');
    dom.eventProductList = $id('event-product-list');
    dom.btnClearEventQ = $id('btn-clear-event-q');
    dom.eventLockedBadge = $id('event-locked-badge');
    dom.eventLockedText = $id('event-locked-text');
    dom.btnUnlockEventProduct = $id('btn-unlock-event-product');
    dom.btnEventsClear = $id('btn-events-clear');
    dom.eventKind = $id('event-kind');
    dom.eventList = $id('event-list');
    dom.eventsCappedNote = $id('events-capped-note');
    dom.eventsNewBar = $id('events-new-bar');
    dom.btnEventsNew = $id('btn-events-new');
    dom.pagerEvents = $id('pager-events');
    dom.notifStatus = $id('notif-status');
    dom.notifList = $id('notif-list');
    dom.notificationsCappedNote = $id('notifications-capped-note');
    dom.notifNewBar = $id('notif-new-bar');
    dom.btnNotifNew = $id('btn-notif-new');
    dom.pagerNotifications = $id('pager-notifications');
    dom.subtabEvents = $id('subtab-events');
    dom.subtabNotifications = $id('subtab-notifications');
    dom.btnHistoryReload = $id('btn-history-reload');
    dom.logModule = $id('log-module');
    dom.logLevelPills = $id('log-level-pills');
    dom.logQ = $id('log-q');
    dom.btnClearLogQ = $id('btn-clear-log-q');
    dom.logsAutoRefresh = $id('logs-autorefresh');
    dom.logsAutoDot = $id('logs-auto-dot');
    dom.btnLogsMarkRead = $id('btn-logs-mark-read');
    dom.btnLogsRefresh = $id('btn-logs-refresh');
    dom.logList = $id('log-list');
    dom.logsCappedNote = $id('logs-capped-note');
    dom.pagerLogs = $id('pager-logs');
    dom.logsSummary = $id('logs-summary');
    dom.logCorrBar = $id('log-corr-bar');
    dom.logsNewBar = $id('logs-new-bar');
    dom.btnLogsNew = $id('btn-logs-new');
    dom.sourceHealthInline = $id('source-health-inline');
    dom.sourceSettingsBody = $id('source-settings-body');
    dom.smtpStatusTag = $id('smtp-status-tag');
    dom.smtpSettingsBody = $id('smtp-settings-body');
    dom.emailTemplates = $id('email-templates');
    dom.btnProxyAdd = $id('btn-proxy-add');
    dom.btnProxyTestAll = $id('btn-proxy-test-all');
    dom.proxyPolicyBar = $id('proxy-policy-bar');
    dom.proxyList = $id('proxy-list');
    dom.pagerProxies = $id('pager-proxies');
    dom.generalStatusTag = $id('general-status-tag');
    dom.generalLoadError = $id('general-load-error');
    dom.generalForm = $id('general-form');
    dom.generalSiteName = $id('general-site-name');
    dom.generalSiteNameCount = $id('general-site-name-count');
    dom.generalSiteNameError = $id('general-site-name-error');
    dom.generalSiteTag = $id('general-site-tag');
    dom.generalSiteTagCount = $id('general-site-tag-count');
    dom.generalSiteTagError = $id('general-site-tag-error');
    dom.generalPreviewMark = $id('general-preview-mark');
    dom.generalPreviewName = $id('general-preview-name');
    dom.generalPreviewTag = $id('general-preview-tag');
    dom.generalIconModePreset = $id('general-icon-mode-preset');
    dom.generalIconModeUpload = $id('general-icon-mode-upload');
    dom.generalPresetGrid = $id('general-preset-grid');
    dom.generalUploadZone = $id('general-upload-zone');
    dom.generalUploadPreview = $id('general-upload-preview');
    dom.generalIconFile = $id('general-icon-file');
    dom.generalIconChoose = $id('general-icon-choose');
    dom.generalIconReplace = $id('general-icon-replace');
    dom.generalIconRemove = $id('general-icon-remove');
    dom.generalIconError = $id('general-icon-error');
    dom.generalRepoUrl = $id('general-repo-url');
    dom.generalRepoUrlError = $id('general-repo-url-error');
    dom.generalDefaultPageSize = $id('general-default-page-size');
    dom.generalDefaultProductView = $id('general-default-product-view');
    dom.generalFormError = $id('general-form-error');
    dom.generalSaveNote = $id('general-save-note');
    dom.btnGeneralSave = $id('btn-general-save');
    dom.batchBar = $id('batch-bar');
    dom.filterMetaRight = document.querySelector('#view-products .filter-meta-right');
    dom.modalRoot = $id('modal-root');
    dom.toastContainer = $id('toast-container');
  }

  /* ------------------------------------------------------------------------
   * Time & formatting helpers
   * ---------------------------------------------------------------------- */

  var shanghaiFormatter = null;

  function getShanghaiFormatter() {
    if (shanghaiFormatter === null) {
      try {
        shanghaiFormatter = new Intl.DateTimeFormat('en-GB', {
          timeZone: TZ,
          year: 'numeric',
          month: '2-digit',
          day: '2-digit',
          hour: '2-digit',
          minute: '2-digit',
          second: '2-digit',
          hourCycle: 'h23'
        });
      } catch (e) {
        shanghaiFormatter = false;
      }
    }
    return shanghaiFormatter || null;
  }

  function parseTs(value) {
    if (value === null || value === undefined || value === '') return null;
    if (typeof value === 'number') return isFinite(value) ? value : null;
    var t = Date.parse(value);
    return isFinite(t) ? t : null;
  }

  function pad2(n) {
    return n < 10 ? '0' + n : String(n);
  }

  function pad3(n) {
    if (n < 10) return '00' + n;
    if (n < 100) return '0' + n;
    return String(n);
  }

  function shanghaiParts(ms) {
    var fmt = getShanghaiFormatter();
    if (fmt) {
      var parts = fmt.formatToParts(new Date(ms));
      var map = {};
      for (var i = 0; i < parts.length; i++) map[parts[i].type] = parts[i].value;
      return map;
    }
    var u = new Date(ms + 8 * 3600 * 1000);
    return {
      year: String(u.getUTCFullYear()),
      month: pad2(u.getUTCMonth() + 1),
      day: pad2(u.getUTCDate()),
      hour: pad2(u.getUTCHours()),
      minute: pad2(u.getUTCMinutes()),
      second: pad2(u.getUTCSeconds())
    };
  }

  function formatShanghai(value) {
    var ms = parseTs(value);
    if (ms === null) return '—';
    var p = shanghaiParts(ms);
    return p.year + '-' + p.month + '-' + p.day + ' ' + p.hour + ':' + p.minute + ':' + p.second;
  }

  function formatShanghaiMs(value) {
    var ms = parseTs(value);
    if (ms === null) return '—';
    var p = shanghaiParts(ms);
    var millis = new Date(ms).getUTCMilliseconds();
    return p.year + '-' + p.month + '-' + p.day + ' ' + p.hour + ':' + p.minute + ':' + p.second + '.' + pad3(millis);
  }

  function formatShanghaiShort(value) {
    var full = formatShanghai(value);
    if (full === '—') return '—';
    return full.slice(5, 16);
  }

  function formatShanghaiClockMs(value) {
    var full = formatShanghaiMs(value);
    if (full === '—') return '—';
    return full.slice(11);
  }

  function formatShanghaiMMDDTime(value) {
    var full = formatShanghai(value);
    if (full === '—') return '—';
    return full.slice(5);
  }

  function serverNow() {
    return Date.now() + state.clockOffset;
  }

  function formatRelative(value) {
    var ms = parseTs(value);
    if (ms === null) return '';
    var diff = serverNow() - ms;
    if (diff < 0) {
      var abs = Math.floor(-diff / 1000);
      if (abs < 60) return abs + ' 秒后';
      if (abs < 3600) return Math.floor(abs / 60) + ' 分钟后';
      return Math.floor(abs / 3600) + ' 小时后';
    }
    if (diff < 45000) return '刚刚';
    var sec = Math.floor(diff / 1000);
    if (sec < 3600) return Math.floor(sec / 60) + ' 分钟前';
    if (sec < 86400) return Math.floor(sec / 3600) + ' 小时前';
    if (sec < 86400 * 30) return Math.floor(sec / 86400) + ' 天前';
    return Math.floor(sec / (86400 * 30)) + ' 个月前';
  }

  function formatDuration(totalSec) {
    var s = Math.max(0, Math.floor(totalSec));
    var h = Math.floor(s / 3600);
    var m = Math.floor((s % 3600) / 60);
    var r = s % 60;
    if (h > 0) return h + ':' + pad2(m) + ':' + pad2(r);
    return pad2(m) + ':' + pad2(r);
  }

  function formatCountdown(totalSec) {
    var s = Math.max(0, Math.ceil(totalSec));
    if (s < 60) return s + 's';
    var m = Math.floor(s / 60);
    var r = s % 60;
    if (m < 60) return m + 'm ' + pad2(r) + 's';
    return Math.floor(m / 60) + 'h ' + pad2(m % 60) + 'm';
  }

  function formatRam(mb) {
    if (mb === null || mb === undefined || !isFinite(mb)) return '';
    if (mb >= 1024) {
      var gb = mb / 1024;
      return (Math.round(gb * 10) / 10) + 'GB';
    }
    return mb + 'MB';
  }

  function formatPriceMinor(minor) {
    if (minor === null || minor === undefined || !isFinite(minor)) return '';
    return '$' + (minor / 100).toFixed(2);
  }

  function cycleLabel(p) {
    if (!p) return '—';
    var c = String(p.cycle || '').toLowerCase();
    if (CYCLE_LABELS[c]) return CYCLE_LABELS[c];
    if (p.cycle_raw) return String(p.cycle_raw);
    if (p.cycle) return String(p.cycle);
    return '—';
  }

  function priceCycleText(p) {
    if (!p) return '—';
    var cur = p.currency ? String(p.currency).toUpperCase() : 'USD';
    var cyc = cycleLabel(p);
    if (cyc === '—') return cur;
    return cur + ' / ' + cyc;
  }

  function parseRetryAt(value) {
    var ms = parseTs(value);
    return ms === null ? '' : formatShanghai(ms);
  }

  /* ------------------------------------------------------------------------
   * Toasts
   * ---------------------------------------------------------------------- */

  function toast(message, type, opts) {
    if (!dom.toastContainer) return;
    var kind = type || 'info';
    var now = Date.now();
    var text = String(message);
    if (state.lastToast.msg === text && now - state.lastToast.at < 1200) return;
    state.lastToast = { msg: text, at: now };

    var iconName = kind === 'success' ? 'check' : kind === 'error' ? 'xcircle' : kind === 'warning' ? 'alert' : 'info';
    var iconWrap = el('span', { 'class': 'toast-icon', 'aria-hidden': 'true' });
    var ic = svgIcon(iconName);
    if (ic) iconWrap.appendChild(ic);

    var node = el('div', { 'class': 'toast toast-' + kind, role: kind === 'error' ? 'alert' : 'status' });
    var dismissed = false;
    function dismiss() {
      if (dismissed) return;
      dismissed = true;
      node.classList.add('is-leaving');
      setTimeout(function () {
        if (node.parentNode) node.parentNode.removeChild(node);
      }, 200);
    }
    var closeBtn = el('button', {
      type: 'button',
      'class': 'toast-close',
      'aria-label': '关闭提示',
      text: '×',
      onclick: dismiss
    });
    node.appendChild(iconWrap);
    node.appendChild(el('span', { 'class': 'toast-msg', text: text }));
    if (opts && opts.action && typeof opts.action.onClick === 'function') {
      var actionBtn = el('button', {
        type: 'button',
        'class': 'toast-action',
        text: opts.action.label || '查看',
        onclick: function () {
          try { opts.action.onClick(); } catch (e) { /* ignore */ }
          dismiss();
        }
      });
      node.appendChild(actionBtn);
    }
    node.appendChild(closeBtn);
    dom.toastContainer.appendChild(node);

    var duration = (opts && opts.duration) || (kind === 'error' ? 6500 : kind === 'warning' ? 5500 : 4200);
    if (opts && opts.action) duration = Math.max(duration, 8000);
    setTimeout(dismiss, duration);
  }

  /* ------------------------------------------------------------------------
   * API helper
   * ---------------------------------------------------------------------- */

  function api(path, options) {
    var opts = options || {};
    var headers = { 'Accept': 'application/json' };
    if (opts.headers) {
      for (var hk in opts.headers) {
        if (Object.prototype.hasOwnProperty.call(opts.headers, hk)) headers[hk] = opts.headers[hk];
      }
    }
    var init = {
      method: opts.method || 'GET',
      credentials: 'same' + '-origin',
      headers: headers,
      cache: 'no-store'
    };
    if (opts.body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(opts.body);
    }
    var timeoutMs = opts.timeoutMs || FETCH_TIMEOUT_MS;
    var timeoutId = null;
    if (typeof AbortController !== 'undefined') {
      var controller = new AbortController();
      init.signal = controller.signal;
      timeoutId = setTimeout(function () {
        try { controller.abort(); } catch (e) { /* ignore */ }
      }, timeoutMs);
    }
    function clearTimer() {
      if (timeoutId) {
        clearTimeout(timeoutId);
        timeoutId = null;
      }
    }
    return fetch(path, init).then(function (res) {
      clearTimer();
      var ct = res.headers.get('content-type') || '';
      var parseBody = ct.indexOf('application/json') !== -1
        ? res.json().catch(function () { return null; })
        : Promise.resolve(null);
      return parseBody.then(function (body) {
        if (!res.ok) {
          var msg = (body && (body.error || body.message)) || ('请求失败（HTTP ' + res.status + '）');
          var err = new Error(msg);
          err.status = res.status;
          err.body = body;
          err.headers = res.headers;
          throw err;
        }
        return { status: res.status, body: body, headers: res.headers };
      });
    }, function (e) {
      clearTimer();
      var netErr = new Error((e && e.name === 'AbortError') ? '请求超时，请稍后重试' : '网络请求失败，请确认服务正在运行');
      netErr.network = true;
      netErr.aborted = !!(e && e.name === 'AbortError');
      throw netErr;
    });
  }

  /* ------------------------------------------------------------------------
   * Confirm overlay & modal infrastructure
   * ---------------------------------------------------------------------- */

  function openConfirm(opts) {
    if (state.confirm.open) return;
    var o = opts || {};
    state.confirm.open = true;
    state.confirm.triggerEl = document.activeElement;
    state.confirm.onCancel = o.onCancel || null;
    var overlay = el('div', { 'class': 'confirm-overlay', role: 'presentation' });
    var dialog = el('div', {
      'class': 'confirm-dialog',
      role: 'alertdialog',
      'aria-modal': 'true',
      'aria-label': o.title || '确认操作'
    });
    dialog.appendChild(el('div', { 'class': 'confirm-title', text: o.title || '确认操作' }));
    dialog.appendChild(el('div', { 'class': 'confirm-msg', text: o.message || '' }));
    var cancelBtn = el('button', { type: 'button', 'class': 'btn btn-secondary', text: o.cancelLabel || '取消' });
    var confirmBtn = el('button', {
      type: 'button',
      'class': 'btn ' + (o.danger ? 'btn-danger-solid' : 'btn-ink'),
      text: o.confirmLabel || '确认'
    });
    function closeConfirm(confirmed) {
      if (!state.confirm.open) return;
      state.confirm.open = false;
      if (overlay.parentNode) overlay.parentNode.removeChild(overlay);
      var trig = state.confirm.triggerEl;
      state.confirm.triggerEl = null;
      state.confirm.onCancel = null;
      if (!confirmed && typeof o.onCancel === 'function') o.onCancel();
      if (trig && trig.isConnected && typeof trig.focus === 'function' && !state.modal.open) {
        try { trig.focus(); } catch (e) { /* ignore */ }
      }
    }
    cancelBtn.addEventListener('click', function () { closeConfirm(false); });
    confirmBtn.addEventListener('click', function () {
      closeConfirm(true);
      if (typeof o.onConfirm === 'function') o.onConfirm();
    });
    overlay.addEventListener('click', function (ev) {
      if (ev.target === overlay) closeConfirm(false);
    });
    overlay._closeConfirm = closeConfirm;
    dialog.appendChild(el('div', { 'class': 'confirm-actions' }, cancelBtn, confirmBtn));
    overlay.appendChild(dialog);
    document.body.appendChild(overlay);
    try { (o.focusConfirm ? confirmBtn : cancelBtn).focus(); } catch (e) { /* ignore */ }
  }

  function closeTopConfirm() {
    var overlays = $all('.confirm-overlay');
    if (!overlays.length) return false;
    var top = overlays[overlays.length - 1];
    if (typeof top._closeConfirm === 'function') top._closeConfirm(false);
    return true;
  }

  function openModal(buildFn, opts) {
    var root = dom.modalRoot;
    if (!root) return;
    state.modal.open = true;
    state.modal.triggerEl = (opts && opts.triggerEl) || document.activeElement;
    state.modal.dirtyCheck = (opts && opts.dirtyCheck) || null;
    state.modal.onClose = (opts && opts.onClose) || null;
    root.replaceChildren();
    var dialog = el('div', {
      'class': 'modal-dialog' + ((opts && opts.narrow) ? ' is-narrow' : '') + ((opts && opts.proxyModal) ? ' is-proxy-modal' : '') + ((opts && opts.previewModal) ? ' is-preview-modal' : ''),
      role: 'dialog',
      'aria-modal': 'true',
      'aria-label': (opts && opts.label) || '对话框'
    });
    root.appendChild(dialog);
    root.hidden = false;
    buildFn(dialog);
    var focusSel = (opts && opts.focusSelector) || 'input:not([disabled]):not([type="hidden"]), select:not([disabled]), button:not([disabled])';
    var first = dialog.querySelector(focusSel);
    if (first && typeof first.focus === 'function') {
      try { first.focus(); } catch (e) { /* ignore */ }
    }
  }

  function closeModal(force) {
    var root = dom.modalRoot;
    if (!root || !state.modal.open) return;
    if (!force && state.batchModal.open && state.batchModal.busy) return;
    if (!force && typeof state.modal.dirtyCheck === 'function' && state.modal.dirtyCheck()) {
      openConfirm({
        title: '放弃未保存的修改？',
        message: '当前弹窗中有尚未保存的内容，关闭后将丢失这些修改。',
        confirmLabel: '放弃并关闭',
        cancelLabel: '继续编辑',
        danger: true,
        onConfirm: function () { closeModal(true); }
      });
      return;
    }
    var trigger = state.modal.triggerEl;
    var onClose = state.modal.onClose;
    state.modal.open = false;
    state.modal.triggerEl = null;
    state.modal.dirtyCheck = null;
    state.modal.onClose = null;
    state.proxyModal.open = false;
    state.proxyModal.editingId = null;
    state.proxyModal.testing = false;
    state.batchModal.open = false;
    state.batchModal.sync = null;
    state.batchModal.busy = false;
    root.hidden = true;
    root.replaceChildren();
    if (typeof onClose === 'function') {
      try { onClose(); } catch (e) { /* ignore */ }
    }
    if (trigger && trigger.isConnected && typeof trigger.focus === 'function') {
      try { trigger.focus(); } catch (e) { /* ignore */ }
    }
  }

  /* ------------------------------------------------------------------------
   * Derived data helpers
   * ---------------------------------------------------------------------- */

  function productLocationKey(p) {
    if (!p) return '';
    if (p.location_key) return String(p.location_key);
    var disp = p.location_display || '';
    return String(disp).replace(/^location:\s*/i, '').trim().toLowerCase();
  }

  function isPaused(src) {
    return !!(src && (src.health === 'paused' || src.paused_reason));
  }

  function effectiveHealth(src) {
    if (!src) return 'unknown';
    if (!src.enabled) return 'disabled';
    var h = src.health;
    if (h === 'paused' || src.paused_reason) return 'paused';
    if (h === 'disabled') return 'disabled';
    if (h === 'backing_off') return 'backing_off';
    if (h === 'stale') return 'stale';
    if (src.stale) return 'stale';
    if (h === 'healthy') return 'healthy';
    return 'unknown';
  }

  function computeStats(data) {
    var products = (data && Array.isArray(data.products)) ? data.products : [];
    var s = (data && data.stats) || {};
    function countState(st) {
      var n = 0;
      for (var i = 0; i < products.length; i++) {
        if (products[i] && products[i].stock_state === st) n++;
      }
      return n;
    }
    var watched = 0;
    var watchedInStock = 0;
    var watchedOther = 0;
    for (var j = 0; j < products.length; j++) {
      var p = products[j];
      var w = p && p.watch;
      if (w && w.enabled) {
        watched++;
        if (p.stock_state === 'in_stock') watchedInStock++;
        else watchedOther++;
      }
    }
    return {
      total: typeof s.total === 'number' ? s.total : products.length,
      in_stock: typeof s.in_stock === 'number' ? s.in_stock : countState('in_stock'),
      out_of_stock: typeof s.out_of_stock === 'number' ? s.out_of_stock : countState('out_of_stock'),
      unmetered: typeof s.unmetered === 'number' ? s.unmetered : countState('unmetered'),
      unknown: typeof s.unknown === 'number' ? s.unknown : countState('unknown'),
      watched: watched,
      watchedInStock: watchedInStock,
      watchedOther: watchedOther
    };
  }

  function findProduct(productId) {
    var products = (state.data && state.data.products) || [];
    for (var i = 0; i < products.length; i++) {
      if (products[i] && products[i].id === productId) return products[i];
    }
    return null;
  }

  function getFeatureValue(p, re) {
    var feats = (p && Array.isArray(p.features)) ? p.features : [];
    for (var i = 0; i < feats.length; i++) {
      var f = feats[i];
      if (f && typeof f.label === 'string' && re.test(f.label)) {
        return (f.value === null || f.value === undefined) ? '' : String(f.value);
      }
    }
    return '';
  }

  function flagEmoji(code) {
    if (typeof code !== 'string') return '';
    if (!/^[A-Z]{2}$/.test(code)) return '';
    try {
      return String.fromCodePoint.apply(null, Array.from(code, function (c) {
        return 0x1F1E6 + c.charCodeAt(0) - 65;
      }));
    } catch (e) {
      return '';
    }
  }

  /* ------------------------------------------------------------------------
   * Polling & data fetching (ETag / 304 aware, visibility aware, backoff)
   * ---------------------------------------------------------------------- */

  function fetchProducts() {
    if (state.polling) return Promise.resolve();
    state.polling = true;
    var startedEpoch = state.watchMutationEpoch;
    var headers = { 'Accept': 'application/json' };
    if (state.etag) headers['If-None-Match'] = state.etag;

    var fetchOpts = {
      method: 'GET',
      credentials: 'same' + '-origin',
      headers: headers,
      cache: 'no-store'
    };
    var timeoutId = null;
    if (typeof AbortController !== 'undefined') {
      var controller = new AbortController();
      fetchOpts.signal = controller.signal;
      timeoutId = setTimeout(function () {
        try { controller.abort(); } catch (e) { /* ignore */ }
      }, FETCH_TIMEOUT_MS);
    }

    function clearTimer() {
      if (timeoutId) {
        clearTimeout(timeoutId);
        timeoutId = null;
      }
    }

    return fetch('/api/v1/products', fetchOpts).then(function (res) {
      clearTimer();
      if (res.status === 304) {
        state.pollFailures = 0;
        markConnected();
        state.lastSyncAt = Date.now();
        updateSyncNote();
        return null;
      }
      if (!res.ok) {
        if (res.status === 401) {
          handleDisconnect('需要登录认证（HTTP 401），请刷新页面重新登录。');
          state.pollFailures++;
        } else {
          handleDisconnect('后端服务返回异常状态（HTTP ' + res.status + '）。');
          state.pollFailures++;
        }
        return null;
      }
      var etag = res.headers.get('ETag');
      return res.json().then(function (data) {
        state.pollFailures = 0;
        state.etag = etag || null;
        if (data && typeof data === 'object') {
          if (startedEpoch !== state.watchMutationEpoch) {
            data = mergeWatchOverridesIntoSnapshot(data);
          } else {
            state.watchOverrides = {};
          }
        }
        applyData(data);
      }, function () {
        state.pollFailures++;
        handleDisconnect('后端服务返回了无法解析的数据。');
      });
    }, function () {
      clearTimer();
      state.pollFailures++;
      handleDisconnect('无法连接到后端服务。');
    }).then(function () {
      state.polling = false;
    }, function () {
      state.polling = false;
    });
  }

  function markConnected() {
    var wasDisconnected = !state.connected && state.hasLoadedOnce;
    state.connected = true;
    state.disconnectMessage = '';
    if (wasDisconnected) {
      toast('已恢复与后端服务的连接', 'success');
      renderBanners();
      updateSyncNote();
    }
  }

  function handleDisconnect(msg) {
    var wasConnected = state.connected;
    state.connected = false;
    state.disconnectMessage = msg || '';
    renderBanners();
    updateSyncNote();
    if (!state.hasLoadedOnce) {
      renderProducts();
      renderHeader();
    } else if (wasConnected) {
      toast('与后端服务连接中断，已保留当前数据并自动重试', 'warning');
    }
  }

  function applyData(data) {
    if (!data || typeof data !== 'object') return;
    state.data = data;
    if (Object.prototype.hasOwnProperty.call(data, 'latest_error_log_id')) {
      recordKnownErrorId(data.latest_error_log_id);
    }
    var st = parseTs(data.server_time);
    state.clockOffset = st !== null ? st - Date.now() : 0;
    state.lastSyncAt = Date.now();
    state.hasLoadedOnce = true;
    state.connected = true;
    state.disconnectMessage = '';
    if (Array.isArray(data.products)) pruneSelectedIds(data.products);
    pruneDetailCache();
    renderAll();
    if (state.batchModal.open && typeof state.batchModal.sync === 'function') {
      try { state.batchModal.sync(); } catch (e) { /* ignore */ }
    }
  }

  function mergeWatchOverridesIntoSnapshot(data) {
    if (!data || !Array.isArray(data.products)) return data;
    for (var i = 0; i < data.products.length; i++) {
      var p = data.products[i];
      if (!p) continue;
      var ov = state.watchOverrides[Number(p.id)];
      if (ov) p.watch = Object.assign({}, ov);
    }
    return data;
  }

  function pruneSelectedIds(products) {
    if (!Array.isArray(products)) return false;
    var live = {};
    for (var i = 0; i < products.length; i++) {
      var p = products[i];
      if (p && p.id !== null && p.id !== undefined) live[Number(p.id)] = true;
    }
    var removed = [];
    state.selectedIds.forEach(function (id) {
      if (!live[Number(id)]) removed.push(id);
    });
    for (var j = 0; j < removed.length; j++) state.selectedIds.delete(removed[j]);
    if (state.selectAnchorId !== null && !live[Number(state.selectAnchorId)]) state.selectAnchorId = null;
    return removed.length > 0;
  }

  function recordWatchOverrides(map) {
    if (!map) return;
    var keys = Object.keys(map);
    if (!keys.length) return;
    state.watchMutationEpoch += 1;
    for (var i = 0; i < keys.length; i++) {
      state.watchOverrides[keys[i]] = Object.assign({}, map[keys[i]]);
    }
  }

  function pruneDetailCache() {
    var products = (state.data && state.data.products) || [];
    var live = {};
    var liveIds = {};
    for (var i = 0; i < products.length; i++) {
      live[products[i].id + ':' + products[i].revision] = true;
      liveIds[String(products[i].id)] = true;
    }
    for (var key in state.detailEvents) {
      if (Object.prototype.hasOwnProperty.call(state.detailEvents, key) && !live[key]) {
        delete state.detailEvents[key];
      }
    }
    for (var id in state.detailNodes) {
      if (Object.prototype.hasOwnProperty.call(state.detailNodes, id) && !liveIds[id]) {
        var dn = state.detailNodes[id];
        if (dn && dn.parentNode) dn.parentNode.removeChild(dn);
        delete state.detailNodes[id];
        delete state.expanded[id];
      }
    }
  }

  function currentPollDelay() {
    if (!state.connected && state.pollFailures > 0) {
      var base = REFRESH_MS * Math.pow(2, Math.min(state.pollFailures - 1, 3));
      return Math.min(30000, base);
    }
    return REFRESH_MS;
  }

  function schedulePoll(delay) {
    stopPolling();
    if (document.visibilityState !== 'visible') return;
    state.pollTimer = setTimeout(function pollTick() {
      state.pollTimer = null;
      if (document.visibilityState !== 'visible') return;
      var p = fetchProducts();
      Promise.resolve(p).then(function () {
        if (document.visibilityState === 'visible') schedulePoll(currentPollDelay());
      });
    }, typeof delay === 'number' ? delay : REFRESH_MS);
  }

  function startPolling() {
    schedulePoll(REFRESH_MS);
  }

  function stopPolling() {
    if (state.pollTimer) {
      clearTimeout(state.pollTimer);
      state.pollTimer = null;
    }
  }

  function clearRefreshTimers() {
    for (var i = 0; i < state.refreshTimers.length; i++) {
      clearTimeout(state.refreshTimers[i]);
    }
    state.refreshTimers = [];
  }

  function scheduleFollowUpPolls() {
    clearRefreshTimers();
    var delays = [1500, 4200];
    for (var i = 0; i < delays.length; i++) {
      (function (ms) {
        var t = setTimeout(function () {
          if (document.visibilityState === 'visible') fetchProducts();
        }, ms);
        state.refreshTimers.push(t);
      })(delays[i]);
    }
  }

  function renderAll() {
    renderHeader();
    renderBanners();
    renderKpis();
    syncFilterOptions();
    populateEventFilterOptions();
    renderStatusPills();
    renderToolbarState();
    renderProducts();
    updateSyncNote();
    updateCountdown();
    updateNavDots();
    renderSourceSettingsIfNeeded();
  }

  /* ------------------------------------------------------------------------
   * M7 — Shared pagination helpers
   * ---------------------------------------------------------------------- */

  function runeCount(str) {
    if (typeof str !== 'string') return 0;
    return Array.from(str).length;
  }

  function trimRunes(str, max) {
    var arr = Array.from(String(str === null || str === undefined ? '' : str));
    if (arr.length <= max) return arr.join('');
    return arr.slice(0, max).join('');
  }

  function effectivePageSize(key) {
    var pg = state.pagers[key];
    if (pg && typeof pg.pageSize === 'number' && PAGE_SIZE_OPTIONS.indexOf(pg.pageSize) !== -1) return pg.pageSize;
    var d = currentGeneralSettings().default_page_size;
    return PAGE_SIZE_OPTIONS.indexOf(d) !== -1 ? d : 20;
  }

  function pageSizeLabel(size) {
    return size === 0 ? '全部' : String(size);
  }

  function pagerMetaClient(total, page, pageSize) {
    var totalPages = pageSize === 0 ? 1 : Math.max(1, Math.ceil(total / pageSize));
    var p = Math.min(Math.max(1, page || 1), totalPages);
    var start = 0;
    var end = 0;
    if (total > 0) {
      if (pageSize === 0) {
        start = 1;
        end = total;
      } else {
        start = (p - 1) * pageSize + 1;
        end = Math.min(total, p * pageSize);
      }
    }
    return { total: total, page: p, pageSize: pageSize, totalPages: totalPages, start: start, end: end, capped: false };
  }

  function parseServerMeta(body, items, fallbackSize) {
    var list = Array.isArray(items) ? items : [];
    var total = (body && typeof body.total === 'number' && isFinite(body.total)) ? body.total : list.length;
    var page = (body && typeof body.page === 'number' && isFinite(body.page) && body.page >= 1) ? Math.floor(body.page) : 1;
    var pageSize = (body && typeof body.page_size === 'number' && isFinite(body.page_size)) ? body.page_size : fallbackSize;
    var totalPages = (body && typeof body.total_pages === 'number' && isFinite(body.total_pages) && body.total_pages >= 1)
      ? Math.floor(body.total_pages)
      : Math.max(1, pageSize === 0 ? 1 : Math.ceil(Math.max(0, total) / pageSize));
    return {
      total: Math.max(0, total),
      page: page,
      pageSize: pageSize,
      totalPages: totalPages,
      capped: !!(body && body.capped === true),
      loaded: true
    };
  }

  function buildServerPagerMeta(key, meta, itemCount) {
    var pg = state.pagers[key];
    var size = effectivePageSize(key);
    var total = meta.loaded ? meta.total : itemCount;
    var totalPages = meta.loaded ? Math.max(1, meta.totalPages) : 1;
    var page = Math.min(Math.max(1, pg.page || 1), totalPages);
    var start = 0;
    var end = 0;
    if (total > 0 && itemCount > 0) {
      if (size === 0) {
        start = 1;
        end = itemCount;
      } else {
        start = (page - 1) * size + 1;
        end = start + itemCount - 1;
      }
    }
    return { total: total, page: page, pageSize: size, totalPages: totalPages, start: start, end: end, capped: !!meta.capped };
  }

  function buildPageSequence(current, totalPages) {
    var total = Math.max(1, totalPages);
    var cur = Math.min(Math.max(1, current), total);
    if (total <= 7) {
      var all = [];
      for (var i = 1; i <= total; i++) all.push(i);
      return all;
    }
    var wanted = {};
    wanted[1] = true;
    wanted[total] = true;
    wanted[cur] = true;
    if (cur - 1 >= 1) wanted[cur - 1] = true;
    if (cur + 1 <= total) wanted[cur + 1] = true;
    if (cur <= 3) { wanted[2] = true; wanted[3] = true; }
    if (cur >= total - 2) { wanted[total - 1] = true; wanted[total - 2] = true; }
    var nums = Object.keys(wanted).map(Number).filter(function (n) { return n >= 1 && n <= total; }).sort(function (a, b) { return a - b; });
    var out = [];
    for (var j = 0; j < nums.length; j++) {
      if (j > 0 && nums[j] - nums[j - 1] > 1) out.push('…');
      out.push(nums[j]);
    }
    return out;
  }

  function renderPager(host, key, meta, opts) {
    if (!host) return;
    var o = opts || {};
    if (o.hidden) {
      host.hidden = true;
      host.replaceChildren();
      return;
    }
    var prevFocusKey = null;
    var active = document.activeElement;
    if (active && host.contains(active) && typeof active.getAttribute === 'function') {
      prevFocusKey = active.getAttribute('data-focus-key');
    }
    host.hidden = false;
    var page = meta.page || 1;
    var totalPages = Math.max(1, meta.totalPages || 1);
    var total = meta.total || 0;
    var start = meta.start || 0;
    var end = meta.end || 0;
    var pageSize = meta.pageSize;

    var pager = el('div', { 'class': 'pager', role: 'navigation', 'aria-label': o.ariaLabel || '分页' });
    pager.appendChild(el('div', { 'class': 'pager-summary', text: '共 ' + total + ' 条 · 第 ' + start + '–' + end + ' 条' }));
    var controls = el('div', { 'class': 'pager-controls' });

    var select = el('select', {
      'class': 'select pager-size-select',
      'aria-label': (o.ariaLabel || '列表') + '每页条数',
      'data-focus-key': 'pager-size-' + key
    });
    PAGE_SIZE_OPTIONS.forEach(function (opt) {
      var op = el('option', { value: String(opt), text: pageSizeLabel(opt) });
      if (opt === pageSize) op.selected = true;
      select.appendChild(op);
    });
    select.value = String(pageSize);
    select.addEventListener('change', function () {
      var nextSize = Number(select.value);
      if (PAGE_SIZE_OPTIONS.indexOf(nextSize) === -1) return;
      if (typeof o.onPageSize === 'function') o.onPageSize(nextSize);
    });
    controls.appendChild(el('label', { 'class': 'pager-size' },
      el('span', { 'class': 'pager-size-label', text: '每页' }),
      select
    ));

    var nav = el('div', { 'class': 'pager-nav' });
    var prevBtn = el('button', {
      type: 'button',
      'class': 'pager-btn pager-prev',
      'aria-label': '上一页',
      title: '上一页',
      text: '‹',
      disabled: page <= 1 || !!o.disabled,
      'data-focus-key': 'pager-prev-' + key
    });
    prevBtn.addEventListener('click', function () {
      if (page > 1 && typeof o.onPage === 'function') o.onPage(page - 1);
    });
    nav.appendChild(prevBtn);

    var pagesWrap = el('span', { 'class': 'pager-pages' });
    buildPageSequence(page, totalPages).forEach(function (item) {
      if (item === '…') {
        pagesWrap.appendChild(el('span', { 'class': 'pager-ellipsis', 'aria-hidden': 'true', text: '…' }));
        return;
      }
      var isCur = item === page;
      var b = el('button', {
        type: 'button',
        'class': 'pager-btn pager-page' + (isCur ? ' is-current' : ''),
        text: String(item),
        'aria-label': '第 ' + item + ' 页',
        'aria-current': isCur ? 'page' : null,
        disabled: !!o.disabled,
        'data-focus-key': 'pager-page-' + key + '-' + item
      });
      if (!isCur) {
        b.addEventListener('click', function () {
          if (typeof o.onPage === 'function') o.onPage(item);
        });
      }
      pagesWrap.appendChild(b);
    });
    nav.appendChild(pagesWrap);

    nav.appendChild(el('span', { 'class': 'pager-mobile-label', text: '第 ' + page + '/' + totalPages + ' 页' }));

    var nextBtn = el('button', {
      type: 'button',
      'class': 'pager-btn pager-next',
      'aria-label': '下一页',
      title: '下一页',
      text: '›',
      disabled: page >= totalPages || !!o.disabled,
      'data-focus-key': 'pager-next-' + key
    });
    nextBtn.addEventListener('click', function () {
      if (page < totalPages && typeof o.onPage === 'function') o.onPage(page + 1);
    });
    nav.appendChild(nextBtn);

    controls.appendChild(nav);
    pager.appendChild(controls);
    host.replaceChildren(pager);

    if (prevFocusKey) {
      var target = host.querySelector('[data-focus-key="' + String(prevFocusKey).replace(/"/g, '\\"') + '"]');
      if (target && typeof target.focus === 'function' && !target.disabled) {
        try { target.focus(); } catch (e) { /* ignore */ }
      }
    }
  }

  function handleListPageChange(key, page) {
    var pg = state.pagers[key];
    if (!pg) return;
    var target = Math.max(1, Math.floor(page || 1));
    if (pg.page === target) return;
    pg.page = target;
    if (key === 'products') {
      renderProducts();
    } else if (key === 'proxies') {
      renderProxies();
    } else if (key === 'events') {
      loadEvents({});
    } else if (key === 'notifications') {
      loadNotifications({});
    } else if (key === 'logs') {
      loadLogs({});
    }
  }

  function handleListPageSizeChange(key, size) {
    if (PAGE_SIZE_OPTIONS.indexOf(size) === -1) return;
    var pg = state.pagers[key];
    pg.pageSize = size;
    pg.page = 1;
    if (key === 'products') {
      renderProducts();
    } else if (key === 'proxies') {
      renderProxies();
    } else if (key === 'events') {
      loadEvents({ clear: true });
    } else if (key === 'notifications') {
      loadNotifications({ clear: true });
    } else if (key === 'logs') {
      loadLogs({ clear: true });
    }
  }

  function updateCappedNote(node, meta) {
    if (!node) return;
    if (meta && meta.capped) {
      node.hidden = false;
      node.textContent = '当前共 ' + meta.total + ' 条记录，单次最多展示最新 1,000 条，如需查看更早记录请配合筛选';
    } else {
      node.hidden = true;
      node.textContent = '';
    }
  }

  function reloadListForKey(key) {
    if (key === 'products') {
      if (state.data) renderProducts();
    } else if (key === 'proxies') {
      if (state.proxies.loaded) renderProxies();
    } else if (key === 'events') {
      if (state.historyLoaded.events) loadEvents({ clear: true });
    } else if (key === 'notifications') {
      if (state.historyLoaded.notifications) loadNotifications({ clear: true });
    } else if (key === 'logs') {
      if (state.logs.loadedOnce) loadLogs({ clear: true });
    }
  }

  /* ------------------------------------------------------------------------
   * M7 — General settings, brand identity & open-source entry
   * ---------------------------------------------------------------------- */

  function currentGeneralSettings() {
    return (state.general && state.general.settings) || DEFAULT_GENERAL_SETTINGS;
  }

  function effectiveProductView() {
    if (state.productViewOverride === 'list' || state.productViewOverride === 'card') return state.productViewOverride;
    return currentGeneralSettings().default_product_view === 'card' ? 'card' : 'list';
  }

  function resolveEffectiveIcon(settings) {
    var s = settings || currentGeneralSettings();
    var preset = presetIdValid(s.icon_preset) ? s.icon_preset : 'shield_pulse';
    if (s.icon_mode === 'upload' && validateIconDataUrl(s.icon_data_url)) {
      return { kind: 'upload', dataUrl: s.icon_data_url, preset: preset };
    }
    return { kind: 'preset', preset: preset, dataUrl: presetFaviconDataUrl(preset) };
  }

  function renderIconInto(container, icon, opts) {
    if (!container) return;
    var o = opts || {};
    container.replaceChildren();
    if (icon.kind === 'upload') {
      var img = el('img', { 'class': o.imgClass || 'brand-mark-img', src: icon.dataUrl, alt: '', draggable: 'false' });
      img.addEventListener('error', function () {
        var fb = { kind: 'preset', preset: icon.preset, dataUrl: presetFaviconDataUrl(icon.preset) };
        renderIconInto(container, fb, opts);
        if (typeof o.onFallback === 'function') o.onFallback(fb);
      });
      container.appendChild(img);
      container.classList.add('has-img');
    } else {
      container.classList.remove('has-img');
      container.appendChild(buildPresetGlyph(icon.preset));
    }
  }

  function applyDocumentTitle() {
    var name = currentGeneralSettings().site_name || DEFAULT_GENERAL_SETTINGS.site_name;
    document.title = name + ' 库存监控';
  }

  function normalizeAppVersion(raw) {
    if (typeof raw !== 'string') return '';
    var v = raw.trim();
    if (v === '' || v.length > 64) return '';
    if (/[\u0000-\u001f\u007f]/.test(v)) return '';
    return v;
  }

  function renderFooterVersion() {
    var v = state.appVersion || '';
    var has = v !== '';
    if (dom.footerVersion) {
      dom.footerVersion.textContent = v;
      dom.footerVersion.hidden = !has;
    }
    if (dom.footerVersionSep) dom.footerVersionSep.hidden = !has;
  }

  function applyAppVersion(raw) {
    state.appVersion = normalizeAppVersion(raw);
    renderFooterVersion();
  }

  function updateRepoLinks(repoUrl) {
    var safe = safeHttpsUrl(repoUrl);
    if (dom.repoLink) {
      if (safe) {
        dom.repoLink.href = safe;
        dom.repoLink.hidden = false;
      } else {
        dom.repoLink.removeAttribute('href');
        dom.repoLink.hidden = true;
      }
    }
    if (dom.footerRepoLink) {
      if (safe) {
        dom.footerRepoLink.href = safe;
        dom.footerRepoLink.hidden = false;
      } else {
        dom.footerRepoLink.removeAttribute('href');
        dom.footerRepoLink.hidden = true;
      }
    }
    if (dom.footerRepoSep) dom.footerRepoSep.hidden = !safe;
  }

  function applyBrandIdentity(settings) {
    var s = settings || currentGeneralSettings();
    var name = s.site_name || DEFAULT_GENERAL_SETTINGS.site_name;
    var tag = typeof s.site_tag === 'string' ? s.site_tag : '';
    if (dom.brandName) {
      dom.brandName.textContent = name;
      dom.brandName.title = name;
    }
    if (dom.brandTag) {
      dom.brandTag.textContent = tag;
      dom.brandTag.hidden = tag === '';
    }
    var icon = resolveEffectiveIcon(s);
    if (dom.brandMark) {
      renderIconInto(dom.brandMark, icon, {
        imgClass: 'brand-mark-img',
        onFallback: function (fb) {
          if (dom.faviconLink) dom.faviconLink.href = fb.dataUrl;
        }
      });
    }
    if (dom.faviconLink) dom.faviconLink.href = icon.dataUrl;
    applyDocumentTitle();
    if (dom.footerBrandName) {
      dom.footerBrandName.textContent = name + ' 库存监控 · 数据每 5 秒自动刷新（页面隐藏时暂停）';
    }
    updateRepoLinks(s.repo_url);
  }

  function applyGeneralSettings(rawSettings, opts) {
    var o = opts || {};
    var prev = currentGeneralSettings();
    var prevSize = prev.default_page_size;
    var prevView = prev.default_product_view;
    var next = cloneGeneralSettings(rawSettings);
    state.general.settings = next;
    applyBrandIdentity(next);
    if (!o.initial) {
      if (prevSize !== next.default_page_size) {
        for (var i = 0; i < LIST_KEYS.length; i++) {
          var key = LIST_KEYS[i];
          if (state.pagers[key].pageSize === null) {
            state.pagers[key].page = 1;
            reloadListForKey(key);
          }
        }
      }
      if (prevView !== next.default_product_view && state.productViewOverride !== 'list' && state.productViewOverride !== 'card') {
        renderProducts();
      }
    }
    if (state.view === 'settings' && state.settingsTab === 'general' && !state.general.dirty) {
      fillGeneralForm(next);
    }
  }

  function updateGeneralStatus() {
    var gen = state.general;
    if (dom.generalStatusTag) {
      var cls = 'badge ';
      var text = '加载中…';
      if (gen.saving) { cls += 'badge-muted'; text = '保存中…'; }
      else if (gen.loading && !gen.loaded) { cls += 'badge-muted'; text = '加载中…'; }
      else if (gen.error && !gen.loaded) { cls += 'badge-danger'; text = '读取失败'; }
      else if (gen.dirty) { cls += 'badge-warn'; text = '有未保存修改'; }
      else if (gen.loaded) { cls += 'badge-watched'; text = '已生效'; }
      dom.generalStatusTag.className = cls;
      dom.generalStatusTag.textContent = text;
    }
    if (dom.generalSaveNote) {
      if (gen.saving) dom.generalSaveNote.textContent = '正在保存…';
      else if (gen.lastSavedAt && !gen.dirty) dom.generalSaveNote.textContent = '通用设置已保存';
      else if (gen.dirty) dom.generalSaveNote.textContent = '有未保存的修改';
      else dom.generalSaveNote.textContent = '';
    }
    if (dom.btnGeneralSave) {
      dom.btnGeneralSave.disabled = !!gen.saving;
      dom.btnGeneralSave.textContent = gen.saving ? '保存中…' : '保存设置';
    }
  }

  function renderGeneralLoadError() {
    if (!dom.generalLoadError) return;
    var gen = state.general;
    dom.generalLoadError.replaceChildren();
    if (gen.error && !gen.loaded) {
      dom.generalLoadError.hidden = false;
      var icWrap = el('span', { 'class': 'banner-icon', 'aria-hidden': 'true' });
      var ic = svgIcon('alert');
      if (ic) icWrap.appendChild(ic);
      dom.generalLoadError.appendChild(icWrap);
      dom.generalLoadError.appendChild(el('span', { text: '未能读取通用设置：' + gen.error + '。当前使用内置默认值，可重试加载。' }));
      dom.generalLoadError.appendChild(el('button', {
        type: 'button',
        'class': 'btn btn-secondary btn-sm',
        text: '重试',
        onclick: retryGeneralLoad
      }));
    } else {
      dom.generalLoadError.hidden = true;
    }
  }

  function retryGeneralLoad() {
    return loadGeneralSettings({ force: true });
  }

  function loadGeneralSettings(opts) {
    var gen = state.general;
    var o = opts || {};
    if (gen.loading && !o.force) return Promise.resolve();
    var seq = ++gen.loadSeq;
    var saveAtStart = gen.saveSeq;
    gen.loading = true;
    gen.error = '';
    gen.loadRequested = true;
    updateGeneralStatus();
    renderGeneralLoadError();
    return api('/api/v1/settings/general').then(function (res) {
      if (seq !== gen.loadSeq || gen.saveSeq !== saveAtStart) return;
      var body = res.body || {};
      applyAppVersion(body.app_version);
      var settings = cloneGeneralSettings(body.settings || body);
      var wasStarted = state.appStarted;
      gen.loaded = true;
      gen.loading = false;
      gen.error = '';
      state.general.settings = cloneGeneralSettings(DEFAULT_GENERAL_SETTINGS);
      applyGeneralSettings(settings, { initial: !wasStarted });
      if (!gen.dirty) {
        gen.draft = cloneGeneralSettings(settings);
        fillGeneralForm(settings);
      }
      updateGeneralStatus();
      renderGeneralLoadError();
      renderBanners();
    }, function (err) {
      if (seq !== gen.loadSeq || gen.saveSeq !== saveAtStart) return;
      gen.loading = false;
      gen.error = (err && err.message) || '加载通用设置失败';
      if (!gen.loaded) {
        applyGeneralSettings(DEFAULT_GENERAL_SETTINGS, { initial: !state.appStarted });
        if (!gen.dirty) {
          gen.draft = cloneGeneralSettings(DEFAULT_GENERAL_SETTINGS);
          fillGeneralForm(DEFAULT_GENERAL_SETTINGS);
        }
      }
      updateGeneralStatus();
      renderGeneralLoadError();
      renderBanners();
    });
  }

  function clearFieldError(errEl) {
    if (!errEl) return;
    errEl.textContent = '';
    errEl.hidden = true;
  }

  function clearGeneralErrors() {
    clearFieldError(dom.generalSiteNameError);
    clearFieldError(dom.generalSiteTagError);
    clearFieldError(dom.generalRepoUrlError);
    clearFieldError(dom.generalIconError);
    if (dom.generalFormError) {
      dom.generalFormError.textContent = '';
      dom.generalFormError.hidden = true;
    }
    [dom.generalSiteName, dom.generalSiteTag, dom.generalRepoUrl].forEach(function (input) {
      if (input) input.classList.remove('is-invalid');
    });
  }

  function showGeneralErrors(errors) {
    clearGeneralErrors();
    var firstFocus = null;
    var extraMsgs = [];
    (errors || []).forEach(function (er) {
      if (er.errEl) {
        er.errEl.textContent = er.msg;
        er.errEl.hidden = false;
      } else {
        extraMsgs.push(er.msg);
      }
      if (er.el && er.el.classList) er.el.classList.add('is-invalid');
      if (!firstFocus && er.el) firstFocus = er.el;
    });
    if (extraMsgs.length && dom.generalFormError) {
      dom.generalFormError.textContent = extraMsgs.join('；');
      dom.generalFormError.hidden = false;
      if (!firstFocus) firstFocus = dom.generalFormError;
    }
    if (firstFocus && typeof firstFocus.focus === 'function') {
      try { firstFocus.focus(); } catch (e) { /* ignore */ }
    }
  }

  function markGeneralDirty() {
    var gen = state.general;
    if (!gen.dirty) {
      gen.dirty = true;
      updateGeneralStatus();
    }
  }

  function updateGeneralCounters() {
    if (dom.generalSiteName) {
      var n = runeCount(dom.generalSiteName.value);
      if (dom.generalSiteNameCount) {
        dom.generalSiteNameCount.textContent = n + ' / 40';
        dom.generalSiteNameCount.classList.toggle('is-over', n > 40);
      }
    }
    if (dom.generalSiteTag) {
      var t = runeCount(dom.generalSiteTag.value);
      if (dom.generalSiteTagCount) {
        dom.generalSiteTagCount.textContent = t + ' / 16';
        dom.generalSiteTagCount.classList.toggle('is-over', t > 16);
      }
    }
  }

  function draftIconDescriptor() {
    var d = state.general.draft;
    var preset = presetIdValid(d.icon_preset) ? d.icon_preset : 'shield_pulse';
    if (d.icon_mode === 'upload' && validateIconDataUrl(d.icon_data_url)) {
      return { kind: 'upload', dataUrl: d.icon_data_url, preset: preset };
    }
    return { kind: 'preset', preset: preset, dataUrl: presetFaviconDataUrl(preset) };
  }

  function updateGeneralPreview() {
    if (!dom.generalPreviewName) return;
    var name = dom.generalSiteName ? dom.generalSiteName.value : '';
    var tag = dom.generalSiteTag ? dom.generalSiteTag.value : '';
    dom.generalPreviewName.textContent = name.trim() !== '' ? name : '网站名称';
    if (dom.generalPreviewTag) {
      dom.generalPreviewTag.textContent = tag;
      dom.generalPreviewTag.hidden = tag.trim() === '';
    }
    if (dom.generalPreviewMark) {
      renderIconInto(dom.generalPreviewMark, draftIconDescriptor(), { imgClass: 'brand-preview-img' });
    }
  }

  function syncGeneralIconControls() {
    var d = state.general.draft;
    var isUpload = d.icon_mode === 'upload';
    if (dom.generalIconModePreset) {
      dom.generalIconModePreset.classList.toggle('is-active', !isUpload);
      dom.generalIconModePreset.setAttribute('aria-pressed', !isUpload ? 'true' : 'false');
    }
    if (dom.generalIconModeUpload) {
      dom.generalIconModeUpload.classList.toggle('is-active', isUpload);
      dom.generalIconModeUpload.setAttribute('aria-pressed', isUpload ? 'true' : 'false');
    }
    if (dom.generalPresetGrid) dom.generalPresetGrid.hidden = isUpload;
    if (dom.generalUploadZone) dom.generalUploadZone.hidden = !isUpload;

    if (dom.generalPresetGrid) {
      var preset = presetIdValid(d.icon_preset) ? d.icon_preset : 'shield_pulse';
      $all('.icon-preset-item', dom.generalPresetGrid).forEach(function (item) {
        var on = item.getAttribute('data-preset') === preset;
        item.classList.toggle('is-active', on);
        var radio = item.querySelector('input[type="radio"]');
        if (radio) radio.checked = on;
      });
    }

    var hasUpload = validateIconDataUrl(d.icon_data_url);
    if (dom.generalUploadPreview) {
      dom.generalUploadPreview.replaceChildren();
      if (hasUpload) {
        dom.generalUploadPreview.classList.add('has-img');
        var img = el('img', { src: d.icon_data_url, alt: '', draggable: 'false' });
        img.addEventListener('error', function () {
          dom.generalUploadPreview.classList.remove('has-img');
          dom.generalUploadPreview.replaceChildren(el('span', { 'class': 'icon-upload-empty', text: '无法预览' }));
        });
        dom.generalUploadPreview.appendChild(img);
      } else {
        dom.generalUploadPreview.classList.remove('has-img');
        dom.generalUploadPreview.appendChild(el('span', { 'class': 'icon-upload-empty', text: '未选择图片' }));
      }
    }
    if (dom.generalIconChoose) dom.generalIconChoose.hidden = hasUpload;
    if (dom.generalIconReplace) dom.generalIconReplace.hidden = !hasUpload;
    if (dom.generalIconRemove) dom.generalIconRemove.hidden = !hasUpload;

    if (state.general.uploadError) {
      if (dom.generalIconError) {
        dom.generalIconError.textContent = state.general.uploadError;
        dom.generalIconError.hidden = false;
      }
    } else {
      clearFieldError(dom.generalIconError);
    }
  }

  function fillGeneralForm(settings) {
    var s = cloneGeneralSettings(settings);
    var gen = state.general;
    gen.draft = cloneGeneralSettings(s);
    gen.dirty = false;
    gen.uploadError = '';
    if (dom.generalSiteName) dom.generalSiteName.value = s.site_name;
    if (dom.generalSiteTag) dom.generalSiteTag.value = s.site_tag;
    if (dom.generalRepoUrl) dom.generalRepoUrl.value = s.repo_url;
    if (dom.generalDefaultPageSize) dom.generalDefaultPageSize.value = String(s.default_page_size);
    if (dom.generalDefaultProductView) dom.generalDefaultProductView.value = s.default_product_view;
    clearGeneralErrors();
    syncGeneralIconControls();
    updateGeneralCounters();
    updateGeneralPreview();
    updateGeneralStatus();
  }

  function buildGeneralPresets() {
    if (!dom.generalPresetGrid) return;
    dom.generalPresetGrid.replaceChildren();
    ICON_PRESETS.forEach(function (p) {
      var input = el('input', {
        type: 'radio',
        name: 'general-icon-preset',
        value: p.id,
        'class': 'icon-preset-radio',
        'aria-label': p.label
      });
      input.checked = state.general.draft.icon_preset === p.id;
      input.addEventListener('change', function () {
        if (!input.checked) return;
        state.general.draft.icon_preset = p.id;
        markGeneralDirty();
        syncGeneralIconControls();
        updateGeneralPreview();
      });
      var box = el('span', { 'class': 'icon-preset-box', 'aria-hidden': 'true' });
      box.appendChild(buildPresetGlyph(p.id));
      dom.generalPresetGrid.appendChild(el('label', {
        'class': 'icon-preset-item' + (state.general.draft.icon_preset === p.id ? ' is-active' : ''),
        dataset: { preset: p.id }
      }, input, box, el('span', { 'class': 'icon-preset-name', text: p.label })));
    });
  }

  function setGeneralIconMode(mode) {
    var next = mode === 'upload' ? 'upload' : 'preset';
    if (state.general.draft.icon_mode === next) return;
    state.general.draft.icon_mode = next;
    state.general.uploadError = '';
    markGeneralDirty();
    syncGeneralIconControls();
    updateGeneralPreview();
  }

  function showGeneralIconError(msg) {
    state.general.uploadError = msg;
    if (dom.generalIconError) {
      dom.generalIconError.textContent = msg;
      dom.generalIconError.hidden = false;
    }
  }

  function handleGeneralIconFile(file) {
    if (!file) return;
    var gen = state.general;
    gen.uploadError = '';
    clearFieldError(dom.generalIconError);
    var name = String(file.name || '');
    var type = String(file.type || '').toLowerCase();
    if (type === 'image/svg+xml' || /\.svg$/i.test(name)) {
      showGeneralIconError('不支持 SVG 图标，请上传 PNG / JPEG / WebP / ICO 图片。');
      return;
    }
    var kind = UPLOAD_MIME_TO_KIND[type] || '';
    if (!kind && /\.ico$/i.test(name)) kind = 'ico';
    if (!kind && /\.png$/i.test(name)) kind = 'png';
    if (!kind && /\.(jpe?g)$/i.test(name)) kind = 'jpeg';
    if (!kind && /\.webp$/i.test(name)) kind = 'webp';
    if (!kind) {
      showGeneralIconError('仅支持 PNG / JPEG / WebP / ICO 图片格式。');
      return;
    }
    if (file.size > ICON_MAX_BYTES) {
      showGeneralIconError('图片超过 64 KiB 上限，请压缩后重试。');
      return;
    }
    var reader = new FileReader();
    reader.onerror = function () {
      showGeneralIconError('读取图片失败，请重试。');
    };
    reader.onload = function () {
      var dataUrl = String(reader.result || '');
      var m = /^data:image\/(png|jpeg|webp|x-icon|vnd\.microsoft\.icon);base64,([A-Za-z0-9+/=]+)$/.exec(dataUrl);
      if (!m) {
        showGeneralIconError('图片数据格式无效，请重新选择。');
        return;
      }
      var normalized = 'data:' + UPLOAD_KIND_TO_MIME[kind] + ';base64,' + m[2];
      if (!validateIconDataUrl(normalized)) {
        showGeneralIconError('图片内容与格式不匹配或已损坏，请重新选择。');
        return;
      }
      gen.draft.icon_mode = 'upload';
      gen.draft.icon_data_url = normalized;
      gen.uploadError = '';
      markGeneralDirty();
      syncGeneralIconControls();
      updateGeneralPreview();
    };
    reader.readAsDataURL(file);
  }

  function removeGeneralUpload() {
    var gen = state.general;
    gen.draft.icon_data_url = '';
    gen.draft.icon_mode = 'preset';
    gen.uploadError = '';
    if (dom.generalIconFile) dom.generalIconFile.value = '';
    clearFieldError(dom.generalIconError);
    markGeneralDirty();
    syncGeneralIconControls();
    updateGeneralPreview();
  }

  function validateGeneralDraft() {
    var errors = [];
    var nameRaw = dom.generalSiteName ? dom.generalSiteName.value : '';
    var name = nameRaw.trim();
    if (/[\u0000-\u001f\u007f]/.test(nameRaw)) {
      errors.push({ field: 'site_name', el: dom.generalSiteName, errEl: dom.generalSiteNameError, msg: '网站名称不能包含控制字符。' });
    } else if (runeCount(name) < 1 || runeCount(name) > 40) {
      errors.push({ field: 'site_name', el: dom.generalSiteName, errEl: dom.generalSiteNameError, msg: '网站名称需为 1–40 个字符（当前 ' + runeCount(name) + ' 个）。' });
    }
    var tagRaw = dom.generalSiteTag ? dom.generalSiteTag.value : '';
    var tag = tagRaw.trim();
    if (/[\u0000-\u001f\u007f]/.test(tagRaw)) {
      errors.push({ field: 'site_tag', el: dom.generalSiteTag, errEl: dom.generalSiteTagError, msg: '角标不能包含控制字符。' });
    } else if (runeCount(tag) > 16) {
      errors.push({ field: 'site_tag', el: dom.generalSiteTag, errEl: dom.generalSiteTagError, msg: '角标最多 16 个字符（当前 ' + runeCount(tag) + ' 个）。' });
    }
    var repoRaw = dom.generalRepoUrl ? dom.generalRepoUrl.value : '';
    var repo = repoRaw.trim();
    if (repo !== '') {
      if (/[\u0000-\u001f\u007f\s]/.test(repoRaw)) {
        errors.push({ field: 'repo_url', el: dom.generalRepoUrl, errEl: dom.generalRepoUrlError, msg: '开源仓库地址不能包含空白或控制字符。' });
      } else if (runeCount(repo) > 256) {
        errors.push({ field: 'repo_url', el: dom.generalRepoUrl, errEl: dom.generalRepoUrlError, msg: '开源仓库地址最长 256 个字符。' });
      } else if (!safeHttpsUrl(repo)) {
        errors.push({ field: 'repo_url', el: dom.generalRepoUrl, errEl: dom.generalRepoUrlError, msg: '请输入有效的 HTTPS 地址（不支持账号密码）。' });
      }
    }
    var d = state.general.draft;
    var iconMode = d.icon_mode === 'upload' ? 'upload' : 'preset';
    var iconPreset = presetIdValid(d.icon_preset) ? d.icon_preset : 'shield_pulse';
    var iconDataUrl = d.icon_data_url || '';
    if (iconMode === 'upload' && iconDataUrl !== '' && !validateIconDataUrl(iconDataUrl)) {
      errors.push({ field: 'icon', el: dom.generalIconChoose, errEl: dom.generalIconError, msg: '图标图片无效，请重新上传。' });
    }
    if (iconMode === 'preset') iconDataUrl = '';
    var pageSize = Number(dom.generalDefaultPageSize ? dom.generalDefaultPageSize.value : 20);
    if (PAGE_SIZE_OPTIONS.indexOf(pageSize) === -1) {
      errors.push({ field: 'default_page_size', el: dom.generalDefaultPageSize, errEl: null, msg: '默认每页条数无效。' });
    }
    var view = dom.generalDefaultProductView ? dom.generalDefaultProductView.value : 'list';
    if (view !== 'list' && view !== 'card') {
      errors.push({ field: 'default_product_view', el: dom.generalDefaultProductView, errEl: null, msg: '默认看板视图无效。' });
    }
    return {
      ok: errors.length === 0,
      errors: errors,
      payload: {
        site_name: name,
        site_tag: tag,
        icon_mode: iconMode,
        icon_preset: iconPreset,
        icon_data_url: iconDataUrl,
        repo_url: repo,
        default_page_size: pageSize,
        default_product_view: view
      }
    };
  }

  function mapServerErrorToField(msg) {
    var m = String(msg || '');
    var lower = m.toLowerCase();
    if (lower.indexOf('site_name') !== -1 || m.indexOf('网站名称') !== -1) return { field: 'site_name', el: dom.generalSiteName, errEl: dom.generalSiteNameError, msg: m };
    if (lower.indexOf('site_tag') !== -1 || m.indexOf('角标') !== -1) return { field: 'site_tag', el: dom.generalSiteTag, errEl: dom.generalSiteTagError, msg: m };
    if (lower.indexOf('icon') !== -1 || m.indexOf('图标') !== -1) return { field: 'icon', el: dom.generalIconChoose, errEl: dom.generalIconError, msg: m };
    if (lower.indexOf('repo_url') !== -1 || lower.indexOf('repo') !== -1 || m.indexOf('仓库') !== -1) return { field: 'repo_url', el: dom.generalRepoUrl, errEl: dom.generalRepoUrlError, msg: m };
    if (lower.indexOf('default_page_size') !== -1 || m.indexOf('每页') !== -1) return { field: 'default_page_size', el: dom.generalDefaultPageSize, errEl: null, msg: m };
    if (lower.indexOf('default_product_view') !== -1 || m.indexOf('视图') !== -1) return { field: 'default_product_view', el: dom.generalDefaultProductView, errEl: null, msg: m };
    return null;
  }

  function submitGeneralForm(ev) {
    if (ev) ev.preventDefault();
    var gen = state.general;
    if (gen.saving) return;
    var v = validateGeneralDraft();
    if (!v.ok) {
      showGeneralErrors(v.errors);
      return;
    }
    clearGeneralErrors();
    gen.saving = true;
    gen.saveSeq++;
    updateGeneralStatus();
    api('/api/v1/settings/general', { method: 'PUT', body: v.payload }).then(function (res) {
      var body = res.body || {};
      applyAppVersion(body.app_version);
      var saved = cloneGeneralSettings(body.settings || v.payload);
      gen.saving = false;
      gen.loaded = true;
      gen.error = '';
      gen.dirty = false;
      gen.lastSavedAt = Date.now();
      state.general.draft = cloneGeneralSettings(saved);
      applyGeneralSettings(saved);
      fillGeneralForm(saved);
      updateGeneralStatus();
      renderGeneralLoadError();
      renderBanners();
      toast('通用设置已保存', 'success');
    }, function (err) {
      gen.saving = false;
      var msg = (err && err.message) || '保存失败';
      var fieldErr = mapServerErrorToField(msg);
      if (fieldErr) {
        showGeneralErrors([fieldErr]);
      } else if (dom.generalFormError) {
        dom.generalFormError.textContent = '保存失败：' + msg;
        dom.generalFormError.hidden = false;
        try { dom.generalFormError.focus(); } catch (e) { /* ignore */ }
      }
      updateGeneralStatus();
      toast('保存通用设置失败：' + msg, 'error');
    });
  }

  /* ------------------------------------------------------------------------
   * M7 — Product list/card view toggle
   * ---------------------------------------------------------------------- */

  function renderProductViewToggle() {
    if (!dom.productViewToggle) return;
    var view = effectiveProductView();
    $all('button[data-product-view]', dom.productViewToggle).forEach(function (btn) {
      var active = btn.getAttribute('data-product-view') === view;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
  }

  function setProductView(view) {
    if (view !== 'list' && view !== 'card') return;
    state.productViewOverride = view;
    writeStoredProductView(view);
    renderProductViewToggle();
    renderProducts();
  }

  /* ------------------------------------------------------------------------
   * Header, countdown, refresh button, nav dots
   * ---------------------------------------------------------------------- */

  function setHealthPill(health, label) {
    var h = HEALTH_LABELS[health] ? health : 'unknown';
    if (dom.healthPill) dom.healthPill.className = 'status-beacon health-' + h;
    if (dom.healthText) dom.healthText.textContent = label || HEALTH_LABELS[h] || '未知';
  }

  function refreshCooldownRemaining() {
    if (!state.refreshCooldownUntil) return 0;
    var remain = Math.ceil((state.refreshCooldownUntil - serverNow()) / 1000);
    if (remain <= 0) {
      state.refreshCooldownUntil = 0;
      state.refreshCooldownTotal = 0;
      return 0;
    }
    return remain;
  }

  function refreshButtonLabel() {
    if (state.refreshing) return '检查中…';
    var cd = refreshCooldownRemaining();
    if (cd > 0) return '冷却 ' + cd + 's';
    return '立即检查';
  }

  function buildCooldownRing(remain, total) {
    var ring = dom.cooldownRing;
    if (!ring) return;
    ring.replaceChildren();
    if (remain <= 0) {
      ring.hidden = true;
      return;
    }
    ring.hidden = false;
    var ns = SVG_NS;
    var svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', '0 0 14 14');
    svg.setAttribute('aria-hidden', 'true');
    var c = 2 * Math.PI * 5;
    var frac = total > 0 ? Math.max(0, Math.min(1, remain / total)) : 1;
    var track = document.createElementNS(ns, 'circle');
    track.setAttribute('cx', '7');
    track.setAttribute('cy', '7');
    track.setAttribute('r', '5');
    track.setAttribute('fill', 'none');
    track.setAttribute('stroke', 'rgba(180, 83, 9, 0.22)');
    track.setAttribute('stroke-width', '2');
    var prog = document.createElementNS(ns, 'circle');
    prog.setAttribute('cx', '7');
    prog.setAttribute('cy', '7');
    prog.setAttribute('r', '5');
    prog.setAttribute('fill', 'none');
    prog.setAttribute('stroke', 'currentColor');
    prog.setAttribute('stroke-width', '2');
    prog.setAttribute('stroke-linecap', 'round');
    prog.setAttribute('stroke-dasharray', String(c));
    prog.setAttribute('stroke-dashoffset', String(c * (1 - frac)));
    svg.appendChild(track);
    svg.appendChild(prog);
    ring.appendChild(svg);
  }

  function syncRefreshActionButtons() {
    var label = refreshButtonLabel();
    var disabled = !!(state.refreshing || refreshCooldownRemaining() > 0);
    $all('[data-refresh-action]').forEach(function (b) {
      b.disabled = disabled;
      var lbl = b.querySelector('.btn-label');
      if (lbl) lbl.textContent = label;
      else b.textContent = label;
    });
  }

  function updateRefreshBtn() {
    if (!dom.btnRefresh) return;
    var busy = !!state.refreshing;
    var cd = busy ? 0 : refreshCooldownRemaining();
    var label = busy ? '检查中…' : (cd > 0 ? '冷却 ' + cd + 's' : '立即检查');
    if (dom.refreshIco) {
      dom.refreshIco.replaceChildren();
      var ic = svgIcon('refresh');
      if (ic) dom.refreshIco.appendChild(ic);
    }
    if (dom.refreshLabel) dom.refreshLabel.textContent = label;
    if (dom.refreshLabelShort) dom.refreshLabelShort.textContent = busy ? '检查中' : (cd > 0 ? cd + 's' : '检查');
    dom.btnRefresh.classList.toggle('is-busy', busy);
    dom.btnRefresh.classList.toggle('is-cooldown', !busy && cd > 0);
    dom.btnRefresh.disabled = !!(busy || cd > 0);
    dom.btnRefresh.setAttribute('aria-busy', busy ? 'true' : 'false');
    dom.btnRefresh.setAttribute('aria-label', label);
    buildCooldownRing(cd, state.refreshCooldownTotal);
    syncRefreshActionButtons();
  }

  function renderHeader() {
    var data = state.data;
    var src = data && data.source;
    if (!src) {
      var loadingTxt = state.connected ? '正在加载采集源…' : '无法连接到后端服务';
      if (dom.sourceTitle) dom.sourceTitle.textContent = loadingTxt;
      if (dom.sourceTitleFallback) dom.sourceTitleFallback.textContent = loadingTxt;
      if (dom.sourceLink) dom.sourceLink.hidden = true;
      if (dom.sourceTitleFallback) dom.sourceTitleFallback.hidden = false;
      setHealthPill('unknown', state.connected ? '连接中' : '已断开');
      if (dom.btnResume) dom.btnResume.hidden = true;
      updateRefreshBtn();
      updateCountdown();
      return;
    }

    var title = src.title || 'Budget KVM Sale';
    var safeUrl = safeHttpsUrl(src.url);
    if (safeUrl) {
      if (dom.sourceTitle) dom.sourceTitle.textContent = title;
      if (dom.sourceLink) {
        dom.sourceLink.href = safeUrl;
        dom.sourceLink.hidden = false;
      }
      if (dom.sourceTitleFallback) dom.sourceTitleFallback.hidden = true;
    } else {
      if (dom.sourceTitleFallback) {
        dom.sourceTitleFallback.textContent = title;
        dom.sourceTitleFallback.hidden = false;
      }
      if (dom.sourceLink) dom.sourceLink.hidden = true;
    }

    var health = effectiveHealth(src);
    setHealthPill(health, HEALTH_LABELS[health] || health);
    var paused = isPaused(src);
    if (dom.btnResume) {
      dom.btnResume.hidden = !paused;
      dom.btnResume.disabled = !!state.resuming;
      dom.btnResume.textContent = state.resuming ? '恢复中…' : '恢复';
    }
    updateRefreshBtn();

    applyDocumentTitle();
    updateCountdown();
    updateNavDots();
  }

  /* ---- M10: unread error watermark ---- */

  function parseNonNegSafeInt(raw) {
    if (typeof raw === 'number') {
      if (isFinite(raw) && Math.floor(raw) === raw && raw >= 0 && raw <= MAX_SAFE_INT) return raw;
      return null;
    }
    if (typeof raw !== 'string') return null;
    var s = raw.trim();
    if (!/^\d+$/.test(s)) return null;
    var n = Number(s);
    if (!isFinite(n) || Math.floor(n) !== n || n < 0 || n > MAX_SAFE_INT) return null;
    return n;
  }

  function readStoredLogsSeenErrorId() {
    try {
      var raw = window.localStorage.getItem(LOGS_SEEN_ERROR_KEY);
      var n = parseNonNegSafeInt(raw);
      return n === null ? 0 : n;
    } catch (e) {
      return 0;
    }
  }

  function persistLogsSeenErrorId(val) {
    try {
      window.localStorage.setItem(LOGS_SEEN_ERROR_KEY, String(val));
    } catch (e) { /* keep the in-memory watermark for this session */ }
  }

  function advanceLogsSeenErrorId(candidate) {
    var n = parseNonNegSafeInt(candidate);
    if (n === null || n <= state.logsSeenErrorId) return false;
    state.logsSeenErrorId = n;
    persistLogsSeenErrorId(n);
    updateNavDots();
    return true;
  }

  function logEntryId(item) {
    if (!item || typeof item !== 'object') return null;
    return parseNonNegSafeInt(item.id);
  }

  function recordKnownLogs(list) {
    if (!Array.isArray(list)) return;
    for (var i = 0; i < list.length; i++) {
      var item = list[i];
      var id = logEntryId(item);
      if (id === null) continue;
      if (id > state.logsMaxAnyId) state.logsMaxAnyId = id;
      if (String(item.level || '').toUpperCase() === 'ERROR' && id > state.logsMaxErrorId) {
        state.logsMaxErrorId = id;
      }
    }
  }

  function recordKnownErrorId(candidate) {
    var n = parseNonNegSafeInt(candidate);
    if (n !== null && n > state.logsMaxErrorId) state.logsMaxErrorId = n;
  }

  function updateLogsMarkReadButton() {
    var btn = dom.btnLogsMarkRead || $id('btn-logs-mark-read');
    if (!btn) return;
    btn.hidden = !(state.logsMaxErrorId > state.logsSeenErrorId);
  }

  function confirmLogsReadFromPage(items) {
    if (state.view !== 'logs') return;
    if (document.visibilityState !== 'visible') return;
    if (!Array.isArray(items)) return;
    var maxErr = 0;
    for (var i = 0; i < items.length; i++) {
      var it = items[i];
      if (!it) continue;
      var id = logEntryId(it);
      if (id === null) continue;
      if (String(it.level || '').toUpperCase() === 'ERROR' && id > maxErr) maxErr = id;
    }
    if (maxErr > state.logsSeenErrorId) {
      advanceLogsSeenErrorId(maxErr);
    }
    updateNavDots();
  }

  function markAllLogsRead() {
    var maxId = Math.max(state.logsSeenErrorId, state.logsMaxErrorId, state.logsMaxAnyId);
    var lg = state.logs;
    var lists = [lg.items || [], lg.pending || []];
    for (var l = 0; l < lists.length; l++) {
      for (var i = 0; i < lists[l].length; i++) {
        var id = logEntryId(lists[l][i]);
        if (id !== null && id > maxId) maxId = id;
      }
    }
    if (maxId > state.logsSeenErrorId) {
      state.logsSeenErrorId = maxId;
      persistLogsSeenErrorId(maxId);
    }
    updateNavDots();
    if (dom.btnLogsRefresh && typeof dom.btnLogsRefresh.focus === 'function') {
      try { dom.btnLogsRefresh.focus(); } catch (e) { /* ignore */ }
    }
  }

  function updateNavDots() {
    if (dom.navDotProducts) {
      var stats = state.data ? computeStats(state.data) : { in_stock: 0 };
      dom.navDotProducts.hidden = !(stats.in_stock > 0);
    }
    var unread = state.logsMaxErrorId > state.logsSeenErrorId;
    if (dom.navDotLogs) {
      dom.navDotLogs.hidden = !unread;
    }
    if (dom.navPillLogs) {
      if (unread) {
        var tip = '有未读错误，最新错误 #' + state.logsMaxErrorId;
        dom.navPillLogs.title = tip;
        if (dom.navDotLogs) dom.navDotLogs.title = tip;
        dom.navPillLogs.setAttribute('aria-label', '系统日志，有未读错误');
      } else {
        dom.navPillLogs.removeAttribute('title');
        if (dom.navDotLogs) dom.navDotLogs.removeAttribute('title');
        dom.navPillLogs.removeAttribute('aria-label');
      }
    }
    updateLogsMarkReadButton();
  }

  function updateCountdown() {
    if (!dom.countdown) return;
    var src = state.data && state.data.source;
    var paused = isPaused(src);
    if (dom.btnResume) {
      dom.btnResume.hidden = !paused;
      dom.btnResume.disabled = !!state.resuming;
      dom.btnResume.textContent = state.resuming ? '恢复中…' : '恢复';
    }
    if (!src) {
      dom.countdown.hidden = false;
      if (dom.beaconSep) dom.beaconSep.hidden = false;
      dom.countdown.textContent = '—';
      return;
    }
    if (paused) {
      dom.countdown.textContent = '';
      dom.countdown.hidden = true;
      if (dom.beaconSep) dom.beaconSep.hidden = true;
      return;
    }
    dom.countdown.hidden = false;
    if (dom.beaconSep) dom.beaconSep.hidden = false;
    if (!src.enabled || src.health === 'disabled') {
      dom.countdown.textContent = '已停用';
      return;
    }
    var due = parseTs(src.next_due_at);
    if (due === null) {
      dom.countdown.textContent = '—';
      return;
    }
    var remain = (due - serverNow()) / 1000;
    if (remain <= 0) {
      dom.countdown.textContent = '即将';
      return;
    }
    dom.countdown.textContent = formatCountdown(remain);
    var beacon = dom.healthPill;
    if (beacon) {
      var tip = '上次有效采集：' + formatShanghai(src.last_validated_at) + '（Asia/Shanghai）';
      if (beacon.title !== tip) beacon.title = tip;
    }
  }

  function refreshRelativeTimes() {
    var nodes = $all('[data-rel-ts]');
    for (var i = 0; i < nodes.length; i++) {
      var node = nodes[i];
      var ts = node.getAttribute('data-rel-ts');
      var prefix = node.getAttribute('data-rel-prefix') || '';
      var text = prefix + formatRelative(ts);
      if (node.textContent !== text) node.textContent = text;
    }
    var backoffs = $all('[data-backoff-until]');
    for (var j = 0; j < backoffs.length; j++) {
      var elNode = backoffs[j];
      var due = parseTs(elNode.getAttribute('data-backoff-until'));
      if (due === null) continue;
      var remain = (due - serverNow()) / 1000;
      var txt = remain > 0 ? formatDuration(remain) : '即将重试';
      if (elNode.textContent !== txt) elNode.textContent = txt;
    }
  }

  function tick() {
    updateCountdown();
    refreshRelativeTimes();
    if (state.refreshCooldownUntil) updateRefreshBtn();
    if (state.proxies.batchPending) updateBatchTestButton();
    if (state.proxies.batchCooldownUntil) updateBatchTestButton();
    if (state.smtpTestCooldownUntil) updateSmtpTestCooldown();
    updateSyncNote();
    maybeAutoRefreshLogs();
    maybeAutoRefreshEvents();
    maybeAutoRefreshNotifications();
  }

  /* ------------------------------------------------------------------------
   * Contextual slim alert ribbons
   * ---------------------------------------------------------------------- */

  function alertRibbonNode(type, iconName, bodyChildren, actions) {
    var iconWrap = el('span', { 'class': 'alert-ribbon-icon', 'aria-hidden': 'true' });
    var ic = svgIcon(iconName);
    if (ic) iconWrap.appendChild(ic);
    var node = el('div', {
      'class': 'alert-ribbon alert-ribbon-' + type,
      role: (type === 'danger' || type === 'stale') ? 'alert' : 'status'
    },
      iconWrap,
      el('div', { 'class': 'alert-ribbon-body' }, bodyChildren)
    );
    if (actions && actions.length) {
      node.appendChild(el('div', { 'class': 'alert-ribbon-actions' }, actions));
    }
    return node;
  }

  function renderBanners() {
    if (!dom.banners) return;
    var nodes = [];
    var data = state.data;
    var src = data && data.source;

    if (data && data.smtp_configured === false) {
      nodes.push(alertRibbonNode(
        'info',
        'mail',
        [el('span', { text: '尚未配置通知邮箱，补货将无法邮件提醒' })],
        [el('button', {
          type: 'button',
          'class': 'btn btn-secondary btn-sm',
          text: '去配置 →',
          onclick: function () { navigate('settings', { focusSmtp: true }); }
        })]
      ));
    }

    if (src) {
      var paused = isPaused(src);
      var health = effectiveHealth(src);
      var hostWaitMs = src.host_not_before ? parseTs(src.host_not_before) : null;
      var hostWaiting = hostWaitMs !== null && hostWaitMs > serverNow();

      if (paused) {
        var reason = src.paused_reason || src.host_paused_reason || '触发源站保护或已人工暂停';
        nodes.push(alertRibbonNode(
          'danger',
          'alert',
          [el('span', null,
            el('strong', { text: '采集已暂停' }),
            '（原因：' + reason + '）· 上次有效：' + formatShanghai(src.last_validated_at)
          )],
          [el('button', {
            type: 'button',
            'class': 'btn btn-danger-solid btn-sm',
            text: state.resuming ? '恢复中…' : '恢复监控',
            disabled: !!state.resuming,
            onclick: resumeSource
          })]
        ));
      } else if (src.stale || health === 'stale') {
        nodes.push(alertRibbonNode(
          'stale',
          'clock',
          [el('span', null,
            el('strong', { text: '采集数据已过期' }),
            ' · 上次有效：' + formatShanghai(src.last_validated_at) +
            (src.last_error ? ' · ' + src.last_error : '')
          )],
          [el('button', {
            type: 'button',
            'class': 'btn btn-secondary btn-sm',
            text: '立即检查',
            dataset: { refreshAction: '1' },
            onclick: manualRefresh
          })]
        ));
      } else if (health === 'backing_off' || (src.consecutive_failures > 0 && !paused)) {
        var retryNode = null;
        if (src.next_due_at) {
          retryNode = el('span', {
            'class': 'mono',
            dataset: { backoffUntil: src.next_due_at },
            text: formatDuration(Math.max(0, (parseTs(src.next_due_at) - serverNow()) / 1000))
          });
        }
        nodes.push(alertRibbonNode(
          'warn',
          'clock',
          [el('span', null,
            el('strong', { text: '源站波动退避中' }),
            '（连续失败 ' + (src.consecutive_failures || 0) + ' 次）· 定时重试倒计时 ',
            retryNode || el('span', { class: 'mono', text: '—' }),
            src.last_error ? ' · ' + src.last_error : ''
          )],
          [el('button', {
            type: 'button',
            'class': 'btn btn-secondary btn-sm',
            text: '手动重试',
            dataset: { refreshAction: '1' },
            onclick: manualRefresh
          })]
        ));
      } else if (src.host_paused_reason && hostWaiting) {
        nodes.push(alertRibbonNode(
          'warn',
          'clock',
          [el('span', null,
            el('strong', { text: '源站主机限流退避中' }),
            ' · ' + src.host_paused_reason + ' · 解除时间：' + formatShanghai(src.host_not_before)
          )],
          []
        ));
      }
    }

    if (state.general.error && !state.general.loaded) {
      nodes.push(alertRibbonNode(
        'warn',
        'alert',
        [el('span', { text: '通用设置加载失败，当前使用内置默认值浏览：' + state.general.error })],
        [el('button', {
          type: 'button',
          'class': 'btn btn-secondary btn-sm',
          text: '重试加载',
          onclick: function () { retryGeneralLoad(); }
        })]
      ));
    }

    if (!state.connected) {
      var dDetail;
      if (state.hasLoadedOnce) {
        dDetail = (state.disconnectMessage ? state.disconnectMessage + ' ' : '') +
          '与本地服务断开连接，当前展示为缓存快照（' + formatShanghai(state.lastSyncAt) + '），正在自动重连…';
      } else {
        dDetail = state.disconnectMessage || '无法连接到后端服务。';
      }
      nodes.push(alertRibbonNode(
        'danger',
        'alert',
        [el('span', { text: dDetail })],
        [el('button', {
          type: 'button',
          'class': 'btn btn-secondary btn-sm',
          text: '立即重试',
          onclick: function () { fetchProducts(); }
        })]
      ));
    }

    dom.banners.replaceChildren();
    appendChildren(dom.banners, nodes);
    dom.banners.hidden = nodes.length === 0;
    syncRefreshActionButtons();
  }

  /* ------------------------------------------------------------------------
   * KPI Bento strip
   * ---------------------------------------------------------------------- */

  function makeKpiIcon(name) {
    var wrap = el('span', { 'class': 'kpi-icon', 'aria-hidden': 'true' });
    var ic = svgIcon(name);
    if (ic) wrap.appendChild(ic);
    return wrap;
  }

  function renderKpis() {
    if (!dom.kpiGrid) return;
    var data = state.data;
    if (!data) {
      dom.kpiGrid.replaceChildren();
      return;
    }
    var stats = computeStats(data);
    var f = state.filters;
    var total = Math.max(1, stats.total);
    var pct = function (n) { return Math.max(0, Math.min(100, (n / total) * 100)); };
    var inPct = stats.total > 0 ? ((stats.in_stock / stats.total) * 100).toFixed(1) : '0.0';

    var cards = [];

    /* 1. Total */
    var bar = el('div', { 'class': 'kpi-bar', 'aria-hidden': 'true' });
    var segIn = el('span', { 'class': 'kpi-bar-seg kpi-bar-in' });
    segIn.style.width = pct(stats.in_stock) + '%';
    var segUn = el('span', { 'class': 'kpi-bar-seg kpi-bar-unmetered' });
    segUn.style.width = pct(stats.unmetered) + '%';
    var segOut = el('span', { 'class': 'kpi-bar-seg kpi-bar-out' });
    segOut.style.width = pct(stats.out_of_stock) + '%';
    var segUk = el('span', { 'class': 'kpi-bar-seg kpi-bar-unknown' });
    segUk.style.width = pct(stats.unknown) + '%';
    bar.appendChild(segIn);
    bar.appendChild(segUn);
    bar.appendChild(segOut);
    bar.appendChild(segUk);
    var totalActive = f.stock === 'all' && !f.watched;
    cards.push(el('button', {
      type: 'button',
      'class': 'kpi-card kpi-total' + (totalActive ? ' is-active' : ''),
      'aria-pressed': totalActive ? 'true' : 'false',
      'data-kpi': 'total',
      title: '点击查看全部机型',
      onclick: function () { setFilter({ stock: 'all', watched: false }); }
    },
      el('span', { 'class': 'kpi-top' },
        el('span', { 'class': 'kpi-label', text: '总机型' }),
        totalActive ? el('span', { 'class': 'kpi-active-mark', text: '筛选中' }) : makeKpiIcon('layers')
      ),
      el('span', { 'class': 'kpi-value', text: String(stats.total) }),
      bar,
      el('span', { 'class': 'kpi-sub', text: '售罄 ' + stats.out_of_stock + (stats.unknown > 0 ? ' · 异常 ' + stats.unknown : '') })
    ));

    /* 2. In stock */
    var inActive = f.stock === 'in_stock' && !f.watched;
    var inSubBar = el('div', { 'class': 'kpi-bar', 'aria-hidden': 'true' });
    var inSeg = el('span', { 'class': 'kpi-bar-seg kpi-bar-in' });
    inSeg.style.width = Math.max(0, Math.min(100, Number(inPct))) + '%';
    inSubBar.appendChild(inSeg);
    cards.push(el('button', {
      type: 'button',
      'class': 'kpi-card kpi-instock' + (stats.in_stock > 0 ? ' has-stock' : '') + (inActive ? ' is-active' : ''),
      'aria-pressed': inActive ? 'true' : 'false',
      'data-kpi': 'in_stock',
      title: '点击筛选有货机型',
      onclick: function () {
        if (inActive) setFilter({ stock: 'all', watched: false });
        else setFilter({ stock: 'in_stock', watched: false });
      }
    },
      el('span', { 'class': 'kpi-top' },
        el('span', { 'class': 'kpi-label', text: '当前有货' }),
        inActive ? el('span', { 'class': 'kpi-active-mark', text: '筛选中' }) : (stats.in_stock > 0 ? el('span', { 'class': 'kpi-spark', 'aria-hidden': 'true' }) : makeKpiIcon('checkcircle'))
      ),
      el('span', { 'class': 'kpi-value-row' },
        el('span', { 'class': 'kpi-value', text: String(stats.in_stock) })
      ),
      inSubBar,
      el('span', { 'class': 'kpi-sub', text: '占比 ' + inPct + '%' })
    ));

    /* 3. Watched */
    var watchActive = !!f.watched;
    cards.push(el('button', {
      type: 'button',
      'class': 'kpi-card kpi-watched' + (watchActive ? ' is-active' : ''),
      'aria-pressed': watchActive ? 'true' : 'false',
      'data-kpi': 'watched',
      title: '点击仅看已监控机型',
      onclick: function () { setFilter({ watched: !watchActive }); }
    },
      el('span', { 'class': 'kpi-top' },
        el('span', { 'class': 'kpi-label', text: '已监控' }),
        watchActive ? el('span', { 'class': 'kpi-active-mark', text: '筛选中' }) : makeKpiIcon('bell')
      ),
      el('span', { 'class': 'kpi-value', text: String(stats.watched) }),
      el('span', { 'class': 'kpi-sub', text: stats.watchedInStock + ' 款有货 · ' + stats.watchedOther + ' 款待补' })
    ));

    /* 4. Unmetered / unknown */
    var otherActive = (f.stock === 'unmetered' || f.stock === 'unknown') && !f.watched;
    var otherCount = stats.unmetered + stats.unknown;
    cards.push(el('button', {
      type: 'button',
      'class': 'kpi-card kpi-other' + (otherActive ? ' is-active' : ''),
      'aria-pressed': otherActive ? 'true' : 'false',
      'data-kpi': 'other',
      title: '点击筛选不限量 / 未知机型',
      onclick: function () {
        if (otherActive) {
          setFilter({ stock: 'all', watched: false });
        } else {
          setFilter({ stock: stats.unmetered > 0 ? 'unmetered' : 'unknown', watched: false });
        }
      }
    },
      el('span', { 'class': 'kpi-top' },
        el('span', { 'class': 'kpi-label', text: '不限量 / 未知' }),
        otherActive ? el('span', { 'class': 'kpi-active-mark', text: '筛选中' }) : makeKpiIcon('helpcircle')
      ),
      el('span', { 'class': 'kpi-value', text: String(otherCount) }),
      el('span', { 'class': 'kpi-sub' },
        stats.unmetered + ' 不限量 · ',
        el('span', { 'class': stats.unknown > 0 ? 'warn-text' : '', text: stats.unknown + ' 异常' })
      )
    ));

    dom.kpiGrid.replaceChildren();
    appendChildren(dom.kpiGrid, cards);
  }

  /* ------------------------------------------------------------------------
   * Filters, URL sync, toolbar
   * ---------------------------------------------------------------------- */

  function readFiltersFromUrl() {
    var sp = new URLSearchParams(window.location.search);
    var f = state.filters;
    f.q = sp.get('q') || '';
    var stock = sp.get('stock');
    var legacyStatus = sp.get('status');
    var watchedParam = sp.get('watched');
    f.watched = (watchedParam === '1' || watchedParam === 'true' || legacyStatus === 'watched');
    if (!stock && legacyStatus && legacyStatus !== 'watched') stock = legacyStatus;
    if (stock === 'watched') {
      f.watched = true;
      stock = 'all';
    }
    f.stock = VALID_STOCKS.indexOf(stock) !== -1 ? stock : 'all';
    f.location = sp.get('location') || sp.get('loc') || '';
    f.cycle = sp.get('cycle') || '';
    var so = sp.get('sort') || 'default';
    var validSort = SORT_OPTIONS.some(function (o) { return o.value === so; });
    f.sort = validSort ? so : 'default';
  }

  function writeFiltersToUrl() {
    var sp = new URLSearchParams();
    var f = state.filters;
    if (f.q.trim()) sp.set('q', f.q.trim());
    if (f.stock && f.stock !== 'all') sp.set('stock', f.stock);
    if (f.watched) sp.set('watched', '1');
    if (f.location) sp.set('location', f.location);
    if (f.cycle) sp.set('cycle', f.cycle);
    if (f.sort && f.sort !== 'default') sp.set('sort', f.sort);
    var qs = sp.toString();
    var url = window.location.pathname + (qs ? '?' + qs : '') + window.location.hash;
    try {
      window.history.replaceState(null, '', url);
    } catch (e) { /* ignore */ }
  }

  function syncFilterSelectValues() {
    var f = state.filters;
    if (dom.filterLoc && dom.filterLoc.value !== f.location) dom.filterLoc.value = f.location;
    if (dom.filterCycle && dom.filterCycle.value !== f.cycle) dom.filterCycle.value = f.cycle;
    if (dom.filterSort && dom.filterSort.value !== f.sort) dom.filterSort.value = f.sort;
    if (dom.filterQ && dom.filterQ.value !== f.q && document.activeElement !== dom.filterQ) {
      dom.filterQ.value = f.q;
    }
    if (dom.btnClearQ) dom.btnClearQ.hidden = !(dom.filterQ && dom.filterQ.value);
  }

  function syncFilterOptions() {
    if (!dom.filterLoc) return;
    var data = state.data;
    var products = (data && Array.isArray(data.products)) ? data.products : [];
    var locMap = {};
    var cycleMap = {};

    for (var i = 0; i < products.length; i++) {
      var p = products[i];
      if (!p) continue;
      var key = productLocationKey(p);
      if (key && !locMap[key]) locMap[key] = p.location_display || key;
      if (p.cycle) {
        var ck = String(p.cycle);
        if (!cycleMap[ck]) cycleMap[ck] = p.cycle_raw || ck;
      }
    }

    var locKeys = Object.keys(locMap).sort(function (a, b) {
      return String(locMap[a]).localeCompare(String(locMap[b]), 'zh-CN');
    });
    var cycleKeys = Object.keys(cycleMap).sort(function (a, b) {
      if (a === 'annual') return -1;
      if (b === 'annual') return 1;
      return a.localeCompare(b);
    });

    if (state.filters.location && locKeys.indexOf(state.filters.location) === -1) {
      locKeys.unshift(state.filters.location);
      locMap[state.filters.location] = state.filters.location;
    }
    if (state.filters.cycle && cycleKeys.indexOf(state.filters.cycle) === -1) {
      cycleKeys.push(state.filters.cycle);
      cycleMap[state.filters.cycle] = state.filters.cycle;
    }

    var sig = JSON.stringify([
      locKeys.map(function (k) { return [k, locMap[k]]; }),
      cycleKeys.map(function (k) { return [k, cycleMap[k]]; })
    ]);
    if (sig === state.filterOptionSig) {
      syncFilterSelectValues();
      return;
    }
    state.filterOptionSig = sig;

    var locOpts = [el('option', { value: '', text: '全部机房' })];
    locKeys.forEach(function (k) {
      locOpts.push(el('option', { value: k, text: locMap[k] || k }));
    });
    dom.filterLoc.replaceChildren();
    appendChildren(dom.filterLoc, locOpts);

    if (dom.filterCycle) {
      var cycleOpts = [el('option', { value: '', text: '全部周期' })];
      cycleKeys.forEach(function (k) {
        var label = k === 'annual' ? '年付（annual）' : (cycleMap[k] || k);
        cycleOpts.push(el('option', { value: k, text: label }));
      });
      dom.filterCycle.replaceChildren();
      appendChildren(dom.filterCycle, cycleOpts);
    }

    syncFilterSelectValues();
  }

  function renderStatusPills() {
    if (!dom.statusPills) return;
    var stats = state.data ? computeStats(state.data) : { unknown: 0 };
    var showUnknown = stats.unknown > 0 || state.filters.stock === 'unknown';
    var pills = STATUS_PILLS.filter(function (p) { return p.value !== 'unknown' || showUnknown; });
    var sig = pills.map(function (p) { return p.value; }).join(',');
    if (dom.statusPills.getAttribute('data-sig') !== sig) {
      dom.statusPills.setAttribute('data-sig', sig);
      dom.statusPills.replaceChildren();
      pills.forEach(function (p) {
        var btn = el('button', {
          type: 'button',
          'class': 'seg-btn' + (p.value === 'in_stock' ? ' seg-in-stock' : ''),
          dataset: { status: p.value },
          'aria-pressed': 'false',
          onclick: function () { setFilter({ stock: p.value }); }
        });
        if (p.value === 'in_stock') btn.appendChild(el('span', { 'class': 'seg-dot', 'aria-hidden': 'true' }));
        btn.appendChild(el('span', { text: p.label }));
        dom.statusPills.appendChild(btn);
      });
    }
  }

  function countActiveFilters() {
    var f = state.filters;
    var n = 0;
    if (f.q.trim()) n++;
    if (f.stock !== 'all') n++;
    if (f.location) n++;
    if (f.cycle) n++;
    if (f.sort !== 'default') n++;
    if (f.watched) n++;
    return n;
  }

  function renderToolbarState() {
    if (!dom.statusPills) return;
    var f = state.filters;
    $all('button', dom.statusPills).forEach(function (btn) {
      var active = btn.getAttribute('data-status') === f.stock;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
    if (dom.btnWatchedToggle) {
      dom.btnWatchedToggle.classList.toggle('is-active', !!f.watched);
      dom.btnWatchedToggle.setAttribute('aria-pressed', f.watched ? 'true' : 'false');
    }
    var activeCount = countActiveFilters();
    if (dom.activeFilterCount) {
      dom.activeFilterCount.hidden = activeCount === 0;
      dom.activeFilterCount.textContent = activeCount + ' 项筛选';
    }
    if (dom.btnClearFilters) dom.btnClearFilters.hidden = activeCount === 0;
    if (dom.btnClearQ) dom.btnClearQ.hidden = !(dom.filterQ && dom.filterQ.value);
  }

  function setFilter(patch) {
    var keys = Object.keys(patch);
    for (var i = 0; i < keys.length; i++) {
      state.filters[keys[i]] = patch[keys[i]];
    }
    state.pagers.products.page = 1;
    writeFiltersToUrl();
    syncFilterSelectValues();
    renderKpis();
    renderStatusPills();
    renderToolbarState();
    renderProducts();
  }

  function resetFilters() {
    state.filters = { q: '', stock: 'all', location: '', cycle: '', sort: 'default', watched: false };
    state.pagers.products.page = 1;
    if (dom.filterQ) dom.filterQ.value = '';
    writeFiltersToUrl();
    syncFilterSelectValues();
    renderKpis();
    renderStatusPills();
    renderToolbarState();
    renderProducts();
  }

  function getFilteredProducts() {
    var data = state.data;
    if (!data || !Array.isArray(data.products)) return [];
    var f = state.filters;
    var q = f.q.trim().toLowerCase();

    var list = data.products.filter(function (p) {
      if (!p) return false;
      if (f.stock && f.stock !== 'all' && p.stock_state !== f.stock) return false;
      if (f.watched && !(p.watch && p.watch.enabled)) return false;
      if (f.location && productLocationKey(p) !== f.location) return false;
      if (f.cycle) {
        if (f.cycle === 'other') {
          if (p.cycle === 'annual') return false;
        } else if (String(p.cycle || '') !== f.cycle) {
          return false;
        }
      }
      if (q) {
        var hay = [
          p.name,
          p.external_id,
          p.location_display,
          p.location_key,
          p.cpu_text,
          p.slug
        ].filter(function (v) { return v !== null && v !== undefined && v !== ''; }).join(' ').toLowerCase();
        if (hay.indexOf(q) === -1) return false;
      }
      return true;
    });

    function numPid(p) {
      var n = parseInt(p.external_id, 10);
      return isFinite(n) ? n : Number.MAX_SAFE_INTEGER;
    }
    function inStock(p) { return p.stock_state === 'in_stock' ? 1 : 0; }
    function watched(p) { return (p.watch && p.watch.enabled) ? 1 : 0; }
    function cmpPid(a, b) { return (numPid(a) - numPid(b)) || (a.id - b.id); }
    function nullLast(a, b) {
      var av = (a === null || a === undefined) ? Infinity : a;
      var bv = (b === null || b === undefined) ? Infinity : b;
      return av - bv;
    }
    function nullLastDesc(a, b) {
      var av = (a === null || a === undefined) ? -Infinity : a;
      var bv = (b === null || b === undefined) ? -Infinity : b;
      return bv - av;
    }
    function qtyVal(p) {
      return (p.qty === null || p.qty === undefined) ? -1 : p.qty;
    }

    var sorters = {
      default: function (a, b) { return (inStock(b) - inStock(a)) || (watched(b) - watched(a)) || cmpPid(a, b); },
      price_asc: function (a, b) { return nullLast(a.price_minor, b.price_minor) || cmpPid(a, b); },
      price_desc: function (a, b) { return nullLastDesc(a.price_minor, b.price_minor) || cmpPid(a, b); },
      stock_desc: function (a, b) { return (qtyVal(b) - qtyVal(a)) || cmpPid(a, b); },
      ram_desc: function (a, b) { return nullLastDesc(a.ram_mb, b.ram_mb) || cmpPid(a, b); },
      changed_desc: function (a, b) {
        var at = parseTs(a.changed_at) || 0;
        var bt = parseTs(b.changed_at) || 0;
        return (bt - at) || cmpPid(a, b);
      }
    };
    list.sort(sorters[f.sort] || sorters.default);
    return list;
  }

  function updateSyncNote() {
    if (!dom.syncNote) return;
    if (!state.connected) {
      dom.syncNote.textContent = '连接中断 · 最后同步 ' + formatShanghai(state.lastSyncAt);
      dom.syncNote.classList.add('is-error');
    } else if (state.lastSyncAt) {
      var rel = formatRelative(new Date(state.lastSyncAt).toISOString());
      dom.syncNote.textContent = '自动同步 · ' + (rel || '刚刚') + '更新';
      dom.syncNote.classList.remove('is-error');
    } else {
      dom.syncNote.textContent = '';
      dom.syncNote.classList.remove('is-error');
    }
    dom.syncNote.title = dom.syncNote.textContent || '';
  }

  /* ------------------------------------------------------------------------
   * M8 — Cross-page selection, floating batch bar & batch watch config
   * ---------------------------------------------------------------------- */

  function buildSelectControl(p, context) {
    var id = Number(p.id);
    var selected = state.selectedIds.has(id);
    var pidText = (p.external_id !== null && p.external_id !== undefined && String(p.external_id) !== '') ? String(p.external_id) : String(p.id);
    var name = p.name || '未命名机型';
    var input = el('input', {
      type: 'checkbox',
      'class': 'product-select-input',
      'aria-label': '选择 ' + name + '（PID ' + pidText + '）',
      'data-focus-key': 'select-' + p.id
    });
    input.checked = selected;
    var label = el('label', {
      'class': 'select-box' + (context === 'card' ? ' card-select-box' : ' row-select-box'),
      title: selected ? '取消选择' : '选择该机型'
    }, input);
    input.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (ev.shiftKey) {
        ev.preventDefault();
        shiftSelectProduct(p);
      }
    });
    input.addEventListener('change', function () {
      setProductSelected(p, input.checked);
    });
    label.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (ev.shiftKey) {
        ev.preventDefault();
        shiftSelectProduct(p);
      }
    });
    return label;
  }

  function applySelectionToNode(node, p) {
    if (!node) return;
    var id = Number(p.id);
    var sel = state.selectedIds.has(id);
    node.classList.toggle('is-selected', sel);
    var cb = node.querySelector('.product-select-input');
    if (cb) cb.checked = sel;
    var box = node.querySelector('.select-box');
    if (box) box.title = sel ? '取消选择' : '选择该机型';
  }

  function syncSelectionUI() {
    var nodes = state.rowNodes || {};
    Object.keys(nodes).forEach(function (idKey) {
      var node = nodes[idKey];
      if (!node) return;
      var id = Number(idKey);
      var product = findProduct(id);
      if (product) {
        applySelectionToNode(node, product);
        state.rowSigs[idKey] = rowSignature(product);
      } else {
        node.classList.toggle('is-selected', state.selectedIds.has(id));
        var cb = node.querySelector('.product-select-input');
        if (cb) cb.checked = state.selectedIds.has(id);
      }
    });
    updateBatchBar();
  }

  function setProductSelected(p, checked) {
    var id = Number(p.id);
    if (!isFinite(id)) return;
    if (checked) state.selectedIds.add(id);
    else state.selectedIds.delete(id);
    state.selectAnchorId = id;
    syncSelectionUI();
  }

  function normalSelectClick(p) {
    var id = Number(p.id);
    if (!isFinite(id)) return;
    if (state.selectedIds.has(id)) state.selectedIds.delete(id);
    else state.selectedIds.add(id);
    state.selectAnchorId = id;
    syncSelectionUI();
  }

  function shiftSelectProduct(p) {
    var items = state.currentPageItems || [];
    var anchor = state.selectAnchorId;
    var anchorIdx = -1;
    var targetIdx = -1;
    var targetId = Number(p.id);
    for (var i = 0; i < items.length; i++) {
      var pid = Number(items[i].id);
      if (anchor !== null && anchor !== undefined && pid === Number(anchor)) anchorIdx = i;
      if (pid === targetId) targetIdx = i;
    }
    if (anchorIdx === -1 || targetIdx === -1) {
      normalSelectClick(p);
      return;
    }
    var start = Math.min(anchorIdx, targetIdx);
    var end = Math.max(anchorIdx, targetIdx);
    for (var j = start; j <= end; j++) {
      state.selectedIds.add(Number(items[j].id));
    }
    syncSelectionUI();
  }

  function selectAllPage() {
    var items = state.currentPageItems || [];
    if (!items.length) return;
    for (var i = 0; i < items.length; i++) state.selectedIds.add(Number(items[i].id));
    syncSelectionUI();
  }

  function selectAllFiltered() {
    var filtered = getFilteredProducts();
    if (!filtered.length) return;
    for (var i = 0; i < filtered.length; i++) state.selectedIds.add(Number(filtered[i].id));
    syncSelectionUI();
  }

  function collectSelectedIds() {
    var ids = [];
    state.selectedIds.forEach(function (id) {
      var n = Number(id);
      if (isFinite(n)) ids.push(n);
    });
    return ids;
  }

  function computeOffViewCount() {
    var pageItems = state.currentPageItems || [];
    var seen = {};
    var onPage = 0;
    for (var i = 0; i < pageItems.length; i++) {
      var pid = Number(pageItems[i].id);
      if (!seen[pid] && state.selectedIds.has(pid)) {
        seen[pid] = true;
        onPage++;
      }
    }
    return Math.max(0, state.selectedIds.size - onPage);
  }

  function removeSubmittedSelection(ids) {
    for (var i = 0; i < ids.length; i++) state.selectedIds.delete(Number(ids[i]));
    if (!state.selectedIds.size) state.selectAnchorId = null;
  }

  function applyBatchWatches(watches) {
    if (!Array.isArray(watches)) return;
    var overrides = {};
    for (var i = 0; i < watches.length; i++) {
      var item = watches[i];
      if (!item || item.product_id === null || item.product_id === undefined) continue;
      if (!item.watch || typeof item.watch !== 'object') continue;
      var id = Number(item.product_id);
      if (!isFinite(id)) continue;
      var watchCopy = Object.assign({}, item.watch);
      var product = findProduct(id);
      if (product) product.watch = Object.assign({}, watchCopy);
      overrides[id] = watchCopy;
    }
    recordWatchOverrides(overrides);
  }

  function restoreFocusAfterBatch() {
    if (state.view !== 'products') return;
    var target = null;
    if (dom.productList) {
      var controls = dom.productList.querySelectorAll('button:not([disabled]), a[href], input:not([disabled])');
      for (var i = 0; i < controls.length; i++) {
        if (controls[i].offsetParent !== null) { target = controls[i]; break; }
      }
    }
    if (!target) {
      target = dom.filterQ || dom.btnClearFilters || (dom.statusPills && dom.statusPills.querySelector('button:not([disabled])'));
    }
    if (target && typeof target.focus === 'function') {
      try { target.focus(); } catch (e) { /* ignore */ }
    }
  }

  function clearSelectionFromBar() {
    var hadFocus = !!(dom.batchBar && dom.batchBar.contains(document.activeElement));
    state.selectedIds.clear();
    state.selectAnchorId = null;
    syncSelectionUI();
    if (hadFocus) restoreFocusAfterBatch();
  }

  function updateBatchBarSpacer() {
    var bar = dom.batchBar;
    if (!bar || bar.hidden) {
      document.documentElement.style.removeProperty('--batch-bar-space');
      return;
    }
    var rect = bar.getBoundingClientRect();
    if (!rect.height) return;
    var gap = Math.max(0, window.innerHeight - rect.bottom);
    var space = Math.ceil(rect.height + gap + 12);
    document.documentElement.style.setProperty('--batch-bar-space', space + 'px');
  }

  function updateBatchBar() {
    var bar = dom.batchBar;
    if (!bar) return;
    var n = state.selectedIds.size;
    var show = state.view === 'products' && n > 0;
    if (!show) {
      if (!bar.hidden) {
        bar.hidden = true;
        bar.removeAttribute('aria-busy');
        bar.replaceChildren();
      }
      document.body.classList.remove('has-batch-bar');
      document.documentElement.style.removeProperty('--batch-bar-space');
      return;
    }
    var focusKey = null;
    var active = document.activeElement;
    if (active && bar.contains(active) && typeof active.getAttribute === 'function') {
      focusKey = active.getAttribute('data-focus-key');
    }
    var pageItems = state.currentPageItems || [];
    var offView = computeOffViewCount();
    var filteredCount = getFilteredProducts().length;
    var overLimit = n > BATCH_WATCH_MAX;
    var busy = !!state.batchSubmitting;

    var countBox = el('div', { 'class': 'batch-count', 'aria-live': 'polite', 'aria-atomic': 'true' },
      el('div', { 'class': 'batch-count-main mono', text: '已选 ' + n + ' 台' }),
      offView > 0 ? el('div', { 'class': 'batch-count-sub', text: '含非当前页 ' + offView + ' 台' }) : null,
      overLimit ? el('div', { 'class': 'batch-count-warn', role: 'alert', text: '每次最多配置 200 台，请减少选择' }) : null
    );
    var helpers = el('div', { 'class': 'batch-helpers' },
      el('button', {
        type: 'button', 'class': 'batch-helper-btn', text: '全选本页',
        disabled: busy || pageItems.length === 0,
        'data-focus-key': 'batch-select-page',
        onclick: selectAllPage
      }),
      el('button', {
        type: 'button', 'class': 'batch-helper-btn', text: '全选筛选结果 (' + filteredCount + ')',
        disabled: busy || filteredCount === 0,
        'data-focus-key': 'batch-select-filtered',
        onclick: selectAllFiltered
      }),
      el('button', {
        type: 'button', 'class': 'batch-helper-btn batch-helper-clear', text: '清空',
        disabled: busy,
        'data-focus-key': 'batch-clear',
        onclick: clearSelectionFromBar
      })
    );
    var actions = el('div', { 'class': 'batch-actions' },
      el('button', {
        type: 'button', 'class': 'batch-action-btn batch-action-secondary', text: '一键开启',
        disabled: busy || overLimit,
        'aria-busy': busy ? 'true' : 'false',
        'data-focus-key': 'batch-enable',
        onclick: function () { submitBatchToggle(true); }
      }),
      el('button', {
        type: 'button', 'class': 'batch-action-btn batch-action-secondary', text: '一键停用',
        disabled: busy || overLimit,
        'aria-busy': busy ? 'true' : 'false',
        'data-focus-key': 'batch-disable',
        onclick: function () { submitBatchToggle(false); }
      }),
      el('button', {
        type: 'button', 'class': 'batch-action-btn batch-action-primary', text: '统一配置监控',
        disabled: busy || overLimit,
        'aria-busy': busy ? 'true' : 'false',
        'data-focus-key': 'batch-config',
        onclick: function (ev) { openBatchModal(ev.currentTarget); }
      })
    );

    bar.hidden = false;
    bar.setAttribute('aria-busy', busy ? 'true' : 'false');
    bar.replaceChildren(
      el('div', { 'class': 'batch-bar-left' }, countBox, helpers),
      actions
    );
    document.body.classList.add('has-batch-bar');
    updateBatchBarSpacer();
    if (focusKey) {
      var target = bar.querySelector('[data-focus-key="' + focusKey + '"]');
      if (target && !target.disabled && typeof target.focus === 'function') {
        try { target.focus(); } catch (e) { /* ignore */ }
      }
    }
  }

  function submitBatchToggle(enabled) {
    if (state.batchSubmitting) return;
    if (state.modal.open) return;
    var ids = collectSelectedIds();
    if (!ids.length) return;
    if (ids.length > BATCH_WATCH_MAX) {
      toast('每次最多配置 200 台，请减少选择', 'warning');
      return;
    }
    state.batchSubmitting = true;
    updateBatchBar();
    var payload = { mode: 'toggle', product_ids: ids, enabled: !!enabled };
    api('/api/v1/watches/batch', { method: 'PUT', body: payload, timeoutMs: 30000 }).then(function (res) {
      var body = res.body || {};
      state.batchSubmitting = false;
      applyBatchWatches(body.watches);
      removeSubmittedSelection(ids);
      renderAll();
      var updated = (typeof body.updated_count === 'number' && isFinite(body.updated_count)) ? body.updated_count : (Array.isArray(body.watches) ? body.watches.length : ids.length);
      var enq = (typeof body.enqueued_immediate_count === 'number' && isFinite(body.enqueued_immediate_count)) ? body.enqueued_immediate_count : 0;
      toast('已更新 ' + updated + ' 台，已加入即时通知队列 ' + enq + ' 条', 'success');
      if (!state.selectedIds.size) restoreFocusAfterBatch();
    }, function (err) {
      state.batchSubmitting = false;
      updateBatchBar();
      toast((err && err.message) || '批量更新监控失败，请重试', 'error');
    });
  }

  function openBatchModal(triggerEl) {
    if (state.batchSubmitting) return;
    var initialIds = collectSelectedIds();
    if (!initialIds.length) return;
    if (initialIds.length > BATCH_WATCH_MAX) {
      toast('每次最多配置 200 台，请减少选择', 'warning');
      return;
    }
    var dirty = false;
    var submitting = false;
    function selectionSig() {
      return collectSelectedIds().sort(function (a, b) { return a - b; }).join(',');
    }
    var lastSig = selectionSig();

    openModal(function (dialog) {
      var summaryEl = el('div', { 'class': 'modal-sub' });
      function summaryText() {
        var n = state.selectedIds.size;
        var off = computeOffViewCount();
        return '将覆盖已选 ' + n + ' 台的全部监控设置' + (off > 0 ? '（含非当前页 ' + off + ' 台）' : '');
      }
      summaryEl.textContent = summaryText();
      var head = el('div', { 'class': 'modal-head' },
        el('div', null,
          el('div', { 'class': 'modal-title', text: '统一配置监控' }),
          summaryEl
        ),
        el('button', { type: 'button', 'class': 'modal-close', 'aria-label': '关闭', text: '×', onclick: function () { closeModal(); } })
      );

      var enabledInput = el('input', { type: 'checkbox', id: 'bm-enabled' });
      enabledInput.checked = true;
      var enabledRow = el('label', { 'class': 'check-row' },
        enabledInput,
        el('span', null,
          el('strong', { text: '启用监控' }),
          el('small', { text: '统一开启或停用所选机型的监控规则' })
        )
      );

      var minQtyInput = el('input', {
        type: 'number', id: 'bm-min-qty', 'class': 'input', min: '1', step: '1', inputmode: 'numeric',
        'aria-describedby': 'bm-min-qty-hint bm-min-qty-error'
      });
      minQtyInput.value = '1';
      var minQtyError = el('div', { 'class': 'field-error', id: 'bm-min-qty-error', role: 'alert', hidden: true });

      var cooldownInput = el('input', {
        type: 'number', id: 'bm-cooldown', 'class': 'input', min: '0', step: '30', inputmode: 'numeric',
        'aria-describedby': 'bm-cooldown-hint bm-cooldown-error'
      });
      cooldownInput.value = '1800';
      var cooldownHint = el('div', { 'class': 'field-hint', id: 'bm-cooldown-hint', text: '默认 1800 秒（30 分钟）' });
      var cooldownError = el('div', { 'class': 'field-error', id: 'bm-cooldown-error', role: 'alert', hidden: true });

      function makeCheck(id, label, desc, checked) {
        var input = el('input', { type: 'checkbox', id: id });
        input.checked = !!checked;
        var row = el('label', { 'class': 'check-row' }, input, el('span', null,
          el('strong', { text: label }),
          desc ? el('small', { text: desc }) : null
        ));
        return { input: input, row: row };
      }

      var cCurrent = makeCheck('bm-notify-current', '当前有货立即提醒',
        '启用监控时若当前已满足有货条件，立即补发 1 封提醒（默认开启）', true);
      var cIncrease = makeCheck('bm-notify-increase', '库存继续增加时提醒',
        '有货后余量继续上升时再次提醒，受冷却时间限制（默认关闭）', false);
      var cSoldOut = makeCheck('bm-notify-soldout', '售罄时提醒',
        '库存从有货变为 0 时发送售罄通知（默认关闭）', false);
      var cUnmetered = makeCheck('bm-notify-unmetered', '转为未标余量时提醒',
        '从明确售罄变为未标余量（可购窗口打开）时提醒（默认关闭）', false);

      function updateCooldownHint() {
        var raw = cooldownInput.value.trim();
        var cd = /^\d+$/.test(raw) ? Number(raw) : NaN;
        if (cIncrease.input.checked && cd === 0) {
          cooldownHint.textContent = '库存增加提醒开启且冷却为 0 秒时，将按 1800 秒保存。';
        } else {
          cooldownHint.textContent = '默认 1800 秒（30 分钟）';
        }
      }

      var noticeEl = el('div', { 'class': 'modal-alert batch-modal-notice', hidden: true });
      var errorEl = el('div', { 'class': 'field-error batch-modal-error', role: 'alert', hidden: true });

      var body = el('div', { 'class': 'modal-body' },
        el('div', {
          'class': 'modal-alert',
          text: '开启「当前有货立即提醒」可能立即入队发送；疑似换品的机型需在详情中逐台确认身份。'
        }),
        noticeEl,
        enabledRow,
        el('div', { 'class': 'form-grid' },
          el('div', { 'class': 'form-field' },
            el('div', { 'class': 'field-label-row' },
              el('label', { 'class': 'field-label', for: 'bm-min-qty', text: '最小库存阈值（min_qty）' })
            ),
            minQtyInput,
            el('div', { 'class': 'field-hint', id: 'bm-min-qty-hint', text: '余量 ≥ 该值时视为达标，最小为 1' }),
            minQtyError
          ),
          el('div', { 'class': 'form-field' },
            el('div', { 'class': 'field-label-row' },
              el('label', { 'class': 'field-label', for: 'bm-cooldown', text: '增量提醒冷却时间（秒）' })
            ),
            cooldownInput,
            cooldownHint,
            cooldownError
          )
        ),
        el('div', { 'class': 'settings-section' },
          el('div', { 'class': 'section-title', text: '提醒触发条件' }),
          cCurrent.row,
          cIncrease.row,
          cSoldOut.row,
          cUnmetered.row
        ),
        errorEl
      );

      var cancelBtn = el('button', { type: 'button', 'class': 'btn btn-secondary', text: '取消', onclick: function () { closeModal(); } });
      var submitBtn = el('button', { type: 'submit', 'class': 'btn btn-ink', text: '保存' });
      var foot = el('div', { 'class': 'modal-foot' }, cancelBtn, submitBtn);

      var form = el('form', { id: 'batch-watch-form', novalidate: true }, body, foot);

      function markDirty() { dirty = true; }
      enabledInput.addEventListener('change', markDirty);
      cCurrent.input.addEventListener('change', markDirty);
      cSoldOut.input.addEventListener('change', markDirty);
      cUnmetered.input.addEventListener('change', markDirty);
      cIncrease.input.addEventListener('change', function () {
        markDirty();
        updateCooldownHint();
      });
      minQtyInput.addEventListener('input', function () {
        markDirty();
        clearFieldError(minQtyError);
        minQtyInput.classList.remove('is-invalid');
      });
      cooldownInput.addEventListener('input', function () {
        markDirty();
        clearFieldError(cooldownError);
        cooldownInput.classList.remove('is-invalid');
        updateCooldownHint();
      });

      function setFormDisabled(disabled) {
        $all('input, select, textarea, button', form).forEach(function (c) { c.disabled = disabled; });
        submitBtn.setAttribute('aria-busy', disabled ? 'true' : 'false');
        form.setAttribute('aria-busy', disabled ? 'true' : 'false');
      }

      form.addEventListener('submit', function (ev) {
        ev.preventDefault();
        if (submitting) return;
        clearFieldError(minQtyError);
        clearFieldError(cooldownError);
        minQtyInput.classList.remove('is-invalid');
        cooldownInput.classList.remove('is-invalid');
        errorEl.hidden = true;
        errorEl.textContent = '';

        var minRaw = minQtyInput.value.trim();
        var minQty = /^\d+$/.test(minRaw) ? Number(minRaw) : NaN;
        if (!isFinite(minQty) || Math.floor(minQty) !== minQty || minQty < 1) {
          minQtyError.textContent = '请输入 ≥ 1 的整数';
          minQtyError.hidden = false;
          minQtyInput.classList.add('is-invalid');
          try { minQtyInput.focus(); } catch (e) { /* ignore */ }
          return;
        }
        var cdRaw = cooldownInput.value.trim();
        var cooldown = /^\d+$/.test(cdRaw) ? Number(cdRaw) : NaN;
        if (!isFinite(cooldown) || Math.floor(cooldown) !== cooldown || cooldown < 0) {
          cooldownError.textContent = '请输入 ≥ 0 的整数秒';
          cooldownError.hidden = false;
          cooldownInput.classList.add('is-invalid');
          try { cooldownInput.focus(); } catch (e) { /* ignore */ }
          return;
        }
        var ids = collectSelectedIds();
        if (!ids.length) {
          errorEl.textContent = '已选机型已全部移除，无法保存。';
          errorEl.hidden = false;
          return;
        }
        if (ids.length > BATCH_WATCH_MAX) {
          errorEl.textContent = '每次最多配置 200 台，请减少选择。';
          errorEl.hidden = false;
          return;
        }
        var payload = {
          mode: 'overwrite',
          product_ids: ids,
          enabled: !!enabledInput.checked,
          min_qty: minQty,
          cooldown_s: cooldown,
          notify_current: !!cCurrent.input.checked,
          notify_increase: !!cIncrease.input.checked,
          notify_sold_out: !!cSoldOut.input.checked,
          notify_unmetered: !!cUnmetered.input.checked
        };
        submitting = true;
        state.batchSubmitting = true;
        state.batchModal.busy = true;
        setFormDisabled(true);
        updateBatchBar();
        api('/api/v1/watches/batch', { method: 'PUT', body: payload, timeoutMs: 30000 }).then(function (res) {
          var resp = res.body || {};
          submitting = false;
          state.batchSubmitting = false;
          state.batchModal.busy = false;
          applyBatchWatches(resp.watches);
          closeModal(true);
          removeSubmittedSelection(ids);
          renderAll();
          var updated = (typeof resp.updated_count === 'number' && isFinite(resp.updated_count)) ? resp.updated_count : (Array.isArray(resp.watches) ? resp.watches.length : ids.length);
          var enq = (typeof resp.enqueued_immediate_count === 'number' && isFinite(resp.enqueued_immediate_count)) ? resp.enqueued_immediate_count : 0;
          toast('已更新 ' + updated + ' 台，已加入即时通知队列 ' + enq + ' 条', 'success');
          if (!state.selectedIds.size) restoreFocusAfterBatch();
        }, function (err) {
          submitting = false;
          state.batchSubmitting = false;
          state.batchModal.busy = false;
          setFormDisabled(false);
          updateBatchBar();
          var msg = (err && err.message) || '保存批量监控规则失败，请重试';
          errorEl.textContent = msg;
          errorEl.hidden = false;
          toast(msg, 'error');
          try { submitBtn.focus(); } catch (e) { /* ignore */ }
        });
      });

      dialog.appendChild(head);
      dialog.appendChild(form);

      state.batchModal.open = true;
      state.batchModal.busy = false;
      state.batchModal.sync = function () {
        var sigNow = selectionSig();
        if (sigNow === lastSig) return;
        lastSig = sigNow;
        summaryEl.textContent = summaryText();
        var nNow = state.selectedIds.size;
        if (nNow === 0) {
          noticeEl.hidden = false;
          noticeEl.classList.add('modal-alert-danger');
          noticeEl.textContent = '已选机型已全部移除，无法保存。请关闭弹窗。';
          submitBtn.disabled = true;
        } else if (nNow > BATCH_WATCH_MAX) {
          noticeEl.hidden = false;
          noticeEl.classList.add('modal-alert-danger');
          noticeEl.textContent = '每次最多配置 200 台，请减少选择。';
          submitBtn.disabled = true;
        } else {
          noticeEl.hidden = false;
          noticeEl.classList.remove('modal-alert-danger');
          noticeEl.textContent = '已选机型发生变化，当前将覆盖 ' + nNow + ' 台，请确认后保存。';
          submitBtn.disabled = false;
          submitBtn.textContent = '确认并保存';
        }
      };
    }, {
      label: '统一配置监控',
      triggerEl: triggerEl,
      focusSelector: '#bm-min-qty',
      dirtyCheck: function () { return dirty; },
      onClose: function () {
        if (state.view !== 'products' || !state.selectedIds.size) return;
        var active = document.activeElement;
        if (active && active !== document.body && active.offsetParent !== null) return;
        var btn = dom.batchBar && dom.batchBar.querySelector('[data-focus-key="batch-config"]');
        if (btn && !btn.disabled && typeof btn.focus === 'function') {
          try { btn.focus(); } catch (e) { /* ignore */ }
        }
      }
    });
  }

  /* ------------------------------------------------------------------------
   * Product list rendering (keyed, zero-jump reconciliation)
   * ---------------------------------------------------------------------- */

  function buildSwitch(opts) {
    var input = el('input', { type: 'checkbox', 'aria-label': opts.label || '切换' });
    input.checked = !!opts.checked;
    if (opts.disabled) input.disabled = true;
    if (opts.focusKey) input.setAttribute('data-focus-key', opts.focusKey);
    input.addEventListener('change', function () {
      opts.onChange(input.checked, input);
    });
    return el('label', { 'class': 'switch' + (opts.small ? ' switch-sm' : ''), title: opts.title || opts.label || '' }, input, el('span', { 'class': 'switch-track' }));
  }

  function stockBadgeTitle(p) {
    var parts = [];
    if (p.qty_raw) parts.push('原始文本：' + p.qty_raw);
    if (p.parse_reason) parts.push('说明：' + p.parse_reason);
    if (p.stock_state === 'unmetered') parts.push('未启用定量库存控制，可点击原站核验可购性');
    if (p.stock_state === 'unknown') parts.push('库存状态未知，不会触发有货提醒');
    return parts.join('；');
  }

  function buildStockBadge(p) {
    var st = p.stock_state || 'unknown';
    var cls = 'stock-badge ';
    var children = [el('span', { 'class': 'stock-dot', 'aria-hidden': 'true' })];
    if (st === 'in_stock') {
      cls += 'stock-in-stock';
      children.push(el('span', { text: '有货 ' }));
      children.push(el('span', { 'class': 'stock-num', text: (p.qty === null || p.qty === undefined) ? '?' : String(p.qty) }));
    } else if (st === 'out_of_stock') {
      cls += 'stock-out';
      var outQty = (typeof p.qty === 'number') ? p.qty : 0;
      children.push(el('span', { text: '售罄 ' + outQty }));
    } else if (st === 'unmetered') {
      cls += 'stock-unmetered';
      children.push(el('span', { text: '未标余量' }));
    } else {
      cls += 'stock-unknown';
      children.push(el('span', { text: '状态未知' }));
    }
    return el('span', { 'class': cls, title: stockBadgeTitle(p) }, children);
  }

  function buildActionLink(p, compact) {
    var isBuy = p.stock_state === 'in_stock';
    var cls = 'action-link ' + (isBuy ? 'action-buy' : 'action-view');
    var label = isBuy ? '去抢购' : '原站';
    var a = externalAnchor(p.order_url, cls, label, 'external');
    if (a) {
      a.title = isBuy ? '前往原站下单（新窗口）' : '前往原站查看机型（新窗口）';
      a.setAttribute('data-focus-key', 'order-' + p.id);
      a.addEventListener('click', function (ev) { ev.stopPropagation(); });
      return a;
    }
    return el('span', {
      'class': 'action-link action-disabled',
      title: '下单链接缺失或非 HTTPS，已禁用跳转',
      text: compact ? '不可用' : '链接不可用'
    });
  }

  function productSpecChips(p) {
    var cpuText = p.cpu_text || '未注明';
    var ramText = p.ram_text || formatRam(p.ram_mb) || '—';
    var diskText = p.disk_text || ((p.disk_gb !== null && p.disk_gb !== undefined) ? p.disk_gb + 'GB' : '—');
    var bwText = p.bandwidth_text || getFeatureValue(p, /bandwidth|流量/i) || '—';
    return [
      { k: 'CPU', v: cpuText },
      { k: 'RAM', v: ramText },
      { k: 'DISK', v: diskText },
      { k: 'BW', v: bwText }
    ];
  }

  function buildWatchToggle(p, watchedOn, extraCls) {
    var watchBtn = el('button', {
      type: 'button',
      'class': 'watch-toggle' + (watchedOn ? ' is-on' : '') + (extraCls ? ' ' + extraCls : ''),
      'aria-pressed': watchedOn ? 'true' : 'false',
      'aria-label': (watchedOn ? '关闭 ' : '开启 ') + (p.name || ('#' + p.external_id)) + ' 的监控',
      title: watchedOn ? '已监控 · 点击关闭' : '点击开启监控',
      'data-focus-key': 'watch-' + p.id
    });
    var bellIc = svgIcon('bell');
    if (bellIc) watchBtn.appendChild(bellIc);
    watchBtn.appendChild(el('span', { 'class': 'watch-toggle-label', text: watchedOn ? '已监控' : '监控' }));
    watchBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (watchBtn.disabled) return;
      watchBtn.disabled = true;
      onToggleWatch(p, !watchedOn, watchBtn);
    });
    return watchBtn;
  }

  function buildProductBadges(p, watchedOn) {
    var badges = [];
    if (watchedOn) badges.push(el('span', { 'class': 'badge badge-watched', text: '已监控' }));
    if (p.identity_suspect) badges.push(el('span', { 'class': 'badge badge-danger', text: '疑似换品' }));
    if (p.presence === 'missing') badges.push(el('span', { 'class': 'badge badge-warn', text: '列表中缺席' }));
    else if (p.presence === 'archived') badges.push(el('span', { 'class': 'badge badge-muted', text: '已归档' }));
    else if (p.presence && p.presence !== 'active') badges.push(el('span', { 'class': 'badge badge-muted', text: '状态：' + p.presence }));
    if (p.stale) badges.push(el('span', { 'class': 'badge badge-stale', text: '数据过期' }));
    return badges;
  }

  function buildRow(p) {
    var watchedOn = !!(p.watch && p.watch.enabled);
    var expanded = !!state.expanded[p.id];
    var selected = state.selectedIds.has(Number(p.id));
    var row = el('div', {
      'class': 'product-row product-grid' + (watchedOn ? ' is-watched' : '') + (expanded ? ' is-expanded' : '') + (selected ? ' is-selected' : ''),
      role: 'row',
      dataset: { productId: String(p.id) }
    });

    /* 0) Selection checkbox */
    var selectCell = el('div', { 'class': 'c-select', role: 'cell' }, buildSelectControl(p, 'row'));

    /* 1) Watch toggle */
    var watchBtn = buildWatchToggle(p, watchedOn);
    var watchCell = el('div', { 'class': 'c-watch', role: 'cell' }, watchBtn);

    /* 2) Name + PID + badges + location */
    var meta = el('span', { 'class': 'pid-badge', text: '#' + (p.external_id || p.id) });
    var badges = buildProductBadges(p, watchedOn);

    var locIco = el('span', { 'class': 'loc-ico', 'aria-hidden': 'true' });
    var pinIc = svgIcon('pin');
    if (pinIc) locIco.appendChild(pinIc);

    var productCell = el('div', { 'class': 'c-product', role: 'cell' },
      el('div', { 'class': 'prod-title-wrap' },
        el('span', { 'class': 'prod-name', text: p.name || '（未命名机型）' }),
        meta,
        badges
      ),
      el('div', { 'class': 'prod-loc' }, locIco, el('span', { text: p.location_display || '机房未注明' }))
    );

    /* 3) Spec chips */
    var specsCell = el('div', { 'class': 'c-specs', role: 'cell' });
    productSpecChips(p).forEach(function (s) {
      specsCell.appendChild(el('span', { 'class': 'spec-chip', title: s.k + ' ' + s.v },
        el('span', { 'class': 'spec-k', text: s.k }),
        el('span', { 'class': 'spec-v', text: s.v })
      ));
    });

    /* 4) Price & cycle */
    var priceText = p.price_raw || (p.price_minor !== null && p.price_minor !== undefined ? formatPriceMinor(p.price_minor) : '价格未注明');
    var priceCell = el('div', { 'class': 'c-price', role: 'cell' },
      el('div', { 'class': 'price-main', text: priceText, title: priceText }),
      el('div', { 'class': 'price-cycle', text: priceCycleText(p), title: priceCycleText(p) })
    );

    /* 5) Stock */
    var stockChildren = [buildStockBadge(p)];
    if (p.stale) stockChildren.push(el('span', { 'class': 'stock-sub', text: '数据已过期' }));
    if (p.stock_state === 'unknown' && p.parse_reason) {
      stockChildren.push(el('span', { 'class': 'stock-sub', text: p.parse_reason, title: p.parse_reason }));
    }
    var stockCell = el('div', { 'class': 'c-stock', role: 'cell' }, stockChildren);

    /* 6) Last changed */
    var changedCell = el('div', { 'class': 'c-changed col-changed', role: 'cell' },
      el('div', { 'class': 'changed-rel', text: formatRelative(p.changed_at), dataset: { relTs: p.changed_at || '' } }),
      el('div', { 'class': 'changed-exact', text: formatShanghaiShort(p.changed_at), title: formatShanghai(p.changed_at) })
    );

    /* 7) Actions */
    var expandBtn = el('button', {
      type: 'button',
      'class': 'btn btn-secondary btn-sm expand-btn',
      'aria-label': (expanded ? '收起 ' : '展开 ') + (p.name || '') + ' 详情',
      'aria-expanded': expanded ? 'true' : 'false',
      'aria-controls': 'product-drawer-' + p.id,
      'data-focus-key': 'expand-' + p.id,
      title: expanded ? '收起详情' : '展开完整规格与监控规则',
      text: '详情'
    });
    expandBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      toggleExpand(p);
    });
    var actionCell = el('div', { 'class': 'c-action', role: 'cell' },
      buildActionLink(p, false),
      expandBtn
    );

    appendChildren(row, [selectCell, watchCell, productCell, specsCell, priceCell, stockCell, changedCell, actionCell]);

    row.addEventListener('click', function (ev) {
      if (!ev.target || !ev.target.closest) return;
      if (ev.target.closest('a, button, input, label, select, textarea, .action-link, .product-detail')) return;
      if (ev.shiftKey) shiftSelectProduct(p);
      else normalSelectClick(p);
    });

    return row;
  }

  function buildProductCard(p) {
    var watchedOn = !!(p.watch && p.watch.enabled);
    var expanded = !!state.expanded[p.id];
    var selected = state.selectedIds.has(Number(p.id));
    var stockState = String(p.stock_state || 'unknown').replace(/[^a-z0-9_]/gi, '') || 'unknown';
    var card = el('div', {
      'class': 'product-card card-stock-' + stockState + (watchedOn ? ' is-watched' : '') + (expanded ? ' is-expanded' : '') + (selected ? ' is-selected' : ''),
      role: 'listitem',
      dataset: { productId: String(p.id) }
    });

    /* Header: location pill + name + PID + badges + watch bell */
    var locIco = el('span', { 'class': 'card-loc-ico', 'aria-hidden': 'true' });
    var pinIc = svgIcon('pin');
    if (pinIc) locIco.appendChild(pinIc);
    var locPill = el('span', { 'class': 'card-loc-pill' },
      locIco,
      el('span', { text: p.location_display || p.location_key || '机房未注明' })
    );
    var titleWrap = el('div', { 'class': 'card-title-wrap' },
      el('span', { 'class': 'card-name', text: p.name || '（未命名机型）' }),
      el('span', { 'class': 'pid-badge', text: '#' + (p.external_id || p.id) })
    );
    var badges = buildProductBadges(p, watchedOn);
    var headMain = el('div', { 'class': 'card-head-main' },
      locPill,
      titleWrap,
      badges.length ? el('div', { 'class': 'card-badges' }, badges) : null
    );
    var watchBtn = buildWatchToggle(p, watchedOn, 'card-watch-toggle');
    var selectControl = buildSelectControl(p, 'card');
    var header = el('div', { 'class': 'card-head' }, selectControl, headMain, watchBtn);

    /* Middle: 2×2 compact spec grid */
    var specLabels = ['CPU', 'RAM', '硬盘', '流量'];
    var specGrid = el('div', { 'class': 'card-spec-grid' });
    productSpecChips(p).forEach(function (s, idx) {
      specGrid.appendChild(el('div', { 'class': 'card-spec' },
        el('span', { 'class': 'card-spec-k', text: specLabels[idx] || s.k }),
        el('span', { 'class': 'card-spec-v', text: s.v, title: s.v })
      ));
    });

    /* Bottom: price + cycle | stock badge + detail + order link */
    var priceText = p.price_raw || (p.price_minor !== null && p.price_minor !== undefined ? formatPriceMinor(p.price_minor) : '价格未注明');
    var priceBox = el('div', { 'class': 'card-price' },
      el('div', { 'class': 'price-main', text: priceText, title: priceText }),
      el('div', { 'class': 'price-cycle', text: priceCycleText(p), title: priceCycleText(p) })
    );
    var stockChildren = [buildStockBadge(p)];
    if (p.stale) stockChildren.push(el('span', { 'class': 'stock-sub', text: '数据已过期' }));
    if (p.stock_state === 'unknown' && p.parse_reason) {
      stockChildren.push(el('span', { 'class': 'stock-sub', text: p.parse_reason, title: p.parse_reason }));
    }
    var stockBox = el('div', { 'class': 'card-stock-box' }, stockChildren);

    var detailBtn = el('button', {
      type: 'button',
      'class': 'btn btn-secondary btn-sm card-detail-btn expand-btn',
      'aria-expanded': expanded ? 'true' : 'false',
      'aria-controls': 'product-drawer-' + p.id,
      'aria-label': (expanded ? '收起 ' : '展开 ') + (p.name || '') + ' 详情',
      'data-focus-key': 'expand-' + p.id,
      title: expanded ? '收起详情' : '展开完整规格与监控规则',
      text: '详情'
    });
    detailBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      toggleExpand(p);
    });

    var isBuy = p.stock_state === 'in_stock';
    var orderCls = 'action-link card-order-link ' + (isBuy ? 'action-buy' : 'action-view');
    var orderLink = externalAnchor(p.order_url, orderCls, 'Order Now ↗', null);
    if (orderLink) {
      orderLink.title = isBuy ? '前往原站下单（新窗口）' : '前往原站查看机型（新窗口）';
      orderLink.setAttribute('data-focus-key', 'order-' + p.id);
      orderLink.addEventListener('click', function (ev) { ev.stopPropagation(); });
    } else {
      orderLink = el('span', {
        'class': 'action-link action-disabled',
        title: '下单链接缺失或非 HTTPS，已禁用跳转',
        text: 'Order Now 不可用'
      });
    }

    var footer = el('div', { 'class': 'card-foot' },
      priceBox,
      el('div', { 'class': 'card-actions' }, stockBox, detailBtn, orderLink)
    );

    appendChildren(card, [header, specGrid, footer]);

    card.addEventListener('click', function (ev) {
      if (!ev.target || !ev.target.closest) return;
      if (ev.target.closest('a, button, input, label, select, textarea, .action-link, .product-detail')) return;
      if (ev.shiftKey) shiftSelectProduct(p);
      else normalSelectClick(p);
    });

    return card;
  }

  function rowSignature(p) {
    var w = p.watch;
    var watchSig = w ? [
      w.enabled, w.min_qty, w.notify_current, w.notify_increase, w.notify_sold_out, w.notify_unmetered, w.cooldown_s
    ].join(',') : '';
    return JSON.stringify([
      p.name, p.external_id, p.location_display, p.location_key, p.stock_state, p.qty, p.qty_raw,
      p.parse_reason, p.price_raw, p.price_minor, p.currency, p.cycle, p.cycle_raw, p.cpu_text,
      p.ram_text, p.disk_text, p.bandwidth_text, p.ram_mb, p.disk_gb, p.revision, p.identity_suspect,
      p.presence, p.stale, p.order_url, p.changed_at, p.slug,
      watchSig,
      state.selectedIds.has(Number(p.id))
    ]);
  }

  function captureFocusKey() {
    var active = document.activeElement;
    if (!active || typeof active.getAttribute !== 'function') return null;
    var key = active.getAttribute('data-focus-key');
    return key || null;
  }

  function restoreFocusKey(key) {
    if (!key) return;
    var target = document.querySelector('[data-focus-key="' + String(key).replace(/"/g, '\\"') + '"]');
    if (target && typeof target.focus === 'function') {
      try { target.focus(); } catch (e) { /* ignore */ }
    }
  }

  function attachDetailToNode(node, detail, isCard) {
    if (!node || !detail) return;
    if (isCard) {
      if (detail.parentNode !== node) node.appendChild(detail);
    } else if (node.parentNode && detail.previousElementSibling !== node) {
      node.parentNode.insertBefore(detail, node.nextSibling);
    }
  }

  function toggleExpand(p) {
    var id = p.id;
    var node = state.rowNodes[id];
    if (!node) {
      var found = dom.productList ? dom.productList.querySelector('[data-product-id="' + String(id) + '"]') : null;
      if (found) node = found;
    }
    var isCard = !!(node && node.classList && node.classList.contains('product-card'));
    var detail = state.detailNodes[id];
    if (state.expanded[id]) {
      delete state.expanded[id];
      if (node) {
        node.classList.remove('is-expanded');
        var eb = node.querySelector('.expand-btn');
        if (eb) {
          eb.setAttribute('aria-expanded', 'false');
          var lbl = eb.getAttribute('aria-label') || '';
          eb.setAttribute('aria-label', lbl.replace(/^收起/, '展开'));
          eb.title = '展开完整规格与监控规则';
        }
      }
      if (detail) detail.hidden = true;
    } else {
      state.expanded[id] = true;
      if (node) {
        node.classList.add('is-expanded');
        var eb2 = node.querySelector('.expand-btn');
        if (eb2) {
          eb2.setAttribute('aria-expanded', 'true');
          var lbl2 = eb2.getAttribute('aria-label') || '';
          eb2.setAttribute('aria-label', lbl2.replace(/^展开/, '收起'));
          eb2.title = '收起详情';
        }
      }
      if (!detail) {
        detail = buildDetailEl(p);
        state.detailNodes[id] = detail;
      }
      detail.hidden = false;
      attachDetailToNode(node, detail, isCard);
      updateDetailDynamic(detail, p);
      var box = detail.querySelector('[data-detail-events]');
      if (box) renderDetailEventsInto(box, p);
    }
  }

  function buildSpecItems(p) {
    var feats = (Array.isArray(p.features) ? p.features : []).filter(function (f) {
      return f && typeof f === 'object';
    });
    var items = feats.map(function (f) {
      var label = (f.label === null || f.label === undefined || f.label === '') ? '未命名项' : String(f.label);
      var raw = (f.value === null || f.value === undefined) ? '' : String(f.value).trim();
      var missing = raw === '';
      return { label: label, value: missing ? '未注明' : raw, missing: missing };
    });
    if (!items.length) {
      if (p.cpu_text) items.push({ label: 'CPU', value: String(p.cpu_text), missing: false });
      if (p.ram_text || p.ram_mb) items.push({ label: 'RAM', value: String(p.ram_text || (p.ram_mb + 'MB')), missing: false });
      if (p.disk_text || p.disk_gb) items.push({ label: 'Hard drive', value: String(p.disk_text || (p.disk_gb + 'GB')), missing: false });
      if (p.bandwidth_text) items.push({ label: 'Bandwidth', value: String(p.bandwidth_text), missing: false });
    }
    var locIdx = -1;
    for (var i = 0; i < items.length; i++) {
      if (/location|机房/i.test(items[i].label)) { locIdx = i; break; }
    }
    if (locIdx === -1) {
      var locVal = (p.location_display || p.location_key || '').toString().trim();
      items.push({
        label: 'Location',
        value: locVal || '机房未注明',
        missing: !locVal,
        isLocation: true
      });
    } else {
      items[locIdx].isLocation = true;
    }
    var hasBackup = items.some(function (it) { return /backup|snapshot|快照|备份/i.test(it.label); });
    if (!hasBackup) {
      items.push({ label: 'Backup/Snapshot', value: '未注明', missing: true });
    }
    return items;
  }

  function watchRuleSummary(w) {
    if (!w) return '未设置监控规则（可在左侧铃铛快速开启）';
    var parts = [];
    parts.push(w.enabled ? '监控已开启' : '监控已停用');
    parts.push('阈值 ≥ ' + ((w.min_qty !== undefined && w.min_qty !== null) ? w.min_qty : 1));
    if (w.notify_current) parts.push('首次有货提醒');
    if (w.notify_increase) parts.push('增量提醒');
    if (w.notify_sold_out) parts.push('售罄提醒');
    if (w.notify_unmetered) parts.push('未标余量提醒');
    var cd = (w.cooldown_s !== undefined && w.cooldown_s !== null) ? w.cooldown_s : 1800;
    parts.push('冷却 ' + (cd >= 60 ? Math.round(cd / 60) + ' 分钟' : cd + ' 秒'));
    return parts.join(' · ');
  }

  function buildDetailEl(p) {
    var detail = el('div', {
      'class': 'product-detail',
      role: 'region',
      'aria-label': (p.name || '机型') + ' 详情',
      id: 'product-drawer-' + p.id,
      dataset: { detailFor: String(p.id) }
    });
    detail.addEventListener('click', function (ev) { ev.stopPropagation(); });
    detail.appendChild(buildDetailContent(p));
    return detail;
  }

  function buildDetailContent(p) {
    var card = el('div', { 'class': 'drawer-card' });

    /* ---- Left column: full specs, meta, notes ---- */
    var left = el('div', { 'class': 'drawer-col' });
    left.appendChild(el('div', { 'class': 'drawer-title', text: '完整规格明细' }));

    var specGrid = el('div', { 'class': 'spec-grid' });
    buildSpecItems(p).forEach(function (it) {
      var valueNode = el('span', { 'class': 'spec-value' + (it.missing ? ' is-missing' : ''), text: it.value });
      var valueWrap;
      if (it.isLocation) {
        valueWrap = el('div', { 'class': 'spec-value-row' }, valueNode);
        var dcLink = buildDataCentersLink('dc-inline-link', null);
        if (dcLink) {
          dcLink.setAttribute('data-focus-key', 'dc-detail-' + p.id);
          valueWrap.appendChild(dcLink);
        }
      } else {
        valueWrap = valueNode;
      }
      specGrid.appendChild(el('div', { 'class': 'spec-item' + (it.isLocation ? ' spec-item-location' : '') },
        el('span', { 'class': 'spec-label', text: it.label }),
        valueWrap
      ));
    });
    left.appendChild(specGrid);

    var meta = el('div', { 'class': 'detail-meta' });
    meta.appendChild(el('span', { 'class': 'meta-chip' }, '首次发现 ', el('strong', { 'class': 'mono', text: formatShanghai(p.first_seen_at) })));
    meta.appendChild(el('span', { 'class': 'meta-chip' }, '最近出现 ', el('strong', { 'class': 'mono', text: formatShanghai(p.last_seen_at) })));
    meta.appendChild(el('span', { 'class': 'meta-chip' }, '数据版本 ', el('strong', { 'class': 'mono', text: 'r' + ((p.revision === null || p.revision === undefined) ? '—' : p.revision) })));
    if (p.qty_raw) meta.appendChild(el('span', { 'class': 'meta-chip' }, '原始余量 ', el('strong', { 'class': 'mono', text: p.qty_raw })));
    if (p.last_numeric_qty !== null && p.last_numeric_qty !== undefined) {
      meta.appendChild(el('span', { 'class': 'meta-chip' }, '最近数字余量 ', el('strong', { 'class': 'mono', text: String(p.last_numeric_qty) })));
    }
    if (p.slug) meta.appendChild(el('span', { 'class': 'meta-chip' }, '下单路径 ', el('strong', { 'class': 'mono', text: p.slug })));
    left.appendChild(meta);

    var notes = (Array.isArray(p.notes) ? p.notes : []).map(function (n) {
      return (n === null || n === undefined) ? '' : String(n).trim();
    }).filter(function (n) { return n !== ''; });
    if (notes.length || p.parse_reason) {
      var noteIco = el('span', { 'class': 'note-ico', 'aria-hidden': 'true' });
      var ni = svgIcon('alert');
      if (ni) noteIco.appendChild(ni);
      var noteList = el('div', { 'class': 'notes-list' });
      notes.forEach(function (n) {
        noteList.appendChild(el('div', { text: n }));
      });
      if (p.parse_reason) noteList.appendChild(el('div', { text: '解析说明：' + p.parse_reason }));
      left.appendChild(el('div', { 'class': 'notes-callout' }, noteIco, noteList));
    }

    if (p.identity_suspect) {
      var confirmBtn = el('button', {
        type: 'button',
        'class': 'btn btn-warn btn-sm',
        text: '重新确认机型身份（非换品）',
        onclick: function (ev) { confirmIdentity(p, ev.currentTarget); }
      });
      left.appendChild(el('div', { 'class': 'identity-box' },
        el('strong', { text: '疑似换品，请重新确认' }),
        el('span', { text: '该 PID 的机型名称与下单路径同时发生改变，系统已暂停该机型的通知。请核对原站页面，确认仍是同一机型后点击下方按钮恢复。' }),
        el('div', { 'class': 'watch-rule-actions' }, confirmBtn)
      ));
    }

    /* ---- Right column: watch rule + mini timeline + order ---- */
    var right = el('div', { 'class': 'drawer-col' });
    right.appendChild(el('div', { 'class': 'drawer-title', text: '监控规则' }));

    var w = p.watch;
    var detailSwitch = buildSwitch({
      checked: !!(w && w.enabled),
      small: true,
      label: '启用 ' + (p.name || '机型') + ' 监控',
      title: '快速启停监控',
      focusKey: 'dwatch-' + p.id,
      onChange: function (checked, input) {
        input.disabled = true;
        onToggleWatch(p, checked, input);
      }
    });
    var ruleBtn = el('button', {
      type: 'button',
      'class': 'btn btn-secondary btn-sm',
      'data-focus-key': 'rule-' + p.id,
      text: w ? '配置规则' : '设置规则',
      onclick: function (ev) { openWatchModal(p, ev.currentTarget); }
    });
    right.appendChild(el('div', { 'class': 'watch-rule-card' },
      el('div', { 'class': 'watch-rule-text', text: watchRuleSummary(w) }),
      el('div', { 'class': 'watch-rule-actions' },
        el('span', { 'class': 'watch-rule-switch' }, detailSwitch, el('span', { 'class': 'muted', text: (w && w.enabled) ? '监控中' : '未启用' })),
        ruleBtn
      )
    ));

    right.appendChild(el('div', { 'class': 'drawer-title', text: '最近库存变动（最多 5 条）' }));
    var eventsBox = el('div', { 'class': 'detail-events', dataset: { detailEvents: String(p.id) } });
    right.appendChild(eventsBox);
    renderDetailEventsInto(eventsBox, p);
    right.appendChild(el('div', { 'class': 'drawer-timeline-bar' },
      el('button', {
        type: 'button',
        'class': 'btn btn-secondary btn-sm timeline-jump-btn',
        'data-focus-key': 'timeline-' + p.id,
        text: '查看完整时间线 →',
        onclick: function (ev) {
          ev.stopPropagation();
          jumpToProductTimeline(p);
        }
      })
    ));

    var orderBar = el('div', { 'class': 'drawer-order-bar' });
    var orderAnchor = externalAnchor(p.order_url, 'btn btn-ink btn-sm', '前往官网下单', 'external');
    if (orderAnchor) {
      orderAnchor.setAttribute('data-focus-key', 'dorder-' + p.id);
      orderBar.appendChild(orderAnchor);
    } else {
      orderBar.appendChild(el('span', { 'class': 'order-disabled-note', text: '下单链接缺失或非 HTTPS，已禁用跳转' }));
    }
    right.appendChild(orderBar);

    card.appendChild(left);
    card.appendChild(right);
    return card;
  }

  function updateDetailDynamic(detail, p) {
    if (!detail || !p) return;
    var textEl = detail.querySelector('.watch-rule-text');
    if (textEl) textEl.textContent = watchRuleSummary(p.watch);
    var swWrap = detail.querySelector('.watch-rule-switch');
    if (swWrap) {
      var input = swWrap.querySelector('input[type="checkbox"]');
      if (input) input.checked = !!(p.watch && p.watch.enabled);
      var lbl = swWrap.querySelector('.muted');
      if (lbl) lbl.textContent = (p.watch && p.watch.enabled) ? '监控中' : '未启用';
    }
    var ruleBtn = detail.querySelector('[data-focus-key="rule-' + p.id + '"]');
    if (ruleBtn) ruleBtn.textContent = p.watch ? '配置规则' : '设置规则';
  }

  function syncCurrentPageItems(pageItems) {
    state.currentPageItems = pageItems || [];
    var sig = state.currentPageItems.map(function (p) { return String(p.id); }).join(',');
    if (sig !== state.selectPageSig) {
      state.selectPageSig = sig;
      state.selectAnchorId = null;
    }
  }

  function renderProducts() {
    if (!dom.productList) return;
    var data = state.data;
    var view = effectiveProductView();
    var isCard = view === 'card';
    renderProductViewToggle();
    if (dom.productHead) dom.productHead.hidden = isCard;
    dom.productList.setAttribute('role', isCard ? 'list' : 'table');
    dom.productList.setAttribute('aria-label', isCard ? '机型卡片' : '机型列表');
    dom.productList.classList.toggle('is-card-view', isCard);

    if (!data) {
      dom.productList.replaceChildren();
      state.rowNodes = {};
      state.rowSigs = {};
      state.lastListKey = '';
      syncCurrentPageItems([]);
      if (dom.resultCount) dom.resultCount.textContent = '—';
      if (dom.pagerProducts) { dom.pagerProducts.hidden = true; dom.pagerProducts.replaceChildren(); }
      if (state.connected) {
        renderEmptyState('正在加载机型数据…', '首次数据加载中，请稍候。', []);
      } else {
        renderEmptyState(
          '无法连接到后端服务',
          state.disconnectMessage || '请确认后端服务已启动，然后重试。',
          [{ label: '立即重试', cls: 'btn btn-ink btn-sm', onClick: function () { fetchProducts(); } }]
        );
      }
      updateBatchBar();
      return;
    }

    var filtered = getFilteredProducts();
    var total = (data.products || []).length;
    if (dom.resultCount) dom.resultCount.textContent = '显示 ' + filtered.length + ' / ' + total + ' 款机型';

    var pageSize = effectivePageSize('products');
    var meta = pagerMetaClient(filtered.length, state.pagers.products.page, pageSize);
    state.pagers.products.page = meta.page;
    var pageItems = pageSize === 0 ? filtered : filtered.slice((meta.page - 1) * pageSize, meta.page * pageSize);
    syncCurrentPageItems(pageItems);

    renderPager(dom.pagerProducts, 'products', meta, {
      ariaLabel: '机型列表分页',
      onPage: function (p) { handleListPageChange('products', p); },
      onPageSize: function (s) { handleListPageSizeChange('products', s); }
    });

    if (!filtered.length) {
      dom.productList.replaceChildren();
      state.rowNodes = {};
      state.rowSigs = {};
      state.lastListKey = '';
      if (total === 0) {
        renderEmptyState(
          '暂无产品数据',
          '尚未获取到有效机型快照。可点击「立即检查」触发一次抓取，或等待定时采集完成。',
          [{ label: '立即检查', cls: 'btn btn-ink btn-sm', onClick: manualRefresh }]
        );
      } else {
        renderEmptyState(
          '没有符合筛选条件的机型',
          '尝试调整搜索关键词或筛选条件。',
          [{ label: '清除全部筛选', cls: 'btn btn-secondary btn-sm', onClick: resetFilters }]
        );
      }
      updateBatchBar();
      return;
    }

    if (dom.productEmpty) {
      dom.productEmpty.hidden = true;
      dom.productEmpty.replaceChildren();
    }

    var listKey = JSON.stringify([
      view,
      meta.page,
      pageSize,
      pageItems.map(function (p) { return p.id; }),
      state.filters.stock, state.filters.location, state.filters.cycle, state.filters.sort, state.filters.watched, state.filters.q.trim()
    ]);
    var focusKey = captureFocusKey();

    function buildNode(p) {
      return isCard ? buildProductCard(p) : buildRow(p);
    }

    function ensureDetail(p) {
      var detail = state.detailNodes[p.id];
      if (!detail) {
        detail = buildDetailEl(p);
        state.detailNodes[p.id] = detail;
      } else {
        updateDetailDynamic(detail, p);
      }
      detail.hidden = false;
      return detail;
    }

    if (listKey !== state.lastListKey) {
      /* Full rebuild on filter/sort/page/view change; reuse expanded drawer DOM nodes */
      var frag = document.createDocumentFragment();
      var newRowNodes = {};
      var newRowSigs = {};
      pageItems.forEach(function (p) {
        var node = buildNode(p);
        var sig = rowSignature(p);
        newRowNodes[p.id] = node;
        newRowSigs[p.id] = sig;
        frag.appendChild(node);
        if (state.expanded[p.id]) {
          var detail = ensureDetail(p);
          if (isCard) {
            node.appendChild(detail);
          } else {
            frag.appendChild(detail);
          }
        }
      });
      state.rowNodes = newRowNodes;
      state.rowSigs = newRowSigs;
      state.lastListKey = listKey;
      dom.productList.replaceChildren(frag);
      restoreFocusKey(focusKey);
      updateBatchBar();
      return;
    }

    /* Same list: patch changed rows/cards only, keep expanded drawers untouched */
    pageItems.forEach(function (p) {
      var sig = rowSignature(p);
      var node = state.rowNodes[p.id];
      if (node && node.isConnected && state.rowSigs[p.id] === sig) {
        applySelectionToNode(node, p);
        if (state.expanded[p.id]) {
          var d0 = state.detailNodes[p.id];
          attachDetailToNode(node, d0, isCard);
          updateDetailDynamic(d0, p);
        }
        return;
      }
      var activeKey = captureFocusKey();
      var newNode = buildNode(p);
      if (node && node.parentNode) {
        node.parentNode.replaceChild(newNode, node);
      } else {
        dom.productList.appendChild(newNode);
      }
      state.rowNodes[p.id] = newNode;
      state.rowSigs[p.id] = sig;
      if (state.expanded[p.id]) {
        var detail2 = ensureDetail(p);
        attachDetailToNode(newNode, detail2, isCard);
      }
      restoreFocusKey(activeKey);
    });

    /* Remove nodes that vanished (e.g. product removed or page changed) while preserving order */
    Object.keys(state.rowNodes).forEach(function (idKey) {
      var exists = pageItems.some(function (p) { return String(p.id) === idKey; });
      if (!exists) {
        var r = state.rowNodes[idKey];
        if (r && r.parentNode) r.parentNode.removeChild(r);
        delete state.rowNodes[idKey];
        delete state.rowSigs[idKey];
      }
    });
    updateBatchBar();
  }

  function renderEmptyState(title, text, actions) {
    if (!dom.productEmpty) return;
    dom.productEmpty.hidden = false;
    dom.productEmpty.replaceChildren();
    var iconWrap = el('div', { 'class': 'empty-icon', 'aria-hidden': 'true' });
    var ic = svgIcon(title.indexOf('连接') !== -1 ? 'alert' : 'inbox');
    if (ic) iconWrap.appendChild(ic);
    var actionWrap = null;
    if (actions && actions.length) {
      actionWrap = el('div', { 'class': 'empty-actions' });
      actions.forEach(function (a) {
        actionWrap.appendChild(el('button', {
          type: 'button',
          'class': a.cls,
          text: a.label,
          onclick: a.onClick
        }));
      });
    }
    appendChildren(dom.productEmpty, [
      iconWrap,
      el('div', { 'class': 'empty-title', text: title }),
      el('div', { 'class': 'empty-text', text: text }),
      actionWrap
    ]);
  }

  /* ------------------------------------------------------------------------
   * Stock event formatting & lazy mini timeline
   * ---------------------------------------------------------------------- */

  function parseSnapshot(v) {
    if (v && typeof v === 'object') return v;
    if (typeof v === 'string' && v.trim() !== '') {
      try {
        var parsed = JSON.parse(v);
        return (parsed && typeof parsed === 'object') ? parsed : {};
      } catch (e) {
        return {};
      }
    }
    return {};
  }

  function isPrimitive(v) {
    return v === null || typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean';
  }

  function fmtPrim(v) {
    if (v === null || v === undefined) return '—';
    if (typeof v === 'boolean') return v ? '是' : '否';
    return String(v);
  }

  function eventKindLabel(kind) {
    if (!kind) return '未知变动';
    return EVENT_KIND_LABELS[kind] || String(kind);
  }

  function eventKindClass(kind) {
    return 'kind-' + String(kind || 'unknown').replace(/[^a-z0-9_]/gi, '');
  }

  function summarizeEventParts(ev) {
    var before = parseSnapshot(ev && ev.before);
    var after = parseSnapshot(ev && ev.after);
    var groups = [];

    function stateText(o) {
      if (!o || !o.stock_state) return '—';
      return STOCK_LABELS[o.stock_state] || String(o.stock_state);
    }
    function qtyText(o) {
      if (!o || o.qty === null || o.qty === undefined) return stateText(o);
      return String(o.qty);
    }

    var hasQty = ('qty' in before) || ('qty' in after);
    var hasState = ('stock_state' in before) || ('stock_state' in after);
    if (hasQty || hasState) {
      var bTxt = hasQty ? qtyText(before) : stateText(before);
      var aTxt = hasQty ? qtyText(after) : stateText(after);
      if (bTxt !== aTxt) {
        groups.push({ label: '库存', before: bTxt, after: aTxt, cls: 'is-new' });
      } else if (before.stock_state !== after.stock_state && after.stock_state) {
        groups.push({ label: '状态', before: stateText(before), after: stateText(after), cls: 'is-new' });
      }
    }
    if (('price_raw' in after) && before.price_raw !== after.price_raw) {
      groups.push({ label: '价格', before: before.price_raw || '—', after: after.price_raw || '—', cls: 'is-price' });
    }
    if (('cycle_raw' in after) && before.cycle_raw !== after.cycle_raw) {
      groups.push({ label: '周期', before: before.cycle_raw || '—', after: after.cycle_raw || '—', cls: 'is-price' });
    }
    if (('name' in after) && before.name !== after.name) {
      groups.push({ label: '名称', before: before.name || '—', after: after.name || '—', cls: 'is-price' });
    }
    if (('location_display' in after) && before.location_display !== after.location_display) {
      groups.push({ label: '机房', before: before.location_display || '—', after: after.location_display || '—', cls: 'is-price' });
    }
    if (('slug' in after) && before.slug !== after.slug && groups.length === 0) {
      groups.push({ label: '下单路径', before: before.slug || '—', after: after.slug || '—', cls: 'is-price' });
    }
    if (!groups.length) {
      var skip = { qty: 1, stock_state: 1, price_raw: 1, cycle_raw: 1, name: 1, location_display: 1, slug: 1 };
      var keys = Object.keys(after);
      for (var i = 0; i < keys.length && groups.length < 4; i++) {
        var k = keys[i];
        if (skip[k] || !isPrimitive(after[k])) continue;
        if (JSON.stringify(before[k]) !== JSON.stringify(after[k])) {
          groups.push({ label: k, before: fmtPrim(before[k]), after: fmtPrim(after[k]), cls: '' });
        }
      }
    }
    return groups;
  }

  function summarizeEvent(ev) {
    var groups = summarizeEventParts(ev);
    if (groups.length) {
      return groups.map(function (g) { return g.label + ' ' + g.before + ' → ' + g.after; }).join(' · ');
    }
    return EVENT_KIND_FALLBACK[ev && ev.kind] || '无额外字段变化';
  }

  function renderDetailEventsInto(container, p) {
    var key = p.id + ':' + p.revision;
    var entry = state.detailEvents[key];
    if (!entry) {
      entry = { loading: true, error: '', events: [] };
      state.detailEvents[key] = entry;
      fillDetailEvents(container, entry, p);
      api('/api/v1/events?product_id=' + encodeURIComponent(p.id) + '&limit=5')
        .then(function (res) {
          var body = res.body || {};
          entry.loading = false;
          entry.events = Array.isArray(body.events) ? body.events : [];
          entry.error = '';
        }, function (err) {
          entry.loading = false;
          entry.error = err.message || '加载失败';
        })
        .then(function () {
          var boxes = $all('[data-detail-events]');
          for (var i = 0; i < boxes.length; i++) {
            var box = boxes[i];
            var pid = parseInt(box.getAttribute('data-detail-events'), 10);
            var prod = findProduct(pid);
            if (prod && (prod.id + ':' + prod.revision) === key) {
              fillDetailEvents(box, entry, prod);
            }
          }
        });
      return;
    }
    fillDetailEvents(container, entry, p);
  }

  function fillDetailEvents(container, entry, p) {
    container.replaceChildren();
    if (entry.loading) {
      var sk = el('div', { 'class': 'mini-skeleton', 'aria-label': '正在加载最近变动' });
      sk.appendChild(el('div', { 'class': 'skeleton-line shimmer' }));
      var l2 = el('div', { 'class': 'skeleton-line shimmer' });
      l2.style.width = '82%';
      sk.appendChild(l2);
      var l3 = el('div', { 'class': 'skeleton-line shimmer' });
      l3.style.width = '64%';
      sk.appendChild(l3);
      container.appendChild(sk);
      return;
    }
    if (entry.error) {
      container.appendChild(el('div', { 'class': 'detail-error' },
        '加载变动记录失败：' + entry.error + ' ',
        el('button', {
          type: 'button',
          'class': 'btn btn-secondary btn-sm',
          text: '重试',
          onclick: function () {
            if (p) {
              delete state.detailEvents[p.id + ':' + p.revision];
              renderDetailEventsInto(container, p);
            }
          }
        })
      ));
      return;
    }
    if (!entry.events.length) {
      container.appendChild(el('div', { 'class': 'detail-empty', text: '暂无库存变动记录' }));
      return;
    }
    entry.events.slice(0, 5).forEach(function (ev) {
      var kind = (ev && ev.kind) ? String(ev.kind) : '';
      container.appendChild(el('div', { 'class': 'mini-event' },
        el('span', { 'class': 'mini-event-dot ' + eventKindClass(kind), 'aria-hidden': 'true' }),
        el('span', { 'class': 'badge kind-badge mini-event-kind ' + eventKindClass(kind), text: eventKindLabel(kind) }),
        el('span', { 'class': 'mini-event-main', text: summarizeEvent(ev) }),
        el('span', { 'class': 'mini-event-time', text: formatShanghaiShort(ev && ev.observed_at), title: formatShanghai(ev && ev.observed_at) })
      ));
    });
  }

  /* ------------------------------------------------------------------------
   * Watch rule mutations & modal
   * ---------------------------------------------------------------------- */

  function watchPayloadFrom(w, overrides) {
    var base = w || DEFAULT_WATCH;
    var payload = {
      enabled: !!base.enabled,
      min_qty: (typeof base.min_qty === 'number' && base.min_qty >= 1) ? base.min_qty : 1,
      notify_current: base.notify_current !== undefined ? !!base.notify_current : true,
      notify_increase: !!base.notify_increase,
      notify_sold_out: !!base.notify_sold_out,
      notify_unmetered: !!base.notify_unmetered,
      cooldown_s: (typeof base.cooldown_s === 'number' && base.cooldown_s >= 0) ? base.cooldown_s : 1800,
      acknowledge_identity: false
    };
    if (overrides) {
      var keys = Object.keys(overrides);
      for (var i = 0; i < keys.length; i++) payload[keys[i]] = overrides[keys[i]];
    }
    return payload;
  }

  function onToggleWatch(p, checked, input) {
    if (state.batchSubmitting) {
      if (input) {
        input.disabled = false;
        if (input.tagName === 'INPUT') input.checked = !checked;
      }
      toast('批量配置提交中，请稍候', 'warning');
      return;
    }
    var payload = watchPayloadFrom(p.watch, { enabled: !!checked });
    if (input) input.disabled = true;
    api('/api/v1/products/' + encodeURIComponent(p.id) + '/watch', { method: 'PUT', body: payload })
      .then(function (res) {
        var body = res.body || {};
        p.watch = body.watch || Object.assign({}, payload);
        var ov = {};
        ov[Number(p.id)] = p.watch;
        recordWatchOverrides(ov);
        if (payload.enabled) {
          if (body.enqueued_immediate) {
            toast('已开启监控，当前有货提醒已入队发送', 'success');
          } else if (state.data && state.data.smtp_configured === false) {
            toast('已开启监控；尚未配置通知邮箱，提醒暂不会发送', 'warning');
          } else {
            toast('已开启监控', 'success');
          }
        } else {
          toast('已关闭监控（历史记录保留）', 'info');
        }
        renderAll();
      }, function (err) {
        if (input) {
          input.checked = !checked;
          input.disabled = false;
        }
        toast(err.message || '保存监控状态失败', 'error');
      });
  }

  function confirmIdentity(p, btn) {
    if (state.batchSubmitting) {
      toast('批量配置提交中，请稍候', 'warning');
      return;
    }
    if (btn) btn.disabled = true;
    var payload = watchPayloadFrom(p.watch, {
      enabled: !!(p.watch && p.watch.enabled),
      acknowledge_identity: true
    });
    api('/api/v1/products/' + encodeURIComponent(p.id) + '/watch', { method: 'PUT', body: payload })
      .then(function (res) {
        var body = res.body || {};
        if (body.watch) p.watch = body.watch;
        var ov = {};
        ov[Number(p.id)] = p.watch;
        recordWatchOverrides(ov);
        p.identity_suspect = false;
        toast('已重新确认机型身份' + (p.watch && p.watch.enabled ? '，监控通知已恢复' : ''), 'success');
        renderAll();
      }, function (err) {
        if (btn) btn.disabled = false;
        toast(err.message || '确认失败，请稍后重试', 'error');
      });
  }

  function openWatchModal(p, triggerEl) {
    if (state.batchSubmitting) {
      toast('批量配置提交中，请稍候', 'warning');
      return;
    }
    var w = p.watch || DEFAULT_WATCH;
    openModal(function (dialog) {
      var head = el('div', { 'class': 'modal-head' },
        el('div', null,
          el('div', { 'class': 'modal-title', text: '监控规则设置' }),
          el('div', {
            'class': 'modal-sub',
            text: (p.name || '未命名机型') + ' · #' + (p.external_id || p.id) + (p.location_display ? ' · ' + p.location_display : '')
          })
        ),
        el('button', { type: 'button', 'class': 'modal-close', 'aria-label': '关闭', text: '×', onclick: function () { closeModal(); } })
      );

      var enabledInput = el('input', { type: 'checkbox', id: 'wm-enabled' });
      enabledInput.checked = w.enabled !== undefined ? !!w.enabled : false;
      var enabledRow = el('label', { 'class': 'check-row' },
        enabledInput,
        el('span', null,
          el('strong', { text: '启用监控' }),
          el('small', { text: '关闭仅停用规则，不删除历史记录' })
        )
      );

      var minQtyInput = el('input', {
        type: 'number', id: 'wm-min-qty', 'class': 'input', min: '1', step: '1', inputmode: 'numeric'
      });
      minQtyInput.value = String((typeof w.min_qty === 'number' && w.min_qty >= 1) ? w.min_qty : 1);

      var cooldownInput = el('input', {
        type: 'number', id: 'wm-cooldown', 'class': 'input', min: '0', step: '30', inputmode: 'numeric'
      });
      cooldownInput.value = String((typeof w.cooldown_s === 'number' && w.cooldown_s >= 0) ? w.cooldown_s : 1800);

      function makeCheck(id, label, desc, checked) {
        var input = el('input', { type: 'checkbox', id: id });
        input.checked = !!checked;
        var row = el('label', { 'class': 'check-row' }, input, el('span', null,
          el('strong', { text: label }),
          desc ? el('small', { text: desc }) : null
        ));
        return { input: input, row: row };
      }

      var cCurrent = makeCheck('wm-notify-current', '当前有货立即提醒',
        '启用监控时若当前已满足有货条件，立即补发 1 封提醒（默认开启）',
        w.notify_current !== undefined ? w.notify_current : true);
      var cIncrease = makeCheck('wm-notify-increase', '库存继续增加时提醒',
        '有货后余量继续上升时再次提醒，受冷却时间限制（默认关闭）',
        !!w.notify_increase);
      var cSoldOut = makeCheck('wm-notify-soldout', '售罄时提醒',
        '库存从有货变为 0 时发送售罄通知（默认关闭）',
        !!w.notify_sold_out);
      var cUnmetered = makeCheck('wm-notify-unmetered', '转为未标余量时提醒',
        '从明确售罄变为未标余量（可购窗口打开）时提醒（默认关闭）',
        !!w.notify_unmetered);
      var cAck = makeCheck('wm-ack-identity', '我已核对原站，确认未换品',
        '勾选后解除“疑似换品”暂停状态并恢复通知',
        false);

      var body = el('div', { 'class': 'modal-body' });
      if (p.identity_suspect) {
        body.appendChild(el('div', {
          'class': 'modal-alert',
          text: '该机型名称或下单路径发生变更，系统已暂停其通知。请先核对原站，再勾选下方“我已核对原站，确认未换品”。'
        }));
      }
      body.appendChild(enabledRow);

      body.appendChild(el('div', { 'class': 'form-grid' },
        el('div', { 'class': 'form-field' },
          el('div', { 'class': 'field-label-row' },
            el('label', { 'class': 'field-label', for: 'wm-min-qty', text: '最小库存阈值（min_qty）' })
          ),
          minQtyInput,
          el('div', { 'class': 'field-hint', text: '余量 ≥ 该值时视为达标，最小为 1' })
        ),
        el('div', { 'class': 'form-field' },
          el('div', { 'class': 'field-label-row' },
            el('label', { 'class': 'field-label', for: 'wm-cooldown', text: '增量提醒冷却时间（秒）' })
          ),
          cooldownInput,
          el('div', { 'class': 'field-hint', text: '默认 1800 秒（30 分钟）' })
        )
      ));

      body.appendChild(el('div', { 'class': 'settings-section' },
        el('div', { 'class': 'section-title', text: '提醒触发条件' }),
        cCurrent.row,
        cIncrease.row,
        cSoldOut.row,
        cUnmetered.row
      ));

      if (p.identity_suspect) body.appendChild(cAck.row);

      var foot = el('div', { 'class': 'modal-foot' },
        el('button', { type: 'button', 'class': 'btn btn-secondary', text: '取消', onclick: function () { closeModal(); } }),
        el('button', { type: 'submit', 'class': 'btn btn-ink', text: '保存规则' })
      );

      var form = el('form', { id: 'watch-form', novalidate: true }, body, foot);
      form.addEventListener('submit', function (ev) {
        ev.preventDefault();
        var minQty = parseInt(minQtyInput.value, 10);
        var cooldown = parseInt(cooldownInput.value, 10);
        if (!isFinite(minQty) || minQty < 1) {
          toast('最小库存阈值必须为 ≥ 1 的整数', 'warning');
          minQtyInput.focus();
          return;
        }
        if (!isFinite(cooldown) || cooldown < 0) {
          toast('冷却时间必须为 ≥ 0 的整数秒', 'warning');
          cooldownInput.focus();
          return;
        }
        var payload = {
          enabled: !!enabledInput.checked,
          min_qty: minQty,
          notify_current: !!cCurrent.input.checked,
          notify_increase: !!cIncrease.input.checked,
          notify_sold_out: !!cSoldOut.input.checked,
          notify_unmetered: !!cUnmetered.input.checked,
          cooldown_s: cooldown,
          acknowledge_identity: p.identity_suspect ? !!cAck.input.checked : false
        };
        var submitBtns = $all('button[type="submit"]', form);
        submitBtns.forEach(function (b) { b.disabled = true; });
        api('/api/v1/products/' + encodeURIComponent(p.id) + '/watch', { method: 'PUT', body: payload })
          .then(function (res) {
            var resp = res.body || {};
            p.watch = resp.watch || Object.assign({}, payload);
            var ov = {};
            ov[Number(p.id)] = p.watch;
            recordWatchOverrides(ov);
            if (payload.acknowledge_identity) p.identity_suspect = false;
            closeModal(true);
            if (p.watch.enabled) {
              if (resp.enqueued_immediate) {
                toast('已保存监控规则，当前有货提醒已入队发送', 'success');
              } else if (state.data && state.data.smtp_configured === false) {
                toast('已保存监控规则；尚未配置通知邮箱，提醒暂不会发送', 'warning');
              } else {
                toast('已保存监控规则', 'success');
              }
            } else {
              toast('已保存监控规则（监控未启用）', 'info');
            }
            renderAll();
          }, function (err) {
            submitBtns.forEach(function (b) { b.disabled = false; });
            toast(err.message || '保存监控规则失败', 'error');
          });
      });

      dialog.appendChild(head);
      dialog.appendChild(form);
    }, { label: '监控规则设置', triggerEl: triggerEl, focusSelector: '#wm-min-qty' });
  }

  /* ------------------------------------------------------------------------
   * Source actions: manual refresh (429 countdown + 202 run polling) & resume
   * ---------------------------------------------------------------------- */

  function retryAfterSecondsFrom(err, fallbackSec) {
    var body = err && err.body;
    if (body) {
      if (typeof body.retry_after_seconds === 'number' && isFinite(body.retry_after_seconds) && body.retry_after_seconds > 0) {
        return Math.max(1, Math.ceil(body.retry_after_seconds));
      }
      var ts = parseTs(body.retry_after || body.retry_at);
      if (ts !== null) {
        var diff = Math.ceil((ts - serverNow()) / 1000);
        return diff > 0 ? diff : 1;
      }
    }
    if (err && err.headers && typeof err.headers.get === 'function') {
      var ra = err.headers.get('Retry-After');
      if (ra) {
        var n = parseInt(ra, 10);
        if (isFinite(n) && n > 0) return n;
        var d = Date.parse(ra);
        if (isFinite(d)) {
          var s = Math.ceil((d - serverNow()) / 1000);
          if (s > 0) return s;
        }
      }
    }
    if (typeof fallbackSec === 'number' && isFinite(fallbackSec) && fallbackSec > 0) {
      return Math.max(1, Math.ceil(fallbackSec));
    }
    return 30;
  }

  function finishManualRefresh() {
    state.refreshing = false;
    updateRefreshBtn();
    renderBanners();
  }

  function showRunOutcomeToast(outcome, run, runId) {
    var r = run || {};
    var action = null;
    if (runId && (outcome === 'error' || outcome === 'paused' || outcome === 'shrink_pending')) {
      action = {
        label: '查看本次日志',
        onClick: function () { openLogsForCorrelation('run_id', runId); }
      };
    }
    if (outcome === 'ok') {
      var count = (r.parsed_count !== undefined && r.parsed_count !== null) ? r.parsed_count : 0;
      toast('检查完成：成功更新 ' + count + ' 款机型', 'success');
    } else if (outcome === 'not_modified') {
      toast('检查完成：页面内容无变化 (304)', 'success');
    } else if (outcome === 'paused') {
      toast('检查已暂停：' + (r.error_text || '触发防护暂停'), 'warning', { duration: 6500, action: action });
    } else if (outcome === 'error') {
      toast('检查失败：' + (r.error_text || '网络异常'), 'error', { duration: 7000, action: action });
    } else if (outcome === 'shrink_pending') {
      toast('检查完成：机型数量异常缩减，等待二次复核', 'warning', { duration: 6000, action: action });
    } else {
      toast('检查完成：' + (outcome || '已完成'), 'info');
    }
  }

  function pollRefreshRun(sourceId, runId) {
    state.refreshPollToken = state.refreshPollToken + 1;
    var token = state.refreshPollToken;
    var startedAt = Date.now();
    var slowMode = false;
    state.refreshRunId = runId;

    function stopTimer() {
      if (state.refreshPollTimer) {
        clearTimeout(state.refreshPollTimer);
        state.refreshPollTimer = null;
      }
    }

    function settle(outcome, run) {
      if (token !== state.refreshPollToken) return;
      stopTimer();
      state.refreshRunId = null;
      state.refreshing = false;
      state.etag = null;
      updateRefreshBtn();
      renderBanners();
      fetchProducts();
      showRunOutcomeToast(outcome, run, runId);
    }

    function scheduleNext() {
      if (token !== state.refreshPollToken) return;
      var elapsed = Date.now() - startedAt;
      if (!slowMode && elapsed >= RUN_POLL_MAX_MS) {
        slowMode = true;
        state.refreshing = false;
        updateRefreshBtn();
        renderBanners();
        toast('检查仍在后台进行，可稍后查看结果', 'warning', {
          duration: 6500,
          action: { label: '查看本次日志', onClick: function () { openLogsForCorrelation('run_id', runId); } }
        });
      }
      state.refreshPollTimer = setTimeout(pollOnce, slowMode ? RUN_POLL_SLOW_MS : RUN_POLL_MS);
    }

    function pollOnce() {
      if (token !== state.refreshPollToken) return;
      api('/api/v1/sources/' + encodeURIComponent(sourceId) + '/runs/' + encodeURIComponent(runId))
        .then(function (res) {
          if (token !== state.refreshPollToken) return;
          var body = res.body || {};
          var run = (body && body.run) ? body.run : body;
          var outcome = String((run && run.outcome) || 'running');
          if (outcome && outcome !== 'running') {
            settle(outcome, run);
          } else {
            scheduleNext();
          }
        }, function (err) {
          if (token !== state.refreshPollToken) return;
          stopTimer();
          state.refreshRunId = null;
          state.refreshing = false;
          state.etag = null;
          updateRefreshBtn();
          renderBanners();
          fetchProducts();
          toast('查询检查结果失败：' + (err.message || '请求失败'), 'error', {
            action: { label: '查看本次日志', onClick: function () { openLogsForCorrelation('run_id', runId); } }
          });
        });
    }

    scheduleNext();
  }

  function manualRefresh() {
    var src = state.data && state.data.source;
    if (!src || state.refreshing) return;
    if (refreshCooldownRemaining() > 0) {
      updateRefreshBtn();
      return;
    }
    state.refreshing = true;
    updateRefreshBtn();
    renderBanners();
    api('/api/v1/sources/' + encodeURIComponent(src.id) + '/refresh', { method: 'POST' })
      .then(function (res) {
        var body = res.body || {};
        if (body.run_id) {
          toast('已触发立即检查，正在等待采集结果…', 'info', { duration: 2500 });
          pollRefreshRun(src.id, body.run_id);
        } else if (res.status === 202 || body.status === 'accepted' || body.status === 'running') {
          toast('已触发立即检查，结果将自动刷新', 'success');
          finishManualRefresh();
          scheduleFollowUpPolls();
        } else {
          toast('已提交检查请求', 'success');
          finishManualRefresh();
          scheduleFollowUpPolls();
        }
      }, function (err) {
        if (err.status === 429) {
          var secs = retryAfterSecondsFrom(err);
          state.refreshCooldownUntil = serverNow() + secs * 1000;
          state.refreshCooldownTotal = secs;
          toast('冷却中，请 ' + secs + ' 秒后再试', 'warning', { duration: 6500 });
          finishManualRefresh();
        } else if (err.status === 409) {
          toast(err.message || '当前无法触发检查（采集源已暂停或正在检查中）', 'warning');
          finishManualRefresh();
          scheduleFollowUpPolls();
        } else {
          toast(err.message || '触发检查失败', 'error');
          finishManualRefresh();
        }
      });
  }

  function resumeSource() {
    var src = state.data && state.data.source;
    if (!src || state.resuming) return;
    state.resuming = true;
    renderHeader();
    renderBanners();
    var steps = [];
    if (src.paused_reason || src.host_paused_reason || src.health === 'paused') {
      steps.push(api('/api/v1/sources/' + encodeURIComponent(src.id) + '/resume', { method: 'POST' }));
    }
    if (!src.enabled) {
      steps.push(api('/api/v1/sources/' + encodeURIComponent(src.id), {
        method: 'PATCH',
        body: { enabled: true, interval_s: src.interval_s || 60 }
      }));
    }
    if (!steps.length) {
      steps.push(api('/api/v1/sources/' + encodeURIComponent(src.id) + '/resume', { method: 'POST' }));
    }
    Promise.all(steps).then(function (results) {
      for (var i = 0; i < results.length; i++) {
        var body = results[i] && results[i].body;
        if (body && body.source && state.data) state.data.source = body.source;
      }
      state.etag = null;
      state.sourceFormDirty = false;
      toast('已恢复监控', 'success');
      scheduleFollowUpPolls();
    }, function (err) {
      toast(err.message || '恢复监控失败', 'error');
    }).then(function () {
      state.resuming = false;
      renderAll();
      if (state.view === 'settings' && state.settingsTab === 'collect') renderSourceSettings();
    });
  }

  /* ------------------------------------------------------------------------
   * View 2 — History: stock event timeline
   * ---------------------------------------------------------------------- */

  function setHistorySubtab(sub, opts) {
    state.historySubtab = sub === 'notifications' ? 'notifications' : 'events';
    var isEvents = state.historySubtab === 'events';
    $all('.subtab-btn').forEach(function (btn) {
      var active = btn.getAttribute('data-subtab') === state.historySubtab;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    });
    if (dom.subtabEvents) dom.subtabEvents.hidden = !isEvents;
    if (dom.subtabNotifications) dom.subtabNotifications.hidden = isEvents;
    if (dom.historyEventsFilters) dom.historyEventsFilters.hidden = !isEvents;
    if (dom.notifStatus) dom.notifStatus.hidden = isEvents;
    if (opts && opts.skipLoad) return;
    if (isEvents) {
      if (!state.historyLoaded.events && !state.events.loading) loadEvents({ clear: true });
      else if (!state.events.loading) renderEvents();
    } else {
      if (!state.historyLoaded.notifications && !state.notifications.loading) loadNotifications({ clear: true });
      else if (!state.notifications.loading) renderNotifications();
    }
  }

  /* ---- Events: server-side page mode + multi-dimensional filters ---- */

  var eventSearchTimer = null;
  var eventComposing = false;

  function cancelEventSearchTimer() {
    if (eventSearchTimer) {
      clearTimeout(eventSearchTimer);
      eventSearchTimer = null;
    }
  }

  function hasEventFilters() {
    var ev = state.events;
    return !!(ev.location || ev.kind || ev.q.trim() || ev.locked);
  }

  function buildEventsParams(page, size) {
    var ev = state.events;
    var params = new URLSearchParams();
    params.set('page', String(page));
    params.set('page_size', String(size));
    if (ev.kind) params.set('kind', ev.kind);
    if (ev.location) params.set('location', ev.location);
    if (ev.locked && ev.locked.id !== null && ev.locked.id !== undefined) {
      params.set('product_id', String(ev.locked.id));
    } else if (ev.q.trim()) {
      params.set('q', trimRunes(ev.q.trim(), 100));
    }
    return params;
  }

  function updateEventsCappedNote() {
    updateCappedNote(dom.eventsCappedNote, state.events.meta);
  }

  function renderEventsPager() {
    var ev = state.events;
    var meta = ev.meta;
    if (!meta.loaded) {
      renderPager(dom.pagerEvents, 'events', { page: 1, pageSize: effectivePageSize('events'), totalPages: 1, total: 0, start: 0, end: 0 }, { hidden: true });
      return;
    }
    var pm = buildServerPagerMeta('events', meta, ev.items.length);
    renderPager(dom.pagerEvents, 'events', pm, {
      ariaLabel: '库存变动分页',
      onPage: function (p) { handleListPageChange('events', p); },
      onPageSize: function (s) { handleListPageSizeChange('events', s); }
    });
  }

  function updateEventsNewBar() {
    if (!dom.eventsNewBar || !dom.btnEventsNew) return;
    var ev = state.events;
    if (!ev.pending) {
      dom.eventsNewBar.hidden = true;
      return;
    }
    dom.eventsNewBar.hidden = false;
    dom.btnEventsNew.textContent = '有 ' + (ev.pending.newCount || 1) + ' 条新变动，点击更新';
  }

  function applyEventsPending() {
    var ev = state.events;
    if (!ev.pending) return;
    ev.items = ev.pending.items;
    ev.meta = ev.pending.meta;
    state.pagers.events.page = ev.meta.page;
    ev.pending = null;
    updateEventsNewBar();
    renderEvents();
  }

  function loadEvents(opts) {
    var ev = state.events;
    var o = opts || {};
    var pg = state.pagers.events;
    var silent = !!o.silent;
    var size = effectivePageSize('events');
    var page = pg.page || 1;
    if (!silent) {
      ev.loading = true;
      ev.error = '';
      ev.pending = null;
      updateEventsNewBar();
      if (o.clear) {
        ev.items = [];
        ev.meta = makeListMeta(size);
      }
      renderEvents();
    }
    var seq = ++ev.seq;
    api('/api/v1/events?' + buildEventsParams(page, size).toString())
      .then(function (res) {
        if (seq !== ev.seq) return;
        var body = res.body || {};
        var list = Array.isArray(body.events) ? body.events : [];
        var meta = parseServerMeta(body, list, size);
        ev.loading = false;
        ev.error = '';
        ev.lastFetchAt = Date.now();
        pg.page = meta.page;
        if (silent) {
          applySilentHistoryUpdate('events', list, meta);
          return;
        }
        ev.items = list;
        ev.meta = meta;
        ev.pending = null;
        state.historyLoaded.events = true;
        updateEventsNewBar();
        renderEvents();
      }, function (err) {
        if (seq !== ev.seq) return;
        ev.loading = false;
        ev.lastFetchAt = Date.now();
        if (silent) return;
        ev.error = (err && err.message) || '加载失败';
        if (!o.clear && ev.meta.loaded) pg.page = ev.meta.page;
        renderEvents();
      });
  }

  function resetEventsAndLoad() {
    state.pagers.events.page = 1;
    if (state.view === 'history' && state.historySubtab === 'events') {
      loadEvents({ clear: true });
    } else {
      state.historyLoaded.events = false;
    }
  }

  function updateEventLockedBadge() {
    var locked = state.events.locked;
    if (!dom.eventLockedBadge) return;
    if (locked) {
      dom.eventLockedBadge.hidden = false;
      if (dom.eventLockedText) {
        var pid = (locked.externalId !== undefined && locked.externalId !== null && String(locked.externalId) !== '') ? String(locked.externalId) : String(locked.id);
        dom.eventLockedText.textContent = '已锁定机型 · PID ' + pid;
      }
      if (dom.btnUnlockEventProduct) dom.btnUnlockEventProduct.setAttribute('aria-label', '解除机型锁定：' + (locked.name || ('#' + locked.id)));
    } else {
      dom.eventLockedBadge.hidden = true;
      if (dom.eventLockedText) dom.eventLockedText.textContent = '';
    }
  }

  function syncEventFilterControls() {
    var ev = state.events;
    if (dom.eventLocation) {
      var locVal = ev.location || '';
      var hasOpt = Array.prototype.some.call(dom.eventLocation.options, function (o) { return o.value === locVal; });
      if (!hasOpt && locVal) dom.eventLocation.appendChild(el('option', { value: locVal, text: locVal }));
      dom.eventLocation.value = locVal;
    }
    if (dom.eventKind) dom.eventKind.value = ev.kind || '';
    if (dom.btnClearEventQ) dom.btnClearEventQ.hidden = !(dom.eventQ && dom.eventQ.value);
    updateEventLockedBadge();
  }

  function populateEventFilterOptions() {
    if (!dom.eventLocation && !dom.eventProductList) return;
    var products = (state.data && Array.isArray(state.data.products)) ? state.data.products : [];
    var locMap = {};
    for (var i = 0; i < products.length; i++) {
      var p = products[i];
      if (!p) continue;
      var rawKey = (p.location_key === null || p.location_key === undefined) ? '' : String(p.location_key).trim();
      if (rawKey && !locMap[rawKey]) {
        var disp = (p.location_display === null || p.location_display === undefined) ? '' : String(p.location_display).trim();
        locMap[rawKey] = disp || rawKey;
      }
    }
    var keys = Object.keys(locMap).sort(function (a, b) {
      return String(locMap[a]).localeCompare(String(locMap[b]), 'zh-CN');
    });
    var curLoc = state.events.location || '';
    if (curLoc && keys.indexOf(curLoc) === -1) {
      keys.unshift(curLoc);
      locMap[curLoc] = curLoc;
    }
    var datalistEntries = [];
    for (var j = 0; j < products.length; j++) {
      var pr = products[j];
      if (!pr) continue;
      var nm = (pr.name === null || pr.name === undefined) ? '' : String(pr.name).trim();
      var pid = (pr.external_id === null || pr.external_id === undefined) ? '' : String(pr.external_id).trim();
      var loc = (pr.location_display === null || pr.location_display === undefined) ? '' : String(pr.location_display).trim();
      var locLabel = loc || '机房未注明';
      if (nm) datalistEntries.push([nm, '#' + (pid || pr.id) + ' · ' + locLabel]);
      if (pid) datalistEntries.push([pid, nm + ' · ' + locLabel]);
    }
    var sig = JSON.stringify([keys.map(function (k) { return [k, locMap[k]]; }), datalistEntries]);
    if (sig === state.eventFilterOptionSig) {
      syncEventFilterControls();
      return;
    }
    state.eventFilterOptionSig = sig;
    if (dom.eventLocation) {
      var opts = [el('option', { value: '', text: '全部机房' })];
      keys.forEach(function (k) { opts.push(el('option', { value: k, text: locMap[k] || k })); });
      dom.eventLocation.replaceChildren();
      appendChildren(dom.eventLocation, opts);
    }
    if (dom.eventProductList) {
      dom.eventProductList.replaceChildren();
      datalistEntries.forEach(function (entry) {
        dom.eventProductList.appendChild(el('option', { value: entry[0], label: entry[1] }));
      });
    }
    syncEventFilterControls();
  }

  function applyEventSearch() {
    var raw = dom.eventQ ? dom.eventQ.value : '';
    var trimmed = raw.trim();
    if (runeCount(trimmed) > 100) {
      trimmed = trimRunes(trimmed, 100);
      if (dom.eventQ) dom.eventQ.value = trimmed;
    }
    if (dom.btnClearEventQ) dom.btnClearEventQ.hidden = !dom.eventQ.value;
    var ev = state.events;
    var wasLocked = !!ev.locked;
    if (wasLocked) {
      ev.locked = null;
      updateEventLockedBadge();
    }
    if (!wasLocked && ev.q === trimmed) return;
    ev.q = trimmed;
    resetEventsAndLoad();
  }

  function scheduleEventSearch() {
    cancelEventSearchTimer();
    eventSearchTimer = setTimeout(function () {
      eventSearchTimer = null;
      if (eventComposing) return;
      applyEventSearch();
    }, 300);
  }

  function clearEventFilters() {
    cancelEventSearchTimer();
    eventComposing = false;
    var ev = state.events;
    ev.location = '';
    ev.kind = '';
    ev.q = '';
    ev.locked = null;
    if (dom.eventLocation) dom.eventLocation.value = '';
    if (dom.eventKind) dom.eventKind.value = '';
    if (dom.eventQ) dom.eventQ.value = '';
    if (dom.btnClearEventQ) dom.btnClearEventQ.hidden = true;
    updateEventLockedBadge();
    resetEventsAndLoad();
  }

  function handleUnlockEventBadge() {
    cancelEventSearchTimer();
    state.events.locked = null;
    state.events.q = '';
    if (dom.eventQ) dom.eventQ.value = '';
    if (dom.btnClearEventQ) dom.btnClearEventQ.hidden = true;
    updateEventLockedBadge();
    resetEventsAndLoad();
  }

  function jumpToProductTimeline(p) {
    if (!p) return;
    cancelEventSearchTimer();
    eventComposing = false;
    var ev = state.events;
    ev.location = '';
    ev.kind = '';
    ev.q = '';
    ev.locked = {
      id: p.id,
      name: p.name || ('#' + (p.external_id || p.id)),
      externalId: (p.external_id === null || p.external_id === undefined) ? '' : String(p.external_id)
    };
    ev.pending = null;
    updateEventsNewBar();
    state.pagers.events.page = 1;
    if (dom.eventLocation) dom.eventLocation.value = '';
    if (dom.eventKind) dom.eventKind.value = '';
    if (dom.eventQ) dom.eventQ.value = p.name || '';
    if (dom.btnClearEventQ) dom.btnClearEventQ.hidden = !(dom.eventQ && dom.eventQ.value);
    updateEventLockedBadge();
    state.historySubtab = 'events';
    state.historyLoaded.events = true;
    setView('history');
    setHistorySubtab('events', { skipLoad: true });
    loadEvents({ clear: true });
  }

  function buildDeltaGroups(ev) {
    var groups = summarizeEventParts(ev);
    if (!groups.length) {
      return [el('span', { 'class': 'delta-text', text: EVENT_KIND_FALLBACK[ev && ev.kind] || '无额外字段变化' })];
    }
    return groups.map(function (g) {
      var children = [];
      if (g.label) children.push(el('span', { 'class': 'delta-label', text: g.label }));
      children.push(el('span', { 'class': 'delta-pill', text: g.before }));
      children.push(el('span', { 'class': 'delta-arrow', 'aria-label': '变为', text: '→' }));
      children.push(el('span', { 'class': 'delta-pill ' + (g.cls || ''), text: g.after }));
      return el('span', { 'class': 'delta-group' }, children);
    });
  }

  function renderEvents() {
    if (!dom.eventList) return;
    var ev = state.events;
    dom.eventList.replaceChildren();
    updateEventsCappedNote();
    renderEventsPager();

    if (ev.loading && !ev.items.length) {
      dom.eventList.appendChild(el('div', { 'class': 'detail-loading', text: '正在加载库存变动时间线…' }));
      return;
    }
    if (ev.error && !ev.items.length) {
      dom.eventList.appendChild(el('div', { 'class': 'detail-error' },
        '加载失败：' + ev.error + ' ',
        el('button', { type: 'button', 'class': 'btn btn-secondary btn-sm', text: '重试', onclick: function () { loadEvents({ clear: true }); } })
      ));
      return;
    }
    if (!ev.items.length) {
      var emptyNode = el('div', { 'class': 'detail-empty' });
      if (hasEventFilters()) {
        emptyNode.appendChild(el('span', { text: '暂无符合条件的变动 ' }));
        emptyNode.appendChild(el('button', { type: 'button', 'class': 'link-btn', text: '清除筛选', onclick: clearEventFilters }));
      } else {
        emptyNode.textContent = '暂无库存变动记录';
      }
      dom.eventList.appendChild(emptyNode);
      return;
    }
    if (ev.error) {
      dom.eventList.appendChild(el('div', { 'class': 'detail-error', text: '刷新失败：' + ev.error + '（当前显示上次结果）' }));
    }

    ev.items.forEach(function (item) {
      var kind = (item && item.kind) ? String(item.kind) : '';
      var productLine = el('span', { 'class': 'timeline-product' },
        document.createTextNode(((item && item.product_name) || '未知机型') + ' '),
        el('span', { 'class': 'pid-badge', text: '#' + ((item && item.external_id) || '—') })
      );
      var locText = (item && item.location_display) || (item && item.location_key) || '机房未注明';
      var locPill = el('span', { 'class': 'timeline-loc-pill', text: locText });
      dom.eventList.appendChild(el('div', { 'class': 'timeline-item' },
        el('span', { 'class': 'timeline-dot ' + eventKindClass(kind), 'aria-hidden': 'true' }),
        el('div', { 'class': 'timeline-card' },
          el('div', { 'class': 'timeline-top' },
            el('span', { 'class': 'badge kind-badge ' + eventKindClass(kind), text: eventKindLabel(kind) }),
            productLine,
            locPill,
            el('time', { 'class': 'timeline-time', text: formatShanghai(item && item.observed_at) })
          ),
          el('div', { 'class': 'timeline-diff' }, buildDeltaGroups(item))
        )
      ));
    });
  }

  /* ---- Notifications: server-side page mode ---- */

  function buildNotificationsParams(page, size) {
    var ns = state.notifications;
    var params = new URLSearchParams();
    params.set('page', String(page));
    params.set('page_size', String(size));
    if (ns.status) params.set('status', ns.status);
    return params;
  }

  function renderNotificationsPager() {
    var ns = state.notifications;
    var meta = ns.meta;
    if (!meta.loaded) {
      renderPager(dom.pagerNotifications, 'notifications', { page: 1, pageSize: effectivePageSize('notifications'), totalPages: 1, total: 0, start: 0, end: 0 }, { hidden: true });
      return;
    }
    var pm = buildServerPagerMeta('notifications', meta, ns.items.length);
    renderPager(dom.pagerNotifications, 'notifications', pm, {
      ariaLabel: '发信记录分页',
      onPage: function (p) { handleListPageChange('notifications', p); },
      onPageSize: function (s) { handleListPageSizeChange('notifications', s); }
    });
  }

  function updateNotifNewBar() {
    if (!dom.notifNewBar || !dom.btnNotifNew) return;
    var ns = state.notifications;
    if (!ns.pending) {
      dom.notifNewBar.hidden = true;
      return;
    }
    dom.notifNewBar.hidden = false;
    dom.btnNotifNew.textContent = '有 ' + (ns.pending.newCount || 1) + ' 条新发信记录，点击更新';
  }

  function applyNotificationsPending() {
    var ns = state.notifications;
    if (!ns.pending) return;
    ns.items = ns.pending.items;
    ns.meta = ns.pending.meta;
    state.pagers.notifications.page = ns.meta.page;
    ns.pending = null;
    updateNotifNewBar();
    renderNotifications();
  }

  function loadNotifications(opts) {
    var ns = state.notifications;
    var o = opts || {};
    var pg = state.pagers.notifications;
    var silent = !!o.silent;
    var size = effectivePageSize('notifications');
    var page = pg.page || 1;
    if (!silent) {
      ns.loading = true;
      ns.error = '';
      ns.pending = null;
      updateNotifNewBar();
      if (o.clear) {
        ns.items = [];
        ns.meta = makeListMeta(size);
      }
      renderNotifications();
    }
    var seq = ++ns.seq;
    api('/api/v1/notifications?' + buildNotificationsParams(page, size).toString())
      .then(function (res) {
        if (seq !== ns.seq) return;
        var body = res.body || {};
        var list = Array.isArray(body.notifications) ? body.notifications : [];
        var meta = parseServerMeta(body, list, size);
        ns.loading = false;
        ns.error = '';
        ns.lastFetchAt = Date.now();
        pg.page = meta.page;
        if (silent) {
          applySilentHistoryUpdate('notifications', list, meta);
          return;
        }
        ns.items = list;
        ns.meta = meta;
        ns.pending = null;
        state.historyLoaded.notifications = true;
        updateNotifNewBar();
        renderNotifications();
      }, function (err) {
        if (seq !== ns.seq) return;
        ns.loading = false;
        ns.lastFetchAt = Date.now();
        if (silent) return;
        ns.error = (err && err.message) || '加载失败';
        if (!o.clear && ns.meta.loaded) pg.page = ns.meta.page;
        renderNotifications();
      });
  }

  function attemptText(n) {
    var a = (n && typeof n.attempts === 'number') ? n.attempts : 0;
    if (a <= 0) return '尚未尝试';
    if (a === 1) return '第 1 次';
    return '重试 ' + a + ' 次';
  }

  function renderNotifications() {
    if (!dom.notifList) return;
    var ns = state.notifications;
    dom.notifList.replaceChildren();
    updateCappedNote(dom.notificationsCappedNote, ns.meta);
    renderNotificationsPager();

    if (ns.loading && !ns.items.length) {
      dom.notifList.appendChild(el('div', { 'class': 'detail-loading', text: '正在加载发信记录…' }));
      return;
    }
    if (ns.error && !ns.items.length) {
      dom.notifList.appendChild(el('div', { 'class': 'detail-error' },
        '加载失败：' + ns.error + ' ',
        el('button', { type: 'button', 'class': 'btn btn-secondary btn-sm', text: '重试', onclick: function () { loadNotifications({ clear: true }); } })
      ));
      return;
    }
    if (!ns.items.length) {
      dom.notifList.appendChild(el('div', {
        'class': 'detail-empty',
        text: ns.status ? '该状态下暂无发信记录' : '暂无发信记录'
      }));
      return;
    }
    if (ns.error) {
      dom.notifList.appendChild(el('div', { 'class': 'detail-error', text: '刷新失败：' + ns.error + '（当前显示上次结果）' }));
    }

    ns.items.forEach(function (n) {
      var status = (n && n.status) ? String(n.status) : 'unknown';
      var statusLabel = NOTIF_STATUS_LABELS[status] || status;
      var category = (n && n.category) ? String(n.category) : '';
      var catLabel = NOTIF_CATEGORY_LABELS[category] || category || '通知';
      var statusCls = 'notif-status-' + status.replace(/[^a-z0-9_]/gi, '');

      var subjectCell = el('div', { 'class': 'ncol-subject' },
        el('div', { 'class': 'notif-cat' }, el('span', { 'class': 'badge badge-muted', text: catLabel })),
        el('div', { 'class': 'notif-subject', text: (n && n.subject) || '（无主题）' }),
        el('div', { 'class': 'notif-time-inline', text: formatShanghaiMMDDTime(n && n.created_at) })
      );
      if (n && n.last_error) {
        subjectCell.appendChild(el('div', { 'class': 'notif-error', text: '错误：' + n.last_error, title: n.last_error }));
      }

      var timeCell = el('div', { 'class': 'ncol-time' },
        el('time', { 'class': 'notif-time', text: formatShanghaiMMDDTime(n && n.created_at), title: formatShanghai(n && n.created_at) })
      );
      if (n && n.accepted_at) {
        timeCell.appendChild(el('div', { 'class': 'notif-accepted', text: '已接受 ' + formatShanghai(n.accepted_at).slice(11), title: formatShanghai(n.accepted_at) }));
      }

      var actionCell = el('div', { 'class': 'ncol-action' });
      if (n && n.can_retry) {
        var retryBtn = el('button', {
          type: 'button',
          'class': 'btn btn-secondary btn-sm',
          text: '重新发送',
          onclick: function () { retryNotification(n, retryBtn); }
        });
        actionCell.appendChild(retryBtn);
      }

      dom.notifList.appendChild(el('div', { 'class': 'notif-row notif-grid', dataset: { notifId: String(n && n.id) } },
        el('div', { 'class': 'ncol-status' }, el('span', { 'class': 'badge ' + statusCls, text: statusLabel })),
        subjectCell,
        el('div', { 'class': 'ncol-recipient' },
          el('div', { 'class': 'notif-recipient', text: (n && n.recipients_masked) || '—' }),
          el('div', { 'class': 'notif-attempts', text: attemptText(n) })
        ),
        timeCell,
        actionCell
      ));
    });
  }

  function retryNotification(n, btn) {
    if (!n || !btn || btn.disabled) return;
    var uncertain = n.status === 'delivery_uncertain';
    openConfirm({
      title: uncertain ? '重新发送「待核验」通知？' : '重新发送通知？',
      message: uncertain
        ? '该邮件状态为「待核验」：SMTP 服务器可能已经接收了原邮件，重新发送存在重复送达的风险。请确认收件人尚未收到后再继续。'
        : '重新发送会导致同一封通知再次投递；若此前邮件实际上已经送达，收件人可能收到重复邮件。确认继续？',
      confirmLabel: '确认重新发送',
      cancelLabel: '取消',
      danger: true,
      onConfirm: function () {
        if (btn.disabled) return;
        btn.disabled = true;
        btn.textContent = '提交中…';
        api('/api/v1/notifications/' + encodeURIComponent(n.id) + '/retry', { method: 'POST' })
          .then(function (res) {
            var body = res.body || {};
            if (body.notification) {
              var idx = state.notifications.items.indexOf(n);
              if (idx !== -1) state.notifications.items[idx] = body.notification;
            }
            toast('已重新提交发送', 'success');
            renderNotifications();
          }, function (err) {
            btn.disabled = false;
            btn.textContent = '重新发送';
            if (err.status === 409) {
              toast('该通知当前不可重试，已重新读取最新状态', 'warning');
              loadNotifications();
            } else {
              toast(err.message || '重新发送失败', 'error');
            }
          });
      }
    });
  }

  /* ---- Silent refresh helpers for events / notifications ---- */

  function listIdKey(item) {
    if (!item) return '';
    if (item.id !== undefined && item.id !== null) return String(item.id);
    return '';
  }

  function isListBeingRead(host) {
    if (!host) return false;
    var active = document.activeElement;
    if (active && host.contains && host.contains(active)) return true;
    var y = (typeof window !== 'undefined') ? (window.scrollY || window.pageYOffset || 0) : 0;
    return y > 160;
  }

  function applySilentHistoryUpdate(key, list, meta) {
    var ls = key === 'events' ? state.events : state.notifications;
    var oldIds = ls.items.map(listIdKey).join(',');
    var newIds = list.map(listIdKey).join(',');
    if (oldIds === newIds) {
      ls.meta = meta;
      ls.lastFetchAt = Date.now();
      if (key === 'events') {
        updateEventsCappedNote();
        renderEventsPager();
      } else {
        updateCappedNote(dom.notificationsCappedNote, meta);
        renderNotificationsPager();
      }
      return;
    }
    var host = key === 'events' ? dom.eventList : dom.notifList;
    if (ls.items.length && isListBeingRead(host)) {
      var oldSet = {};
      ls.items.forEach(function (it) {
        var k = listIdKey(it);
        if (k) oldSet[k] = true;
      });
      var newCount = 0;
      list.forEach(function (it) {
        var k = listIdKey(it);
        if (k && !oldSet[k]) newCount++;
      });
      if (newCount <= 0) newCount = 1;
      ls.pending = { items: list, meta: meta, newCount: newCount };
      ls.lastFetchAt = Date.now();
      if (key === 'events') updateEventsNewBar();
      else updateNotifNewBar();
      return;
    }
    ls.items = list;
    ls.meta = meta;
    ls.pending = null;
    ls.lastFetchAt = Date.now();
    if (key === 'events') {
      state.pagers.events.page = meta.page;
      updateEventsNewBar();
      renderEvents();
    } else {
      state.pagers.notifications.page = meta.page;
      updateNotifNewBar();
      renderNotifications();
    }
  }

  function maybeAutoRefreshEvents() {
    var ev = state.events;
    if (document.visibilityState !== 'visible') return;
    if (state.view !== 'history' || state.historySubtab !== 'events') return;
    if (state.pagers.events.page !== 1) return;
    if (ev.loading || ev.pending) return;
    if (!state.historyLoaded.events) return;
    if (Date.now() - ev.lastFetchAt < REFRESH_MS) return;
    loadEvents({ silent: true });
  }

  function maybeAutoRefreshNotifications() {
    var ns = state.notifications;
    if (document.visibilityState !== 'visible') return;
    if (state.view !== 'history' || state.historySubtab !== 'notifications') return;
    if (state.pagers.notifications.page !== 1) return;
    if (ns.loading || ns.pending) return;
    if (!state.historyLoaded.notifications) return;
    if (Date.now() - ns.lastFetchAt < REFRESH_MS) return;
    loadNotifications({ silent: true });
  }

  /* ------------------------------------------------------------------------
   * View 4 — Collect settings
   * ---------------------------------------------------------------------- */

  function renderSourceSettingsIfNeeded() {
    if (state.view !== 'settings' || state.settingsTab !== 'collect') return;
    if (state.sourceFormDirty) return;
    var active = document.activeElement;
    var card = $id('settings-collect');
    if (active && card && card.contains(active)) return;
    renderSourceSettings();
  }

  function healthBadgeClass(health) {
    if (health === 'healthy') return 'badge badge-watched';
    if (health === 'paused' || health === 'disabled') return 'badge badge-danger';
    if (health === 'backing_off') return 'badge badge-warn';
    if (health === 'stale') return 'badge badge-stale';
    return 'badge badge-muted';
  }

  function pauseSource() {
    var src = state.data && state.data.source;
    if (!src || state.sourceSaving) return;
    state.sourceSaving = true;
    api('/api/v1/sources/' + encodeURIComponent(src.id), {
      method: 'PATCH',
      body: { enabled: false, interval_s: src.interval_s || 60 }
    }).then(function (res) {
      var body = res.body || {};
      if (body.source && state.data) state.data.source = body.source;
      state.sourceSaving = false;
      state.sourceFormDirty = false;
      state.etag = null;
      toast('已暂停定时采集', 'info');
      renderAll();
      renderSourceSettings();
    }, function (err) {
      state.sourceSaving = false;
      toast(err.message || '暂停采集失败', 'error');
      renderSourceSettings();
    });
  }

  function renderSourceSettings() {
    if (!dom.sourceSettingsBody) return;
    var data = state.data;
    var src = data && data.source;
    dom.sourceSettingsBody.replaceChildren();

    if (!src) {
      if (dom.sourceHealthInline) dom.sourceHealthInline.textContent = '';
      dom.sourceSettingsBody.appendChild(el('div', {
        'class': 'settings-placeholder',
        text: state.connected ? '正在加载采集源状态…' : '无法连接到后端服务，暂无法加载采集源配置。'
      }));
      return;
    }

    var health = effectiveHealth(src);
    var paused = isPaused(src) || !src.enabled;
    if (dom.sourceHealthInline) dom.sourceHealthInline.textContent = '当前状态：' + (HEALTH_LABELS[health] || health);

    /* ---- Status summary card ---- */
    var statusHead = el('div', { 'class': 'subcard-title-row' },
      el('div', { 'class': 'source-name-row' },
        el('span', { 'class': 'source-name', text: src.title || '未命名采集源' }),
        externalAnchor(src.url, 'btn btn-ghost btn-sm', '查看源站', 'external')
      ),
      el('span', { 'class': healthBadgeClass(health), text: HEALTH_LABELS[health] || health })
    );

    function metricCell(label, value, cls, sub) {
      var cell = el('div', { 'class': 'metric-cell' },
        el('div', { 'class': 'metric-label', text: label }),
        el('div', { 'class': 'metric-value' + (cls ? ' ' + cls : ''), text: value })
      );
      if (sub) cell.appendChild(el('div', { 'class': 'metric-sub', text: sub }));
      return cell;
    }
    var failures = src.consecutive_failures || 0;
    var backoffSub = '';
    if (src.paused_reason) backoffSub = '暂停原因：' + src.paused_reason;
    else if (src.host_paused_reason) backoffSub = '主机限流：' + src.host_paused_reason + (src.host_not_before ? '（' + formatShanghai(src.host_not_before) + ' 解除）' : '');
    else if (src.last_error) backoffSub = src.last_error;

    var metricStrip = el('div', { 'class': 'metric-strip' },
      metricCell('当前状态', HEALTH_LABELS[health] || health, health === 'healthy' ? 'is-ok' : (health === 'paused' || health === 'disabled' ? 'is-bad' : 'is-warn')),
      metricCell('上次有效采集', formatShanghai(src.last_validated_at)),
      metricCell('下次计划采集', paused ? '—' : formatShanghai(src.next_due_at)),
      metricCell('连续失败 / 退避', String(failures), failures > 0 ? 'is-bad' : '', backoffSub || (src.last_http ? '上次 HTTP ' + src.last_http : ''))
    );

    var pauseBar;
    if (paused) {
      var reason = src.paused_reason || src.host_paused_reason || (!src.enabled ? '定时采集已停用' : '触发源站保护');
      pauseBar = el('div', { 'class': 'pause-bar is-paused' },
        el('span', { 'class': 'pause-bar-text', text: '采集已暂停：' + reason + '。暂停期间不会把抓取失败当作售罄。' }),
        el('button', {
          type: 'button',
          'class': 'btn btn-warn btn-sm',
          text: state.resuming ? '恢复中…' : '恢复采集',
          disabled: !!state.resuming,
          onclick: resumeSource
        })
      );
    } else {
      pauseBar = el('div', { 'class': 'pause-bar' },
        el('span', { 'class': 'pause-bar-text', text: '定时采集运行中，每 ' + (src.interval_s || 60) + ' 秒轮询一次（附随机抖动）。' }),
        el('button', {
          type: 'button',
          'class': 'btn btn-secondary btn-sm',
          text: state.sourceSaving ? '暂停中…' : '暂停采集',
          disabled: !!state.sourceSaving,
          onclick: pauseSource
        })
      );
    }

    dom.sourceSettingsBody.appendChild(el('div', { 'class': 'subcard' },
      statusHead,
      metricStrip,
      pauseBar
    ));

    /* ---- Polling interval card ---- */
    var initialInterval = (typeof src.interval_s === 'number' && src.interval_s >= 30 && src.interval_s <= 3600) ? src.interval_s : 60;
    var currentInterval = initialInterval;

    var rangeInput = el('input', {
      type: 'range', id: 'src-interval-range', 'class': 'range-input',
      min: '30', max: '3600', step: '10', 'aria-label': '轮询间隔滑块（秒）'
    });
    rangeInput.value = String(currentInterval);
    var numInput = el('input', {
      type: 'number', id: 'src-interval', 'class': 'input interval-number',
      min: '30', max: '3600', step: '1', inputmode: 'numeric', 'aria-label': '轮询间隔（秒）'
    });
    numInput.value = String(currentInterval);

    var presetDefs = [
      { value: 60, label: '60s（推荐）' },
      { value: 120, label: '120s' },
      { value: 300, label: '300s' },
      { value: 600, label: '600s' }
    ];
    var presetBtns = [];
    function syncIntervalUI(val) {
      currentInterval = val;
      rangeInput.value = String(val);
      if (document.activeElement !== numInput) numInput.value = String(val);
      else if (parseInt(numInput.value, 10) !== val) numInput.value = String(val);
      presetBtns.forEach(function (pb) {
        pb.btn.classList.toggle('is-active', pb.value === val);
        pb.btn.setAttribute('aria-pressed', pb.value === val ? 'true' : 'false');
      });
    }
    function applyInterval(val, fromInput) {
      var v = parseInt(val, 10);
      if (!isFinite(v)) return;
      v = Math.max(30, Math.min(3600, v));
      state.sourceFormDirty = true;
      currentInterval = v;
      if (!fromInput) rangeInput.value = String(v);
      presetBtns.forEach(function (pb) {
        pb.btn.classList.toggle('is-active', pb.value === v);
        pb.btn.setAttribute('aria-pressed', pb.value === v ? 'true' : 'false');
      });
    }
    var presetWrap = el('div', { 'class': 'interval-presets', role: 'group', 'aria-label': '快捷轮询周期' });
    presetDefs.forEach(function (pd) {
      var btn = el('button', {
        type: 'button',
        'class': 'preset-pill',
        text: pd.label,
        'aria-pressed': 'false',
        onclick: function () {
          state.sourceFormDirty = true;
          syncIntervalUI(pd.value);
        }
      });
      presetBtns.push({ value: pd.value, btn: btn });
      presetWrap.appendChild(btn);
    });
    rangeInput.addEventListener('input', function () {
      var v = parseInt(rangeInput.value, 10);
      if (!isFinite(v)) return;
      state.sourceFormDirty = true;
      numInput.value = String(v);
      presetBtns.forEach(function (pb) {
        pb.btn.classList.toggle('is-active', pb.value === v);
        pb.btn.setAttribute('aria-pressed', pb.value === v ? 'true' : 'false');
      });
    });
    numInput.addEventListener('input', function () {
      state.sourceFormDirty = true;
      var v = parseInt(numInput.value, 10);
      if (isFinite(v) && v >= 30 && v <= 3600) {
        rangeInput.value = String(v);
        presetBtns.forEach(function (pb) {
          pb.btn.classList.toggle('is-active', pb.value === v);
          pb.btn.setAttribute('aria-pressed', pb.value === v ? 'true' : 'false');
        });
      }
    });

    var saveBtn = el('button', {
      type: 'button',
      'class': 'btn btn-ink',
      text: state.sourceSaving ? '保存中…' : '保存采集设置',
      disabled: !!state.sourceSaving,
      onclick: function (ev) { saveSourceSettings(ev.currentTarget); }
    });

    dom.sourceSettingsBody.appendChild(el('div', { 'class': 'subcard' },
      el('div', { 'class': 'subcard-title-row' },
        el('div', { 'class': 'subcard-title', text: '轮询频率配置' })
      ),
      el('div', { 'class': 'interval-presets-label field-hint', text: '快捷周期预设' }),
      presetWrap,
      el('div', { 'class': 'interval-control-row' },
        rangeInput,
        el('div', { 'class': 'interval-number-wrap' },
          numInput,
          el('span', { 'class': 'interval-unit', text: '秒' })
        )
      ),
      el('div', { 'class': 'field-hint', text: '范围 30–3600 秒（附 ±10% 随机抖动防风控，同主机硬下限 30 秒）' }),
      el('div', { 'class': 'actions-row' }, saveBtn)
    ));

    syncIntervalUI(initialInterval);
  }

  function saveSourceSettings(btn) {
    var src = state.data && state.data.source;
    if (!src || state.sourceSaving) return;
    var intervalEl = $id('src-interval');
    var interval = parseInt(intervalEl ? intervalEl.value : '', 10);
    if (!isFinite(interval) || interval < 30 || interval > 3600) {
      toast('轮询间隔必须为 30–3600 之间的整数秒', 'warning');
      if (intervalEl) intervalEl.focus();
      return;
    }
    state.sourceSaving = true;
    if (btn) {
      btn.disabled = true;
      btn.textContent = '保存中…';
    }
    api('/api/v1/sources/' + encodeURIComponent(src.id), {
      method: 'PATCH',
      body: { enabled: !!src.enabled, interval_s: interval }
    }).then(function (res) {
      var body = res.body || {};
      if (body.source && state.data) state.data.source = body.source;
      state.sourceFormDirty = false;
      state.sourceSaving = false;
      state.etag = null;
      toast('已保存采集设置', 'success');
      renderAll();
      renderSourceSettings();
      scheduleFollowUpPolls();
    }, function (err) {
      state.sourceSaving = false;
      if (btn) {
        btn.disabled = false;
        btn.textContent = '保存采集设置';
      }
      toast(err.message || '保存采集设置失败', 'error');
    });
  }

  /* ------------------------------------------------------------------------
   * View 4 — SMTP settings
   * ---------------------------------------------------------------------- */

  function loadSmtpSettings(force) {
    if (state.smtpLoading) return;
    if (!force && state.smtp && state.smtpDirty) return;
    state.smtpLoading = true;
    state.smtpError = '';
    renderSmtpSettings();
    api('/api/v1/settings/smtp')
      .then(function (res) {
        state.smtp = res.body || {};
        state.smtpPasswordSet = !!(state.smtp && state.smtp.password_set);
        state.smtpError = '';
        if (state.smtpDirty) state.smtpDirty = false;
      }, function (err) {
        state.smtpError = err.message || '加载 SMTP 配置失败';
      })
      .then(function () {
        state.smtpLoading = false;
        renderSmtpSettings();
        updateTemplateRulesCooldownNote();
      });
  }

  function savedSmtpCooldownSeconds() {
    var s = state.smtp;
    if (s && typeof s.test_cooldown_seconds === 'number' && isFinite(s.test_cooldown_seconds)) {
      var n = Math.floor(s.test_cooldown_seconds);
      return n >= 0 ? n : 10;
    }
    return 10;
  }

  function smtpCooldownHintText() {
    var n = savedSmtpCooldownSeconds();
    return n > 0 ? ('每 ' + n + ' 秒可发送一次测试邮件') : '测试邮件不限频';
  }

  function updateSmtpTestNote() {
    var note = $id('smtp-test-note');
    if (!note) return;
    var parts = ['测试邮件使用已保存的配置和模板（' + smtpCooldownHintText() + '）'];
    if (state.smtpDirty) parts.push('当前有未保存的修改，请先点击「保存配置」');
    note.textContent = parts.join('；') + '。';
  }

  function recomputeSmtpTestCooldown() {
    var secs = savedSmtpCooldownSeconds();
    if (secs <= 0) {
      state.smtpTestCooldownUntil = 0;
      return;
    }
    if (state.smtpTestStartedAt) {
      state.smtpTestCooldownUntil = state.smtpTestStartedAt + secs * 1000;
    }
  }

  function applyLocalSmtpCooldownAfterSend() {
    var secs = savedSmtpCooldownSeconds();
    if (secs <= 0 || !state.smtpTestStartedAt) {
      state.smtpTestCooldownUntil = 0;
      return;
    }
    state.smtpTestCooldownUntil = state.smtpTestStartedAt + secs * 1000;
  }

  function renderSmtpResult(box) {
    if (!box) return;
    var r = state.smtpResult;
    box.replaceChildren();
    if (!r) {
      box.hidden = true;
      box.className = 'smtp-receipt';
      return;
    }
    box.hidden = false;
    var kind = (r.kind === 'success' || r.kind === 'error' || r.kind === 'warn') ? r.kind : 'info';
    box.className = 'smtp-receipt receipt-' + kind;
    var iconName = kind === 'success' ? 'check' : kind === 'error' ? 'xcircle' : kind === 'warn' ? 'alert' : 'info';
    var iconWrap = el('span', { 'class': 'banner-icon', 'aria-hidden': 'true' });
    var ic = svgIcon(iconName);
    if (ic) iconWrap.appendChild(ic);
    box.appendChild(iconWrap);
    box.appendChild(el('span', { text: r.text }));
  }

  function smtpCooldownRemaining() {
    if (!state.smtpTestCooldownUntil) return 0;
    var remain = Math.ceil((state.smtpTestCooldownUntil - serverNow()) / 1000);
    if (remain <= 0) {
      state.smtpTestCooldownUntil = 0;
      return 0;
    }
    return remain;
  }

  function updateSmtpTestCooldown() {
    var btn = $id('btn-smtp-test');
    var sel = $id('smtp-test-template');
    if (btn) {
      if (state.smtpTesting) {
        btn.disabled = true;
        btn.textContent = '发送中…';
      } else {
        var cd = smtpCooldownRemaining();
        if (cd > 0) {
          btn.disabled = true;
          btn.textContent = '冷却 ' + cd + 's';
        } else {
          btn.disabled = !!state.smtpSaving;
          btn.textContent = '发送测试邮件';
        }
      }
    }
    if (sel) sel.disabled = !!state.smtpTesting || !!state.smtpSaving;
  }

  function renderSmtpSettings() {
    if (!dom.smtpSettingsBody) return;
    dom.smtpSettingsBody.replaceChildren();

    if (state.smtpLoading && !state.smtp) {
      if (dom.smtpStatusTag) {
        dom.smtpStatusTag.className = 'badge badge-muted';
        dom.smtpStatusTag.textContent = '加载中';
      }
      dom.smtpSettingsBody.appendChild(el('div', { 'class': 'settings-placeholder', text: '正在加载 SMTP 配置…' }));
      return;
    }
    if (!state.smtp) {
      if (dom.smtpStatusTag) {
        dom.smtpStatusTag.className = 'badge badge-danger';
        dom.smtpStatusTag.textContent = '加载失败';
      }
      dom.smtpSettingsBody.appendChild(el('div', { 'class': 'settings-placeholder' },
        (state.smtpError || '无法加载 SMTP 配置。') + ' ',
        el('button', { type: 'button', 'class': 'btn btn-secondary btn-sm', text: '重试', onclick: function () { loadSmtpSettings(true); } })
      ));
      return;
    }

    var s = state.smtp;
    var locked = (s.env_locked && typeof s.env_locked === 'object') ? s.env_locked : {};
    if (dom.smtpStatusTag) {
      dom.smtpStatusTag.className = 'badge ' + (s.configured ? 'badge-watched' : 'badge-warn');
      dom.smtpStatusTag.textContent = s.configured ? '已配置' : '未配置';
    }

    function markDirty() {
      state.smtpDirty = true;
      updateSmtpTestNote();
    }

    function fieldWrap(fieldKey, labelText, control, opts) {
      var o = opts || {};
      var labelRow = el('div', { 'class': 'field-label-row' },
        el('label', { 'class': 'field-label', for: o.id || null, text: labelText })
      );
      if (locked[fieldKey]) {
        labelRow.appendChild(el('span', { 'class': 'env-tag', text: 'ENV 锁定' }));
      }
      if (o.savedTag) {
        labelRow.appendChild(el('span', { 'class': 'saved-tag', text: o.savedTag }));
      }
      var children = [labelRow, control];
      if (o.hint) children.push(el('div', { 'class': 'field-hint', text: o.hint }));
      return el('div', { 'class': 'form-field' + (o.full ? ' is-full' : '') }, children);
    }

    /* ---- Preset cards ---- */
    var hostInput = el('input', {
      type: 'text', id: 'smtp-host', 'class': 'input', placeholder: 'smtp.qq.com',
      autocomplete: 'off', spellcheck: 'false', disabled: !!locked.host
    });
    hostInput.value = s.host || '';
    var portInput = el('input', {
      type: 'number', id: 'smtp-port', 'class': 'input', min: '1', max: '65535', step: '1',
      inputmode: 'numeric', disabled: !!locked.port
    });
    portInput.value = String(s.port || 465);
    var tlsSelect = el('select', { id: 'smtp-tls', 'class': 'select', disabled: !!locked.tls_mode });
    tlsSelect.appendChild(el('option', { value: 'implicit_tls', text: '隐式 TLS（465 · SSL/TLS）' }));
    tlsSelect.appendChild(el('option', { value: 'starttls', text: 'STARTTLS（587 · 升级加密）' }));
    tlsSelect.value = s.tls_mode === 'starttls' ? 'starttls' : 'implicit_tls';

    var presetEntries = [];
    function syncPresetActive() {
      var curHost = hostInput.value.trim().toLowerCase();
      var knownMatch = false;
      presetEntries.forEach(function (entry) {
        if (entry.preset.key === 'custom') return;
        var m = entry.preset.host === curHost;
        entry.btn.classList.toggle('is-active', m);
        entry.btn.setAttribute('aria-pressed', m ? 'true' : 'false');
        if (m) knownMatch = true;
      });
      presetEntries.forEach(function (entry) {
        if (entry.preset.key === 'custom') {
          entry.btn.classList.toggle('is-active', !knownMatch);
          entry.btn.setAttribute('aria-pressed', !knownMatch ? 'true' : 'false');
        }
      });
    }

    var presetRow = el('div', { 'class': 'smtp-presets' });
    SMTP_PRESETS.forEach(function (preset) {
      var checkWrap = el('span', { 'class': 'preset-check', 'aria-hidden': 'true' });
      var checkIc = svgIcon('check');
      if (checkIc) checkWrap.appendChild(checkIc);
      var btn = el('button', { type: 'button', 'class': 'smtp-preset-card', 'aria-pressed': 'false' },
        checkWrap,
        el('span', { 'class': 'preset-name', text: preset.label }),
        el('span', { 'class': 'preset-meta', text: preset.note }),
        el('span', { 'class': 'preset-tls', text: preset.tls })
      );
      var entry = { preset: preset, btn: btn };
      presetEntries.push(entry);
      btn.addEventListener('click', function () {
        if (preset.key !== 'custom') {
          if (!locked.host) hostInput.value = preset.host;
          if (!locked.port) portInput.value = String(preset.port);
          if (!locked.tls_mode) tlsSelect.value = preset.tls_mode;
          markDirty();
          syncPresetActive();
        } else {
          if (!locked.host) hostInput.focus();
        }
      });
      presetRow.appendChild(btn);
    });

    var tip = el('div', { 'class': 'tip-callout' },
      el('span', { 'class': 'banner-icon', 'aria-hidden': 'true' }, svgIcon('alert')),
      el('span', { text: 'QQ / 163 邮箱密码栏请填写 16 位「客户端授权码」，而非邮箱登录密码；发件地址需与登录账号保持一致。' })
    );

    /* ---- Fields ---- */
    var userInput = el('input', {
      type: 'text', id: 'smtp-username', 'class': 'input', placeholder: '登录账号 / 邮箱地址',
      autocomplete: 'off', spellcheck: 'false', disabled: !!locked.username
    });
    userInput.value = s.username || '';

    var passInput = el('input', {
      type: 'password', id: 'smtp-password', 'class': 'input', autocomplete: 'new-password',
      disabled: !!locked.password
    });
    passInput.value = '';
    if (locked.password) passInput.placeholder = '由环境变量提供，界面不可修改';
    else if (s.password_set) passInput.placeholder = '已加密保存 · 留空不修改';
    else passInput.placeholder = '请输入 SMTP 密码或邮箱授权码';

    var clearPassInput = el('input', { type: 'checkbox', id: 'smtp-clear-pass', disabled: !!locked.password });
    var clearPassWrap = null;
    if (s.password_set && !locked.password) {
      clearPassWrap = el('div', { 'class': 'form-field is-full' },
        el('label', { 'class': 'check-row' },
          clearPassInput,
          el('span', null,
            el('strong', { text: '清除已保存的密码' }),
            el('small', { text: '勾选后保存将删除已加密保存的密码；若同时填写新密码则以新密码为准' })
          )
        )
      );
    }

    var fromInput = el('input', {
      type: 'email', id: 'smtp-from', 'class': 'input', placeholder: '发件地址，需与登录账号一致',
      autocomplete: 'off', spellcheck: 'false', disabled: !!locked.from
    });
    fromInput.value = s.from || '';

    var toInput = el('input', {
      type: 'text', id: 'smtp-to', 'class': 'input', placeholder: '收件地址，多个用英文逗号分隔（1~3 个）',
      autocomplete: 'off', spellcheck: 'false', disabled: !!locked.to
    });
    toInput.value = s.to || '';

    [hostInput, portInput, tlsSelect, userInput, passInput, fromInput, toInput].forEach(function (input) {
      input.addEventListener('input', markDirty);
      input.addEventListener('change', markDirty);
    });
    clearPassInput.addEventListener('change', markDirty);
    hostInput.addEventListener('input', syncPresetActive);
    tlsSelect.addEventListener('change', function () {
      if (!locked.port) {
        var curPortRaw = portInput.value.trim();
        if (curPortRaw === '465' || curPortRaw === '587') {
          portInput.value = tlsSelect.value === 'starttls' ? '587' : '465';
        }
      }
      markDirty();
    });

    var formGrid = el('div', { 'class': 'form-grid' },
      fieldWrap('host', 'SMTP 主机', hostInput, {
        id: 'smtp-host',
        hint: '例如 smtp.qq.com / smtp.163.com / smtp.gmail.com'
      }),
      fieldWrap('port', '端口', portInput, {
        id: 'smtp-port',
        hint: '465 对应隐式 TLS，587 对应 STARTTLS'
      }),
      fieldWrap('tls_mode', '加密方式', tlsSelect, {
        id: 'smtp-tls',
        hint: '强制 TLS ≥ 1.2 并校验服务端证书'
      }),
      fieldWrap('username', '登录账号', userInput, {
        id: 'smtp-username',
        hint: '通常为完整邮箱地址'
      }),
      fieldWrap('password', '密码 / 授权码', passInput, {
        id: 'smtp-password',
        savedTag: (s.password_set && !locked.password) ? '已加密保存 · 留空不修改' : '',
        hint: s.password_set
          ? '已保存加密密码（不回显明文）；留空保持不变。'
          : '密码经 AES-256-GCM 加密存储，接口永不回显明文。'
      }),
      fieldWrap('from', '发件人地址', fromInput, {
        id: 'smtp-from',
        hint: 'QQ / 163 邮箱需与登录账号一致'
      }),
      fieldWrap('to', '收件人地址', toInput, {
        id: 'smtp-to',
        full: true,
        hint: '支持 1~3 个收件人，使用英文逗号分隔，例如 a@example.com,b@example.com'
      })
    );
    if (clearPassWrap) formGrid.appendChild(clearPassWrap);

    /* ---- Test cooldown (seconds) ---- */
    var savedCooldown = savedSmtpCooldownSeconds();
    var cooldownInput = el('input', {
      type: 'number',
      id: 'smtp-test-cooldown',
      'class': 'input smtp-cooldown-input',
      min: '0',
      max: '300',
      step: '1',
      inputmode: 'numeric',
      autocomplete: 'off',
      'aria-describedby': 'smtp-test-cooldown-hint smtp-test-cooldown-error'
    });
    cooldownInput.value = String(savedCooldown);
    var cooldownError = el('div', { id: 'smtp-test-cooldown-error', 'class': 'field-error', role: 'alert', hidden: true });
    var cooldownField = el('div', { 'class': 'form-field is-full smtp-cooldown-field' },
      el('div', { 'class': 'field-label-row' },
        el('label', { 'class': 'field-label', for: 'smtp-test-cooldown', text: '测试邮件冷却（秒）' })
      ),
      cooldownInput,
      cooldownError,
      el('div', { 'class': 'field-hint', id: 'smtp-test-cooldown-hint', text: '0 表示不限频，默认 10 秒' })
    );
    cooldownInput.addEventListener('input', function () {
      markDirty();
      clearSmtpCooldownError();
    });
    cooldownInput.addEventListener('change', function () {
      markDirty();
      clearSmtpCooldownError();
    });
    formGrid.appendChild(cooldownField);

    var resultBox = el('div', { id: 'smtp-result', 'class': 'smtp-receipt', hidden: true });
    renderSmtpResult(resultBox);

    var saveBtn = el('button', {
      type: 'button',
      id: 'btn-smtp-save',
      'class': 'btn btn-ink',
      text: state.smtpSaving ? '保存中…' : '保存配置',
      disabled: !!state.smtpSaving || !!state.smtpTesting,
      onclick: function (ev) { saveSmtpSettings(ev.currentTarget); }
    });

    var testTemplateSelect = el('select', {
      id: 'smtp-test-template',
      'class': 'select select-sm smtp-test-template-select',
      'aria-label': '测试模板'
    });
    SMTP_TEST_TEMPLATES.forEach(function (opt) {
      testTemplateSelect.appendChild(el('option', { value: opt.value, text: opt.label }));
    });
    var curTestTemplate = TEMPLATE_KINDS.indexOf(state.smtpTestTemplate) !== -1 ? state.smtpTestTemplate : 'test';
    state.smtpTestTemplate = curTestTemplate;
    testTemplateSelect.value = curTestTemplate;
    testTemplateSelect.addEventListener('change', function () {
      var v = testTemplateSelect.value;
      state.smtpTestTemplate = TEMPLATE_KINDS.indexOf(v) !== -1 ? v : 'test';
      updateSmtpTestNote();
    });

    var testBtn = el('button', {
      type: 'button',
      id: 'btn-smtp-test',
      'class': 'btn btn-secondary',
      text: state.smtpTesting ? '发送中…' : '发送测试邮件',
      disabled: !!state.smtpSaving || !!state.smtpTesting || smtpCooldownRemaining() > 0,
      onclick: function (ev) { testSmtp(ev.currentTarget); }
    });
    var testGroup = el('div', { 'class': 'smtp-test-group' },
      el('label', { 'class': 'sr-only', for: 'smtp-test-template', text: '测试模板' }),
      testTemplateSelect,
      testBtn
    );

    var extraHints = [];
    if (s.allow_private_net) {
      extraHints.push(el('div', { 'class': 'field-hint', text: '当前部署允许访问内网 / 回环 SMTP 地址（SMTP_ALLOW_PRIVATE_NET=true）。' }));
    }
    var anyLocked = Object.keys(locked).some(function (k) { return !!locked[k]; });
    if (anyLocked) {
      extraHints.push(el('div', { 'class': 'field-hint', text: '标记为「ENV 锁定」的字段由环境变量提供，界面不可修改。' }));
    }

    var actions = el('div', { 'class': 'actions-row smtp-actions-row' }, saveBtn, testGroup);
    var testNote = el('div', { id: 'smtp-test-note', 'class': 'field-hint', role: 'status' });

    dom.smtpSettingsBody.appendChild(el('div', { 'class': 'settings-section' },
      el('div', { 'class': 'section-title', text: '快捷邮局预设' }),
      presetRow,
      tip,
      formGrid,
      extraHints,
      actions,
      testNote,
      resultBox
    ));

    syncPresetActive();
    updateSmtpTestCooldown();
    updateSmtpTestNote();
  }

  function showSmtpCooldownError(msg) {
    var errEl = $id('smtp-test-cooldown-error');
    var inputEl = $id('smtp-test-cooldown');
    if (errEl) {
      errEl.textContent = msg;
      errEl.hidden = false;
    }
    if (inputEl) {
      inputEl.classList.add('is-invalid');
      try { inputEl.focus(); } catch (e) { /* ignore */ }
    }
  }

  function clearSmtpCooldownError() {
    var errEl = $id('smtp-test-cooldown-error');
    var inputEl = $id('smtp-test-cooldown');
    if (errEl) {
      errEl.hidden = true;
      errEl.textContent = '';
    }
    if (inputEl) inputEl.classList.remove('is-invalid');
  }

  function saveSmtpSettings(btn) {
    if (state.smtpSaving || state.smtpTesting) return;
    var hostEl = $id('smtp-host');
    var portEl = $id('smtp-port');
    var tlsEl = $id('smtp-tls');
    var userEl = $id('smtp-username');
    var passEl = $id('smtp-password');
    var clearEl = $id('smtp-clear-pass');
    var fromEl = $id('smtp-from');
    var toEl = $id('smtp-to');
    var cooldownEl = $id('smtp-test-cooldown');
    if (!hostEl || !portEl || !tlsEl || !fromEl || !toEl) return;
    clearSmtpCooldownError();

    var host = hostEl.value.trim();
    var port = parseInt(portEl.value, 10);
    var tlsMode = tlsEl.value === 'starttls' ? 'starttls' : 'implicit_tls';
    var username = userEl ? userEl.value.trim() : '';
    var password = passEl ? passEl.value : '';
    var clearPassword = !!(clearEl && clearEl.checked);
    var from = fromEl.value.trim();
    var toRaw = toEl.value.replace(/[，；;]/g, ',');
    var toList = toRaw.split(',').map(function (x) { return x.trim(); }).filter(function (x) { return x !== ''; });

    if (!host) { toast('请填写 SMTP 主机地址', 'warning'); hostEl.focus(); return; }
    if (!isFinite(port) || port < 1 || port > 65535) { toast('端口必须为 1–65535 之间的整数', 'warning'); portEl.focus(); return; }
    if (!from || !EMAIL_RE.test(from)) { toast('请填写有效的发件邮箱地址', 'warning'); fromEl.focus(); return; }
    if (toList.length < 1 || toList.length > 3) { toast('收件地址需为 1~3 个，使用英文逗号分隔', 'warning'); toEl.focus(); return; }
    for (var i = 0; i < toList.length; i++) {
      if (!EMAIL_RE.test(toList[i])) {
        toast('收件地址格式不正确：' + toList[i], 'warning');
        toEl.focus();
        return;
      }
    }

    var cooldownRaw = cooldownEl ? cooldownEl.value.trim() : '';
    if (cooldownRaw === '' || !/^\d+$/.test(cooldownRaw)) {
      showSmtpCooldownError('请输入 0–300 之间的整数（0 表示不限频）');
      toast('测试邮件冷却必须为 0–300 之间的整数', 'warning');
      return;
    }
    var cooldownSec = parseInt(cooldownRaw, 10);
    if (!isFinite(cooldownSec) || cooldownSec < 0 || cooldownSec > 300) {
      showSmtpCooldownError('测试邮件冷却需在 0–300 之间');
      toast('测试邮件冷却必须为 0–300 之间的整数', 'warning');
      return;
    }

    var payload = {
      host: host,
      port: port,
      tls_mode: tlsMode,
      username: username,
      password: password,
      clear_password: clearPassword,
      from: from,
      to: toList.join(','),
      test_cooldown_seconds: cooldownSec
    };

    state.smtpSaving = true;
    var testBtn = $id('btn-smtp-test');
    var testSel = $id('smtp-test-template');
    if (btn) { btn.disabled = true; btn.textContent = '保存中…'; }
    if (testBtn) testBtn.disabled = true;
    if (testSel) testSel.disabled = true;

    api('/api/v1/settings/smtp', { method: 'PUT', body: payload })
      .then(function (res) {
        state.smtp = res.body || {};
        state.smtpPasswordSet = !!(state.smtp && state.smtp.password_set);
        state.smtpDirty = false;
        state.smtpSaving = false;
        state.smtpResult = null;
        recomputeSmtpTestCooldown();
        if (state.data) state.data.smtp_configured = !!state.smtp.configured;
        toast('SMTP 配置已保存', 'success');
        renderSmtpSettings();
        updateTemplateRulesCooldownNote();
        renderHeader();
        renderBanners();
      }, function (err) {
        state.smtpSaving = false;
        if (btn) { btn.disabled = false; btn.textContent = '保存配置'; }
        updateSmtpTestCooldown();
        updateSmtpTestNote();
        toast(err.message || '保存 SMTP 配置失败', 'error');
      });
  }

  function testSmtp(btn) {
    if (state.smtpTesting || state.smtpSaving) return;
    if (smtpCooldownRemaining() > 0) {
      updateSmtpTestCooldown();
      return;
    }
    var selEl = $id('smtp-test-template');
    var templateKind = selEl && TEMPLATE_KINDS.indexOf(selEl.value) !== -1 ? selEl.value : state.smtpTestTemplate;
    if (TEMPLATE_KINDS.indexOf(templateKind) === -1) templateKind = 'test';
    state.smtpTestTemplate = templateKind;

    state.smtpTesting = true;
    state.smtpTestStartedAt = serverNow();
    state.smtpTestCooldownUntil = 0;
    if (btn) { btn.disabled = true; btn.textContent = '发送中…'; }
    var saveBtn = $id('btn-smtp-save');
    if (saveBtn) saveBtn.disabled = true;
    updateSmtpTestCooldown();

    api('/api/v1/settings/smtp/test', { method: 'POST', body: { template: templateKind } })
      .then(function (res) {
        var body = res.body || {};
        if (body.ok === false) {
          state.smtpResult = {
            kind: 'error',
            text: '测试发送失败' +
              (body.elapsed_ms !== undefined ? '（耗时 ' + body.elapsed_ms + ' ms）' : '') +
              '：' + (body.error || body.message || '未知错误')
          };
          toast('测试邮件发送失败', 'error');
        } else {
          state.smtpResult = {
            kind: 'success',
            text: '测试邮件已由 SMTP 服务器接收' +
              (body.elapsed_ms !== undefined ? '（耗时 ' + body.elapsed_ms + ' ms）' : '') +
              (body.message ? '：' + body.message : '') +
              '。请检查收件箱；若未收到，请查看垃圾邮件 / 垃圾箱并确认发件地址已加入白名单。'
          };
          toast('测试邮件已发送，请检查收件箱（含垃圾箱）', 'success');
        }
        applyLocalSmtpCooldownAfterSend();
      }, function (err) {
        if (err.status === 429) {
          var fallback = savedSmtpCooldownSeconds();
          var secs = retryAfterSecondsFrom(err, fallback > 0 ? fallback : 1);
          state.smtpTestCooldownUntil = serverNow() + secs * 1000;
          var retryAt = err.body && err.body.retry_at;
          state.smtpResult = {
            kind: 'warn',
            text: '测试邮件冷却中：' + (err.message || '请稍后再试') +
              (retryAt ? '。可重试时间：' + parseRetryAt(retryAt) : '') +
              '（约 ' + secs + ' 秒后）'
          };
          toast('测试邮件冷却中，请 ' + secs + ' 秒后再试', 'warning');
        } else if (err.body && err.body.ok === false) {
          var b = err.body;
          state.smtpResult = {
            kind: 'error',
            text: '测试发送失败' +
              (b.elapsed_ms !== undefined ? '（耗时 ' + b.elapsed_ms + ' ms）' : '') +
              '：' + (b.error || err.message || '未知错误')
          };
          toast('测试邮件发送失败', 'error');
          applyLocalSmtpCooldownAfterSend();
        } else {
          state.smtpResult = { kind: 'error', text: '测试发送失败：' + (err.message || '请求失败') };
          toast(err.message || '测试邮件发送失败', 'error');
        }
      })
      .then(function () {
        state.smtpTesting = false;
        if (saveBtn) saveBtn.disabled = false;
        var box = $id('smtp-result');
        if (box) renderSmtpResult(box);
        updateSmtpTestCooldown();
      });
  }

  /* ------------------------------------------------------------------------
   * M10 — Notification templates editor & sandboxed preview
   * ---------------------------------------------------------------------- */

  function cloneTemplate(src) {
    var t = (src && typeof src === 'object') ? src : {};
    return {
      mode: (t.mode === 'text' || t.mode === 'custom_html') ? t.mode : 'card',
      accent_color: typeof t.accent_color === 'string' ? t.accent_color : '',
      subject: typeof t.subject === 'string' ? t.subject : '',
      body_text: typeof t.body_text === 'string' ? t.body_text : '',
      custom_html: typeof t.custom_html === 'string' ? t.custom_html : ''
    };
  }

  function cloneTemplateMap(src) {
    var out = {};
    TEMPLATE_KINDS.forEach(function (k) {
      out[k] = cloneTemplate(src && src[k]);
    });
    return out;
  }

  function normalizeTemplateMap(raw, fallback) {
    if (!raw || typeof raw !== 'object') return null;
    var out = {};
    for (var i = 0; i < TEMPLATE_KINDS.length; i++) {
      var k = TEMPLATE_KINDS[i];
      if (!raw[k] || typeof raw[k] !== 'object') return null;
      out[k] = cloneTemplate(raw[k]);
      if (!out[k].accent_color) {
        out[k].accent_color = (fallback && fallback[k] && fallback[k].accent_color) || TEMPLATE_DEFAULT_ACCENTS[k];
      }
    }
    return out;
  }

  function templateEqual(a, b) {
    if (!a || !b) return false;
    return a.mode === b.mode &&
      a.accent_color === b.accent_color &&
      a.subject === b.subject &&
      a.body_text === b.body_text &&
      a.custom_html === b.custom_html;
  }

  function isKindDirty(kind) {
    var t = state.templates;
    if (!t.drafts || !t.snapshot) return false;
    return !templateEqual(t.drafts[kind], t.snapshot[kind]);
  }

  function anyTemplateDirty() {
    for (var i = 0; i < TEMPLATE_KINDS.length; i++) {
      if (isKindDirty(TEMPLATE_KINDS[i])) return true;
    }
    return false;
  }

  function currentTemplateDraft() {
    var t = state.templates;
    if (!t.drafts) return null;
    return t.drafts[t.kind] || null;
  }

  function utf8ByteLength(str) {
    var s = typeof str === 'string' ? str : '';
    if (typeof TextEncoder !== 'undefined') {
      try { return new TextEncoder().encode(s).length; } catch (e) { /* fall through */ }
    }
    var bytes = 0;
    for (var i = 0; i < s.length; i++) {
      var code = s.charCodeAt(i);
      if (code < 0x80) bytes += 1;
      else if (code < 0x800) bytes += 2;
      else if (code >= 0xD800 && code <= 0xDBFF) {
        bytes += 4;
        i++;
      } else bytes += 3;
    }
    return bytes;
  }

  function dedupeWarnings(arr) {
    var out = [];
    var seen = {};
    if (!Array.isArray(arr)) return out;
    for (var i = 0; i < arr.length; i++) {
      var w = arr[i];
      if (typeof w !== 'string') continue;
      var s = w.trim();
      if (!s || seen[s]) continue;
      seen[s] = true;
      out.push(s);
    }
    return out;
  }

  function updateTemplateRulesCooldownNote() {
    var note = $id('et-rules-cooldown-note');
    if (!note) return;
    note.textContent = '测试邮件冷却沿用上方已保存设置：' + smtpCooldownHintText() + '（0 表示不限频）。';
  }

  function loadEmailTemplates(force) {
    var t = state.templates;
    if (t.loading) {
      renderEmailTemplates();
      return;
    }
    if (!force && t.loaded && anyTemplateDirty()) {
      renderEmailTemplates();
      return;
    }
    var wasLoaded = t.loaded;
    t.loading = true;
    t.error = '';
    var seq = ++t.loadSeq;
    renderEmailTemplates();
    api('/api/v1/settings/email-templates').then(function (res) {
      if (seq !== t.loadSeq) return;
      var body = res.body || {};
      var snap = normalizeTemplateMap(body.templates, body.defaults);
      var defs = normalizeTemplateMap(body.defaults, null);
      if (!snap) {
        t.loading = false;
        t.error = '服务端返回的邮件模板数据格式异常';
        renderEmailTemplates();
        return;
      }
      var preserveDrafts = wasLoaded && anyTemplateDirty();
      t.snapshot = snap;
      t.defaults = defs || cloneTemplateMap(snap);
      t.variables = (body.variables && typeof body.variables === 'object') ? body.variables : {};
      t.html_allowlist = (body.html_allowlist && typeof body.html_allowlist === 'object') ? body.html_allowlist : null;
      if (!preserveDrafts) {
        t.drafts = cloneTemplateMap(snap);
        t.warnings = { stock: [], alert: [], recovery: [], test: [] };
        t.warningsStale = { stock: false, alert: false, recovery: false, test: false };
        t.fieldError = null;
        t.lastField = null;
      }
      if (TEMPLATE_KINDS.indexOf(t.kind) === -1) t.kind = 'stock';
      t.loaded = true;
      t.loading = false;
      t.error = '';
      renderEmailTemplates();
    }, function (err) {
      if (seq !== t.loadSeq) return;
      t.loading = false;
      t.error = (err && err.message) || '加载邮件模板失败';
      renderEmailTemplates();
    });
  }

  function getTemplateFieldEl(field) {
    if (field === 'subject') return $id('et-subject');
    if (field === 'body_text') return $id('et-body-text');
    if (field === 'custom_html') return $id('et-custom-html');
    return null;
  }

  function templateFieldVisible(field) {
    var draft = currentTemplateDraft();
    if (!draft) return false;
    if (field === 'subject') return true;
    if (field === 'body_text') return true;
    if (field === 'custom_html') return draft.mode === 'custom_html';
    return false;
  }

  function rememberTemplateField(field, input) {
    if (!input) return;
    var start = input.selectionStart;
    var end = input.selectionEnd;
    if (typeof start !== 'number') start = input.value.length;
    if (typeof end !== 'number') end = start;
    state.templates.lastField = {
      kind: state.templates.kind,
      field: field,
      start: start,
      end: end
    };
  }

  function syncDraftFromDom() {
    var draft = currentTemplateDraft();
    if (!draft) return;
    var subj = $id('et-subject');
    var body = $id('et-body-text');
    var html = $id('et-custom-html');
    var accent = $id('et-accent-color');
    if (subj) draft.subject = subj.value;
    if (body) draft.body_text = body.value;
    if (html) draft.custom_html = html.value;
    if (accent) draft.accent_color = accent.value;
  }

  function syncAccentUI() {
    if (!dom.emailTemplates) return;
    var input = $id('et-accent-color');
    var swatch = $id('et-accent-swatch');
    if (!input) return;
    var val = input.value;
    var valid = ACCENT_HEX_RE.test(val);
    if (swatch) swatch.style.backgroundColor = valid ? val : 'transparent';
    $all('.et-accent-preset', dom.emailTemplates).forEach(function (btn) {
      var active = valid && String(btn.getAttribute('data-accent') || '').toLowerCase() === val.toLowerCase();
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
  }

  function updateTemplateCounters() {
    var draft = currentTemplateDraft();
    if (!draft) return;
    var subj = $id('et-subject');
    var body = $id('et-body-text');
    var html = $id('et-custom-html');
    var subjCount = $id('et-subject-count');
    if (subjCount) {
      var sc = runeCount(subj ? subj.value : draft.subject);
      subjCount.textContent = sc + ' / 200';
      subjCount.classList.toggle('is-over', sc > 200);
    }
    var bodyCount = $id('et-body-count');
    if (bodyCount) {
      var bc = runeCount(body ? body.value : draft.body_text);
      bodyCount.textContent = bc + ' / 8000';
      bodyCount.classList.toggle('is-over', bc > 8000);
    }
    var htmlCount = $id('et-html-count');
    if (htmlCount) {
      var hb = utf8ByteLength(html ? html.value : draft.custom_html);
      htmlCount.textContent = hb + ' / 32768';
      htmlCount.classList.toggle('is-over', hb > 32768);
    }
    syncAccentUI();
  }

  function showTemplateFieldError(field, message) {
    state.templates.fieldError = { kind: state.templates.kind, field: field, message: message };
    var map = { subject: 'et-subject-error', body_text: 'et-body-error', custom_html: 'et-html-error', accent_color: 'et-accent-error' };
    var errEl = map[field] ? $id(map[field]) : null;
    var input = getTemplateFieldEl(field) || (field === 'accent_color' ? $id('et-accent-color') : null);
    if (errEl) {
      errEl.textContent = message;
      errEl.hidden = false;
    }
    if (input) {
      input.classList.add('is-invalid');
      try { input.focus(); } catch (e) { /* ignore */ }
      if (typeof input.scrollIntoView === 'function') {
        try { input.scrollIntoView({ block: 'center' }); } catch (e2) { /* ignore */ }
      }
    } else {
      var general = $id('et-error');
      if (general) {
        general.textContent = (TEMPLATE_KIND_LABELS[state.templates.kind] || '') + '：' + message;
        general.hidden = false;
      }
    }
  }

  function clearTemplateFieldError(field) {
    var t = state.templates;
    if (t.fieldError && t.fieldError.kind === t.kind && (!field || t.fieldError.field === field)) {
      t.fieldError = null;
    }
    if (!field) return;
    var map = { subject: 'et-subject-error', body_text: 'et-body-error', custom_html: 'et-html-error', accent_color: 'et-accent-error' };
    if (!map[field]) return;
    var errEl = $id(map[field]);
    if (errEl) {
      errEl.hidden = true;
      errEl.textContent = '';
    }
    var input = getTemplateFieldEl(field) || (field === 'accent_color' ? $id('et-accent-color') : null);
    if (input) input.classList.remove('is-invalid');
  }

  function updateKindPills() {
    if (!dom.emailTemplates) return;
    var t = state.templates;
    $all('[data-et-kind]', dom.emailTemplates).forEach(function (btn) {
      var k = btn.getAttribute('data-et-kind');
      if (TEMPLATE_KINDS.indexOf(k) === -1) return;
      var active = k === t.kind;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
      var dirty = isKindDirty(k);
      var warns = (t.warnings[k] && t.warnings[k].length) ? t.warnings[k].length : 0;
      var meta = btn.querySelector('.et-kind-meta');
      if (meta) {
        meta.replaceChildren();
        if (dirty) {
          meta.appendChild(el('span', { 'class': 'et-kind-flag et-kind-dirty', text: '未保存' }));
        }
        if (warns) {
          var wIcon = el('span', { 'class': 'et-kind-flag et-kind-warn', 'aria-hidden': 'true' });
          var ic = svgIcon('alert');
          if (ic) wIcon.appendChild(ic);
          wIcon.appendChild(document.createTextNode(String(warns)));
          meta.appendChild(wIcon);
        }
      }
      var desc = TEMPLATE_KIND_LABELS[k] || k;
      var extras = [];
      if (dirty) extras.push('有未保存的修改');
      if (warns) extras.push('有 ' + warns + ' 条清洗警告');
      btn.setAttribute('aria-label', extras.length ? desc + '（' + extras.join('，') + '）' : desc);
      if (extras.length) btn.title = desc + '：' + extras.join('，');
      else btn.removeAttribute('title');
    });
  }

  function updateTemplateIndicators() {
    var statusEl = $id('email-templates-status');
    if (statusEl) {
      var dirty = anyTemplateDirty();
      statusEl.className = 'badge ' + (dirty ? 'badge-warn' : 'badge-muted');
      statusEl.textContent = dirty ? '有未保存的修改' : '已保存';
    }
    updateKindPills();
  }

  function renderEditorWarnings() {
    var box = $id('et-warnings');
    if (!box) return;
    var t = state.templates;
    var kind = t.kind;
    var items = dedupeWarnings(t.warnings[kind] || []);
    box.replaceChildren();
    if (!items.length) {
      box.hidden = true;
      box.className = 'et-warnings';
      return;
    }
    var stale = !!t.warningsStale[kind];
    box.hidden = false;
    box.className = 'et-warnings' + (stale ? ' is-stale' : '');
    var head = el('div', { 'class': 'et-warnings-title' });
    var iconWrap = el('span', { 'class': 'et-warnings-icon', 'aria-hidden': 'true' });
    var ic = svgIcon('alert');
    if (ic) iconWrap.appendChild(ic);
    head.appendChild(iconWrap);
    head.appendChild(el('span', {
      text: stale ? '上次预览/保存返回的警告（内容已修改，请重新预览）' : '预览/保存返回的清洗与占位符警告'
    }));
    box.appendChild(head);
    var ul = el('ul', { 'class': 'et-warnings-list' });
    items.forEach(function (w) { ul.appendChild(el('li', { text: w })); });
    box.appendChild(ul);
    if (stale) {
      box.appendChild(el('div', { 'class': 'et-warnings-stale-note', text: '模板已修改，请重新点击「预览效果」或「保存模板」以更新清洗结果。' }));
    }
  }

  function onTemplateDraftEdited() {
    var t = state.templates;
    var kind = t.kind;
    if (t.warnings[kind] && t.warnings[kind].length) {
      t.warningsStale[kind] = true;
    }
    var general = $id('et-error');
    if (general && !general.hidden) {
      general.hidden = true;
      general.textContent = '';
    }
    updateTemplateIndicators();
    renderEditorWarnings();
  }

  function insertTemplateVariable(name) {
    if (typeof name !== 'string' || !name) return;
    var t = state.templates;
    var kind = t.kind;
    var draft = currentTemplateDraft();
    if (!draft) return;
    var token = '{{' + name + '}}';
    var lf = t.lastField;
    var field = 'subject';
    var input = null;
    if (lf && lf.kind === kind && templateFieldVisible(lf.field)) {
      input = getTemplateFieldEl(lf.field);
      if (input) field = lf.field;
    }
    if (!input) {
      field = 'subject';
      input = getTemplateFieldEl('subject');
    }
    if (!input) return;
    var val = input.value;
    var start;
    var end;
    if (lf && lf.kind === kind && lf.field === field) {
      start = lf.start;
      end = lf.end;
      if (typeof start !== 'number' || start < 0 || start > val.length) start = val.length;
      if (typeof end !== 'number' || end < start || end > val.length) end = start;
    } else {
      start = val.length;
      end = val.length;
    }
    var next = val.slice(0, start) + token + val.slice(end);
    input.value = next;
    draft[field] = next;
    var pos = start + token.length;
    clearTemplateFieldError(field);
    updateTemplateCounters();
    onTemplateDraftEdited();
    try {
      input.focus();
      if (typeof input.setSelectionRange === 'function') input.setSelectionRange(pos, pos);
    } catch (e) { /* ignore */ }
    t.lastField = { kind: kind, field: field, start: pos, end: pos };
  }

  function selectTemplateKind(kind) {
    if (TEMPLATE_KINDS.indexOf(kind) === -1) return;
    if (state.templates.kind === kind) return;
    syncDraftFromDom();
    state.templates.kind = kind;
    state.templates.fieldError = null;
    state.templates.lastField = null;
    renderEmailTemplates();
    var btn = dom.emailTemplates ? dom.emailTemplates.querySelector('[data-et-kind="' + kind + '"]') : null;
    if (btn) {
      try { btn.focus(); } catch (e) { /* ignore */ }
    }
  }

  function selectTemplateMode(mode) {
    if (mode !== 'card' && mode !== 'text' && mode !== 'custom_html') return;
    syncDraftFromDom();
    var draft = currentTemplateDraft();
    if (!draft || draft.mode === mode) return;
    draft.mode = mode;
    state.templates.fieldError = null;
    var lf = state.templates.lastField;
    if (lf && lf.field === 'custom_html' && mode !== 'custom_html') state.templates.lastField = null;
    var kind = state.templates.kind;
    if (state.templates.warnings[kind] && state.templates.warnings[kind].length) {
      state.templates.warningsStale[kind] = true;
    }
    renderEmailTemplates();
    var btn = dom.emailTemplates ? dom.emailTemplates.querySelector('[data-et-mode="' + mode + '"]') : null;
    if (btn) {
      try { btn.focus(); } catch (e) { /* ignore */ }
    }
  }

  function loadDefaultTemplateHtml() {
    var t = state.templates;
    var kind = t.kind;
    var def = t.defaults && t.defaults[kind];
    var area = $id('et-custom-html');
    var draft = currentTemplateDraft();
    if (!def || !area || !draft) return;
    var starter = typeof def.custom_html === 'string' ? def.custom_html : '';
    function applyStarter() {
      var areaNow = $id('et-custom-html');
      var draftNow = currentTemplateDraft();
      if (!areaNow || !draftNow) return;
      areaNow.value = starter;
      draftNow.custom_html = starter;
      clearTemplateFieldError('custom_html');
      updateTemplateCounters();
      onTemplateDraftEdited();
      try { areaNow.focus(); } catch (e) { /* ignore */ }
    }
    if (area.value.trim() !== '' && area.value !== starter) {
      openConfirm({
        title: '载入默认卡片 HTML？',
        message: '当前自定义 HTML 源码将被默认起始模板覆盖；此操作不会自动保存，保存前仍可继续编辑。',
        confirmLabel: '载入默认 HTML',
        cancelLabel: '取消',
        onConfirm: applyStarter
      });
    } else {
      applyStarter();
    }
  }

  function validateTemplateDraft(kind, tpl) {
    if (!tpl) return { field: 'subject', message: '模板数据缺失' };
    var mode = tpl.mode;
    if (mode !== 'card' && mode !== 'text' && mode !== 'custom_html') {
      return { field: 'subject', message: '模板模式无效' };
    }
    var subject = tpl.subject || '';
    if (/[\u0000-\u001f\u007f]/.test(subject)) {
      return { field: 'subject', message: '邮件主题不能包含换行或其他控制字符' };
    }
    var trimmedSubj = subject.trim();
    var subjLen = runeCount(trimmedSubj);
    if (subjLen < 1) return { field: 'subject', message: '请填写邮件主题' };
    if (subjLen > 200) return { field: 'subject', message: '邮件主题不能超过 200 个字符（当前 ' + subjLen + '）' };
    if (!ACCENT_HEX_RE.test(tpl.accent_color || '')) {
      return { field: 'accent_color', message: '强调色必须为 #RRGGBB 格式（例如 #059669）' };
    }
    var body = tpl.body_text || '';
    var bodyLen = runeCount(body);
    if (bodyLen > 8000) return { field: 'body_text', message: '正文不能超过 8000 个字符（当前 ' + bodyLen + '）' };
    if ((mode === 'card' || mode === 'text') && body.trim() === '') {
      return { field: 'body_text', message: '当前模式下正文为必填项' };
    }
    var html = tpl.custom_html || '';
    var htmlBytes = utf8ByteLength(html);
    if (htmlBytes > 32768) return { field: 'custom_html', message: '自定义 HTML 不能超过 32768 字节（当前 ' + htmlBytes + ' 字节）' };
    if (mode === 'custom_html' && html.trim() === '') {
      return { field: 'custom_html', message: '自定义 HTML 模式下源码不能为空' };
    }
    return null;
  }

  function validateAllTemplateDrafts() {
    for (var i = 0; i < TEMPLATE_KINDS.length; i++) {
      var kind = TEMPLATE_KINDS[i];
      var err = validateTemplateDraft(kind, state.templates.drafts[kind]);
      if (err) return { kind: kind, field: err.field, message: err.message };
    }
    return null;
  }

  function focusTemplateValidationError(err) {
    var t = state.templates;
    var targetKind = err.kind;
    var tpl = t.drafts[targetKind] || {};
    var field = err.field;
    var fieldVisible = true;
    if (field === 'custom_html' && tpl.mode !== 'custom_html') fieldVisible = false;
    if (field === 'accent_color' && tpl.mode !== 'card') fieldVisible = false;
    if (t.kind !== targetKind) {
      t.kind = targetKind;
      t.lastField = null;
      renderEmailTemplates();
    }
    if (fieldVisible) {
      showTemplateFieldError(field, err.message);
    } else {
      var ge = $id('et-error');
      if (ge) {
        ge.textContent = (TEMPLATE_KIND_LABELS[targetKind] || targetKind) + '：' + err.message;
        ge.hidden = false;
        try { ge.scrollIntoView({ block: 'center' }); } catch (e) { /* ignore */ }
      }
      var modeBtn = dom.emailTemplates ? dom.emailTemplates.querySelector('[data-et-mode="' + tpl.mode + '"]') : null;
      if (modeBtn) {
        try { modeBtn.focus(); } catch (e2) { /* ignore */ }
      }
    }
    toast(err.message, 'warning');
  }

  function setEmailTemplatesBusy(busy) {
    if (!dom.emailTemplates) return;
    $all('input, textarea, select, button', dom.emailTemplates).forEach(function (node) {
      node.disabled = !!busy;
    });
  }

  function saveEmailTemplates(btn) {
    var t = state.templates;
    if (t.saving || !t.loaded || !t.drafts) return;
    syncDraftFromDom();
    var ge = $id('et-error');
    if (ge) {
      ge.hidden = true;
      ge.textContent = '';
    }
    var verr = validateAllTemplateDrafts();
    if (verr) {
      focusTemplateValidationError(verr);
      return;
    }
    t.saving = true;
    var seq = ++t.saveSeq;
    setEmailTemplatesBusy(true);
    var saveBtn = $id('btn-et-save');
    if (saveBtn) {
      saveBtn.disabled = true;
      saveBtn.textContent = '保存中…';
    }
    var payload = { templates: cloneTemplateMap(t.drafts) };
    api('/api/v1/settings/email-templates', { method: 'PUT', body: payload })
      .then(function (res) {
        if (seq !== t.saveSeq) return;
        var body = res.body || {};
        var nextSnap = normalizeTemplateMap(body.templates, t.defaults);
        if (!nextSnap) {
          t.saving = false;
          setEmailTemplatesBusy(false);
          var sb0 = $id('btn-et-save');
          if (sb0) {
            sb0.disabled = false;
            sb0.textContent = '保存模板';
          }
          var box0 = $id('et-error');
          if (box0) {
            box0.textContent = '保存模板失败：服务端返回的数据格式异常';
            box0.hidden = false;
            try { box0.focus(); } catch (e0) { /* ignore */ }
          }
          toast('保存模板失败：服务端返回的数据格式异常', 'error');
          return;
        }
        t.snapshot = cloneTemplateMap(nextSnap);
        t.drafts = cloneTemplateMap(nextSnap);
        var nextWarn = (body.warnings && typeof body.warnings === 'object') ? body.warnings : {};
        TEMPLATE_KINDS.forEach(function (k) {
          t.warnings[k] = dedupeWarnings(nextWarn[k] || []);
          t.warningsStale[k] = false;
        });
        t.saving = false;
        t.fieldError = null;
        t.lastField = null;
        toast('邮件模板已保存', 'success');
        renderEmailTemplates();
        var sb = $id('btn-et-save');
        if (sb) {
          try { sb.focus(); } catch (e) { /* ignore */ }
        }
      }, function (err) {
        if (seq !== t.saveSeq) return;
        t.saving = false;
        setEmailTemplatesBusy(false);
        var sb2 = $id('btn-et-save');
        if (sb2) {
          sb2.disabled = false;
          sb2.textContent = '保存模板';
        }
        var box = $id('et-error');
        if (box) {
          box.textContent = '保存模板失败：' + ((err && err.message) || '请求失败');
          box.hidden = false;
          try { box.focus(); } catch (e2) { /* ignore */ }
        }
        toast((err && err.message) || '保存模板失败', 'error');
      });
  }

  function resetCurrentTemplateToDefault() {
    var t = state.templates;
    if (!t.loaded || !t.defaults) return;
    syncDraftFromDom();
    var kind = t.kind;
    var def = t.defaults[kind];
    if (!def) return;
    var defCopy = cloneTemplate(def);
    if (templateEqual(t.drafts[kind], defCopy)) {
      toast('当前草稿已是默认模板', 'info');
      return;
    }
    function applyReset() {
      var tNow = state.templates;
      var defNow = tNow.defaults && tNow.defaults[kind];
      if (!defNow) return;
      tNow.drafts[kind] = cloneTemplate(defNow);
      if (tNow.warnings[kind] && tNow.warnings[kind].length) tNow.warningsStale[kind] = true;
      tNow.fieldError = null;
      tNow.lastField = null;
      renderEmailTemplates();
      toast('已恢复「' + (TEMPLATE_KIND_LABELS[kind] || kind) + '」默认模板（尚未保存）', 'info');
    }
    openConfirm({
      title: '恢复本模板默认？',
      message: '将用内置默认模板覆盖「' + (TEMPLATE_KIND_LABELS[kind] || kind) + '」的当前草稿，此操作不会自动保存。',
      confirmLabel: '恢复默认',
      cancelLabel: '取消',
      onConfirm: applyReset
    });
  }

  /* ---- Preview modal ---- */

  function buildAllowlistContent() {
    var al = state.templates.html_allowlist;
    var wrap = el('div', { 'class': 'et-details-body' });
    if (!al || typeof al !== 'object') {
      wrap.appendChild(el('p', { 'class': 'et-rule-note', text: '白名单信息暂不可用。' }));
      return wrap;
    }
    function chipList(items, emptyText) {
      var box = el('div', { 'class': 'et-allow-chips' });
      if (!Array.isArray(items) || !items.length) {
        box.appendChild(el('span', { 'class': 'muted', text: emptyText || '无' }));
        return box;
      }
      items.forEach(function (it) {
        box.appendChild(el('code', { 'class': 'et-allow-chip', text: String(it) }));
      });
      return box;
    }
    wrap.appendChild(el('div', { 'class': 'et-allow-group' },
      el('div', { 'class': 'et-allow-title', text: '允许的 HTML 标签' }),
      chipList(al.tags, '无')
    ));
    var attrs = (al.attributes && typeof al.attributes === 'object') ? al.attributes : {};
    var attrWrap = el('div', { 'class': 'et-allow-group' }, el('div', { 'class': 'et-allow-title', text: '允许的属性' }));
    var attrList = el('div', { 'class': 'et-allow-attrs' });
    Object.keys(attrs).forEach(function (tag) {
      var vals = Array.isArray(attrs[tag]) ? attrs[tag].map(function (x) { return String(x); }) : [];
      attrList.appendChild(el('div', { 'class': 'et-allow-attr-row' },
        el('code', { 'class': 'et-allow-chip', text: tag === '*' ? '*（全部标签）' : tag }),
        el('span', { 'class': 'et-allow-attr-vals', text: vals.length ? vals.join('、') : '无' })
      ));
    });
    if (!Object.keys(attrs).length) attrList.appendChild(el('span', { 'class': 'muted', text: '无' }));
    attrWrap.appendChild(attrList);
    wrap.appendChild(attrWrap);
    wrap.appendChild(el('div', { 'class': 'et-allow-group' },
      el('div', { 'class': 'et-allow-title', text: '允许的内联样式属性' }),
      chipList(al.css_properties, '无')
    ));
    wrap.appendChild(el('div', { 'class': 'et-allow-group' },
      el('div', { 'class': 'et-allow-title', text: 'display 允许值' }),
      chipList(al.display_values, '无')
    ));
    wrap.appendChild(el('p', {
      'class': 'et-rule-note',
      text: '仅允许 HTTPS 绝对链接；链接会自动补充 target="_blank" rel="noopener noreferrer"；禁止事件属性、外部资源、脚本与 CSS 表达式。'
    }));
    return wrap;
  }

  function renderEmailTemplates() {
    var host = dom.emailTemplates;
    if (!host) return;
    var t = state.templates;
    host.hidden = false;
    host.replaceChildren();

    var statusEl = el('span', { id: 'email-templates-status', 'class': 'badge badge-muted', text: '加载中…' });
    host.appendChild(el('div', { 'class': 'et-head' },
      el('div', { 'class': 'panel-title-wrap et-head-title' },
        el('h2', { text: '通知规则与邮件模板' }),
        el('p', { 'class': 'panel-sub', text: '按通知类别配置主题、正文与自定义 HTML；预览使用当前草稿与示例数据' })
      ),
      statusEl
    ));

    var body = el('div', { 'class': 'et-body' });
    host.appendChild(body);

    if (t.loading && !t.loaded) {
      statusEl.textContent = '加载中…';
      statusEl.className = 'badge badge-muted';
      body.appendChild(el('div', { 'class': 'settings-placeholder', text: '正在加载通知邮件模板…' }));
      return;
    }
    if (!t.loaded || !t.drafts || !t.snapshot) {
      statusEl.textContent = '加载失败';
      statusEl.className = 'badge badge-danger';
      body.appendChild(el('div', { 'class': 'settings-placeholder' },
        (t.error || '无法加载通知邮件模板。') + ' ',
        el('button', { type: 'button', 'class': 'btn btn-secondary btn-sm', text: '重试', onclick: function () { loadEmailTemplates(true); } })
      ));
      return;
    }

    var dirtyNow = anyTemplateDirty();
    statusEl.className = 'badge ' + (dirtyNow ? 'badge-warn' : 'badge-muted');
    statusEl.textContent = dirtyNow ? '有未保存的修改' : '已保存';

    if (t.error) {
      body.appendChild(el('div', { 'class': 'result-box result-error', role: 'alert' }, el('span', { text: t.error })));
    }

    if (TEMPLATE_KINDS.indexOf(t.kind) === -1) t.kind = 'stock';
    var kind = t.kind;
    var draft = t.drafts[kind] || cloneTemplate(null);
    var mode = draft.mode;

    /* 1. Rules overview (native details, collapsed by default) */
    var rulesDetails = el('details', { 'class': 'et-details et-rules' },
      el('summary', { 'class': 'et-details-summary', text: '通知触发规则速览' })
    );
    if (t.rulesOpen) rulesDetails.open = true;
    rulesDetails.addEventListener('toggle', function () { state.templates.rulesOpen = !!rulesDetails.open; });
    var rulesTable = el('table', { 'class': 'et-rules-table' });
    rulesTable.appendChild(el('thead', null, el('tr', null,
      el('th', { text: '类别' }),
      el('th', { text: '面向用户的说明' })
    )));
    var rulesBody = el('tbody');
    TEMPLATE_RULE_ROWS.forEach(function (row) {
      rulesBody.appendChild(el('tr', null,
        el('th', { scope: 'row', text: row.kind }),
        el('td', { text: row.text })
      ));
    });
    rulesTable.appendChild(rulesBody);
    rulesDetails.appendChild(el('div', { 'class': 'et-details-body' },
      rulesTable,
      el('p', { 'class': 'et-rule-note', text: TEMPLATE_RETRY_NOTE }),
      el('p', { 'class': 'et-rule-note', id: 'et-rules-cooldown-note', text: '测试邮件冷却沿用上方已保存设置：' + smtpCooldownHintText() + '（0 表示不限频）。' })
    ));
    body.appendChild(rulesDetails);

    /* 2. Template kind pills */
    var kindRow = el('div', { 'class': 'et-kind-pills', role: 'group', 'aria-label': '模板类别' });
    TEMPLATE_KINDS.forEach(function (k) {
      var btn = el('button', {
        type: 'button',
        'class': 'et-kind-pill' + (k === kind ? ' is-active' : ''),
        'data-et-kind': k,
        'aria-pressed': k === kind ? 'true' : 'false'
      },
        el('span', { 'class': 'et-kind-label', text: TEMPLATE_KIND_LABELS[k] }),
        el('span', { 'class': 'et-kind-meta' })
      );
      btn.addEventListener('click', function () { selectTemplateKind(k); });
      kindRow.appendChild(btn);
    });
    body.appendChild(kindRow);

    /* 3. Mode segmented control */
    var modeSeg = el('div', { 'class': 'segmented et-mode-seg', role: 'group', 'aria-label': '模板模式' });
    TEMPLATE_MODES.forEach(function (m) {
      var active = mode === m.value;
      var b = el('button', {
        type: 'button',
        'class': 'seg-btn' + (active ? ' is-active' : ''),
        'data-et-mode': m.value,
        'aria-pressed': active ? 'true' : 'false',
        text: m.label
      });
      b.addEventListener('click', function () { selectTemplateMode(m.value); });
      modeSeg.appendChild(b);
    });
    body.appendChild(modeSeg);

    /* 4. Amber security callout */
    var bannerIcon = el('span', { 'class': 'et-banner-icon', 'aria-hidden': 'true' });
    var warnIc = svgIcon('alert');
    if (warnIc) bannerIcon.appendChild(warnIc);
    body.appendChild(el('div', {
      'class': 'et-security-banner' + (mode === 'custom_html' ? ' is-emphasized' : ''),
      role: 'note'
    }, bannerIcon, el('span', { text: TEMPLATE_SECURITY_TEXT })));

    /* 5. Editor fields */
    var editor = el('div', { 'class': 'et-editor' });

    function attachFieldTracking(input, field) {
      ['focus', 'click', 'keyup', 'mouseup', 'select', 'blur'].forEach(function (evt) {
        input.addEventListener(evt, function () { rememberTemplateField(field, input); });
      });
    }

    var subjectInput = el('input', {
      type: 'text',
      id: 'et-subject',
      'class': 'input',
      autocomplete: 'off',
      spellcheck: 'false',
      placeholder: '邮件主题，支持 {{变量}} 占位符',
      'aria-describedby': 'et-subject-hint et-subject-error'
    });
    subjectInput.value = draft.subject;
    var subjectCount = el('span', { 'class': 'field-counter', id: 'et-subject-count' });
    var subjectError = el('div', { 'class': 'field-error', id: 'et-subject-error', role: 'alert', hidden: true });
    attachFieldTracking(subjectInput, 'subject');
    subjectInput.addEventListener('input', function () {
      var d = currentTemplateDraft();
      if (d) d.subject = subjectInput.value;
      clearTemplateFieldError('subject');
      updateTemplateCounters();
      onTemplateDraftEdited();
    });
    editor.appendChild(el('div', { 'class': 'form-field et-field' },
      el('div', { 'class': 'field-label-row' },
        el('label', { 'class': 'field-label', for: 'et-subject', text: '邮件主题' }),
        subjectCount
      ),
      subjectInput,
      subjectError,
      el('div', { 'class': 'field-hint', id: 'et-subject-hint', text: '必填，1–200 字（按 Unicode 码点计数），禁止换行与控制字符。' })
    ));

    if (mode === 'card') {
      var accentInput = el('input', {
        type: 'text',
        id: 'et-accent-color',
        'class': 'input mono-input et-accent-input',
        maxlength: '7',
        autocomplete: 'off',
        spellcheck: 'false',
        placeholder: '#059669',
        'aria-describedby': 'et-accent-hint et-accent-error'
      });
      accentInput.value = draft.accent_color;
      var accentSwatch = el('span', { 'class': 'et-accent-swatch', id: 'et-accent-swatch', 'aria-hidden': 'true' });
      var accentPresets = el('div', { 'class': 'et-accent-presets', role: 'group', 'aria-label': '强调色预设' });
      TEMPLATE_ACCENT_PRESETS.forEach(function (p) {
        var b = el('button', {
          type: 'button',
          'class': 'et-accent-preset',
          'data-accent': p.value,
          title: p.label + ' ' + p.value,
          'aria-label': '强调色 ' + p.label + ' ' + p.value,
          'aria-pressed': 'false'
        });
        b.style.backgroundColor = p.value;
        b.addEventListener('click', function () {
          var d = currentTemplateDraft();
          var inp = $id('et-accent-color');
          if (!d || !inp) return;
          inp.value = p.value;
          d.accent_color = p.value;
          clearTemplateFieldError('accent_color');
          updateTemplateCounters();
          onTemplateDraftEdited();
        });
        accentPresets.appendChild(b);
      });
      var accentError = el('div', { 'class': 'field-error', id: 'et-accent-error', role: 'alert', hidden: true });
      accentInput.addEventListener('input', function () {
        var d = currentTemplateDraft();
        if (d) d.accent_color = accentInput.value;
        clearTemplateFieldError('accent_color');
        updateTemplateCounters();
        onTemplateDraftEdited();
      });
      editor.appendChild(el('div', { 'class': 'form-field et-field' },
        el('div', { 'class': 'field-label-row' },
          el('label', { 'class': 'field-label', for: 'et-accent-color', text: '卡片强调色' })
        ),
        el('div', { 'class': 'et-accent-row' }, accentSwatch, accentInput, accentPresets),
        accentError,
        el('div', { 'class': 'field-hint', id: 'et-accent-hint', text: '仅用于精致卡片模式，格式为 #RRGGBB。' })
      ));
    }

    if (mode === 'custom_html') {
      var htmlArea = el('textarea', {
        id: 'et-custom-html',
        'class': 'input et-textarea et-code-textarea',
        rows: '12',
        autocomplete: 'off',
        spellcheck: 'false',
        placeholder: '在此粘贴或编写自定义 HTML…',
        'aria-describedby': 'et-html-hint et-html-error'
      });
      htmlArea.value = draft.custom_html;
      var htmlCount = el('span', { 'class': 'field-counter', id: 'et-html-count' });
      var htmlError = el('div', { 'class': 'field-error', id: 'et-html-error', role: 'alert', hidden: true });
      attachFieldTracking(htmlArea, 'custom_html');
      htmlArea.addEventListener('input', function () {
        var d = currentTemplateDraft();
        if (d) d.custom_html = htmlArea.value;
        clearTemplateFieldError('custom_html');
        updateTemplateCounters();
        onTemplateDraftEdited();
      });
      var loadDefaultBtn = el('button', {
        type: 'button',
        id: 'btn-et-load-default',
        'class': 'btn btn-secondary btn-sm',
        text: '载入默认卡片 HTML',
        onclick: loadDefaultTemplateHtml
      });
      var allowDetails = el('details', { 'class': 'et-details et-allowlist' },
        el('summary', { 'class': 'et-details-summary', text: '可用 HTML 标签与内联样式白名单' })
      );
      if (t.allowlistOpen) allowDetails.open = true;
      allowDetails.addEventListener('toggle', function () { state.templates.allowlistOpen = !!allowDetails.open; });
      allowDetails.appendChild(buildAllowlistContent());
      editor.appendChild(el('div', { 'class': 'form-field et-field' },
        el('div', { 'class': 'field-label-row' },
          el('label', { 'class': 'field-label', for: 'et-custom-html', text: '自定义 HTML 源码' }),
          htmlCount
        ),
        htmlArea,
        htmlError,
        el('div', { 'class': 'et-html-toolbar' },
          loadDefaultBtn,
          el('span', { 'class': 'field-hint', id: 'et-html-hint', text: '最多 32768 字节（UTF-8），保存与预览时由服务端按白名单清洗。' })
        ),
        allowDetails
      ));
    }

    var bodyLabelText = mode === 'custom_html' ? '纯文本备选（可选）' : '正文（纯文本）';
    var bodyHintText = mode === 'custom_html'
      ? '留空时将从安全 HTML 中提取可读纯文本作为邮件纯文本部分。'
      : (mode === 'card'
        ? '必填，最多 8000 字；卡片模式会使用此正文并附加关键数据与操作按钮。'
        : '必填，最多 8000 字；纯文本模式仅发送此正文，保留换行。');
    var bodyArea = el('textarea', {
      id: 'et-body-text',
      'class': 'input et-textarea',
      rows: '8',
      autocomplete: 'off',
      spellcheck: 'false',
      placeholder: mode === 'custom_html' ? '可选：纯文本备选内容…' : '邮件正文内容，支持 {{变量}} 占位符…',
      'aria-describedby': 'et-body-hint et-body-error'
    });
    bodyArea.value = draft.body_text;
    var bodyCount = el('span', { 'class': 'field-counter', id: 'et-body-count' });
    var bodyError = el('div', { 'class': 'field-error', id: 'et-body-error', role: 'alert', hidden: true });
    attachFieldTracking(bodyArea, 'body_text');
    bodyArea.addEventListener('input', function () {
      var d = currentTemplateDraft();
      if (d) d.body_text = bodyArea.value;
      clearTemplateFieldError('body_text');
      updateTemplateCounters();
      onTemplateDraftEdited();
    });
    editor.appendChild(el('div', { 'class': 'form-field et-field' },
      el('div', { 'class': 'field-label-row' },
        el('label', { 'class': 'field-label', for: 'et-body-text', text: bodyLabelText }),
        bodyCount
      ),
      bodyArea,
      bodyError,
      el('div', { 'class': 'field-hint', id: 'et-body-hint', text: bodyHintText })
    ));

    body.appendChild(editor);

    /* 6. Variables */
    var vars = (t.variables && Array.isArray(t.variables[kind])) ? t.variables[kind] : [];
    var varSection = el('div', { 'class': 'et-vars-section' },
      el('div', { 'class': 'et-vars-label', text: '插入变量（点击插入到光标处）' })
    );
    var chipRow = el('div', { 'class': 'et-var-chips', id: 'et-variable-chips' });
    vars.forEach(function (v) {
      if (!v || typeof v.name !== 'string' || !v.name) return;
      var chip = el('button', {
        type: 'button',
        'class': 'et-var-chip',
        'data-var-name': v.name,
        title: (v.label || v.name) + (v.example ? ' · 示例：' + v.example : ''),
        'aria-label': '插入变量 {{' + v.name + '}}' + (v.label ? '（' + v.label + '）' : ''),
        text: '{{' + v.name + '}}'
      });
      chip.addEventListener('mousedown', function (ev) { ev.preventDefault(); });
      chip.addEventListener('click', function () { insertTemplateVariable(v.name); });
      chipRow.appendChild(chip);
    });
    if (!vars.length) chipRow.appendChild(el('span', { 'class': 'muted', text: '当前类别暂无可插入的变量。' }));
    varSection.appendChild(chipRow);

    var varsRef = el('details', { 'class': 'et-details et-vars-ref' },
      el('summary', { 'class': 'et-details-summary', text: '查看变量说明与示例' })
    );
    if (t.varsOpen) varsRef.open = true;
    varsRef.addEventListener('toggle', function () { state.templates.varsOpen = !!varsRef.open; });
    var refTable = el('table', { 'class': 'et-vars-table' });
    refTable.appendChild(el('thead', null, el('tr', null,
      el('th', { text: '变量' }),
      el('th', { text: '含义' }),
      el('th', { text: '示例' })
    )));
    var refBody = el('tbody');
    vars.forEach(function (v) {
      if (!v || typeof v.name !== 'string' || !v.name) return;
      refBody.appendChild(el('tr', null,
        el('td', null, el('code', { 'class': 'et-var-code', text: '{{' + v.name + '}}' })),
        el('td', { text: v.label || '—' }),
        el('td', { 'class': 'et-var-example', text: v.example || '—' })
      ));
    });
    if (!vars.length) {
      refBody.appendChild(el('tr', null, el('td', { colspan: '3', text: '当前类别暂无变量说明。' })));
    }
    refTable.appendChild(refBody);
    varsRef.appendChild(el('div', { 'class': 'et-details-body' }, refTable));
    varSection.appendChild(varsRef);
    body.appendChild(varSection);

    /* 7. Warnings + error box + actions */
    body.appendChild(el('div', { id: 'et-warnings', 'class': 'et-warnings', role: 'status', 'aria-live': 'polite', hidden: true }));
    body.appendChild(el('div', { id: 'et-error', 'class': 'field-error et-error-box', role: 'alert', tabindex: '-1', hidden: true }));

    var previewBtn = el('button', {
      type: 'button',
      id: 'btn-et-preview',
      'class': 'btn btn-secondary',
      text: '预览效果',
      onclick: function (ev) { openTemplatePreviewModal(ev.currentTarget); }
    });
    var resetBtn = el('button', {
      type: 'button',
      id: 'btn-et-reset',
      'class': 'btn btn-ghost',
      text: '恢复本模板默认',
      onclick: resetCurrentTemplateToDefault
    });
    var saveBtn = el('button', {
      type: 'button',
      id: 'btn-et-save',
      'class': 'btn btn-ink',
      text: '保存模板',
      title: '保存全部四类模板',
      onclick: function (ev) { saveEmailTemplates(ev.currentTarget); }
    });
    body.appendChild(el('div', { 'class': 'actions-row et-actions' }, previewBtn, resetBtn, saveBtn));

    updateKindPills();
    updateTemplateCounters();
    renderEditorWarnings();
    if (t.fieldError && t.fieldError.kind === kind) {
      showTemplateFieldError(t.fieldError.field, t.fieldError.message);
    }
  }

  function buildPreviewModal(dialog) {
    var p = state.templates.preview;
    var kind = p.kind;
    var refs = {};

    var closeBtn = el('button', {
      type: 'button',
      'class': 'modal-close',
      'aria-label': '关闭预览',
      text: '×',
      onclick: function () { closeModal(); }
    });
    refs.closeBtn = closeBtn;

    dialog.appendChild(el('div', { 'class': 'modal-head' },
      el('div', { 'class': 'et-preview-head-text' },
        el('h3', { 'class': 'modal-title', text: '邮件预览 · 当前类别' }),
        el('div', { 'class': 'modal-sub', text: '使用当前草稿与示例数据，未发送邮件' })
      ),
      el('div', { 'class': 'et-preview-head-side' },
        el('span', { 'class': 'badge badge-muted', text: TEMPLATE_KIND_LABELS[kind] || kind }),
        closeBtn
      )
    ));

    var scenarios = PREVIEW_SCENARIOS[kind] || PREVIEW_SCENARIOS.test;
    var scenarioWrap = el('div', { 'class': 'et-preview-scenario' });
    if (kind === 'stock') {
      scenarioWrap.appendChild(el('label', { 'class': 'et-preview-control-label', for: 'et-preview-scenario', text: '示例场景' }));
      var sel = el('select', { id: 'et-preview-scenario', 'class': 'select select-sm', 'aria-label': '预览示例场景' });
      scenarios.forEach(function (sc) {
        sel.appendChild(el('option', { value: sc.value, text: sc.label }));
      });
      sel.value = p.scenario;
      sel.addEventListener('change', function () {
        var v = sel.value;
        var allowed = PREVIEW_SCENARIOS.stock.some(function (sc) { return sc.value === v; });
        if (!allowed) return;
        p.scenario = v;
        requestTemplatePreview();
      });
      refs.scenarioSelect = sel;
      scenarioWrap.appendChild(sel);
    } else {
      var fixed = scenarios[0] || { value: kind, label: TEMPLATE_KIND_LABELS[kind] || kind };
      scenarioWrap.appendChild(el('span', { 'class': 'et-preview-control-label', text: '固定场景' }));
      scenarioWrap.appendChild(el('span', { 'class': 'et-preview-scenario-fixed', text: fixed.label + '（' + fixed.value + '）' }));
    }

    var formatSeg = el('div', { 'class': 'segmented et-preview-seg', role: 'group', 'aria-label': '预览格式' });
    refs.formatBtns = [];
    [{ value: 'html', label: 'HTML' }, { value: 'text', label: '纯文本' }].forEach(function (f) {
      var b = el('button', {
        type: 'button',
        'class': 'seg-btn',
        'data-preview-format': f.value,
        'aria-pressed': 'false',
        text: f.label
      });
      b.addEventListener('click', function () {
        if (p.format === f.value) return;
        p.format = f.value;
        updatePreviewModal();
      });
      refs.formatBtns.push(b);
      formatSeg.appendChild(b);
    });

    var widthSeg = el('div', { 'class': 'segmented et-preview-seg', role: 'group', 'aria-label': '预览宽度' });
    refs.widthBtns = [];
    [{ value: 'desktop', label: '桌面 (640px)' }, { value: 'mobile', label: '手机 (375px)' }].forEach(function (w) {
      var b = el('button', {
        type: 'button',
        'class': 'seg-btn',
        'data-preview-width': w.value,
        'aria-pressed': 'false',
        text: w.label
      });
      b.addEventListener('click', function () {
        if (p.width === w.value) return;
        p.width = w.value;
        updatePreviewModal();
      });
      refs.widthBtns.push(b);
      widthSeg.appendChild(b);
    });

    refs.subjectEl = el('div', { id: 'et-preview-subject', 'class': 'et-preview-subject', text: '—' });
    refs.warningsEl = el('div', { id: 'et-preview-warnings', 'class': 'et-preview-warnings', hidden: true });
    refs.statusEl = el('div', { id: 'et-preview-status', 'class': 'et-preview-status', role: 'status', hidden: true });
    refs.errorEl = el('div', { id: 'et-preview-error', 'class': 'et-preview-error', role: 'alert', hidden: true });
    refs.contentEl = el('div', { id: 'et-preview-content', 'class': 'et-preview-content' });

    var toolbar = el('div', { 'class': 'et-preview-toolbar' },
      scenarioWrap,
      el('div', { 'class': 'et-preview-toggles' }, formatSeg, widthSeg)
    );
    var subjectRow = el('div', { 'class': 'et-preview-subject-row' },
      el('span', { 'class': 'et-preview-row-label', text: '主题' }),
      refs.subjectEl
    );
    dialog.appendChild(el('div', { 'class': 'modal-body et-preview-body' },
      toolbar,
      subjectRow,
      refs.warningsEl,
      refs.statusEl,
      refs.errorEl,
      refs.contentEl
    ));
    dialog.appendChild(el('div', { 'class': 'modal-foot' },
      el('button', { type: 'button', 'class': 'btn btn-secondary', text: '关闭', onclick: function () { closeModal(); } })
    ));

    p.refs = refs;
    updatePreviewModal();
  }

  function updatePreviewModal() {
    var p = state.templates.preview;
    var refs = p.refs;
    if (!p.open || !refs) return;

    refs.formatBtns.forEach(function (b) {
      var active = b.getAttribute('data-preview-format') === p.format;
      b.classList.toggle('is-active', active);
      b.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
    refs.widthBtns.forEach(function (b) {
      var active = b.getAttribute('data-preview-width') === p.width;
      b.classList.toggle('is-active', active);
      b.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
    if (refs.scenarioSelect) refs.scenarioSelect.value = p.scenario;

    refs.warningsEl.replaceChildren();
    var warnings = (p.result && Array.isArray(p.result.warnings)) ? dedupeWarnings(p.result.warnings) : [];
    if (warnings.length) {
      refs.warningsEl.hidden = false;
      refs.warningsEl.appendChild(el('div', { 'class': 'et-preview-warnings-title', text: '清洗与占位符警告（' + warnings.length + '）' }));
      var ul = el('ul', { 'class': 'et-preview-warnings-list' });
      warnings.forEach(function (w) { ul.appendChild(el('li', { text: w })); });
      refs.warningsEl.appendChild(ul);
    } else {
      refs.warningsEl.hidden = true;
    }

    if (p.result) refs.subjectEl.textContent = p.result.subject || '';
    else refs.subjectEl.textContent = p.loading ? '正在渲染主题…' : '—';

    if (p.loading) {
      refs.statusEl.hidden = false;
      refs.statusEl.textContent = '正在生成预览…';
    } else {
      refs.statusEl.hidden = true;
      refs.statusEl.textContent = '';
    }

    if (p.error && !p.loading) {
      refs.errorEl.hidden = false;
      refs.errorEl.replaceChildren();
      refs.errorEl.appendChild(el('span', { 'class': 'et-preview-error-text', text: '预览失败：' + p.error }));
      refs.errorEl.appendChild(el('button', {
        type: 'button',
        'class': 'btn btn-secondary btn-sm',
        text: '重试',
        onclick: function () { requestTemplatePreview(); }
      }));
    } else {
      refs.errorEl.hidden = true;
      refs.errorEl.replaceChildren();
    }

    refs.contentEl.replaceChildren();
    if (p.loading) {
      refs.contentEl.appendChild(el('div', { 'class': 'et-preview-loading', text: '正在生成预览，请稍候…' }));
      return;
    }
    if (p.error || !p.result) {
      if (!p.error) refs.contentEl.appendChild(el('div', { 'class': 'et-preview-loading', text: '暂无预览内容。' }));
      return;
    }
    var stage = el('div', {
      'class': 'et-preview-stage ' + (p.width === 'mobile' ? 'et-stage-mobile' : 'et-stage-desktop')
    });
    if (p.format === 'text') {
      var pre = el('pre', { 'class': 'et-preview-text' });
      pre.textContent = String(p.result.text || '');
      stage.appendChild(pre);
    } else {
      var frame = el('iframe', {
        'class': 'et-preview-frame',
        title: '邮件 HTML 预览',
        sandbox: ''
      });
      frame.setAttribute('sandbox', '');
      frame.srcdoc = String(p.result.html || '');
      stage.appendChild(frame);
    }
    refs.contentEl.appendChild(stage);
  }

  function requestTemplatePreview() {
    var p = state.templates.preview;
    if (!p.open) return;
    var reqSeq = ++p.seq;
    var kind = p.kind;
    var template = p.template ? cloneTemplate(p.template) : cloneTemplate(currentTemplateDraft());
    p.loading = true;
    p.error = '';
    p.result = null;
    updatePreviewModal();
    api('/api/v1/settings/email-templates/preview', {
      method: 'POST',
      body: { kind: kind, template: template, scenario: p.scenario }
    }).then(function (res) {
      if (!p.open || reqSeq !== p.seq) return;
      var body = res.body || {};
      var result = {
        subject: typeof body.subject === 'string' ? body.subject : '',
        text: typeof body.text === 'string' ? body.text : '',
        html: typeof body.html === 'string' ? body.html : '',
        warnings: dedupeWarnings(body.warnings)
      };
      p.loading = false;
      p.error = '';
      p.result = result;
      var t = state.templates;
      if (t.warnings && t.warnings[kind]) {
        t.warnings[kind] = result.warnings.slice();
        t.warningsStale[kind] = false;
        if (t.kind === kind) {
          renderEditorWarnings();
          updateKindPills();
        }
      }
      updatePreviewModal();
    }, function (err) {
      if (!p.open || reqSeq !== p.seq) return;
      p.loading = false;
      p.result = null;
      p.error = (err && err.message) || '预览生成失败';
      updatePreviewModal();
    });
  }

  function openTemplatePreviewModal(triggerEl) {
    var t = state.templates;
    if (!t.loaded || !t.drafts || state.modal.open) return;
    syncDraftFromDom();
    var kind = t.kind;
    var draft = currentTemplateDraft();
    if (!draft) return;
    var p = t.preview;
    p.open = true;
    p.kind = kind;
    var scenarios = PREVIEW_SCENARIOS[kind] || PREVIEW_SCENARIOS.test;
    p.scenario = scenarios[0] ? scenarios[0].value : kind;
    p.format = 'html';
    p.width = 'desktop';
    p.loading = true;
    p.error = '';
    p.result = null;
    p.seq = 0;
    p.template = cloneTemplate(draft);
    p.refs = null;
    p.triggerEl = triggerEl || document.activeElement;
    openModal(function (dialog) { buildPreviewModal(dialog); }, {
      label: '邮件预览 · 当前类别',
      triggerEl: p.triggerEl,
      previewModal: true,
      onClose: function () {
        p.open = false;
        p.seq++;
        p.loading = false;
        p.error = '';
        p.result = null;
        p.refs = null;
        p.template = null;
      }
    });
    requestTemplatePreview();
  }

  /* ------------------------------------------------------------------------
   * Clipboard helpers
   * ---------------------------------------------------------------------- */

  function legacyCopyText(text) {
    try {
      var ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.top = '0';
      ta.style.left = '0';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      var ok = false;
      try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
      document.body.removeChild(ta);
      return ok;
    } catch (e) {
      return false;
    }
  }

  function copyText(text) {
    var s = String(text === null || text === undefined ? '' : text);
    if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      return navigator.clipboard.writeText(s).then(function () {
        return true;
      }, function () {
        return legacyCopyText(s);
      });
    }
    return Promise.resolve(legacyCopyText(s));
  }

  /* ------------------------------------------------------------------------
   * View 4 — Proxy pool
   * ---------------------------------------------------------------------- */

  function proxyAddress(p) {
    if (!p) return '';
    var host = String(p.host || '');
    if (host.indexOf(':') !== -1 && host.charAt(0) !== '[') host = '[' + host + ']';
    var port = (p.port === null || p.port === undefined) ? '' : String(p.port);
    return port ? (host + ':' + port) : host;
  }

  function proxyDisplayName(p) {
    if (!p) return '';
    var name = (p.name === null || p.name === undefined) ? '' : String(p.name).trim();
    if (name) return name;
    return String(p.scheme || 'http') + '://' + proxyAddress(p);
  }

  function findProxyById(id) {
    var items = state.proxies.items || [];
    for (var i = 0; i < items.length; i++) {
      if (items[i] && String(items[i].id) === String(id)) return items[i];
    }
    return null;
  }

  function updateProxyInState(proxy) {
    if (!proxy || proxy.id === undefined || proxy.id === null) return;
    var items = state.proxies.items;
    var replaced = false;
    for (var i = 0; i < items.length; i++) {
      if (items[i] && String(items[i].id) === String(proxy.id)) {
        items[i] = proxy;
        replaced = true;
        break;
      }
    }
    if (!replaced) items.push(proxy);
  }

  function recomputeActiveCount() {
    var n = 0;
    var items = state.proxies.items || [];
    for (var i = 0; i < items.length; i++) {
      if (items[i] && items[i].enabled) n++;
    }
    state.proxies.activeCount = n;
  }

  function loadProxies(force) {
    var px = state.proxies;
    if (px.loading) return;
    if (!force && px.loaded) return;
    var seq = ++px.seq;
    px.loading = true;
    px.error = '';
    renderProxies();
    api('/api/v1/proxies')
      .then(function (res) {
        if (seq !== px.seq) return;
        var body = res.body || {};
        px.items = Array.isArray(body.proxies) ? body.proxies : [];
        px.policy = (body.policy && typeof body.policy === 'object') ? body.policy : { smtp_use_proxy: false };
        px.activeCount = typeof body.active_count === 'number' ? body.active_count : 0;
        if (typeof body.active_count !== 'number') recomputeActiveCount();
        px.loaded = true;
        px.error = '';
      }, function (err) {
        if (seq !== px.seq) return;
        px.error = err.message || '加载代理池失败';
      })
      .then(function () {
        if (seq !== px.seq) return;
        px.loading = false;
        renderProxies();
      });
  }

  function batchCooldownRemaining() {
    if (!state.proxies.batchCooldownUntil) return 0;
    var remain = Math.ceil((state.proxies.batchCooldownUntil - serverNow()) / 1000);
    if (remain <= 0) {
      state.proxies.batchCooldownUntil = 0;
      state.proxies.batchCooldownTotal = 0;
      return 0;
    }
    return remain;
  }

  function updateBatchTestButton() {
    var btn = dom.btnProxyTestAll;
    if (!btn) return;
    var px = state.proxies;
    var labelEl = btn.querySelector('.btn-label');
    var icoEl = btn.querySelector('.btn-ico');
    var stateKey = '';
    var label = '一键测试全部';
    var iconName = 'bolt';
    var disabled = false;
    var cls = '';
    var busy = false;
    if (px.batchPending) {
      var elapsed = Math.max(0, Math.floor((Date.now() - px.batchStartedAt) / 1000));
      label = '测试中… ' + elapsed + 's';
      iconName = 'refresh';
      disabled = true;
      cls = 'is-busy';
      busy = true;
      stateKey = 'pending';
    } else {
      var cd = batchCooldownRemaining();
      if (cd > 0) {
        label = '冷却 ' + cd + 's';
        iconName = 'clock';
        disabled = true;
        cls = 'is-cooldown';
        stateKey = 'cd-' + cd;
      } else if ((px.loading && !px.loaded) || !px.items.length) {
        disabled = true;
        stateKey = 'empty';
      } else {
        stateKey = 'idle-' + px.items.length;
      }
    }
    if (btn.dataset.renderKey === stateKey + '|' + label) return;
    btn.dataset.renderKey = stateKey + '|' + label;
    if (labelEl) labelEl.textContent = label;
    if (icoEl) {
      icoEl.replaceChildren();
      var ic = svgIcon(iconName);
      if (ic) icoEl.appendChild(ic);
    }
    btn.disabled = disabled;
    btn.classList.toggle('is-busy', cls === 'is-busy');
    btn.classList.toggle('is-cooldown', cls === 'is-cooldown');
    btn.setAttribute('aria-busy', busy ? 'true' : 'false');
    btn.title = px.items.length ? ('含停用项，共 ' + px.items.length + ' 条') : '暂无可测试的代理';
  }

  function renderProxies() {
    renderProxyPolicyBar();
    renderProxyList();
    updateBatchTestButton();
  }

  function renderProxyPolicyBar() {
    var bar = dom.proxyPolicyBar;
    if (!bar) return;
    bar.replaceChildren();
    var px = state.proxies;
    if (px.loading && !px.loaded) {
      bar.appendChild(el('div', { 'class': 'settings-placeholder', text: '正在加载代理池配置…' }));
      return;
    }
    if (px.error && !px.loaded) {
      bar.appendChild(el('div', { 'class': 'result-box result-error' },
        el('span', { 'class': 'banner-icon', 'aria-hidden': 'true' }, svgIcon('alert')),
        el('span', { text: '加载代理池失败：' + px.error + ' ' }),
        el('button', { type: 'button', 'class': 'btn btn-secondary btn-sm', text: '重试', onclick: function () { loadProxies(true); } })
      ));
      return;
    }
    var active = (typeof px.activeCount === 'number') ? px.activeCount : 0;
    var total = px.items.length;
    var heroBadge = el('span', { 'class': 'proxy-pool-badge' + (active > 0 ? ' is-active' : '') },
      el('span', { 'class': 'pool-dot', 'aria-hidden': 'true' }),
      el('span', { text: active > 0 ? ('活动轮询池 ' + active + ' 条 · 共 ' + total + ' 条') : '直连模式（未启用代理）' })
    );
    bar.appendChild(el('div', { 'class': 'proxy-hero' },
      heroBadge,
      el('span', { 'class': 'proxy-policy-note', text: active > 0 ? 'Round-Robin 轮询 · 故障自动切换下一启用节点' : '活动池为空时采集器与 SMTP 自动直连' })
    ));

    var toggleInput = el('input', { type: 'checkbox', id: 'proxy-smtp-toggle', 'aria-label': 'SMTP 发信也使用代理池' });
    toggleInput.checked = !!(px.policy && px.policy.smtp_use_proxy);
    toggleInput.disabled = !!px.policySaving || !!px.batchPending;
    toggleInput.addEventListener('change', function () {
      saveProxyPolicy(toggleInput.checked, toggleInput);
    });
    var policyText = el('div', { 'class': 'proxy-policy-text' },
      el('strong', { text: 'SMTP 发信也使用代理池' }),
      el('small', { text: '开启后邮件投递将经由活动代理池建立加密隧道；活动池为空时自动回退直连。' })
    );
    if (toggleInput.checked && active === 0) {
      policyText.appendChild(el('small', { 'class': 'proxy-policy-warn', text: '当前无启用代理，SMTP 暂按直连发送' }));
    }
    bar.appendChild(el('div', { 'class': 'proxy-policy-card' },
      el('label', { 'class': 'switch', title: '切换 SMTP 代理策略' }, toggleInput, el('span', { 'class': 'switch-track' })),
      policyText
    ));
  }

  function dedupeParts(parts) {
    var out = [];
    var seen = {};
    for (var i = 0; i < parts.length; i++) {
      var p = (parts[i] === null || parts[i] === undefined) ? '' : String(parts[i]).trim();
      if (!p) continue;
      var k = p.toLowerCase();
      if (seen[k]) continue;
      seen[k] = true;
      out.push(p);
    }
    return out;
  }

  function buildGeoCell(p) {
    var cell = el('div', { 'class': 'pcol-geo' });
    var status = p.last_test_status;
    if (status === 'error') {
      cell.appendChild(el('div', { 'class': 'geo-line' }, el('span', { 'class': 'geo-empty', text: '未获取' })));
      cell.appendChild(el('div', { 'class': 'geo-ip-row' }, el('span', { 'class': 'geo-sub', text: '—' })));
      return cell;
    }
    if (status !== 'ok') {
      cell.appendChild(el('div', { 'class': 'geo-line' }, el('span', { 'class': 'geo-empty', text: '—' })));
      cell.appendChild(el('div', { 'class': 'geo-ip-row' }, el('span', { 'class': 'geo-sub', text: '待测速识别' })));
      return cell;
    }

    var ip = (p.last_exit_ip === null || p.last_exit_ip === undefined) ? '' : String(p.last_exit_ip).trim();
    var rawCode = (p.last_exit_country_code === null || p.last_exit_country_code === undefined) ? '' : String(p.last_exit_country_code).trim().toUpperCase();
    var code = /^[A-Z]{2}$/.test(rawCode) ? rawCode : '';
    var country = (p.last_exit_country === null || p.last_exit_country === undefined) ? '' : String(p.last_exit_country).trim();
    var region = (p.last_exit_region === null || p.last_exit_region === undefined) ? '' : String(p.last_exit_region).trim();
    var city = (p.last_exit_city === null || p.last_exit_city === undefined) ? '' : String(p.last_exit_city).trim();

    var parts = dedupeParts([country || (code ? code : ''), region, city]);
    if (!parts.length) {
      cell.appendChild(el('div', { 'class': 'geo-line' }, el('span', { 'class': 'geo-empty', text: '定位暂不可用' })));
      if (ip) {
        cell.appendChild(el('div', { 'class': 'geo-ip-row' }, buildIpPill(ip)));
      } else {
        cell.appendChild(el('div', { 'class': 'geo-ip-row' }, el('span', { 'class': 'geo-sub', text: '—' })));
      }
      return cell;
    }

    var geoLine = el('div', { 'class': 'geo-line' });
    var flag = flagEmoji(code);
    if (flag) {
      geoLine.appendChild(el('span', { 'class': 'geo-flag', 'aria-hidden': 'true', text: flag }));
    }
    geoLine.appendChild(el('span', { 'class': 'geo-text', text: parts.join(' · ') }));
    cell.appendChild(geoLine);

    var ipRow = el('div', { 'class': 'geo-ip-row' });
    if (ip) ipRow.appendChild(buildIpPill(ip));
    else ipRow.appendChild(el('span', { 'class': 'geo-sub', text: '定位暂不可用' }));
    cell.appendChild(ipRow);
    return cell;
  }

  function buildIpPill(ip) {
    var copyIc = svgIcon('copy');
    var btn = el('button', {
      type: 'button',
      'class': 'proxy-ip-pill',
      title: '点击复制出口 IP：' + ip,
      'aria-label': '复制出口 IP ' + ip
    });
    if (copyIc) btn.appendChild(copyIc);
    btn.appendChild(el('span', { text: ip }));
    btn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      copyText(ip).then(function (ok) {
        if (ok) toast('已复制出口 IP：' + ip, 'success', { duration: 2200 });
        else toast('复制失败，请手动选择复制', 'warning');
      });
    });
    return btn;
  }

  function buildLatencyCell(p, busy) {
    var cell = el('div', { 'class': 'pcol-status' });
    if (busy) {
      cell.appendChild(el('div', { 'class': 'latency-row' },
        el('span', { 'class': 'latency-badge lat-busy shimmer', text: '测速中…' })
      ));
      var oldTxt = '上次：未测试';
      if (p.last_test_status === 'ok') oldTxt = '上次：✓ ' + ((p.last_test_ms !== null && p.last_test_ms !== undefined) ? p.last_test_ms + 'ms' : '连通');
      else if (p.last_test_status === 'error') oldTxt = '上次：失败';
      cell.appendChild(el('span', { 'class': 'proxy-test-time', text: oldTxt }));
      return cell;
    }
    if (p.last_test_status === 'ok') {
      var ms = (p.last_test_ms === null || p.last_test_ms === undefined || !isFinite(p.last_test_ms)) ? null : Number(p.last_test_ms);
      var tierCls = 'lat-low';
      var fillCls = 'fill-low';
      var pct = 25;
      if (ms !== null) {
        if (ms >= 1000) { tierCls = 'lat-high'; fillCls = 'fill-high'; pct = 90; }
        else if (ms >= 300) { tierCls = 'lat-mid'; fillCls = 'fill-mid'; pct = 60; }
      }
      var row = el('div', { 'class': 'latency-row' },
        el('span', { 'class': 'latency-badge ' + tierCls, text: ms !== null ? ('✓ ' + ms + 'ms') : '✓ 连通' })
      );
      if (ms !== null) {
        var bar = el('span', { 'class': 'latency-bar', 'aria-hidden': 'true' });
        var fill = el('span', { 'class': 'latency-fill ' + fillCls });
        fill.style.width = pct + '%';
        bar.appendChild(fill);
        row.appendChild(bar);
      }
      cell.appendChild(row);
      var timeSpan = el('span', {
        'class': 'proxy-test-time',
        title: p.last_test_at ? ('最近测试：' + formatShanghai(p.last_test_at)) : '已完成测试',
        dataset: { relTs: p.last_test_at || '', relPrefix: p.last_test_at ? '上次测试 ' : '' }
      });
      timeSpan.textContent = p.last_test_at ? ('上次测试 ' + formatRelative(p.last_test_at)) : '已完成测试';
      cell.appendChild(timeSpan);
      return cell;
    }
    if (p.last_test_status === 'error') {
      cell.appendChild(el('div', { 'class': 'latency-row' },
        el('span', { 'class': 'latency-badge lat-error', text: '✕ 失败' })
      ));
      var errText = p.last_test_error ? String(p.last_test_error) : '连通失败';
      cell.appendChild(el('div', { 'class': 'proxy-test-error', text: errText, title: errText }));
      var timeSpan2 = el('span', {
        'class': 'proxy-test-time',
        title: p.last_test_at ? ('最近测试：' + formatShanghai(p.last_test_at)) : '',
        dataset: { relTs: p.last_test_at || '', relPrefix: p.last_test_at ? '上次测试 ' : '' }
      });
      timeSpan2.textContent = p.last_test_at ? ('上次测试 ' + formatRelative(p.last_test_at)) : '测试失败';
      cell.appendChild(timeSpan2);
      return cell;
    }
    cell.appendChild(el('div', { 'class': 'latency-row' },
      el('span', { 'class': 'latency-badge lat-idle', text: '未测试' })
    ));
    cell.appendChild(el('span', { 'class': 'proxy-test-time', text: '尚未测试' }));
    return cell;
  }

  function buildProxyItem(p) {
    var px = state.proxies;
    var enabled = !!p.enabled;
    var testing = !!px.testing[p.id];
    var batchBusy = !!(px.batchPending && px.batchIds[p.id]);
    var busy = testing || batchBusy;
    var locked = busy || !!px.batchPending;
    var name = proxyDisplayName(p);
    var item = el('div', {
      'class': 'proxy-item proxy-grid' + (enabled ? '' : ' is-disabled') + (busy ? ' is-busy' : ''),
      dataset: { proxyId: String(p.id) },
      'aria-busy': busy ? 'true' : 'false'
    });
    var proto = String(p.scheme || '').toLowerCase();
    var protoLabel = proto ? proto.toUpperCase() : 'HTTP';
    var protoCls = VALID_PROXY_SCHEMES.indexOf(proto) !== -1 ? proto : 'http';
    var hasAuth = !!(p.username || p.password_set);

    /* 1) Identity + protocol + auth */
    var authSpan = el('span', { 'class': 'proxy-auth' + (hasAuth ? ' has-auth' : '') });
    if (hasAuth) {
      var lockIc = svgIcon('lock');
      if (lockIc) authSpan.appendChild(lockIc);
    }
    authSpan.appendChild(el('span', { text: hasAuth ? '已认证' : '无认证' }));

    var identity = el('div', { 'class': 'pcol-identity' },
      el('div', { 'class': 'proxy-name-row' },
        el('span', { 'class': 'proxy-proto proto-' + protoCls, text: protoLabel }),
        el('span', { 'class': 'proxy-name', text: name })
      ),
      el('div', { 'class': 'proxy-addr-row' },
        el('span', { 'class': 'proxy-addr', text: proxyAddress(p) }),
        authSpan
      )
    );

    /* 2) Exit GeoIP */
    var geoCell = buildGeoCell(p);

    /* 3) Latency / status */
    var statusCell = buildLatencyCell(p, busy);

    /* 4) Enabled switch */
    var swInput = el('input', { type: 'checkbox', 'aria-label': '启用代理 ' + name });
    swInput.checked = enabled;
    swInput.disabled = locked;
    swInput.addEventListener('change', function () {
      toggleProxyEnabled(p, swInput.checked, swInput);
    });
    var enabledCell = el('div', { 'class': 'pcol-enabled' },
      el('label', { 'class': 'switch', title: enabled ? '点击停用该代理' : '点击启用该代理' }, swInput, el('span', { 'class': 'switch-track' }))
    );

    /* 5) Actions */
    var testBtn = el('button', {
      type: 'button',
      'class': 'btn btn-secondary btn-sm' + (testing ? ' btn-busy' : ''),
      disabled: locked,
      title: '通过该代理访问监控源进行只读连通测试',
      'aria-label': '测试代理 ' + name,
      onclick: function () { testSavedProxy(p); }
    });
    var tIc = svgIcon(testing ? 'refresh' : 'zap');
    if (tIc) testBtn.appendChild(tIc);
    testBtn.appendChild(el('span', { text: testing ? '测试中…' : '测试' }));

    var editBtn = el('button', {
      type: 'button',
      'class': 'icon-action',
      disabled: locked,
      title: '编辑代理',
      'aria-label': '编辑代理 ' + name,
      onclick: function () { openProxyModal(p, editBtn); }
    });
    var eIc = svgIcon('edit');
    if (eIc) editBtn.appendChild(eIc);
    editBtn.appendChild(el('span', { 'class': 'action-text', text: '编辑' }));

    var delBtn = el('button', {
      type: 'button',
      'class': 'icon-action is-danger',
      disabled: locked,
      title: '删除代理',
      'aria-label': '删除代理 ' + name,
      onclick: function () { confirmDeleteProxy(p); }
    });
    var dIc = svgIcon('trash');
    if (dIc) delBtn.appendChild(dIc);
    delBtn.appendChild(el('span', { 'class': 'action-text', text: '删除' }));

    var actions = el('div', { 'class': 'pcol-actions' }, testBtn, editBtn, delBtn);

    appendChildren(item, [identity, geoCell, statusCell, enabledCell, actions]);
    return item;
  }

  function renderProxyList() {
    var list = dom.proxyList;
    if (!list) return;
    list.replaceChildren();
    var px = state.proxies;
    if (px.loading && !px.loaded) {
      if (dom.pagerProxies) { dom.pagerProxies.hidden = true; dom.pagerProxies.replaceChildren(); }
      list.appendChild(el('div', { 'class': 'settings-placeholder', text: '正在加载代理列表…' }));
      return;
    }
    if (px.error && !px.loaded) {
      if (dom.pagerProxies) { dom.pagerProxies.hidden = true; dom.pagerProxies.replaceChildren(); }
      return;
    }
    var pageSize = effectivePageSize('proxies');
    var meta = pagerMetaClient(px.items.length, state.pagers.proxies.page, pageSize);
    state.pagers.proxies.page = meta.page;
    var pageItems = pageSize === 0 ? px.items : px.items.slice((meta.page - 1) * pageSize, meta.page * pageSize);
    renderPager(dom.pagerProxies, 'proxies', meta, {
      ariaLabel: '代理列表分页',
      onPage: function (p) { handleListPageChange('proxies', p); },
      onPageSize: function (s) { handleListPageSizeChange('proxies', s); }
    });
    if (!px.items.length) {
      var addBtn = el('button', {
        type: 'button',
        'class': 'btn btn-ink btn-sm',
        text: '+ 添加代理',
        onclick: function (ev) { openProxyModal(null, ev.currentTarget); }
      });
      list.appendChild(el('div', { 'class': 'proxy-empty' },
        el('div', { 'class': 'proxy-empty-icon', 'aria-hidden': 'true' }, svgIcon('globe')),
        el('div', { 'class': 'proxy-empty-title', text: '尚未添加代理' }),
        el('div', { 'class': 'proxy-empty-text', text: '当前未配置代理，系统将直连目标网站；添加并启用多个代理后自动组成轮询（Round-Robin）故障转移池。' }),
        addBtn
      ));
      return;
    }
    pageItems.forEach(function (p) {
      list.appendChild(buildProxyItem(p));
    });
  }

  function saveProxyPolicy(value, input) {
    var px = state.proxies;
    if (px.policySaving) return;
    px.policySaving = true;
    if (input) input.disabled = true;
    api('/api/v1/settings/proxy-policy', { method: 'PUT', body: { smtp_use_proxy: !!value } })
      .then(function (res) {
        var body = res.body || {};
        var policy = (body.policy && typeof body.policy === 'object') ? body.policy : { smtp_use_proxy: !!value };
        px.policy = { smtp_use_proxy: !!policy.smtp_use_proxy };
        px.policySaving = false;
        toast('已' + (px.policy.smtp_use_proxy ? '开启' : '关闭') + '「SMTP 发信也使用代理池」', 'success');
        renderProxies();
      }, function (err) {
        px.policySaving = false;
        toast(err.message || '保存代理策略失败', 'error');
        renderProxies();
      });
  }

  function toggleProxyEnabled(p, checked, input) {
    if (!p || !input || input.disabled) return;
    if (state.proxies.batchPending) {
      input.checked = !checked;
      return;
    }
    input.disabled = true;
    api('/api/v1/proxies/' + encodeURIComponent(p.id) + '/enabled', { method: 'PATCH', body: { enabled: !!checked } })
      .then(function (res) {
        var body = res.body || {};
        if (body.proxy) updateProxyInState(body.proxy);
        else p.enabled = !!checked;
        if (typeof body.active_count === 'number') state.proxies.activeCount = body.active_count;
        else recomputeActiveCount();
        toast(checked ? '已启用代理' : '已停用代理', 'success');
        renderProxies();
      }, function (err) {
        input.checked = !checked;
        input.disabled = false;
        toast(err.message || '切换代理状态失败', 'error');
        if (err.status === 404) loadProxies(true);
      });
  }

  function applyProxyTestResult(p, body) {
    if (!p || !body) return;
    p.last_test_status = body.ok ? 'ok' : 'error';
    p.last_test_http = (body.http_status === undefined) ? null : body.http_status;
    p.last_test_ms = (body.elapsed_ms === undefined) ? null : body.elapsed_ms;
    p.last_test_error = body.ok ? '' : (body.error || '');
    p.last_test_at = new Date().toISOString();
    p.last_test_stage = body.stage ? String(body.stage) : '';
    if (body.ok) {
      p.last_exit_ip = body.exit_ip ? String(body.exit_ip) : null;
      p.last_exit_country = body.exit_country ? String(body.exit_country) : null;
      var cc = body.exit_country_code ? String(body.exit_country_code).toUpperCase() : '';
      p.last_exit_country_code = /^[A-Z]{2}$/.test(cc) ? cc : null;
      p.last_exit_region = body.exit_region ? String(body.exit_region) : null;
      p.last_exit_city = body.exit_city ? String(body.exit_city) : null;
    } else {
      p.last_exit_ip = null;
      p.last_exit_country = null;
      p.last_exit_country_code = null;
      p.last_exit_region = null;
      p.last_exit_city = null;
    }
  }

  function testSavedProxy(p) {
    var px = state.proxies;
    if (!p || px.testing[p.id] || px.batchPending) return;
    px.testing[p.id] = true;
    renderProxies();
    api('/api/v1/proxies/' + encodeURIComponent(p.id) + '/test', { method: 'POST' })
      .then(function (res) {
        var body = res.body || {};
        delete px.testing[p.id];
        if (body.proxy && typeof body.proxy === 'object') updateProxyInState(body.proxy);
        else applyProxyTestResult(p, body);
        if (body.ok) {
          var okMsg = '代理连通测试成功';
          if (body.http_status) okMsg += ' · HTTP ' + body.http_status;
          if (body.elapsed_ms !== undefined && body.elapsed_ms !== null) okMsg += ' · ' + body.elapsed_ms + 'ms';
          if (body.exit_country) okMsg += ' · ' + body.exit_country;
          toast(okMsg, 'success');
        } else {
          toast('代理连通测试失败：' + (body.error || (body.http_status ? 'HTTP ' + body.http_status : '连接失败')), 'error', { duration: 6500 });
        }
        renderProxies();
      }, function (err) {
        delete px.testing[p.id];
        if (err.status === 429) {
          var secs = retryAfterSecondsFrom(err);
          toast('代理测试冷却中，请 ' + secs + ' 秒后再试', 'warning');
        } else if (err.status === 409) {
          toast(err.message || '该代理正在测试中或批次进行中，请稍后重试', 'warning');
        } else if (err.status === 404) {
          toast('代理不存在或已被删除，正在刷新列表', 'warning');
          renderProxies();
          loadProxies(true);
          return;
        } else {
          toast(err.message || '代理连通测试失败', 'error');
        }
        renderProxies();
      });
  }

  function validateBatchResponse(body) {
    if (!body || typeof body !== 'object' || !Array.isArray(body.results)) return false;
    var seen = {};
    for (var i = 0; i < body.results.length; i++) {
      var r = body.results[i];
      if (!r || typeof r !== 'object' || r.proxy_id === undefined || r.proxy_id === null) return false;
      if (!r.result || typeof r.result !== 'object') return false;
      var key = String(r.proxy_id);
      if (seen[key]) return false;
      seen[key] = true;
    }
    return true;
  }

  function batchTestAll() {
    var px = state.proxies;
    if (px.batchPending) return;
    if (!px.items.length) {
      updateBatchTestButton();
      return;
    }
    if (batchCooldownRemaining() > 0) {
      updateBatchTestButton();
      return;
    }
    px.batchIds = {};
    px.items.forEach(function (p) { if (p && p.id !== undefined) px.batchIds[p.id] = true; });
    px.batchPending = true;
    px.batchStartedAt = Date.now();
    renderProxies();
    updateBatchTestButton();

    var needReload = false;
    api('/api/v1/proxies/test-all', { method: 'POST', body: {}, timeoutMs: BATCH_TIMEOUT_MS })
      .then(function (res) {
        var body = res.body || {};
        var batchId = '';
        try { batchId = res.headers && res.headers.get ? (res.headers.get('X-Proxy-Batch-ID') || '') : ''; } catch (e) { batchId = ''; }
        if (!validateBatchResponse(body)) {
          var badErr = new Error('批量测试返回数据无效');
          badErr.invalidBatch = true;
          throw badErr;
        }
        var results = body.results;
        var total = results.length;
        var okCount = 0;
        var failActual = 0;
        var incompleteCount = 0;
        var unsavedCount = 0;

        results.forEach(function (entry) {
          var r = entry.result || {};
          var saveStatus = r.save_status ? String(r.save_status) : '';
          var isIncomplete = saveStatus === 'skipped' || r.error_code === 'batch_timeout' || (r.stage === 'batch' && !r.ok);
          if (r.ok) okCount++;
          else if (isIncomplete) incompleteCount++;
          else failActual++;
          if (saveStatus === 'changed' || saveStatus === 'deleted' || saveStatus === 'write_failed') unsavedCount++;

          var pid = entry.proxy_id;
          if (entry.proxy && typeof entry.proxy === 'object' && saveStatus !== 'deleted' && saveStatus !== 'write_failed') {
            updateProxyInState(entry.proxy);
          } else if (saveStatus === 'saved' && entry.proxy && typeof entry.proxy === 'object') {
            updateProxyInState(entry.proxy);
          } else {
            var cur = findProxyById(pid);
            if (cur && saveStatus === 'saved' && !entry.proxy) {
              applyProxyTestResult(cur, r);
            }
            /* 其余情况（未执行 / 写入冲突 / 已删除 / 写入失败）保留旧值，不覆盖 */
          }
        });
        recomputeActiveCount();

        px.batchPending = false;
        px.batchIds = {};
        renderProxies();
        updateBatchTestButton();

        var msg;
        if (incompleteCount > 0) {
          msg = '批量测试完成：已连通 ' + okCount + ' 条，失败 ' + failActual + ' 条，另有 ' + incompleteCount + ' 条未测完';
        } else {
          msg = '批量测试完成：' + okCount + '/' + total + ' 条连通，' + failActual + ' 条失败';
        }
        if (unsavedCount > 0) msg += '，' + unsavedCount + ' 条结果未保存';
        var toastType = (okCount === total && unsavedCount === 0 && incompleteCount === 0) ? 'success' : ((okCount === 0 && total > 0) ? 'error' : 'warning');
        var opts = { duration: 7000 };
        if (batchId) {
          opts.action = {
            label: '查看批次日志',
            onClick: function () { openLogsForCorrelation('batch_id', batchId); }
          };
        }
        toast(msg, toastType, opts);
      }, function (err) {
        if (err && err.status === 429) {
          var secs = retryAfterSecondsFrom(err);
          px.batchCooldownUntil = serverNow() + secs * 1000;
          px.batchCooldownTotal = secs;
          toast('批量测试冷却中：请 ' + secs + ' 秒后再试', 'warning', { duration: 6000 });
        } else if (err && err.status === 409) {
          toast(err.message || '另一批测试正在进行，请稍后重试', 'warning');
        } else {
          needReload = true;
          toast((err && err.message ? err.message : '批量测试失败') + '，结果未确认，请刷新代理列表', 'error', { duration: 7000 });
        }
      })
      .then(function () {
        if (px.batchPending) {
          px.batchPending = false;
          px.batchIds = {};
        }
        if (needReload) {
          renderProxies();
          loadProxies(true);
        } else {
          renderProxies();
        }
        updateBatchTestButton();
      });
  }

  /* ---- Proxy URL parser & Add/Edit modal ---- */

  function parseProxyValue(raw) {
    var s = String(raw || '').trim();
    if (!s) return null;
    var scheme = '';
    var rest = s;
    var m = /^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/(.*)$/.exec(s);
    if (m) {
      var sch = m[1].toLowerCase();
      if (VALID_PROXY_SCHEMES.indexOf(sch) === -1) return null;
      scheme = sch;
      rest = m[2];
    }
    var hasAt = rest.indexOf('@') !== -1;
    if (!scheme && !hasAt) {
      if (!/^(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9][A-Za-z0-9._-]*):(\d{1,5})$/.test(s)) return null;
    }
    var userinfo = null;
    var hostpart = rest;
    var atIdx = rest.lastIndexOf('@');
    if (atIdx !== -1) {
      userinfo = rest.slice(0, atIdx);
      hostpart = rest.slice(atIdx + 1);
    }
    var cutIdx = hostpart.search(/[\/?#]/);
    if (cutIdx !== -1) hostpart = hostpart.slice(0, cutIdx);
    hostpart = hostpart.trim();
    if (!hostpart) return null;

    var host = '';
    var port = '';
    if (hostpart.charAt(0) === '[') {
      var closeIdx = hostpart.indexOf(']');
      if (closeIdx === -1) return null;
      host = hostpart.slice(1, closeIdx);
      var after = hostpart.slice(closeIdx + 1);
      if (after.charAt(0) === ':') port = after.slice(1);
      else if (after !== '') return null;
    } else {
      var firstColon = hostpart.indexOf(':');
      var lastColon = hostpart.lastIndexOf(':');
      if (firstColon !== -1 && firstColon === lastColon) {
        host = hostpart.slice(0, firstColon);
        port = hostpart.slice(firstColon + 1);
      } else {
        host = hostpart;
      }
    }
    host = host.trim();
    if (!host || /\s/.test(host)) return null;
    if (port !== '' && !/^\d{1,5}$/.test(port)) return null;
    var portNum = port !== '' ? parseInt(port, 10) : NaN;
    var validPort = isFinite(portNum) && portNum >= 1 && portNum <= 65535;
    if (!scheme && !validPort) return null;

    var username = '';
    var password = '';
    if (userinfo !== null) {
      var cIdx = userinfo.indexOf(':');
      var rawUser = cIdx === -1 ? userinfo : userinfo.slice(0, cIdx);
      var rawPass = cIdx === -1 ? '' : userinfo.slice(cIdx + 1);
      try { username = decodeURIComponent(rawUser); } catch (e) { username = rawUser; }
      try { password = decodeURIComponent(rawPass); } catch (e) { password = rawPass; }
    }
    return {
      scheme: scheme,
      host: host,
      port: validPort ? String(portNum) : '',
      username: username,
      password: password,
      hadUserinfo: userinfo !== null
    };
  }

  function openProxyModal(proxy, triggerEl) {
    var editing = proxy || null;
    state.proxyModal.open = true;
    state.proxyModal.editingId = editing ? editing.id : null;
    var dirty = false;

    openModal(function (dialog) {
      var head = el('div', { 'class': 'modal-head' },
        el('div', null,
          el('div', { 'class': 'modal-title', text: editing ? '编辑代理' : '添加代理' }),
          el('div', { 'class': 'modal-sub', text: '支持直接粘贴完整代理链接，自动拆分协议、主机、端口与账号密码' })
        ),
        el('button', { type: 'button', 'class': 'modal-close', 'aria-label': '关闭', text: '×', onclick: function () { closeModal(); } })
      );

      var nameInput = el('input', {
        type: 'text', id: 'proxy-name', 'class': 'input',
        placeholder: '选填，例如 新加坡出口 01（留空显示 scheme://host:port）',
        autocomplete: 'off', spellcheck: 'false'
      });
      nameInput.value = editing ? (editing.name || '') : '';

      var schemeSelect = el('select', { id: 'proxy-scheme', 'class': 'select' });
      PROXY_SCHEMES.forEach(function (sc) {
        schemeSelect.appendChild(el('option', { value: sc.value, text: sc.label }));
      });
      var initScheme = editing && VALID_PROXY_SCHEMES.indexOf(String(editing.scheme || '').toLowerCase()) !== -1
        ? String(editing.scheme).toLowerCase() : 'http';
      schemeSelect.value = initScheme;

      var hostInput = el('input', {
        type: 'text', id: 'proxy-host', 'class': 'input',
        placeholder: '例如 127.0.0.1:7890 或直接粘贴完整代理链接',
        autocomplete: 'off', spellcheck: 'false'
      });
      hostInput.value = editing ? (editing.host || '') : '';

      var portInput = el('input', {
        type: 'number', id: 'proxy-port', 'class': 'input', min: '1', max: '65535', step: '1',
        inputmode: 'numeric', placeholder: '1–65535'
      });
      portInput.value = editing ? String(editing.port || '') : '';

      var userInput = el('input', {
        type: 'text', id: 'proxy-username', 'class': 'input',
        placeholder: '选填，代理认证用户名', autocomplete: 'off', spellcheck: 'false'
      });
      userInput.value = editing ? (editing.username || '') : '';

      var passInput = el('input', {
        type: 'password', id: 'proxy-password', 'class': 'input', autocomplete: 'new-password'
      });
      passInput.value = '';
      if (editing && editing.password_set) passInput.placeholder = '留空保持原密码（已保存密码不回显）';
      else passInput.placeholder = '选填，代理认证密码';

      var clearPassInput = null;
      var clearPassWrap = null;
      if (editing && editing.password_set) {
        clearPassInput = el('input', { type: 'checkbox', id: 'proxy-clear-password' });
        clearPassWrap = el('label', { 'class': 'check-row' },
          clearPassInput,
          el('span', null,
            el('strong', { text: '清空已保存密码' }),
            el('small', { text: '勾选后保存将清除已保存的密码；若同时填写新密码则以新密码为准' })
          )
        );
      }

      var enabledInput = el('input', { type: 'checkbox', id: 'proxy-enabled' });
      enabledInput.checked = editing ? !!editing.enabled : true;
      var enabledRow = el('label', { 'class': 'check-row' },
        enabledInput,
        el('span', null,
          el('strong', { text: '启用该代理（纳入轮询池）' }),
          el('small', { text: '关闭后仅保存配置，不参与轮询与故障转移' })
        )
      );

      var feedbackEl = el('div', { id: 'proxy-parse-feedback', 'class': 'parse-feedback', hidden: true, role: 'status' });

      function showFeedback(msg, isError) {
        feedbackEl.hidden = false;
        feedbackEl.className = 'parse-feedback' + (isError ? ' is-error' : '');
        feedbackEl.replaceChildren();
        if (!isError) {
          var ic = svgIcon('check');
          if (ic) feedbackEl.appendChild(el('span', { 'class': 'banner-icon', 'aria-hidden': 'true' }, ic));
        } else {
          var ic2 = svgIcon('alert');
          if (ic2) feedbackEl.appendChild(el('span', { 'class': 'banner-icon', 'aria-hidden': 'true' }, ic2));
        }
        feedbackEl.appendChild(el('span', { text: msg }));
      }

      var pasteInput = el('input', {
        type: 'text', id: 'proxy-paste-input', 'class': 'input smart-paste-input',
        placeholder: '粘贴完整链接自动拆分，如 socks5h://user:pw@host:1080',
        autocomplete: 'off', spellcheck: 'false', 'aria-label': '智能粘贴代理链接'
      });

      var pasteBox = el('div', { 'class': 'smart-paste-box' },
        el('label', { 'class': 'smart-paste-label', for: 'proxy-paste-input' },
          el('span', { 'aria-hidden': 'true' }, svgIcon('bolt')),
          el('span', { text: '智能粘贴代理链接' })
        ),
        pasteInput,
        el('div', { 'class': 'field-hint', text: '支持 http://、https://、socks5://、socks5h://、host:port 与 [IPv6]:port；识别后立即清空粘贴框，认证信息不会回显。' })
      );

      var hintBox = el('div', { 'class': 'paste-hint-box' },
        el('span', { 'class': 'banner-icon', 'aria-hidden': 'true' }, svgIcon('info')),
        el('span', null,
          '也可把完整代理链接直接粘贴到下方「主机地址」输入框，自动拆分协议、主机、端口与账号密码。'
        )
      );

      var formGrid = el('div', { 'class': 'form-grid' },
        el('div', { 'class': 'form-field is-full' },
          el('div', { 'class': 'field-label-row' },
            el('label', { 'class': 'field-label', for: 'proxy-name', text: '备注名（可选）' })
          ),
          nameInput
        ),
        el('div', { 'class': 'form-field' },
          el('div', { 'class': 'field-label-row' },
            el('label', { 'class': 'field-label', for: 'proxy-scheme', text: '协议（scheme）' })
          ),
          schemeSelect
        ),
        el('div', { 'class': 'form-field' },
          el('div', { 'class': 'field-label-row' },
            el('label', { 'class': 'field-label', for: 'proxy-port', text: '端口（port）' })
          ),
          portInput
        ),
        el('div', { 'class': 'form-field is-full' },
          el('div', { 'class': 'field-label-row' },
            el('label', { 'class': 'field-label', for: 'proxy-host', text: '主机地址（host，支持粘贴自动拆分）' })
          ),
          hostInput
        ),
        el('div', { 'class': 'form-field' },
          el('div', { 'class': 'field-label-row' },
            el('label', { 'class': 'field-label', for: 'proxy-username', text: '用户名（选填）' })
          ),
          userInput
        ),
        el('div', { 'class': 'form-field' },
          el('div', { 'class': 'field-label-row' },
            el('label', { 'class': 'field-label', for: 'proxy-password', text: '密码（选填）' })
          ),
          passInput
        )
      );
      if (clearPassWrap) formGrid.appendChild(el('div', { 'class': 'form-field is-full' }, clearPassWrap));

      var resultBox = el('div', { id: 'proxy-modal-result', 'class': 'result-box', hidden: true });

      function applyParsed(parsed, fromPaste, moveFocus) {
        if (!parsed) return false;
        if (parsed.scheme) schemeSelect.value = parsed.scheme;
        hostInput.value = parsed.host;
        if (parsed.port) portInput.value = parsed.port;
        if (parsed.hadUserinfo) {
          userInput.value = parsed.username || '';
          passInput.value = parsed.password || '';
        }
        dirty = true;
        var shownHost = parsed.host.indexOf(':') !== -1 ? '[' + parsed.host + ']' : parsed.host;
        var summary = '已自动识别 ' + (parsed.scheme ? parsed.scheme.toUpperCase() : '自定义协议') +
          ' · ' + shownHost + (parsed.port ? ':' + parsed.port : '') +
          (parsed.hadUserinfo ? '（含认证信息）' : '');
        showFeedback(summary, false);
        if (fromPaste) {
          pasteInput.value = '';
        }
        if (moveFocus && parsed.port) {
          try {
            portInput.focus();
            var len = portInput.value.length;
            if (typeof portInput.setSelectionRange === 'function') portInput.setSelectionRange(len, len);
          } catch (e) { /* ignore */ }
        }
        return true;
      }

      function handlePasteInput(requirePort) {
        var raw = pasteInput.value.trim();
        if (!raw) return false;
        var parsed = parseProxyValue(raw);
        if (!parsed || (requirePort && !parsed.port && !parsed.scheme && !parsed.hadUserinfo)) {
          if (raw.indexOf('://') !== -1 || raw.indexOf('@') !== -1) {
            showFeedback('无法解析该代理链接，请检查协议、主机与端口格式', true);
          }
          return false;
        }
        if (!parsed.scheme && !parsed.port && !parsed.hadUserinfo) return false;
        return applyParsed(parsed, true, true);
      }

      pasteInput.addEventListener('input', function () {
        handlePasteInput(false);
      });
      pasteInput.addEventListener('paste', function () {
        setTimeout(function () { handlePasteInput(false); }, 0);
      });

      function handleHostSplit(moveFocus) {
        var raw = hostInput.value.trim();
        if (!raw) return false;
        var hasScheme = raw.indexOf('://') !== -1;
        var hasAt = raw.indexOf('@') !== -1;
        var bareHostPort = /^(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9][A-Za-z0-9._-]*):(\d{1,5})$/.test(raw);
        if (!hasScheme && !hasAt && !bareHostPort) return false;
        var parsed = parseProxyValue(raw);
        if (!parsed) return false;
        if (!parsed.scheme && !parsed.port && !parsed.hadUserinfo) return false;
        return applyParsed(parsed, false, moveFocus);
      }

      hostInput.addEventListener('input', function () {
        handleHostSplit(true);
      });
      hostInput.addEventListener('paste', function () {
        setTimeout(function () { handleHostSplit(false); }, 0);
      });
      hostInput.addEventListener('blur', function () {
        handleHostSplit(false);
      });

      [nameInput, schemeSelect, hostInput, portInput, userInput, passInput].forEach(function (inp) {
        inp.addEventListener('input', function () { dirty = true; });
        inp.addEventListener('change', function () { dirty = true; });
      });
      if (clearPassInput) clearPassInput.addEventListener('change', function () { dirty = true; });
      enabledInput.addEventListener('change', function () { dirty = true; });

      function showTestResult(body) {
        var ok = !!(body && body.ok);
        resultBox.hidden = false;
        resultBox.className = 'result-box ' + (ok ? 'result-success' : 'result-error');
        resultBox.replaceChildren();
        var iconWrap = el('span', { 'class': 'banner-icon', 'aria-hidden': 'true' });
        var ic = svgIcon(ok ? 'check' : 'xcircle');
        if (ic) iconWrap.appendChild(ic);
        resultBox.appendChild(iconWrap);
        var wrap = el('div', { 'class': 'proxy-test-preview' });
        if (ok) {
          var text = '连通成功';
          if (body.http_status !== null && body.http_status !== undefined && body.http_status !== 0) text += ' · HTTP ' + body.http_status;
          if (body.elapsed_ms !== undefined && body.elapsed_ms !== null) text += ' · ' + body.elapsed_ms + ' ms';
          wrap.appendChild(el('div', { 'class': 'proxy-test-preview-line', text: text }));
          var geoParts = dedupeParts([body.exit_country || '', body.exit_region || '', body.exit_city || '']);
          var geoLine = el('div', { 'class': 'proxy-test-preview-line' });
          if (geoParts.length) {
            var code = typeof body.exit_country_code === 'string' ? body.exit_country_code.trim().toUpperCase() : '';
            var flag = flagEmoji(code);
            if (flag) geoLine.appendChild(el('span', { 'class': 'geo-flag', 'aria-hidden': 'true', text: flag }));
            geoLine.appendChild(el('span', { text: '出口位置：' + geoParts.join(' · ') }));
          } else {
            geoLine.appendChild(el('span', { text: '出口位置：定位暂不可用' }));
          }
          wrap.appendChild(geoLine);
          if (body.exit_ip) {
            wrap.appendChild(el('div', { 'class': 'proxy-test-preview-line' },
              el('span', { text: '出口 IP：' }),
              el('span', { 'class': 'mono', text: String(body.exit_ip) })
            ));
          }
        } else {
          var errText = '连通失败：' + ((body && body.error) ? body.error : '无法通过代理访问目标站点');
          if (body && body.stage && STAGE_LABELS[body.stage]) errText += '（阶段：' + STAGE_LABELS[body.stage] + '）';
          if (body && body.http_status) errText += ' · HTTP ' + body.http_status;
          if (body && body.elapsed_ms !== undefined && body.elapsed_ms !== null) errText += ' · ' + body.elapsed_ms + ' ms';
          wrap.appendChild(el('div', { 'class': 'proxy-test-preview-line', text: errText }));
          if (body && body.hint) {
            wrap.appendChild(el('div', { 'class': 'proxy-test-preview-line', text: '建议：' + body.hint }));
          }
        }
        resultBox.appendChild(wrap);
      }

      function readFormValues() {
        var scheme = VALID_PROXY_SCHEMES.indexOf(schemeSelect.value) !== -1 ? schemeSelect.value : 'http';
        var host = hostInput.value.trim();
        var port = parseInt(portInput.value, 10);
        var username = userInput.value.trim();
        var password = passInput.value;
        var name = nameInput.value.trim();
        var enabled = !!enabledInput.checked;
        var clearPassword = !!(clearPassInput && clearPassInput.checked);
        return {
          scheme: scheme, host: host, port: port, username: username,
          password: password, name: name, enabled: enabled, clearPassword: clearPassword
        };
      }

      function validateHostPort(vals) {
        if (!vals.host || /\s/.test(vals.host) || vals.host.indexOf('://') !== -1 || vals.host.indexOf('/') !== -1) {
          toast('请填写有效的代理主机地址（不要包含空格或路径）', 'warning');
          hostInput.focus();
          return false;
        }
        if (!isFinite(vals.port) || vals.port < 1 || vals.port > 65535) {
          toast('端口必须为 1–65535 之间的整数', 'warning');
          portInput.focus();
          return false;
        }
        return true;
      }

      var testBtn = el('button', { type: 'button', id: 'btn-proxy-test-form', 'class': 'btn btn-secondary' });
      function setTestBtnBusy(busy) {
        testBtn.replaceChildren();
        var ic = svgIcon(busy ? 'refresh' : 'zap');
        if (ic) testBtn.appendChild(ic);
        testBtn.appendChild(el('span', { text: busy ? '测试中…' : '测试连接' }));
        testBtn.disabled = busy;
        testBtn.classList.toggle('btn-busy', busy);
      }
      setTestBtnBusy(false);
      testBtn.addEventListener('click', function () {
        if (state.proxyModal.testing) return;
        var vals = readFormValues();
        if (!validateHostPort(vals)) return;
        var payload = {
          scheme: vals.scheme,
          host: vals.host,
          port: vals.port,
          username: vals.username,
          password: vals.password
        };
        if (editing) payload.id = editing.id;
        state.proxyModal.testing = true;
        setTestBtnBusy(true);
        resultBox.hidden = true;
        api('/api/v1/proxies/test', { method: 'POST', body: payload })
          .then(function (res) {
            var body = res.body || {};
            state.proxyModal.testing = false;
            setTestBtnBusy(false);
            showTestResult(body);
            if (editing && body.proxy && typeof body.proxy === 'object') {
              updateProxyInState(body.proxy);
              renderProxies();
            }
            if (body.ok) {
              var okMsg = '代理连通测试成功';
              if (body.http_status) okMsg += ' · HTTP ' + body.http_status;
              if (body.elapsed_ms !== undefined && body.elapsed_ms !== null) okMsg += ' · ' + body.elapsed_ms + 'ms';
              toast(okMsg, 'success');
            } else {
              toast('代理连通测试失败：' + (body.error || '连接失败'), 'error');
            }
          }, function (err) {
            state.proxyModal.testing = false;
            setTestBtnBusy(false);
            if (err.status === 429) {
              var secs = retryAfterSecondsFrom(err);
              showTestResult({ ok: false, error: '测试过于频繁，请 ' + secs + ' 秒后再试' });
              toast('代理测试冷却中，请 ' + secs + ' 秒后再试', 'warning');
            } else {
              showTestResult({ ok: false, error: err.message || '请求失败' });
              toast(err.message || '代理连通测试失败', 'error');
            }
          });
      });

      var cancelBtn = el('button', { type: 'button', 'class': 'btn btn-secondary', text: '取消', onclick: function () { closeModal(); } });
      var saveBtn = el('button', { type: 'submit', id: 'btn-proxy-save', 'class': 'btn btn-ink', text: '保存代理' });
      var foot = el('div', { 'class': 'modal-foot' },
        el('div', { 'class': 'modal-foot-left' }, testBtn),
        cancelBtn,
        saveBtn
      );

      var body = el('div', { 'class': 'modal-body' },
        pasteBox,
        feedbackEl,
        hintBox,
        formGrid,
        el('div', { 'class': 'settings-section' }, enabledRow),
        resultBox
      );

      var form = el('form', { id: 'proxy-form', novalidate: true }, body, foot);
      form.addEventListener('submit', function (ev) {
        ev.preventDefault();
        var vals = readFormValues();
        if (!validateHostPort(vals)) return;
        var payload = {
          name: vals.name,
          scheme: vals.scheme,
          host: vals.host,
          port: vals.port,
          username: vals.username,
          password: vals.password,
          enabled: vals.enabled
        };
        if (editing) payload.clear_password = vals.clearPassword;
        saveBtn.disabled = true;
        testBtn.disabled = true;
        saveBtn.textContent = '保存中…';
        var url = editing ? ('/api/v1/proxies/' + encodeURIComponent(editing.id)) : '/api/v1/proxies';
        api(url, { method: editing ? 'PUT' : 'POST', body: payload })
          .then(function (res) {
            var resp = res.body || {};
            if (resp.proxy) updateProxyInState(resp.proxy);
            if (typeof resp.active_count === 'number') state.proxies.activeCount = resp.active_count;
            else recomputeActiveCount();
            state.proxies.loaded = true;
            state.proxies.batchPending = false;
            closeModal(true);
            toast(editing ? '已保存代理修改' : '已添加代理', 'success');
            if (resp.proxy) renderProxies();
            else loadProxies(true);
          }, function (err) {
            saveBtn.disabled = false;
            testBtn.disabled = false;
            saveBtn.textContent = '保存代理';
            toast(err.message || '保存代理失败', 'error');
            if (err.status === 404) {
              closeModal(true);
              loadProxies(true);
            }
          });
      });

      dialog.appendChild(head);
      dialog.appendChild(form);
    }, {
      label: editing ? '编辑代理' : '添加代理',
      triggerEl: triggerEl,
      proxyModal: true,
      focusSelector: '#proxy-paste-input',
      dirtyCheck: function () { return dirty; }
    });
  }

  function confirmDeleteProxy(p) {
    if (!p) return;
    var name = proxyDisplayName(p);
    var activeAfter = (state.proxies.activeCount || 0) - (p.enabled ? 1 : 0);
    var extra = activeAfter <= 0 && p.enabled ? ' 删除后活动代理池将为空，系统会自动回退直连模式。' : '';
    openConfirm({
      title: '删除代理',
      message: '确定删除代理「' + name + '」吗？删除后无法恢复，若其正在轮询池中也会立即移出。' + extra,
      confirmLabel: '确认删除',
      cancelLabel: '取消',
      danger: true,
      onConfirm: function () {
        api('/api/v1/proxies/' + encodeURIComponent(p.id), { method: 'DELETE' })
          .then(function (res) {
            var body = res.body || {};
            state.proxies.items = state.proxies.items.filter(function (it) {
              return it && String(it.id) !== String(p.id);
            });
            if (typeof body.active_count === 'number') state.proxies.activeCount = body.active_count;
            else recomputeActiveCount();
            toast('已删除代理', 'success');
            renderProxies();
          }, function (err) {
            if (err.status === 404) {
              toast('代理不存在或已删除，正在刷新列表', 'warning');
              loadProxies(true);
            } else {
              toast(err.message || '删除代理失败', 'error');
            }
          });
      }
    });
  }

  /* ------------------------------------------------------------------------
   * View 3 — System logs: normalization & forensic rendering
   * ---------------------------------------------------------------------- */

  function normalizeLogDetail(detail) {
    if (detail === null || detail === undefined) return null;
    var obj = detail;
    if (typeof detail === 'string') {
      var s = detail.trim();
      if (!s || s === '{}' || s === 'null') return null;
      try { obj = JSON.parse(s); } catch (e) { return null; }
    }
    if (obj === null || typeof obj !== 'object' || Array.isArray(obj)) return null;
    if (!Object.keys(obj).length) return null;
    return obj;
  }

  function formatLogJson(obj) {
    try {
      return JSON.stringify(obj, null, 2);
    } catch (e) {
      return String(obj);
    }
  }

  function isScalar(v) {
    return v === null || typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean';
  }

  function deriveSummaryTags(forensic) {
    var tags = [];
    var seen = {};
    function push(t) {
      if (t === null || t === undefined) return;
      var s = String(t).trim();
      if (!s || tags.length >= 4) return;
      var k = s.toLowerCase();
      if (seen[k]) return;
      seen[k] = true;
      tags.push(s);
    }
    var ctx = forensic.context || {};
    if (ctx.mode !== undefined || ctx.total_count !== undefined || ctx.updated_count !== undefined || ctx.enqueued_immediate_count !== undefined) {
      var modeLabel = ctx.mode === 'overwrite' ? '覆盖' : ctx.mode === 'toggle' ? '切换' : (ctx.mode !== undefined && ctx.mode !== null ? String(ctx.mode) : '');
      var enabledLabel = (typeof ctx.enabled === 'boolean') ? (ctx.enabled ? '开启' : '停用') : '';
      var modeCombo = [modeLabel, enabledLabel].filter(function (x) { return x !== ''; }).join(' · ');
      if (modeCombo) push(modeCombo);
      if (ctx.total_count !== undefined && ctx.total_count !== null) push('目标 ' + ctx.total_count + ' 台');
      if (ctx.updated_count !== undefined && ctx.updated_count !== null) push('更新 ' + ctx.updated_count + ' 台');
      if (ctx.enqueued_immediate_count !== undefined && ctx.enqueued_immediate_count !== null) push('即时入队 ' + ctx.enqueued_immediate_count + ' 条');
    }
    if (forensic.stage && forensic.stage !== 'complete' && STAGE_LABELS[forensic.stage]) push(STAGE_LABELS[forensic.stage]);
    if (forensic.error_code) push(ERROR_CODE_SHORT[forensic.error_code] || forensic.error_code);
    if (ctx.http_status !== undefined && ctx.http_status !== null) push('HTTP ' + ctx.http_status);
    if (ctx.route !== undefined && ctx.route !== null) push(ROUTE_LABELS[ctx.route] || ctx.route);
    if (ctx.elapsed_ms !== undefined && ctx.elapsed_ms !== null) push(ctx.elapsed_ms + ' ms');
    if (ctx.parsed_count !== undefined && ctx.parsed_count !== null) push('解析 ' + ctx.parsed_count + ' 款');
    if (ctx.exit_location !== undefined && ctx.exit_location !== null) push(ctx.exit_location);
    if (ctx.exit_ip !== undefined && ctx.exit_ip !== null) push(ctx.exit_ip);
    if (ctx.proxy_id !== undefined && ctx.proxy_id !== null) push('代理 #' + ctx.proxy_id);
    if (ctx.product_name !== undefined && ctx.product_name !== null) push(ctx.product_name);
    if (ctx.stock_state !== undefined && ctx.stock_state !== null) push(STOCK_LABELS[ctx.stock_state] || ctx.stock_state);
    if (ctx.total !== undefined && ctx.total !== null) push('共 ' + ctx.total + ' 条');
    return tags;
  }

  function normalizeForensic(log) {
    var raw = normalizeLogDetail(log && log.detail) || {};
    var context = {};
    var rawContext = raw.context;
    if (rawContext && typeof rawContext === 'object' && !Array.isArray(rawContext)) {
      var ck = Object.keys(rawContext);
      for (var i = 0; i < ck.length; i++) {
        var key = ck[i];
        if (key === '__proto__' || key === 'constructor' || key === 'prototype') continue;
        if (isScalar(rawContext[key])) context[key] = rawContext[key];
      }
    } else {
      var rk = Object.keys(raw);
      for (var j = 0; j < rk.length; j++) {
        var k2 = rk[j];
        if (DETAIL_TOP_KEYS[k2]) continue;
        if (k2 === '__proto__' || k2 === 'constructor' || k2 === 'prototype') continue;
        if (isScalar(raw[k2])) context[k2] = raw[k2];
      }
    }

    /* Legacy route/proxy normalization */
    if (typeof context.route === 'string') {
      var rv = context.route.trim();
      if (rv && rv !== 'direct' && rv !== 'proxy' && (rv.indexOf('://') !== -1 || rv.indexOf(':') !== -1)) {
        if (context.proxy === undefined) context.proxy = rv;
        context.route = 'proxy';
      }
    }
    if (context.proxy !== undefined && context.proxy !== null && context.route === undefined) {
      context.route = 'proxy';
    }

    var errorCode = '';
    if (typeof raw.error_code === 'string' && raw.error_code.trim()) {
      errorCode = raw.error_code.trim();
    } else if (typeof raw.error === 'string' && LEGACY_ERROR_CODES[raw.error.trim()]) {
      errorCode = raw.error.trim();
    }
    if (errorCode && context.error_code === undefined) {
      /* error_code lives at top level; keep context clean */
    }

    var summaryTags = [];
    if (Array.isArray(raw.summary_tags)) {
      var seenTag = {};
      for (var t = 0; t < raw.summary_tags.length && summaryTags.length < 4; t++) {
        var tv = raw.summary_tags[t];
        if (typeof tv !== 'string' && typeof tv !== 'number') continue;
        var ts = String(tv).trim();
        if (!ts || seenTag[ts]) continue;
        seenTag[ts] = true;
        summaryTags.push(ts);
      }
    }

    var forensic = {
      raw: raw,
      isV1: raw.v === 1 || !!raw.event || !!raw.context || !!raw.cause || !!raw.hint || !!raw.summary_tags,
      event: (typeof raw.event === 'string') ? raw.event : '',
      stage: (typeof raw.stage === 'string') ? raw.stage : ((typeof context.stage === 'string') ? context.stage : ''),
      error_code: errorCode,
      cause: (typeof raw.cause === 'string') ? raw.cause : '',
      hint: (typeof raw.hint === 'string') ? raw.hint : '',
      summaryTags: summaryTags,
      context: context,
      changes: Array.isArray(raw.changes) ? raw.changes.filter(function (c) { return c && typeof c === 'object'; }) : [],
      chain: Array.isArray(raw.chain) ? raw.chain.filter(function (c) { return c && typeof c === 'object'; }) : [],
      triggered_rules: Array.isArray(raw.triggered_rules) ? raw.triggered_rules.filter(function (c) { return c && typeof c === 'object'; }) : [],
      failures: Array.isArray(raw.failures) ? raw.failures.filter(function (c) { return c && typeof c === 'object'; }) : [],
      omitted_count: (typeof raw.omitted_count === 'number' && isFinite(raw.omitted_count)) ? raw.omitted_count : 0
    };
    if (!forensic.summaryTags.length) {
      forensic.summaryTags = deriveSummaryTags(forensic);
    }
    return forensic;
  }

  function formatContextValue(key, value) {
    if (value === null || value === undefined) return '—';
    if (typeof value === 'boolean') return value ? '是' : '否';
    if (key === 'route') return ROUTE_LABELS[value] || String(value);
    if (key === 'mode') return value === 'overwrite' ? '覆盖' : (value === 'toggle' ? '切换' : String(value));
    if (key === 'trigger') return TRIGGER_LABELS[value] || String(value);
    if (key === 'geo_status') return GEO_STATUS_LABELS[value] || String(value);
    if (key === 'status') return NOTIF_STATUS_LABELS[value] || String(value);
    if (key === 'stock_state' || key === 'prev_state' || key === 'curr_state') return STOCK_LABELS[value] || String(value);
    if (key === 'cycle') return CYCLE_LABELS[String(value).toLowerCase()] || String(value);
    if (key === 'stage') return STAGE_LABELS[value] || String(value);
    if (key === 'elapsed_ms' || key === 'dial_ms' || key === 'geo_elapsed_ms') {
      return (typeof value === 'number' || /^\d+$/.test(String(value))) ? (String(value) + ' ms') : String(value);
    }
    if (key === 'next_due_at' || key === 'not_before' || key === 'next_retry_at') {
      var ts = parseTs(value);
      if (ts !== null) return formatShanghai(ts);
      return String(value);
    }
    return String(value);
  }

  function contextValueClass(key, value) {
    if (value === null || value === undefined) return '';
    if (key === 'http_status' && typeof value === 'number' && value >= 400) return 'is-alert';
    if (key === 'geo_status' && value === 'unavailable') return 'is-warn';
    if (key === 'geo_status' && value === 'ok') return 'is-ok';
    if (key === 'status' && (value === 'failed' || value === 'delivery_uncertain')) return 'is-alert';
    if (key === 'status' && value === 'accepted') return 'is-ok';
    if (key === 'route' && value === 'proxy') return '';
    return '';
  }

  function formatChangeValue(field, v) {
    if (v === null || v === undefined) return '—';
    if (typeof v === 'boolean') return v ? '是' : '否';
    if (field === 'stock_state') return STOCK_LABELS[v] || String(v);
    if (field === 'cycle') return CYCLE_LABELS[String(v).toLowerCase()] || String(v);
    return String(v);
  }

  function clearCorrelationState(restoreQ) {
    var lg = state.logs;
    if (!lg.corr) return;
    var prev = lg.corrPrevQ || '';
    lg.corr = null;
    lg.corrPrevQ = '';
    if (restoreQ) {
      lg.q = prev;
      if (dom.logQ) dom.logQ.value = prev;
      if (dom.btnClearLogQ) dom.btnClearLogQ.hidden = !prev;
    }
  }

  function renderCorrBar() {
    if (!dom.logCorrBar) return;
    var lg = state.logs;
    dom.logCorrBar.replaceChildren();
    if (!lg.corr) {
      dom.logCorrBar.hidden = true;
      return;
    }
    dom.logCorrBar.hidden = false;
    var label = CONTEXT_LABELS[lg.corr.key] || lg.corr.key;
    dom.logCorrBar.appendChild(el('span', { text: '关联筛选：' }));
    dom.logCorrBar.appendChild(el('span', { 'class': 'corr-chip' },
      el('span', { text: label + ' = ' }),
      el('span', { 'class': 'mono', text: lg.corr.value })
    ));
    dom.logCorrBar.appendChild(el('span', { 'class': 'muted', text: '（保留模块与级别条件；搜索内容不会写入 URL）' }));
    dom.logCorrBar.appendChild(el('button', {
      type: 'button',
      'class': 'link-btn',
      text: '移除关联筛选',
      onclick: function () {
        clearCorrelationState(true);
        renderCorrBar();
        if (state.view === 'logs') loadLogsReset();
      }
    }));
  }

  function applyCorrelation(key, value) {
    var lg = state.logs;
    var val = (value === null || value === undefined) ? '' : String(value).trim();
    if (!val) return;
    var prevQ = lg.corr ? lg.corrPrevQ : lg.q;
    lg.corr = { key: key, value: val };
    lg.corrPrevQ = prevQ || '';
    lg.q = val;
    if (dom.logQ) dom.logQ.value = val;
    if (dom.btnClearLogQ) dom.btnClearLogQ.hidden = false;
    renderCorrBar();
  }

  function openLogsForCorrelation(key, value) {
    var val = (value === null || value === undefined) ? '' : String(value).trim();
    if (!val) return;
    applyCorrelation(key, val);
    if (state.view !== 'logs') {
      navigate('logs', { logsReload: true });
    } else {
      loadLogsReset();
    }
  }

  /* ---- Log loading: page mode (page / page_size) ---- */

  function buildLogParams(page, size) {
    var lg = state.logs;
    var params = new URLSearchParams();
    params.set('page', String(page));
    params.set('page_size', String(size));
    if (lg.module) params.set('module', lg.module);
    if (lg.level) params.set('level', lg.level);
    if (lg.q.trim()) params.set('q', lg.q.trim());
    return params;
  }

  function logItemsSignature() {
    var lg = state.logs;
    return [lg.module, lg.level, lg.q.trim()].join('\u0001');
  }

  function loadLogsReset() {
    state.pagers.logs.page = 1;
    loadLogs({ clear: true });
  }

  function updateLogsCappedNote() {
    updateCappedNote(dom.logsCappedNote, state.logs.meta);
  }

  function renderLogsPager() {
    var lg = state.logs;
    var meta = lg.meta;
    if (!meta.loaded) {
      renderPager(dom.pagerLogs, 'logs', { page: 1, pageSize: effectivePageSize('logs'), totalPages: 1, total: 0, start: 0, end: 0 }, { hidden: true });
      return;
    }
    var pm = buildServerPagerMeta('logs', meta, lg.items.length);
    renderPager(dom.pagerLogs, 'logs', pm, {
      ariaLabel: '系统日志分页',
      onPage: function (p) { handleListPageChange('logs', p); },
      onPageSize: function (s) { handleListPageSizeChange('logs', s); }
    });
  }

  function captureLogFocus() {
    var active = document.activeElement;
    if (!active || !dom.logList || !dom.logList.contains(active)) return null;
    var item = active.closest ? active.closest('.log-item') : null;
    if (!item) return null;
    var info = { id: item.getAttribute('data-log-id') || '', role: 'head' };
    if (active.classList && active.classList.contains('log-head')) info.role = 'head';
    else if (active.classList && active.classList.contains('forensic-copy-btn')) info.role = 'copy';
    return info;
  }

  function restoreLogFocus(info) {
    if (!info || !info.id || !dom.logList) return;
    var item = dom.logList.querySelector('[data-log-id="' + String(info.id).replace(/"/g, '\\"') + '"]');
    if (!item) return;
    var target = info.role === 'copy' ? item.querySelector('.forensic-copy-btn') : item.querySelector('.log-head');
    if (target && typeof target.focus === 'function') {
      try { target.focus({ preventScroll: true }); } catch (e) { /* ignore */ }
    }
  }

  function captureListAnchor(container, selector) {
    if (!container) return null;
    var nodes = $all(selector, container);
    if (!nodes.length) return null;
    var anchorId = nodes[0].getAttribute('data-log-id') || nodes[0].getAttribute('data-product-id') || '';
    return { id: anchorId, top: nodes[0].getBoundingClientRect().top };
  }

  function restoreListAnchor(container, selector, anchor) {
    if (!container || !anchor || !anchor.id) return;
    var node = container.querySelector('[data-log-id="' + String(anchor.id).replace(/"/g, '\\"') + '"]');
    if (!node) return;
    var delta = node.getBoundingClientRect().top - anchor.top;
    if (Math.abs(delta) > 1) {
      try { window.scrollBy(0, delta); } catch (e) { /* ignore */ }
    }
  }

  function loadLogs(opts) {
    var lg = state.logs;
    var o = opts || {};
    var pg = state.pagers.logs;
    var silent = !!o.silent;
    var size = effectivePageSize('logs');
    var page = pg.page || 1;
    if (silent) {
      if (page !== 1) return;
      if (lg.loading || lg.silentLoading) return;
      if (!lg.loadedOnce) return;
      if (lg.pending) return;
      var silentSeq = ++lg.seq;
      lg.silentLoading = true;
      var silentSize = size;
      api('/api/v1/logs?' + buildLogParams(1, silentSize).toString())
        .then(function (res) {
          if (silentSeq !== lg.seq) return;
          lg.silentLoading = false;
          var body = res.body || {};
          var list = Array.isArray(body.logs) ? body.logs : [];
          var meta = parseServerMeta(body, list, silentSize);
          lg.lastFetchAt = Date.now();
          lg.lastHeadAt = Date.now();
          applySilentLogsUpdate(list, meta);
        }, function () {
          if (silentSeq !== lg.seq) return;
          lg.silentLoading = false;
          lg.lastHeadAt = Date.now();
        });
      return;
    }
    lg.loading = true;
    lg.error = '';
    lg.pending = null;
    lg.pendingMeta = null;
    lg.pendingNewCount = 0;
    updateLogsNewBar();
    if (o.clear) {
      lg.items = [];
      lg.meta = makeListMeta(size);
    }
    updateLogsSummary();
    renderLogs();
    var seq = ++lg.seq;
    api('/api/v1/logs?' + buildLogParams(page, size).toString())
      .then(function (res) {
        if (seq !== lg.seq) return;
        var body = res.body || {};
        var list = Array.isArray(body.logs) ? body.logs : [];
        var meta = parseServerMeta(body, list, size);
        var anchor = captureListAnchor(dom.logList, '.log-item');
        var focusInfo = captureLogFocus();
        lg.loading = false;
        lg.loadedOnce = true;
        lg.error = '';
        lg.lastFetchAt = Date.now();
        lg.lastHeadAt = Date.now();
        pg.page = meta.page;
        lg.items = list;
        lg.meta = meta;
        renderLogs();
        restoreLogFocus(focusInfo);
        restoreListAnchor(dom.logList, '.log-item', anchor);
        recordKnownLogs(list);
        var logsViewVisible = state.view === 'logs' && dom.viewLogs && !dom.viewLogs.hidden;
        if (meta.page === 1 && logsViewVisible && document.visibilityState === 'visible') {
          confirmLogsReadFromPage(list);
        } else {
          updateNavDots();
        }
      }, function (err) {
        if (seq !== lg.seq) return;
        lg.loading = false;
        lg.error = (err && err.message) || '加载日志失败';
        lg.lastFetchAt = Date.now();
        if (!o.clear && lg.meta.loaded) pg.page = lg.meta.page;
        renderLogs();
        if (o.manual) toast('刷新日志失败：' + (err.message || '请求失败'), 'error');
      });
  }

  function applySilentLogsUpdate(list, meta) {
    var lg = state.logs;
    recordKnownLogs(list);
    var oldIds = lg.items.map(listIdKey).join(',');
    var newIds = list.map(listIdKey).join(',');
    if (oldIds === newIds) {
      lg.meta = meta;
      updateLogsCappedNote();
      renderLogsPager();
      updateLogsSummary();
      updateNavDots();
      return;
    }
    var expandedCount = 0;
    for (var ei = 0; ei < lg.items.length; ei++) {
      var ekey = listIdKey(lg.items[ei]);
      if (ekey && lg.expanded[ekey]) expandedCount++;
    }
    var y = (typeof window !== 'undefined') ? (window.scrollY || window.pageYOffset || 0) : 0;
    var focusInList = !!(document.activeElement && dom.logList && dom.logList.contains(document.activeElement));
    var reading = expandedCount > 0 || y > 160 || focusInList;
    if (reading && lg.items.length) {
      var oldSet = {};
      lg.items.forEach(function (it) {
        var key = listIdKey(it);
        if (key) oldSet[key] = true;
      });
      var newCount = 0;
      list.forEach(function (it) {
        var key = listIdKey(it);
        if (key && !oldSet[key]) newCount++;
      });
      if (newCount <= 0) newCount = 1;
      lg.pending = list;
      lg.pendingMeta = meta;
      lg.pendingNewCount = newCount;
      updateLogsNewBar();
      updateLogsSummary();
      updateNavDots();
      return;
    }
    var anchor = captureListAnchor(dom.logList, '.log-item');
    var focusInfo = captureLogFocus();
    lg.items = list;
    lg.meta = meta;
    lg.pending = null;
    lg.pendingMeta = null;
    lg.pendingNewCount = 0;
    state.pagers.logs.page = meta.page;
    updateLogsNewBar();
    renderLogs();
    restoreLogFocus(focusInfo);
    restoreListAnchor(dom.logList, '.log-item', anchor);
    updateNavDots();
  }

  function flushPendingLogs() {
    var lg = state.logs;
    if (!lg.pending) {
      updateLogsNewBar();
      return;
    }
    var anchor = captureListAnchor(dom.logList, '.log-item');
    var focusInfo = captureLogFocus();
    lg.items = lg.pending;
    lg.meta = lg.pendingMeta || lg.meta;
    state.pagers.logs.page = lg.meta.page || 1;
    lg.pending = null;
    lg.pendingMeta = null;
    lg.pendingNewCount = 0;
    updateLogsNewBar();
    renderLogs();
    restoreLogFocus(focusInfo);
    restoreListAnchor(dom.logList, '.log-item', anchor);
    recordKnownLogs(lg.items);
    if (state.view === 'logs' && document.visibilityState === 'visible') {
      confirmLogsReadFromPage(lg.items);
    } else {
      updateNavDots();
    }
  }

  function updateLogsSummary() {
    if (!dom.logsSummary) return;
    var lg = state.logs;
    if (!lg.loadedOnce && !lg.items.length) {
      dom.logsSummary.textContent = lg.loading ? '加载中…' : '—';
      return;
    }
    var errs = 0;
    var warns = 0;
    for (var i = 0; i < lg.items.length; i++) {
      var lv = String((lg.items[i] && lg.items[i].level) || '').toUpperCase();
      if (lv === 'ERROR') errs++;
      else if (lv === 'WARN') warns++;
    }
    var bits = ['已加载 ' + lg.items.length + ' 条'];
    if (lg.meta && lg.meta.loaded && lg.meta.total > lg.items.length) bits.push('共 ' + lg.meta.total + ' 条');
    if (errs > 0) bits.push('错误 ' + errs);
    if (warns > 0) bits.push('警告 ' + warns);
    if (lg.loading || lg.headLoading) bits.push('同步中…');
    if (lg.autoRefresh) {
      if (lg.lastHeadAt) bits.push('最近同步 ' + formatShanghai(new Date(lg.lastHeadAt).toISOString()).slice(11));
    } else {
      bits.push('自动刷新已关闭');
    }
    dom.logsSummary.textContent = bits.join(' · ');
  }

  function updateLogsNewBar() {
    if (!dom.logsNewBar || !dom.btnLogsNew) return;
    var lg = state.logs;
    var n = lg.pending ? (lg.pendingNewCount || lg.pending.length || 1) : 0;
    if (n <= 0) {
      dom.logsNewBar.hidden = true;
      return;
    }
    dom.logsNewBar.hidden = false;
    dom.btnLogsNew.hidden = false;
    dom.btnLogsNew.textContent = '有 ' + n + ' 条新日志';
  }

  /* ---- Log row & 4-section forensic card ---- */

  function findLogById(id) {
    var items = state.logs.items || [];
    for (var i = 0; i < items.length; i++) {
      if (items[i] && String(items[i].id) === String(id)) return items[i];
    }
    return null;
  }

  function buildLogItem(log) {
    var id = (log && log.id !== undefined && log.id !== null) ? String(log.id) : '';
    var level = String((log && log.level) || 'INFO').toUpperCase();
    var levelKey = level === 'ERROR' ? 'error' : (level === 'WARN' ? 'warn' : 'info');
    var forensic = normalizeForensic(log);
    var expanded = !!state.logs.expanded[id];
    var jsonOpen = !!state.logs.expandedJSON[id];
    var moduleName = String((log && log.module) || 'system');

    var headChildren = [
      el('span', { 'class': 'log-time', text: formatShanghaiClockMs(log && log.created_at), title: formatShanghaiMs(log && log.created_at) }),
      el('span', { 'class': 'log-level log-level-' + levelKey, text: level }),
      el('span', { 'class': 'log-module', text: moduleName }),
      el('span', { 'class': 'log-message', text: (log && log.message !== null && log.message !== undefined) ? String(log.message) : '' })
    ];
    if (forensic.summaryTags.length) {
      var tagsWrap = el('span', { 'class': 'log-tags' });
      forensic.summaryTags.slice(0, 4).forEach(function (tag) {
        tagsWrap.appendChild(el('span', { 'class': 'log-tag', text: tag, title: tag }));
      });
      headChildren.push(tagsWrap);
    }
    var chev = el('span', { 'class': 'log-chevron', 'aria-hidden': 'true' });
    var chIc = svgIcon('chevron');
    if (chIc) chev.appendChild(chIc);
    headChildren.push(chev);

    var headBtn = el('button', {
      type: 'button',
      'class': 'log-head',
      'aria-expanded': expanded ? 'true' : 'false',
      'aria-controls': 'log-forensic-' + id
    }, headChildren);

    var item = el('div', {
      'class': 'log-item level-' + levelKey + (expanded ? ' is-expanded' : ''),
      dataset: { logId: id }
    }, headBtn);

    var forensicEl = null;
    if (expanded) {
      forensicEl = buildForensicCard(log, forensic, id, jsonOpen);
      item.appendChild(forensicEl);
    }

    headBtn.addEventListener('click', function () {
      var isOpen = !state.logs.expanded[id];
      if (isOpen) state.logs.expanded[id] = true;
      else delete state.logs.expanded[id];
      item.classList.toggle('is-expanded', isOpen);
      headBtn.setAttribute('aria-expanded', isOpen ? 'true' : 'false');
      var card = item.querySelector('.log-forensic');
      if (isOpen) {
        if (!card) {
          var lgNow = findLogById(id) || log;
          card = buildForensicCard(lgNow, normalizeForensic(lgNow), id, !!state.logs.expandedJSON[id]);
          item.appendChild(card);
        }
        card.hidden = false;
      } else if (card) {
        card.hidden = true;
      }
    });

    return item;
  }

  function buildForensicMetaItem(label, value) {
    return el('span', { 'class': 'forensic-meta-item' },
      el('span', { text: label + ' ' }),
      el('strong', { 'class': 'mono', text: value })
    );
  }

  function buildCalloutRow(key, text) {
    return el('div', { 'class': 'callout-row' },
      el('span', { 'class': 'callout-key', text: key }),
      el('span', { 'class': 'callout-text', text: text })
    );
  }

  function buildForensicCard(log, forensic, id, jsonOpen) {
    var level = String((log && log.level) || 'INFO').toUpperCase();
    var levelKey = level === 'ERROR' ? 'error' : (level === 'WARN' ? 'warn' : 'info');
    var card = el('div', {
      'class': 'log-forensic',
      id: 'log-forensic-' + id,
      dataset: { logId: id }
    });

    /* ---- Section 1: meta strip + summary & troubleshooting callout ---- */
    var meta = el('div', { 'class': 'forensic-meta' });
    meta.appendChild(buildForensicMetaItem('日志 ID', '#' + id));
    meta.appendChild(buildForensicMetaItem('完整时间', formatShanghaiMs(log && log.created_at) + ' (UTC+8)'));
    meta.appendChild(buildForensicMetaItem('模块', String((log && log.module) || 'system')));
    meta.appendChild(buildForensicMetaItem('级别', level));
    if (forensic.stage) meta.appendChild(buildForensicMetaItem('阶段', STAGE_LABELS[forensic.stage] || forensic.stage));
    if (forensic.error_code) meta.appendChild(el('span', { 'class': 'forensic-code-badge', text: forensic.error_code }));
    if (forensic.event) meta.appendChild(buildForensicMetaItem('事件', forensic.event));

    var copyBtn = el('button', {
      type: 'button',
      'class': 'forensic-copy-btn',
      title: '复制脱敏后的排查信息（IP 与代理主机已遮盖）'
    });
    var copyIc = svgIcon('copy');
    if (copyIc) copyBtn.appendChild(copyIc);
    copyBtn.appendChild(el('span', { 'class': 'copy-btn-label', text: '复制排查信息' }));
    copyBtn.addEventListener('click', function () {
      handleCopyLog(log, forensic, id, copyBtn, card);
    });
    meta.appendChild(copyBtn);
    card.appendChild(meta);

    var summarySec = el('div', { 'class': 'forensic-section' });
    var calloutCls = levelKey === 'error' ? 'callout-error' : (levelKey === 'warn' ? 'callout-warn' : 'callout-info');
    var callout = el('div', { 'class': 'forensic-callout ' + calloutCls });
    if (levelKey === 'info') {
      var hasCause = !!forensic.cause;
      var hasHint = !!forensic.hint;
      if (hasCause || hasHint) {
        if (hasCause) callout.appendChild(buildCalloutRow('原因', forensic.cause));
        if (hasHint) callout.appendChild(buildCalloutRow('建议排查步骤', forensic.hint));
      } else {
        callout.appendChild(buildCalloutRow('结论', (log && log.message) ? String(log.message) : '—'));
        if (forensic.error_code) callout.appendChild(buildCalloutRow('错误码', forensic.error_code + (ERROR_CODE_LABELS[forensic.error_code] ? ' · ' + ERROR_CODE_LABELS[forensic.error_code] : '')));
      }
    } else {
      var causeText = forensic.cause || (forensic.error_code && ERROR_CODE_LABELS[forensic.error_code]) || '该记录未提供详细原因';
      var hintText = forensic.hint || '建议检查同一运行的上下文，避免生成推测。';
      callout.appendChild(buildCalloutRow('原因', causeText));
      callout.appendChild(buildCalloutRow('建议排查步骤', hintText));
    }
    summarySec.appendChild(callout);
    card.appendChild(summarySec);

    /* ---- Section 2: execution context grid (<dl>) ---- */
    var ctxSec = el('div', { 'class': 'forensic-section' });
    ctxSec.appendChild(el('div', { 'class': 'forensic-block-title', text: '执行上下文' }));
    var ctx = forensic.context || {};
    var orderedKeys = [];
    var usedKeys = {};
    CONTEXT_LABEL_ORDER.forEach(function (k) {
      if (Object.prototype.hasOwnProperty.call(ctx, k)) {
        orderedKeys.push(k);
        usedKeys[k] = true;
      }
    });
    Object.keys(ctx).sort().forEach(function (k) {
      if (usedKeys[k]) return;
      if (k === '__proto__' || k === 'constructor' || k === 'prototype') return;
      orderedKeys.push(k);
    });
    if (!orderedKeys.length) {
      ctxSec.appendChild(el('div', { 'class': 'detail-empty', text: '该记录未提供执行上下文字段。' }));
    } else {
      var dl = el('dl', { 'class': 'forensic-context' });
      orderedKeys.forEach(function (key) {
        var value = ctx[key];
        var label = CONTEXT_LABELS[key] || key;
        var cell = el('div', { 'class': 'context-cell' });
        cell.appendChild(el('dt', { 'class': 'context-key', text: label }));
        var dd = el('dd', { 'class': 'context-val' + (contextValueClass(key, value) ? ' ' + contextValueClass(key, value) : '') });
        var textVal = formatContextValue(key, value);
        dd.appendChild(el('span', { text: textVal, title: textVal }));
        if ((key === 'run_id' || key === 'batch_id') && value !== null && value !== undefined && String(value).trim() !== '') {
          dd.appendChild(el('button', {
            type: 'button',
            'class': 'corr-link-btn',
            text: '查看关联日志',
            title: '按' + label + '筛选系统日志',
            onclick: function () {
              applyCorrelation(key, String(value));
              if (state.view === 'logs') loadLogsReset();
              else navigate('logs', { logsReload: true });
            }
          }));
        }
        cell.appendChild(dd);
        dl.appendChild(cell);
      });
      ctxSec.appendChild(dl);
    }
    card.appendChild(ctxSec);

    /* ---- Section 3: changes / chain / triggered_rules / failures ---- */
    var hasSection3 = forensic.changes.length || forensic.chain.length || forensic.triggered_rules.length || forensic.failures.length;
    if (hasSection3) {
      var relSec = el('div', { 'class': 'forensic-section' });
      relSec.appendChild(el('div', { 'class': 'forensic-block-title', text: '关联指标 / 变动对比' }));

      if (forensic.changes.length) {
        var changesWrap = el('div', { 'class': 'forensic-subsection' });
        changesWrap.appendChild(el('div', { 'class': 'field-hint', text: '变动对比' }));
        var changeList = el('div', { 'class': 'change-list' });
        forensic.changes.forEach(function (ch) {
          var field = (ch && ch.field) ? String(ch.field) : '';
          var fieldLabel = FIELD_LABELS[field] || CONTEXT_LABELS[field] || field || '字段';
          var beforeVal = formatChangeValue(field, ch.before);
          var afterVal = formatChangeValue(field, ch.after);
          var row = el('div', { 'class': 'change-row' },
            el('span', { 'class': 'change-field', text: fieldLabel })
          );
          if (JSON.stringify(ch.before) !== JSON.stringify(ch.after)) {
            row.appendChild(el('span', { 'class': 'delta-pill', text: beforeVal }));
            row.appendChild(el('span', { 'class': 'delta-arrow', 'aria-label': '变为', text: '→' }));
            row.appendChild(el('span', { 'class': 'delta-pill is-new', text: afterVal }));
          } else {
            row.appendChild(el('span', { 'class': 'delta-pill', text: afterVal }));
          }
          changeList.appendChild(row);
        });
        changesWrap.appendChild(changeList);
        relSec.appendChild(changesWrap);
      }

      if (forensic.chain.length) {
        var chainWrap = el('div', { 'class': 'forensic-subsection' });
        chainWrap.appendChild(el('div', { 'class': 'field-hint', text: '代理切换链路' }));
        var chainList = el('div', { 'class': 'chain-list' });
        forensic.chain.slice().sort(function (a, b) {
          return (Number(a.attempt) || 0) - (Number(b.attempt) || 0);
        }).forEach(function (hop, idx, arr) {
          var ok = !!hop.ok;
          var attempt = (hop.attempt !== undefined && hop.attempt !== null) ? hop.attempt : (idx + 1);
          var proxyId = (hop.proxy_id !== undefined && hop.proxy_id !== null) ? hop.proxy_id : '—';
          var proxyText = (hop.proxy !== undefined && hop.proxy !== null && String(hop.proxy).trim() !== '') ? String(hop.proxy) : '';
          var statusText;
          if (ok) {
            statusText = '成功';
          } else {
            var code = hop.error_code ? String(hop.error_code) : '';
            statusText = code ? (ERROR_CODE_SHORT[code] || code) : (STAGE_LABELS[hop.stage] || '失败');
          }
          var elapsedText = (hop.elapsed_ms !== undefined && hop.elapsed_ms !== null) ? (hop.elapsed_ms + ' ms') : '';
          var hopEl = el('div', { 'class': 'chain-hop ' + (ok ? 'is-ok' : 'is-fail') },
            el('span', { 'class': 'chain-attempt', text: '第 ' + attempt + ' 跳' }),
            el('span', { 'class': 'chain-proxy', text: '代理 #' + proxyId + (proxyText ? ' · ' + proxyText : '') }),
            el('span', { text: (ok ? '✓ ' : '✕ ') + statusText + (elapsedText ? '（' + elapsedText + '）' : '') })
          );
          chainList.appendChild(hopEl);
          if (idx < arr.length - 1) {
            chainList.appendChild(el('div', { 'class': 'chain-arrow', 'aria-hidden': 'true', text: '→' }));
          }
        });
        chainWrap.appendChild(chainList);
        relSec.appendChild(chainWrap);
      }

      if (forensic.triggered_rules.length) {
        var rulesWrap = el('div', { 'class': 'forensic-subsection' });
        rulesWrap.appendChild(el('div', { 'class': 'field-hint', text: '触发规则' }));
        var ruleList = el('div', { 'class': 'rule-list' });
        forensic.triggered_rules.forEach(function (r) {
          var name = (r && r.name) ? String(r.name) : '未命名规则';
          var rid = (r && r.rule_id !== undefined && r.rule_id !== null) ? r.rule_id : '—';
          var kind = RULE_KIND_LABELS[r && r.kind] || (r && r.kind) || '';
          var minQty = (r && r.min_qty !== undefined && r.min_qty !== null) ? r.min_qty : '—';
          var triggerType = (r && r.trigger_type) ? String(r.trigger_type) : '';
          ruleList.appendChild(el('div', { 'class': 'rule-item' },
            el('strong', { text: name }),
            el('span', { 'class': 'mono', text: '#' + rid }),
            el('span', { text: '门槛 ≥ ' + minQty }),
            kind ? el('span', { 'class': 'badge badge-muted', text: kind }) : null,
            triggerType ? el('span', { 'class': 'badge badge-watched', text: triggerType }) : null
          ));
        });
        rulesWrap.appendChild(ruleList);
        relSec.appendChild(rulesWrap);
      }

      if (forensic.failures.length) {
        var failWrap = el('div', { 'class': 'forensic-subsection' });
        failWrap.appendChild(el('div', { 'class': 'field-hint', text: '失败项 / 未保存项' }));
        var failList = el('div', { 'class': 'failure-list' });
        forensic.failures.forEach(function (f) {
          var pid = (f && f.proxy_id !== undefined && f.proxy_id !== null) ? f.proxy_id : '—';
          var code = (f && f.error_code) ? String(f.error_code) : '';
          var codeText = code ? (ERROR_CODE_SHORT[code] || code) : '未完成';
          var stageText = (f && f.stage && STAGE_LABELS[f.stage]) ? STAGE_LABELS[f.stage] : ((f && f.stage) ? String(f.stage) : '');
          var httpText = (f && f.http_status !== null && f.http_status !== undefined) ? ('HTTP ' + f.http_status) : '';
          var msText = (f && f.elapsed_ms !== null && f.elapsed_ms !== undefined) ? (f.elapsed_ms + ' ms') : '';
          var saveText = (f && f.save_status) ? (SAVE_STATUS_LABELS[f.save_status] || String(f.save_status)) : '';
          failList.appendChild(el('div', { 'class': 'failure-item' },
            el('strong', { text: '代理 #' + pid }),
            stageText ? el('span', { text: stageText }) : null,
            el('span', { 'class': 'badge badge-danger', text: codeText }),
            httpText ? el('span', { 'class': 'mono', text: httpText }) : null,
            msText ? el('span', { 'class': 'mono', text: msText }) : null,
            saveText ? el('span', { 'class': 'badge badge-muted', text: saveText }) : null
          ));
        });
        failWrap.appendChild(failList);
        if (forensic.omitted_count > 0) {
          failWrap.appendChild(el('div', { 'class': 'omitted-note', text: '另有 ' + forensic.omitted_count + ' 项已省略。' }));
        }
        relSec.appendChild(failWrap);
      }
      card.appendChild(relSec);
    }

    /* ---- Section 4: raw JSON (lazy, collapsed by default) + copy fallback ---- */
    var rawWrap = el('details', { 'class': 'raw-json' });
    if (jsonOpen) rawWrap.open = true;
    var summary = el('summary', { text: '原始结构化 JSON（服务端已脱敏）' });
    var pre = el('pre');
    var code = el('code');
    pre.appendChild(code);
    rawWrap.appendChild(summary);
    rawWrap.appendChild(pre);
    function fillRaw() {
      if (code.textContent) return;
      code.textContent = formatLogJson(forensic.raw);
    }
    if (jsonOpen) fillRaw();
    rawWrap.addEventListener('toggle', function () {
      if (rawWrap.open) {
        state.logs.expandedJSON[id] = true;
        fillRaw();
      } else {
        delete state.logs.expandedJSON[id];
      }
    });
    card.appendChild(rawWrap);

    var fallbackWrap = el('div', { 'class': 'copy-fallback-wrap', hidden: true });
    card.appendChild(fallbackWrap);

    return card;
  }

  /* ---- Sanitized diagnostic copy ---- */

  function maskIp(value) {
    var s = String(value === null || value === undefined ? '' : value).trim();
    if (!s) return s;
    if (/^\d{1,3}(\.\d{1,3}){3}$/.test(s)) {
      var parts = s.split('.');
      return parts[0] + '.' + parts[1] + '.x.x';
    }
    if (s.indexOf(':') !== -1) {
      var segs = s.split(':').filter(function (x) { return x !== ''; });
      var head = segs.slice(0, 3).join(':');
      return (head || '::') + '::x';
    }
    return s;
  }

  function maskProxyAddress(value) {
    var s = String(value === null || value === undefined ? '' : value).trim();
    if (!s) return s;
    var m = /^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/(?:[^@\/\s]*@)?(\[[^\]]+\]|[^:\/\s]+)(?::(\d+))?/.exec(s);
    if (m) {
      return m[1].toLowerCase() + '://***' + (m[3] ? ':' + m[3] : '');
    }
    var m2 = /^(?:[^@\/\s]*@)?(\[[^\]]+\]|[^:\/\s]+)(?::(\d+))?/.exec(s);
    if (m2) return '***' + (m2[2] ? ':' + m2[2] : '');
    return '***';
  }

  function sanitizeText(value) {
    var s = String(value === null || value === undefined ? '' : value);
    if (!s) return s;
    /* IPv4 — mask last two octets */
    s = s.replace(/\b(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\b/g, '$1.$2.x.x');
    /* Proxy URLs — mask host and drop userinfo */
    s = s.replace(/((?:https?|socks5h?):\/\/)(?:[^@\s\/]+@)?(\[[^\]]+\]|[^:\/\s]+)(?::(\d+))?/gi, function (m0, scheme, host, port) {
      return scheme + '***' + (port ? ':' + port : '');
    });
    /* IPv6-like tokens (skip HH:MM:SS times) */
    s = s.replace(/\b(?:[0-9a-fA-F]{0,4}:){2,7}[0-9a-fA-F]{0,4}\b/g, function (tok) {
      if (/^\d{1,2}:\d{2}:\d{2}$/.test(tok)) return tok;
      if (tok.indexOf('::') === -1 && !/[a-fA-F]/.test(tok)) return tok;
      return maskIp(tok);
    });
    return s;
  }

  function sanitizeKeyValue(key, value) {
    if (value === null || value === undefined) return value;
    if (typeof value === 'boolean' || typeof value === 'number') return value;
    if (typeof value === 'string') {
      if (key === 'proxy') return maskProxyAddress(value);
      if (key === 'exit_ip' || key === 'remote_ip' || /_ip$/.test(key)) return maskIp(value);
      return sanitizeText(value);
    }
    if (Array.isArray(value)) {
      return value.map(function (v) {
        if (v && typeof v === 'object' && !Array.isArray(v)) return sanitizeObject(v, key);
        return sanitizeKeyValue(key, v);
      });
    }
    if (typeof value === 'object') return sanitizeObject(value, key);
    return value;
  }

  function sanitizeObject(obj, parentKey) {
    var out = {};
    if (!obj || typeof obj !== 'object') return out;
    Object.keys(obj).forEach(function (k) {
      if (k === '__proto__' || k === 'constructor' || k === 'prototype') return;
      out[k] = sanitizeKeyValue(k, obj[k]);
    });
    return out;
  }

  function buildSanitizedReport(log, forensic) {
    var ctx = {};
    Object.keys(forensic.context || {}).forEach(function (k) {
      if (k === '__proto__' || k === 'constructor' || k === 'prototype') return;
      ctx[k] = sanitizeKeyValue(k, forensic.context[k]);
    });
    var changes = forensic.changes.map(function (c) {
      return {
        field: sanitizeText(c.field === null || c.field === undefined ? '' : c.field),
        before: sanitizeKeyValue('', c.before),
        after: sanitizeKeyValue('', c.after)
      };
    });
    var chain = forensic.chain.map(function (h) {
      return {
        attempt: h.attempt,
        proxy_id: h.proxy_id,
        proxy: h.proxy === null || h.proxy === undefined ? h.proxy : maskProxyAddress(h.proxy),
        stage: h.stage,
        ok: !!h.ok,
        error_code: h.error_code || '',
        elapsed_ms: h.elapsed_ms
      };
    });
    var rules = forensic.triggered_rules.map(function (r) {
      return {
        rule_id: r.rule_id,
        name: sanitizeText(r.name || ''),
        kind: r.kind,
        min_qty: r.min_qty,
        trigger_type: r.trigger_type
      };
    });
    var failures = forensic.failures.map(function (f) {
      return {
        proxy_id: f.proxy_id,
        stage: f.stage,
        error_code: f.error_code,
        http_status: f.http_status,
        elapsed_ms: f.elapsed_ms,
        save_status: f.save_status
      };
    });
    var rawDetail = {};
    var allowedRaw = Object.keys(DETAIL_TOP_KEYS).concat(Object.keys(CONTEXT_LABELS), ['error', 'route', 'proxy', 'http_status', 'elapsed_ms', 'parsed_count', 'attempt', 'attempts', 'run_id', 'trigger', 'product_name', 'location', 'price_raw']);
    var seen = {};
    allowedRaw.forEach(function (k) {
      if (seen[k]) return;
      seen[k] = true;
      if (Object.prototype.hasOwnProperty.call(forensic.raw, k)) {
        rawDetail[k] = sanitizeKeyValue(k, forensic.raw[k]);
      }
    });

    return {
      time: log && log.created_at ? String(log.created_at) : '',
      id: log ? log.id : null,
      level: log ? String(log.level || '') : '',
      module: log ? String(log.module || '') : '',
      message: sanitizeText(log && log.message ? log.message : ''),
      event: forensic.event || '',
      stage: forensic.stage || '',
      error_code: forensic.error_code || '',
      cause: sanitizeText(forensic.cause || ''),
      hint: sanitizeText(forensic.hint || ''),
      summary_tags: forensic.summaryTags.map(sanitizeText),
      context: ctx,
      changes: changes,
      chain: chain,
      triggered_rules: rules,
      failures: failures,
      omitted_count: forensic.omitted_count || 0,
      detail: rawDetail
    };
  }

  function showCopyFallback(card, text) {
    if (!card) return;
    var wrap = card.querySelector('.copy-fallback-wrap');
    if (!wrap) {
      wrap = el('div', { 'class': 'copy-fallback-wrap' });
      card.appendChild(wrap);
    }
    wrap.hidden = false;
    wrap.replaceChildren();
    wrap.appendChild(el('div', { 'class': 'copy-fallback-hint', text: '剪贴板不可用或权限被拒绝，请手动复制以下脱敏排查信息（选中后按 Ctrl+C / ⌘C）：' }));
    var ta = el('textarea', {
      'class': 'copy-fallback-textarea',
      readonly: true,
      rows: '8',
      'aria-label': '脱敏排查信息（可手动复制）'
    });
    ta.value = text;
    wrap.appendChild(ta);
    try {
      ta.focus();
      ta.select();
    } catch (e) { /* ignore */ }
  }

  function handleCopyLog(log, forensic, id, btn, card) {
    if (btn.disabled) return;
    var report = buildSanitizedReport(log, forensic);
    var text = JSON.stringify(report, null, 2);
    btn.disabled = true;
    copyText(text).then(function (ok) {
      btn.disabled = false;
      if (ok) {
        btn.classList.add('is-copied');
        btn.replaceChildren();
        var ic = svgIcon('check');
        if (ic) btn.appendChild(ic);
        btn.appendChild(el('span', { 'class': 'copy-btn-label', text: '已复制' }));
        setTimeout(function () {
          if (!btn.isConnected) return;
          btn.classList.remove('is-copied');
          btn.replaceChildren();
          var ic2 = svgIcon('copy');
          if (ic2) btn.appendChild(ic2);
          btn.appendChild(el('span', { 'class': 'copy-btn-label', text: '复制排查信息' }));
        }, 1800);
      } else {
        showCopyFallback(card, text);
        toast('剪贴板不可用，已展示可手动复制的脱敏内容', 'warning');
      }
    });
  }

  function renderLogs() {
    if (!dom.logList) return;
    var lg = state.logs;
    dom.logList.replaceChildren();
    updateLogsSummary();
    updateLogsCappedNote();
    renderLogsPager();
    updateLogsNewBar();
    renderCorrBar();

    if (lg.loading && !lg.items.length) {
      var sk = el('div', { 'class': 'logs-empty' });
      for (var s = 0; s < 4; s++) {
        var row = el('div', { 'class': 'skeleton-line shimmer' });
        row.style.width = (s % 2 === 0 ? '86%' : '68%');
        sk.appendChild(row);
      }
      sk.appendChild(el('div', { 'class': 'detail-loading', text: '正在加载系统日志…' }));
      dom.logList.appendChild(sk);
      return;
    }
    if (lg.error && !lg.items.length) {
      dom.logList.appendChild(el('div', { 'class': 'logs-empty' },
        el('div', { 'class': 'detail-error' },
          '加载日志失败：' + lg.error + ' ',
          el('button', { type: 'button', 'class': 'btn btn-secondary btn-sm', text: '重试', onclick: function () { loadLogs({ clear: true }); } })
        )
      ));
      return;
    }
    if (!lg.items.length) {
      dom.logList.appendChild(el('div', { 'class': 'logs-empty' },
        el('div', { 'class': 'empty-icon', 'aria-hidden': 'true' }, svgIcon('terminal')),
        el('div', { 'class': 'empty-title', text: '暂无匹配的系统日志' }),
        el('div', { 'class': 'empty-text', text: '调整模块、级别或关键词筛选后重试；新的采集、代理与发信事件会自动记录在这里。' })
      ));
      return;
    }
    if (lg.error) {
      dom.logList.appendChild(el('div', { 'class': 'detail-error', text: '刷新日志失败：' + lg.error + '（当前显示上次结果）' }));
    }
    lg.items.forEach(function (log) {
      dom.logList.appendChild(buildLogItem(log));
    });
  }

  function renderLogLevelPills() {
    if (!dom.logLevelPills) return;
    dom.logLevelPills.replaceChildren();
    LOG_LEVELS.forEach(function (lv) {
      var active = state.logs.level === lv.value;
      dom.logLevelPills.appendChild(el('button', {
        type: 'button',
        'class': 'seg-btn' + (lv.cls ? ' ' + lv.cls : '') + (active ? ' is-active' : ''),
        'aria-pressed': active ? 'true' : 'false',
        dataset: { level: lv.value },
        text: lv.label,
        onclick: function () {
          if (state.logs.level === lv.value) return;
          state.logs.level = lv.value;
          renderLogLevelPills();
          if (state.view === 'logs') loadLogsReset();
        }
      }));
    });
  }

  function maybeAutoRefreshLogs() {
    var lg = state.logs;
    if (state.view !== 'logs') return;
    if (!lg.autoRefresh) return;
    if (document.visibilityState !== 'visible') return;
    if (state.pagers.logs.page !== 1) return;
    if (lg.loading || lg.silentLoading) return;
    if (!lg.loadedOnce) return;
    if (lg.pending) return;
    if (Date.now() - lg.lastHeadAt < LOG_AUTOREFRESH_MS) return;
    loadLogs({ silent: true });
  }

  /* ------------------------------------------------------------------------
   * View routing & settings sub-navigation
   * ---------------------------------------------------------------------- */

  function parseHash() {
    var raw = (window.location.hash || '').replace(/^#\/?/, '');
    var parts = raw.split('/').filter(function (x) { return x !== ''; });
    var view = parts[0] || 'products';
    if (VIEWS.indexOf(view) === -1) view = 'products';
    var settingsTab = null;
    if (view === 'settings' && parts[1]) {
      settingsTab = SETTINGS_TABS.indexOf(parts[1]) !== -1 ? parts[1] : 'general';
    }
    return { view: view, settingsTab: settingsTab };
  }

  function targetHashFor(view) {
    var h = '#/' + view;
    if (view === 'settings') h += '/' + state.settingsTab;
    return h;
  }

  function updateHash(view) {
    var target = targetHashFor(view);
    if (window.location.hash === target) return;
    try {
      window.history.replaceState(null, '', window.location.pathname + window.location.search + target);
    } catch (e) { /* ignore */ }
  }

  function setSettingsTab(tab, opts) {
    if (SETTINGS_TABS.indexOf(tab) === -1) tab = 'general';
    state.settingsTab = tab;
    $all('.settings-nav-btn').forEach(function (btn) {
      var active = btn.getAttribute('data-settings-tab') === tab;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    });
    $all('[data-settings-panel]').forEach(function (panel) {
      panel.hidden = panel.getAttribute('data-settings-panel') !== tab;
    });
    if (state.view === 'settings') updateHash('settings');
    if (opts && opts.deferLoad) return;
    if (tab === 'general') {
      if (!state.general.loadRequested) loadGeneralSettings();
      if (!state.general.dirty) {
        fillGeneralForm(state.general.settings);
      } else {
        updateGeneralCounters();
        updateGeneralPreview();
        updateGeneralStatus();
      }
      renderGeneralLoadError();
    } else if (tab === 'collect') {
      if (!state.sourceFormDirty) renderSourceSettings();
    } else if (tab === 'proxy') {
      loadProxies(false);
      renderProxies();
    } else if (tab === 'smtp') {
      loadSmtpSettings(false);
      loadEmailTemplates(false);
    }
    if (opts && opts.scroll) {
      var panel = $id('settings-' + tab);
      if (panel && typeof panel.scrollIntoView === 'function') {
        setTimeout(function () {
          try { panel.scrollIntoView({ behavior: 'smooth', block: 'start' }); } catch (e) { /* ignore */ }
        }, 60);
      }
    }
  }

  function setView(view, opts) {
    if (VIEWS.indexOf(view) === -1) view = 'products';
    var o = opts || {};
    if (o.focusSmtp) state.settingsTab = 'smtp';
    if (o.tab && SETTINGS_TABS.indexOf(o.tab) !== -1) state.settingsTab = o.tab;
    state.view = view;

    $all('.tab-btn').forEach(function (btn) {
      var active = btn.getAttribute('data-view') === view;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    });
    dom.viewProducts.hidden = view !== 'products';
    dom.viewHistory.hidden = view !== 'history';
    dom.viewLogs.hidden = view !== 'logs';
    dom.viewSettings.hidden = view !== 'settings';

    updateBatchBar();
    updateHash(view);

    if (o.deferLoad) {
      if (view === 'history') setHistorySubtab(state.historySubtab, { skipLoad: true });
      else if (view === 'settings') setSettingsTab(state.settingsTab, { deferLoad: true });
      return;
    }

    if (view === 'history') {
      setHistorySubtab(state.historySubtab);
    } else if (view === 'logs') {
      if (o.logsReload || !state.logs.loadedOnce) {
        state.pagers.logs.page = 1;
        loadLogs({ clear: true });
      } else if (state.pagers.logs.page === 1) {
        if (!state.logs.loading) {
          loadLogs({});
        } else {
          renderLogs();
        }
      } else {
        renderLogs();
      }
    } else if (view === 'settings') {
      setSettingsTab(state.settingsTab, { scroll: !!o.focusSmtp });
    }
  }

  function navigate(view, opts) {
    var target = '#/' + view;
    if (window.location.hash === target || (parseHash().view === view && window.location.hash.indexOf(target) === 0)) {
      setView(view, opts);
    } else {
      state.pendingViewOpts = opts || null;
      window.location.hash = target;
    }
  }

  /* ------------------------------------------------------------------------
   * Static controls wiring
   * ---------------------------------------------------------------------- */

  function wireTablistKeyboard(container) {
    if (!container) return;
    container.addEventListener('keydown', function (ev) {
      if (ev.key !== 'ArrowRight' && ev.key !== 'ArrowLeft' && ev.key !== 'Home' && ev.key !== 'End') return;
      var items = $all('button:not([disabled])', container);
      if (!items.length) return;
      var idx = items.indexOf(document.activeElement);
      if (idx === -1) return;
      var next = idx;
      if (ev.key === 'ArrowRight') next = (idx + 1) % items.length;
      else if (ev.key === 'ArrowLeft') next = (idx - 1 + items.length) % items.length;
      else if (ev.key === 'Home') next = 0;
      else next = items.length - 1;
      ev.preventDefault();
      items[next].focus();
      items[next].click();
    });
  }

  function updateLogsAutoDot() {
    if (!dom.logsAutoDot) return;
    dom.logsAutoDot.classList.toggle('is-off', !state.logs.autoRefresh);
  }

  function buildStaticControls() {
    dom.filterSort.replaceChildren();
    SORT_OPTIONS.forEach(function (o) {
      dom.filterSort.appendChild(el('option', { value: o.value, text: o.label }));
    });

    dom.eventKind.replaceChildren();
    dom.eventKind.appendChild(el('option', { value: '', text: '全部变动类型' }));
    Object.keys(EVENT_KIND_LABELS).forEach(function (k) {
      dom.eventKind.appendChild(el('option', { value: k, text: EVENT_KIND_LABELS[k] }));
    });

    dom.notifStatus.replaceChildren();
    dom.notifStatus.appendChild(el('option', { value: '', text: '全部状态' }));
    Object.keys(NOTIF_STATUS_LABELS).forEach(function (k) {
      dom.notifStatus.appendChild(el('option', { value: k, text: NOTIF_STATUS_LABELS[k] }));
    });

    dom.logModule.replaceChildren();
    dom.logModule.appendChild(el('option', { value: '', text: '全部模块' }));
    LOG_MODULES.forEach(function (m) {
      dom.logModule.appendChild(el('option', { value: m, text: m }));
    });
    renderLogLevelPills();

    /* Product filters */
    var searchTimer = null;
    dom.filterQ.addEventListener('input', function () {
      if (dom.btnClearQ) dom.btnClearQ.hidden = !dom.filterQ.value;
      if (searchTimer) clearTimeout(searchTimer);
      var val = dom.filterQ.value;
      searchTimer = setTimeout(function () {
        searchTimer = null;
        setFilter({ q: val });
      }, 140);
    });
    dom.filterQ.addEventListener('search', function () {
      if (dom.filterQ.value === '' && state.filters.q !== '') setFilter({ q: '' });
    });
    dom.btnClearQ.addEventListener('click', function () {
      dom.filterQ.value = '';
      dom.btnClearQ.hidden = true;
      setFilter({ q: '' });
      dom.filterQ.focus();
    });
    dom.filterLoc.addEventListener('change', function () { setFilter({ location: dom.filterLoc.value }); });
    dom.filterCycle.addEventListener('change', function () { setFilter({ cycle: dom.filterCycle.value }); });
    dom.filterSort.addEventListener('change', function () { setFilter({ sort: dom.filterSort.value }); });
    dom.btnWatchedToggle.addEventListener('click', function () {
      setFilter({ watched: !state.filters.watched });
    });
    dom.btnClearFilters.addEventListener('click', resetFilters);
    dom.btnRefresh.addEventListener('click', manualRefresh);
    dom.btnResume.addEventListener('click', resumeSource);

    /* Navigation */
    $all('.tab-btn').forEach(function (btn) {
      btn.addEventListener('click', function () {
        navigate(btn.getAttribute('data-view'));
      });
    });
    $all('.subtab-btn').forEach(function (btn) {
      btn.addEventListener('click', function () {
        setHistorySubtab(btn.getAttribute('data-subtab'));
      });
    });
    dom.btnHistoryReload.addEventListener('click', function () {
      if (state.historySubtab === 'events') loadEvents({ manual: true });
      else loadNotifications({ manual: true });
    });
    dom.eventKind.addEventListener('change', function () {
      state.events.kind = dom.eventKind.value;
      resetEventsAndLoad();
    });
    if (dom.eventLocation) {
      dom.eventLocation.addEventListener('change', function () {
        state.events.location = dom.eventLocation.value;
        resetEventsAndLoad();
      });
    }
    if (dom.eventQ) {
      dom.eventQ.addEventListener('compositionstart', function () { eventComposing = true; });
      dom.eventQ.addEventListener('compositionend', function () {
        eventComposing = false;
        scheduleEventSearch();
      });
      dom.eventQ.addEventListener('input', function () {
        if (dom.btnClearEventQ) dom.btnClearEventQ.hidden = !dom.eventQ.value;
        if (state.events.locked) {
          state.events.locked = null;
          updateEventLockedBadge();
        }
        if (eventComposing) return;
        scheduleEventSearch();
      });
      dom.eventQ.addEventListener('keydown', function (ev) {
        if (ev.key === 'Enter') {
          ev.preventDefault();
          cancelEventSearchTimer();
          eventComposing = false;
          applyEventSearch();
        }
      });
      dom.eventQ.addEventListener('search', function () {
        if (dom.eventQ.value === '' && (state.events.q !== '' || state.events.locked)) {
          cancelEventSearchTimer();
          applyEventSearch();
        }
      });
    }
    if (dom.btnClearEventQ) {
      dom.btnClearEventQ.addEventListener('click', function () {
        cancelEventSearchTimer();
        state.events.locked = null;
        state.events.q = '';
        if (dom.eventQ) dom.eventQ.value = '';
        dom.btnClearEventQ.hidden = true;
        updateEventLockedBadge();
        resetEventsAndLoad();
        if (dom.eventQ) dom.eventQ.focus();
      });
    }
    if (dom.btnEventsClear) dom.btnEventsClear.addEventListener('click', clearEventFilters);
    if (dom.btnUnlockEventProduct) dom.btnUnlockEventProduct.addEventListener('click', handleUnlockEventBadge);
    if (dom.btnEventsNew) dom.btnEventsNew.addEventListener('click', applyEventsPending);
    if (dom.btnNotifNew) dom.btnNotifNew.addEventListener('click', applyNotificationsPending);
    dom.notifStatus.addEventListener('change', function () {
      state.notifications.status = dom.notifStatus.value;
      state.pagers.notifications.page = 1;
      loadNotifications({ clear: true });
    });

    /* Product view toggle */
    if (dom.productViewToggle) {
      $all('button[data-product-view]', dom.productViewToggle).forEach(function (btn) {
        btn.addEventListener('click', function () {
          setProductView(btn.getAttribute('data-product-view'));
        });
      });
    }

    /* General settings form */
    if (dom.generalForm) {
      dom.generalForm.addEventListener('submit', submitGeneralForm);
      if (dom.generalSiteName) {
        dom.generalSiteName.addEventListener('input', function () {
          updateGeneralCounters();
          updateGeneralPreview();
          clearFieldError(dom.generalSiteNameError);
          dom.generalSiteName.classList.remove('is-invalid');
          markGeneralDirty();
        });
      }
      if (dom.generalSiteTag) {
        dom.generalSiteTag.addEventListener('input', function () {
          updateGeneralCounters();
          updateGeneralPreview();
          clearFieldError(dom.generalSiteTagError);
          dom.generalSiteTag.classList.remove('is-invalid');
          markGeneralDirty();
        });
      }
      if (dom.generalRepoUrl) {
        dom.generalRepoUrl.addEventListener('input', function () {
          clearFieldError(dom.generalRepoUrlError);
          dom.generalRepoUrl.classList.remove('is-invalid');
          markGeneralDirty();
        });
      }
      if (dom.generalDefaultPageSize) {
        dom.generalDefaultPageSize.addEventListener('change', markGeneralDirty);
      }
      if (dom.generalDefaultProductView) {
        dom.generalDefaultProductView.addEventListener('change', markGeneralDirty);
      }
      if (dom.generalIconModePreset) {
        dom.generalIconModePreset.addEventListener('click', function () { setGeneralIconMode('preset'); });
      }
      if (dom.generalIconModeUpload) {
        dom.generalIconModeUpload.addEventListener('click', function () { setGeneralIconMode('upload'); });
      }
      if (dom.generalIconChoose) {
        dom.generalIconChoose.addEventListener('click', function () {
          if (dom.generalIconFile) dom.generalIconFile.click();
        });
      }
      if (dom.generalIconReplace) {
        dom.generalIconReplace.addEventListener('click', function () {
          if (dom.generalIconFile) dom.generalIconFile.click();
        });
      }
      if (dom.generalIconRemove) {
        dom.generalIconRemove.addEventListener('click', removeGeneralUpload);
      }
      if (dom.generalIconFile) {
        dom.generalIconFile.addEventListener('change', function () {
          var files = dom.generalIconFile.files;
          if (files && files.length) handleGeneralIconFile(files[0]);
          try { dom.generalIconFile.value = ''; } catch (e) { /* ignore */ }
        });
      }
    }

    $all('.settings-nav-btn').forEach(function (btn) {
      btn.addEventListener('click', function () {
        setSettingsTab(btn.getAttribute('data-settings-tab'));
      });
    });

    dom.btnProxyAdd.addEventListener('click', function (ev) {
      openProxyModal(null, ev.currentTarget);
    });
    if (dom.btnProxyTestAll) {
      dom.btnProxyTestAll.addEventListener('click', batchTestAll);
    }

    /* Logs toolbar */
    var logSearchTimer = null;
    var composing = false;
    function applyLogSearch() {
      if (dom.btnClearLogQ) dom.btnClearLogQ.hidden = !dom.logQ.value;
      var val = dom.logQ.value;
      if (val !== state.logs.q) {
        if (state.logs.corr && val !== state.logs.corr.value) clearCorrelationState(false);
        state.logs.q = val;
        renderCorrBar();
        if (state.view === 'logs') loadLogsReset();
      }
    }
    function scheduleLogSearch() {
      if (logSearchTimer) clearTimeout(logSearchTimer);
      logSearchTimer = setTimeout(function () {
        logSearchTimer = null;
        if (composing) return;
        applyLogSearch();
      }, 300);
    }
    dom.logQ.addEventListener('compositionstart', function () { composing = true; });
    dom.logQ.addEventListener('compositionend', function () { composing = false; scheduleLogSearch(); });
    dom.logQ.addEventListener('input', function () {
      if (dom.btnClearLogQ) dom.btnClearLogQ.hidden = !dom.logQ.value;
      if (composing) return;
      scheduleLogSearch();
    });
    dom.logQ.addEventListener('keydown', function (ev) {
      if (ev.key === 'Enter') {
        ev.preventDefault();
        if (logSearchTimer) {
          clearTimeout(logSearchTimer);
          logSearchTimer = null;
        }
        composing = false;
        applyLogSearch();
      }
    });
    dom.logQ.addEventListener('search', function () {
      if (dom.logQ.value === '' && state.logs.q !== '') {
        if (logSearchTimer) {
          clearTimeout(logSearchTimer);
          logSearchTimer = null;
        }
        applyLogSearch();
      }
    });
    dom.btnClearLogQ.addEventListener('click', function () {
      if (logSearchTimer) {
        clearTimeout(logSearchTimer);
        logSearchTimer = null;
      }
      dom.logQ.value = '';
      dom.btnClearLogQ.hidden = true;
      if (state.logs.corr) clearCorrelationState(false);
      state.logs.q = '';
      renderCorrBar();
      if (state.view === 'logs') loadLogsReset();
      dom.logQ.focus();
    });
    dom.logModule.addEventListener('change', function () {
      state.logs.module = dom.logModule.value;
      if (state.view === 'logs') loadLogsReset();
    });
    dom.logsAutoRefresh.checked = !!state.logs.autoRefresh;
    updateLogsAutoDot();
    dom.logsAutoRefresh.addEventListener('change', function () {
      state.logs.autoRefresh = !!dom.logsAutoRefresh.checked;
      updateLogsAutoDot();
      updateLogsSummary();
      if (state.logs.autoRefresh && state.view === 'logs' && state.pagers.logs.page === 1) {
        if (!state.logs.loadedOnce) {
          loadLogsReset();
        } else {
          state.logs.lastHeadAt = 0;
          loadLogs({ silent: true });
        }
      }
    });
    if (dom.btnLogsMarkRead) {
      dom.btnLogsMarkRead.addEventListener('click', markAllLogsRead);
    }
    dom.btnLogsRefresh.addEventListener('click', function () {
      if (state.view !== 'logs') return;
      if (!state.logs.loadedOnce) {
        state.pagers.logs.page = 1;
        loadLogs({ clear: true });
      } else {
        loadLogs({ manual: true });
      }
    });
    if (dom.btnLogsNew) {
      dom.btnLogsNew.addEventListener('click', flushPendingLogs);
    }

    /* Modal & keyboard */
    dom.modalRoot.addEventListener('click', function (ev) {
      if (ev.target === dom.modalRoot) closeModal();
    });
    document.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape') {
        if (closeTopConfirm()) {
          ev.preventDefault();
          return;
        }
        if (state.modal.open) {
          ev.preventDefault();
          closeModal();
        }
        return;
      }
      if (ev.key === 'Tab' && state.modal.open && !state.confirm.open) {
        var dialog = dom.modalRoot.querySelector('.modal-dialog');
        if (!dialog) return;
        var focusables = $all('a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])', dialog).filter(function (n) {
          return n.offsetParent !== null || n === document.activeElement;
        });
        if (!focusables.length) return;
        var first = focusables[0];
        var last = focusables[focusables.length - 1];
        var active = document.activeElement;
        if (!dialog.contains(active)) {
          ev.preventDefault();
          first.focus();
        } else if (ev.shiftKey && active === first) {
          ev.preventDefault();
          last.focus();
        } else if (!ev.shiftKey && active === last) {
          ev.preventDefault();
          first.focus();
        }
      }
    });

    /* Arrow-key navigation for tablists / segmented controls */
    wireTablistKeyboard(document.querySelector('.nav-pills'));
    wireTablistKeyboard($id('history-subtabs'));
    wireTablistKeyboard(document.querySelector('.settings-nav'));
    wireTablistKeyboard(dom.logLevelPills);
    wireTablistKeyboard(dom.statusPills);
  }

  function init() {
    cacheDom();
    mountIcons();
    mountDataCentersMetaLink();
    buildGeneralPresets();
    buildStaticControls();
    if (dom.batchBar && typeof ResizeObserver !== 'undefined') {
      var barObserver = new ResizeObserver(function () { updateBatchBarSpacer(); });
      barObserver.observe(dom.batchBar);
    }
    window.addEventListener('resize', updateBatchBarSpacer);
    readFiltersFromUrl();
    syncFilterSelectValues();
    renderStatusPills();
    applyGeneralSettings(state.general.settings, { initial: true });
    renderFooterVersion();
    fillGeneralForm(state.general.settings);
    syncEventFilterControls();
    updateGeneralStatus();

    var parsed = parseHash();
    setView(parsed.view, { tab: parsed.settingsTab || undefined, deferLoad: true });
    renderHeader();
    renderBanners();
    renderKpis();
    renderToolbarState();
    renderProducts();
    updateSyncNote();
    updateCountdown();
    updateLogsAutoDot();

    window.addEventListener('hashchange', function () {
      var next = parseHash();
      var pending = state.pendingViewOpts;
      state.pendingViewOpts = null;
      var opts = { tab: next.settingsTab || undefined };
      if (pending) {
        if (pending.focusSmtp) opts.focusSmtp = true;
        if (pending.tab) opts.tab = pending.tab;
        if (pending.logsReload) opts.logsReload = true;
      }
      if (next.view === 'settings' && next.settingsTab) opts.tab = next.settingsTab;
      setView(next.view, opts);
    });

    window.addEventListener('popstate', function () {
      var parsedNow = parseHash();
      if (parsedNow.view !== state.view) {
        setView(parsedNow.view, { tab: parsedNow.settingsTab || undefined });
      }
      readFiltersFromUrl();
      syncFilterSelectValues();
      renderKpis();
      renderStatusPills();
      renderToolbarState();
      renderProducts();
    });

    window.addEventListener('storage', function (ev) {
      if (ev.key !== LOGS_SEEN_ERROR_KEY) return;
      var next = parseNonNegSafeInt(ev.newValue);
      if (next !== null && next > state.logsSeenErrorId) {
        state.logsSeenErrorId = next;
        updateNavDots();
      }
    });

    document.addEventListener('visibilitychange', function () {
      if (document.visibilityState === 'visible') {
        tick();
        fetchProducts();
        startPolling();
        if (state.view === 'logs' && state.logs.autoRefresh) maybeAutoRefreshLogs();
      } else {
        stopPolling();
      }
    });

    /* General settings must resolve before the first paginated list requests. */
    loadGeneralSettings().then(function () {
      state.appStarted = true;
      var current = parseHash();
      setView(current.view, { tab: current.settingsTab || undefined });
      fetchProducts();
      startPolling();
      setInterval(tick, 1000);
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
