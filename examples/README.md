# Rainbond 离线安装器配置示例

## 快速开始

复制示例配置文件并修改:

```bash
cp examples/cluster.yaml my-cluster.yaml
vi my-cluster.yaml
```

## 配置文件说明

`cluster.yaml` 是一个**完整的生产环境配置示例**,包含了所有可用的配置选项。

### 基本结构

```yaml
# 主机配置(必需)
hosts:
  - name: master1
    address: 192.168.1.10
    user: root
    password: "your-password"

# 角色分配(必需)
roleGroups:
  master: [master1, master2, master3]
  worker: [worker1, worker2]

# Kubernetes配置(必需)
kubernetes:
  type: rke2
  version: v1.28.8+rke2r1

# 存储配置(可选)
storage:
  lvm: ...
  nfs: ...

# 镜像仓库(可选)
registry:
  harbor: ...

# 数据库(可选)
database:
  mysql: ...

# Rainbond配置(必需)
rainbond:
  version: v6.3.4-release
```

## 字段说明

### hosts - 主机列表

定义集群中的所有主机:

```yaml
hosts:
  - name: master1              # 主机名(唯一标识)
    address: 192.168.1.10      # SSH连接地址
    internalAddress: 192.168.1.10  # Pod网络地址(可选)
    user: root                 # SSH用户
    password: "your-password"  # SSH密码(必需)
    port: 22                   # SSH端口(可选,默认22)
```

### roleGroups - 角色分配

定义每个主机的角色:

```yaml
roleGroups:
  etcd: [master1, master2, master3]       # etcd节点
  master: [master1, master2, master3]     # 控制平面节点
  worker: [worker1, worker2]              # 工作节点
  gateway: [master1, master2]             # Rainbond网关节点
  chaos: [worker1]                        # Rainbond构建节点
  nfs-server: [master2]                   # NFS服务器(仅一个)
  registry: [master1]                     # Harbor注册表节点
```

### kubernetes - Kubernetes配置

```yaml
kubernetes:
  type: rke2                    # Kubernetes类型(rke2/k3s)
  version: v1.28.8+rke2r1       # Kubernetes版本
  clusterName: cluster.local    # 集群DNS域名
  containerManager: containerd  # 容器运行时
  network:
    plugin: calico              # 网络插件(calico/flannel/cilium)
    podCIDR: 10.42.0.0/16       # Pod网络CIDR
    serviceCIDR: 10.43.0.0/16   # Service网络CIDR
```

### storage - 存储配置

#### LVM存储

```yaml
storage:
  lvm:
    enabled: true
    configs:
      master1:
        devices: [/dev/sdb]     # 物理磁盘
        vgName: rainbond        # 卷组名称
        lvs:
          - name: containerd
            size: 100G
            mountPath: /var/lib/containerd
```

#### NFS存储

```yaml
storage:
  nfs:
    enabled: true
    sharePath: /share/kubernetes  # NFS共享路径
    storageClass:
      name: nfs-storage
      isDefault: true
```

### registry - Harbor镜像仓库

```yaml
registry:
  harbor:
    enabled: true
    version: v2.11.0
    helmChart:
      version: 1.14.0
      values:
        externalURL: https://harbor.example.com:30003
        harborAdminPassword: "Harbor12345"
```

### database - MySQL数据库

```yaml
database:
  mysql:
    enabled: true
    masterPassword: "RootPassword123!"
    replicationPassword: "ReplPassword123!"
    persistence:
      enabled: true
      storageClass: "nfs-storage"
      size: 50Gi
```

### rainbond - Rainbond配置

```yaml
rainbond:
  version: v6.3.4-release
  namespace: rbd-system
  imageHub:
    enable: true
    domain: "harbor.example.com:30003"
    namespace: "rainbond"
    username: "admin"
    password: "Harbor12345"
```

## 不同场景配置

### 场景1: 最小化单节点(开发测试)

```yaml
hosts:
  - name: node1
    address: 192.168.1.10
    user: root
    password: "your-password"

roleGroups:
  etcd: [node1]
  master: [node1]
  worker: [node1]

kubernetes:
  type: rke2
  version: v1.28.8+rke2r1

storage:
  lvm:
    enabled: false
  nfs:
    enabled: false

registry:
  harbor:
    enabled: false

database:
  mysql:
    enabled: false

rainbond:
  version: v6.3.4-release
  namespace: rbd-system
  imageHub:
    enable: false  # 使用内置镜像仓库
```

### 场景2: 三节点小型生产

```yaml
hosts:
  - name: node1
    address: 192.168.1.10
    user: root
    password: "your-password"
  - name: node2
    address: 192.168.1.11
    user: root
    password: "your-password"
  - name: node3
    address: 192.168.1.12
    user: root
    password: "your-password"

roleGroups:
  etcd: [node1, node2, node3]
  master: [node1, node2, node3]
  worker: [node1, node2, node3]
  nfs-server: [node2]

kubernetes:
  type: rke2
  version: v1.28.8+rke2r1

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

registry:
  harbor:
    enabled: false  # 使用内置

database:
  mysql:
    enabled: false  # 使用内置

rainbond:
  version: v6.3.4-release
  namespace: rbd-system
```

### 场景3: 完整生产环境

参考 `cluster.yaml` 文件,包含:
- 5节点高可用集群
- 所有节点配置LVM
- NFS共享存储
- 外部Harbor镜像仓库
- 外部MySQL数据库
- 完整监控和日志

## 配置检查清单

修改配置文件时,请确保:

- [ ] 修改所有 `address` 为实际IP地址
- [ ] 修改所有 `password` 为实际SSH密码
- [ ] 修改 `devices` 为实际磁盘设备(如使用LVM)
- [ ] 修改 `harborAdminPassword` 为强密码(如使用Harbor)
- [ ] 修改 `masterPassword` 和 `replicationPassword` 为强密码(如使用MySQL)
- [ ] 修改 `externalURL` 和 `domain` 为实际域名
- [ ] 检查 `roleGroups` 中的节点名称是否正确
- [ ] 确认 `kubernetes.version` 版本可用

## 常见问题

### Q: 最少需要几个节点?

A:
- 开发测试: 1个节点
- 小型生产: 3个节点
- 完整生产: 5+个节点(3 master + 2+ worker)

### Q: 必须配置LVM吗?

A: 不是必须的,但建议在生产环境中使用LVM管理存储。

### Q: Harbor和MySQL必须外部部署吗?

A: 不是必须的,可以使用Rainbond内置的Harbor和MySQL。生产环境建议使用外部部署。

### Q: 如何选择网络插件?

A:
- Calico: 功能最完整,适合大规模生产(推荐)
- Flannel: 简单稳定,适合小规模集群
- Cilium: 高级特性(eBPF),适合对性能要求高的场景

## 参考文档

- [安装指南](../docs/INSTALLATION-PROCESS.md)
- [配置验证](../pkg/config/v1alpha1/validation.go)
- [故障排查](../docs/TROUBLESHOOTING.md)

## 技术支持

如有问题,请提交Issue:
https://github.com/goodrain/rainbond-offline-installer/issues
