# DataBridge 接口契约（Mock 阶段）

> 三端（Vue 前端 / Node 管理后端 / Go 同步引擎）统一遵循本文档。Mock 阶段全部使用内存数据，不连接任何数据库。

## 0. 通用约定

### 统一响应结构（Node → 前端，兼容 vben v2 默认 defHttp 解析）

```json
{
  "code": 0,
  "message": "success",
  "result": { },
  "timestamp": 1700000000000
}
```

- `code`：`0` 成功；非 0 为业务错误码（400xx 参数错误 / 404xx 资源不存在 / 500xx 服务异常）。
- 失败时：`{ "code": 40001, "message": "参数校验失败: name 必填", "result": null }`，HTTP 状态码同步返回 4xx/5xx。

分页响应 `result`：

```json
{ "items": [], "total": 100, "page": 1, "size": 20, "pages": 5 }
```

### 查询参数

| 场景 | 格式 | 示例 |
|------|------|------|
| 分页 | `page` + `size` | `?page=1&size=20` |
| 关键字 | `keyword` | `?keyword=订单` |
| 精确筛选 | 字段名 | `?status=running&syncMode=full` |
| 排序 | `sort=field:asc|desc` | `?sort=createdAt:desc` |

### 枚举

| 枚举 | 取值 |
|------|------|
| 数据源类型 `type` | `oracle` \| `mysql` \| `postgresql` \| `sqlserver`（SQL Server / inSQL） |
| 同步模式 `syncMode` | `full`（全量）\| `incremental`（增量）\| `cdc`（数据管道实时同步） |
| 任务状态 `lastStatus` | `idle` \| `running` \| `success` \| `failed` \| `stopped` |
| 实例状态 `status` | `running` \| `success` \| `failed` \| `stopped` |
| 实例触发方式 `trigger` | `manual` \| `cron` \| `retry` |
| 日志级别 `level` | `INFO` \| `WARN` \| `ERROR` |
| 冲突策略 `writeMode` | `insert` \| `upsert` \| `overwrite` |
| 管道状态 `pipeline.status` | `running` \| `stopped` |
| 数据服务状态 `dataApi.status` | `draft` \| `published` |
| 告警通道 `channel` | `dingtalk` \| `wecom` \| `email` |
| 指标类型 `metric.type`（1.12） | `ATOMIC`（原子）\| `DERIVED`（派生）\| `COMPOSITE`（复合）；由 defineType+defineParams 规则推导，不人工填 |
| 指标定义方式 `metric.defineType`（1.12） | `MEASURE`（字段+聚合）\| `FIELD`（手写聚合 SQL 片段）\| `METRIC`（引用其他指标） |
| 数据分层 `model.layer`（1.12） | `ODS` \| `DIM` \| `DWD` \| `DWS` \| `ADS` |
| 指标状态 `metric.status`（1.12） | `draft` \| `online` \| `offline` |
| 问数结果 `chat.status`（1.12） | `success` \| `corrected` \| `clarify` \| `failed` |

字段命名统一 camelCase；时间统一 ISO 8601 字符串（UTC）。ID 为字符串（mock 用 ULID/自增前缀，如 `ds-1001`、`task-2001`、`inst-3001`）。

---

## 1. Node 管理后端（默认端口 3001，前缀 `/api/v1`）

### 1.1 数据源 `/datasources`

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/datasources` | 分页列表，支持 keyword/type/status |
| GET | `/datasources/:id` | 详情 |
| POST | `/datasources` | 新增 |
| PUT | `/datasources/:id` | 编辑 |
| DELETE | `/datasources/:id` | 删除（被任务引用时返回 40002） |
| POST | `/datasources/test` | 连通测试（传入未保存的配置） |
| POST | `/datasources/:id/test` | 连通测试（已保存的数据源） |

数据源对象：

```json
{
  "id": "ds-1001",
  "name": "生产Oracle",
  "type": "oracle",
  "host": "10.0.0.11",
  "port": 1521,
  "database": "ORCLPDB1",
  "username": "app_user",
  "password": "***",
  "remark": "源库",
  "status": "enabled",
  "createdAt": "2026-09-01T08:00:00Z",
  "updatedAt": "2026-09-01T08:00:00Z"
}
```

- 响应中 `password` 永远脱敏为 `"***"`；创建/编辑请求体携带明文，服务端仅用于真实建连。
- SQL Server / inSQL 统一使用 `type="sqlserver"`，前端展示名「SQL Server / inSQL」，默认端口 `1433`，`database` 填 inSQL 历史库名（如 `History`）；inSQL 内嵌 Microsoft SQL Server，使用标准 TDS 协议，不新增独立 `insql` 类型。表名可带 `dbo.` 等 schema 前缀。

`POST /datasources/test` 请求体 = 数据源对象（不含 id 也可）；响应 `result`：

```json
{ "success": true, "latencyMs": 42, "message": "mock 连接成功" }
```

连通测试行为按存储驱动区分：`DB_DRIVER=mysql`（真实模式）时 mysql 类型走 mysql2 真实握手，sqlserver/inSQL 走 mssql 真实账号握手（`SELECT GETDATE()`），oracle/postgresql 走真实 TCP 可达探测（账号校验二阶段接驱动后补全）；`DB_DRIVER=memory`（演示模式）时保留 mock 规则：`host` 以 `10.` 开头或名称含 `fail` 返回失败，否则成功。

### 1.2 同步任务 `/tasks`

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/tasks` | 分页列表，支持 keyword/syncMode/lastStatus |
| GET | `/tasks/:id` | 详情（含 fieldMappings） |
| POST | `/tasks` | 创建全量/增量任务 |
| PUT | `/tasks/:id` | 编辑（running 中禁止编辑，返回 40003） |
| DELETE | `/tasks/:id` | 删除（running 中禁止删除，返回 40003） |
| POST | `/tasks/:id/start` | 下发启动指令 → 调用 Go 引擎，创建运行实例 |
| POST | `/tasks/:id/stop` | 下发停止指令 → 调用 Go 引擎 |
| GET | `/tasks/:id/progress` | 聚合视图：状态+进度+读写行数+当前 offset |
| GET | `/tasks/:id/instances` | 该任务的实例分页列表 |

任务对象：

```json
{
  "id": "task-2001",
  "name": "订单表全量同步",
  "syncMode": "full",
  "sourceId": "ds-1001",
  "sourceTable": "T_ORDER",
  "targetId": "ds-1002",
  "targetTable": "T_ORDER_MIRROR",
  "writeMode": "upsert",
  "batchSize": 1000,
  "incrementalColumn": null,
  "scheduleCron": "0 0 2 * * ?",
  "retryCount": 3,
  "retryIntervalSec": 60,
  "fieldMappings": [
    { "sourceField": "ID", "targetField": "ID", "sourceType": "NUMBER", "targetType": "BIGINT", "primaryKey": true, "transform": null },
    { "sourceField": "NAME", "targetField": "NAME", "sourceType": "VARCHAR2", "targetType": "VARCHAR", "primaryKey": false, "transform": { "type": "upper", "value": null } }
  ],
  "enabled": true,
  "lastStatus": "idle",
  "lastRunAt": null,
  "createdAt": "2026-09-01T08:00:00Z",
  "updatedAt": "2026-09-01T08:00:00Z"
}
```

- `incremental` 模式必须提供 `incrementalColumn`（如 `UPDATE_TIME`），否则 40001。
- 对标 FineDataLink 的调度能力（Mock 阶段仅存储与展示，不真正触发定时调度，第二阶段由 Node 调度器实现）：`scheduleCron`（Quartz 风格 6 位 cron，可为 null 表示手动触发）、`retryCount`（失败重试次数 0~10）、`retryIntervalSec`（重试间隔秒）。
- `fieldMappings[].transform`（对标 FDL 转换组件占位，Mock 阶段仅保存回显，不参与模拟执行）：`null` 或 `{ "type": "none|upper|lower|trim|constant|expression", "value": "常量值或表达式" }`。

`POST /tasks/:id/start` 响应 `result`（同步返回，Node 调引擎成功后落库）：

```json
{ "taskId": "task-2001", "instanceId": "inst-3001", "status": "running" }
```

`GET /tasks/:id/progress` 响应 `result`：

```json
{
  "taskId": "task-2001",
  "instanceId": "inst-3001",
  "status": "running",
  "execMode": "real",
  "progress": 46,
  "totalRows": 100000,
  "readRows": 46000,
  "writeRows": 45200,
  "currentOffset": "UPDATE_TIME=2026-09-18T12:00:00Z/ROWID=aaa",
  "rateRowsPerSec": 2300,
  "startedAt": "2026-09-19T01:00:00Z",
  "finishedAt": null,
  "message": null
}
```

- `execMode` 取自最新实例（见 1.3）；该任务还没有实例时为 `null`。

### 1.3 任务运行实例 `/task-instances`

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/task-instances` | 分页列表，支持 taskId/status |
| GET | `/task-instances/:id` | 实例详情 |
| GET | `/task-instances/:id/logs` | 实例日志分页，支持 level 筛选 |
| GET | `/task-instances/:id/offsets` | 实例 offset 点位分页 |

实例对象：

```json
{
  "id": "inst-3001",
  "taskId": "task-2001",
  "taskName": "订单表全量同步",
  "syncMode": "full",
  "status": "running",
  "execMode": "real",
  "progress": 46,
  "totalRows": 100000,
  "readRows": 46000,
  "writeRows": 45200,
  "startedAt": "2026-09-19T01:00:00Z",
  "finishedAt": null,
  "message": null
}
```

- `execMode`：`real`（引擎真实读写源/目标库）| `simulate`（引擎按第 2 节 Mock 规格模拟推进）| `null`
  （本次改造之前落库的历史实例，没有该列）。判定规则见 4.1，字段随实例列表/详情/进度一并返回。
- `DB_DRIVER=mysql` 下 `simulate` 的实例会额外写一条 WARN 日志
  「本次为模拟执行（数据源类型或驱动不支持真实读写）」，供实例日志页与「模拟」Tag 使用。

日志对象：

```json
{
  "id": "log-5001",
  "instanceId": "inst-3001",
  "taskId": "task-2001",
  "level": "INFO",
  "message": "batch 46/100 committed, 1000 rows",
  "createdAt": "2026-09-19T01:05:00Z"
}
```

Offset 对象（增量点位 / 全量分片点位统一结构）：

```json
{
  "id": "ofs-6001",
  "taskId": "task-2001",
  "instanceId": "inst-3001",
  "shardKey": "default",
  "offsetValue": "UPDATE_TIME=2026-09-18T12:00:00Z",
  "updatedAt": "2026-09-19T01:05:00Z"
}
```

### 1.4 引擎回调 `/engine`（仅供 Go 引擎调用；共享密钥鉴权见第 2 节开头，空配置期放行）

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/engine/report` | 上报状态/进度 |
| POST | `/engine/logs` | 批量上报日志 |

`POST /engine/report` 请求体：

```json
{
  "instanceId": "inst-3001",
  "taskId": "task-2001",
  "pipelineId": null,
  "status": "running",
  "progress": 46,
  "totalRows": 100000,
  "readRows": 46000,
  "writeRows": 45200,
  "currentOffset": "UPDATE_TIME=2026-09-18T12:00:00Z",
  "rateRowsPerSec": 2300,
  "currentQps": null,
  "lagMs": null,
  "cdcPosition": null,
  "message": null
}
```

- `pipelineId`/`currentQps`/`lagMs`/`cdcPosition` 仅 cdc 管道回报时携带（此时 progress 恒为 0、totalRows 为 null）。

响应 `result`: `{ "accepted": true }`

`POST /engine/logs` 请求体：

```json
{
  "instanceId": "inst-3001",
  "logs": [ { "level": "INFO", "message": "..." }, { "level": "ERROR", "message": "..." } ]
}
```

响应 `result`: `{ "accepted": 2 }`

### 1.5 运维统计 `/statistics`（对标 FDL 运维监控大盘）

`GET /statistics/overview` 响应 `result`：

```json
{
  "datasourceTotal": 3,
  "taskTotal": 5,
  "runningInstances": 1,
  "todayTotal": 8,
  "todaySuccess": 6,
  "todayFailed": 1,
  "todayStopped": 1,
  "recentTrend": [
    { "date": "2026-09-15", "success": 4, "failed": 0 },
    { "date": "2026-09-16", "success": 5, "failed": 1 }
  ],
  "datasourceTypes": [
    { "type": "oracle", "count": 1 },
    { "type": "mysql", "count": 2 },
    { "type": "postgresql", "count": 0 },
    { "type": "sqlserver", "count": 0 }
  ],
  "taskModeDistribution": [
    { "mode": "full", "count": 2 },
    { "mode": "incremental", "count": 3 },
    { "mode": "cdc", "count": 1 },
    { "mode": "dataflow", "count": 1 }
  ],
  "runningPipelines": { "count": 1, "maxLagMs": 820 },
  "topDataApis": [
    { "id": "api-8001", "name": "订单查询服务", "path": "order-query", "invokeCount": 138, "errorCount": 2, "avgLatencyMs": 14 }
  ],
  "dataApiTotal": 4,
  "publishedDataApis": 4,
  "recentAlerts": [
    { "id": "rec-9501", "level": "WARN", "targetName": "订单库实时镜像", "message": "数据管道 订单库实时镜像 同步延迟 7564ms，已超过告警阈值", "createdAt": "2026-09-22T04:18:20.995Z", "read": false }
  ],
  "recentLogs": [
    { "id": "log-5001", "level": "INFO", "message": "捕获 58 条变更 (mock)", "instanceId": "inst-3101", "taskId": null, "createdAt": "2026-09-22T04:23:18.045Z", "taskName": "订单库实时镜像" }
  ],
  "todayRunning": 2,
  "weekSuccessRate": 75
}
```

- `recentTrend` 固定返回最近 7 天（含当天）按实例 `startedAt` 日期聚合的成败数量。

