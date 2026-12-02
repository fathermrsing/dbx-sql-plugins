# SQL Server 死锁分析器 · DBX 插件 0.1.7

## 0.1.7：在会话圆旁常驻显示锁模式

持有和等待标签贴在各自连线靠近左侧会话的一端，不再集中在曲线交叉处。同一会话有多条关系时，等待排在上方，持有排在下方。点选节点只淡化无关连线与节点，全部标签保持清晰，导出的 SVG 也包含这些标签。

## 0.1.6：修复已查到对象却显示未解析

DBX 以 JSON 数字返回的较大 `object_id` 曾被插件按浮点数读取，转回字符串时变为科学计数法，导致正确的目录行被拒收。新版保留 JSON 整数的原始十进制表示；HoBT ID 仍用字符串传输。真正未命中与目录返回了不完整/无效字段，现在显示不同原因。升级后重新读取或补查，不需要重编译 DBX。

## 0.1.5：为导入的 XML 补查锁资源名称

1. 用「导入文件」或「粘贴 XML」打开死锁图。SQL Server 2008/R2 导出的 XML 缺少 `<deadlock>` 或 `</victim-list>` 时，请启用「旧版 XML 兼容修补」。修补只生成兼容图和兼容 XDL，不覆盖原文。
2. 如果 XML 的 `objectname` 和 `indexname` 为空，选中该图并选择**生成这份 XML 的原 SQL Server 实例**，点击 **从原实例补查名称**，核对连接后确认。
3. 插件只读查询当前目录，用数据库 ID 匹配库名，用 HoBT ID 匹配表、索引、分区。结果显示在图、会话等待列和详情里，原 XML/XDL 不写回名称。切换连接或地址会清除补查名称，但保留导入图及证据。

导入和粘贴仍默认离线。手动补查不查询 `system_health`、不读取业务数据、不发送 XML 或执行栈；仅依赖目标库访问和元数据可见权限。XML 的客户端主机名不是服务器身份证明；如果选错实例，内部 ID 可能碰巧指向其他对象。索引已重建或权限不足时，可能只匹配到库名或完全未命中。手动补查当前图支持最多 256 个总节点和 4096 条等待关系。

## 0.1.4：支持内网 DBX MCP 地址

- 默认仍是 `http://127.0.0.1:5225/mcp`。如果 DBX 只监听内网网卡，填写 DBX 设置中显示的完整地址（例如 `http://10.42.0.25:5225/mcp`；端口、路径以实际配置为准）。
- 用可信内网 HTTP 时，勾选 **允许此地址使用内网 HTTP** 后再读取。HTTP 不加密 Token 或死锁数据；换地址或重新打开工作台要再次确认。支持受信证书与目标 IP 匹配的 HTTPS，不跳过证书校验。仅接受回环或 RFC1918 内网 IPv4，不使用代理、不跟随重定向。
- 换地址后首次使用需填写该 MCP 服务的 Token，可选择记住。已保存 Token 按完整地址隔离；内网地址不会使用 `DBX_DEADLOCK_MCP_TOKEN` 环境变量作为后备。
- 如果报 HTTP 403，核对 DBX MCP 的允许主机（Allowed Hosts，按配置填写精确的主机/IP及可选端口）及当前连接授权；401 核对 Token；连接被拒绝时核对 MCP 服务是否已启动、监听 IP、端口以及网络可达性。若只在这台机器使用，DBX 继续绑定回环地址即可，无需开放局域网监听。

## 0.1.3：在死锁图中显示可读的锁资源名称

