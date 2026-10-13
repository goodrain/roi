# ROI MySQL 备份与定时备份设计

## 一、背景与范围

ROI 在多节点集群中会通过 Helm 在 `rbd-system` 命名空间安装一个 primary 和至少一个 secondary 的 MySQL 8.0 集群。当前 MySQL 使用 PVC 持久化，但没有独立备份、保留清理和恢复入口。

secondary 只能提供高可用，不能替代备份：误删、错误 DDL 和逻辑损坏会复制到 secondary。

本设计首版覆盖：

- ROI 安装的多节点 MySQL release；
- `console`、`region` 两个 Rainbond 业务数据库；
- 人工触发全量备份；
- CronJob 定时全量备份；
- 备份校验、保留清理、状态检查和恢复流程；
- 在线、离线安装使用同一实现，不新增镜像。

本设计首版不覆盖：

- 单节点模式使用的 Rainbond 内置 `rbd-db`；
- binlog 持续归档和时间点恢复（PITR）；
- 跨集群自动复制、S3/对象存储上传；
- 应用无停机恢复；
- 数据库业务表级的选择性恢复。

## 二、目标与默认假设

### 2.1 目标

- 默认每天自动备份一次，备份失败不影响 MySQL 对外服务。
- 手动备份与定时备份使用完全相同的脚本和文件格式。
- 备份文件位于独立 PVC，不占用 MySQL primary 数据卷。
- 密码只从现有 Kubernetes Secret 读取，不进入配置文件副本、命令参数和日志。
- 每个备份都有校验和与元数据，恢复前可以验证完整性。
- 恢复必须显式确认，并在维护窗口执行。

### 2.2 默认服务目标

以下值是首版基线，不是所有部署规模下的强保证：

| 指标 | 默认目标 | 说明 |
|------|----------|------|
| RPO | 24 小时 | 默认每天一次全量备份；可缩短 schedule |
| RTO | 60 分钟以内 | 假设逻辑数据量不超过约 50Gi，最终以恢复演练为准 |
| 保留期 | 7 天 | 清理时至少保留最近 2 个成功备份 |
| 调度时间 | 每天 02:00 | 使用 `Asia/Shanghai` 时区 |
| 并发策略 | 禁止并发 | 前一次未结束时跳过新的定时任务 |

若业务要求分钟级 RPO，应另行设计 binlog 归档与 PITR，不能仅靠提高全量备份频率解决。

## 三、用户旅程

### 3.1 启用定时备份

安装人员在 `cluster.yaml` 中配置：

```yaml
database:
  mysql:
    enabled: true
    backup:
      enabled: true
      schedule: "0 2 * * *"
      timeZone: Asia/Shanghai
      retentionDays: 7
      persistence:
        storageClass: backup-storage
        size: 100Gi
```

执行 `roi up` 或仅执行 MySQL 阶段后，ROI 创建或更新：

- `mysql-backup` PVC；
- `mysql-backup-script` ConfigMap；
- `mysql-backup` CronJob；
- 只允许备份 Pod 访问 DNS 和 MySQL primary 端口的 NetworkPolicy。

安装结束时输出下一次调度时间、备份 PVC 和查看状态的命令，但不输出数据库口令。

### 3.2 手动备份

安装或运维人员执行：

```text
roi mysql backup create --wait
```

ROI 从 CronJob 的 Job 模板创建带唯一名称的 Job。若已有备份 Job 正在运行，则拒绝重复创建并显示当前 Job 名称。`--wait` 持续显示阶段状态，成功后只输出备份 ID、大小、开始时间、结束时间和校验结果。

### 3.3 查看状态

安装或运维人员执行：

```text
roi mysql backup status
roi mysql backup list
```

输出内容包括：

- CronJob 是否启用、是否暂停、调度表达式和时区；
- 上次调度时间；
- 最近成功/失败 Job 及失败原因；
- 最近成功备份 ID、生成时间、文件大小和 checksum 状态；
- 最近成功备份距当前时间是否超过 `schedule + 允许延迟`。

`status` 读取 CronJob、Job 和最近 Job 的结构化结果日志。`list` 在确认没有 active backup/restore Job 后创建一个只读检查 Job，挂载 backup PVC 并汇总保留期内的 manifest；检查 Job 不挂载数据库 Secret。

### 3.4 恢复