`dataApiCallStats`（数据服务监控大屏用）：`{ total, success, error, errorRate(0-100 一位小数), avgLatencyMs, todaySuccess, todayError, dayTrend: [{date, success, error}] }`（dayTrend 最近 7 天，按调用明细日志聚合）。
- 大盘新增字段（前端单接口取数，不再逐模块轮询列表页）：
  - `datasourceTypes`：按数据源 `type` 分组计数，`oracle|mysql|postgresql|sqlserver` 四类恒定输出（计数为 0 也给出）。
  - `taskModeDistribution`：`full|incremental` 取同步任务 `syncMode`，`cdc` 取数据管道总数，`dataflow` 取数据开发总数（四类恒定输出）。
  - `runningPipelines`：`status=running` 的管道数与其中最大 `lagMs`；无运行管道时 `maxLagMs` 为 `null`（区别于「延迟 0ms」）。
  - `topDataApis`：仅 `published`，按 `invokeCount` 降序前 5 条；`dataApiTotal` / `publishedDataApis` 为同一次查询算出的总量与已发布量（大盘 KPI 卡用，避免前端再打列表接口）。
  - `recentAlerts`：告警记录（契约 1.10）最新 8 条，`read` 缺省按 `false` 输出。
  - `recentLogs`：`run_log` 最新 15 条（`createdAt` 倒序）；`taskName` 为可选补充，由实例表反查，解析不到为 `null`。
  - `todayRunning`：当前 running 实例数（任务 / 数据开发 / 管道实例同表，故恒等于 `runningInstances`，保留独立字段供大盘卡片区使用）。
  - `weekSuccessRate`：`recentTrend` 7 天合计 `success/(success+failed)`，0-100 保留 1 位小数；7 天内无 success/failed 实例时为 `null`。
- **容错约定**：以上 6 组子聚合各自独立 try/catch，任一数据源查询失败只回退成 `[]` / `{ count: 0, maxLagMs: null }` / `null` 并记 warn 日志，不影响 overview 整体返回。

### 1.6 实例触发方式补充

实例对象增加 `trigger` 字段（`manual|cron|retry`）。Node 端真实行为（Mock 阶段即实现）：

- **定时调度**：任务 `enabled=true` 且 `scheduleCron` 非空时，Node 内置调度器每分钟匹配一次（支持 6 位 Quartz 子集：`秒 分 时 日 月 周`，字段支持 `*`、`?`、具体数字；如 `0 0 2 * * ?` = 每天 02:00 UTC 触发），命中即自动 start（trigger=cron）；running 中的任务跳过并记 WARN 日志。
- **失败重试**：收到 `failed` 回报后，若该实例累计重试次数 < 任务 `retryCount`，则等待 `retryIntervalSec` 秒后自动重新下发（trigger=retry），日志记录 `第 N 次重试`。

### 1.7 数据管道（CDC）`/pipelines`

对标 FDL 数据管道：整库/多表实时镜像，只做搬运。Mock 阶段由 Go 引擎 `cdc` 模式模拟日志捕获（不接真实 CDC）。

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/pipelines` | 分页列表（支持 keyword/status） |
| GET / POST / PUT / DELETE | `/pipelines/:id` | CRUD（running 禁止改删，40003） |
| POST | `/pipelines/:id/start` | 启动管道 → 引擎 cdc 模式 |
| POST | `/pipelines/:id/stop` | 停止管道 |
| GET | `/pipelines/:id/status` | 实时状态（前端 3s 轮询） |

管道对象：

```json
{
  "id": "pipe-7001",
  "name": "订单库实时镜像",
  "sourceId": "ds-1001",
  "targetId": "ds-1002",
  "syncObjects": ["APP_USER.T_ORDER", "APP_USER.T_ORDER_ITEM"],
  "ddlPolicy": "ignore",
  "cdcPollColumn": "UPDATE_TIME",
  "pollIntervalSec": 5,
  "status": "running",
  "runningInstanceId": "inst-3101",
  "lastError": null,
  "createdAt": "2026-09-01T08:00:00Z",
  "updatedAt": "2026-09-01T08:00:00Z"
}
```

- `cdcPollColumn`（`string|null`，最长 128）：真实 cdc 的轮询增量列（时间列 / 自增列，见第 5 节），
  `null` 表示未配置；仅 `mode:"real"` 的快照会把它连同 `pollIntervalSec` 下发给引擎。
- `pollIntervalSec`（`number`，整数 1~3600，默认 `5`）：每多少秒拉一轮增量。
  两项在 simulate 模式下被引擎忽略（模拟链路不读库）。

`ddlPolicy`：`ignore|report`（DDL 变更策略占位）。`GET /pipelines/:id/status` 响应 `result`：

```json
{
  "pipelineId": "pipe-7001",
  "instanceId": "inst-3101",
  "status": "running",
  "changeRows": 12480,
  "currentQps": 46,
  "lagMs": 820,
  "cdcPosition": "SCN=28461937451",
  "cdcPollColumn": "UPDATE_TIME",
  "pollIntervalSec": 5,
  "execMode": "real",
  "startedAt": "2026-09-19T01:00:00Z"
}
```

- `execMode` 取该管道运行中实例的执行模式，管道已停止时退到最近一次实例（都没有则 `null`）。

### 1.8 数据开发（ETL 编排）`/dataflows`

对标 FDL 数据开发画布：节点=读库/转换/SQL/校验/输出，Mock 阶段保存画布 JSON，`run` 时由引擎按 full 模式模拟执行。

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/dataflows` | 分页列表 |
| GET / POST / PUT / DELETE | `/dataflows/:id` | CRUD（保存画布 JSON） |
| POST | `/dataflows/:id/run` | 模拟运行 → 创建实例，返回 `{ dataflowId, instanceId, status }` |
| POST | `/dataflows/:id/stop` | 停止 |
| GET | `/dataflows/:id/progress` | 运行进度（同任务 progress 结构，taskId 换 dataflowId） |

数据开发对象：

```json
{
  "id": "df-7501",
  "name": "订单宽表加工",
  "nodes": [
    { "id": "n1", "type": "input", "name": "读Oracle T_ORDER", "config": { "datasourceId": "ds-1001", "table": "T_ORDER" } },
    { "id": "n2", "type": "filter", "name": "过滤无效单", "config": { "condition": "STATUS != 'INVALID'" } },
    { "id": "n3", "type": "join", "name": "关联明细", "config": { "joinType": "left", "on": "ORDER_ID" } },
    { "id": "n4", "type": "validate", "name": "质量校验", "config": { "rules": ["ID not null"] } },
    { "id": "n5", "type": "output", "name": "写MySQL 宽表", "config": { "datasourceId": "ds-1002", "table": "T_ORDER_WIDE", "writeMode": "overwrite" } }
  ],
  "edges": [ { "source": "n1", "target": "n2" }, { "source": "n2", "target": "n3" }, { "source": "n3", "target": "n4" }, { "source": "n4", "target": "n5" } ],
  "scheduleCron": null,
  "retryCount": 3,
  "retryIntervalSec": 60,
  "enabled": true,
  "lastStatus": "idle",
  "createdAt": "2026-09-01T08:00:00Z",
  "updatedAt": "2026-09-01T08:00:00Z"
}
```

节点 `type` 枚举：`input | output | filter | transform | join | union | sql | json_parse | validate`（画布组件清单，Mock 阶段仅保存/回显，run 时取首尾 input/output 拼引擎快照）。

#### 1.8.1 内存流水线执行引擎与扩展节点（pivot / script / json）

画布中出现 `pivot | script | json` 任一**新节点**时，`run` 改由 Node 侧内存流水线真实执行（`DB_DRIVER=mysql` 前提，与指标任务同口径）；**不含新节点的旧画布行为完全不变**（仍走引擎快照模拟）。流水线规则：

- 拓扑序执行，一期**单 input、单 output**（多源/多汇 40001）；`filter/transform/join/union/sql/validate` 在流水线中**透传并告警**（"该节点尚未真实执行"），不阻断。
- input 经引擎 `/sql/query` 读表（`SELECT * FROM t`，上限 `limitRows` 默认 50000，超限报错不截断）。
- output 经 `/sql/exec` 批量 INSERT（500 行/批）；`writeMode: overwrite`（先 TRUNCATE）| `insert`（仅追加，缺省）；`upsert` 流水线暂不支持（40001）；目标表必须已存在（列取首行键集，缺列由 INSERT 报错暴露）。

**新节点 config 契约**：

```json
{ "type": "pivot", "config": {
    "mode": "to_columns",
    "groupBy": ["ORG_ID"], "pivotColumn": "METRIC_NAME", "valueColumn": "METRIC_VALUE", "agg": "sum",
    "columns": ["A_NUM", "B_NUM"] } }
```
`mode=to_columns`（行转列：groupBy 保留，pivotColumn 的值生成新列，agg ∈ sum/count/avg/min/max/first，columns 缺省自动收集值域）；`mode=to_rows`（列转行：`unpivotColumns` 展开为 nameColumn/valueColumn 两列）。

```json
{ "type": "script", "config": {
    "code": "const out = []; for (const row of $input) { out.push({ ID: row.id, URL: row.url }) } return out",
    "timeoutMs": 30000, "env": { "TOKEN": "***" } } }
```
JS 脚本在 **worker_threads + node:vm 沙箱**执行（进程内隔离，超时 worker 强杀；上限 120s，默认 30s）；可用全局仅 `$input`（上游行数组）、`$env`（config.env 键值）、受限 `fetch`（http/https、单响应 2MB、禁云元址/链路本地——同 1.9.3 SSRF 红线）、`console`（输出并入运行日志）；**无 require/process/fs/child_process**。脚本 `return` 数组作为下游数据（爬虫场景：入参表给 URL 清单，脚本抓取返回结果行）。

```json
{ "type": "json", "config": { "mode": "parse", "column": "PAYLOAD", "keys": ["a", "b.c"], "onError": "null" } }
```
`mode=parse`（字符串列按 JSON 解析，`keys` 按点路径抽字段成列，缺省整列转对象）、`stringify`（对象列序列化字符串，`pretty` 可美化）、`format`（仅校验/规整字符串列，`pretty|compact`）；`onError ∈ null|skip|fail`（默认 null：坏数据置空不中断）。

**预览接口**：`POST /dataflows/preview`（body=画布 {nodes,edges}，不落库不写表）→ 执行到 output 前截断，返回 `{ stages: [{nodeId, name, type, rows}], sample: 前50行, warnings }`，供画布调试三新节点。运行记录：流水线模式创建实例走同一 run 结构，`remark` 记录各节点行数与告警。

### 1.9 数据服务（Data API）`/data-apis`

对标 FDL 数据服务：把表一键发布为 REST API，带鉴权/白名单/限流/调用统计。Mock 阶段返回程序生成的假数据行，**鉴权/限流逻辑真实生效**。

管理接口：

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/data-apis` | 分页列表 |
| GET | `/data-apis/calls` | **调用明细日志（审计）**分页：参数 `apiId?`、`result?`(`success|error`)、`keyword?`（服务名/路径）、`apiName?`（服务名模糊）、`content?`（调用内容模糊：脱敏 query 或错误信息）、`startTime?`/`endTime?`（ISO 时间，闭区间，按 UTC 存储比对）；item：`{id, apiId, apiName, path, method, httpStatus, bizCode, ok, latencyMs, ip, query, errorMsg, createdAt}`（query 中 apiKey 脱敏；表滚动保留最近 5000 条；明细不随 API 删除而消失） |
| GET | `/data-apis/:id` | CRUD |
| POST / PUT / DELETE | `/data-apis/:id` | CRUD |
| POST | `/data-apis/:id/publish` | 发布（生成 apiKey，状态 published） |
| POST | `/data-apis/:id/unpublish` | 下线 |
| POST | `/data-apis/:id/invoke` | 前端"调试"按钮代理调用（透传 runtime 结果）。body `{page?, size?, queryParams?, apiKey?}`：`apiKey` 传字符串（含空串）以入参为准（可复现 40101/40102），完全不带则回落服务端已存 key |
| GET | `/data-apis/:id/stats` | 调用统计（invokeCount/errorCount/avgLatencyMs/recentTrend 最近7天） |

数据服务对象：

```json
{
  "id": "api-8001",
  "name": "订单查询服务",
  "path": "order-query",
  "method": "GET",
  "datasourceId": "ds-1002",
  "tableName": "T_ORDER_MIRROR",
  "fields": [ { "name": "ID", "type": "BIGINT" }, { "name": "AMOUNT", "type": "DECIMAL" } ],
  "queryParams": [ { "name": "minAmount", "type": "number", "required": false } ],
  "authEnabled": true,
  "apiKey": "dk-9f3a...",
  "rateLimitQps": 20,
  "ipWhitelist": [],
  "status": "published",
  "invokeCount": 138,
  "errorCount": 2,
  "avgLatencyMs": 14,
  "createdAt": "2026-09-01T08:00:00Z",
  "updatedAt": "2026-09-01T08:00:00Z"
}
```

运行时端点（对外数据服务总线，**不在** `/api/v1` 管理前缀内）：

```
GET  /ds/{path}?{queryParams}&page=1&size=20
Header: X-API-Key: dk-9f3a...   （authEnabled=true 时必需）
```

- 成功：`{ "code": 0, "message": "success", "result": { "fields": ["ID","AMOUNT"], "rows": [[1, 99.5]], "total": 57, "page": 1, "size": 20 } }`
- 错误：401 `{code:40101}` 未提供 API Key / 40102 无效 Key；403 `{code:40301}` IP 不在白名单；429 `{code:42901}` 超过限流 QPS；404 `{code:40404}` 未发布或路径不存在。
- 数据来源按驱动模式：`DB_DRIVER=mysql`（真实模式）→ **按绑定数据源真实查询**（mysql 用 mysql2；oracle 用 oracledb thin 纯 JS 驱动，ROWNUM 分页兼容 11g+；sqlserver/inSQL 用 mssql，方括号标识符 + OFFSET/FETCH 分页；表名/字段名走标识符白名单校验，queryParams 过滤值与自定义 SQL 参数全部绑定传参防注入；查询失败返回 502 `{code:50003}` 并透传真实数据库错误）；`DB_DRIVER=memory`（演示模式）→ 按 tableName+fields 生成确定性伪随机行。两种模式均支持 `limit/page/size`，每次调用累加 invokeCount/延迟统计，限流用内存滑动窗口按 `rateLimitQps` 真实拦截。postgresql 真实查询二阶段接入。

#### 1.9.1 元数据浏览（配置期辅助）

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/data-apis/meta/tables?datasourceId=xxx&keyword=` | 列出该数据源可查表（真实模式查 information_schema / ALL_TABLES，SQL Server 返回 `schema.table` 并排除系统 schema，单次上限 5000 行；memory 模式返回内置演示表）。keyword 可选走 LIKE（Oracle/SQL Server 已显式 ESCAPE）；**前端约定**：切数据源时不带 keyword 拉全量，之后输入走本地内存过滤，不实时请求 |
| GET | `/data-apis/meta/columns?datasourceId=xxx&tableName=yyy` | 列出表字段；SQL Server 默认 schema 为 `dbo`，字段注释读取 `MS_Description` |