- 左侧 **在线读取时解析库、表和索引名称（只读）** 默认开启。在选中的 DBX 连接上，按锁的数据库 ID 查询 `sys.databases`，再对目标库按 HoBT ID 查询 `sys.partitions`，关联 `sys.objects`、`sys.schemas` 及 `sys.indexes`（索引用 `object_id + index_id` 关联）。同时支持有明确对象 ID 的对象锁；仅有页号或行槽时只显示可确认的库名，不猜表。
- 例如 `KEY: 7:<HoBT ID> (<键哈希>)`，图节点和会话等待列优先显示 **库名 / schema.表名 / 索引 / 分区**。堆显示“堆（无索引）”。点开节点可同时查看当前目录和原始 XML 属性；不会根据键哈希反查业务数据行。
- 目录反映的是**本次读取时的名称**，不保证与死锁发生时相同。权限不足、索引重建/删除、标识未命中或查询上下文核验失败时，保留图、XML 名称（如有）和原始 ID。
- 该开关只对“读取死锁记录”生效；离线导入、粘贴和原始 XML 模式不会自动查目录。每次最多查询 16 个库和 256 个标识，按库及 DBX 行数限制分批，目录查询总计最多 20 秒；不自动加权限，不读取业务表。

## 0.1.2：大结果分块与文本粘贴（本版保留）

- 修复大缓冲区、原文证据和解析结果一起返回时触发单次6 MiB限制的问题。小结果仍直接返回；大结果只先返回摘要，选择记录时完整加载该图，展开或导出证据时才完整加载原文。不是截断 XML，也不要求先把记录数改小。
- 每个数据块64 KiB，经base64传输，校验快照/对象ID、连续偏移和总字节数；支持 Web Crypto 的宿主还核对传输SHA-256。原文自身仍显示 UTF-8 SHA-256。缺块、过期或校验失败不显示部分结果。
- 左侧新增 **粘贴 XML**：粘贴后点“解析粘贴内容”；可在窗口内选择旧版兼容。解析失败保留输入并在窗口中显示错误。不自动读取剪贴板，不将文本保存到偏好设置。
- 文件和粘贴共用相同后端解析器。大文本先分块上传，再验证完整长度/可用的客户端SHA-256/UTF-8后解析；每次仍最多8 MiB解码文本。文件本身最多16 MiB，以兼容UTF-16；不绕过解析器大小、深度或节点保护。
- 分块模式搜索当前内存快照中的完整SQL与属性，不只搜索摘要，也不重新访问数据库。列表摘要只包含有限进程/资源预览，数量字段代表实际数量；选中后会完整加载详情。
- 内存快照保留30分钟，插件快照合计最多64 MiB、最多8份；上传最多2份，每份5分钟过期。可点 **清除结果** 释放当前结果；更改连接或重新读取也会释放旧快照。未保存证据请及时导出，快照不写盘。
- 上游 MCP 的16 MiB响应保护、XML解析上限和内存额度仍独立生效，不承诺无限大小或恢复已丢失的采集历史。数据过大/快照过期会明确报错，不静默删除原文。

## 0.1.1 兼容修复（本版保留）

遇到 `element <victim-list> closed by </deadlock>`：升级本版后，勾选左侧 **兼容 SQL Server 2008/R2 异常 XML**，再点击读取。此选项默认关闭，对数据库读取与本地导入均生效。

- 只在严格解析失败后识别 KB978629 的有限模式：缺失 deadlock 开始标签、process-list 前缺失 victim-list 结束标签，以及紧邻 process-list 的错误结束标签。不全局替换 SQL、CDATA 或属性内容。
- 修补后必须再次通过严格 XML 校验，并具备完整 victim/process/resource 结构。其他截断、实体错误、未知标签不配对仍拒绝处理。
- 图形、记录及 SVG 明确标注“兼容修补视图”；导出的修补副本名含 `.compat`，不冒充原始证据。下方可分别导出原始 XML 捕获文本及 JSON 修补记录（位置、前后文本、原因、原文 SHA-256）。
- 即使解析失败，也可点 **读取原始 XML（不解析）**，然后导出捕获文本。该模式不生成图形、不推断死锁数量；不要把空图当作零死锁。
- 原文保存在内存，不覆盖服务器数据或用户原始文件。这里的“原始”指从 MCP 获取、或 XML value 实体解码后的 Unicode 捕获文本；导出及 SHA-256 按 UTF-8 编码计算，修补位置为其 UTF-8 字节偏移，不代表原 UTF-16 文件的字节偏移。原始文件 BOM/编码等取证信息请保留原文件另行核验。
- 原文与修补副本通过本版分块传输，仍受明确的解析／内存上限约束，超限会拒绝而不是截断证据。更改选择或关闭工作台前，请主动保存需要留存的证据。