运维人员先进入维护窗口并停止所有会写入 `console`、`region` 的 Rainbond 服务，然后执行：

```text
roi mysql restore --backup <backup-id> --dry-run
roi mysql restore --backup <backup-id> --confirm <backup-id>
```

`--dry-run` 只检查备份 ID、manifest、校验和、压缩文件和数据库连接。真实恢复的 `--confirm` 值必须与 backup ID 完全一致，默认先创建一个恢复前安全备份；安全备份失败时终止恢复。

## 四、总体架构

```mermaid
flowchart LR
    Config["cluster.yaml backup 配置"] --> ROI["ROI MySQL 安装服务"]
    ROI --> Helm["MySQL Helm release extraDeploy"]
    Helm --> PVC["独立 backup PVC"]
    Helm --> Script["备份脚本 ConfigMap"]
    Helm --> Cron["mysql-backup CronJob"]
    Manual["roi mysql backup create"] --> Job["一次性 Backup Job"]
    Cron --> Job
    Job --> Primary["mysql-primary Service"]
    Secret["现有 MySQL Secret"] --> Job
    Script --> Job
    Job --> PVC
    Restore["roi mysql restore"] --> RestoreJob["一次性 Restore Job"]
    PVC --> RestoreJob
    Secret --> RestoreJob
    RestoreJob --> Primary
```

### 4.1 为什么使用 `extraDeploy`

ROI 当前运行时在线拉取或离线加载 `mysql-14.0.3.tgz`，仓库中的 Chart 源码不会自动参与部署。该 Chart 已支持 `extraDeploy`，因此首版由 Go 代码构造类型明确的 ConfigMap、PVC 和 CronJob 对象并放入 Helm values：

- 不需要先发布新的 MySQL Chart 版本；
- 在线和离线安装行为一致；
- 资源仍由 MySQL Helm release 统一管理；
- 用户不能注入任意 YAML，避免模板注入和越权配置。

备份 PVC 增加 `helm.sh/resource-policy: keep`，卸载或关闭备份时保留已有备份。CronJob 和 ConfigMap 正常跟随 release 更新或删除。

### 4.2 资源命名

| 资源 | 名称 | 说明 |
|------|------|------|
| Secret | `mysql` | 复用现有 Secret，不复制密码 |
| Service | `mysql-primary` | 备份和恢复的数据库入口 |
| PVC | `mysql-backup` | 独立备份卷，卸载时保留 |
| ConfigMap | `mysql-backup-script` | 备份与校验脚本 |
| CronJob | `mysql-backup` | 定时任务 |
| NetworkPolicy | `mysql-backup` | 限制备份 Pod 的入站和出站网络 |
| Job | `mysql-backup-<timestamp>` | 定时或手动备份实例 |
| Job | `mysql-restore-<timestamp>` | 恢复实例 |

## 五、配置模型

在 `pkg/config/v1alpha1/types.go` 的 `MySQLConfig` 下增加：

```go
type MySQLBackup struct {
    Enabled       bool                   `yaml:"enabled"`
    Schedule      string                 `yaml:"schedule,omitempty"`
    TimeZone      string                 `yaml:"timeZone,omitempty"`
    RetentionDays int                    `yaml:"retentionDays,omitempty"`
    Persistence   MySQLBackupPersistence `yaml:"persistence,omitempty"`
}

type MySQLBackupPersistence struct {
    StorageClass string `yaml:"storageClass,omitempty"`
    Size         string `yaml:"size,omitempty"`
}
```

首版只暴露上述必要配置。数据库列表固定为 `console` 和 `region`；Job 超时、历史 Job 数、重试次数和安全上下文使用内部安全默认值，暂不扩大配置面。

### 5.1 默认值

| 配置 | 默认值 |
|------|--------|
| `enabled` | `false`，避免升级后未经容量确认就自动创建备份卷 |
| `schedule` | `0 2 * * *` |
| `timeZone` | `Asia/Shanghai` |
| `retentionDays` | `7` |
| `persistence.storageClass` | 集群默认 StorageClass；生产环境应显式设置独立后端 |
| `persistence.size` | `100Gi` |

### 5.2 校验规则

