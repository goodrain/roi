# ROI Worker 与 CNB 异构架构安装设计

## 一、项目背景

### 1.1 现状

ROI 当前分别支持纯 amd64 集群和纯 arm64 集群，但离线制品准备、下载和 RKE2 bootstrap 镜像投放都以运行 ROI 的本机架构为中心：

- `roi download --arch` 一次只生成一个架构的包清单；
- `PrepareLocal` 只准备本机架构的 RKE2 二进制、checksum 和镜像包；
- bootstrap 节点导入本架构的 RKE2/Rainbond 单架构镜像包；
- 其他节点只接收本机架构的 RKE2 二进制，通过 RKE2 Embedded Registry Mirror 获取镜像；
- `roi up` 的 `prepare` 当前只检查节点是否为受支持架构，不检查集群角色对应的架构一致性；
- `--add-nodes` 走独立 lifecycle pipeline，不执行普通安装的 `phasePrepare`；
- `roi addon sourcebuild` 当前只按一个全局 `Arch` 选择 CNB 包，并将同一包分发到所有 `rbd-chaos` 节点；
- CNB builder/run 镜像当前从一个 chaos 节点推送到共享 Rainbond 镜像仓库，单架构 archive 中的 tag 只包含一个平台 manifest。

### 1.2 目标

首版为 ROI 增加显式的 worker 异构安装模式，支持以下集群形态：

```text
master/etcd: 全部 amd64 或全部 arm64
worker-only: 可以同时包含 amd64 和 arm64
```

通过两个独立参数控制制品下载和安装行为：

```bash
roi download --arch all
roi up --multiarch
roi addon sourcebuild --multiarch
```

其中 `roi download --arch all` 下载一个已经包含完整 OCI Index 的 CNB multiarch 镜像包和两套分架构依赖包；`roi addon sourcebuild --multiarch` 按 `rbd-chaos` 节点的真实架构分发依赖，将同一个 multiarch 镜像包导入所有 chaos 节点，并直接把 archive 中的多架构 builder/run tag 推送到共享仓库。

未使用新参数时，保持现有单架构安装和 CNB 初始化流程兼容。

### 1.3 非目标

首版不包含：

- master 节点之间的异构安装；
- etcd 节点之间的异构安装；
- master 和 etcd 节点集合之间的异构安装；
- 自动生成多架构镜像包；
- 在 ROI 运行时合并单架构 manifest、生成 OCI Index 或维护临时架构 tag；
- 自动为已有单架构集群预热另一架构的 RKE2/Rainbond 镜像；
- 为当前缺少 ARM 镜像的 PHP builder/run 补制品；
- 修改 Rainbond 构建任务的架构字段、调度逻辑或 ARM PHP 错误处理；
- 在 `cluster.yaml` 中增加 multiarch 持久化配置；
- 修改 Rainbond Helm Chart、NFS Chart 或 MySQL Chart 的业务配置。

RKE2、Rainbond 和 CNB 多架构镜像包由发布侧生成并保证 OCI Index、子 manifest 和 blobs 完整。ROI 负责下载、校验文件存在、投放、导入和安装编排；CNB 依赖包仍由发布侧分别生成 amd64、arm64 两份。

## 二、用户旅程

### 2.1 离线安装

1. 发布人员生成并发布以下镜像包：

   ```text
   rke2-images-multiarch.tar.zst
   rainbond-images-<artifact-version>-multiarch.tar.zst
   cnb-images-multiarch.tar.zst
   cnb-packages-amd64.tar.zst
   cnb-packages-arm64.tar.zst
   ```

2. 安装人员在有网络的环境下载完整离线制品：

   ```bash
   roi download --arch all
   ```

3. 将 `offline-packages` 目录和与 bootstrap 节点架构一致的 ROI 二进制复制到离线环境。

4. 在 `cluster.yaml` 指定的 bootstrap server 节点执行：

   ```bash
   roi up --mode offline --multiarch
   ```

5. ROI 在 `prepare` 阶段连接所有节点，检测真实 CPU 架构，并验证所有 master/etcd server 节点架构一致。

6. ROI 在 bootstrap 节点投放两个 multiarch 镜像包，并根据每个节点的真实架构分发对应的 RKE2 二进制和 checksum。

7. 其他 server 和 worker 加入集群后，通过 Embedded Registry Mirror 获取与本机平台匹配的镜像 manifest 和 blobs。

### 2.2 在线安装

安装人员执行：

```bash
roi up --mode online --multiarch
```

ROI 下载并投放 multiarch RKE2/Rainbond bootstrap 镜像包。每个节点上的 RKE2 官方安装脚本根据 `uname -m` 下载对应架构的 RKE2 二进制。其余安装流程与离线模式一致。

### 2.3 异构扩容

已有集群首次安装时如果只导入了单架构 RKE2/Rainbond 镜像包，ROI 不会在扩容流程中自动预热另一架构镜像。安装人员必须先将以下包手动导入一个健康的现有 server 节点：

```text
rke2-images-multiarch.tar.zst
rainbond-images-multiarch.tar.zst
```

手动导入必须保留全部平台内容，例如：

```bash
zstd -d -c <multiarch-archive> | \
  /var/lib/rancher/rke2/bin/ctr \
  -a /run/k3s/containerd/containerd.sock \
  -n k8s.io images import --all-platforms --no-unpack -
```

确认两个 multiarch 包均已导入后，在 `cluster.yaml` 中加入 worker-only 节点并执行：