同插件 ID 升级，无需重编译 DBX，也不改变原 MCP 授权及钥匙串账户。保留了0.1.0与0.1.1的原包和源码归档。未连接用户的真实数据库；已通过同类合成错误回归，仍需用实际捕获 XML 验证。

独立插件 ID：`io.github.fathermrsing.sql-deadlock`。与 SQL Server Agent Manager 可并存，不修改原插件，不需要重新编译官方 DBX。

## 能做什么

- 复用 DBX 现有 SQL Server 连接，通过显式授权的 DBX MCP 只读查询。
- 读取运行中 `system_health` 的 ring_buffer；SQL Server 2012+ 可手动选择当前 XEL 文件，不扫描全部滚动文件。
- 导入本地 UTF-8 / UTF-16 `.xdl` / XML：deadlock、deadlock-list、XE event、ring_buffer，兼容旧版转义 XML 文本和 victim 属性；导入本身不联系数据库。
- 图中区分执行线程、锁资源、持有/等待箭头和死锁牺牲者；同一 SPID 的不同 ECID 不合并，支持多牺牲者和多持有者/等待者。
- 点击查看 SQL 执行栈、输入批次、登录/主机、隔离级别、事务及锁属性；支持搜索、缩放/拖动画布及 XDL/SVG 导出。
- 可选记住 MCP Token，使用本插件独立的 macOS 钥匙串条目，可清除；不读取 Agent 插件的保存令牌，不明文保存。

**只读边界：没有 KILL、创建/启动/修改采集会话、DBCC 跟踪标志、服务器配置或任意 SQL 执行接口。没有自动轮询。** 死锁图是历史快照，不等于当前正在阻塞。

## 安装与使用（macOS Apple Silicon）

1. 使用 `dist/io.github.fathermrsing.sql-deadlock-0.1.7-darwin-arm64.unsigned.dbxp`。这是未签名开发预览包，按 DBX 插件中心的开发模式安装流程安装；尚未发布到官方插件库。
2. 打开「SQL Server 死锁分析」，或者在 SQL Server 连接菜单选择「死锁分析」。
3. DBX 设置 → MCP：启用 MCP HTTP 服务，确认地址/Bearer Token，并授权 `dbx_execute_batch` 及相应连接。死锁采集查询在 `master` 执行，名称解析还会使用同一 DBX 连接查询死锁涉及的数据库目录，需要目标库访问及相应元数据可见权限。
4. 选择已有 SQL Server 连接，填写一次 Token，可勾选「记住 Token」，点击「读取死锁记录」。
5. 左侧选择历史记录，点击圆形会话节点或方形锁资源查看详情。黄色虚线表示会话等待资源，青色实线表示资源由会话持有。
6. 无需连接数据库也可「导入文件」或「粘贴 XML」。原始文件最多16 MiB、解码文本最多8 MiB；大文本自动分块传输。解析器内部另有 8 MiB、深度64、节点50000和200个死锁的上限（图超过80节点时不绘制，仍可查看XML；会话表超过500项会明确提示仅显示前500项），传输结果超限时明确拒绝，不输出看似完整的部分 XML。

回环地址的 Token 优先级：本次输入 → 环境变量 `DBX_DEADLOCK_MCP_TOKEN` → 当前地址保存的钥匙串值。内网地址只使用本次输入或当前地址保存的值。GUI 应用不一定继承终端环境。保存/读取可能出现系统授权提示，原生钥匙串实机联调尚未验证。

