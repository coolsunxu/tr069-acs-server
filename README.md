# tr069-acs-server

基于 HTTP SOAP/CWMP 的 TR-069 ACS 最小实现，工程结构参考同目录下的 `tr369-wss-server`（Cobra、Viper、Gin、zap、`configs/config.json`）。开发用 TLS 证书生成方式参考 `tr369-mqtt-server` 的脚本形态。

## 功能概要

- **CWMP 入口**：`POST {cwmpPath}`（**默认 `/`**，ACS URL 无 `/cwmp` 等后缀），解析 `Inform` 及各类 `*Response`，回复 `InformResponse` 并从队列下发 `GetParameterValues` / `SetParameterValues` / `AddObject` / `DeleteObject` / `Reboot` 等。
- **会话**：通过 Cookie `tr069_acs_session` 关联同一 CPE 的多次 POST；北向入队可按设备 **SerialNumber** 合并到上线后的会话。
- **北向 API**：独立端口上的 `POST /api/device/enqueue`（与 tr369-wss-server 分 WS/API 端口一致）。
- **端口约定**：CWMP **明文 HTTP 默认 8000**；启用 TLS 时 CWMP **默认 443**（配置里仍为 8000 且未指定 `-H` 时会在启用 TLS 后自动改为 443）。北向 API 默认 **8083**。若 `apiHttpPort` 与 CWMP `httpPort` 相同，则合并为单一监听。

## 开发用 TLS 证书（参考 tr369-mqtt-server）

与同目录下 `tr369-mqtt-server/scripts` 中证书脚本相同流程：使用 OpenSSL 生成自签 CA 与 `server.crt` / `server.key`，写入本仓库根下 **`CertWork/`**（与 `config.json` 中 `acsTlsConfig` 默认路径一致）。

- **Bash**：`bash scripts/gen-dev-acs-certs.sh`
- **PowerShell**：`powershell -ExecutionPolicy Bypass -File scripts/gen-dev-acs-certs.ps1`

需本机已安装 `openssl` 并在 PATH 中。生成文件：`ca.crt`、`ca.key`、`server.crt`、`server.key`（**仅用于开发**）。

## 配置

编辑 [configs/config.json](configs/config.json)：

- `host`、`cwmpPath`（默认 `/`；若需兼容旧设备可改为 `/cwmp` 等）
- `httpServerConfig.httpPort`：CPE 侧 CWMP 端口（明文默认 8000；可省略为 0 表示按是否 TLS 自动取 8000 或 443）
- `httpServerConfig.apiHttpPort`：北向命令 API（默认 8083；0 表示使用内置默认）
- `acsTlsConfig`：`useTls`、`certFilePath`、`keyFilePath`、`caFilePath`（默认识别 `./CertWork/` 下文件）
- `cwmp`（可选）：
  - `informResponseMaxEnvelopes`：写入下行 **`InformResponse` 中的 `MaxEnvelopes`**，表示 **ACS 在单次 CPE→ACS 的 HTTP 请求中最多可接收的 CWMP 报文条数**（TR-069 标准语义）。**不要**与 CPE **`Inform` 里的 `MaxEnvelopes`** 混淆：后者表示 **CPE 在单次 ACS→CPE 的 HTTP 响应中最多可接收的条数**，仅用于本实现判断是否允许 **Inform 与下一条 RPC 同包**。缺省或未配置、或配置值**小于 1**时按 **`1`**。若某旧设备错误依赖「与 Inform 同值」，可临时将该配置设为与对端 Inform 一致以互操作。
  - `emptyPostIdleRespondNoContent`：当本将下行「**仅空 Body 的 SOAP**」（例如 **GPV 等响应处理完后队列仍为空**、或 **Inform 后队列为空时的空 POST**）时，是否改为 **HTTP `204 No Content` 且无响应体**（与 **FreeACS** 对 Empty 的 `NO_CONTENT` 决策接近）。**genieacs-sim** 在 **`2xx` 且 body 为空**时常将 `xml` 置为 `null` 并销毁 **http.Agent**，从而结束本会话、按周期再 **Inform**，可避免 **200 + 空 SOAP** 触发的**同一连接上紧循环空 POST**。示例 **`config.json` 默认 `true`** 便于联调；若实体 CPE 要求**始终收到 SOAP 正文**，请改为 **`false`**。需在 Inform 后主动下发 **GetParameterValues** 等 RPC 时，请使用北向 **`POST /api/device/enqueue`**（或 **CPE `Inform.MaxEnvelopes > 1`** 时由队列同包下发）。
  - `emptyPostSendGetRPCMethods`：当 **`PendingQueue` 为空**且 CPE 发来**空 POST**时，是否在下行回复 **`GetRPCMethods`**。默认 **`false`**（仅回**空 SOAP**，或由 `emptyPostIdleRespondNoContent` 改为 **204**）。**部分实体 CPE**对空 POST 上的 `GetRPCMethods` **不响应或卡住**。**genieacs-sim** 未实现该方法，见下节联调说明。
  - **CPE 上行 `soap-env:Fault`**：本 ACS 对该次 HTTP 响应固定附带 **`Connection: close`**（无配置开关），下行 Body 为空 SOAP，且不在该包内重复 `GetRPCMethods`。
  - `idleTimeoutSec`：CWMP 监听在 keep-alive 下的**空闲超时**（秒）。`0` 表示使用内置 **24 小时**（与 `httpServerConfig.idleTimeout` 分离，后者仅作用于北向 API，避免 60 秒空闲后服务端先发 FIN 断连）。