```bash
roi up --mode offline --multiarch --add-nodes worker-arm-1
```

扩容流程必须在准备 RKE2 制品和修改目标节点前复用相同的架构策略校验。校验输入同时包含 Kubernetes 已注册节点的真实架构和实际角色，以及待新增节点通过 SSH 检测的架构和 YAML 目标角色；新增 master/etcd 节点的架构与现有 server 集合不一致时立即阻断。

上述手动镜像预热只适用于“已有单架构集群首次扩入另一架构 worker”的场景。初始安装时已经导入 multiarch 包的集群无需重复处理，但操作者仍应确认目标平台镜像存在。

`--multiarch` 不写入配置文件，因此异构集群后续执行安装阶段或扩容操作时，操作者仍需显式携带该参数。

### 2.4 CNB 异构初始化

安装人员先准备包含两种架构 CNB 制品的离线目录：

```bash
roi download --arch all
```

集群中全部 `rbd-chaos` 节点为同一架构时，继续执行：

```bash
roi addon sourcebuild
```

此时离线目录由 `--arch all` 生成，没有 `cnb-images-<arch>.tar.zst`，ROI 使用 `cnb-images-multiarch.tar.zst` 作为兼容超集，但 CNB 依赖仍只选择 chaos 节点对应的 `cnb-packages-<arch>.tar.zst`。

如果 `rbd-chaos` 同时包含 amd64 和 arm64，未显式启用异构模式时，ROI 必须在上传任何文件前返回错误：

```text
multiple architectures detected on rbd-chaos nodes:
  amd64: [chaos-amd64-1]
  arm64: [chaos-arm64-1]
rerun with: roi addon sourcebuild --multiarch
```

安装人员确认后执行：

```bash
roi addon sourcebuild --multiarch
```

ROI 按 chaos 节点架构分别分发和解压 `cnb-packages-<arch>.tar.zst`，并将同一个 `cnb-images-multiarch.tar.zst` 分发到全部 chaos 节点。所有节点导入完整 OCI Index 后，ROI 从一个 chaos 发布节点将通用 Ubuntu builder/run multiarch tag 直接推送到 Rainbond 共享镜像仓库。

新增或调整 `rbd-chaos` 节点后，ROI 不在 add-node 流程中自动调和 CNB。操作者需要重新执行：

```bash
roi addon sourcebuild --multiarch
```

### 2.5 状态与错误反馈

架构校验失败时，输出应包含：

- 失败策略，例如“未启用 multiarch”或“server 节点架构不一致”；
- 按架构分组的节点名称；
- 需要使用的命令参数或需要调整的角色配置。

示例：

```text
server node architectures must be identical in multiarch mode:
  amd64: [master-1 master-2]
  arm64: [etcd-3]
only worker-only nodes may use a different architecture
```

## 三、行为与策略设计

### 3.1 命令行为矩阵

| 命令 | 行为 |
|------|------|
| `roi download` | 保持现状，按运行 ROI 的本机架构下载 |
| `roi download --arch amd64` | 保持现状，下载 amd64 制品 |
| `roi download --arch arm64` | 保持现状，下载 arm64 制品 |
| `roi download --arch all` | 下载两套 RKE2 二进制/checksum、RKE2/Rainbond/CNB multiarch 镜像包、两套 CNB 依赖包和通用 Chart |
| `roi up` | 保持现有单架构安装行为 |
| `roi up --multiarch` | 启用 worker 异构策略和 multiarch 镜像包 |
| `roi up --multiarch --stage rke2` | 仅安装 RKE2，但仍先执行异构 prepare 校验 |
| `roi up --multiarch --add-nodes ...` | 使用异构策略扩容 |
| `roi addon sourcebuild` | 检测全部 chaos 节点；单架构时按检测结果处理，混合架构时阻断并提示参数 |
| `roi addon sourcebuild --arch <arch>` | 兼容显式单架构调用；指定值必须与全部 chaos 节点一致 |
| `roi addon sourcebuild --multiarch` | 按 chaos 节点实际架构分发依赖，向全部 chaos 导入 multiarch 镜像包，并直接推送包内多架构镜像 |

`--arch all` 是下载制品选择，`--multiarch` 是安装策略选择，二者不相互推导。

`--multiarch` 与 `--single` 互斥，因为单节点安装不存在异构节点集合。

`sourcebuild --multiarch` 与 `sourcebuild --arch` 互斥：一个全局架构值无法描述混合 chaos 节点。异构参数用于显式授权，不替代对节点真实架构的检测。

### 3.2 节点集合定义

首次安装的架构策略使用 YAML 中的角色关系划分节点，但使用远端 `uname -m` 作为真实架构来源：

```text
serverNodes = union(roleGroups.master, roleGroups.etcd)
workerOnly  = roleGroups.worker - serverNodes
```

节点同时属于 worker 和 master/etcd 时，按 server 节点处理。

`hosts[].arch` 当前没有参与安装决策，本设计不改变该行为，也不使用它代替运行时检测。

### 3.3 架构校验矩阵