- 只有 `database.mysql.enabled=true` 且为多节点外置 MySQL 时才能启用本方案。
- schedule 必须是标准 5 段 Cron 表达式。
- timeZone 必须能被 Go `time.LoadLocation` 加载。
- retentionDays 允许 1–365。
- size 必须是合法且大于 0 的 Kubernetes quantity。
- storageClass 为空时允许使用集群默认值，但输出“备份可能与数据库位于同一故障域”的警告。
- 显式配置的备份 StorageClass 与 MySQL 数据 StorageClass 相同时输出强警告，但不直接阻断。
- backup ID 只允许固定前缀、UTC 时间戳和受限字符集，所有路径必须在 Go 中清理并校验仍位于 backup 根目录。

## 六、备份流程与文件格式

### 6.1 Job 执行流程

1. 创建权限为 `0600` 的临时 MySQL client 配置，从 Secret volume 读取密码。
2. 连接 `mysql-primary`，执行 ping 并读取 MySQL 版本。
3. 查询 `console`、`region` 的逻辑数据量，检查备份卷剩余空间。
4. 清理超过保留期的成功备份，但始终保留最近 2 份；不清理 `.partial` 以外的未过期备份。
5. 使用 `mysqldump` 通过 MySQL 协议导出两个业务数据库，同时压缩到 `.partial` 文件。
6. 对压缩文件执行完整性检查，生成 SHA-256 checksum。
7. 写入 manifest 临时文件；所有检查成功后原子重命名为正式文件。
8. 更新 `latest.json` 指向最近成功备份。
9. 再次执行保留清理并退出 0；任何步骤失败则保留上一份成功备份并退出非 0。

推荐 dump 语义：

- `--single-transaction`：对 InnoDB 获取一致性视图；
- `--quick`：流式读取，避免将结果集全部放入内存；
- 包含 routines、events、triggers 和 binary/blob 安全格式；
- 禁用 GTID 注入，避免恢复时修改目标集群 GTID 状态；
- 固定导出 `console`、`region`，不导出 MySQL 系统库和认证表。

备份窗口内应避免执行数据库结构迁移；`--single-transaction` 无法保证并发 DDL 的一致性。

### 6.2 文件布局

```text
/backup/mysql/
  latest.json
  2026/08/09/
    roi-mysql-20260809T020000Z.sql.gz
    roi-mysql-20260809T020000Z.sha256
    roi-mysql-20260809T020000Z.json
```

manifest 至少包含：

- schema version；
- backup ID 和触发方式（scheduled/manual/pre-restore）；
- UTC 开始、结束时间；
- MySQL major/minor 版本；
- 数据库列表；
- 文件大小、SHA-256；
- Job 名称和 ROI 版本；
- 成功状态。

manifest 不包含密码、Secret 内容、连接串或其他凭据。

### 6.3 原子性与并发

- CronJob 使用 `concurrencyPolicy: Forbid`。
- 所有备份 Job 带统一 label；ROI 创建手动 Job 前检查是否存在 active Job。
- 脚本在备份 PVC 中使用原子目录锁，防止手动与定时任务竞争。
- 输出先写 `.partial`，成功校验后再重命名；失败时清理本次 `.partial`。
- 固定数据库名和 SQL 模板；任何用户输入都不能直接拼接进 SQL 或 shell 命令。

## 七、Kubernetes 工作负载设计

CronJob 使用与 MySQL 相同的镜像和拉取策略，因此离线包不需要新增镜像。建议固定如下运行策略：

| 字段 | 值 |
|------|----|
| `concurrencyPolicy` | `Forbid` |
| `startingDeadlineSeconds` | `3600` |
| `successfulJobsHistoryLimit` | `3` |
| `failedJobsHistoryLimit` | `3` |
| `backoffLimit` | `1` |
| `activeDeadlineSeconds` | `7200` |
| `restartPolicy` | `Never` |
| ServiceAccount token | 不挂载 |
| Pod 用户 | 非 root，与 MySQL 镜像用户一致 |
| capabilities | 全部 drop |
| privilege escalation | 禁止 |
| backup PVC mount | `/backup` |
| Secret mount | 只读 |

资源建议从较小值开始：CPU request 100m、memory request 128Mi、CPU limit 1、memory limit 1Gi。超大数据库应通过后续性能测试调整。

备份 Pod 使用独立标签和 NetworkPolicy：禁止入站，只允许 DNS 解析以及访问带 MySQL primary 标签的 Pod 3306 端口。恢复 Job 使用同一网络边界。NetworkPolicy 不依赖 MySQL Chart 当前较宽松的 `allowExternal` 默认值。