- `api`（可选）：
  - `maxSyncWaitSec`：北向 `waitTimeoutSec` 的**上限**（秒），默认 **120**；请求中的超时若更大则**截断**到此值，避免 HTTP 长时间阻塞占满协程。

在 Windows 上监听 **443** 通常需要管理员权限或 `netsh http add urlacl`。

## 故障说明：Inform 之后 8000 端口「没报文了」

常见现象与本次抓包一致：

1. **流程正常段**：CPE 先发 `Inform`，ACS 回 `InformResponse`；随后 CPE 再发一条 **HTTP POST 且 body 为空**（或空 SOAP），表示「本端暂无上行 RPC，等待 ACS 下发」。
2. **若 ACS 对这条空 POST 回了 `GetRPCMethods`**：部分固件**不回复**或**不再发起后续 POST**，TCP 上只剩 keep-alive；同时若 CWMP 仍使用较短的 **HTTP 空闲超时**（例如与 API 共用的 60s），**服务端会在空闲超时后发 FIN**，Wireshark 里会看到 **192.168.137.7（ACS）先断连接**。
3. **示例配置行为**：**`PendingQueue` 为空**且 CPE **空 POST**时：若 `emptyPostSendGetRPCMethods` 为 **`true`** → **`GetRPCMethods`**；否则 → **空 SOAP**，若 **`emptyPostIdleRespondNoContent`** 为 **`true`** 则改为 **HTTP 204 无正文**。**CWMP 专用空闲超时**默认拉长到 24h（`idleTimeoutSec: 0`）。
4. **仍无报文时**：用日志中的 `cwmp resp len=` 核对下行长度；对端可检查是否要求特定 CWMP 命名空间/路径，或是否需通过 **Connection Request**（你设备 Inform 里常见 `7547` 端口）由 ACS **主动触发表** 再建会话。
5. **`MaxEnvelopes` 两处语义（标准）**：CPE **`Inform/MaxEnvelopes`** 限制 **ACS 单次下行响应**可含几条 CWMP 报文；**`InformResponse/MaxEnvelopes`** 由 ACS 声明 **CPE 单次上行请求**可含几条。本实现：**同包 Inform+队列 RPC** 仅当 **CPE 的 `Inform.MaxEnvelopes > 1`**；**`InformResponse` 内数值**由配置 **`cwmp.informResponseMaxEnvelopes`** 给出（默认 **1**），**不再**回显 CPE Inform 中的值。若 CPE 声明 **`MaxEnvelopes` 为 1**，ACS **不得**在同一 HTTP 响应的 Body 里同时放 `InformResponse` 与下一条 RPC，否则部分 CPE 会回 **9003 / 9000** Fault；此时队列在 CPE **下一次 POST**（常见为空 POST）再下发。
6. **下行 SOAP 命名空间**：Envelope 中须声明 `xmlns:xsd`（与正文里 `soap-enc:arrayType="xsd:string[…]"`、`xsi:type="xsd:string"` 一致）。若缺少 `xsd` 前缀绑定，部分 CPE 解析失败后会**不再发后续 POST**。
7. **SOAP 前缀与 CPE 对齐**：ACS 下行使用 **`soap-env` / `soap-enc`**（与多数 CPE Inform 一致），避免部分嵌入式栈无法识别 `soap:` / `soapenc:` 组装的响应；若 GPV 后仍无 `GetParameterValuesResponse`，请在抓包中核对下行 XML 是否被对端完整接收。
8. **`cwmp.closeConnectionAfterRpcResponse`**：对含有下行 RPC（如 GPV）的 HTTP 响应加 **`Connection: close`**（与显式 **`Content-Length`** 配合使用）。**默认建议 `false`**：不少实体 CPE（含部分 **prpl** 等嵌入式栈）在 **GPV 后收到 `Connection: close` 仍不会立刻在新连接上发 `GetParameterValuesResponse`**，表现为日志里已有 `cwmp outbound GetParameterValues` 与 `connectionClose=true`，但再无后续 `cwmp req`。仅当你**确认**对端在纯 keep-alive 上长期卡住、且抓包验证「关连接」有效时，再改为 **`true`** 做对照实验。
9. **`cwmp.clientIpSessionFallback`**：在 **HTTP body 为空且未带会话 Cookie** 时，按 **客户端 IP** 复用最近一次绑定的会话。适用于 **不保存/不回传 Cookie** 的 CPE（单机/单设备实验可开）；**NAT 后多台 CPE 共网段勿开**，以免会话串线。
10. **Wireshark 与 `Connection: close`（重要）**：若顺序为——**第二次** `HTTP 200 OK`（常见为下发 GPV）之后 **ACS 侧立刻发 TCP `[FIN, ACK]`**，接着 **CPE 仍发出带载荷的 `[PSH, ACK]`**（约数百字节，多为 `GetParameterValuesResponse`），最后 **ACS 回 `[RST]`**——说明 **ACS 已在该次 HTTP 响应中声明要关闭连接**（本项目中即 `cwmp.closeConnectionAfterRpcResponse: true` 且该响应含下行 RPC）。CPE 仍按会话继续发下一 POST 时，TCP 已被服务端半关闭，只能被 RST。处理：**保持 `closeConnectionAfterRpcResponse` 为 `false`**，重启 ACS，并在日志中确认 GPV 对应行 **`connectionClose=false`** 后再抓包验证。