| MultiArch | 集群形态 | 结果 |
|-----------|----------|------|
| false | 所有 Kubernetes 节点架构一致 | 通过 |
| false | 任意 master/etcd/worker 节点架构不同 | 阻断 |
| true | server 全 amd64，worker-only 为 amd64/arm64 | 通过 |
| true | server 全 arm64，worker-only 为 amd64/arm64 | 通过 |
| true | master 节点之间架构不同 | 阻断 |
| true | etcd 节点之间架构不同 | 阻断 |
| true | master 集合为 amd64、etcd 集合为 arm64 | 阻断 |
| true | 实际所有节点架构一致 | 通过 |
| 任意 | 存在 amd64/arm64 之外的 Kubernetes 节点 | 阻断 |

扩容时不能只依赖当前 YAML。ROI 必须从 Kubernetes 节点状态读取已注册节点的 `.status.nodeInfo.architecture`，并从 `node-role.kubernetes.io/control-plane`、`node-role.kubernetes.io/master`、`node-role.kubernetes.io/etcd` 等角色标签识别现有 server；再与新增节点的 SSH 架构事实和 YAML 目标角色合并。已注册节点即使不在当前 YAML 中也必须参与校验，架构或角色无法确定时在制品准备前阻断。

推荐增加统一的纯策略模块，输入节点名称、规范化架构和是否属于 server，返回结构化错误。普通 `prepare`、异构扩容和遗留 production checker 复用同一策略，避免产生互相矛盾的校验结果。

建议 finding code：

```text
host.arch.unsupported
cluster.arch.mixed_without_multiarch
cluster.arch.server_mismatch
```

## 四、制品设计

### 4.1 `--arch all` 离线制品集合

```text
install.sh

rke2.linux-amd64.tar.gz
sha256sum-amd64.txt

rke2.linux-arm64.tar.gz
sha256sum-arm64.txt

rke2-images-multiarch.tar.zst
rainbond-images-multiarch.tar.zst

cnb-images-multiarch.tar.zst
cnb-packages-amd64.tar.zst
cnb-packages-arm64.tar.zst

rainbond.tgz
nfs-subdir-external-provisioner-4.0.18.tgz    # 启用 ROI NFS 时
mysql-14.0.3.tgz                              # 启用 MySQL 时
manifest.yaml
```

其中：

- `install.sh` 和 Helm Chart 的 `Arch` 为 `all`；
- 两套 RKE2 二进制和 checksum 保持 `amd64`、`arm64`；
- RKE2、Rainbond 和 CNB 三个 multiarch 镜像包的 `Arch` 为 `all`；
- 两个 CNB 依赖包保持各自的 `amd64`、`arm64`；
- multiarch RKE2 安装中，两份 checksum 都是必需文件；
- 本设计不改变 `--arch amd64` 和 `--arch arm64` 的文件名或下载地址。

### 4.2 multiarch 包地址

ROI 约定从以下地址下载新制品：

```text
https://pkg.rainbond.com/rke2/releases/download/<rke2-version>/rke2-images-multiarch.tar.zst
https://pkg.rainbond.com/roi/rainbond-images-<artifact-version>-multiarch.tar.zst
https://pkg.rainbond.com/roi/cnb-images-multiarch.tar.zst
```

`rke2-images-multiarch.tar.zst` 的发布脚本内置 RKE2 `v1.30.4+rke2r1` GitHub Release 中
`rke2-images.linux-amd64.txt` 和 `rke2-images.linux-arm64.txt` 去重后的镜像引用，执行时不再下载列表文件。
脚本拉取全部平台内容后，通过 containerd 导出自包含的 multiarch OCI archive。

RKE2、Rainbond 和 CNB 的 multiarch 打包脚本均为独立脚本，各自包含 containerd 拉取、校验、导出、
清理和可选上传逻辑，不依赖同目录下的公共 shell 库。
成功导出 archive 后，脚本必须先通过 `ctr images remove --sync` 删除本次拉取的本地镜像并触发同步 GC，
再执行可选上传；异常退出时由 trap 清理已拉取镜像和临时 containerd namespace。

本地统一保存为：

```text
offline-packages/rke2-images-multiarch.tar.zst
offline-packages/rainbond-images-multiarch.tar.zst
offline-packages/cnb-images-multiarch.tar.zst
```

### 4.3 CNB 处理

`roi download --arch all` 在包含 `sourcebuild` 组件时下载：

```text
cnb-images-multiarch.tar.zst
cnb-packages-amd64.tar.zst
cnb-packages-arm64.tar.zst
```

Analyzer 对 `all` 展开两次 `GetCNBPackages`，并只增加一次 CNB multiarch 镜像包。manifest 中 `cnb-images-multiarch.tar.zst` 的 `Arch` 为 `all`，两个依赖包保留真实架构。默认下载包含 sourcebuild 时必须得到三个文件；`--components sourcebuild` 只下载这三个文件。

`cnb-images-multiarch.tar.zst` 必须是能够保留 OCI Index 的 archive，而不是把两个单平台 tar 拼接或改名。包内 builder、run 和 BuildKit 的公共 tag 必须指向包含 `linux/amd64`、`linux/arm64` 子 manifest 的 OCI Index，并包含两个平台所引用的 config 和全部 layers。PHP builder/run 允许继续只包含 amd64 manifest。

`--arch amd64` 和 `--arch arm64` 继续使用现有 `cnb-images-<arch>.tar.zst` 与 `cnb-packages-<arch>.tar.zst`，不得构造 `cnb-packages-all.tar.zst`。

### 4.4 制品版本策略

- RKE2 multiarch 镜像包继续由 RKE2 版本目录区分；
- Rainbond multiarch 镜像包远端文件名携带 `artifact-version`，本地与单架构流程一样保存为固定名称，manifest 中记录 Rainbond 版本；
- CNB multiarch 镜像和分架构依赖沿用现有固定版本策略，不在本设计中新增 SHA、版本文件或缓存失效机制。