响应 `result`：

```json
// tables
[ { "name": "IR_CM_MEASURE", "comment": "计量单" } ]
// columns
[ { "name": "SID", "type": "NUMBER", "nullable": false, "comment": "主键" } ]
```

错误：40401 数据源不存在；50003 元数据查询失败（透传真实库错误）。Oracle 元数据按 `owner = 数据源 username 大写` 过滤；`tableName` 必须过标识符白名单，查询本身全绑定参数。

#### 1.9.2 自定义 SQL 模式

数据服务对象新增字段：

```json
{
  "sqlMode": "builder",
  "customSql": "SELECT sid, ms_bill_id, amount FROM ir_cm_measure WHERE status = :status AND created >= TO_DATE(:startTime,'YYYY-MM-DD HH24:MI:SS') AND org_id IN (:orgIds)",
  "queryParams": [
    { "name": "status", "type": "string", "required": true },
    { "name": "startTime", "type": "date", "required": false },
    { "name": "orgIds", "type": "list", "required": true }
  ]
}
```

- `sqlMode`：`builder`（默认，按 tableName+fields 拼 SELECT）| `custom`（执行 customSql）。
- 运行时（custom）：请求 query 参数按 `queryParams[].type` 处理后**一律绑定变量注入**，绝不拼进 SQL 字符串：
  - `string/number` → 标量绑定；`:name` 占位符 mysql 驱动转 `?`（按出现顺序），oracle 原生 `:name`。
  - `date` → 按字符串绑定，格式转换交给 SQL 内的 `TO_DATE/STR_TO_DATE`（由编写者显式声明，避免时区歧义）。
  - `list` → 值为逗号分隔字符串或重复参数；展开为 `IN (:orgIds__0,:orgIds__1,…)` 逐元素绑定，**元素上限 1000**（Oracle IN 限制），空列表报 40001。
- **安全红线（服务端强制校验 customSql）**：
  1. 规范化后必须以 `SELECT` 或 `WITH` 开头；禁止多语句（去尾分号后仍含 `;` 拒绝）。
  2. 关键字黑名单（词边界匹配）：`INSERT|UPDATE|DELETE|DROP|ALTER|CREATE|TRUNCATE|GRANT|REVOKE|MERGE|EXECUTE|CALL|BEGIN|LOCK|RENAME`；`UNION` 允许（仍为只读）。
  3. 行数硬上限：外层再套 ROWNUM/LIMIT `MAX_SIZE(500)`；驱动调用超时 10s（oracle `connection.callTimeout`，mysql 计时销毁）。
  4. 凭据不出后端：元数据与查询都经服务端用存储的数据源连接执行；错误消息透传数据库原文但不含连接串/密码。
  5. builder 模式沿用表名/列名标识符白名单 + 值绑定；两种模式的过滤值都不参与 SQL 文本拼接。
- 保存时（POST/PUT）即校验 customSql 与 queryParams 一致性（custom 模式下 customSql 必填、占位符集合 ⊆ queryParams），违规 40001。

#### 1.9.3 API 转发模式（请求转调其他系统）

`sqlMode` 新增第三值 `forward`：`/ds/{path}` 在**鉴权/白名单/限流/统计照常执行**的前提下，把请求转调配置的目标系统 API，并**原样透传**下游状态码与响应体（不再包 {code:0,...} 信封）。

数据服务对象新增字段：

```json
{
  "sqlMode": "forward",
  "forwardUrl": "http://10.45.x.x:8080/external/bill/:billNr",
  "forwardMethod": "GET",
  "forwardHeaders": [ { "name": "Authorization", "value": "Bearer :token" } ],
  "forwardBodyTemplate": null,
  "forwardTimeoutMs": 10000,
  "forwardPassthroughQuery": true
}
```

- `forwardUrl`（必填）：仅允许 `http/https` 绝对地址；路径/查询中的 `:name` 占位符用请求参数值替换（自动 URL 编码）。
- `forwardMethod`：`GET`（默认）| `POST`。POST 时发送 `forwardBodyTemplate`（`:name` 替换后按 JSON 解析，解析失败按 text/plain 原样发送；模板内值替换发生在服务端，调用方无法注入 header/body 结构）。
- `forwardHeaders`：固定下游请求头（值支持 `:name` 占位符）；**调用方自带 header 一律不下传**（防 X-API-Key/Cookie 泄漏）；日志中 `Authorization`/`X-API-Key`/`Cookie` 值脱敏。
- `forwardPassthroughQuery`（默认 true）：把调用方 query 合并进下游 URL（`apiKey` 参数除外）；同名参数以转发配置解析出的 `:name` 替换值优先。
- `forwardTimeoutMs`：100~60000，默认 10000；超时/连接失败 → 502/50003（message 含目标 host，不含凭据）。
- **安全红线（服务端强制）**：
  1. 保存时校验 forwardUrl 协议与非空 host；拒绝指向链路本地/云元址（`169.254.0.0/16`、`fe80:*`）；内网地址允许（本特性就是为内网系统互调设计）。
  2. 不自动跟随 3xx 重定向（原样返回给调用方），防重定向 SSRF。
  3. 响应体透传上限 5MB，超限 502/50003。
  4. 调用明细日志（/data-apis/calls）对 forward 记录下游 httpStatus 与耗时；errorMsg 不含转发头值。
- 管理端「调试」（POST /data-apis/:id/invoke）：forward 结果同样以 `{httpStatus, body}` 透传（body 尽量 JSON 解析，失败给 `{contentType, text}`）。
- 转发不依赖数据库：`DB_DRIVER=memory` 与 `mysql` 均可用。

#### 1.9.4 Swagger 文档中心（OpenAPI 3.0 自动生成）

**查看需登录**：以下接口全部要求 JWT（401 未登录不可见），前端「文档中心」页位于登录态之后。

| 方法 | 路径 | 权限 | 说明 |
|------|------|------|------|
| GET | `/data-apis/swagger.json` | JWT | 生成 OpenAPI 3.0 文档：每个 Data API 一条 path（`/ds/{path}`），`tags=[数据源名]`（供按数据源筛选），parameters 来自 queryParams+page/size，responses 含字段表与示例；`?status=published\|all`（all 仅 admin，默认 published）；`?keyword=` 按 path/名称模糊过滤 |
| GET | `/data-apis/:id/doc` | JWT | 取该服务的文档配置（apiDoc） |
| PUT | `/data-apis/:id/doc` | JWT+admin | 保存文档配置（summary/description/paramDocs/responseExample） |

**apiDoc 模板字段**（dataApi 对象新增 `apiDoc`，创建/更新定义时若为空由后端**自动生成模板**，用户可在界面上改）：

```json
{
  "summary": "计量单查询（GET /ds/bill）",
  "description": "构建模式：查询 IR_CM_MEASURE，过滤参数见 queryParams",
  "paramDocs": { "ms_bill_Nr": "计量申请单号，必填" },
  "responseExample": { "fields": ["MS_BILL_NR", "SID"], "rows": [["AQ201110J132", 30500], ["BQ201110J173", 30611]] }
}
```

- 模板生成规则：builder 按 fields 类型造 2 行示例（数字递增/字符串取样例列值/日期取当天）；custom 用声明字段生成；forward 的 responseExample 置 `{ note: '透传下游响应' }` 并在 description 注明目标地址。
- OpenAPI 的 `operationId` 用 `path` 连字符名；`x-databridge` 扩展字段携带 datasourceId/apiId/sqlMode，供前端筛选与跳转编辑。

#### 1.9.5 docKey：文档中心免登录访问 + 访问审计

开发/联调频繁取文档不必每次走登录：由管理员在用户管理中给用户开通「文档权限」（`docAccess`，仅 admin 可配置），开通即自动生成个人 docKey；用户可在文档中心页查看/复制/刷新自己的 key（刷新后旧 key 立即失效，不刷新则长期保留）。

| 方法 | 路径 | 权限 | 说明 |
|------|------|------|------|
| GET | `/auth/doc-key` | JWT（本人） | `{docAccess, docKey?, updatedAt?}`；未开通时 docAccess=false 且无 key |
| POST | `/auth/doc-key/refresh` | JWT（本人，需已开通） | 重新生成 key 并返回新值（仅本次与后续 GET 回显） |
| GET | `/data-apis/swagger.json` | JWT **或** docKey | docKey 认证：请求头 `X-DOC-KEY: dok-xxxx` 或查询参数 `docKey=`；只返回 published 文档（`status=all` 仍仅限 admin JWT），参数其余同 1.9.4 |
| GET | `/data-apis/swagger-logs` | JWT+admin | 文档访问日志分页：`keyword`（用户名）/`result`/`authType`（jwt\|docKey）/`startTime`/`endTime` |

**访问审计（每次 swagger.json 请求都落库，`databridge_doc_access_log`，滚动 1 万条）**：
`{ id, userId, username, authType: jwt|docKey, ip, ok, httpStatus, bizCode, keyword, userAgent?, errorMsg?, createdAt }`；
docKey 只以掩码形式记录（前 6 位 + `***`），完整 key、JWT、口令一律不落日志。

**安全红线（服务端强制）**：
1. key 与用户绑定：用户被禁用 → key 实时失效（401/40105）；删除用户同样失效。
2. 校验不过（缺 key/错 key/未开通）→ 401/40102 统一文案，不区分「key 不存在」与「不匹配」，防枚举。
3. `status=all`、PUT 文档配置等管理动作不接受 docKey，只认 JWT（docKey 权限永远不大于登录用户本人权限）。
4. bizCode `40105`＝docKey 无效（HTTP 401）。
5. **自描述分组**：swagger.json 固定包含 `tags=[文档中心]` 的管理端接口条目（取本文档双通道说明、`/auth/login`、`/auth/doc-key` 查看/刷新、`/data-apis/{id}/doc` 读写、`/data-apis/swagger-logs`），不受 `keyword` 过滤影响；`components.securitySchemes` 提供 `BearerAuth`（JWT）与 `DocKeyAuth`（X-DOC-KEY）。

### 1.10 任务运维补充

**告警规则 `/alert-rules`**（CRUD）+ **告警记录 `/alert-records`**（GET 分页，支持 level/read 筛选；PATCH `/alert-records/:id/read` 标记已读）：

```json
{
  "id": "ar-9001",
  "name": "同步失败钉钉告警",
  "scope": "all",
  "conditions": ["task_failed", "pipeline_error", "lag_over_threshold"],
  "thresholdLagMs": 5000,
  "channels": [ { "type": "dingtalk", "webhook": "https://oapi.dingtalk.com/robot/send?access_token=MOCK" } ],
  "enabled": true,
  "createdAt": "2026-09-01T08:00:00Z"
}
```

Mock 触发链路：实例 failed / 管道 lastError / 管道 lagMs 超阈值时，若规则匹配则写入 alert-record（`{ id, ruleId, ruleName, level, targetType, targetId, targetName, message, channel, channelResult: "mock-sent", createdAt, read: false }`），不发真实 webhook（第二阶段接入）。

**数据血缘 `/lineage/graph`**：由数据源+任务+管道+数据开发+数据服务聚合生成表级血缘：

```json
{
  "nodes": [
    { "id": "ds-1001", "type": "datasource", "name": "生产Oracle" },
    { "id": "ds-1001:T_ORDER", "type": "table", "name": "T_ORDER" },
    { "id": "task-2001", "type": "task", "name": "订单表全量同步" },
    { "id": "ds-1002:T_ORDER_MIRROR", "type": "table", "name": "T_ORDER_MIRROR" }
  ],
  "edges": [
    { "source": "ds-1001", "target": "ds-1001:T_ORDER" },
    { "source": "ds-1001:T_ORDER", "target": "task-2001" },
    { "source": "task-2001", "target": "ds-1002:T_ORDER_MIRROR" }
  ]
}
```

`type`：`datasource|table|task|pipeline|dataflow|dataapi`（dataflow 按其 nodes 的 input/output 生成链，dataapi 连到其 tableName）。

### 1.11 健康检查

`GET /api/v1/health` → `{ "code": 0, "result": { "status": "ok", "service": "databridge-admin", "mock": false, "storage": "mysql|memory", "memoryMode": "mysql://host:port/dataLink" } }`

- `storage`/`mock` 反映**存储层开关**（env `DB_DRIVER=mysql|memory`）；Go 引擎侧始终是模拟器，不受该开关影响。

---

### 1.11 用户与鉴权（真实登录，替代脚手架 mock）

用户表 `databridge_user`（mysql 模式自动建表；空表启动自动播种 `admin`，初始密码见服务端启动日志，`mustChangePassword=true`）。密码 **bcryptjs(cost 10) 哈希存储**，任何接口/日志/错误消息不回显明文或哈希。

**会话**：`POST /auth/login` 成功返回 JWT access token（`Authorization: Bearer <token>`，有效期 `JWT_ACCESS_EXPIRATION_MINUTES`，代码默认 30 分钟，`.env`/`.env.example`/k8s ConfigMap 取 **480**）。**一期没有 refresh 接口**，`exp` 在签发瞬间钉死、不随操作滑动，到点首个请求返回 401 由前端清 token 跳登录页（`deploy/RELEASE.md`「登录态」一节给存量环境的 patch 命令）。业务码：40103 用户名或密码错误（**不区分二者，防账号枚举**）、40104 账号已禁用。登录接口挂 `authLimiter`（15 分钟窗口失败 20 次限流）。