## SQL Server 2008 R2 与历史完整性

版本 `10.50.1600.1` 属于 SQL Server 2008 R2 RTM。首版优先使用内存 ring_buffer，不要求 event_file 必须存在；2008/R2 XEL/XEM 契约不同，首版不自动读取这类文件。

早期版本存在生成死锁 XML 格式异常的已知问题。插件默认严格解析，可显式启用上述有限兼容模式。原始证据不被覆盖，不把失败显示成没有死锁。非已知缺陷可导出原始捕获文本诊断，或改用完整有效 XDL；数据库版本升级/补丁应另行评估。

`system_health` 的历史是有限的：内存可能覆盖，实例重启可能丢失，XML 目标本身可能截断；当前 XEL 模式也不包含旧滚动文件。没有记录、采集目标不可见、权限错误和 XML 损坏是不同状态，插件会分别提示。无法恢复未采集或已覆盖的历史。如果需要长期完整记录，应另行规划持久化采集，不由本插件自动开启。

## 权限与敏感信息

通常 SQL Server 2019 及以前需要 `VIEW SERVER STATE`，2022+ 相应 DMV/文件函数需要 `VIEW SERVER PERFORMANCE STATE` 等权限；以实际实例授权为准。插件不会自动授予权限，不要求 SQLAgent 角色。Azure SQL Database 的数据库级 XE 不在此版支持范围内。

死锁记录可能包含完整 SQL 字面值、账号、主机、表名与路径，导出前请脱敏。数据库输出只用文本节点/SVG text 渲染，不使用 HTML 注入。XML 禁止 DTD/自定义实体。详见 [PRIVACY.md](PRIVACY.md)。

## 构建与测试

Go + Node + macOS SDK（macOS 凭据存储使用 CGO）。SDK 已按原 Apache-2.0 协议随源码提供，无第三方前端/CDN依赖。

```sh
cd backend
go test -race -cover ./...
go vet ./...
cd ..
node scripts/protocol-smoke.mjs --demo
node scripts/build.mjs darwin-arm64
python3 scripts/verify-package.py dist/io.github.fathermrsing.sql-deadlock-0.1.7-darwin-arm64.unsigned.dbxp
```

`ui/demo.html` 显示合成 XDL 经真实后端解析、模拟目录补充名称的关系图，不连接数据库或钥匙串。测试记录见 [TESTING.md](TESTING.md)。

**尚未在真实 DBX/SQL Server 上安装、连接或验收；2008 R2 SQL/权限和原生钥匙串交互仍需实机验证。** 本轮没有访问真实数据库、修改生产实例或读取用户钥匙串。

## 参考

- [SQL Server sys.partitions](https://learn.microsoft.com/en-us/sql/relational-databases/system-catalog-views/sys-partitions-transact-sql)
- [SQL Server sys.indexes](https://learn.microsoft.com/en-us/sql/relational-databases/system-catalog-views/sys-indexes-transact-sql)
- [微软死锁指南](https://learn.microsoft.com/en-us/sql/relational-databases/sql-server-deadlocks-guide)
- [SQL Server 2008 system_health](https://techcommunity.microsoft.com/blog/sqlserversupport/supporting-sql-server-2008-the-system-health-session/315509)
- [旧版 XML 格式问题 KB978629](https://support.microsoft.com/en-gb/servicing/sql/sql-server-2008/cumulative-update/kb978629-fix-error-message-when-you-use-the-system-health-extended-event-session-to-capture-a-deadlo)
- [XEL 文件读取契约与权限](https://learn.microsoft.com/en-us/sql/relational-databases/system-functions/sys-fn-xe-file-target-read-file-transact-sql)

Apache-2.0；官方 Go SDK 归属见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