## 运行

在 **`tr069-acs-server` 项目根目录**启动时，程序会尝试读取 **`./configs/config.json`**（相对路径以**进程当前工作目录**为准）。**该文件可选**：不存在或 JSON 无效时使用与仓库示例 `config.json` 一致的内置默认，并打 **Warn** 日志；启动日志仍会打印 `cwd=`、`configFile=` 与主要监听配置。

```powershell
cd path\to\tr069-acs-server
go run .
# 指定 CWMP 与 API 端口（仅当传入 -H / -A 时覆盖配置文件）
go run . -H 8000 -A 8083
```

启用 TLS（未指定 `-H` 且配置中为明文默认端口 8000 时，CWMP 会切到 443；请先执行上文证书脚本）：

```powershell
go run . -t true
```

## 与 genieacs-sim 联调

[genieacs-sim](https://github.com/genieacs/genieacs-sim) 是面向 GenieACS 的 TR-069 **CPE 端模拟器**（Node.js）。上游 **`methods.js` 未实现 `GetRPCMethods`**：若 ACS 对空 POST 下发 **`GetRPCMethods`**，模拟器会回 **`soap-env:Fault`（9000）**。

**本 ACS 对 CPE 上行 `soap-env:Fault` 的处理**：回**空 SOAP Body**（不在该响应中再发 `GetRPCMethods`），且 HTTP 响应带 **`Connection: close`**，主动结束本 TCP 连接，减少 keep-alive 上与对端的无效往返。

联调 **genieacs-sim** 建议：保持 **`emptyPostSendGetRPCMethods": false`**、**`emptyPostIdleRespondNoContent": true`**（示例 `config.json` 默认），使 Inform 后**空 POST**在队列为空时多为 **HTTP 204**，结束本会话、避免 **200+空 SOAP** 触发的紧循环。若需在周期内下发 **GetParameterValues**，在 Inform 后、设备再次 POST 前通过北向 **`POST /api/device/enqueue`** 入队（**`serialNumber`** 与 Inform 一致），或在能协商 **Inform.MaxEnvelopes > 1** 时用队列与 **InformResponse** 同包下发。

启动示例（ACS 在 8000、`cwmpPath` 为 `/`）：

```powershell
node genieacs-sim -u http://127.0.0.1:8000/ -m .\data_model_202BC1-BM632w-8KA8WA1151100043.csv
```

**真机注意**：部分实体 CPE 对空 POST 上的 **`GetRPCMethods`** 不响应；若未验证对端行为，请保持 **`emptyPostSendGetRPCMethods`** 为 **`false`**，并通过北向入队或 Inform 多信封同包下发业务 RPC。

## CPE 侧 URL

CPE 的 ACS URL 为「协议 + 主机 + 端口 + `cwmpPath`」，默认 **`cwmpPath` 为 `/`**：

- 明文：`http://<ACS_HOST>:8000/`
- TLS：`https://<ACS_HOST>:443/`

若将 `cwmpPath` 配为 `/cwmp`，则对应 `http://<ACS_HOST>:8000/cwmp` 等。

## 北向入队（URL 与 JSON）

- **方法**：`POST`
- **路径**：`/api/device/enqueue`
- **完整 URL**（默认北向端口见 `httpServerConfig.apiHttpPort`，一般为 **8083**）  
  - 单条入队：`http://<主机>:8083/api/device/enqueue`  
  - 参数树聚合：`http://<主机>:8083/api/device/parameters/query-tree`
- **Header**：`Content-Type: application/json`
- **`serialNumber`**：须与 CPE `Inform` 里 `DeviceId.SerialNumber` 一致。
- **同步等待（可选）**：请求体可带 `waitTimeoutSec`（正整数，单位秒）。此时连接会阻塞，直到 CPE 对该次 RPC 返回对应 `*Response`，且 SOAP Header 中 `cwmp:ID` 与本次下发一致，则 **`200`**，JSON 含 `opId` 与 `result`（如 GPV 的 `parameters`、GetParameterNames 的 `parameterInfos`、SPV/Add/Delete 的 `status` 等）。若超过等待时间（实际等待不超过 `api.maxSyncWaitSec`），返回 **`504 Gateway Timeout`**，形如 `{"msg":"wait timeout","serialNumber":"...","opId":"..."}`。不传 `waitTimeoutSec` 或值为 **`0`** 时保持**异步**：立即 **`200`** + `{"msg":"ok",...}`。**Reboot** 与 `waitTimeoutSec` 不能同时使用（返回 **400**）。**注意**：超时仅表示 HTTP 未等到回包，队列中的 RPC 仍可能在后续会话中被下发或已由 CPE 执行。
- **同步多 RPC 链**（`waitTimeoutSec`、**query-tree** 等）：服务端在 CPE 每次 `*Response` 后组装下行前，会尽量让北向已把「下一条」`EnqueueRPC` 写入队列，避免队列为空时误走空闲分支。若 **`cwmp.emptyPostIdleRespondNoContent`** 为 **`true`**，在**确实无后续 RPC** 时仍可能回 **HTTP 204**；实体 CPE 若要求会话内尽量始终带 SOAP 正文，可将该项设为 **`false`**（与上文 genieacs-sim 联调说明一致）。

### 参数树聚合查询（`POST /api/device/parameters/query-tree`）

- **用途**：一次 HTTP 内**串行**调用 **GetParameterNames**（`NextLevel: true`）与 **GetParameterValues**，将 **`paths`** 中每个**对象路径**（**必须以 `.` 结尾**）递归展开为多块 **`resolved_path` + `result_params`**（直接叶子的短名到取值）；**叶子全路径**（不以 `.` 结尾）则单次 GPV，结果挂在解析出的父对象路径上。
- **请求 JSON**：`serialNumber`（必填）、`paths`（字符串数组，必填）。可选：`timeoutSec`（整体超时，默认且不超过 `api.maxSyncWaitSec`）、`maxDepth`（递归深度上限，默认 **64**）、`gpvBatchSize`（单次 GPV 条数上限，默认 **32**）。
- **响应 JSON** `200`：`serialNumber`、`results`（`{ "resolved_path", "result_params" }` 数组）、`errors`（`{ "path", "msg" }` 数组）。部分 RPC 失败时仍可能返回已收集的 **`results`**，错误记入 **`errors`**。
- **风险**：模型大时 RPC 次数与耗时会显著增加；单步同步等待不超过约 **30s** 且不超过请求剩余时间。与逐条 **`/api/device/enqueue`** 相比，由服务端编排，仍依赖设备已上线且序列号一致。会话内连续下发依赖同步等待与队列的时序；若抓包仍见 `*Response` 后误 **204**，请核对 **`emptyPostIdleRespondNoContent`** 与设备是否在同一 HTTP 会话内持续 POST。

### JSON 格式说明

**请求体（`Content-Type: application/json`）**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `serialNumber` | 字符串 | 是 | 与 CPE `Inform` 中 `DeviceId.SerialNumber` 一致，用于匹配会话与入队 |
| `rpc` | 字符串 | 是 | CWMP 方法名，取值见下表「与专有字段」 |
| `waitTimeoutSec` | 整数 | 否 | 缺省或 `0`：异步入队；`>0`：同步等待回包（秒，实际上限受 `api.maxSyncWaitSec` 截断）。**不可**与 `rpc: "Reboot"` 同用 |

**`POST /api/device/parameters/query-tree` 请求体**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `serialNumber` | 字符串 | 是 | 与 `Inform` 中序列号一致 |
| `paths` | 字符串数组 | 是 | 对象路径须以 `.` 结尾；否则按叶子全路径单次 GPV |
| `timeoutSec` | 整数 | 否 | 整体超时，默认且不超过 `api.maxSyncWaitSec` |
| `maxDepth` | 整数 | 否 | 递归深度上限，默认 **64** |
| `gpvBatchSize` | 整数 | 否 | 单次 GPV 路径条数上限，默认 **32** |

**各 `rpc` 须在请求体中携带的专有字段**（仅 **`/api/device/enqueue`**）（未列出的字段勿传或按示例省略；布尔缺省多为 `false`）

| `rpc` | 专有字段 | 说明 |
|------|-----------|------|
| `GetParameterNames` | `parameterPath`（字符串，必填）、`nextLevel`（布尔，可选） | TR-069 的 ParameterPath / NextLevel |
| `GetParameterValues` | `parameterNames`（字符串数组，必填） | 至少一个完整参数路径 |
| `SetParameterValues` | `parameters`（数组，必填） | 每项为 `{ "name": "路径", "value": "字符串" }` |
| `AddObject` | `objectName`（字符串，必填） | 父对象路径，通常以 `.` 结尾 |
| `DeleteObject` | `objectName`（字符串，必填） | 待删实例完整路径 |
| `Reboot` | 无 | 仅 `serialNumber` + `rpc` |

**响应体（北向 HTTP JSON）**

- **异步入队成功** `200`：`{"msg":"ok","serialNumber":"<串号>","rpc":"<rpc 字符串>"}`  
- **同步等待成功** `200`：`{"msg":"ok","serialNumber":"...","rpc":"...","opId":"<UUID>","result":{...}}`  
  - `result` 常见形态：  
    - **GetParameterValues**：`{"rpc":"GetParameterValues","ok":true,"parameters":[{"name":"...","value":"..."},...]}`  
    - **GetParameterNames**：`{"rpc":"GetParameterNames","ok":true,"parameterInfos":[{"name":"...","writable":true},...]}`  
    - **SetParameterValues**：含 `status`（整型）  
    - **AddObject**：含 `status`、`instanceNumber`  
    - **DeleteObject**：含 `status`  
- **请求不合法** `400`：`{"msg":"<原因>"}`  
- **同步超时** `504`：`{"msg":"wait timeout","serialNumber":"...","opId":"..."}`  
- **入队失败等** `500`：`{"msg":"enqueue failed"}` 等（以实际返回为准）

**`POST /api/device/parameters/query-tree` 响应** `200`：`{"serialNumber":"...","results":[...],"errors":[...]}`。`results` 每项为 `resolved_path`（对象路径，尾点 `.`）与 `result_params`（短名到取值的映射）；`errors` 为 `{ "path", "msg" }`，部分失败时仍可能带已收集的 `results`。

以下为 **`/api/device/enqueue`** 各 RPC 的 **JSON 请求示例**（`rpc` 与 CWMP 方法名一致）；**参数树聚合**见其后一节。

### 参数树 query-tree（请求与响应示例）

**请求** `POST /api/device/parameters/query-tree`：`paths` 可混用**对象路径**（必须以 `.` 结尾）与**叶子全路径**；可选 `timeoutSec`、`maxDepth`、`gpvBatchSize`。

```json
{
  "serialNumber": "22524W5000317",
  "paths": [
    "Device.WiFi.AccessPoint.1.",
    "Device.DeviceInfo.SerialNumber"
  ],
  "timeoutSec": 120,
  "maxDepth": 64,
  "gpvBatchSize": 32
}
```

**响应** `200`（结构与「按对象聚合参数」的前端展示一致；`result_params` 仅为该对象下**直接叶子**，子对象单独成块）：

```json
{
  "serialNumber": "22524W5000317",
  "results": [
    {
      "resolved_path": "Device.WiFi.AccessPoint.1.",
      "result_params": {
        "Enable": "true",
        "Alias": "ra0",
        "SSIDReference": "Device.WiFi.SSID.1"
      }
    },
    {
      "resolved_path": "Device.WiFi.AccessPoint.1.AssociationCount.",
      "result_params": {
        "Success": "0",
        "Fail": "0"
      }
    },
    {
      "resolved_path": "Device.DeviceInfo.",
      "result_params": {
        "SerialNumber": "22524W5000317"
      }
    }
  ],
  "errors": []
}
```

部分 RPC 失败时 **`errors`** 非空示例：

```json
{
  "serialNumber": "22524W5000317",
  "results": [],
  "errors": [
    {
      "path": "Device.Missing.",
      "msg": "wait timeout"
    }
  ]
}
```

### list（GetParameterNames）

须提供 **`parameterPath`**（如 TR-181 下 `Device.`、`Device.DeviceInfo.`）；**`nextLevel`** 为 `true` 时仅列下一层子节点，否则列子树内全部参数路径。

```json
{
  "serialNumber": "22524W5000317",
  "rpc": "GetParameterNames",
  "parameterPath": "Device.DeviceInfo.",
  "nextLevel": true
}
```

同步等待示例：

```json
{
  "serialNumber": "22524W5000317",
  "rpc": "GetParameterNames",
  "parameterPath": "Device.",
  "nextLevel": true,
  "waitTimeoutSec": 30
}
```

### get（GetParameterValues）

```json
{
  "serialNumber": "22524W5000317",
  "rpc": "GetParameterValues",
  "parameterNames": [
    "Device.DeviceInfo.SerialNumber",
    "Device.DeviceInfo.SoftwareVersion"
  ]
}
```

同步等待同一请求（最多等待 `waitTimeoutSec` 秒，且不超过配置 `api.maxSyncWaitSec`）：

```json
{
  "serialNumber": "22524W5000317",
  "rpc": "GetParameterValues",
  "parameterNames": ["Device.DeviceInfo.SerialNumber"],
  "waitTimeoutSec": 30
}
```

### set（SetParameterValues）

```json
{
  "serialNumber": "22524W5000317",
  "rpc": "SetParameterValues",
  "parameters": [
    { "name": "Device.X_Custom.ExampleParam", "value": "1" }
  ]
}
```

### add（AddObject）

`objectName` 为**父多实例对象**路径，通常以 `.` 结尾，需按设备数据模型修改。

```json
{
  "serialNumber": "22524W5000317",
  "rpc": "AddObject",
  "objectName": "Device.Services.VoiceService.VoiceProfile."
}
```

### delete（DeleteObject）

`objectName` 为待删除**实例**的完整路径。

```json
{
  "serialNumber": "22524W5000317",
  "rpc": "DeleteObject",
  "objectName": "Device.Services.VoiceService.VoiceProfile.1."
}
```

### operate（示例：Reboot）

无额外字段；成功入队后会在后续 CWMP 会话中下发 `Reboot`。**不可**携带 `waitTimeoutSec`（与 **GetParameterNames / GetParameterValues / SetParameterValues / AddObject / DeleteObject** 等不同）。

```json
{
  "serialNumber": "22524W5000317",
  "rpc": "Reboot"
}
```

## 交叉编译（Linux amd64）

```cmd
set GOOS=linux&& set GOARCH=amd64&& set CGO_ENABLED=0&& go build -o tr069-acs-server
```