| 方法 | 路径 | 权限 | 说明 |
|------|------|------|------|
| POST | `/auth/login` | 匿名 | `{username,password}` → `{token, user}`；user 含 `mustChangePassword` |
| GET | `/auth/me` | JWT | 当前用户信息 |
| POST | `/auth/change-password` | JWT | `{oldPassword,newPassword}`；旧密码不符 40001；成功后清 mustChangePassword |
| GET | `/users` | JWT+admin | 分页；`keyword`（用户名/昵称）`role` `status` |
| POST | `/users` | JWT+admin | `{username,nickname,password,role}`；username 3~32 位 `[a-z0-9_.-]` 全库唯一；新建用户 `mustChangePassword=true` |
| PUT | `/users/:id` | JWT+admin | `{nickname,role,status,docAccess}`；**不得禁用/降级自己**；系统必须保留至少一个可用 admin；`docAccess` 开通即自动生成 docKey、关闭即清空（契约 1.9.5） |
| DELETE | `/users/:id` | JWT+admin | **不得删除自己**；最后一个 admin 不可删 |
| POST | `/users/:id/reset-password` | JWT+admin | `{password}` 管理员重置他人密码，置 `mustChangePassword=true` |

- **密码强度（服务端强制）**：8~64 位，至少含 1 字母和 1 数字；不满足 40001。
- **越权红线**：`/users` 全部接口与用户数据访问仅限 admin 角色（passport-jwt + roleRights），普通用户访问一律 403；改密/查自己走 `/auth/*`，不接受任何 userId 参数（无 IDOR 面）。
- **本期边界（诚实声明）**：JWT 强制覆盖 `/users`、`/auth/me`、`/auth/change-password`；其余 DataBridge 业务接口本期仍不鉴权（`/ds/{path}` 继续走 apiKey 机制；engine 回报通道共享密钥已由契约 1.12 排期，随指标中心 M3 落地，空配置 WARN 兼容，见第 2 节「引擎共享密钥」），前端路由守卫按角色显隐菜单。
- **登录日志（审计）**：每次 `POST /auth/login`（成功与失败）写一条 `databridge_login_log`：`{id, userId?, username, ip, ok, errorMsg?, createdAt}`（username 原样记录便于排查撞库尝试；errorMsg 不含密码）。查询：`GET /auth/login-logs`（JWT+admin，分页，参数 `keyword`（用户名模糊）/`result=success|error`/`startTime`/`endTime`），表滚动保留最近 1 万条。
- 前端：登录页对接真实 `/auth/login`；「系统管理→用户管理」页（admin 可见）提供增删改/禁用/重置密码；头像菜单提供个人修改密码；`mustChangePassword=true` 时登录后强制弹出改密。
- **出参安全**：用户对象带 `docAccess`（布尔）供界面显隐，**docKey 明文只出现在本人 `GET/POST /auth/doc-key*` 响应**，列表/详情/me 一律不回传。

---

### 1.12 指标中心 `/metric*`（v1.12 新增；本节为接口契约，实施规格/公式编译/完整 DDL 见 `docs/METRIC-DEV.md`）

**鉴权与错误码**：全部 `/metric*` 路由需 JWT；`GET/PUT /metric-settings`、`POST /metric-logs/:id/to-example` 仅 admin。新错误码：`40902` 域下有模型/指标禁删、`40903` 指标被引用禁删、`40904` 界面建表物理表名冲突、`40905` 公式循环依赖、`50201` 数据源 SQL 执行失败（HTTP 502，message 透传真实库错误）。

**指标对象**（`type` 由 `defineType+defineParams` 在保存时推导）：

```json
{ "id": "met-13000", "code": "order_amt", "name": "订单总金额", "alias": ["成交额"],
  "type": "ATOMIC", "defineType": "MEASURE", "modelId": "mdl-12000", "domainId": "dom-11000",
  "expr": "SUM(t.order_amt)",
  "defineParams": { "measureColumn": "order_amt", "agg": "sum", "timeColumn": "pay_date", "filterSql": "t.status='PAID'" },
  "unit": "元", "dataFormat": "THOUSANDTH", "caliber": "成交后实收金额，不含取消",
  "owner": "data-team", "status": "online", "version": 3 }
```

- `code` 全库唯一、`^[a-z][a-z0-9_]{2,63}$`、创建后不可改——是复合公式 `${code}` 引用的锚点。
- `dataFormat` ∈ `DECIMAL`（默认）| `PERCENT` | `THOUSANDTH`，仅用于展示格式；留空按 DECIMAL 存储。
- COMPOSITE 的 `expr` 仅允许 `${code}` 引用 + 数字 + `+ - * / ( )` + CASE WHEN + 白名单标量函数（COALESCE/ROUND/ABS/FLOOR/CEIL/NULLIF/IF/NVL/IFNULL/DECODE/TRUNC/GREATEST/LEAST/MOD/SUBSTR/SUBSTRING/LENGTH/CONCAT/TO_NUMBER，跨 MySQL/Oracle 通用；公式字符集不含引号故字符串常量不适用），禁聚合/表名/列名/子查询；DERIVED 用「继承基底指标 + 维度限定 + 业务过滤 + 时间预设」（`defineParams: {baseMetricId, dimensions[], filterSql?, timePreset?}`）。**`baseMetricId` 填基底的 code，不是 id**（字段名带 Id 是历史遗留；传 `met-xxxx` 会 40001，报文会提示改填 code），`expr` 可留空由服务端补成 `${基底code}`。校验与编译规则见 METRIC-DEV §6。
- **跨库方言：三层处理 + 单一方言层**（`node-express-boilerplate/src/utils/dialect.js`，V10 起）。所有 mysql/oracle 的 SQL 文本差异只从这里出，编译器（`metricCompiler`）、物化任务（`metrictask`）、模型 DDL 预览（`metricmodel`）、数据预览（`metricExec`）、问数落地（`metricChat`）**五个生成点统一接入**，不再各写 `ds.type === 'oracle'` 分支（此前每漏一处就产出一条必失败的语句）：① 语法探针（node-sql-parser）对 mysql/oracle 函数**宽容互认**（实测两方言都能解析 NVL/TO_CHAR/TO_DATE/DECODE/TRUNC/REGEXP_LIKE/`||`），故探针不按方言分支；② 编译期按目标方言**归一改写**：`NVL(`/`IFNULL(` → `COALESCE(`（两库通用），Oracle 目标 additionally `DATE_FORMAT(x,'%Y-%m')` → `TO_CHAR(x,'YYYY-MM')`（掩码表 `%Y %m %d %H %i %s %y %M %D`，含未覆盖 `%码` 时不改写只告警）；③ 无法等价改写的专有写法（Oracle DECODE/NVL2/TO_CHAR/TO_DATE/TO_NUMBER/NUMTODSINTERVAL/REGEXP_LIKE/TRUNC/SYSDATE/ROWNUM，MySQL DATE_FORMAT/STR_TO_DATE/GROUP_CONCAT/SUBSTRING_INDEX/FIND_IN_SET/IF）在 `POST /metrics/validate` 与保存响应里回 **warnings**（不阻断保存）。

  方言产物对照（回归见 `deploy/tests/test-metric-dialect.js`，离线不连库）：

  | 生成点 | MySQL | Oracle |
  |---|---|---|
  | 标识符/别名 | 反引号 `` `gk1` `` | 大写无引号 `GK1`（非引号标识符必须字母开头） |
  | 日期字面量 | `'2026-04-12'` | `TO_DATE('2026-04-12','YYYY-MM-DD')`（裸串比较会 ORA-01861） |
  | 行数限制 | `LIMIT n` | `SELECT * FROM (…) dbr_page WHERE ROWNUM <= n`（与引擎侧 dbio 一致；`FETCH FIRST` 需 12c+，11g 直接语法错，故不用） |
  | 当前时间 | `NOW()` | `SYSDATE` |
  | ETL 留痕列 | `_etl_time` DATETIME | `ETL_TIME` TIMESTAMP（下划线开头会 ORA-00911，故跨库列名不同，属已知差异） |
  | 列类型 | 原样（NUMERIC→DECIMAL） | `VARCHAR→VARCHAR2(n CHAR)`、`CHAR→CHAR(n CHAR)`、`INT→NUMBER(10)`、`BIGINT→NUMBER(19)`、`DECIMAL(p,s)→NUMBER(p,s)`、`TEXT→CLOB`、`DATETIME→TIMESTAMP`；>4000 宽直接 40001 拒。**字符串必须带 `CHAR` 语义**：MySQL 的 `VARCHAR(n)` 按字符计数、Oracle 默认按字节计数，AL32UTF8 下中文一字符 3~4 字节，写成 `VARCHAR2(n)` 会在物化 INSERT 时报 ORA-12899（实测 `PRODUCE_LINE` 声明 2、实际 4 字节即中招） |
  | 建表 | `CREATE TABLE IF NOT EXISTS … ENGINE=InnoDB … utf8mb4` | `CREATE TABLE T (…)`；无 IF NOT EXISTS → 执行前用 `SELECT COUNT(*) FROM user_tables WHERE table_name='T'` 探测，已存在则跳过建表（等价幂等） |
  | 清空 | `` TRUNCATE TABLE `t` `` | `TRUNCATE TABLE T` |
  | 列注释 | 内联 `COMMENT '…'` | 拆成 `COMMENT ON TABLE/COLUMN` 语句 |
  | upsert | `ON DUPLICATE KEY UPDATE` | **一期拒绝**（需 MERGE INTO，未实现），保存期即 40001 提示改用 overwrite/append |
  | 空串语义 | `''` 是空串 | `''` 等价 NULL → `cleanRules` 的 fill 值为空串时保存期 40001，要求填实际占位（如 `-`） |
  | 未接入类型 | — | `postgresql` 等按方言层不支持 → 40001（不再静默按 MySQL 生成） |


**模型生命周期与建表（v1.13 / V11 一期）**：物理表结构只有建模一个出口，任务不再建表（任务侧改造在二期）。

- 状态机：`status ∈ draft | online | offline`。`createType=ddl` 新建默认 **draft**（草稿：可反复改字段，不能建表、不能被指标/任务引用）；`createType=reference` 仍默认 `online`（引用已有物理表，平台不建也不删，无危险动作）。启用 = `PUT {status:'online'}`，启用时校验「至少一列 + 表名合法」。
- 建表留痕字段（新增列，`init.js` 自动补可空列，无需人工迁移）：`tableStatus ∈ none | created | exists | failed`、`tableMsg`（失败时存原始 ORA-/1146 报错，界面可看）、`tableAt`。`reference` 恒为 `exists`；`ddl` 初始 `none`，点「生成表」后 `created`/`failed`。
- `POST /metric-models/:id/create-table`：仅 `createType=ddl` 且 `status=online` 可调，否则 40001。DDL 由方言层 `buildDdl` 生成（MySQL `CREATE TABLE IF NOT EXISTS ... utf8mb4`；Oracle 无 IF NOT EXISTS → 先探 `user_tables`，已存在即视为幂等成功并回 `existed:true`），经 engine `/sql/exec` 真执行；`DB_DRIVER≠mysql` 时 40001（内存模式不发起真实执行）。响应 `{tableStatus, tableMsg, tableAt, ddl, executed}`，`executed=false` 表示库里已建好、本次只补状态。
- `DELETE /metric-models/:id?dropTable=true`（缺省 false）：默认只软删模型、**不动物理表**。只有「平台建的表」（`createType=ddl` 且 `tableStatus=created`）允许 `dropTable=true`；`reference` 传 true → **40001 拒绝**（引用表不归平台所有，平台永远不 DROP——这条是硬闸门，不依赖前端隐藏按钮）。删除前照旧挡引用（下有指标/任务 → 40903/40902 语义）。DROP 失败不阻断软删，但把报错回给前端（`dropped:false, dropMsg`），避免"表还在、模型没了"变成无人知晓的孤儿表。
- 引擎侧配套：`/sql/exec` 语句白名单新增 `DROP TABLE`——仅单语句、单表、禁止 `CASCADE`/`PURGE`/多表逗号尾巴（见 `databridge-engine/api/v1/sql.go` 与 `sql_test.go`）；仍受 `X-Engine-Token` 与标识符白名单约束。

**指标广场与维度取值（v1.14 / V11 二期）**：指标的管理入口从表格改成「按域浏览的广场」，并把「维度候选值 + 码值业务名」补进问数链路（治的是「用户问华东、库里存 01，LLM 只能猜」这类命中问题）。

_A. 广场聚合（只读，不改 `/metrics` 既有分页契约）_

- `GET /metrics/plaza?domainId=&type=&status=&keyword=&limit=500` → `{domains:[{id,name,code,path,total,items:[卡片]}], total, truncated}`。
- 卡片字段：`{id,code,name,alias,type,status,unit,dataFormat,caliber,owner,modelId,modelName,datasourceId,datasourceName,domainId,referencedBy,hot7d,updatedAt}`。`referencedBy` ＝被多少指标当子依赖引用（dep 表 count），`hot7d` ＝近 7 天 query_log 命中次数（零额外查询，来自已有埋点）。`datasourceId/datasourceName`（v1.15 补）＝该指标取数模型所在数据源，广场「勾指标建宽表」用它当场拦下跨数据源的勾选（宽表要求同源，见 1.15 §A），不等保存期才报错。
- 分组口径：**按根域分节**；传 `domainId` 时该域**含全部子孙域**聚合成一节（树形域的实际用法）。节内排序 `hot7d desc → updatedAt desc`。
- `status` 缺省只回 `online`（广场=上架目录）；显式传 `draft`/`offline`/`all` 才出现草稿与下架卡片，界面须标注「草稿不可被引用」。
- 不分页：卡片流按域分节，分页会打断分组；`limit` 上限 500，超出回 `truncated:true`（界面提示改用搜索或选域）。

_B. 从表批量生成指标_

- `POST /metrics/batch`，body `{items:[{code,name,alias?,domainId,modelId,measureColumn,agg,timeColumn?,filterSql?,unit?,dataFormat?,caliber?,status}]}`，单次 ≤50 条。
- **逐条走既有 `createMetric` 校验器**（语法探针/聚合规则/循环/跨源/草稿模型闸门一个都不绕），返回 `{results:[{index,code,ok,id?,message?}], created, failed}`；HTTP 恒 200——部分失败不是接口失败，前端按条显示红行。无事务、不回滚已成功条。
- 默认命名口径（界面预填、允许逐条改）：`code = 域编码_列名`、`name = 列业务名 || 列名`、`agg` 取列的 `aggDefault`（无则 sum/c count 按类型推）。界面**不许静默改名**，撞码就报错给人看。
- 不做「就地建模型」的复合接口：先 `POST /metric-models`（`createType=reference`）登记，再批量建指标——职责单一，一期的草稿模型闸门与 40904 撞表判定自动复用。

_C. 维度取值档案 + 码值字典（一张表两种来源，别做成两个概念）_

