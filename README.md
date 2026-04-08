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

ROI v2.0 是一个强大的命令行工具，用于在离线环境中自动化部署 Rainbond 及其依赖组件（Kubernetes、MySQL、Harbor 等）。

[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat&logo=go)](https://golang.org/)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/badge/Release-v2.0.0-green.svg)](https://github.com/rainbond/rainbond-offline-installer/releases)

## ✨ 特性

- **🎯 一键部署**: 单个命令完成从零到 Rainbond 的完整部署
- **🔍 生产环境检查**: 自动检测硬件、磁盘 I/O、网络质量
- **🎭 双模式支持**: 单机开发模式和多节点生产模式
- **🔧 灵活配置**: YAML 声明式配置，支持高度自定义
- **📦 组件化安装**: RKE2、MySQL、Harbor、NFS 等可选组件
- **🛡️ 生产级部署**: LVM 存储、MySQL 主从、Harbor 镜像仓库
- **📊 详细报告**: 生成 JSON 格式的环境检查报告
- **🔄 智能恢复**: 支持断点续传和故障恢复

## 📋 系统要求

### 最小要求 (单机开发模式)

- **CPU**: 2 核
- **内存**: 4 GB
- **磁盘**: 50 GB
- **操作系统**: CentOS 7.9+, Ubuntu 20.04+, Debian 10+
- **网络**: 单机模式不需要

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
  - 顺序读 > 100 MB/s
  - 顺序写 > 50 MB/s
  - 随机读 > 500 IOPS
  - 随机写 > 300 IOPS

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

```yaml
# 节点配置
hosts:
  - name: master1
    address: 192.168.1.10
    user: root
    password: "your-password"  # 修改为实际密码

  - name: worker1
    address: 192.168.1.11
    user: root
    password: "your-password"

  - name: worker2
    address: 192.168.1.12
    user: root
    password: "your-password"

  # 角色分配
  roleGroups:
    etcd: [master1]
    master: [master1]
    worker: [worker1, worker2]

  # Kubernetes 配置
  kubernetes:
    type: rke2
    version: v1.28.8+rke2r1

  # 存储配置
  storage:
    lvm:
      enabled: true
      configs:
        worker1:
          devices: [/dev/sdb]
          vgName: vg-data
          lvs:
            - name: lv-docker
              size: 100G
              mountPath: /var/lib/docker
            - name: lv-rainbond
              size: 200G
              mountPath: /opt/rainbond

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
    harbor:
      enabled: false
    external:
      enabled: true
      domain: image.image.com
      namespace: admin
      username: admin
      password: admin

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

- `storage.nfs.enabled` 和 `storage.existingStorageClass.enabled` 只能二选一。
- 如果配置了 `storage.existingStorageClass.name`，MySQL 和 Rainbond 会把它作为默认 StorageClass。
- 如果组件级单独指定了 StorageClass，组件级配置优先。
- `registry.harbor.enabled` 和 `registry.external.enabled` 只能二选一。
- 如果启用了 `registry.external`，ROI 会为 Rainbond 生成 `Cluster.imageHub` 配置，并覆盖 `rainbond.values.Cluster.imageHub`。

#### 3.3 执行部署

```bash
# 自动识别当前目录的 cluster.yaml
roi up

# 或指定配置文件
roi up -f production.yaml
```

**安装流程**:
```
[1/6] prepare            → 环境校验 + 自动修复 + 修复后验证
[2/6] lvm                → LVM 存储配置
[3/6] rke2               → Kubernetes 集群安装
[4/6] nfs                → NFS 存储配置
[5/6] mysql              → MySQL 主从集群部署
[6/6] rainbond           → Rainbond 平台部署
```

约 30-40 分钟完成全部安装。

### 4. 阶段化执行(高级)

ROI 支持单独执行任意安装阶段：

```bash
# 只安装 RKE2
roi up --rke2

# 重新安装 Rainbond
roi up --rainbond
```

说明:

- `prepare` 是 `roi up` 的内置阶段，用户不再单独执行环境检查或系统优化。
- 当使用 `--rke2`、`--mysql`、`--rainbond` 这类安装阶段时，ROI 仍会先执行 `prepare`。
- 存储类操作仍可单独执行，例如 `--storage-lvm`、`--storage-nfs`、`--storage-nfs-provisioner`。

## 📚 详细文档

### 配置参考

完整配置选项请参考：[配置参考手册](docs/configuration-reference.md)

### 命令参考

#### roi up - 安装集群

```bash
# 单机模式
roi up --single

# 集群模式(自动识别 cluster.yaml)
roi up

# 指定配置文件
roi up -f production.yaml

# 阶段化执行
roi up --rke2
roi up --rainbond
roi up --storage-lvm
```

**主要Flags**:
- `--single`: 单机安装模式(无需密码,无需配置)
- `-f, --file`: 配置文件路径(默认 cluster.yaml)
- `--k8s-version`: Kubernetes 版本(仅单机模式)
- `--rainbond-version`: Rainbond 版本(仅单机模式)

**阶段Flags**:
- `--rke2`: 只执行 RKE2 安装
- `--mysql`: 只执行 MySQL 安装
- `--rainbond`: 只执行 Rainbond 安装
- `--storage-lvm`: 只执行 LVM 存储配置
- `--storage-nfs`: 只执行 NFS 服务端配置
- `--storage-nfs-provisioner`: 只执行 NFS Provisioner 安装

## 🔧 高级功能

### Prepare 阶段

ROI 在安装前会自动执行 `prepare` 阶段，包含：

**环境校验**: 拓扑、节点可达性、系统前提、安装路径空间、LVM 设备等

**自动修复**: swap、sysctl / kernel modules、limits 等 ROI 可安全托管的系统项

**修复后验证**: 确认自动修复真正生效，再进入后续安装流程

如果你需要在真实 Linux 服务器上补一层 smoke 验证，可以直接从本机执行：

```bash
ssh root@<server-ip> 'bash -s' < script/prepare-smoke.sh
```

如果仓库已经在目标机上，也可以直接执行：

```bash
bash script/prepare-smoke.sh
```

这个脚本会检查 `prepare` 最关键的落地项：swap、firewalld/ufw、SELinux、sysctl、内核模块、limits 文件和运行时值。

### MySQL 主从集群

启用 MySQL 后，ROI 会自动部署主从复制架构：

- **Master**: 第 1 个 worker 节点（或第 1 个 master）
- **Slave**: 第 2 个 worker 节点（或第 2 个 master）
- **自动复制**: 数据自动同步到 Slave
- **持久化**: hostPath 方式存储在 `/opt/rainbond/mysql`

### Harbor 镜像仓库

启用 Harbor 后，ROI 会通过 Helm 部署 Harbor：

- **默认端口**: 30003 (HTTPS), 30002 (HTTP)
- **默认账号**: admin
- **默认密码**: 在配置中指定或自动生成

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

## 🐛 故障排查

详细的故障排查指南请参考：[TROUBLESHOOTING.md](docs/TROUBLESHOOTING.md)

### 常见问题

1. **SSH 连接失败**: 检查 SSH 连通性、防火墙、SSH 服务
2. **Prepare 阶段失败**: 根据终端输出修复阻断项后重新执行 `roi up`
3. **RKE2 安装失败**: ROI 会在终端直接输出阶段进度、关键日志摘录、可能原因和详情日志命令
4. **MySQL 初始化失败**: 查看 MySQL Pod 日志和数据目录权限
5. **Harbor 安装超时**: 检查 Pod 状态和 Helm release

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
- [Harbor](https://goharbor.io/) - 镜像仓库
- [Rainbond](https://www.rainbond.com/) - 云原生应用平台

## 📞 支持

- 📧 Email: support@goodrain.com
- 💬 Slack: [Rainbond Community](https://slack.goodrain.com)
- 📚 文档: https://www.rainbond.com/docs
- 🐛 问题反馈: https://github.com/rainbond/rainbond-offline-installer/issues

---

**Made with ❤️ by Rainbond Team**