## 五、安装流程设计

### 5.1 参数传递

在 `pkg/options.InstallOptions` 增加：

```go
MultiArch bool
```

参数传递链路：

```text
roi up --multiarch
  -> InstallOptions.MultiArch
  -> ClusterScope.Options.MultiArch
  -> preflight architecture policy
  -> KubernetesService
  -> RKE2 Service
  -> RKE2 Installer
  -> add-node lifecycle pipeline
```

`newUpClusterScope` 和正式创建 `install.Executor` 的两条路径必须同时传递该字段，否则首次安装和扩容会出现行为差异。

### 5.2 prepare 阶段

`HostValidator` 已经对每个节点执行 `uname -m`。改造后应：

1. 将 `x86_64/amd64` 规范化为 `amd64`；
2. 将 `aarch64/arm64` 规范化为 `arm64`；
3. 收集 `host -> arch` 事实；
4. 根据 `roleGroups.master` 和 `roleGroups.etcd` 标记 server 节点；
5. 识别实际 bootstrap server；启用 `--multiarch` 时要求该节点为 `arm64`；
6. 调用统一架构策略；
7. 将策略错误写入 prepare report，阻断后续 remediation 和安装。

扩容流程不会进入普通 `phasePrepare`，因此 `AddNodes` 必须在 `Preparing RKE2 Artifacts` 之前增加架构校验步骤，并复用同一策略。该步骤应：

1. 从一个健康 server 获取全部 Kubernetes 已注册节点；
2. 读取每个已注册节点的架构和 server/worker 角色；
3. 通过 SSH 检测全部待新增节点的真实架构；
4. 使用 YAML 获取待新增节点的目标角色；
5. 合并现有节点与新增节点后执行统一策略；
6. 任一已有节点的架构或角色无法确定时阻断扩容。

扩容校验只负责架构策略，不自动向已有单架构集群导入另一架构镜像；该前置条件按 2.3 节由操作者手动完成。

### 5.3 离线 RKE2 制品准备

未启用 multiarch 时，`PrepareLocal` 保持现状。

启用 multiarch 时，`PrepareLocal` 必须准备：

```text
rke2.linux-amd64.tar.gz
sha256sum-amd64.txt
rke2.linux-arm64.tar.gz
sha256sum-arm64.txt
rke2-images-multiarch.tar.zst
rainbond-images-multiarch.tar.zst
install.sh
```

节点安装时继续通过远端 `uname -m` 选择并上传：

```text
rke2.linux-<node-arch>.tar.gz
sha256sum-<node-arch>.txt
install.sh
```

大镜像包仍然只投放到第一个 bootstrap server，其他节点不上传镜像包。

RKE2 multiarch archive 的 Docker 兼容 manifest 固定选择 `linux/arm64`。因此首次执行
`roi up --multiarch` 时，bootstrap server 必须为 arm64；其他 server 仍需与 bootstrap
保持同架构，worker-only 节点允许为 amd64 或 arm64。已有集群执行 add-node 时不重新施加
bootstrap 限制，继续由扩容架构策略校验新增节点角色。

### 5.4 bootstrap multiarch 镜像投放

现有 `rke2-install.sh` 只自动匹配架构相关文件名：

```text
rke2-images.<linux-arch>.*
rke2-images-*.<linux-arch>*
rainbond-images-<arch>*
```

因此不能依赖脚本自动处理新的 `*-multiarch.tar.zst`，也不应将 multiarch 包伪装成单架构文件名。

ROI 应在启动 bootstrap RKE2 服务前显式执行：

```text
mkdir -p /var/lib/rancher/rke2/agent/images
copy/upload rke2-images-multiarch.tar.zst
copy/upload rainbond-images-multiarch.tar.zst
```

目标路径：

```text
/var/lib/rancher/rke2/agent/images/rke2-images-multiarch.tar.zst
/var/lib/rancher/rke2/agent/images/rainbond-images-multiarch.tar.zst
```

RKE2 启动时由现有 image preloader 导入 archive。ROI 默认的 RKE2 `v1.30.4+rke2r1` 所使用的 preloader 调用 `client.Import(..., containerd.WithAllPlatforms(true), containerd.WithSkipMissing())`，能够在 bootstrap 节点保留 OCI Index 的全部平台内容。因此，同一个 tag 可以同时加载 amd64、arm64 子 manifest，不存在 tag 冲突。

`WithSkipMissing()` 也意味着 preloader 不负责证明 archive 中每个子 manifest 引用的 blobs 都完整。发布侧必须保证 multiarch archive 自包含全部平台内容，并通过真实 ARM worker 离线拉取验收。multiarch 模式下，artifact path 中不再放置单架构 RKE2/Rainbond 镜像包，避免单平台 manifest 覆盖 OCI Index。

### 5.5 在线安装

启用 multiarch 时：

1. `prepareOnlineBootstrapImages` 选择并下载两个 multiarch 镜像包；
2. ROI 将它们投放到 bootstrap 的 `agent/images`；
3. 每个节点执行在线 RKE2 安装脚本；
4. 安装脚本根据本机架构下载原生 RKE2 二进制；
5. 非 bootstrap 节点不下载 multiarch 大包，通过 Embedded Registry Mirror 获取镜像。