- 新表 `databridge_metric_dimvalue`（`init.js` 自动建）：`id(mdv-，startId 19000)`、`model_id`、`column_name`、`value VARCHAR(191)`、`label VARCHAR(191) NOT NULL DEFAULT ''`、`hits BIGINT`、`source`（`auto` 探查 / `manual` 人工补录）、`stale`（本次探查没再见到该值）、`profiled_at`；唯一键 `(model_id, column_name, value)`。
- `POST /metric-models/:id/profile-dimensions`，body `{columns?:string[], topN?=50, distinctGuard?=200, timeColumn?/timePreset?}`：经 engine `/sql/query` **真查**目标库，SQL 一律由方言层新方法 `dimProfileSql` 生成（MySQL `GROUP BY col ORDER BY COUNT(*) DESC LIMIT n`；Oracle 用 `SELECT * FROM (…) WHERE ROWNUM<=n` 嵌套，与既有限行口径一致）。
  - 先算基数：`COUNT(DISTINCT col) > distinctGuard` → 该列**不取值**，只回 `highCardinality:true`（防把用户ID/时间戳灌进 prompt，也防大表 GROUP BY 压库）。
  - 只覆盖 `source=auto` 的行，**已登记的 `label` 按 (model,column,value) 保留**；库里已消失的旧值置 `stale:true` 不删（历史数据仍可被引用）。
  - 响应 `{columns:[{columnName,highCardinality,distinctCount,values:[{value,label,hits,source,stale}]}], profiledAt}`；`DB_DRIVER≠mysql` → 40001（内存模式不发起真实执行，与 create-table 同口径）。
- `GET /metric-models/:id/dimension-values?columnName=&keyword=`：只读档案（界面/下拉），不打库。
- `PUT /metric-models/:id/dimension-values`，body `{columnName, values:[{value,label}]}`：登记「库里是 01、业务叫华东」。档案里没有的 value 允许新增并记 `source=manual`——这是"探查没覆盖但业务知道"的补录通道。
- `DELETE /metric-models/:id/dimension-values?columnName=`：清该列档案。

_D. 候选值进 prompt 与解析后值校正_

- 系统配置新增两项：`chat.dimValuePrompt`（`0|1`，**默认 0 关**）、`chat.dimValueTopN`（默认 20）。默认关的理由：候选值是真实业务数据，进 prompt＝数据出境边界，须按模型/环境显式打开（沿用 apiKey 掩码那套「默认可信最小」口径）。
- 开关打开时：`metricKnowledge.buildIndex` 给维度列附 `values`，`buildSchemaSection` 的维度行从 `- 地区(别名:region, 类型:维度)` 变成 `- 地区(别名:region, 类型:维度, 取值:01=华东、02=华南…（共4）)`；条数受 `chat.dimValueTopN` 截断并标注「另有 M 种未列出」。
- **值校正发生在解析之后、编译之前**：`parseM2Sql(tokenSql, refs, dimValues)` 新增第 3 参（缺省 `undefined`＝行为完全不变，老调用零风险）。规则：过滤 literal 若不是该列档案里的真实 `value`，但能按 `label` 精确/大小写不敏感/去空白匹配到，就换成真实 `value`；`IN` 列表逐元素处理；时间列、数值比较（`>=` 等）不校正。
- 响应与审计：`{corrections:[{column,from,to}]}`，问数答案卡下方界面显示「已按字典把 华东→01」；未命中档案的值原样保留并记入 query_log，作为「待补录码值」的治理线索。
- 红线：占位 token 内**绝不嵌原始值**（沿用 `@COL(n)@` 注册表写法，历史上嵌列名导致过二次替换污染）；探查/校正涉及的标识符全过白名单；两条新 SQL 属方言差异，只能加进 `src/utils/dialect.js`（红线 9）。

**指标宽表物表（v1.15 / V11 三期）**：任务不再自己建表，目标必须是建模里已存在的表；多个模型的指标按**时间粒度对齐**横向拼成一张宽表（行列转换不在本模块——已由数据开发 dataflow 的 `pivot` 节点承担）。

_A. 任务形态：两种对齐模式，按 `align` 显式区分_

- `align = 'model'`（缺省，等价现状）：全部指标必须同挂 `sourceModelId`，可带任意非时间维度分组。**存量任务不受影响**（缺 `align` 字段按 `model` 处理）。
- `align = 'time'`（时间宽表）：指标**可以来自同一数据源下的多个模型**；此时 `dimensionColumnIds` 必须为空（40001 提示"时间宽表只按时间对齐，需要非时间维度请改用同模型模式"）——非时间维度的跨表对齐需要先有"同维度映射"，本期刻意不做，避免静默错算。
- 每个源模型生成一个子查询：`SELECT <截断后时间> AS stat_period, <各指标表达式> FROM <该模型物理表> t WHERE <时间窗> [AND <过滤>] GROUP BY <同一个截断表达式>`（**不写 `GROUP BY 1`/别名**：Oracle 不支持）；模型间用**时间全集再 LEFT JOIN** 拼接——`SELECT stat_period FROM (子查询1) UNION SELECT stat_period FROM (子查询2)` 作基表（UNION 天然去重；各子查询指标个数不同，所以 UNION 只取对齐键这一列），再 `LEFT JOIN` 各子查询。**不以某个表为基准 LEFT JOIN**——后者会在基准表当期无数据时整行丢失。MySQL 5.7 无 `FULL OUTER JOIN`，故两库统一这一形状。外层选择对齐键必须写成 `u.stat_period`（基表与各子查询都有同名列，不限定会 1052 ambiguous）。
- 时间列别名固定 `stat_period`（rename 规则只对**时间列**生效，可改它的名字；它是宽表唯一的对齐键与 upsert 主键）。`fill` 规则在时间宽表下 40001 拒绝（没有可填充的维度列）；rename 非时间列同样 40001 拒绝（会静默产出用不上的列）。
- 每个分组的时间列取自该组指标的 `defineParams.timeColumn`／模型时间列；同模型内指标时间列不一致 → 40001（对齐不了）。全部指标必须同数据源，且与 `targetDatasourceId` 一致（单连接红线，沿用 1.12）。

_B. 粒度：只能向粗对齐，禁止向细拆_

- 指标新增 `defineParams.timeGrain ∈ day|week|month|quarter|year`（缺省 `day`，老指标按 day 处理，行为不变）＝该指标的源数据最细可分辨粒度。
- 任务新增 `timeGrain`（`align='time'` 时必填）＝目标宽表粒度，**必须 ≥ 所有参与指标的最粗粒度**；指定得更细时保存期 40001，报文明确写"指标 X/Y 最粗只到 month，目标粒度不得低于 month"。理由：日→月是再聚合（正确），月→日是无中生有（会把同一值重复计到当月每天，静默错算）。
- 截断只在方言层做：`dl.dateTrunc(expr, grain)`——MySQL `DATE_FORMAT(x,'%Y-%m-%d')` / `YEARWEEK(x,3)` / `DATE_FORMAT(x,'%Y-%m')` / `CONCAT(YEAR(x),'-Q',QUARTER(x))` / `YEAR(x)`；Oracle `TO_CHAR(x,'YYYY-MM-DD')` / `'IYYY-IW'` / `'YYYY-MM'` / `'YYYY-"Q"Q'` / `'YYYY'`。时间窗过滤仍按各模型原时间列（`dl.timeFilter`），截断只发生在分组键上。

_C. 目标表：建模是唯一权威，缺列只报错_

- `align` 任一模式下，新建/编辑任务都要求 `targetModelId` 指向**已启用**模型（草稿→40001、物理表 `tableStatus=failed`→40001）；目标数据源锁定为该模型的数据源（与指标同源，三个方向必须一致）。`targetTable` 在 Joi 层由必填改为可空（给了 `targetModelId` 就以模型的 `tableName` 为准）；两者都不给 → 40001「请选目标建模表，或手工指定 targetTable 走旧的自动建表模式」。
- 保存期做结构比对（`validateTargetModelShape`，列名按大小写不敏感比对）：宽表需要的列（`stat_period` 或各维度 + 每个指标列）不在目标模型字段里 → **40001，message 逐条点名列名与建议类型**；类型族不兼容（把 `DECIMAL` 指标写进 `VARCHAR` 列等，按 `VARCHAR/CHAR/TEXT=str`、`INT/BIGINT/DECIMAL=num`、`DATE/DATETIME/TIMESTAMP=date` 三类判）→ 40001。**结构化清单只走 `target-schema`**（错误信封带不了额外字段），界面据此红字提示并给「去建模页补列」直达（`/metric/models?columnsFor=<mdl-id>` 自动打开字段弹窗）。**任务一律不自动 `ALTER`、不自动建表**（放开就等于表结构权威又漏回任务侧）。
- 留痕列按目标表实际列「有则写、无则跳」：`targetModelId` 存在时在模型字段里按大小写不敏感找方言的 `etlColumn`（`_etl_time`/`ETL_TIME`），找不到就不出现在 INSERT 列表、也不出现在 `ON DUPLICATE KEY UPDATE` / `MERGE ... UPDATE SET` 尾巴里（否则每次运行都撞 Unknown column / ORA-00904）。自动建表的存量任务始终带。
- 兼容：`targetModelId` 为空的**存量任务**继续走二期"自动建表 + `_etl_time` 留痕"行为（不迁移历史资产）；新任务在界面里默认只能选建模表（弹窗保留「自动建表（存量任务）」开关）。
- `POST /metric-tasks/target-schema` 回显增补 `align`、`timeGrain`、`groups:[{modelId,modelName,fromTable,timeColumn,metrics[]}]`、`targetModel:{id,name,tableStatus}|null`、`matched:boolean`、`missingColumns:[{name,kind,suggestType}]`、`mismatchColumns:[{name,kind,expected,actual}]`，`primaryKeys` 在时间宽表下是 `[stat_period]`，`insertSql` 可为 `MERGE INTO` 开头；界面只照实渲染不另作推断。`POST /metric-tasks/preview` 同步回 `align/timeGrain/statCol/fromTables[]`。
- 落库：`databridge_metric_task` 新增 `align_mode`（`model|time`，缺省 `model`）与 `time_grain`（缺省空）两列；旧库启动时由 `db/init.js` 自动 `ADD COLUMN ... NULL` 补齐，历史行读出来是 `null` → 按 `model` 处理（行为不变）。
- 建模页配套（同属 §C 的权威口径）：`buildDdl` 的**度量列改为 `NULL`**（维度/时间/主键列仍 `NOT NULL`）。全 NOT NULL 的 ADS 表会让宽表物化在第一个空期次整条失败（MySQL 1048 / Oracle ORA-01400），而"当期没数"本来就该落 NULL。

_D. 空值语义与 Oracle 幂等_

- 宽表的指标列由 `DEFAULT 0 NOT NULL` 改为**允许 NULL**（自动建表与建模表都按这个口径校验）：某维度组合当期没数应落 `NULL`，`0` 会被下游读成"真的是零"。展示层由指标 `dataFormat` 决定（空值显示 `-`）。不回改已建物表的既有列（要改得去建模页/库里改）。
- Oracle 目标不再在保存期拒绝 `upsert`：`supports` 位由 `upsertOnDuplicate` 改为通用的 `upsert`，幂等语句统一由方言层 `dl.upsertStatement({table, columns, keys, selectSql, updateCols, etlColumn})` 产出——MySQL 出 `INSERT ... ON DUPLICATE KEY UPDATE col = VALUES(col), <etl> = NOW()`，Oracle 出 `MERGE INTO <目标> s USING (<本次 SELECT>) d ON (<全部主键>) WHEN MATCHED THEN UPDATE SET ... WHEN NOT MATCHED THEN INSERT (...) VALUES (d....)`（`keys` 供 Oracle 的 ON 子句，MySQL 忽略；`etlColumn` 为空串时两分支都不写留痕列；UPDATE 分支不含主键列，Oracle 禁止更新 ON 列）。**Oracle 的 `SYSDATE`/`NOW()` 必须写成 `<nowExpr> AS <etlColumn>`**：MERGE 的 INSERT 分支要按 `d.ETL_TIME` 引用它，无别名列在 Oracle 上直接 ORA-00904（真库踩过）。
- engine `/sql/exec` 白名单同版扩两个动词：`MERGE INTO`（首关键字匹配，正文含 ` DELETE ` 一律拒，只放行 UPDATE+INSERT 两分支）与 `COMMENT ON`（Oracle 无内联 COMMENT，建模「生成表」把表/列注释拆成 `COMMENT ON` 随建表一批下发；此前被白名单挡掉，导致 **v1.13 的「界面建表」在 Oracle 上从来没成功过一次**——整批语句先过校验，一条不过就全部不执行，所以连 CREATE 都没落下去）。DELETE/UPDATE/GRANT/DROP USER 仍一律 40001。



**建模分层树（v1.16 / V11 四期）**：建模页左侧一棵「分层 → 分类」树用于快速定位建模。分类是带描述、可建可删的归组节点，模型**单归属**一个分类；分层根节点由 `LAYERS` 常量虚拟化生成，**不落库、不可增删改名**——`layer` 是承重字段（参与物理表命名 `域前缀_分层_名称`、DDL 表注释、首页看板分组、批量建指标默认值），开放成用户可编辑节点会让命名规则漂移并打脸既有回归断言。

_A. 分类实体：全局按层，与指标域正交_

