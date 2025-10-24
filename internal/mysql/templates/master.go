package templates

import "text/template"

// MasterTemplate MySQL Master部署模板
var MasterTemplate = template.Must(template.New("mysql-master").Parse(`---
# MySQL Master Service
apiVersion: v1
kind: Service
metadata:
  name: {{ .ServiceName }}
  namespace: {{ .Namespace }}
  labels:
    app: {{ .ServiceName }}
spec:
  type: ClusterIP
  ports:
    - port: {{ .Port }}
      targetPort: {{ .Port }}
      protocol: TCP
  selector:
    app: {{ .ServiceName }}

---
# MySQL Master StatefulSet
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: {{ .StatefulSetName }}
  namespace: {{ .Namespace }}
  labels:
    app: {{ .ServiceName }}
spec:
  serviceName: {{ .ServiceName }}
  replicas: 1
  selector:
    matchLabels:
      app: {{ .ServiceName }}
  template:
    metadata:
      labels:
        app: {{ .ServiceName }}
    spec:
      nodeName: "{{ .NodeName }}"
      containers:
      - name: mysql
        image: {{ .Image }}
        ports:
        - containerPort: {{ .Port }}
        env:
        - name: MYSQL_ROOT_PASSWORD
          value: "{{ .RootPassword }}"
        - name: MYSQL_REPLICATION_MODE
          value: "master"
        - name: MYSQL_REPLICATION_USER
          value: "{{ .ReplUser }}"
        - name: MYSQL_REPLICATION_PASSWORD
          value: "{{ .ReplPassword }}"
        - name: MYSQL_AUTHENTICATION_PLUGIN
          value: "mysql_native_password"
        volumeMounts:
        - name: mysql-data
          mountPath: /bitnami/mysql/data
        resources:
          requests:
            memory: "{{ .Resources.Requests.Memory }}"
            cpu: "{{ .Resources.Requests.CPU }}"
          limits:
            memory: "{{ .Resources.Limits.Memory }}"
            cpu: "{{ .Resources.Limits.CPU }}"
        livenessProbe:
          exec:
            command:
            - mysqladmin
            - ping
            - -h
            - localhost
          initialDelaySeconds: 30
          periodSeconds: 10
          timeoutSeconds: 5
        readinessProbe:
          exec:
            command:
            - mysqladmin
            - ping
            - -h
            - localhost
          initialDelaySeconds: 5
          periodSeconds: 5
          timeoutSeconds: 1
      volumes:
      - name: mysql-data
        hostPath:
          path: {{ .DataPath }}/master
          type: DirectoryOrCreate
`))