未启用 multiarch 时，继续下载和投放 bootstrap 本机架构的镜像包。

### 5.6 Embedded Registry Mirror

server 和 agent 继续配置：

```yaml
embedded-registry: true
```

bootstrap containerd 中同一镜像 tag 必须指向包含 amd64/arm64 manifest 的 OCI Index。ARM worker 请求 tag 时，由 containerd 选择 arm64 manifest，再通过 Embedded Registry Mirror 获取对应 blobs。

本设计不改变现有镜像仓库 mirror 列表。发布侧必须保证 multiarch 包内镜像引用使用已配置的 registry；如引入新 registry，需要同步扩展 `registries.yaml` mirror 配置。

首版不新增 Embedded Registry Mirror 的 `5001/9345` 端口连通性预检，继续沿用现有系统和网络准备流程。

### 5.7 CNB chaos 节点架构策略

`roi addon sourcebuild` 在 `check-cluster` 阶段获取全部显式 `rbd-chaos` 节点；如果未配置则沿用现有 master fallback。随后通过 SSH 执行 `uname -m`，规范化为 `amd64` 或 `arm64`，并生成：

```text
chaosNodesByArch[amd64] = [...]
chaosNodesByArch[arm64] = [...]
```

在检查所有节点和所需本地文件后，才能进入上传阶段。策略如下：

| chaos 实际架构 | 参数 | 结果 |
|----------------|------|------|
| 单一架构 | 无 | 使用检测到的架构，不再以运行 ROI 的机器架构为准 |
| 单一架构 | `--arch` 相同 | 通过，兼容现有显式调用 |
| 单一架构 | `--arch` 不同 | 阻断并列出节点实际架构 |
| 单一架构 | `--multiarch` | 通过，按一个架构分组执行，便于统一重跑命令 |
| amd64 + arm64 | 无 | 在任何上传前阻断，提示增加 `--multiarch` |
| amd64 + arm64 | `--arch` | 阻断，提示 `--arch` 不能描述异构节点 |
| amd64 + arm64 | `--multiarch` | 通过，按两个架构分组执行 |
| 存在其他架构 | 任意 | 阻断 |

`sourcebuild.Config` 从单一 `Arch` 扩展为 `Arch`、`MultiArch` 与运行时架构分组。分发规则为：

```text
amd64 chaos -> cnb-packages-amd64.tar.zst + cnb-images-multiarch.tar.zst
arm64 chaos -> cnb-packages-arm64.tar.zst + cnb-images-multiarch.tar.zst
```

CNB 镜像包选择规则为：

| 命令与本地文件 | 选择结果 |
|----------------|----------|
| `sourcebuild --multiarch` | 必须使用 `cnb-images-multiarch.tar.zst` |
| 单架构 sourcebuild，存在 `cnb-images-<arch>.tar.zst` | 优先使用单架构包，保持现有行为 |
| 单架构 sourcebuild，仅存在 `cnb-images-multiarch.tar.zst` | 使用 multiarch 包作为兼容超集 |
| 单架构 sourcebuild，两种包都不存在 | 在上传前阻断 |

每个分组沿用现有目标位置：依赖包解压至 `/opt/rainbond/grdata/cnb`，同一个镜像包临时上传至 `/tmp/cnb-images-multiarch.tar.zst`。所有 chaos 节点必须执行：

```bash
zstd -d -c /tmp/cnb-images-multiarch.tar.zst | \
  /var/lib/rancher/rke2/bin/ctr \
  -a /run/k3s/containerd/containerd.sock \
  -n k8s.io images import --all-platforms --no-unpack -
```

`--all-platforms` 是必需参数，防止导入过程只保留当前节点平台的子 manifest 和 blobs。BuildKit 镜像无需推送到共享仓库，但必须通过 multiarch archive 在每个 chaos 节点本地导入成功。首版接受向每个 chaos 节点传输和保存完整 multiarch archive，不增加按平台裁剪优化。

选择 multiarch 镜像包时不能沿用当前仅检查本机默认平台内容的跳过逻辑。ROI 必须执行上述全平台导入，允许 containerd 对已经存在的 blobs 去重；选择单架构镜像包时继续沿用现有存在性检查和导入流程。

依赖目录新增 ROI 管理的架构标记，例如 `/opt/rainbond/grdata/cnb/.roi-cnb-arch`。只有 `BP_DEPENDENCY_MIRROR`、`dist/` 和架构标记三者均符合预期时才允许跳过解压；旧版本没有架构标记，或标记与节点实际架构不一致时，必须重新解压正确的 `cnb-packages-<arch>.tar.zst` 并更新标记。

### 5.8 CNB 共享仓库多架构镜像

CNB multiarch archive 已由发布侧生成完整 OCI Index，因此 ROI 不再合并单架构 manifest。全部 chaos 节点导入完成后，ROI 选择第一个健康 chaos 节点作为发布节点；发布节点的 CPU 架构不影响推送，因为 containerd content store 中已经包含完整 index 及两个平台的内容。

异构模式对每个需要进入 Rainbond 共享仓库的 builder/run 镜像执行：

1. 确认发布节点上的源 tag 指向 archive 中的 OCI Index 或发布侧提供的单平台 manifest；
2. 使用现有镜像映射将源 tag retag 为内置 `goodrain.me` 或外部 registry 的 canonical tag；
3. 使用现有 registry 认证、HTTP/HTTPS 和不安全 TLS 参数执行 `ctr images push`；
4. push 时不得指定单一 `--platform`，由 containerd 沿根 descriptor 推送完整 index、子 manifest、config 和 layers；
5. 以 `ctr` 推送成功作为发布完成条件；现有 registry 存在性检查可以用于状态显示，但不能在 multiarch 包路径上阻止 push。