- 新表 `databridge_metric_model_category`（`mcat-`）：`name`（≤64，**同层内**大小写不敏感唯一，重名 40001）、`layer`（∈ `ODS|DIM|DWD|DWS|ADS`，非法 40001；**创建后不可修改**，40001 提示"需要换层请新建分类再批量归类"——分类的 layer 就是它在树上的挂载位置，跨层改会把成员挂到不属于它的层下）、`description`（≤512，分类口径说明，界面节点副标题与 tooltip 用它）、`sort`（int，同层内排序）、软删 `del_flag`。
- 分类**只属于一个分层，不隶属指标域**：树＝`分层根 → 分类`，`domain_id` 那条业务轴原样不动，建模页两轴叠加筛选（点树节点写入 `layer`/`categoryId` 查询条件，右侧表格的域/数据源/关键字筛选照常可用）。这样规避了 域→层→分类 三层嵌套的一致性约束，也不与 v1.14 指标广场「按根域分节」的导航口径抢职责。
- 模型单归属：`databridge_metric_model.category_id`（`VARCHAR(64) NOT NULL DEFAULT ''`，空串＝未分类）。旧库由 `db/init.js` 自动 `ADD COLUMN ... NULL` 补列，历史行读回是 `null` → 服务端**读时归一成 `''`**（与 `tableStatus` 同款兜底），界面不会拿到 `undefined`。一个模型只能在一个分类里，节点计数因此不会重影。
  - 已知形态差（与 `table_status` 同一坑，不影响功能）：`init.js` 的补列一律拼 `NULL`、字符串列走兜底 `VARCHAR(255)`，所以**在旧库上自动补出来的 `category_id` 是 `VARCHAR(255) NULL`，与新库 schema 的 `VARCHAR(64) NOT NULL DEFAULT ''` 不同形**；语义由读时归一兜住。要在生产上收敛成与 schema 一致，人工执行一次 `ALTER TABLE databridge_metric_model MODIFY category_id VARCHAR(64) NOT NULL DEFAULT ''` 并 `UPDATE ... SET category_id='' WHERE category_id IS NULL`（可重复执行，不改任何业务行为）。

_B. 树、筛选与归类_

- `GET /metric-model-categories/tree`：回 `{total, layers:[{layer, label(中文), modelCount, uncategorized, children:[{id, name, layer, description, sort, modelCount}]}]}`。`total`＝**未删除分类节点总数**（不是模型数，界面用它做「已建 N 个分类」的一句话说明）。**5 个分层根恒定出现**（一个分类都没有也回 `children:[]`、`modelCount:0`，界面无需兜底空层）；`children` 按 `sort:asc` 再 `createdAt:asc`；`uncategorized`＝该层下 `category_id` 为空的模型数，界面把它渲染成分层下的「未分类」子节点，点它＝`?layer=DWD&categoryId=none`。计数口径＝**全量未删除模型**，不随右侧筛选变化（避免"点了节点计数还在跳"的理解成本）。**不另开 `GET /metric-model-categories` 平铺列表**——分类的列表数据一律从 tree 的 `children` 取，少一个真源。
- 分类 CRUD：`POST /metric-model-categories`、`PUT /metric-model-categories/:id`（只收 `name/description/sort`；**请求体只要带 `layer` 键就 40001**，即使值与原 layer 相同也不放行——「不可改」的口径由代码路径保证，不靠值比较，报错文案直接给可执行动作"要换层请新建分类再批量归类"）、`DELETE /metric-model-categories/:id`。删除走**自动降级**语义：软删分类并把名下模型的 `category_id` 置空，返回 `{id, deleted:true, movedModels:N}`，界面二次确认文案直接用 `movedModels` 报数（不做 40902 式禁删——分类不是资产容器，那条闸门是指标域专属）。
- 模型列表新增筛选 `categoryId`：`?categoryId=mcat-1` 精确；`?categoryId=none` 取该范围内未分类的模型。`none` 不是 id 值，服务端转成「`category_id` 为空」的谓词（内存/MySQL 两驱动同语义，SQL 表达不了的谓词走 sqlStore 既有的整表回退，管理后台量级下开销可忽略）。
- 批量归类：`POST /metric-model-categories/assign`，body `{categoryId:'mcat-1'|'', modelIds:[...]}`（`modelIds` ≤500，空数组合法并回 `{results:[], assigned:0, failed:0}`）——空串＝移出回未分类。逐条校验「模型存在未删 / 分类存在未删 / **分类.layer === 模型.layer**」，跨层的那几条**不整批失败**，落进 `{results:[{id, ok, message?}], assigned, failed}` 且 HTTP 恒 200（与 v1.14 `POST /metrics/batch` 同形）：列表勾 20 个模型归到一个分类，遇到 2 个跨层的能得到明确点名，而不是全批回滚重来。
- 模型创建/编辑收 `categoryId`（可空串）：`createModel`/`updateModel` 走 40001 硬拒（存在性 + 同层，单个动作没有"部分成功"可言）；`PUT /metric-models/:id` 可改列白名单加 `categoryId`。**编辑模型时把 `layer` 改了又没同时给新 `categoryId` → 40001**（原分类按层成立，模型换了层就属于"分类不属于它"的状态；这里显式拒绝、不静默清空，让调用方二选一：一起传新分类，或传 `categoryId:''` 主动回未分类）。
- 两个口径由界面依赖，契约在此钉住：① **模型总数没有独立字段**，「共 M 个建模」＝ `sum(layers[].modelCount)`（5 个根互斥且覆盖全部未删模型，求和即全量，不必再加一个可能与其他计数打架的字段）；② `categoryId=none` **不带 `layer`** 时筛选合法（＝跨层全局未分类），但树上没有对应的跨层节点——界面把它归到「全部模型」高亮 + 一条「未分类」筛选徽标/清除按钮说明，不假装选中某个分层。

_C. 边界与不做什么_

- 任何分类操作（增删改、归类、降级）**只动元数据，不产一句 DDL、不碰物理表**（与红线 12 同源：表结构权威在建模与库侧）。
- 指标、任务、广场一律不感知分类，本期改动对 v1.14/v1.15 零影响；唯一共享面是 `queryModels` 多了 `categoryId` 过滤。
- 不做：分类多级嵌套（先验证 层→分类 两级的归组价值）、树内直接展示模型叶子（模型行的操作按钮塞不进树节点）、分类跨层搬移、按分类做权限隔离。

**编码占用事前校验（v1.17）**：批量向导里「编码自动带出默认值 → 看有没有人用过 → 人工加后缀」这条动作链的事前那一环。此前只有提交后才逐条报错，用户要在 50 行的表格里点完才知道哪几条撞码。

- `GET /metrics/code-check?codes=a,b,c`（JWT，整组 `/metrics*` 一致）→ `{items:[{code, available:boolean, reason?, takenBy?}]}`。`codes` 逗号分隔、**单次 ≤50 个**（超出 40001，与 `POST /metrics/batch` 的 50 条同口径）；**空串/缺省是合法的空列表**，回 `{items:[]}`（界面进第②步时一行都还没填也不用先拼参数）。返回**按请求顺序逐项回显**（重复的 code 也按出现次数各回一项），前端按 `code` 建索引即可。
- `reason` 三值，**优先级 invalid > taken > duplicate-in-request**（一个 code 只给一个原因，因为保存期本来也是逐条挡）：
  - `invalid`：不匹配 `^[a-z][a-z0-9_]{2,63}$`（与 `CODE_PATTERN` 同一个常量），含空串。
  - `taken`：已被别的指标占用，带 `takenBy:{id,name,status,deleted}`。**编码终身制**——`uk_metricmetric_code` 是全表唯一键、软删行照样占位，服务层判定也显式「含已删指标」，所以 `deleted:true` 表示**占用者是一条已删除的指标，编码同样不可复用**（界面必须把这句写给人看，否则用户会以为删掉就能重用）。
  - `duplicate-in-request`：同一个请求里这个 code 出现了 ≥2 次（勾了两列同名度量、或手工复制粘贴）——它此刻在库里可能谁都没占，但提交必被逐条拒，所以**每一次出现都标红**，而不是只标后出现的那条。
- **校验口径与保存期同源（契约级要求）**：判定只有一个实现——`metric.service.js` 的 `findCodeOccupant()`（全表含软删）+ `inspectCode()`（格式），`validateMetric()` 与 `checkCodes()` 都调它们。前端**不许另写一套**占用判定（连"本地比对已有编码列表"都不算数，那只是一层缓存展示），也不许把 `code-check` 当许可证用：它只是提前预告，**权威永远是保存期**（并发下别人先建了同码，`POST /metrics` 一样 40001）。
- 一次请求**只读一次全表**（`metricRepository.list()` 后逐项比对），不是 N 次 `WHERE code=?`——50 个码与 1 个码同价，前端可以放心按批问、改动防抖重查。
- 界面配套（`BatchMetricModal.vue` 第②步，非契约强制）：进入第②步全量查一次、其后只有**变化过的 code** 进 500ms 防抖重查（不整表刷）；冲突行输入框标红 + 行下小字说明占用者（名称/编码、是否已删除）；「一键补后缀」按钮按 `_2`、`_3`… 递增直到不冲突——**只用当前批内已知的占用集合算后缀，不自动改、点了才改**，补完立刻复查一次，并提示"补完请自查名称是否需要跟着改"（后缀只修编码，指标名可能仍要人工区分）；存在冲突行时「生成指标」不禁用而是弹二次确认（"仍有 N 行编码冲突，提交会被后端逐条拒绝"），拦到那一步就够，不替后端下结论。
- 回归：`deploy/tests/test-metric-base.js` 的 `== 编码占用事前校验 ==` 段（含「真的先建后删再查」这条——软删占位必须用真实 DELETE 走出来，不许插行伪造）。

**批量派生（v1.18）**：把「同一个原子指标下逐个手工建派生指标」这件重复事并入既有批量接口。不新开 `POST /metrics/batch-derived`——批量接口的三条语义（≤50、逐条走单条校验器、部分成功回 200）已经都在，缺的只是「item 只能表达原子形态」这一条。

- `POST /metrics/batch` 的 item 扩成**两种形态，同一批可混发**：
  - **形态 A（扁平原子，v1.14 原样）**：`{code,name,domainId,modelId,measureColumn,agg,timeColumn?,filterSql?}`，服务端折算成 `defineType:'MEASURE'`。判别依据：不带 `defineType` 也不带 `defineParams`。
  - **形态 B（单条契约形态，v1.18 新增）**：item 直接带 `defineType` 和/或 `defineParams`，服务端把 `defineType/defineParams/expr` **原样透传**给 `createMetric`，不折算、不补字段——语义校验（基底存在、派生维度越界、`filterSql` 探针、循环、跨源）与单条创建是同一份代码。批量派生走的就是这条：
    `{code,name,domainId,defineType:'METRIC',defineParams:{baseMetricId:'<基底 code>',dimensions:['region'],filterSql?}}`
- **`baseMetricId` 填基底的 code 不是 id**（字段名带 Id 是历史遗留，见 1.12 DERIVED 口径）；`expr` 可留空，DERIVED 由服务端补成 `${基底code}`。
- **形态 B 的结构检查是报文级的，整批 40001**（不塞进逐条 results）：`defineType` 出现则必须 ∈ `MEASURE|FIELD|METRIC`，`defineParams` 出现则必须是对象。报错信息带 `items[i]` 下标与两种形态各要什么——结构错了 50 条一起错，逐条回显只会让人对着 50 行同一句话数。形态 A 的 `modelId/measureColumn/agg` 同样在报文级判（缺任一 → 40001 点名下标），不再靠 `createMetric` 事后回 50 条同样的错。
- `status` 缺省 `'online'` 对两种形态同样生效；其余可选公共字段（`alias/unit/dataFormat/caliber/owner/remark`）两种形态都收。
- **命名模板在接口层不存在（契约级要求）**：`base_by_region` 这种 code、`按区域分…` 这种 name 全是**界面展开时算好的预填**，服务端只收最终值、一个字符都不替用户改。把模板放服务端会让「改了默认命名规则」变成发版动作，而它本来只是向导里一个输入框。
- 上限、返回体、顺序执行、无事务、HTTP 恒 200 全部沿用 v1.14，不另立口径（顺序执行对派生同样有意义：B 形态可以引用同批 A 形态刚建出来的基底）。
- 界面配套（`BatchDerivedModal.vue`，非契约强制）：三步——①选基底指标（只给 online 原子指标）+ 展开方式：**按维度**（列基底模型的角色∈{维度,时间} 的列多选，一列一条 `dimensions:[col]`）/ **按码值**（选一维度列，读该列取值档案（契约 1.14 C），一值一条 `filterSql=t.col='value'`）；②预览 N 条可逐条改 code/name/维度/过滤，复用 v1.17 的 code-check 标红与「一键补后缀」；③逐条结果与「重新提交失败项」。码值场景的 code 后缀取**档案 value 的 slug**（`01`、`east`），不取中文 label——label 只是业务别名，落进编码会把 `^[a-z][a-z0-9_]{2,63}$` 打成非法。
- 回归：`deploy/tests/test-metric-batch-derived.js`（形态 B 三态：按维度成功、基底传 id 逐条拒、同批混发 A+B；形态非法整批 40001 且不产生任何已建条目）。

