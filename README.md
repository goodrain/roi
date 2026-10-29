# Rainbond Offline Installer (ROI) v2.0

```
 ██████╗  █████╗ ██╗███╗   ██╗██████╗  ██████╗ ███╗   ██╗██████╗
 ██╔══██╗██╔══██╗██║████╗  ██║██╔══██╗██╔═══██╗████╗  ██║██╔══██╗
 ██████╔╝███████║██║██╔██╗ ██║██████╔╝██║   ██║██╔██╗ ██║██║  ██║
 ██╔══██╗██╔══██║██║██║╚██╗██║██╔══██╗██║   ██║██║╚██╗██║██║  ██║
 ██║  ██║██║  ██║██║██║ ╚████║██████╔╝╚██████╔╝██║ ╚████║██████╔╝
 ╚═╝  ╚═╝╚═╝  ╚═╝╚═╝╚═╝  ╚═══╝╚═════╝  ╚═════╝ ╚═╝  ╚═══╝╚═════╝
```

> 🚀 一键部署生产级 Rainbond 云原生应用平台

ROI v2.0 是一个强大的命令行工具，用于在离线环境中自动化部署 Rainbond 及其依赖组件（Kubernetes、MySQL、NFS 等）。

[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat&logo=go)](https://golang.org/)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/badge/Release-v2.1.0-green.svg)](https://github.com/rainbond/rainbond-offline-installer/releases)

## ✨ 特性

- **🎯 一键部署**: 单个命令完成从零到 Rainbond 的完整部署
- **🔍 生产环境检查**: 自动检测硬件、磁盘 I/O、网络质量
- **🎭 双模式支持**: 单机开发模式和多节点生产模式
- **🔧 灵活配置**: YAML 声明式配置，支持高度自定义
- **📦 组件化安装**: RKE2、MySQL、NFS 等可选组件
- **🛡️ 生产级部署**: NFS 共享存储、MySQL 主从、外部镜像仓库接入
- **📊 详细报告**: 生成 JSON 格式的环境检查报告
- **🔄 智能恢复**: 支持断点续传和故障恢复

## 📋 系统要求

### 安装准入要求（每个 Kubernetes 节点）

- **CPU**: 最低 3 核，推荐 4 核及以上
- **内存**: 最低 6 GiB，推荐 8 GiB 及以上
- **磁盘**: `/var/lib/rancher/rke2`、`/opt/rainbond` 以及 ROI 内置 NFS 共享目录所在文件系统的剩余空间均须 **大于 20 GiB**
- **操作系统**: CentOS 7.9+, Ubuntu 20.04+, Debian 10+
- **网络**: 单机模式不需要

正常安装、`--prepare` 和 `--stage` 安装均会在 `prepare` 阶段检查资源。任一 Kubernetes 节点 CPU 少于 3 核或内存不足 6 GiB 时阻断；达到最低要求但 CPU 少于 4 核或内存不足 8 GiB 时仅告警并继续，无需额外确认。专用 NFS 节点不套用 Kubernetes 节点的 CPU/内存门槛。

CPU 读取 `nproc`，内存按 `/proc/meminfo` 的实际 `MemTotal`（KiB）比较，磁盘按字节比较，不先取整为整数 G。资源读取失败也会阻断。基础容量检查不代表已有集群仍有足够的可调度资源，实际调度还受已有 Pod requests、节点角色等条件影响。

### 生产环境要求

- **CPU**: 4 核 (每节点)
- **内存**: 8 GB (每节点)
- **磁盘**: 100 GB (每节点)
- **操作系统**: CentOS 7.9+, Ubuntu 20.04+
- **网络**:
  - 延迟 < 10ms (节点间)
  - 带宽 > 100 Mbps
  - 丢包率 < 1%
- **磁盘 I/O**:
  - etcd 数据盘同步落盘延迟：P99 ≤20 ms 自动通过，20–50 ms 需手动确认，>50 ms 拒绝安装；单节点和生产模式均检查

### 安装前磁盘 IO 检查

ROI 已内置 Linux amd64、arm64 的静态 fio，按目标节点架构自动选择，无需联网安装 fio。
`roi up --prepare -f cluster.yaml` 可单独运行预检查；正常安装及 `--stage` 安装也会自动执行。

- 检查 etcd WAL 目录 `/var/lib/rancher/rke2/server/db/etcd/member/wal` 所在文件系统；目录尚不存在时使用最近的已有父目录，并在报告中显示实际测试位置。独立数据盘应提前挂载。
- 初测 5 秒；P99 在 16–24 ms（含边界）之间、样本不足，或 fio 上报写入时长比 5 秒短但短缺不超过 50 ms 时，再测 15 秒，最多复测一次，以复测结果判定。复测同样允许最多 50 ms 的时长短缺；超过容差仍阻断。有效同步落盘样本至少 100 个。
- 最终 P99 ≤20 ms（含 20）自动通过；20 ms < P99 ≤50 ms（含 50）显示所有告警节点并询问一次，必须在交互终端手动输入 `y` 或 `yes` 才继续；P99 >50 ms 直接拒绝，不提供确认入口。回车、拒绝、输入结束或非交互运行均不放行；通用跳过确认选项不会跳过此确认。
- 最多并发检查 4 个 etcd 节点，同一次安装在 `prepare` 通过后不会重复检查。扩容只检查本次新增的 etcd 节点，worker 和业务存储不在此门槛范围内。
- 使用独立的 16 MiB 临时测试文件，要求目标文件系统至少剩余 64 MiB；不写裸设备，不覆盖已有数据。测试文件及临时 fio 在完成或失败时清理。
- 检测超时、执行错误、上传校验失败或结果缺失仍会阻止安装，不能通过交互确认跳过。只要任意节点有这些错误或 P99 >50 ms，即使其他节点处于告警区间，也不会提供继续入口。检查依赖节点已有的 `bash`、`timeout`、`sha256sum` 等基础工具，二进制临时放在 `/var/tmp`，该路径需允许执行。

上述时间是压测时长，另外还有 SSH、文件传输和准备开销。20/50 ms 是 ROI 的安装准入策略，不是 etcd 的强制硬件要求。短测用于安装前筛查，不代表长期业务负载下的性能保证。
内置 fio 的版本、来源和校验值见 [fio-linux-static/README.md](fio-linux-static/README.md)。

## 🚀 快速开始

### 1. 编译 ROI

```bash
# 使用 gvm 切换到项目需要的 Go 版本
source ~/.gvm/scripts/gvm
gvm use go1.24

# 编译项目
go build -o roi main.go

# 或安装到系统路径
go build -o /usr/local/bin/roi main.go

# 验证安装
roi --version
```

### 1.1 本地开发验证

```bash
# 全量校验
source ~/.gvm/scripts/gvm && gvm use go1.24 >/dev/null && make check

# 只校验 prepare 相关逻辑
source ~/.gvm/scripts/gvm && gvm use go1.24 >/dev/null && make check-prepare
```

### 2. 单机模式 (开发/测试)

最简单的部署方式，无需配置文件，无需密码：

```bash
# 一键安装,自动安装到本地机器
roi up --single
```

**说明**:
- 自动部署 RKE2 单节点 Kubernetes 集群
- 自动安装 Rainbond 平台
- 使用内置 MySQL 和镜像仓库
- 无需 SSH 密码(使用 localhost)
- 约 15-20 分钟完成

访问控制台: http://localhost:7070

### 3. 集群模式 (生产环境)

#### 3.1 准备配置文件

```bash
# 复制示例配置
cp examples/cluster.yaml ./cluster.yaml
```

#### 3.2 编辑配置文件

节点的 `user` 可以填写 root，也可以填写具有 sudo 权限的普通用户。
`password` 是该用户的登录密码；ROI 对非 root 远程用户使用同一个密码执行 sudo，
无需免密 sudo，也无需增加配置字段。一个集群可以混合使用 root 和 sudo 用户。

普通用户需要能够通过 sudo 执行 root 的 `/bin/bash`，且不能要求交互终端（TTY）或额外的多因素认证。
ROI 在连接时验证提权权限，并在每条命令执行时独立认证；密码错误或权限不足会直接报错。
密码只通过 SSH 认证和 sudo 的标准输入发送，不拼入执行命令或输出到日志。

ROI 本身仍需要在 bootstrap 节点以 root 权限启动，例如 `sudo ./roi up -f cluster.yaml`。
本机地址会走本地执行，使用 ROI 进程身份；YAML 的用户名和密码只用于远程 SSH 登录与提权。
安装、扩缩容、删除和源码构建插件操作遵循此规则，`roi download` 和版本查询不需要 root。
配置文件包含登录凭据，请限制文件读取权限（例如 `chmod 600 cluster.yaml`）。

```yaml
# 节点配置
hosts:
  - name: master1
    address: 203.0.113.10
    internalAddress: 192.168.1.10
    user: root
    password: "your-password"  # 修改为实际密码

  - name: worker1
    address: 203.0.113.11
    internalAddress: 192.168.1.11
    user: root
    password: "your-password"

  - name: worker2
    address: 203.0.113.12
    internalAddress: 192.168.1.12
    user: root
    password: "your-password"

  # 角色分配
  roleGroups:
    etcd: [master1]
    master: [master1]
    worker: [worker1, worker2]
    nfs-server: [worker1]

  # Kubernetes 配置
  kubernetes:
    version: v1.28.8+rke2r1
    # 可选：RKE2 CNI，默认 canal；首次安装时可改为 calico
    cni: calico
    # 可选：所有节点都能解析和访问的稳定 RKE2 注册地址，不带协议和端口
    registrationAddress: rke2.internal.example

  # 存储配置
  storage:
    nfs:
      enabled: true
      sharePath: /share/kubernetes
      storageClass:
        enabled: true

    existingStorageClass:
      enabled: false
      # name: managed-nfs-client

  # 镜像仓库配置
  registry:
    external:
      enabled: true
      domain: image.image.com
      namespace: admin
      username: admin
      password: admin
      # scheme 默认为 https；HTTP 仓库显式设置为 http
      # scheme: http
      # 仅用于 HTTPS 自签名证书或不受信证书
      # insecureSkipVerify: false

  # 数据库配置
  database:
    mysql:
      enabled: true
      masterPassword: "YourSecurePassword123"
      replicationPassword: "ReplSecurePass456"

  # Rainbond 配置
  rainbond:
    version: v5.17.0
    namespace: rbd-system
```

说明:

- `address` 用于 ROI 连接节点；`internalAddress` 用于 RKE2 节点注册和集群内部通信。多节点环境建议始终填写所有节点互通的内网 IP。如果只填写公网 IP，但公网安全组未开放 RKE2 所需端口，agent/server 加入集群会失败。
- `kubernetes.registrationAddress` 可填写稳定的 IP 或 DNS 主机名。配置后，其他 server 和 agent 会通过该地址加入集群，并且所有 server 的 API 证书都会包含该地址；不配置时仍使用首个 server 的 `internalAddress`（缺失时使用 `address`）。
- `kubernetes.cni` 默认是 `canal`；必须在集群首次启动前设置，例如 `calico`。Calico 使用每个 Kubernetes Node 的 `InternalIP`，避免多网卡环境按接口枚举顺序误选地址。不要在已经运行的集群中切换 CNI。在线安装仅在配置包含 `calico` 时下载对应架构的 Calico 镜像包；`roi download` 始终下载该包，单架构使用 `rke2-images-calico.linux-<arch>.tar.zst`，`--arch all` 使用 `rke2-images-calico-multiarch.tar.zst`。
- 首次安装选择 `calico`（包括 `multus,calico`）时，ROI 检查所有 Kubernetes server/worker 节点的 CPU。只要包含海光（`vendor_id: HygonGenuine`），整个集群使用 Calico `v3.26.3` / Operator `v1.30.7`；否则使用 Calico `v3.28.1` / Operator `v1.34.3`。仅承担 NFS 等非 Kubernetes 角色的主机不参与选择；CPU 检查失败会终止安装。
- Calico 镜像包须用更新后的 `package-calico-images-multiarch.sh` 重新打包，两套镜像允许全量导入。ROI 仅在 bootstrap server 写入 `/var/lib/rancher/rke2/server/manifests/rke2-calico-config.yaml`（`HelmChartConfig`），设置 `tigeraOperator.version` 和镜像来源，由 Operator 管理对应版本的组件。继续使用 RKE2 自带的 Chart、CRD 和网络默认值，不改镜像 tag。
- 两套组件镜像统一使用 `docker.io/rancher/mirrored-calico-*`，包括海光兼容分支的 Operator `v1.30.7`。CSI 按 RKE2 默认配置禁用，`v3.26.3` 镜像清单不包含 `csi` 和 `node-driver-registrar`，无需混用 `v3.27` 镜像。
- 重试和扩容从已有 HelmChartConfig 读取版本，旧配置未指定版本时查询已安装的 Calico。已有 `v3.28.1` 集群新增海光节点会被阻止，避免扩容触发全网降级。保留 RKE2 自带 CRD 的同时使用旧版 Operator 是兼容性配置，并非完整 Chart 降级；海光实机及该版本组合仍需部署验证。
- 使用 DNS 主机名时，安装前必须保证每个 RKE2 节点都能解析该名称。仅供节点访问时写入各节点 `/etc/hosts` 即可，不需要配置集群内 CoreDNS；地址不要包含 `https://`、端口或路径。
- `storage.nfs.enabled` 和 `storage.existingStorageClass.enabled` 只能二选一。
- 如果 `storage.nfs.enabled=true` 且没有配置 `storage.nfs.server`，必须显式配置 `roleGroups.nfs-server`。
- 如果配置了 `storage.nfs.server`，表示使用外部 NFS，此时不要再配置 `roleGroups.nfs-server`。
- `storage.nfs.storageClass.enabled=true` 时，ROI 会把 NFS Provisioner 创建的 StorageClass 作为默认共享 StorageClass 来源。
- `storage.nfs.storageClass.enabled=false` 时，ROI 不会再从 NFS 自动推导 MySQL/Rainbond 的默认 StorageClass。
- 如果配置了 `storage.existingStorageClass.name`，MySQL 和 Rainbond 会把它作为默认 StorageClass。
- 如果组件级单独指定了 StorageClass，组件级配置优先。
- 如果启用了 `registry.external`，ROI 会为 Rainbond 生成 `Cluster.imageHub` 配置，并覆盖 `rainbond.values.Cluster.imageHub`；同时会为 RKE2/containerd 生成对应的 `registries.yaml` endpoint 和 auth。
- `registry.external.domain` 只写域名或 `host:port`，不要带 `http://` 或 `https://`；`registry.external.scheme` 默认为 `https`，HTTP 仓库需显式设置为 `http`。
- `registry.external.insecureSkipVerify=true` 只适用于 `scheme: https` 的自签名证书或不受信证书；如果 `scheme: http` 同时设置该字段，配置校验会报错。

#### 3.3 执行部署

```bash
# 自动识别当前目录的 cluster.yaml
roi up

# 默认在线安装，节点直接在线拉镜像
roi up

# 显式离线安装
roi up --mode offline

# 或指定配置文件
roi up -f production.yaml
```

说明:

- 多机集群安装时，请在 `cluster.yaml` 中的 `first server` 节点上执行 `roi up`
- 这样后续 NFS/MySQL/Rainbond 阶段才能直接复用本机的 `/etc/rancher/rke2/rke2.yaml`

**安装流程**:
```
[1/5] prepare            → 环境校验 + 自动修复 + 修复后验证
[2/5] rke2               → Kubernetes 集群安装
[3/5] nfs                → NFS 存储配置
[4/5] mysql              → MySQL 主从集群部署
[5/5] rainbond           → Rainbond 平台部署
```

约 30-40 分钟完成全部安装。

### 4. 阶段化执行(高级)

ROI 支持单独执行任意安装阶段：

```bash
# 只安装 RKE2
roi up --stage rke2

# 只安装 RKE2 和 NFS
roi up --stage rke2,nfs

# 重新安装 Rainbond（顺序仍固定）
roi up --stage rainbond,rke2
```

说明:

- `prepare` 是 `roi up` 的内置阶段，用户不再单独执行环境检查或系统优化。
- 当使用 `--stage` 时，ROI 仍会先执行 `prepare`，然后按固定顺序执行选中的阶段：`rke2 -> nfs -> mysql -> rainbond`。
- `prepare` 不包含在 `--stage` 中，像 `--stage rke2,nfs` 只会执行 `prepare -> rke2 -> nfs`，不会执行 `mysql` 和 `rainbond`。

### 5. 节点扩缩容

从当前版本开始，节点生命周期统一收敛到 `roi up`：

```bash
# 显式新增节点
roi up --add-nodes worker-2,worker-3

# 显式删除工作节点
roi up --prune-nodes worker-2
```

说明:

- bare `roi up` 不会再根据 `cluster.yaml` 的节点变更自动扩缩容。
- 如果 ROI 检测到 live cluster 和 `cluster.yaml` 存在节点 diff，会直接提示重新使用 `--add-nodes`、`--prune-nodes`，或二者组合。
- `--add-nodes` 和 `--prune-nodes` 可组合用于同一次节点替换，但都不能和 `--stage`、`--single` 组合。
- 使用 `--prune-nodes` 时无需预先编辑 `cluster.yaml`；目标节点应继续保留在 `hosts` 和 `roleGroups` 中。执行前 ROI 会将原配置备份为 `cluster.yaml.before-prune-nodes`，完成下线后自动清理节点引用，并在有效配置顶部注释已删除的节点名。
- 离线扩容时，执行机本地必须已有 `offline-packages/` 中的 RKE2/Rainbond 离线包；如果集群启用了 NFS，共享存储目标节点还必须预先安装 `nfs-utils` 或 `nfs-common`。

## 📚 详细文档

### 配置参考

完整配置选项请参考：[配置参考手册](docs/configuration-reference.md)

### 命令参考

#### roi up - 安装集群

```bash
# 单机模式
roi up --single

# 集群模式(自动识别 cluster.yaml，默认在线安装)
roi up

# 显式离线安装
roi up --mode offline

# 允许 amd64/arm64 节点混合部署（包括 master、etcd 和 worker）
roi up --multiarch

# 指定配置文件
roi up -f production.yaml

# 显式新增节点
roi up --add-nodes worker-2,worker-3

# 显式删除工作节点
roi up --prune-nodes worker-2

# 阶段化执行
roi up --stage rke2
roi up --stage rke2,nfs,rainbond
```

**主要Flags**:
- `--single`: 单机安装模式(无需密码,无需配置)
- `-f, --file`: 配置文件路径(默认 cluster.yaml)
- `--mode`: 安装包模式，`online`(默认) 或 `offline`
- `--multiarch`: 允许 master、etcd 和 worker 节点混合使用 amd64/arm64；离线安装需先执行 `roi download --arch all`
- `--add-nodes`: 显式指定要加入 live cluster 的节点列表
- `--prune-nodes`: 显式指定要从 live cluster 中移除的工作节点列表
- `--k8s-version`: Kubernetes 版本(仅单机模式)
- `--rainbond-version`: Rainbond 版本(仅单机模式)

**执行要求**:
- 多机安装时，`roi up` 必须运行在 `cluster.yaml` 对应的 `first server` 节点上

**阶段Flags**:
- `--stage`: 逗号分隔的阶段列表，可选值为 `rke2`、`nfs`、`mysql`、`rainbond`
- `prepare` 不属于 `--stage`，只要指定了 `--stage`，ROI 仍会先自动执行 `prepare`
- `--stage` 中的填写顺序不会影响真实执行顺序，始终按 `rke2 -> nfs -> mysql -> rainbond` 排序执行

**节点生命周期 Flags**:
- `--add-nodes` 和 `--prune-nodes` 只用于已有 live cluster 的扩缩容，不会触发整套安装 phase
- `--add-nodes` 和 `--prune-nodes` 必须显式指定节点名，ROI 不会自动替你选择所有变更节点
- 节点替换场景可同时传入 `--add-nodes` 和 `--prune-nodes`
- 使用 `--prune-nodes` 时保持 `cluster.yaml` 原样；命令开始前会生成 `<配置文件>.before-prune-nodes` 原样备份。每个节点成功下线后，ROI 会自动从 `hosts` 和全部 `roleGroups` 中移除该节点，并在文件顶部累计 `# ROI pruned nodes: ...` 注释
- `--prune-nodes` 仅允许删除 RKE2 worker agent；control-plane、etcd 和内置 NFS 节点会被安全检查阻止

#### roi recover-config - 恢复 cluster.yaml

当集群最初由 ROI 安装、但原始 `cluster.yaml` 丢失时，可以在 RKE2 server/master 节点上从 live cluster 重新生成配置草稿：

```bash
# 默认读取 /etc/rancher/rke2/rke2.yaml，输出到 cluster.yaml
roi recover-config

# 指定输出文件
roi recover-config -o recovered-cluster.yaml

# 覆盖已有文件
roi recover-config -o cluster.yaml --overwrite

# 指定 kubeconfig 和 SSH 用户
roi recover-config --kubeconfig /etc/rancher/rke2/rke2.yaml --user root
```

说明:

- `recover-config` 只读取 Kubernetes 资源并写出本地 YAML，不会修改集群。
- 节点名、节点 IP、基础角色、NFS/StorageClass、Rainbond 版本和 `roi.enterpriseID` 会尽量从 live cluster 中恢复。
- SSH 密码无法从 Kubernetes 恢复，生成文件中的 `hosts[].password` 会写成 `changeme`，复用前必须手工修改。
- 默认不会覆盖已有输出文件；如需覆盖，显式添加 `--overwrite`。

## 🔧 高级功能

### Prepare 阶段

ROI 在安装前会自动执行 `prepare` 阶段，包含：

**环境校验**: 拓扑、节点可达性、系统前提、安装路径空间等

**自动修复**: swap、sysctl / kernel modules、limits、NetworkManager RKE2 canal 配置和 nm-cloud-setup 禁用等 ROI 可安全托管的系统项

**修复后验证**: 确认自动修复真正生效，再进入后续安装流程

如果你需要在真实 Linux 服务器上补一层 smoke 验证，可以直接从本机执行：

```bash
ssh root@<server-ip> 'bash -s' < script/prepare-smoke.sh
```

如果仓库已经在目标机上，也可以直接执行：

```bash
bash script/prepare-smoke.sh
```

这个脚本会检查 `prepare` 最关键的落地项：swap、firewalld/ufw、SELinux、sysctl、内核模块、limits、NetworkManager 配置文件和运行时值。

### MySQL 主从集群

启用 MySQL 后，ROI 会自动部署主从复制架构：

- **Master**: 第 1 个 worker 节点（或第 1 个 master）
- **Slave**: 第 2 个 worker 节点（或第 2 个 master）
- **自动复制**: 数据自动同步到 Slave
- **持久化**: hostPath 方式存储在 `/opt/rainbond/mysql`

### 外部镜像仓库

如果配置了 `registry.external`，ROI 会把该仓库写入 Rainbond 的 `Cluster.imageHub` 配置：

- **domain**: 镜像仓库域名
- **namespace**: 默认镜像命名空间
- **username/password**: 镜像拉取认证信息

## 📊 安装后验证

### 检查 Kubernetes 集群

```bash
# 导出 kubeconfig
export KUBECONFIG=./kubeconfig

# 查看节点
kubectl get nodes

# 查看所有 Pod
kubectl get pods -A

# 查看 Rainbond 组件
kubectl get pods -n rbd-system
```

### 访问 Rainbond 控制台

```bash
# 默认访问地址
http://<gateway-node-ip>:7070
```

**默认账号**: admin

## 🚢 发版

Rainbond 发新版本后，roi 侧只需运行 `scripts/bump-rainbond-version.sh <vX.Y.Z-release>` 或触发 `release-from-rainbond` 工作流，详见 [docs/release.md](docs/release.md)。

## 🐛 故障排查

详细的故障排查指南请参考：[TROUBLESHOOTING.md](docs/TROUBLESHOOTING.md)

### 常见问题

1. **SSH 连接失败**: 检查 SSH 连通性、防火墙、SSH 服务
2. **Prepare 阶段失败**: 根据终端输出修复阻断项后重新执行 `roi up`
3. **RKE2 安装失败**: ROI 会在终端直接输出阶段进度、关键日志摘录、可能原因和详情日志命令
4. **MySQL 初始化失败**: 查看 MySQL Pod 日志和数据目录权限
5. **外部镜像仓库拉取失败**: 检查 `registry.external` 配置、网络连通性和认证信息
6. **NFS 导出失败**: ROI 会记录本次共享目录、能从 `exportfs` 错误中识别的报错目录、原始输出（脱敏并限长）、目录元数据、文件系统/挂载来源、匹配的 exports 文件行号，以及内核和 NFS 软件包版本。这些信息同时附在现有 `step_failed` 事件中，便于远程排查。采集只在导出失败时运行，总等待上限 8 秒；工具缺失或采集超时不会覆盖原始安装错误。报错目录与配置路径不同只表示需要进一步核对，不直接认定为历史配置或用户误操作。诊断不会修改导出配置、自动重试导出或切换共享目录。

## 📖 更多文档

- [快速开始指南](docs/quick-start.md)
- [生产环境部署指南](docs/production-checks-guide.md)
- [故障排查指南](docs/TROUBLESHOOTING.md)
- [Week 1-10 开发总结](docs/)
- [v1 → v2 迁移指南](docs/v2-migration-guide.md)

## 🤝 贡献

欢迎贡献代码、报告问题或提出建议！

1. Fork 本仓库
2. 创建特性分支 (`git checkout -b feature/AmazingFeature`)
3. 提交更改 (`git commit -m 'Add some AmazingFeature'`)
4. 推送到分支 (`git push origin feature/AmazingFeature`)
5. 创建 Pull Request

## 📄 许可证

本项目采用 Apache License 2.0 许可证。详见 [LICENSE](LICENSE) 文件。

## 🙏 致谢

- [RKE2](https://docs.rke2.io/) - Kubernetes 发行版
- [Rainbond](https://www.rainbond.com/) - 云原生应用平台

## 📞 支持

- 📧 Email: support@goodrain.com
- 💬 Slack: [Rainbond Community](https://slack.goodrain.com)
- 📚 文档: https://www.rainbond.com/docs
- 🐛 问题反馈: https://github.com/rainbond/rainbond-offline-installer/issues

---

**Made with ❤️ by Rainbond Team**
