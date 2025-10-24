package templates

import "text/template"

// InitTemplate MySQL数据库初始化Job模板
var InitTemplate = template.Must(template.New("mysql-init").Parse(`---
# MySQL Database Initialization Job
apiVersion: batch/v1
kind: Job
metadata:
  name: {{ .JobName }}
  namespace: {{ .Namespace }}
  labels:
    app: mysql-init
spec:
  ttlSecondsAfterFinished: 60
  template:
    metadata:
      labels:
        app: mysql-init
    spec:
      restartPolicy: OnFailure
      containers:
      - name: mysql-init
        image: {{ .Image }}
        command:
        - /bin/bash
        - -c
        - |
          echo "等待MySQL Master就绪..."
          until mysql -h {{ .MasterHost }} -u root -p{{ .RootPassword }} -e "SELECT 1" >/dev/null 2>&1; do
            echo "等待MySQL Master启动... ($(date))"
            sleep 5
          done

          echo "MySQL Master已就绪，开始创建数据库..."

          # 创建console数据库
          mysql -h {{ .MasterHost }} -u root -p{{ .RootPassword }} -e "CREATE DATABASE IF NOT EXISTS console CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
          if [ $? -eq 0 ]; then
            echo "console数据库创建成功"
          else
            echo "console数据库创建失败"
            exit 1
          fi

          # 创建region数据库
          mysql -h {{ .MasterHost }} -u root -p{{ .RootPassword }} -e "CREATE DATABASE IF NOT EXISTS region CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
          if [ $? -eq 0 ]; then
            echo "region数据库创建成功"
          else
            echo "region数据库创建失败"
            exit 1
          fi

          echo "数据库初始化完成"

          # 验证主从同步状态
          echo "验证主从同步状态..."
          sleep 10

          echo "=== Master状态 ==="
          mysql -h {{ .MasterHost }} -u root -p{{ .RootPassword }} -e "SHOW MASTER STATUS\G"

          echo "=== 显示所有数据库 ==="
          mysql -h {{ .MasterHost }} -u root -p{{ .RootPassword }} -e "SHOW DATABASES;"
          {{- if .SlaveEnabled }}

          # 检查是否有Slave节点并验证主从同步
          echo "检查Slave节点可用性..."

          # 尝试连接Slave节点来检测是否存在
          SLAVE_CONNECTED=false
          for i in {1..6}; do
            if mysql -h {{ .SlaveHost }} -u root -p{{ .RootPassword }} -e "SELECT 1" >/dev/null 2>&1; then
              echo "检测到Slave节点，开始验证数据同步..."
              SLAVE_CONNECTED=true
              break
            fi
            echo "尝试连接Slave节点... ($i/6)"
            sleep 5
          done

          if [ "$SLAVE_CONNECTED" = "true" ]; then
            # 在Master上创建测试表来验证同步
            echo "=== 验证数据同步 ==="
            mysql -h {{ .MasterHost }} -u root -p{{ .RootPassword }} -e "
              USE console;
              CREATE TABLE IF NOT EXISTS sync_test (id INT PRIMARY KEY, test_time TIMESTAMP DEFAULT CURRENT_TIMESTAMP);
              INSERT INTO sync_test (id) VALUES (1) ON DUPLICATE KEY UPDATE test_time = CURRENT_TIMESTAMP;
            "

            # 等待同步传播
            sleep 3

            # 验证数据同步
            if mysql -h {{ .SlaveHost }} -u root -p{{ .RootPassword }} -e "SELECT * FROM console.sync_test WHERE id=1" >/dev/null 2>&1; then
              echo "✓ 数据同步验证成功: 测试数据已同步到Slave"
            else
              echo "✗ 警告: 数据同步验证失败"
            fi

            # 清理测试表
            mysql -h {{ .MasterHost }} -u root -p{{ .RootPassword }} -e "DROP TABLE IF EXISTS console.sync_test" >/dev/null 2>&1
          else
            echo "未检测到Slave节点或Slave节点未就绪，跳过主从同步验证"
          fi
          {{- end }}

          echo "MySQL集群初始化和验证完成!"
`))