**路由**：

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/metric-dashboard` | 首页概览：域/模型/指标计数（按类型/状态/分层分组）、任务近 24h 运行统计与成功率、近 7d 问数量与失败数、hotMetrics Top10 |
| GET/POST | `/metric-domains`；GET `/metric-domains/tree`；PUT/DELETE `/metric-domains/:id` | 指标域树（`dom-`；删除撞 40902；code `^[a-z][a-z0-9_]{1,30}$` 兼建表前缀） |
| GET/POST | `/metric-models`（筛选 domainId/layer/datasourceId/**status**/**categoryId**（`none`＝未分类，v1.16）/keyword）；GET/PUT/DELETE `/metric-models/:id` | 模型（`mdl-`；createType=`reference`\|`ddl`；列表行含 `status`/`tableStatus`/`tableMsg`/`tableAt`，`status` 可按 draft\|online\|offline 筛；详情含 columns[{columnName,bizName,dataType,role:dimension\|time\|measure,aggDefault}]，v1.16 起另含 `categoryId`（空串＝未分类，旧行 NULL 读时归一））。**dataType 服务端归一**：一律收成 MySQL 风格规范串（`varchar`→`VARCHAR(64)`、`VARCHAR2(58)`→`VARCHAR(58)`、`NUMBER`→`DECIMAL(18,4)`、`NUMBER(10)`→`DECIMAL(10,0)`、`timestamp(6)`→`TIMESTAMP`、`CLOB`→`TEXT`），目录外的冷门写法兜底成 `VARCHAR(64)` 而非报错（免得引用表被源库类型卡死）；长度/精度超出目标库上限（oracle VARCHAR2 4000、NUMBER 精度 38）按 40001 拒绝 |
| GET | `/metric-model-categories/tree` | 建模分层树（v1.16）：`{total, layers[5]{layer,label,modelCount,uncategorized,children[{id,name,layer,description,sort,modelCount}]}}`，5 个分层根恒定出现，见上方 A/B 节 |
| POST/PUT/DELETE | `/metric-model-categories[/:id]`；POST `/metric-model-categories/assign` | 分类（`mcat-`）增/改（只 `name/description/sort`，`layer` 创建后不可改）/删（软删＋名下模型自动降级未分类，回 `movedModels`）；assign＝批量归类 `{categoryId:'', modelIds[]}`，跨层逐条点名不整批失败（HTTP 恒 200）。分类操作零 DDL |
| GET | `/metric-models/column-types` | 字段类型族目录（方言层产物，界面下拉唯一来源）：`{mysql:[...], oracle:[...]}`，每项 `{family,label(中文),rendered(该方言真实类型名),hasLength,hasScale,defaultLength,defaultPrecision,defaultScale,maxLength}` |
| POST | `/metric-models/preview-ddl` | 列定义 → CREATE TABLE SQL 回显（不执行；表名=域前缀+分层+名称，撞库 40904）。可传 `datasourceId` 决定 DDL 方言，响应回 `dialect`；不传按 mysql。`name` 与 `tableName` **至少给一个**（给了 tableName 以它为准，否则按 name 拼表名；两者同传不报错） |
| POST | `/metric-models` | `createType=reference` 必须给 `tableName`（已有物理表）；`createType=ddl` 可留空，服务端按「域前缀_分层_名称」自动命名（与 preview-ddl 同口径） |
| POST | `/metric-models/:id/create-table` | 生成表（v1.13）：仅 `createType=ddl` + `status=online`，方言层出 DDL 经 engine 执行；幂等（Oracle 先探 `user_tables`）。返回 `{tableStatus, tableMsg, tableAt, ddl, executed}`；失败也落 `tableStatus=failed` + 原始报错供界面展示与重试 |
| DELETE | `/metric-models/:id?dropTable=true` | 删除模型（默认只软删）。`dropTable=true` 仅当 `createType=ddl` 且 `tableStatus=created`；`reference` → 40001（引用表平台永不 DROP）。返回 `{id, deleted:true, dropped, dropMsg?}` |
| GET | `/metrics/plaza` | 指标广场聚合（v1.14）：按根域分节，`domainId` 时含子孙域；只回 online（除非 status=draft/offline/all）；卡片含 `referencedBy`（被引用数）与 `hot7d`（近 7 天问数命中）。见上方 A 节 |
| POST | `/metrics/batch` | 批量生成指标（v1.14；v1.18 起 item 支持两种形态）：`{items:[...]}` ≤50 条，扁平原子形态折算 MEASURE、`defineType/defineParams` 形态原样透传（批量派生用），逐条走单条校验器，返回 `{results:[{index,code,ok,id?/message?}],created,failed}`，HTTP 恒 200；形态本身不合规（缺 modelId/measureColumn/agg、`defineType` 非法、`defineParams` 不是对象）→ 整批 40001 点名下标。见上方 B 节与「批量派生」 |
| GET | `/metrics/code-check?codes=a,b,c` | 编码占用事前校验（v1.17）：≤50 个逗号分隔 code，空列表合法回 `{items:[]}`；逐项回 `{code,available,reason?:invalid\|taken\|duplicate-in-request,takenBy?:{id,name,status,deleted}}`。**判定与保存期同源**（`findCodeOccupant`/`inspectCode` 一份规则），已软删指标同样占位（`takenBy.deleted=true`）。见上方「编码占用事前校验」 |
| POST | `/metric-models/:id/profile-dimensions` | 维度取值探查（v1.14）：真查目标库（engine `/sql/query` + 方言层 `dimProfileSql`），先基数保护后取 topN，保留人工 label、消失值置 stale；`DB_DRIVER≠mysql` → 40001 |
| GET/PUT/DELETE | `/metric-models/:id/dimension-values` | 取值档案读/码值业务名登记/清列（v1.14）。GET 只读库内档案不打源库 |
| GET | `/metric-models/:id/preview` | 前 20 行真实数据（engine `/sql/query`，失败 50201） |
| PUT | `/metric-models/:id` | 只收 `name/layer/tableName/timeColumn/status/remark/categoryId`（v1.16）/`columns`——**域与数据源创建后不可迁移，多传 `domainId`/`datasourceId` 直接 40001**（前端编辑态因此不下发这两个字段）；`categoryId` 必须指向同层未删分类（跨层 40001），传空串＝移出回未分类；ddl 模型改 `columns` 时服务端按目标方言归一并**同步重算留档 `tableDdl`**（`PUT /:id/columns` 同口径） |
| GET/POST | `/metrics`；GET/PUT/DELETE `/metrics/:id` | 指标分页（domainId/type/status/keyword 搜 name/code/alias）；保存即写版本；删除撞 40903 |
| POST | `/metrics/validate` | 草稿校验（语法/聚合规则/循环 40905/维度合法性），返回 `{errors, warnings}`，无副作用 |
| GET | `/metrics/:id/tree` | 子指标展开树（type/expr/model/children，深度 ≤8） |
| GET | `/metrics/:id/lineage` | 双向血缘 `{parents, children}`（LogicFlow 数据，边带引用表达式） |
| POST | `/metrics/:id/preview` | 试跑 `{dateRange, dimensions[], limit}` → `{sql, columns, rows, elapsedMs}`（编译产物真实执行，黄金对照入口） |
| GET/POST | `/metrics/:id/versions`；`/metrics/:id/rollback` | 版本列表（`mver-`）/ 指定版本回滚为新草稿 |
| CRUD | `/metric-tasks`（`mtk-`）；POST `/metric-tasks/:id/run`；GET `/metric-tasks/:id/runs`；POST `/metric-tasks/preview`；POST `/metric-tasks/target-schema` | 清洗汇总任务：sourceModelId/metricIds/dimensionColumnIds/cleanRules/timePreset/target(writeMode ∈ overwrite\|append\|upsert，MySQL 走 ON DUPLICATE、Oracle 走 MERGE INTO)/scheduleCron（格式同 1.2，调度走 Node 现有 scheduler）；执行记录 `mtr-` 含 sqlText/readRows/writeRows/elapsedMs；preview 返回将要执行的语句数组（不落库）。**target-schema 返回目标表结构回显**（同 preview 的入参与校验，不落库不执行）：`{dialect, table, autoCreate, writeMode, primaryKeys[], columns[{name,type,source:维度\|时间\|指标\|留痕,comment}], createSql, insertSql}`——类型由 `buildPlan` + 方言层给权威值，界面「选了哪些字段 → 会建成什么样」直接用它，前端不自行推断。cleanRules 一期支持 filter/fill/rename，**dedup 明确 40001 拒绝**（5.7 无窗口函数，去重放上游同步任务）；同模型模式下全部指标必须同挂源模型（跨模型复合不可物化）；保存即组一次计划生成，配置错误挡在保存期。**v1.15 变更（见上方「指标宽表物表」）**：新增 `align`（`model` 缺省／`time` 时间宽表，允许跨同源模型、`dimensionColumnIds` 必须为空）与 `timeGrain`（`align=time` 必填，只能向粗对齐）；新任务 `targetModelId` 必填且须为已启用模型，缺列/类型不兼容保存期 40001，结构化清单走 target-schema 新增的 `matched`/`missingColumns`/`mismatchColumns`/`targetModel`/`groups`/`align`/`timeGrain` 字段；`targetModelId` 为空的存量任务保留二期自动建表行为；宽表指标列改为允许 NULL；留痕列按目标表实际列有则写无则跳；Oracle 的 `upsert` 由"保存期拒绝"改为走 `MERGE INTO`；任务表新增 `align_mode`/`time_grain` 两列（旧库自动补列） |
| CRUD | `/metric-terms`（`mterm-`）、`/metric-examples`（`mex-`） | LLM 术语与示例问答 few-shot（example={question, m2sql, enabled}） |
| POST | `/metric-chat/ask` | `{question, sessionId?, dateRange?}` → `{status: success\|corrected\|clarify\|failed, answer, value?\|columns?/rows?, m2sql, physicalSql, metricTree（子指标逐层展开并回填 value）, candidates?（clarify 时的候选指标）}`；每次问答落 `mlg-` 日志 |
| GET/POST | `/metric-chat/sessions/:id/history` | 多轮上下文查询/清空（内存态，重启即失） |
| GET | `/metric-logs`（筛选 keyword/result/user/时间段）；POST `/metric-logs/:id/to-example` | 问数审计（滚动 5 万条）；审核转示例（admin） |
| GET/PUT | `/metric-settings` | 系统配置（metric_setting 表，优先于 env）：`llm.baseUrl/llm.model/llm.apiKey/llm.timeoutMs/llm.embed.enabled/llm.embedModel/llm.embed.baseUrl/llm.embed.apiKey`——embedding 可与对话模型不同供应商，`llm.embed.baseUrl/apiKey` 未配置时回落主 `llm.baseUrl/apiKey`（env：LLM_EMBED_BASE_URL/LLM_EMBED_API_KEY）；**v1.14 起共 10 项**，新增 `chat.dimValuePrompt`（`0|1`，默认 `0`；维度候选值/码值是否进问数 prompt——真实业务数据出境，必须显式开）与 `chat.dimValueTopN`（默认 20，prompt 内每列条数上限）（env：`CHAT_DIM_VALUE_PROMPT`/`CHAT_DIM_VALUE_TOPN`）；**apiKey 掩码回显**（`sk-xx***`，仿 docKey 做法），PUT 传空串=保持不变。PUT 请求体为**嵌套形态** `{settings:{llm:{...},chat:{dimValuePrompt:"",dimValueTopN:""}}}`（全局 mongo-sanitize 会把点分键拆嵌套，契约顺势定义嵌套；服务端扁平化为点分 key 后按白名单校验） |

- **对外服务边界**：指标结果对外交付复用 1.9 `/data-apis`（ADS 表/SQL 发布为 API）与 `/ds` runtime（apiKey/白名单/限流/调用日志/swagger/docKey 全套）；本节不提供独立对外查询端点。
- **落库**：`databridge_metric_*` 共 14 张（domain/model/model_column/**model_category**（v1.16）/dimvalue/metric/metric_dep/metric_version/task/task_run/term/example/query_log/setting），mysql 模式启动自动建表（DDL 见 METRIC-DEV §5，utf8mb4 显式）；memory 模式走内存实现。
- **engine 交互**：所有 SQL 执行经第 2 节「通用 SQL 执行接口」，携带 `X-Engine-Token`（见引擎共享密钥）。

**问数对外服务（v1.12 增补，仿 1.9.5 docKey 模式）**：把智能问数发布为外部可调用 API，权限位绑定用户、密钥走 API 头、审计仅 admin。

| 方法 | 路径 | 鉴权 | 说明 |
|------|------|------|------|
| POST | `/chat/ask` | **X-Chat-Key 头**（或 `chatKey` 查询参数，二选一；不要求 JWT） | 请求体同 `/metric-chat/ask`（`{question, sessionId?, dateRange?}`），响应 result 同构（status/answer/value/columns/rows/m2sql/physicalSql/metricTree/candidates/warnings）。错误：key 缺失/无效/权限未开通统一 `401/40102`（防枚举，复用 docKey 语义；`chatKey` 查询参数仅当未带 X-CHAT-KEY 头时生效）；账号被禁用 `401/40105`。每次调用（成败）落 `metric_query_log`，`userName` 为绑定用户并带 `(apikey)` 后缀，`matched.source='chatKey'` |
| GET | `/auth/chat-key` | JWT（本人） | 返回 `{chatAccess, chatKey, updatedAt}`：开通时 chatKey 明文**只回本人**，未开通 chatKey=null |
| POST | `/auth/chat-key/refresh` | JWT（本人） | 本人刷新 key（旧 key 立即失效；未开通 40001） |

- **权限模型**：用户新增 `chatAccess`（布尔，**仅 admin 在用户管理中开通**）+ `chatKey`（`chk-`+32hex，绑定用户）。开通即自动生成（已有则保留），**关闭权限立即清空**——key 生命周期绑定权限位；账号禁用实时失效。`GET/PUT /metric-settings` 之外，`GET /metric-logs`（问数审计）由「登录即可」收紧为**仅 admin（manageMetrics）**，前端问数页「历史」tab 按 admin 显隐。
- **文档中心集成**：swagger.json 固定含「智能问数」分组（`POST /api/v1/chat/ask` 自描述：请求/响应 schema、`ChatKeyAuth` securityScheme、**curl 调用模板**）；文档中心页对已开通用户在 docKey 区下方展示 chatKey（掩码/明文切换/复制/刷新）与问数 curl 模板。
- **用户对象增字段**：`chatAccess: boolean`（列表可见）；`chatKey` 明文不出 `/users*` 接口（toSafeUser 剔除，仅 `/auth/chat-key*` 回本人）。落库列 `databridge_user.chat_access/chat_key/chat_key_updated_at`（启动自动 ALTER 补列）。
- **实施状态（2026-10-08）**：M0~M5 后端全部落地（含 `/metric-chat/ask` 主链路、术语/示例/日志/会话、`/metric-settings` 配置页）。真实联调验收：`deploy/tests/test-metric-chat.js` 真库+真 DeepSeek 全绿（10 问命中 ≥7 为通过线，metricTree 子指标随主指标并入同一次查询后整树回填 value）。

## 2. Go 同步引擎（默认端口 8080，前缀 `/api/v1/engine`）

引擎响应结构（Node 调用，不直接暴露给浏览器）：

```json
{ "code": 0, "message": "success", "data": { } }
```

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/health` | 健康检查 `{ "status": "ok", "runningTasks": 3 }` |
| POST | `/api/v1/engine/tasks/start` | 接收启动指令，拉起 goroutine 模拟同步 |
| POST | `/api/v1/engine/tasks/stop` | 接收停止指令 |
| GET | `/api/v1/engine/tasks` | 当前引擎内运行中任务列表 |
| GET | `/api/v1/engine/tasks/:instanceId` | 单实例模拟状态快照 |
| POST | `/api/v1/engine/sql/query` | 执行单条 SELECT 返回结果集（同步；v1.12 指标中心，见「通用 SQL 执行接口」） |
| POST | `/api/v1/engine/sql/exec` | 依序执行 DDL/DML（界面建表/清洗物化；v1.12，见「通用 SQL 执行接口」） |

### 引擎共享密钥（契约 v1.12 新增，M3 已落地）

env `ENGINE_SHARED_SECRET`（admin/engine 双侧同值；K8s 经 Secret `databridge-db-secret` 注入）。