## 八、存储与容量策略

备份 PVC 必须与 MySQL 数据 PVC 分离。若两者仍落在同一台节点、同一块磁盘或同一个 NFS 服务端，只能防止逻辑误操作，不能防止存储后端故障。

生产环境优先级：

1. 独立存储后端提供的 StorageClass；
2. 与数据库不同服务器的外部 NFS；
3. 同集群共享存储，仅作为最低可用基线；
4. `local-path` 只适合测试，不视为灾备。

容量估算：

```text
backup PVC ≈ 当前逻辑数据量 × 每日备份次数 × 保留天数 × 压缩后比例 × 1.3
```

压缩率无法预先保证。Job 在备份前查询逻辑数据量并检查可用空间；空间不足时失败告警，不删除仍在保留期内的有效备份来强行腾挪。

## 九、安全设计

- 复用 MySQL release Secret，通过只读 volume 读取口令。
- 在内存文件系统中生成临时 client 配置，权限 `0600`；进程命令行和日志不出现口令。
- 备份文件权限 `0600`、目录权限 `0700`。
- Job 不需要 Kubernetes API 权限，禁用 ServiceAccount token 自动挂载。
- 日志不输出 dump 内容、连接串、Secret 或完整 Helm values。
- 备份本身包含业务数据，`.sql.gz` 只压缩、不提供加密；生产存储后端必须启用静态加密，跨系统复制必须使用加密传输。
- SHA-256 只能发现意外损坏，不能防御拥有 backup PVC 写权限的攻击者同时篡改文件和 checksum；更高等级的防篡改需要外部签名或不可变存储。
- 恢复命令只接受白名单格式的 backup ID，不接受任意主机路径，防止路径穿越和 shell 注入。
- 恢复确认值必须与 backup ID 一致；错误信息不回显 SQL、路径之外的敏感内部信息或 Secret。

首版备份 Job 复用现有 root Secret，这是因为当前 MySQL 安装没有可轮换的专用备份账号。风险通过 Secret 只读挂载、短生命周期 Job、无 ServiceAccount token、网络隔离和不记录凭据来收敛。后续可增加专用只读备份用户；恢复仍需要单独的高权限、显式触发流程。

现有 Helm debug 日志会打印包含认证信息的完整 values。实现本功能时必须一并改为字段级脱敏，否则开启 debug 可能泄露数据库凭据。

## 十、恢复设计

### 10.1 恢复前检查

`roi mysql restore --dry-run` 必须全部通过：

- backup ID 格式合法，三个文件存在；
- SHA-256 与 manifest 一致；
- 压缩文件完整；
- manifest 数据库列表仅包含允许的业务库；
- 备份 MySQL major 版本与目标兼容；
- primary 可连接，secondary 复制状态可读取；
- 没有 active backup/restore Job；
- 操作者已进入维护窗口。

### 10.2 恢复步骤

1. 暂停 MySQL 备份 CronJob。
2. 停止所有会写入 `console`、`region` 的 Rainbond 服务并确认连接已释放。
3. 对当前数据库执行一次 `pre-restore` 安全备份；若数据库为空或已损坏，可由操作者显式跳过。
4. 创建 Restore Job，复用 backup PVC 和 MySQL Secret。
5. 再次校验备份文件；删除并重建 `console`、`region`，导入 SQL。
6. 执行基础校验：数据库存在、关键表数量非零、无导入错误。
7. 检查 secondary 复制重新追平。
8. 启动 Rainbond 服务并执行平台登录、应用列表和基础 API 冒烟验证。
9. 恢复 CronJob 调度，记录恢复审计信息。

首版恢复是有停机、破坏性的操作，不自动判断或缩放全部 Rainbond 写入方。ROI 在未显式确认维护窗口时必须拒绝执行。

### 10.3 恢复演练

每季度至少执行一次恢复演练，优先恢复到隔离的临时 MySQL 实例。演练记录：

- 使用的 backup ID；
- 校验是否通过；
- 实际恢复耗时；
- 数据库大小和关键表数量；
- RPO/RTO 是否满足；
- 发现的问题和后续动作。

没有经过恢复演练的备份只能算“生成了文件”，不能视为可恢复保障。