multiarch 模式不能沿用“canonical tag 返回 HTTP 200 就跳过”的现有幂等逻辑，因为仓库中可能残留旧的单架构 manifest。为确保从单架构 sourcebuild 升级，multiarch 模式每次都应以 archive 中的根 descriptor 重新 retag 并 push canonical tag；registry 对已有 blobs 的去重由现有 push 流程处理。

本方案不创建 `<tag>-roi-amd64`、`<tag>-roi-arm64` 临时 tag，不使用 `curl` PUT manifest，也不新增 ORAS、Docker、Crane 等发布工具或 Registry Bearer Token 处理。目标 registry 的访问继续从 chaos 发布节点发起，保持现有网络边界。

当前包的能力边界：

- `ubuntu-noble-builder` 和 `ubuntu-noble-run` 的根 tag 同时具有 amd64、arm64 子 manifest；
- `buildkit` 的根 tag 同时具有两个平台，并通过完整 archive 留在各 chaos 节点本地；
- `builder-jammy-full` 和 `run-jammy-full` 继续只包含 amd64 manifest，canonical tag 仍为 amd64-only；
- ARM PHP 构建能力属于 Rainbond 和发布侧范围，本设计只记录当前制品限制，不增加 ROI 检测、提示、调度或构建阻断逻辑。

## 六、兼容性与失败处理

### 6.1 向后兼容

- 不带 `--multiarch` 时，继续使用 `rke2-images.linux-<arch>.tar.zst` 和 `rainbond-images-<arch>.tar.zst`；
- `roi download`、`--arch amd64`、`--arch arm64` 行为不变；
- 原有单架构离线目录无需重新制作；
- 不修改 `cluster.yaml` schema；
- 不修改现有 Chart 文件名和安装顺序；
- 单架构 `roi addon sourcebuild` 继续支持 `--arch`，但默认架构改为从 chaos 节点检测，避免 ROI 运行节点与 chaos 架构不一致时选错包；
- 混合 chaos 节点只有显式传入 `sourcebuild --multiarch` 才放行；
- 单架构 sourcebuild 优先使用 `cnb-images-<arch>.tar.zst`；离线目录只有 `cnb-images-multiarch.tar.zst` 时允许将其作为兼容超集；
- 新增或调整 chaos 节点后，由操作者重新执行 `roi addon sourcebuild --multiarch`，add-node 不自动触发 CNB 调和。

### 6.2 参数错误

以下情况应在任何安装动作前返回错误：

- `roi download --arch` 不是 `amd64`、`arm64` 或 `all`；
- `roi up --multiarch --single`；
- `roi addon sourcebuild --multiarch --arch <arch>`；
- chaos 节点存在多个架构但 sourcebuild 未携带 `--multiarch`；
- sourcebuild 显式 `--arch` 与 chaos 节点实际架构不一致；
- `sourcebuild --multiarch` 缺少 `cnb-images-multiarch.tar.zst` 或任一实际 chaos 架构对应的 CNB 依赖包；
- `--multiarch --mode offline` 缺少任一必需 multiarch 制品；
- server 节点架构不一致；
- 未启用 `--multiarch` 但集群节点架构不一致。

### 6.3 风险

| 风险 | 处理 |
|------|------|
| RKE2/Rainbond multiarch 镜像包体积和导入时间增加 | 仍只向 bootstrap 投放一次，保留下载缓存 |
| 包名为 multiarch 但内容仍是单平台 | 发布侧在上传前验证 OCI Index；集成测试使用 ARM worker 实际拉取 |
| 相同 tag 的两个单架构包互相覆盖 | multiarch 模式只投放真正的 multiarch archive，不同时投放单架构镜像包 |
| 扩容绕过普通 prepare 或遗漏 YAML 外节点 | add-node 合并 Kubernetes 实时节点事实和新增节点事实后复用统一架构策略 |
| 已有单架构集群缺少另一平台镜像 | 文档要求扩容前手动向一个健康 server 导入 RKE2/Rainbond multiarch 包 |
| 操作者异构重跑时遗漏参数 | 无参数时检测到混合架构并提示使用 `--multiarch` |
| Rainbond/NFS/MySQL 工作负载包含单平台镜像 | 发布侧镜像审计和真实异构集群验收阻断发布 |
| CNB multiarch archive 缺少子 manifest 或 blobs | 导入显式使用 `--all-platforms`，发布侧验证包内容，集成测试从两个平台拉取 |
| 仓库已有旧的 CNB 单平台 canonical tag | multiarch 模式不按 HTTP 200 跳过，始终用 archive 根 descriptor 重新 push |
| CNB 依赖包被发到错误架构节点 | 以 chaos 节点远端 `uname -m` 分组，上传前一次性校验所有包 |
| CNB multiarch 包向所有 chaos 分发导致传输和磁盘增加 | 首版接受完整分发以保证本地 BuildKit 可用，不做按平台裁剪 |
| CNB 依赖树按文件名过滤可能漏分架构文件 | 发布侧验证包内容；分别在 amd64/arm64 chaos 上执行真实构建验收 |
| ARM 缺少 PHP builder/run | 在设计和发布说明中记录能力边界；补齐制品前不声明 ARM PHP 支持 |