- 配置后：Node→engine **全部请求**（含 tasks/start、sql/* 等）与 engine→Node 回报（1.4 `/engine/report`、`/engine/logs`）必须携带请求头 `X-Engine-Token: <secret>`，不匹配返回 HTTP 401 + `code: 40101`。
- 未配置（空串）：双侧维持放行并启动时打一条 WARN（平滑过渡期态）；**生产与本地生产测试态禁止空配置长期使用**（METRIC-DEV §12 红线）。
- 上线顺序：先发带空配置兼容的双侧版本 → ConfigMap/Secret 配好同值 → 重启后自动强制；该切换写入 RELEASE.md。对既有回归脚本向后兼容（空配置态不带 token 仍通过）。

### 通用 SQL 执行接口（v1.12 指标中心专用，仅 admin 调用）

```
POST /api/v1/engine/sql/query
  req  { "endpoint": { "id":"ds-1001","type":"mysql","host":"...","port":3306,
                      "username":"...","password":"...","database":"..." },   // 第 5 节同款真实快照
         "sql": "SELECT ...", "limit": 1000, "timeoutSec": 30 }
  resp data { "columns": ["c1","c2"], "rows": [[...]], "rowCount": 20, "elapsedMs": 150 }
  校验：仅允许单条语句且必须以 SELECT 开头（不区分大小写），否则 40001；
        执行失败 HTTP 502 + code 50002（message 透传真实库错误）

POST /api/v1/engine/sql/exec
  req  { "instanceId": "mtr-14900", "endpoint": { ... },
         "statements": ["CREATE TABLE IF NOT EXISTS ...", "TRUNCATE TABLE ...", "INSERT INTO t (c1,c2) SELECT ..."],
         "allowDrop": false,   // v1.13：破坏性动词开闸位，仅「建模删除平台自建表」链路传 true
         "reportUrl": "可选；携带则异步：立即 accepted，完成后按 1.4 ProgressReport 回报" }
  resp（同步）data { "results": [ { "affectedRows": 1200, "elapsedMs": 340 } ] }
  校验：每条语句首关键字 ∈ {CREATE TABLE, TRUNCATE TABLE, INSERT INTO, ALTER TABLE ADD COLUMN, DROP TABLE(v1.13 起，仅 `DROP TABLE [IF EXISTS] <单表>`),
        MERGE INTO(v1.15，正文含 ` DELETE ` 一律拒), COMMENT ON(v1.15，Oracle 建表注释，只写数据字典)}；
        DROP 还必须带 `allowDrop=true`，否则 40001（引擎无状态、判不出调用方意图，故把开关做成显式请求字段）；
        DELETE/UPDATE/GRANT/DROP USER、多表逗号、CASCADE/PURGE 尾巴、分号多语句拼接一律 40001；
        DROP 只服务「建模删除平台自己创建的表」，引用型表在 Node 侧就被挡（见 1.13 模型生命周期）；
        标识符白名单与口令处理同第 5 节（凭据不进日志与回报）；type ∈ {mysql, oracle, sqlserver}；
        SQL Server 的 DROP 表名支持 `[schema].[table]` 方括号写法。
```

`POST /tasks/start` 请求体（Node 下发完整任务快照，引擎无状态依赖）：

```json
{
  "taskId": "task-2001",
  "instanceId": "inst-3001",
  "syncMode": "full",
  "batchSize": 1000,
  "totalRows": 100000,
  "failureRate": 0,
  "incrementalColumn": null,
  "source": { "id": "ds-1001", "type": "oracle", "database": "ORCLPDB1" },
  "target": { "id": "ds-1002", "type": "mysql", "database": "dst" },
  "reportUrl": "http://databridge-admin:3001/api/v1/engine"
}
```

- `failureRate`（0~1）：模拟任务中途失败概率，演示失败态；0 表示必定成功。
- `reportUrl`：引擎回报 Node 的地址（容器内用服务名，本地调试用 `http://127.0.0.1:3001/api/v1/engine`）。

响应：`{ "code": 0, "message": "success", "data": { "accepted": true, "instanceId": "inst-3001" } }`；
同一 `instanceId` 重复下发返回 409 / `code: 40901`（幂等）。

`POST /tasks/stop` 请求体：`{ "instanceId": "inst-3001" }` → `data: { "stopped": true }`；不存在返回 404 / `code: 40401`。

### 引擎模拟行为（Mock 规格）

1. 每个任务一个 goroutine + `context.WithCancel`；停止指令通过 cancel 终止，回报 `stopped`。
2. 按 `batchSize` 分片推进：每 tick（默认 1s，可配置 `MOCK_TICK_MS`）增加一批"已读/已写"行数（写入行数 = 读取行数 × 0.98~1.0 随机），进度 = readRows/totalRows。
3. 每 tick 向 `reportUrl/report` POST 一次进度；日志按批向 `/logs` 批量上报（含 INFO 批次日志；失败时上报 ERROR）。
4. `failureRate > 0` 时随机决定该任务是否失败，失败点也随机；失败后状态回报 `failed` 并带 `message`（mock 错误如 `ORA-01555: snapshot too old (mock)`）。
5. 正常完成后回报 `success`、progress=100，goroutine 退出；增量模式额外回报最终 `currentOffset`（模拟推进 `incrementalColumn` 位点）。
6. **cdc 模式（数据管道）**：请求体带 `pipelineId`、`syncObjects`（表名数组），`totalRows` 忽略。goroutine 无限运行直至 stop：每 tick 模拟捕获一批变更事件（changeRows 累加，每 tick 增量 = 随机 5~80），回报 `currentQps`（10~200 随机游走）、`lagMs`（300~3000 波动，约 2% 概率尖峰到 6000+ 用于触发延迟告警演示）、`cdcPosition`（`SCN=` 起始值按 tick 递增）；`failureRate>0` 时可能中途回报 `failed` + mock 日志（如 `LOGMINER session terminated (mock)`）。停止回报 `stopped`。
7. 内存实现必须走接口（见下），第二阶段替换 Oracle/PG 真实实现时不改 handler/service。

### Go 引擎分层接口（第二阶段替换点）

```go
// internal/repository — 状态存储
type TaskRepository interface {
    Save(ctx context.Context, t *model.MockTask) error
    Get(ctx context.Context, instanceID string) (*model.MockTask, bool)
    List(ctx context.Context) []*model.MockTask
    Remove(ctx context.Context, instanceID string) error
}
// internal/infra/reader / writer — 数据读写（第二阶段换 Oracle 实现）
type Reader interface {
    TotalRows(ctx context.Context) (int64, error)
    ReadBatch(ctx context.Context, batch []map[string]any) (int64, error) // mock: 生成假数据
}
type Writer interface {
    WriteBatch(ctx context.Context, batch []map[string]any) (int64, error)
}
// internal/infra/reporter — 回报 Node
type Reporter interface {
    Report(ctx context.Context, r *dto.ProgressReport) error
    ReportLogs(ctx context.Context, instanceID string, logs []dto.LogItem) error
}
```

Mock 实现：`memRepo`（map+RWMutex）、`mockReader`/`mockWriter`（假数据+延迟）、`httpReporter`（真实 HTTP，指向 Node mock）。

---

## 3. 前端调用约定

- vben-admin v2.8（UI 组件为 ant-design-vue），API 模块放 `src/api/databridge/*.ts`，视图放 `src/views/databridge/*`。
- dev 代理：`/api` → `http://127.0.0.1:3001`（vite proxy 或 `VITE_GLOB_API_URL`）。
- 轮询：任务监控/进度页面用 3s `setInterval` 轮询 `GET /tasks/:id/progress` 与日志接口（Mock 阶段不做 WebSocket）。

## 4. 服务地址与环境变量

| 服务 | 端口 | 关键环境变量 |
|------|------|------|
| databridge-admin (Node) | 3001 | `NODE_ENV`、`PORT`、`ENGINE_BASE_URL`（引擎地址）、`MOCK=true`（跳过 MongoDB 连接）、**`DB_DRIVER`**（`memory` \| `mysql`，默认 `memory`）、`SEED_DEMO`（`true`\|`false`，演示种子开关，缺省 memory=true / mysql=false）、`MYSQL_HOST`/`MYSQL_PORT`/`MYSQL_USER`/`MYSQL_PASSWORD`/`MYSQL_DATABASE`/`MYSQL_CONNECTION_LIMIT`（`DB_DRIVER=mysql` 时生效）、`ORACLE_POOL_MIN`/`ORACLE_POOL_MAX`（Data API/元数据真实查询的 oracle 连接池，按数据源一份，默认 2/10；吞吐≈池上限÷单查询耗时）、`ADMIN_INIT_PASSWORD`（契约 1.11 首次播种 admin 的初始密码，留空随机生成并打日志）、`JWT_SECRET`/`JWT_ACCESS_EXPIRATION_MINUTES`（登录令牌签名与有效期）、`ENGINE_SHARED_SECRET`（v1.12 可选；配置后所有引擎调用带 X-Engine-Token）、`LLM_BASE_URL`/`LLM_API_KEY`/`LLM_MODEL`/`LLM_TIMEOUT_MS`/`LLM_EMBED_ENABLED`/`LLM_EMBED_MODEL`/`LLM_EMBED_BASE_URL`/`LLM_EMBED_API_KEY`（v1.12 指标问数，OpenAI 兼容协议；embedding 端点/密钥未配置时回落主 LLM 值；可被 metric_setting 表覆盖） |
| databridge-engine (Go) | 8080 | `SERVER_PORT`、`NODE_REPORT_URL`、`MOCK_TICK_MS`、`ENGINE_SHARED_SECRET`（v1.12 可选，需与 admin 同值） |
| databridge-web (Vue) | 80(容器)/5173(dev) | `VITE_GLOB_API_URL` |

`DB_DRIVER=mysql` 时管理后端把 11 类实体落到同一 MySQL 库的 `databridge_*` 表
（datasource / sync_task / task_instance / run_log / offset / pipeline / dataflow / data_api /
data_api_call_day / alert_rule / alert_record + `databridge_id_seq` 取号表；契约 1.12 起另有指标中心 `databridge_metric_*` 12 张表，清单见 1.12，同走自动建表/补列机制），
启动时逐表 `CREATE TABLE IF NOT EXISTS`（MySQL 5.7+，逐表显式 `utf8mb4 / utf8mb4_unicode_ci`），
**默认不注入演示种子**（空库起步，见 4.1；`SEED_DEMO=true` 才注入，且仍受「已有数据即跳过」的幂等保护）；
接口路径、出入参结构与错误码与 `DB_DRIVER=memory` 完全一致（契约不变），
差异只有：时间统一按 `YYYY-MM-DDTHH:mm:ss.sssZ` 回显、`POST /datasources/{id,}/test` 对
`type=mysql` 的数据源改为真实建连测试。滑动窗口限流计数、调度器 `lastTriggerAt`、
失败重试排程定时器仍是内存态。表清单与启动步骤见 `node-express-boilerplate/README.md` 第 3.1 节。

### 4.1 演示种子与去 mock 语义（2026-09-22 起生效）

- 演示种子（假数据源/任务/管道/画布/DataAPI/告警等）**仅 `DB_DRIVER=memory` 注入**；`DB_DRIVER=mysql` 启动为空库起步，接口返回的全部是用户真实配置与真实执行数据。`SEED_DEMO=true` 可显式覆盖（特殊调试用）。
- 历史库中已注入的演示行用 `yarn db:cleanup`（`src/db/cleanup-demo.js`）按固定演示 ID 清单一次性清除，不碰用户数据。
- 执行模式判定（Node 下发引擎快照时决定并写入 `mode` 字段）：`DB_DRIVER=mysql` 且源/目标类型均 ∈ {mysql, oracle, sqlserver} → `mode:"real"` 真实读写；否则 `mode:"simulate"` 模拟执行。模拟执行的实例会写一条 WARN 日志「本次为模拟执行」，前端任务/管道列表显示「模拟」Tag。
- 数据开发画布：**保存允许草稿态**（input/output 节点可暂缺 config.datasourceId/table），`run` 时才强制端点配置完整（40001）。

## 5. 引擎真实同步模式（start 快照 `mode:"real"`）

真实模式下 Node 快照的 `source/target` 携带完整连接信息（含明文 password，仅内网进程间传输、引擎不落日志），并附 `table`、`fieldMappings`、`incrementalColumn`（增量）、`cdcPollColumn`/`pollIntervalSec`（管道轮询）：

- **驱动**：mysql → `go-sql-driver/mysql`；oracle → `go-ora`（纯 Go，免 Instant Client）；sqlserver/inSQL → `go-mssqldb`（纯 Go TDS 驱动，兼容旧版 inSQL 的 `encrypt=disable`，仅应在可信内网使用）。
- **full**：`COUNT(*)` 定总量 → 按主键稳定分批读（mysql `LIMIT/OFFSET`、oracle `ROWNUM`、sqlserver `OFFSET/FETCH`）→ 事务批量写目标表。`writeMode`：`insert` 批插；`overwrite` 先清空目标表；`upsert` mysql `ON DUPLICATE KEY UPDATE`、oracle/sqlserver `MERGE INTO`（依赖 primaryKey 映射；SQL Server 单语句参数数控制在 2000 以内）。
- **incremental**：`WHERE incrCol > :offset ORDER BY incrCol` 循环拉批写入，位点=批内最大值，完成回报最终 `currentOffset`；起始位点取 Node 下发的 `offsetStart`（上次持久化值，可空）。
- **cdc（管道）**：非日志挖掘——按 `cdcPollColumn` 每 `pollIntervalSec` 秒一轮增量拉取，无限运行直至 stop；changeRows=累计写入行数、qps=近一轮均值、lagMs=本轮处理耗时、位点持久化在实例内并随 report 回报 `cdcPosition`。
- 真实模式进度/行数/日志全部来自真实执行；SQL 错误回报 `failed` + 数据库原始错误（截 500 字）。凭据仅在引擎进程内使用，不回报、不落日志。
- `simulate` 模式行为与旧契约第 2 节完全一致（memory 驱动或端点类型不支持时使用）。`DB_DRIVER=mysql` 且源/目标类型 ∈ {mysql, oracle, sqlserver} 时自动进入真实模式；SQL Server/inSQL 当前 CDC 实现同样是按 `cdcPollColumn` 轮询增量列，不依赖 SQL Server 原生 CDC/log reader。