## 十一、失败处理与可观测性

| 场景 | 行为 |
|------|------|
| primary 不可达 | Job 失败，不产生正式备份文件 |
| 空间不足 | Job 失败，保留所有未过期成功备份 |
| dump/压缩失败 | 删除本次 `.partial`，Job 失败 |
| checksum 失败 | 不更新 `latest.json`，Job 失败 |
| 前一任务未完成 | CronJob 跳过；手动命令拒绝创建 |
| PVC Pending | 安装/升级阶段明确提示 StorageClass/PVC 事件 |
| 备份过期 | `status` 返回非零并提示最近成功时间 |
| 恢复失败 | 保留 Restore Job 日志和恢复前安全备份，CronJob 保持暂停 |

首版以 Kubernetes Job 状态、Event、结构化日志和 `roi mysql backup status` 为主要观测入口。若集群已部署 kube-state-metrics，可后续增加“备份 Job 失败”和“最近成功备份过期”的 Prometheus 告警。

## 十二、实现计划

### Phase 1：配置与资源渲染

- `pkg/config/v1alpha1/types.go`：增加 backup 配置模型。
- `pkg/config/v1alpha1/templates.go`：补充配置模板和安全默认值。
- `pkg/config/v1alpha1/validation.go`：校验 Cron、时区、保留期和 quantity。
- `internal/mysql/types.go`：增加内部 BackupConfig。
- `internal/mysql/service.go`：转换配置、启用条件和安装后状态检查。
- `internal/mysql/helm.go`：通过 `extraDeploy` 注入 PVC、ConfigMap、CronJob 和 NetworkPolicy；同步脱敏 debug values。
- `examples/cluster.yaml`、`README.md`：补充配置和运维说明，并修正现有存储描述。

### Phase 2：手动备份与状态命令

- `cmd/roi/mysql.go`：增加 `roi mysql` 命令树。
- `internal/mysql/backup.go`：创建一次性 Job、等待结果、获取最近状态，并通过只读检查 Job 枚举 PVC 中的备份 manifest。
- CLI 与 CronJob 共用 Helm 中的同一 Job 模板和脚本版本。

### Phase 3：恢复命令

- `internal/mysql/restore.go`：备份 ID 校验、dry-run、Restore Job 和结果检查。
- `cmd/roi/mysql.go`：增加 `restore --backup --dry-run/--confirm`。
- README 增加维护窗口与恢复演练 runbook。

### Phase 4：验证

- 配置默认值与非法输入单元测试。
- `generateHelmValues` 资源内容、Secret 引用、安全上下文和 PVC keep 策略单元测试。
- fake client 下手动 Job 并发阻断、等待成功/失败和恢复确认测试。
- 使用本地 Chart 做 `helm template`/Helm SDK 渲染验证。
- 在真实 RKE2 测试集群验证：定时备份、手动备份、失败重试、容量不足、校验损坏和完整恢复。
- 最终执行 `go test ./...`、`go vet ./...`、`go build ./...`。

## 十三、验收标准

- 开启配置后，Helm release 稳定创建独立 backup PVC、ConfigMap、CronJob 和 NetworkPolicy。
- 离线环境不拉取任何新增镜像即可完成备份。
- 手动与定时备份均生成 SQL 压缩文件、checksum 和 manifest。
- 任一失败路径都不会覆盖 `latest.json` 或删除最近两份成功备份。
- 备份/恢复日志和进程参数中不存在数据库口令。
- restore dry-run 能发现文件损坏、版本不兼容和非法 backup ID。
- 一次从备份恢复 `console`、`region` 的真实演练通过，Rainbond 基础功能可用。
- README 清楚说明单节点 `rbd-db` 不在首版范围，以及同故障域 PVC 不是完整灾备。

## 十四、待确认项

实施前需要业务方确认：

1. 默认 RPO 是 24 小时，还是需要 6 小时/1 小时？
2. 备份存储可提供独立 StorageClass、外部 NFS，还是只能使用当前默认存储？
3. 首版是否必须支持对象存储；若必须，需要明确兼容 S3 的服务地址、bucket 和凭据 Secret 约定。
4. 生产数据量及每天增长量，用于确定 backup PVC 容量和 Job 超时。
5. 单节点 `rbd-db` 是否也需要在同一期覆盖。