## 七、实施范围与测试

### 7.1 预计修改范围

| 模块 | 文件 | 变更 |
|------|------|------|
| CLI | `cmd/roi/up.go` | 增加 `--multiarch`，传递到首次安装和 lifecycle scope |
| CLI | `cmd/roi/download.go` | 接受 `--arch all`，选择一个 CNB multiarch 镜像包和两套依赖包 |
| Addon CLI | `cmd/addon/sourcebuild.go` | 增加 `--multiarch`，校验与 `--arch` 互斥，取消以 ROI 本机架构作为默认值 |
| Options | `pkg/options/options.go` | 增加 `MultiArch bool` |
| Architecture policy | `internal/check/...` | 规范化架构并实现可复用策略 |
| Prepare | `internal/check/preflight/validate_host.go` | 收集架构事实并执行策略 |
| Legacy check | `internal/check/production/checker.go` | 与新策略对齐，避免继续无条件拒绝 worker 异构 |
| Package analyzer | `pkg/packages/analyzer.go` | 生成 `all` 包清单，通用包去重，CNB 依赖按架构展开 |
| RKE2 packages | `pkg/packages/rke2.go` | 定义两套二进制/checksum和 multiarch 镜像包 |
| Rainbond packages | `pkg/packages/rainbond.go` | 定义 multiarch Rainbond 镜像包 |
| CNB packages | `pkg/packages/sourcebuild.go` | 增加 multiarch 镜像包定义，保留分架构依赖和单架构兼容定义 |
| Package mode | `pkg/install/install_mode.go` | multiarch 离线必需文件校验 |
| RKE2 service | `internal/rke2/service.go` | online/offline multiarch 包选择和准备 |
| RKE2 installer | `internal/rke2/installer.go` | 节点原生二进制分发和 bootstrap multiarch 镜像显式投放 |
| Service wiring | `pkg/service/kubernetes.go` | 将 MultiArch 传递给 RKE2 Service |
| Cluster snapshot | `pkg/cluster/status/types.go`、`snapshot.go`、`detector.go` | 保存 Kubernetes 已注册节点的架构和实际角色事实 |
| Expansion | `pkg/cluster/addnode/pipeline.go` | 合并实时集群与新增节点事实，执行架构校验并传递 MultiArch |
| Sourcebuild service | `internal/sourcebuild/service.go` | chaos 架构分组、分架构依赖、multiarch 镜像全平台导入和直接 push |
| Sourcebuild tests | `internal/sourcebuild/service_test.go` | 覆盖策略、分发、`--all-platforms` 导入、直接 push 和错误时序 |

实现时以实际依赖关系为准，可以将架构策略放入新文件以避免扩大现有 HostValidator 职责，但不得在首次安装和扩容中复制两套判定规则。

### 7.2 单元测试

必须覆盖：

- `roi up` 注册并传递 `--multiarch`；
- `--multiarch` 与 `--single` 冲突；
- `roi download --arch all` 包清单准确且没有重复通用 Chart；
- `roi download --arch all` 默认和显式 sourcebuild 均包含一个 `cnb-images-multiarch.tar.zst` 和两个分架构依赖包；
- `roi download --arch all` 不包含 `cnb-images-amd64.tar.zst`、`cnb-images-arm64.tar.zst` 或 `cnb-packages-all.tar.zst`；
- 架构策略矩阵的全部通过和阻断场景；
- 同时具有 worker 和 master/etcd 角色的节点按 server 处理；
- `roi up --multiarch` 离线模式要求两套 RKE2 二进制、两份 checksum 和 RKE2/Rainbond 两个 multiarch 镜像包；
- 每个远端节点只上传对应架构的 RKE2 二进制和 checksum；
- RKE2/Rainbond multiarch 镜像包只有 bootstrap 节点接收；
- 在线 multiarch 模式选择 multiarch 镜像包；
- 非 multiarch 模式继续选择原架构镜像包；
- add-node 在制品准备和节点修改前合并 Kubernetes 实时节点与新增节点事实并执行相同架构策略；
- YAML 中不存在但 Kubernetes 中已注册的 server 仍参与扩容架构校验；
- 已注册节点架构或角色未知时扩容在制品准备前失败；
- sourcebuild 单架构无参数时使用 chaos 实际架构，而不是 `runtime.GOARCH`；
- sourcebuild 混合 chaos 无参数时在上传前失败并提示 `--multiarch`；
- `sourcebuild --multiarch` 与 `--arch` 互斥；
- 单架构 sourcebuild 优先选择存在的单架构镜像包，并在只有 multiarch 镜像包时正确回退；
- 每个 chaos 节点接收同一个 CNB multiarch 镜像包，并只接收与自身架构一致的 CNB 依赖包；
- CNB 镜像导入命令同时包含 `--all-platforms` 和 `--no-unpack`；
- 选择 CNB multiarch 镜像包时不能因本机平台镜像已存在而跳过全平台导入；
- multiarch 镜像包或任一实际节点架构对应的依赖包缺失时，所有节点均不开始上传；
- CNB 依赖架构标记缺失或不匹配时重新解压，匹配时保持幂等跳过；
- 发布节点直接 retag 并通过 `ctr images push` 推送 archive 中已有的 builder/run multiarch index；
- multiarch 模式不创建临时架构 tag，也不通过 curl 或 ORAS 构造、PUT index；
- 已存在 canonical tag 时仍执行 multiarch push，不能仅凭 HTTP 200 跳过；
- 单架构 sourcebuild 保持现有 canonical tag 推送行为。

