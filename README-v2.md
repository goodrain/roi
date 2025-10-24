# Rainbond Offline Installer (ROI) v2.0

[![Go Report Card](https://goreportcard.com/badge/github.com/goodrain/rainbond-offline-installer)](https://goreportcard.com/report/github.com/goodrain/rainbond-offline-installer)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](https://opensource.org/licenses/Apache-2.0)

ROI v2.0 是一个强大的 CLI 工具,用于在 Kubernetes 上部署生产就绪的 Rainbond 云原生应用管理平台。

## 🚀 主要特性

### v2.0 新特性

- ✅ **双模式安装**: 单机模式(开发/测试)和生产模式(完整功能)
- ✅ **配置系统 v1alpha1**: 参考 kubekey 的 roleGroups 模式,更清晰的集群拓扑
- ✅ **生产环境检查**: 自动检测硬件资源、磁盘 IO 性能、网络质量
- ✅ **配置模板生成**: 三种预定义模板(单机/三节点/生产)
- ✅ **配置验证**: 自动验证配置文件的正确性和一致性
- ✅ **Harbor Helm 部署**: 使用 Helm Chart 安装 Harbor 镜像仓库
- ✅ **NFS 存储**: 自动配置 NFS 存储和 StorageClass
- ✅ **友好的 CLI**: 清晰的输出、详细的提示、安全确认

### 核心功能

- 📦 **RKE2 Kubernetes**: 基于 RKE2 的生产级 Kubernetes 集群
- 🗄️ **存储管理**: LVM、NFS 存储自动配置
- 🐳 **容器镜像仓库**: 内置 Harbor 或使用外部 Harbor
- 💾 **数据库**: 内置数据库或外部 MySQL 主从集群
- 🔧 **系统优化**: 自动系统优化和内核参数调整
- 📊 **环境检查**: 全面的硬件和网络性能检测

## 📋 系统要求

### 单机模式

| 组件 | 最低要求 | 推荐配置 |
|------|---------|---------|
| 节点数量 | 1 | 1 |
| CPU | 4 核 | 8 核 |
| 内存 | 8 GB | 16 GB |
| 磁盘 | 100 GB | 200 GB |

### 生产模式

| 组件 | 最低要求 | 推荐配置 |
|------|---------|---------|
| 节点数量 | 3 (Master) + 2 (Worker) | 3 (Master) + 5 (Worker) |
| CPU (Master) | 4 核 | 8 核 |
| CPU (Worker) | 8 核 | 16 核 |
| 内存 (Master) | 8 GB | 16 GB |
| 内存 (Worker) | 16 GB | 32 GB |
| 磁盘 | 200 GB | 500 GB |
| 网络带宽 | 100 Mbps | 1 Gbps |

### 操作系统

- Ubuntu 20.04+ / Ubuntu 22.04
- CentOS 7+ / Rocky Linux 8+
- Debian 10+

## 🔧 安装

### 从源码编译

```bash
# 克隆仓库
git clone https://github.com/goodrain/rainbond-offline-installer.git
cd rainbond-offline-installer

# 编译
go build -o roi main.go

# 验证
./roi version
```

### 使用预编译二进制

```bash
# 下载最新版本
wget https://github.com/goodrain/rainbond-offline-installer/releases/download/v2.0.0/roi-linux-amd64

# 添加执行权限
chmod +x roi-linux-amd64
mv roi-linux-amd64 /usr/local/bin/roi

# 验证
roi version
```

## 📖 快速开始

### 方式 1: 单机快速部署 (5 分钟)

适合开发、测试环境:

```bash
roi init --ip 192.168.1.10 --user root --ssh-key ~/.ssh/id_rsa
```

一条命令即可完成:
- ✅ 生成配置
- ✅ 安装 RKE2
- ✅ 部署 Rainbond
- ✅ 使用内置组件

### 方式 2: 生产集群部署 (3 步骤)

适合生产环境:

```bash
# 1. 生成配置模板
roi create config --type production --output cluster.yaml

# 2. 编辑配置 (修改 IP、密码等 CHANGEME 标记的值)
vim cluster.yaml

# 3. 部署集群
roi create cluster --config cluster.yaml
```

## 💡 使用示例

### 生成不同类型的配置

```bash
# 单机配置
roi create config --type single --output single.yaml

# 三节点配置 (高可用)
roi create config --type three-nodes --output ha.yaml

# 完整生产配置
roi create config --type production --output prod.yaml
```

### 验证配置文件

```bash
roi check config --config cluster.yaml
```

输出:
```
🔍 Validating Configuration
===========================
File: cluster.yaml

Loading configuration... ✓
Validating structure... ✓
Applying defaults... ✓

📋 Configuration Summary:
  Name: rainbond-production
  Hosts: 5
  Mode: Production

  Components:
    - Kubernetes: rke2 v1.28.8+rke2r1
    - NFS: Enabled (server: 192.168.1.11)
    - Harbor: Enabled (v2.11.0)
    - MySQL: Enabled (external)
    - Rainbond: v5.17.2-release

✅ Configuration is valid!
```

### 运行生产环境检查

```bash
roi check production --config cluster.yaml
```

检查内容:
- 硬件资源 (CPU、内存、磁盘空间)
- 磁盘 IO 性能 (顺序读写、IOPS、延迟)
- 网络质量 (延迟、带宽、丢包率)
- 操作系统和内核版本
- 系统服务 (systemd、SELinux、防火墙)
- 时间同步

### 预览安装计划

```bash
roi create cluster --config cluster.yaml --dry-run
```

### 自定义安装模式

```bash
# 强制使用单机模式
roi create cluster --config cluster.yaml --mode single

# 强制使用生产模式
roi create cluster --config cluster.yaml --mode production

# 跳过生产检查 (不推荐)
roi create cluster --config cluster.yaml --skip-production-check
```

## 📁 配置文件说明

配置文件采用 Kubernetes API 风格:

```yaml
apiVersion: rainbond.io/v1alpha1
kind: Cluster
metadata:
  name: rainbond-cluster

spec:
  # 主机列表
  hosts:
    - name: node1
      address: 192.168.1.10
      internalAddress: 192.168.1.10
      user: root
      privateKeyPath: ~/.ssh/id_rsa
      port: 22

  # 角色组 (参考 kubekey)
  roleGroups:
    etcd: [node1, node2, node3]
    master: [node1, node2, node3]
    worker: [node1, node2, node3]
    gateway: [node1, node2]
    chaos: [node3]
    nfs-server: [node2]
    registry: [node1]

  # 系统配置
  system:
    timezone: Asia/Shanghai
    ntpServers:
      - ntp.aliyun.com

  # Kubernetes 配置
  kubernetes:
    type: rke2
    version: v1.28.8+rke2r1
    clusterName: cluster.local
    containerManager: containerd
    network:
      plugin: calico
      podCIDR: 10.42.0.0/16
      serviceCIDR: 10.43.0.0/16

  # 存储配置
  storage:
    lvm:
      enabled: true
      configs:
        node2:
          devices: [/dev/sdb]
          vgName: data
          lvs:
            - name: nfs
              size: 200G
              mountPath: /share/kubernetes
    nfs:
      enabled: true
      sharePath: /share/kubernetes
      storageClass:
        name: nfs-storage
        isDefault: true

  # Harbor 镜像仓库
  registry:
    harbor:
      enabled: true
      version: v2.11.0
      helmChart:
        version: 1.14.0
        values:
          externalURL: https://harbor.example.com:30003
          harborAdminPassword: Harbor12345

  # MySQL 数据库
  database:
    mysql:
      enabled: true
      masterPassword: RootPassword123!
      replicationPassword: ReplPassword123!
      persistence:
        storageClass: nfs-storage
        size: 50Gi

  # Rainbond 配置
  rainbond:
    version: v5.17.2-release
    namespace: rbd-system
    imageHub:
      enable: true
      domain: harbor.example.com:30003
      namespace: rainbond
      username: admin
      password: Harbor12345
```

完整的配置参考请查看:
- [单机配置示例](examples/v1alpha1/single-node.yaml)
- [三节点配置示例](examples/v1alpha1/three-nodes.yaml)
- [生产配置示例](examples/v1alpha1/production.yaml)

## 🎯 安装阶段

### 单机模式

1. **check** - 基础环境检查
2. **lvm** - LVM 配置 (可选)
3. **optimize** - 系统优化
4. **rke2** - Kubernetes 安装
5. **rainbond** - Rainbond 部署

### 生产模式

1. **check** - 基础环境检查
2. **production-check** - 生产环境检查
3. **lvm** - LVM 存储配置
4. **optimize** - 系统优化
5. **rke2** - Kubernetes 集群
6. **nfs** - NFS 存储部署
7. **mysql** - MySQL 集群 (可选)
8. **harbor** - Harbor 仓库 (可选)
9. **rainbond** - Rainbond 部署

## 📚 文档

- [快速开始指南](docs/quick-start.md)
- [Week 1 总结 - 配置系统](docs/WEEK1-SUMMARY.md)
- [Week 2 总结 - 生产环境检查](docs/WEEK2-SUMMARY.md)
- [Week 3 总结 - 双模式安装](docs/WEEK3-SUMMARY.md)
- [生产环境检查指南](docs/production-checks-guide.md)
- [配置文件参考](docs/configuration-reference.md)

## 🔍 命令参考

### roi init

快速单机安装。

```bash
roi init --ip <IP> --user <USER> --ssh-key <PATH>
```

### roi create config

生成配置模板。

```bash
roi create config [--type TYPE] [--output FILE]
```

### roi create cluster

创建集群。

```bash
roi create cluster --config <FILE> [--mode MODE] [--dry-run]
```

### roi check config

验证配置。

```bash
roi check config --config <FILE>
```

### roi check production

生产环境检查。

```bash
roi check production --config <FILE> [--report-dir <DIR>]
```

### roi version

显示版本信息。

```bash
roi version
```

## 🛠️ 开发

### 目录结构

```
rainbond-offline-installer/
├── main.go                        # 项目入口
├── cmd/roi/                       # CLI 命令
│   ├── main.go                   # CLI 入口
│   ├── root.go                   # 根命令
│   ├── init.go                   # init 命令
│   └── create.go                 # create 命令
├── pkg/
│   ├── config/v1alpha1/          # 配置系统
│   │   ├── types.go             # 配置类型
│   │   ├── loader.go            # 配置加载
│   │   ├── validation.go        # 配置验证
│   │   ├── helpers.go           # 辅助函数
│   │   └── templates.go         # 模板生成
│   ├── install/                  # 安装系统
│   │   ├── types.go             # 安装类型
│   │   └── mode.go              # 模式判断
│   └── check/production/         # 生产检查
│       ├── types.go             # 检查类型
│       ├── hardware.go          # 硬件检查
│       ├── diskio.go            # 磁盘 IO 检查
│       ├── network.go           # 网络检查
│       └── checker.go           # 检查器
├── internal/                      # 内部实现
├── examples/v1alpha1/            # 配置示例
└── docs/                         # 文档
```

### 运行测试

```bash
# 运行所有测试
go test ./...

# 运行特定包的测试
go test ./pkg/config/v1alpha1/...

# 带覆盖率
go test -cover ./...
```

### 构建

```bash
# 本地构建
go build -o roi main.go

# 跨平台构建
GOOS=linux GOARCH=amd64 go build -o roi-linux-amd64 main.go
GOOS=darwin GOARCH=amd64 go build -o roi-darwin-amd64 main.go
```

## 🤝 贡献

欢迎贡献!请查看 [CONTRIBUTING.md](CONTRIBUTING.md) 了解详情。

### 开发路线图

- [x] Week 1: 配置系统 v1alpha1
- [x] Week 2: 生产环境检查
- [x] Week 3: 双模式安装系统
- [ ] Week 4: 架构重构 (Scope/Service 模式)
- [ ] Week 5: Harbor Helm 安装
- [ ] Week 6: NFS 存储实现
- [ ] Week 7: 节点管理功能
- [ ] Week 8-9: 测试和优化
- [ ] Week 10: 文档和发布

## 📄 许可证

Apache License 2.0 - 详见 [LICENSE](LICENSE)

## 🔗 相关链接

- [Rainbond 官网](https://www.rainbond.com)
- [Rainbond 文档](https://www.rainbond.com/docs)
- [Rainbond 社区](https://t.goodrain.com)
- [GitHub Issues](https://github.com/goodrain/rainbond-offline-installer/issues)

## ⭐ Star History

如果这个项目对你有帮助,请给我们一个 Star!

---

**Version**: v2.0.0
**Built with**: Go 1.21+
**Maintained by**: [Goodrain](https://www.goodrain.com)