### 7.3 集成验收矩阵

| 模式 | server | worker | 预期 |
|------|--------|--------|------|
| offline + multiarch | arm64 | arm64 + amd64 | 安装完成 |
| online + multiarch | arm64 | arm64 + amd64 | 安装完成 |
| offline/online + multiarch | amd64 bootstrap | 任意 | prepare 阻断，提示 bootstrap 必须为 arm64 |
| multiarch | amd64 + arm64 server | 任意 | prepare 阻断 |
| non-multiarch | amd64 server | amd64 + arm64 worker | prepare 阻断并提示 `--multiarch` |
| add-node + multiarch | amd64 server | 新增 arm64 worker | 手动导入 RKE2/Rainbond multiarch 包后扩容完成并 Ready |
| add-node + multiarch | amd64 server | 新增 arm64 master/etcd | 扩容前阻断 |
| sourcebuild（无参数） | amd64 chaos | 单一架构 | 选择 amd64 依赖；镜像按本地文件优先级选择并完成初始化 |
| sourcebuild（无参数） | amd64 chaos + `--arch all` 离线目录 | 单一架构 | 回退使用 CNB multiarch 镜像包并完成初始化 |
| sourcebuild（无参数） | amd64 + arm64 chaos | 混合架构 | 上传前阻断并提示 `--multiarch` |
| sourcebuild + multiarch | amd64 + arm64 chaos | 混合架构 | 各节点导入同一个 multiarch 镜像包和对应依赖包，公共 builder/run tag 可解析两个平台 |
| sourcebuild + multiarch | arm64 chaos | 单一架构 | 幂等执行成功，不要求混合架构 |
| sourcebuild + multiarch | 已完成初始化的异构 chaos | 新增 arm64 chaos | 重新执行 addon 后新节点完成 multiarch 镜像和 arm64 依赖初始化 |

离线验收必须确保非 bootstrap 节点无法访问外部镜像仓库，以证明镜像确实通过 Embedded Registry Mirror 获取。

CNB 异构验收必须证明发布节点能够从 archive 根 descriptor 直接 push 完整 multiarch tag，并分别在 amd64、arm64 chaos 节点从 Rainbond 共享仓库拉取与本机匹配的 builder/run manifest。Rainbond 构建任务架构字段、调度逻辑和 ARM PHP 行为不属于 ROI 验收范围。

### 7.4 质量门禁

实现完成后运行：

```bash
go test ./...
go vet ./...
go build ./...
```

所有验证通过后才能提交。

## 八、关键参考代码

| 功能 | 文件 | 当前行为 |
|------|------|----------|
| `roi up` 参数与 lifecycle 分流 | `cmd/roi/up.go` | lifecycle 在普通 phases 前提前返回 |
| 下载架构选择 | `cmd/roi/download.go` | `--arch` 当前仅描述 amd64/arm64 |
| 包清单分析 | `pkg/packages/analyzer.go` | Analyzer 当前只持有一个架构字符串 |
| 离线模式必需文件 | `pkg/install/install_mode.go` | 当前只按 ROI 本机架构检查 |
| prepare runner | `internal/check/preflight/runner.go` | 依次执行 config、host、storage、system settings 校验 |
| 节点架构检查 | `internal/check/preflight/validate_host.go` | 当前只检查是否属于支持集合 |
| 遗留架构一致性检查 | `internal/check/production/checker.go` | 当前无条件拒绝任何混合架构 |
| RKE2 离线包定义 | `pkg/packages/rke2.go` | 当前每次返回单架构二进制和镜像包 |
| Rainbond 离线包定义 | `pkg/packages/rainbond.go` | 当前每次返回单架构镜像包 |
| CNB 离线包定义 | `pkg/packages/sourcebuild.go` | 当前按一个架构返回两个包，ARM 镜像列表不包含 PHP builder/run |
| CNB addon 参数 | `cmd/addon/sourcebuild.go` | 当前默认使用 ROI 进程 `runtime.GOARCH`，只有全局 `--arch` |
| CNB addon 流程 | `internal/sourcebuild/service.go` | 当前把同一架构包发到所有 chaos，并从一个节点推 canonical tag |
| RKE2 本地准备 | `internal/rke2/installer.go` | 当前只准备 bootstrap 本机架构制品 |
| RKE2 集群安装 | `internal/rke2/service.go` | first server -> additional servers -> workers |
| RKE2 镜像脚本匹配 | `script/rke2-install.sh` | 只匹配带本机架构的 RKE2/Rainbond 镜像包名 |
| Embedded Registry 配置 | `internal/rke2/config.go` | server/agent 默认启用 embedded registry |
| 扩容 pipeline | `pkg/cluster/addnode/pipeline.go` | 独立准备制品并安装节点，不执行普通 phasePrepare |
| 集群节点快照 | `pkg/cluster/status/types.go`、`snapshot.go`、`detector.go` | 当前保存节点地址和角色信息，但没有保存节点架构 |

RKE2 默认版本的多平台预加载实现参考：[`k3s/pkg/agent/containerd/containerd.go`](https://github.com/k3s-io/k3s/blob/b11486d3cd4aa40f3102577ab7352de5992ca43d/pkg/agent/containerd/containerd.go#L180-L182)。
